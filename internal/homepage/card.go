package homepage

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Live cards (docs/specs/plus.md C8): up to four numbers an app gives about
// itself. One engine reads JSON over GET; an app is a data file for it. Only
// a built-in file may sign in with something that is not a GET, or name a
// fixed POST for an app that knows nothing else.

//go:embed cards/*.json
var cardFiles embed.FS

// CardApp is one data file.
type CardApp struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Strip    []string      `json:"strip,omitempty"` // ends of the page's path that are not the API's
	Inputs   []CardInput   `json:"inputs,omitempty"`
	Headers  header        `json:"headers,omitempty"`
	Login    *CardLogin    `json:"login,omitempty"`
	Requests []CardRequest `json:"requests,omitempty"`
	Fields   []CardField   `json:"fields,omitempty"`
	Every    int           `json:"every,omitempty"`  // seconds between requests; 0 is 60
	Help     string        `json:"help,omitempty"`   // where the app makes a key: its own menu's words
	ReadOnly bool          `json:"read_only"`        // the app can make a key that only reads
	Tested   string        `json:"tested"`           // the version it was tested with, or "" for documentation only
	Status   string        `json:"status,omitempty"` // why there is no card: the app then has its status only
}

type header map[string]string

// CardInput is something the user types: a key, a name.
type CardInput struct {
	ID     string `json:"id"`
	Secret bool   `json:"secret,omitempty"`
	Opt    bool   `json:"optional,omitempty"`
}

// CardLogin is a request that gives a session.
type CardLogin struct {
	Path string            `json:"path"`
	JSON map[string]string `json:"json,omitempty"`
	Form map[string]string `json:"form,omitempty"`
	Take map[string]string `json:"take,omitempty"` // name -> path, or "line:Name"; later headers use {name}
	// Cookies are sent back to the app, for one session, from memory only.
	Cookies bool `json:"cookies,omitempty"`
	// Unless is an input: when it is not set, there is no login.
	Unless string `json:"needs,omitempty"`
}

// CardRequest is one request.
type CardRequest struct {
	Path string `json:"path"`
	Post string `json:"post,omitempty"` // a fixed body; built-in files only
	Echo string `json:"echo,omitempty"` // a header the app asks to have sent back, with 409
}

// CardField is one number.
type CardField struct {
	Label  string   `json:"label"`          // a word of the page's own for built-in files, the user's text in a custom card
	From   int      `json:"from,omitempty"` // which request
	Path   string   `json:"path"`
	Header string   `json:"header,omitempty"` // take it from this header of the answer instead
	Op     string   `json:"op,omitempty"`
	Is     string   `json:"is,omitempty"` // only values that are exactly this
	Of     string   `json:"of,omitempty"` // a path to the whole: the value becomes a percentage
	Scale  float64  `json:"scale,omitempty"`
	Format string   `json:"format,omitempty"`
	Warn   *float64 `json:"warn,omitempty"` // from here up; with Lower, from here down
	Bad    *float64 `json:"bad,omitempty"`
	Lower  bool     `json:"lower,omitempty"`
}

var cardFormats = []string{"", "number", "percent", "bytes", "bitrate", "duration", "date"}

const (
	maxFields     = 4
	maxCardBody   = 1 << 20
	maxCardHeader = 5
	cardTimeout   = 10 * time.Second
	cardEvery     = time.Minute
)

// Card is what a service saves about its card.
type Card struct {
	App    string            `json:"app"`              // a data file, or "custom", or "container"
	URL    string            `json:"url,omitempty"`    // where the API is, when it is not where the page is
	Inputs map[string]string `json:"inputs,omitempty"` // those that are not secret
	// For "custom".
	Path    string      `json:"path,omitempty"`
	Headers []string    `json:"headers,omitempty"` // names; the values are keys
	Fields  []CardField `json:"fields,omitempty"`
	Every   int         `json:"every,omitempty"`
}

const (
	cardCustom    = "custom"
	cardContainer = "container" // the page shows the numbers Hearth already has
)

