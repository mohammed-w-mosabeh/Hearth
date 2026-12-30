package homepage

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Cards reads the live cards of the services, and only while a page shows
// the Launcher. Between two readings it holds the last numbers and, for apps
// with a login, their sessions; nothing of it is written to disk.
type Cards struct {
	DB      Store
	Pub     Publisher
	Keys    *Keys
	Checker *Checker // for the address that answers
	Log     *slog.Logger

	prober  *prober
	tick    time.Duration
	changed chan struct{}

	mu    sync.Mutex
	state map[int64]CardState
	runs  map[int64]*cardMemo
}

type cardMemo struct {
	what string // the card and address this is of
	due  time.Time
	sess *session
}

// NewCards returns a Cards; call Run.
func NewCards(db Store, pub Publisher, keys *Keys, c *Checker, d *Dialer, log *slog.Logger) *Cards {
	if log == nil {
		log = slog.Default()
	}
	return &Cards{DB: db, Pub: pub, Keys: keys, Checker: c, Log: log, prober: newProber(d, nil), tick: 5 * time.Second,
		changed: make(chan struct{}, 1), state: map[int64]CardState{}, runs: map[int64]*cardMemo{}}
}

// Changed makes Run look at the services again.
func (c *Cards) Changed() {
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// Snapshot is the state of every card.
func (c *Cards) Snapshot() map[int64]CardState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.state)
}

// Run reads cards until ctx ends. Without a page it only waits.
func (c *Cards) Run(ctx context.Context) {
	for {
		watch := c.Pub.Watch(CardTopic)
		if c.Pub.Subscribers(CardTopic) == 0 {
			c.mu.Lock()
			for _, m := range c.runs {
				m.sess = nil // no session outlives the page
			}
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-watch:
				continue
			}
		}
		c.round(ctx)
		t := time.NewTimer(c.tick)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-watch:
		case <-c.changed:
		case <-t.C:
		}
		t.Stop()
	}
}

type cardJob struct {
	t    store.Tile
	card *Card
	app  *CardApp
}

// round reads the cards that are due, three at a time.
func (c *Cards) round(ctx context.Context) {
	tiles, err := c.DB.Tiles(ctx)
	if err != nil {
		return
	}
	var jobs []cardJob
	alive := map[int64]bool{}
	now := time.Now()
	c.mu.Lock()
	for _, t := range tiles {
		card, err := ParseCard(t.Card)
		if err != nil || card == nil || card.App == cardContainer || t.Paused {
			continue
		}
		app, err := card.app()
		if err != nil {
			continue
		}
		alive[t.ID] = true
		what := string(t.Card) + "\n" + strings.Join(t.URLs, "\n") + "\n" + t.CertSHA
		m := c.runs[t.ID]
		if m == nil || m.what != what {
			m = &cardMemo{what: what}
			c.runs[t.ID] = m
			delete(c.state, t.ID)
		}
		if now.Before(m.due) {
			continue
		}
		every := cardEvery
		if app.Every > 0 {
			every = time.Duration(app.Every) * time.Second
		}
		m.due = now.Add(every)
		jobs = append(jobs, cardJob{t, card, app})
	}
	maps.DeleteFunc(c.state, func(id int64, _ CardState) bool { return !alive[id] })
	maps.DeleteFunc(c.runs, func(id int64, _ *cardMemo) bool { return !alive[id] })
	c.mu.Unlock()

	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			c.refresh(ctx, j)
		}()
	}
	wg.Wait()
}

func (c *Cards) refresh(ctx context.Context, j cardJob) {
	c.mu.Lock()
	memo := c.runs[j.t.ID]
	c.mu.Unlock()
	if memo == nil {
		return
	}
	run, st, err := c.prepare(j)
	if err == nil {
		run.sess = memo.sess
		if run.sess != nil && run.sess.origin != Origin(run.base) {
			run.sess = nil
		}
		rctx, cancel := context.WithTimeout(ctx, cardTimeout)
		st.Values, err = run.read(rctx)
		cancel()
	}
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	if c.runs[j.t.ID] != memo { // changed or deleted in between
		c.mu.Unlock()
		return
	}
	if run != nil {
		memo.sess = run.sess
	}
	if err != nil {
		// The last numbers stay, with their age and the reason.
		old := c.state[j.t.ID]
		st.Values, st.At = old.Values, old.At
		st.Reason, st.Code = reasonOf(err)
	} else {
		st.At = time.Now().UnixMilli()
	}
	c.state[j.t.ID] = st
	c.mu.Unlock()
	_ = c.Pub.Publish(CardTopic, map[string]any{"kind": "cards", "cards": map[int64]CardState{j.t.ID: st}})
}

