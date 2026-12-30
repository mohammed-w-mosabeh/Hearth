// Package restore is hearthd's side of restore points (docs/specs/plus.md C3,
// SECURITY S31): it asks the broker, works out what an update would change,
// notices when something stopped working after one, and registers the actions.
package restore

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// Config is what the service needs.
type Config struct {
	Broker interface {
		Call(ctx context.Context, method string, params, out any) error
	}
	// Plan says what a package action would do.
	Plan func(ctx context.Context, op, target string) (actions.Plan, error)
	// Metered reports whether the network counts its data.
	Metered func(ctx context.Context) bool
	// Active reports whether a system unit runs.
	Active func(ctx context.Context, unit string) bool
	Notify func(ctx context.Context, summary, body string)
	// DpkgLog tells when packages changed, default /var/log/dpkg.log.
	DpkgLog string
	Proc    string // default /proc
	Now     func() time.Time
	Log     *slog.Logger
}

// Service answers the page.
type Service struct {
	cfg Config

	mu     sync.Mutex
	newest *points.Brief // whose update was looked at last
	cut    bool          // going back to a full point was cut off
}

// New makes the service.
func New(cfg Config) *Service {
	cfg.DpkgLog = cmp.Or(cfg.DpkgLog, "/var/log/dpkg.log")
	cfg.Proc = cmp.Or(cfg.Proc, "/proc")
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{cfg: cfg}
}

// AskOver is how much is fetched for a point without a question.
const AskOver = 200 << 20

// How long the broker's units may take, with some time to answer.
const (
	makeWait     = time.Hour
	planWait     = 6 * time.Minute
	rollbackWait = 75 * time.Minute
)

// shownFor is how long trouble after an update stays on Home.
const shownFor = 7 * 24 * time.Hour

var (
	idRe    = lazyre.New(`^\d{8}T\d{6}Z-[0-9a-f]{6}$`)
	hashRe  = lazyre.New(`^[0-9a-f]{64}$`)
	errBad  = errors.New("the request is not valid")
	errNone = errors.New("nothing would change")
)

// Made is the answer to a wish for a point.
type Made struct {
	ID      string       `json:"id,omitempty"`
	Saved   int          `json:"saved"`
	Not     int          `json:"not"`
	Need    *points.Need `json:"need,omitempty"` // then nothing was made yet
	Metered bool         `json:"metered"`
}

// Wish asks for a point. Op and Target are those of the package action that
// comes next; without them the point is made for its own sake, before all
// updates that wait.
type Wish struct {
	Op       string `json:"op"`
	Target   string `json:"target"`
	Download string `json:"download"`
}

// Create makes a light point. Up to AskOver is fetched without a question,
// and nothing at all where the network counts its data.
func (s *Service) Create(ctx context.Context, w Wish) (*Made, error) {
	if !slices.Contains([]string{points.Ask, points.Yes, points.No}, w.Download) {
		return nil, errBad
	}
	ctx, cancel := context.WithTimeout(ctx, makeWait)
	defer cancel()
	trigger, op, target := points.ByUpdate, w.Op, w.Target
	switch {
	case op == "" && target == "":
		trigger, op, target = points.ByHand, "update-all", "all"
	case op == "update-all" && target == "all":
	case op == "update" && (safeexec.DebPackageArch(target) == nil || safeexec.DebPackage(target) == nil):
	default:
		return nil, errBad
	}
	names := []string{}
	plan, err := s.cfg.Plan(ctx, op, target)
	switch {
	case err == nil:
		for _, i := range plan.Items {
			if safeexec.DebPackageArch(i.ID) == nil {
				names = append(names, i.ID)
			}
		}
	case trigger == points.ByUpdate:
		return nil, err
	}
	if len(names) == 0 && trigger == points.ByUpdate {
		return nil, errNone
	}
	out := &Made{Metered: s.cfg.Metered(ctx)}
	req := points.Request{Trigger: trigger, Packages: names, Download: w.Download}
	var res points.Result
	if err := s.cfg.Broker.Call(ctx, "restore.create", req, &res); err != nil {
		return nil, err
	}
	if res.Need != nil && !out.Metered && res.Need.Bytes <= AskOver {
		req.Download, res = points.Yes, points.Result{}
		if err := s.cfg.Broker.Call(ctx, "restore.create", req, &res); err != nil {
			return nil, err
		}
	}
	out.ID, out.Saved, out.Not, out.Need = res.ID, res.Saved, res.Not, res.Need
	return out, nil
}

