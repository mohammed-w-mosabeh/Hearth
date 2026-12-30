package homepage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/api"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// What the Launcher fetches besides checks (SECURITY S27): a service's own
// icon from its own address, icons of one public collection and the weather.
// The last two have fixed addresses and are asked only after a click or while
// their card is on.

var errFetch = errors.New("it could not be fetched")

// fetch reads at most limit bytes of one address. A redirect is followed at
// most hops times and only on the same host.
func (p *prober) fetch(ctx context.Context, raw string, limit int64, hops int) ([]byte, error) {
	if ValidURL(raw) != nil {
		return nil, errNotAllowed
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, errNotAllowed
	}
	req.Header.Set("User-Agent", "Hearth")
	client := &http.Client{Transport: p.shared, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > hops || req.URL.Host != via[0].URL.Host || !isWeb(req.URL.Scheme) || req.URL.User != nil {
			return errors.New("redirected elsewhere")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("answered %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("too large")
	}
	return b, nil
}

var (
	linkTagRe = lazyre.New(`(?is)<link\s[^>]{1,1000}>`)
	attrRe    = lazyre.New(`(?is)([a-z-]{1,20})\s*=\s*("[^"]*"|'[^']*'|[^\s"'>]+)`)
	sizeRe    = lazyre.New(`^(\d{1,4})x\d{1,4}$`)
)

// iconLinks lists the icons a page names, best first, then /favicon.ico. All
// are on the page's own scheme, host and port.
func iconLinks(page string, body []byte) []string {
	base, err := url.Parse(page)
	if err != nil {
		return nil
	}
	type link struct {
		url  string
		rank int
	}
	var found []link
	for _, tag := range linkTagRe.FindAll(body, 40) {
		attrs := map[string]string{}
		for _, m := range attrRe.FindAllSubmatch(tag, 20) {
			v := strings.Trim(string(m[2]), `"'`)
			attrs[strings.ToLower(string(m[1]))] = html.UnescapeString(v)
		}
		rel := strings.Fields(strings.ToLower(attrs["rel"]))
		touch := slices.Contains(rel, "apple-touch-icon")
		if !touch && !slices.Contains(rel, "icon") {
			continue
		}
		u, err := base.Parse(strings.TrimSpace(attrs["href"]))
		if err != nil || u.Scheme != base.Scheme || u.Host != base.Host || ValidURL(u.String()) != nil {
			continue
		}
		// A drawing is sharp at any size; else the size nearest to 128.
		rank := 200
		if m := sizeRe.FindStringSubmatch(strings.ToLower(attrs["sizes"])); m != nil {
			n, _ := strconv.Atoi(m[1])
			if rank = n - 128; rank < 0 {
				rank = -rank + 100
			}
		} else if touch {
			rank = 60 // 180 pixels by custom
		}
		if strings.HasSuffix(strings.ToLower(u.Path), ".svg") || attrs["type"] == "image/svg+xml" {
			rank = -1
		}
		found = append(found, link{u.String(), rank})
	}
	slices.SortStableFunc(found, func(a, b link) int { return a.rank - b.rank })
	var out []string
	for _, l := range found {
		if !slices.Contains(out, l.url) && len(out) < 3 {
			out = append(out, l.url)
		}
	}
	base.Path, base.RawPath, base.RawQuery, base.Fragment = "/favicon.ico", "", "", ""
	return append(out, base.String())
}

// ownIcon fetches the icon of a page that was just read, checked and cleaned.
func (p *prober) ownIcon(ctx context.Context, page string, body []byte) (mime string, data []byte) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	for _, u := range iconLinks(page, body) {
		if b, err := p.fetch(ctx, u, MaxIcon, 1); err == nil {
			if mime, data, err := CheckIcon(b); err == nil {
				return mime, data
			}
		}
	}
	return "", nil
}

// Collection is the public icon collection (docs/plus/DECISIONS.md P-008).
// Its list and the icons that were looked at stay on disk, so that it works
// without a network afterwards.
type Collection struct {
	Dir  string // below hearthd's data folder; private
	Base string // the address of the files

	prober *prober
	mu     sync.Mutex
}

// CollectionURL is where Dashboard Icons keeps its files.
const CollectionURL = "https://raw.githubusercontent.com/homarr-labs/dashboard-icons/main/"

const (
	maxIconList  = 2 << 20
	iconListAge  = 30 * 24 * time.Hour
	maxIconHits  = 12
	maxIconFiles = 400
)

// NewCollection keeps its files in dir.
func NewCollection(d *Dialer, dir string) *Collection {
	return &Collection{Dir: dir, Base: CollectionURL, prober: newProber(d, nil)}
}

var iconNameRe = lazyre.New(`^[a-z0-9][a-z0-9-]{0,63}$`)

// parseIconList reads the collection's tree.json: {"webp": ["x.webp", …]}.
func parseIconList(b []byte) ([]string, error) {
	var tree struct {
		WebP []string `json:"webp"`
	}
	if err := json.Unmarshal(b, &tree); err != nil {
		return nil, err
	}
	var out []string
	for _, f := range tree.WebP {
		if name, ok := strings.CutSuffix(f, ".webp"); ok && iconNameRe.MatchString(name) && len(out) < 20000 {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no icons listed")
	}
	return out, nil
}

// file returns a cached file of the collection, or fetches and keeps it. An
// old one is used when there is no network.
func (c *Collection) file(ctx context.Context, name, path string, limit int64, age time.Duration, check func([]byte) error) ([]byte, error) {
	local := filepath.Join(c.Dir, name)
	old, err := os.ReadFile(local) // #nosec G304 -- name is fixed or matches iconNameRe
	if err == nil && check(old) == nil {
		if st, err := os.Stat(local); age == 0 || err == nil && time.Since(st.ModTime()) < age {
			return old, nil
		}
	} else {
		old = nil
	}
	b, err := c.prober.fetch(ctx, c.Base+path, limit, 0)
	if err == nil {
		err = check(b)
	}
	if err != nil {
		if old != nil {
			return old, nil
		}
		return nil, errFetch
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return b, nil // it only is not kept
	}
	tmp := local + ".new"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, local)
	}
	return b, nil
}