func reasonOf(err error) (string, int) {
	var ce *cardError
	if errors.As(err, &ce) {
		return ce.reason, ce.code
	}
	return failBadAnswer, 0
}

// Tidy deletes the keys of services that are gone.
func (c *Cards) Tidy(ctx context.Context) error {
	tiles, err := c.DB.Tiles(ctx)
	if err != nil {
		return err
	}
	ids := map[int64]bool{}
	for _, t := range tiles {
		ids[t.ID] = true
	}
	return c.Keys.Keep(ids)
}

// Fit drops the keys that a changed card has no use for.
func (c *Cards) Fit(t store.Tile) error {
	names, origin := c.Keys.Names(t.ID)
	if len(names) == 0 {
		return nil
	}
	drop := map[string]string{}
	card, err := ParseCard(t.Card)
	for _, n := range names {
		if err != nil || card == nil || card.App == cardContainer || keyNames(card, map[string]string{n: ""}) != nil {
			drop[n] = ""
		}
	}
	if len(drop) == 0 {
		return nil
	}
	return c.Keys.Set(t.ID, origin, drop)
}

// Forget makes a card be read at once, without its old session.
func (c *Cards) Forget(id int64) {
	c.mu.Lock()
	if m := c.runs[id]; m != nil {
		c.runs[id] = &cardMemo{what: m.what} // the last numbers stay until there are new ones
	}
	c.mu.Unlock()
	c.Changed()
}

// prepare finds the address and the keys of a card. Keys go only to the
// origin they were saved for.
func (c *Cards) prepare(j cardJob) (*cardRun, CardState, error) {
	urls := j.t.URLs
	if j.card.URL != "" {
		urls = []string{j.card.URL}
	}
	urls = slices.DeleteFunc(slices.Clone(urls), func(u string) bool { return ValidURL(u) != nil })
	if len(urls) == 0 {
		return nil, CardState{}, failCard(cardNotLinked, 0)
	}
	use := urls[0]
	if c.Checker != nil && j.card.URL == "" {
		if st, ok := c.Checker.Snapshot()[j.t.ID]; ok && slices.Contains(urls, st.URL) {
			use = st.URL
		}
	}
	ring, err := c.Keys.get(j.t.ID)
	if err != nil {
		c.Log.Warn("the Launcher's keys could not be read", "err", err)
		return nil, CardState{}, failCard(cardNoKey, 0)
	}
	if len(ring.Values) > 0 {
		i := slices.IndexFunc(urls, func(u string) bool { return Origin(u) == ring.Origin })
		if i < 0 {
			return nil, CardState{}, failCard(cardMoved, 0)
		}
		use = urls[i]
	}
	return newCardRun(c.prober, j.app, j.card, use, j.t.CertSHA, ring.Values)
}

func newCardRun(p *prober, app *CardApp, card *Card, raw, pin string, keys map[string]string) (*cardRun, CardState, error) {
	base, err := cardBase(app, raw)
	if err != nil {
		return nil, CardState{}, err
	}
	r := &cardRun{p: p, app: app, base: base, vars: map[string]string{}}
	if app.ID == cardCustom { // a custom card says its whole path
		if a, err := store.SplitAddress(base); err == nil {
			a.Path = ""
			r.base = a.String()
		}
	}
	for _, in := range app.Inputs {
		v := card.Inputs[in.ID]
		if in.Secret {
			v = keys[in.ID]
		}
		if v != "" {
			r.vars[in.ID] = v
		} else if !in.Opt {
			return nil, CardState{}, failCard(cardNoKey, 0)
		}
	}
	tr := p.shared
	if pin != "" {
		tr = p.transport(pin)
	}
	r.client = &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return r, CardState{Plain: len(keys) > 0 && plain(raw)}, nil
}

// plain tells whether a key would travel unprotected: http to anything but
// this machine.
func plain(raw string) bool {
	a, err := store.SplitAddress(raw)
	return err == nil && strings.EqualFold(a.Scheme, "http") && !store.SelfHost(a.Host)
}

// --- the routes ---

func (a *API) registerCards(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/launcher/cards", a.cardApps)
	mux.HandleFunc("POST /api/v1/launcher/cards/test", a.testCard)
	mux.HandleFunc("PUT /api/v1/launcher/services/{id}/keys", a.setKeys)
	mux.HandleFunc("POST /api/v1/launcher/services/{id}/keys/move", a.moveKeys)
}