var loadCards = sync.OnceValues(func() (map[string]*CardApp, error) {
	files, err := cardFiles.ReadDir("cards")
	if err != nil {
		return nil, err
	}
	out := map[string]*CardApp{}
	for _, f := range files {
		b, err := cardFiles.ReadFile("cards/" + f.Name())
		if err != nil {
			return nil, err
		}
		var a CardApp
		if err := decodeStrict(b, &a); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name(), err)
		}
		if err := a.check(); err != nil || a.ID+".json" != f.Name() {
			return nil, fmt.Errorf("%s: %w", f.Name(), cmp.Or(err, errors.New("the id is not the file's name")))
		}
		out[a.ID] = &a
	}
	return out, nil
})

// CardApps lists the data files by name.
func CardApps() ([]*CardApp, error) {
	all, err := loadCards()
	if err != nil {
		return nil, err
	}
	return slices.SortedFunc(maps.Values(all), func(a, b *CardApp) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) }), nil
}

func (a *CardApp) check() error {
	if a.Status != "" {
		return nil
	}
	if a.ID == "" || a.Name == "" || len(a.Requests) == 0 || len(a.Requests) > 4 {
		return errors.New("a card has a name and 1 to 4 requests")
	}
	for _, r := range a.Requests {
		if !strings.HasPrefix(r.Path, "/") {
			return errors.New("a path starts with /")
		}
	}
	return checkFields(a.Fields, len(a.Requests))
}

func checkFields(fields []CardField, requests int) error {
	if len(fields) == 0 || len(fields) > maxFields {
		return errors.New("a card shows 1 to 4 numbers")
	}
	for _, f := range fields {
		_, err := parsePath(f.Path)
		_, err2 := parsePath(f.Of)
		switch {
		case !textOK(f.Label, 1, 40) || !textOK(f.Is, 0, 40):
			return errors.New("a number needs a label of at most 40 characters")
		case err != nil || err2 != nil:
			return errors.New("not a place in the answer")
		case f.From < 0 || f.From >= requests:
			return errors.New("no such request")
		case f.Op != opValue && f.Op != opCount && f.Op != opSum:
			return errors.New("a number is a value, a count or a sum")
		case !slices.Contains(cardFormats, f.Format):
			return errors.New("not a format")
		}
	}
	return nil
}

var (
	inputRe      = lazyre.New(`^[a-z][a-z0-9_]{0,19}$`)
	headerNameRe = lazyre.New(`^[A-Za-z0-9-]{1,60}$`)
	// Headers that say where a request goes or how it is read are not the user's.
	fixedHeaders = map[string]bool{"Host": true, "Connection": true, "Content-Length": true, "Transfer-Encoding": true, "Upgrade": true, "Te": true, "Trailer": true, "Proxy-Authorization": true, "Proxy-Connection": true, "Expect": true}
)

// ParseCard reads and checks a saved card. nil means that there is none.
func ParseCard(b []byte) (*Card, error) {
	if len(b) == 0 || string(b) == "null" || string(b) == `""` {
		return nil, nil
	}
	var c Card
	if len(b) > 16<<10 || decodeStrict(b, &c) != nil {
		return nil, errors.New("not a card")
	}
	if c.URL != "" && ValidURL(c.URL) != nil {
		return nil, errors.New("the card's address is not one")
	}
	if c.Every != 0 && (c.Every < 30 || c.Every > 86400) {
		return nil, errors.New("a card is read every 30 seconds to once a day")
	}
	if len(c.Inputs) > 6 {
		return nil, errors.New("not a card")
	}
	for id, v := range c.Inputs {
		if !inputRe.MatchString(id) || !textOK(v, 0, 200) {
			return nil, errors.New("not a card")
		}
	}
	if c.App == cardCustom {
		if !strings.HasPrefix(c.Path, "/") || len(c.Path) > 1024 || !textOK(c.Path, 1, 1024) || strings.Contains(c.Path, "#") {
			return nil, errors.New("the card's path must start with /")
		}
		if len(c.Headers) > maxCardHeader {
			return nil, errors.New("at most 5 headers")
		}
		for i, h := range c.Headers {
			if !headerNameRe.MatchString(h) || fixedHeaders[http.CanonicalHeaderKey(h)] {
				return nil, errors.New("this header cannot be set")
			}
			c.Headers[i] = http.CanonicalHeaderKey(h)
		}
		return &c, checkFields(c.Fields, 1)
	}
	if c.Path != "" || len(c.Headers) > 0 || len(c.Fields) > 0 {
		return nil, errors.New("not a card")
	}
	if c.App == cardContainer {
		return &c, nil
	}
	all, err := loadCards()
	if err != nil {
		return nil, err
	}
	a, ok := all[c.App]
	if !ok || a.Status != "" {
		return nil, errors.New("there is no card for this app")
	}
	for id := range c.Inputs {
		i := slices.IndexFunc(a.Inputs, func(in CardInput) bool { return in.ID == id })
		if i < 0 || a.Inputs[i].Secret {
			return nil, errors.New("not a card") // a key is not saved here
		}
	}
	return &c, nil
}