// List is every point, with what is on and how much room there is.
func (s *Service) List(ctx context.Context) (*points.List, error) {
	var l points.List
	if err := s.cfg.Broker.Call(ctx, "restore.list", nil, &l); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newest = nil
	for i := range l.Points {
		if l.Points[i].After != nil {
			s.newest = &l.Points[i]
			break
		}
	}
	return &l, nil
}

// Attention is what stopped working after the last update, for Home.
type Attention struct {
	Point   string           `json:"point,omitempty"`
	Trouble []points.Trouble `json:"trouble"`
	Cut     bool             `json:"cut,omitempty"` // going back was cut off: it has to be finished
}

// Attention leaves out what works again by now.
func (s *Service) Attention(ctx context.Context) Attention {
	s.mu.Lock()
	p, cut := s.newest, s.cut
	s.mu.Unlock()
	out := Attention{Trouble: []points.Trouble{}, Cut: cut}
	if p == nil || p.After.Health.OK || s.cfg.Now().Sub(time.UnixMilli(p.After.Time)) > shownFor {
		return out
	}
	for _, t := range p.After.Health.Trouble {
		switch t.Kind {
		case "failed", "stopped", "display":
			if s.cfg.Active(ctx, t.Unit) {
				continue
			}
		case "port":
			if points.Listens(s.cfg.Proc, t.Port) {
				continue
			}
		}
		out.Trouble = append(out.Trouble, t)
	}
	if len(out.Trouble) > 0 {
		out.Point = p.ID
	}
	return out
}

const (
	pollEvery = 30 * time.Second
	settleFor = 10 * time.Minute // an update that ends no check within that has none
)

// Watch waits for changes of packages, whoever makes them, and tells the user
// when something stopped working after one. It asks the broker only then.
func (s *Service) Watch(ctx context.Context) {
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	seen, until := s.logTime(), time.Time{}
	told, first := "", true
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := s.cfg.Now()
		if t := s.logTime(); t != seen {
			seen, until = t, now.Add(settleFor)
		}
		if !first && now.After(until) {
			continue
		}
		l, err := s.List(ctx)
		if err != nil {
			s.cfg.Log.Debug("restore points: list", "err", err)
			first = false
			continue
		}
		id := s.troubled()
		if first {
			first, told = false, id // it was told before hearthd started
			if f, err := s.fulls(ctx); err == nil && f.Restoring != nil {
				s.cfg.Notify(ctx, "Going back to a restore point was cut off", "Open Hearth, Restore points, to finish it before anything else.")
			}
			continue
		}
		if l.Open {
			until = now.Add(settleFor)
			continue
		}
		if id != "" && id != told {
			told = id
			a := s.Attention(ctx)
			if n := len(a.Trouble); n > 0 {
				s.cfg.Notify(ctx, summary(a.Trouble), "Open Hearth, Restore points, to see why and to go back.")
			}
		}
	}
}

func (s *Service) troubled() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.newest == nil || s.newest.After.Health.OK {
		return ""
	}
	return s.newest.ID
}

func (s *Service) logTime() int64 {
	fi, err := os.Stat(s.cfg.DpkgLog)
	if err != nil {
		return 0
	}
	return fi.ModTime().UnixNano() ^ fi.Size()
}