func (a *API) cardApps(w http.ResponseWriter, _ *http.Request) {
	list, err := CardApps()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the cards could not be read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": list})
}

// keyInfo is all the page learns of a service's keys.
type keyInfo struct {
	Names  []string `json:"names"`
	Origin string   `json:"origin"` // where they go, and nowhere else
	Moved  bool     `json:"moved"`  // they are for an address the service no longer has
	Plain  bool     `json:"plain"`
}

func (a *API) keyInfos(tiles []store.Tile) map[int64]keyInfo {
	out := map[int64]keyInfo{}
	if a.Cards == nil {
		return out
	}
	for _, t := range tiles {
		names, origin := a.Cards.Keys.Names(t.ID)
		if len(names) == 0 {
			continue
		}
		urls := cardURLs(t)
		out[t.ID] = keyInfo{Names: names, Origin: origin, Moved: !slices.ContainsFunc(urls, func(u string) bool { return Origin(u) == origin }), Plain: plain(origin + "/")}
	}
	return out
}

// cardURLs are the addresses a card of t may ask.
func cardURLs(t store.Tile) []string {
	if card, err := ParseCard(t.Card); err == nil && card != nil && card.URL != "" {
		return []string{card.URL}
	}
	return t.URLs
}

func (a *API) serviceByID(w http.ResponseWriter, r *http.Request) (store.Tile, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return store.Tile{}, false
	}
	tiles, err := a.DB.Tiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the services could not be read")
		return store.Tile{}, false
	}
	i := slices.IndexFunc(tiles, func(t store.Tile) bool { return t.ID == id })
	if i < 0 {
		writeError(w, http.StatusNotFound, "no such service")
		return store.Tile{}, false
	}
	return tiles[i], true
}

// keyNames checks that values are for inputs the card has.
func keyNames(card *Card, values map[string]string) error {
	app, err := card.app()
	if err != nil {
		return err
	}
	for name, v := range values {
		if !slices.ContainsFunc(app.Inputs, func(in CardInput) bool { return in.Secret && in.ID == name }) {
			return errors.New("the card has no such key")
		}
		if v != "" {
			if err := validKey(v); err != nil {
				return err
			}
		}
	}
	return nil
}

// setKeys saves keys for the first address of the card, or forgets them.
// The answer has none of them.
func (a *API) setKeys(w http.ResponseWriter, r *http.Request) {
	t, ok := a.serviceByID(w, r)
	if !ok {
		return
	}
	var v struct {
		Values map[string]string `json:"values"`
	}
	if !readJSON(w, r, &v, "not keys") {
		return
	}
	card, err := ParseCard(t.Card)
	if err != nil || card == nil {
		writeError(w, http.StatusBadRequest, "the service has no card")
		return
	}
	if err := keyNames(card, v.Values); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.Cards.Keys.Set(t.ID, keyOrigin(a.Cards, t), v.Values); err != nil {
		writeError(w, http.StatusInternalServerError, "the keys could not be saved")
		return
	}
	a.Cards.Forget(t.ID)
	w.WriteHeader(http.StatusNoContent)
}

// keyOrigin is where a new key of t goes: where its other keys go already,
// else the card's first address.
func keyOrigin(c *Cards, t store.Tile) string {
	urls := cardURLs(t)
	_, origin := c.Keys.Names(t.ID)
	for _, u := range urls {
		if Origin(u) == origin {
			return origin
		}
	}
	for _, u := range urls {
		if ValidURL(u) == nil {
			return Origin(u)
		}
	}
	return ""
}

// moveKeys lets the keys go to the service's new address: the user's yes.
func (a *API) moveKeys(w http.ResponseWriter, r *http.Request) {
	t, ok := a.serviceByID(w, r)
	if !ok {
		return
	}
	var v struct {
		Origin string `json:"origin"` // what the page showed
	}
	if !readJSON(w, r, &v, "not an address") {
		return
	}
	i := slices.IndexFunc(cardURLs(t), func(u string) bool { return ValidURL(u) == nil && Origin(u) == v.Origin })
	if i < 0 {
		writeError(w, http.StatusConflict, "the address changed in between; look again")
		return
	}
	if err := a.Cards.Keys.Move(t.ID, v.Origin); err != nil {
		writeError(w, http.StatusConflict, "no key is saved")
		return
	}
	a.Cards.Forget(t.ID)
	w.WriteHeader(http.StatusNoContent)
}