// app is the data file a card runs: a built-in one, or one made of the
// user's fields.
func (c *Card) app() (*CardApp, error) {
	if c.App != cardCustom {
		all, err := loadCards()
		if err != nil {
			return nil, err
		}
		if a := all[c.App]; a != nil {
			return a, nil
		}
		return nil, errors.New("no such card")
	}
	a := &CardApp{ID: cardCustom, Requests: []CardRequest{{Path: c.Path}}, Fields: c.Fields, Every: c.Every, Headers: header{}}
	for _, h := range c.Headers {
		a.Headers[h] = "{" + h + "}"
		a.Inputs = append(a.Inputs, CardInput{ID: h, Secret: true})
	}
	return a, nil
}

// Origin is the scheme, host and port of an address, always with the port.
func Origin(raw string) string {
	a, err := store.SplitAddress(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(a.Scheme) + "://" + strings.ToLower(joinHost(a.Host)) + ":" + strconv.Itoa(portOf(a))
}

func joinHost(h string) string {
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

// Reasons why a card has no new numbers.
const (
	cardNoKey     = "no_key"
	cardMoved     = "key_moved"    // the key is for another address
	cardRefused   = "unauthorized" // 401, 403: the key is wrong or may not read this
	cardStatus    = "status"       // another answer than 200
	cardNotJSON   = "not_json"
	cardNoField   = "no_field" // the answer has not what the card looks for
	cardTooBig    = "too_big"
	cardRedirect  = "redirect"
	cardNotLinked = "no_url"
)

// CardValue is one number; None when the answer had none.
type CardValue struct {
	N    float64 `json:"n"`
	None bool    `json:"none,omitempty"`
}

// CardState is what the page shows.
type CardState struct {
	Values []CardValue `json:"values,omitempty"`
	At     int64       `json:"at,omitempty"`     // Unix ms of the values
	Reason string      `json:"reason,omitempty"` // why the last try gave none
	Code   int         `json:"code,omitempty"`
	Plain  bool        `json:"plain,omitempty"` // a key goes over http outside this machine
}

type cardError struct {
	reason string
	code   int
}

func (e *cardError) Error() string { return e.reason }

func failCard(reason string, code int) error { return &cardError{reason, code} }

// session is what a login gave, kept in memory only.
type session struct {
	origin string
	values map[string]string
	cookie string
}

// cardRun is one reading of one card.
type cardRun struct {
	p      *prober
	app    *CardApp
	base   string // scheme, host, port and path without a last slash
	vars   map[string]string
	sess   *session
	client *http.Client
}

var varRe = lazyre.New(`\{([A-Za-z][A-Za-z0-9_-]{0,59})\}`)

// fill puts the inputs into a template; enc is applied to each value.
func (r *cardRun) fill(s string, enc func(string) string) (string, bool) {
	ok := true
	out := varRe.ReplaceAllStringFunc(s, func(m string) string {
		name := m[1 : len(m)-1]
		v, have := r.vars[name]
		if !have && r.sess != nil {
			v, have = r.sess.values[name]
		}
		if !have {
			ok = false
		}
		return enc(v)
	})
	return out, ok
}

func asIs(s string) string { return s }

// reply is what is left of an answer once its body is read.
type reply struct {
	StatusCode int
	Header     http.Header
	Cookies    []*http.Cookie
}

// do sends one request. The keys go nowhere but to base: a redirect is an
// answer, not a way.
func (r *cardRun) do(ctx context.Context, method, path string, body []byte, ctype string, extra http.Header) (reply, []byte, error) {
	raw := r.base + path
	if ValidURL(raw) != nil {
		return reply{}, nil, failCard(cardNotLinked, 0)
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, bytes.NewReader(body))
	if err != nil {
		return reply{}, nil, failCard(cardNotLinked, 0)
	}
	req.Header = extra.Clone()
	req.Header.Set("User-Agent", "Hearth")
	req.Header.Set("Accept", "application/json")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if r.sess != nil && r.sess.cookie != "" {
		req.Header.Set("Cookie", r.sess.cookie)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		a := answer{}
		a.failed(err)
		return reply{}, nil, failCard(a.Fail, 0)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxCardBody+1))
	switch {
	case err != nil:
		return reply{}, nil, failCard(failTimeout, 0)
	case len(b) > maxCardBody:
		return reply{}, nil, failCard(cardTooBig, 0)
	}
	return reply{StatusCode: resp.StatusCode, Header: resp.Header, Cookies: resp.Cookies()}, b, nil
}

func statusError(code int) error {
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return failCard(cardRefused, code)
	case code >= 300 && code < 400:
		return failCard(cardRedirect, code)
	case code < 200 || code >= 300:
		return failCard(cardStatus, code)
	}
	return nil
}