func summary(l []points.Trouble) string {
	names := []string{}
	for _, t := range l {
		if t.Unit != "" && !slices.Contains(names, t.Unit) {
			names = append(names, t.Unit)
		}
	}
	switch len(names) {
	case 0:
		return "Something stopped working after an update"
	case 1:
		return names[0] + " stopped working after an update"
	}
	return strconv.Itoa(len(names)) + " services stopped working after an update: " + strings.Join(names[:min(len(names), 5)], ", ")
}

func (s *Service) preview(ctx context.Context, id string, include []string) (*points.Plan, error) {
	ctx, cancel := context.WithTimeout(ctx, planWait)
	defer cancel()
	var p points.Plan
	if err := s.cfg.Broker.Call(ctx, "restore.preview", points.RollbackRequest{Point: id, Include: include}, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func validInclude(l []string) bool {
	return len(l) <= 1000 && !slices.ContainsFunc(l, func(n string) bool { return safeexec.DebPackageArch(n) != nil })
}

// Register adds the routes.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	s.registerFull(mux)
	mux.HandleFunc("GET /api/v1/restore", s.reply(func(r *http.Request) (any, error) { return s.List(r.Context()) }))
	mux.HandleFunc("GET /api/v1/restore/attention", s.reply(func(r *http.Request) (any, error) { return s.Attention(r.Context()), nil }))
	mux.HandleFunc("GET /api/v1/restore/points/{id}", s.reply(func(r *http.Request) (any, error) {
		if !idRe.MatchString(r.PathValue("id")) {
			return nil, errBad
		}
		var p points.Point
		return &p, s.cfg.Broker.Call(r.Context(), "restore.read", map[string]string{"id": r.PathValue("id")}, &p)
	}))
	mux.HandleFunc("POST /api/v1/restore/points", s.reply(func(r *http.Request) (any, error) {
		var w Wish
		if err := body(r, &w); err != nil {
			return nil, err
		}
		return s.Create(r.Context(), w)
	}))
	// After an update that no hook of apt noticed.
	mux.HandleFunc("POST /api/v1/restore/check", s.reply(func(r *http.Request) (any, error) {
		return map[string]bool{"ok": true}, s.cfg.Broker.Call(r.Context(), "restore.check", nil, nil)
	}))
	// A POST, since it starts a simulation and may name many packages.
	mux.HandleFunc("POST /api/v1/restore/points/{id}/preview", s.reply(func(r *http.Request) (any, error) {
		var v struct {
			Include []string `json:"include"`
		}
		if err := body(r, &v); err != nil {
			return nil, err
		}
		if !idRe.MatchString(r.PathValue("id")) || !validInclude(v.Include) {
			return nil, errBad
		}
		return s.preview(r.Context(), r.PathValue("id"), v.Include)
	}))
}

func body(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 128<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.More() {
		return errBad
	}
	return nil
}

func (s *Service) reply(do func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := do(r)
		status := http.StatusOK
		if err != nil {
			var code string
			status, code = failure(err)
			if status == http.StatusInternalServerError {
				s.cfg.Log.Warn("restore points: request failed", "path", r.Pattern, "err", err)
			}
			v = map[string]string{"error": err.Error(), "code": code}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
}

func failure(err error) (int, string) {
	var be *broker.Error
	var ae *actions.Error
	switch {
	case errors.Is(err, errBad):
		return http.StatusBadRequest, "bad"
	case errors.Is(err, errNone):
		return http.StatusConflict, "nothing"
	case errors.Is(err, broker.ErrNotMember):
		return http.StatusForbidden, "not_member"
	case errors.Is(err, broker.ErrUnavailable):
		return http.StatusServiceUnavailable, "no_broker"
	case errors.As(err, &ae):
		return ae.Status, "plan"
	case errors.As(err, &be):
		switch be.Code {
		case broker.CodeUnauthorized:
			return http.StatusForbidden, "refused"
		case broker.CodeNotFound:
			return http.StatusNotFound, "gone"
		case broker.CodeConflict:
			return http.StatusConflict, "busy"
		case broker.CodeBadParams:
			return http.StatusBadRequest, "bad"
		}
	}
	return http.StatusInternalServerError, "failed"
}
