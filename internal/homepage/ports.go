package homepage

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"time"
)

// "What runs on this address?" (docs/specs/plus.md C8): one host the user
// typed, a fixed list of ports, only after a click. It is not a scanner: it
// takes one host in a private or Tailscale range, never a network, one at a
// time, and stops when the page stops waiting.

var triedPorts = []int{80, 81, 443, 1880, 2019, 2283, 3000, 3001, 3002, 3003, 3333, 4000, 4533, 5000, 5001, 5055, 5230, 5601, 5678, 6767, 7575, 7878,
	8000, 8006, 8007, 8080, 8081, 8082, 8083, 8085, 8086, 8088, 8089, 8090, 8096, 8112, 8123, 8181, 8200, 8265, 8384, 8443, 8686, 8787, 8888, 8989,
	9000, 9001, 9090, 9091, 9117, 9443, 9696, 9925, 9999, 13378, 19999, 32400, 61208}

// OpenPort is one port that answered.
type OpenPort struct {
	Port  int    `json:"port"`
	URL   string `json:"url"`
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	App   string `json:"app,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Login bool   `json:"login,omitempty"`
	Have  bool   `json:"have"` // a service has this address
}

var errPublicHost = errors.New("only addresses at home are looked at: private ranges, Tailscale and this machine")

const (
	portWorkers = 8
	portTimeout = 2 * time.Second
	portPause   = 5 * time.Second // between two hosts
)

// Ports asks the common ports of one host.
type Ports struct {
	Dialer *Dialer

	mu   sync.Mutex // one at a time
	last time.Time
}

// pinTo is a dialer that knows one address for every name: the one that was
// checked.
func (d *Dialer) pinTo(ip netip.Addr) *Dialer {
	c := *d
	c.Lookup = func(context.Context, string) ([]netip.Addr, error) { return []netip.Addr{ip}, nil }
	return &c
}

func (p *Ports) look(ctx context.Context, host string, list []int) ([]OpenPort, error) {
	if err := ValidHost(host); err != nil {
		return nil, err
	}
	ips, err := p.Dialer.Resolve(ctx, host)
	if err != nil {
		if errors.Is(err, errNotAllowed) {
			return nil, errPublicHost
		}
		return nil, errors.New("this name is not known here")
	}
	if slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !privateIP(ip) }) {
		return nil, errPublicHost
	}
	pr := newProber(p.Dialer.pinTo(ips[0]), nil)
	found := make([]*OpenPort, len(list))
	sem := make(chan struct{}, portWorkers)
	var wg sync.WaitGroup
	for i, port := range list {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if ctx.Err() == nil {
				found[i] = askPort(ctx, pr, host, port)
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	out := []OpenPort{}
	for _, f := range found {
		if f != nil {
			out = append(out, *f)
		}
	}
	return out, nil
}

// askPort tries http and, where a port speaks TLS, https.
func askPort(ctx context.Context, p *prober, host string, port int) *OpenPort {
	at := net.JoinHostPort(host, strconv.Itoa(port))
	schemes := []string{"http", "https"}
	if port == 443 || port%1000 == 443 || port == 8006 || port == 8007 {
		schemes = []string{"https", "http"}
	}
	for _, s := range schemes {
		raw := s + "://" + at + "/"
		a := p.ask(ctx, raw, http.MethodGet, "", portTimeout, 1)
		tls := a.Fail == failCertTrust || a.Fail == failCertName || a.Fail == failCertExpired // it answers; its certificate is the user's to judge
		switch {
		case a.Fail == "" || tls:
			o := &OpenPort{Port: port, URL: raw, Title: pageTitle(a.Body), Login: a.Code == http.StatusUnauthorized || a.Code == http.StatusForbidden}
			o.Name = o.Title
			if app := appOf(o.Title); app != nil {
				o.App, o.Name, o.Icon = app.key, app.name, "builtin:"+app.icon
			}
			if o.Name == "" {
				o.Name = "Port " + strconv.Itoa(port)
			}
			return o
		case a.Fail != failIsTLS && a.Fail != failNotTLS && a.Fail != failBadAnswer:
			return nil // closed or silent
		}
	}
	return nil
}

func (a *API) ports(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Host string `json:"host"`
	}
	if !readJSON(w, r, &v, "not a host") {
		return
	}
	if !a.Ports.mu.TryLock() {
		writeError(w, http.StatusTooManyRequests, "Hearth is still looking at another address")
		return
	}
	defer a.Ports.mu.Unlock()
	if wait := portPause - time.Since(a.Ports.last); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
		writeError(w, http.StatusTooManyRequests, "one address at a time; try again in a moment")
		return
	}
	defer func() { a.Ports.last = time.Now() }()
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute) // the page's Stop ends it earlier
	defer cancel()
	out, err := a.Ports.look(ctx, v.Host, triedPorts)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if tiles, err := a.DB.Tiles(ctx); err == nil {
		have := haveOf(tiles)
		for i := range out {
			out[i].Have = have.has(Suggestion{URL: out[i].URL})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ports": out, "tried": len(triedPorts)})
}