func parseAnswer(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, failCard(cardNotJSON, 0)
	}
	return v, nil
}

func (r *cardRun) login(ctx context.Context) error {
	l := r.app.Login
	var body []byte
	ctype := "application/json"
	if l.Form != nil {
		q := url.Values{}
		for k, v := range l.Form {
			v, _ = r.fill(v, asIs)
			q.Set(k, v)
		}
		body, ctype = []byte(q.Encode()), "application/x-www-form-urlencoded"
	} else {
		m := map[string]string{}
		for k, v := range l.JSON {
			m[k], _ = r.fill(v, asIs)
		}
		body, _ = json.Marshal(m)
	}
	r.sess = nil
	resp, b, err := r.do(ctx, http.MethodPost, l.Path, body, ctype, http.Header{})
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusBadRequest {
		return failCard(cardRefused, resp.StatusCode)
	}
	if err := statusError(resp.StatusCode); err != nil {
		return err
	}
	s := &session{values: map[string]string{}}
	if len(l.Take) > 0 {
		var v any
		for name, path := range l.Take {
			if key, ok := strings.CutPrefix(path, "line:"); ok { // "Auth=…" in a line of its own
				v, path = lineValues(b), key
			} else if v, err = parseAnswer(b); err != nil {
				return err
			}
			steps, _ := parsePath(path)
			got, _ := walk(v, steps)
			if len(got) == 0 || validKey(scalar(got[0])) != nil {
				return failCard(cardRefused, resp.StatusCode)
			}
			s.values[name] = scalar(got[0])
		}
	}
	if l.Cookies {
		var parts []string
		for _, c := range resp.Cookies {
			parts = append(parts, c.Name+"="+c.Value)
		}
		if len(parts) == 0 || len(parts) > 10 {
			return failCard(cardRefused, resp.StatusCode) // the app says so in words, with 200
		}
		s.cookie = strings.Join(parts, "; ")
	}
	r.sess = s
	return nil
}

// lineValues reads an answer of lines like "Auth=…".
func lineValues(b []byte) any {
	out := map[string]any{}
	for line := range strings.Lines(string(b)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && len(out) < 20 {
			out[k] = v
		}
	}
	return out
}

func (r *cardRun) headers() (http.Header, error) {
	h := http.Header{}
	for name, tmpl := range r.app.Headers {
		v, ok := r.fill(tmpl, asIs)
		if !ok {
			if opt := r.optional(tmpl); opt {
				continue
			}
			return nil, failCard(cardNoKey, 0)
		}
		if user, isBasic := strings.CutPrefix(v, "Basic "); isBasic {
			v = "Basic " + base64.StdEncoding.EncodeToString([]byte(user))
		}
		h.Set(name, v)
	}
	return h, nil
}