// testCard reads a card once before it is saved, and gives a custom card's
// answer to pick numbers from.
func (a *API) testCard(w http.ResponseWriter, r *http.Request) {
	var v struct {
		ID      int64             `json:"id"` // a saved service, whose keys may be used
		URL     string            `json:"url"`
		CertSHA string            `json:"cert_sha"`
		Card    json.RawMessage   `json:"card"`
		Keys    map[string]string `json:"keys"`
	}
	if !readJSON(w, r, &v, "not a card") {
		return
	}
	var card *Card
	var err error
	explore := false
	if c, ok := exploreCard(v.Card); ok {
		card, explore = c, true
	} else if card, err = ParseCard(v.Card); err != nil || card == nil || card.App == cardContainer {
		if err == nil {
			err = errors.New("not a card")
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if card.URL != "" {
		v.URL = card.URL
	}
	if ValidURL(v.URL) != nil || v.CertSHA != "" && !shaRe.MatchString(v.CertSHA) {
		writeError(w, http.StatusBadRequest, "not an address")
		return
	}
	if err := keyNames(card, v.Keys); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !a.enter(w) {
		return
	}
	defer a.leave()
	keys := map[string]string{}
	if v.ID > 0 {
		if ring, err := a.Cards.Keys.get(v.ID); err == nil && ring.Origin == Origin(v.URL) {
			maps.Copy(keys, ring.Values)
		}
	}
	maps.Copy(keys, v.Keys)
	maps.DeleteFunc(keys, func(_, v string) bool { return v == "" })
	app, _ := card.app()
	ctx, cancel := context.WithTimeout(r.Context(), cardTimeout)
	defer cancel()
	out := struct {
		CardState
		Answer any `json:"answer,omitempty"`
	}{}
	run, st, err := newCardRun(a.Cards.prober, app, card, v.URL, v.CertSHA, keys)
	out.CardState = st
	if err == nil && card.App == cardCustom {
		var answer any
		var head http.Header
		if answer, head, err = run.one(ctx, app.Requests[0]); err == nil {
			budget := maxShown
			out.Answer = shown(answer, slices.Collect(maps.Values(keys)), &budget, 0)
			if !explore {
				out.Values, err = pickFields(app.Fields, []any{answer}, []http.Header{head})
			}
		}
	} else if err == nil {
		out.Values, err = run.read(ctx)
	}
	if err != nil {
		out.Reason, out.Code = reasonOf(err)
	} else {
		out.At = time.Now().UnixMilli()
	}
	writeJSON(w, http.StatusOK, out)
}

// exploreCard is a custom card that has no numbers yet: the form asks for
// the answer first.
func exploreCard(b []byte) (*Card, bool) {
	var c Card
	if len(b) > 16<<10 || decodeStrict(b, &c) != nil || c.App != cardCustom || len(c.Fields) > 0 {
		return nil, false
	}
	c.Fields = []CardField{{Label: "-"}}
	b, _ = json.Marshal(c)
	card, err := ParseCard(b)
	return card, err == nil && card != nil
}

const (
	maxShown  = 2000 // values of an answer that the form shows
	shownList = 20   // elements of one list
	shownText = 200
)

// shown is an answer cut to what a person can look through. Keys that the
// app repeats are masked.
func shown(v any, hide []string, budget *int, depth int) any {
	*budget--
	if *budget < 0 || depth > 20 {
		return "…"
	}
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			if *budget <= 0 {
				break
			}
			out[cut(k, hide)] = shown(v[k], hide, budget, depth+1)
		}
		return out
	case []any:
		out := []any{}
		for i, x := range v {
			if i == shownList || *budget <= 0 {
				break
			}
			out = append(out, shown(x, hide, budget, depth+1))
		}
		return out
	case string:
		return cut(v, hide)
	}
	return v
}

func cut(s string, hide []string) string {
	for _, h := range hide {
		for _, x := range []string{h, url.QueryEscape(h)} {
			if len(x) >= 4 {
				s = strings.ReplaceAll(s, x, "•••")
			}
		}
	}
	if r := []rune(s); len(r) > shownText {
		s = string(r[:shownText]) + "…"
	}
	return s
}

// privateIP reports whether an address is in a private or a Tailscale range,
// or this machine's own.
func privateIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || tailscale4.Contains(ip)
}

var tailscale4 = netip.MustParsePrefix("100.64.0.0/10")