// Icon is one icon of the collection.
type Icon struct {
	Name string `json:"name"`
	mime string
	data []byte
}

// Search returns the icons whose name fits q best, with their pictures.
func (c *Collection) Search(ctx context.Context, q string) ([]Icon, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var names []string
	if _, err := c.file(ctx, "list.json", "tree.json", maxIconList, iconListAge, func(b []byte) (err error) {
		names, err = parseIconList(b)
		return err
	}); err != nil {
		return nil, err
	}
	q = strings.Trim(notName.ReplaceAllString(strings.ToLower(q), "-"), "-")
	if q == "" {
		return []Icon{}, nil
	}
	rank := func(n string) int {
		switch {
		case n == q:
			return 0
		case strings.HasPrefix(n, q):
			return 1
		case strings.Contains(n, "-"+q):
			return 2
		case strings.Contains(n, q):
			return 3
		}
		return -1
	}
	hits := slices.DeleteFunc(names, func(n string) bool { return rank(n) < 0 })
	slices.SortStableFunc(hits, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return len(a) - len(b)
	})
	hits = hits[:min(len(hits), maxIconHits)]
	c.prune()
	out := make([]Icon, len(hits))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, n := range hits {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			_, _ = c.file(ctx, n+".webp", "webp/"+n+".webp", MaxIcon, 0, func(b []byte) error {
				mime, data, err := CheckIcon(b)
				if err == nil {
					out[i] = Icon{n, mime, data}
				}
				return err
			})
		}()
	}
	wg.Wait()
	return slices.DeleteFunc(out, func(x Icon) bool { return x.data == nil }), nil
}