// optional tells whether a header may be left out: it needs an input that
// the app works without.
func (r *cardRun) optional(tmpl string) bool {
	for _, m := range varRe.FindAllStringSubmatch(tmpl, 10) {
		for _, in := range r.app.Inputs {
			if in.ID == m[1] && in.Opt {
				return true
			}
		}
	}
	return false
}

func (r *cardRun) one(ctx context.Context, q CardRequest) (any, http.Header, error) {
	path, ok := r.fill(q.Path, url.PathEscape)
	if !ok {
		return nil, nil, failCard(cardNoKey, 0)
	}
	h, err := r.headers()
	if err != nil {
		return nil, nil, err
	}
	method, ctype := http.MethodGet, ""
	if q.Post != "" {
		method, ctype = http.MethodPost, "application/json"
	}
	resp, b, err := r.do(ctx, method, path, []byte(q.Post), ctype, h)
	if err == nil && q.Echo != "" && resp.StatusCode == http.StatusConflict {
		if v := resp.Header.Get(q.Echo); validKey(v) == nil {
			h.Set(q.Echo, v)
			resp, b, err = r.do(ctx, method, path, []byte(q.Post), ctype, h)
		}
	}
	if err != nil {
		return nil, nil, err
	}
	if err := statusError(resp.StatusCode); err != nil {
		return nil, nil, err
	}
	v, err := parseAnswer(b)
	return v, resp.Header, err
}

// read runs the card once.
func (r *cardRun) read(ctx context.Context) ([]CardValue, error) {
	if l := r.app.Login; l != nil {
		if _, ok := r.vars[l.Unless]; l.Unless == "" || ok {
			fresh := r.sess == nil
			if fresh {
				if err := r.login(ctx); err != nil {
					return nil, err
				}
			}
			out, err := r.numbers(ctx)
			var ce *cardError
			if !fresh && errors.As(err, &ce) && ce.reason == cardRefused { // the session ended
				if err := r.login(ctx); err != nil {
					return nil, err
				}
				return r.numbers(ctx)
			}
			return out, err
		}
	}
	return r.numbers(ctx)
}

func (r *cardRun) numbers(ctx context.Context) ([]CardValue, error) {
	answers := make([]any, len(r.app.Requests))
	heads := make([]http.Header, len(r.app.Requests))
	for i, q := range r.app.Requests {
		var err error
		if answers[i], heads[i], err = r.one(ctx, q); err != nil {
			return nil, err
		}
	}
	return pickFields(r.app.Fields, answers, heads)
}

// pickFields fills the fields; it fails when not one of them is there.
func pickFields(fields []CardField, answers []any, heads []http.Header) ([]CardValue, error) {
	out := make([]CardValue, len(fields))
	some := false
	for i, f := range fields {
		var n float64
		var ok bool
		if f.Header != "" {
			n, ok = number(heads[f.From].Get(f.Header))
		} else {
			n, ok = pick(answers[f.From], f.Path, f.Op, f.Is)
		}
		if ok && f.Of != "" {
			whole, ok2 := pick(answers[f.From], f.Of, f.Op, f.Is)
			if ok = ok2; ok {
				if whole == 0 {
					n = 0
				} else {
					n = n / whole * 100
				}
			}
		}
		if f.Scale != 0 {
			n *= f.Scale
		}
		out[i] = CardValue{N: n, None: !ok}
		some = some || ok
	}
	if !some {
		return nil, failCard(cardNoField, 0)
	}
	return out, nil
}

// cardBase is where a card's API is: the address without the page's own path.
func cardBase(app *CardApp, raw string) (string, error) {
	a, err := store.SplitAddress(raw)
	if err != nil || !isWeb(a.Scheme) {
		return "", failCard(cardNotLinked, 0)
	}
	if i := strings.IndexAny(a.Path, "?#"); i >= 0 {
		a.Path = a.Path[:i]
	}
	a.Path = strings.TrimRight(a.Path, "/")
	for _, s := range app.Strip {
		if p, ok := strings.CutSuffix(a.Path, s); ok {
			a.Path = strings.TrimRight(p, "/")
			break
		}
	}
	return a.String(), nil
}