// icon returns one icon by its exact name.
func (c *Collection) icon(ctx context.Context, name string) (mime string, data []byte, err error) {
	if !iconNameRe.MatchString(name) {
		return "", nil, errFetch
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.file(ctx, name+".webp", "webp/"+name+".webp", MaxIcon, 0, func(b []byte) (err error) {
		mime, data, err = CheckIcon(b)
		return err
	})
	return mime, data, err
}

var notName = lazyre.New(`[^a-z0-9]+`)

// prune keeps the folder small: beyond maxIconFiles the oldest go.
func (c *Collection) prune() {
	list, err := os.ReadDir(c.Dir)
	if err != nil || len(list) <= maxIconFiles {
		return
	}
	type file struct {
		name string
		at   time.Time
	}
	var files []file
	for _, e := range list {
		if info, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".webp") {
			files = append(files, file{e.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(files, func(a, b file) int { return a.at.Compare(b.at) })
	for _, f := range files[:max(0, len(files)-maxIconFiles/2)] {
		_ = os.Remove(filepath.Join(c.Dir, f.name))
	}
}

// Weather asks Open-Meteo (CC BY 4.0) for the place the user typed.
type Weather struct {
	Places, Forecast string // addresses

	prober *prober
	mu     sync.Mutex
	key    string
	last   Now
}

// NewWeather returns a Weather for the real service.
func NewWeather(d *Dialer) *Weather {
	return &Weather{Places: "https://geocoding-api.open-meteo.com/v1/search", Forecast: "https://api.open-meteo.com/v1/forecast", prober: newProber(d, nil)}
}

// Now is the weather at Time (Unix ms). Code is a WMO weather code.
type Now struct {
	Temperature float64 `json:"temperature"`
	Code        int     `json:"code"`
	Day         bool    `json:"day"`
	High        float64 `json:"high"`
	Low         float64 `json:"low"`
	Time        int64   `json:"time"`
}

const weatherAge = 30 * time.Minute

// Now returns the weather at p, at most half an hour old. When it cannot be
// asked, it returns the last one with the error.
func (w *Weather) Now(ctx context.Context, p api.Place) (Now, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	unit := "celsius"
	if p.Fahrenheit {
		unit = "fahrenheit"
	}
	// Two decimals are a kilometre: enough for weather, and no address.
	q := url.Values{"latitude": {strconv.FormatFloat(p.Lat, 'f', 2, 64)}, "longitude": {strconv.FormatFloat(p.Lon, 'f', 2, 64)}, "temperature_unit": {unit},
		"current": {"temperature_2m,weather_code,is_day"}, "daily": {"temperature_2m_max,temperature_2m_min"}, "timezone": {"auto"}, "forecast_days": {"1"}}.Encode()
	if q != w.key {
		w.key, w.last = q, Now{}
	}
	if time.Since(time.UnixMilli(w.last.Time)) < weatherAge {
		return w.last, nil
	}
	b, err := w.prober.fetch(ctx, w.Forecast+"?"+q, 64<<10, 0)
	if err == nil {
		var n Now
		if n, err = parseWeather(b); err == nil {
			n.Time = time.Now().UnixMilli()
			w.last = n
			return n, nil
		}
	}
	return w.last, errFetch
}

func parseWeather(b []byte) (Now, error) {
	var v struct {
		Current *struct {
			Temperature *float64 `json:"temperature_2m"`
			Code        int      `json:"weather_code"`
			Day         int      `json:"is_day"`
		} `json:"current"`
		Daily struct {
			High []float64 `json:"temperature_2m_max"`
			Low  []float64 `json:"temperature_2m_min"`
		} `json:"daily"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return Now{}, err
	}
	if v.Current == nil || v.Current.Temperature == nil || len(v.Daily.High) == 0 || len(v.Daily.Low) == 0 {
		return Now{}, errors.New("incomplete answer")
	}
	return Now{Temperature: *v.Current.Temperature, Code: v.Current.Code, Day: v.Current.Day == 1, High: v.Daily.High[0], Low: v.Daily.Low[0]}, nil
}

// Find looks a place up by name.
func (w *Weather) Find(ctx context.Context, name, lang string) ([]api.Place, error) {
	b, err := w.prober.fetch(ctx, w.Places+"?"+url.Values{"name": {name}, "count": {"6"}, "language": {lang}, "format": {"json"}}.Encode(), 64<<10, 0)
	if err != nil {
		return nil, errFetch
	}
	return parsePlaces(b)
}

func parsePlaces(b []byte) ([]api.Place, error) {
	var v struct {
		Results []struct {
			Name    string  `json:"name"`
			Region  string  `json:"admin1"`
			Country string  `json:"country"`
			Lat     float64 `json:"latitude"`
			Lon     float64 `json:"longitude"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, errFetch
	}
	out := []api.Place{}
	for _, r := range v.Results {
		parts := slices.DeleteFunc([]string{strings.TrimSpace(r.Name), strings.TrimSpace(r.Region), strings.TrimSpace(r.Country)}, func(s string) bool { return s == "" })
		p := api.Place{Name: strings.Join(slices.Compact(parts), ", "), Lat: r.Lat, Lon: r.Lon}
		if textOK(p.Name, 1, 100) && p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180 && len(out) < 6 {
			out = append(out, p)
		}
	}
	return out, nil
}
