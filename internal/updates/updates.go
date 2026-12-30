// Package updates is hearthd's side of "Updates explained" (docs/specs/plus.md
// C2, SECURITY S30). The looking is done by workers of low priority
// (internal/updwhy); this side starts them, adds what only hearthd knows, and
// answers the page.
package updates

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/posture"
	"github.com/mohammed-w-mosabeh/hearth/internal/updwhy"
)

// Config is what the service needs.
type Config struct {
	Run func(ctx context.Context, j pkgs.Job) (string, error) // a command as the user
	Exe string                                                // hearthd itself, for its workers
	Dir string                                                // hearthd's own, below the data folder
	// Refresh has the system fetch the lists of all sources.
	Refresh func(ctx context.Context) error
	Broker  interface {
		Call(ctx context.Context, method string, params, out any) error
	}
	// Last returns when an action last succeeded on one of targets.
	Last func(ctx context.Context, action string, targets ...string) (time.Time, error)
	// Active reports whether a system unit runs.
	Active  func(ctx context.Context, unit string) bool
	Restart func(ctx context.Context) posture.Restart
	// Owners maps paths to the packages that ship them.
	Owners func(paths []string) (map[string]string, error)
	// Metered reports whether the network counts its data, and whether
	// Hissa holds updates back because of it.
	Metered func(ctx context.Context) (metered, held bool)
	Archive string // apt's cache, default /var/cache/apt/archives
	Root    string // for tests
	Log     *slog.Logger
}

// Service answers the page.
type Service struct {
	cfg Config

	work sync.Mutex // one worker at a time
	mu   sync.Mutex
	last *updwhy.Look
	// stamp is what the system looked like at the last look.
	stamp string
	news  sync.Mutex // one changelog at a time
}

const (
	workerMemory = 400 << 20
	lookFor      = 4 * time.Minute
	checkFor     = 8 * time.Minute
	staleAfter   = 6 * time.Hour
	maxAnswer    = 16 << 20
)

// New makes the service. A look from before a restart is shown until the
// next one.
func New(cfg Config) *Service {
	cfg.Archive = cmp.Or(cfg.Archive, "/var/cache/apt/archives")
	s := &Service{cfg: cfg}
	if l, err := s.readLook(); err == nil {
		s.last = l
	}
	return s
}

func (s *Service) readLook() (*updwhy.Look, error) {
	var l updwhy.Look
	if err := readJSON(filepath.Join(s.cfg.Dir, updwhy.LookFile), &l); err != nil {
		return nil, err
	}
	return &l, nil
}

func readJSON(name string, v any) error {
	fi, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxAnswer {
		return errors.New("not an answer")
	}
	b, err := os.ReadFile(name) // #nosec G304 -- hearthd's own folder
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// stampOf changes when anything the look read has changed.
func (s *Service) stampOf() string {
	var b strings.Builder
	for _, n := range []string{"/var/lib/dpkg/status", "/var/lib/apt/lists", "/var/lib/apt/lists/partial", "/etc/apt/sources.list", "/etc/apt/sources.list.d",
		"/etc/apt/preferences", "/etc/apt/preferences.d", "/etc/apt/apt.conf.d"} {
		if fi, err := os.Stat(filepath.Join(s.cfg.Root, n)); err == nil {
			b.WriteString(strconv.FormatInt(fi.ModTime().UnixNano(), 36))
		}
		b.WriteByte(' ')
	}
	return b.String()
}

func (s *Service) worker(ctx context.Context, desc string, wait time.Duration, args ...string) error {
	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	_, err := s.cfg.Run(ctx, pkgs.Job{Desc: desc, Path: s.cfg.Exe, Argv: append([]string{"hearthd"}, args...), Dir: s.cfg.Dir, Background: true, MaxMemory: workerMemory, Stop: true})
	return err
}

// look runs the worker unless nothing has changed since the last look.
func (s *Service) look(ctx context.Context, force bool) error {
	s.work.Lock()
	defer s.work.Unlock()
	return s.lookLocked(ctx, force)
}

func (s *Service) lookLocked(ctx context.Context, force bool) error {
	stamp := s.stampOf()
	s.mu.Lock()
	fresh := s.last != nil && s.stamp == stamp && time.Since(time.UnixMilli(s.last.Time)) < staleAfter
	s.mu.Unlock()
	if fresh && !force {
		return nil
	}
	if err := s.worker(ctx, "Look at the updates", lookFor, "updates-look"); err != nil {
		return err
	}
	l, err := s.readLook()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.last, s.stamp = l, stamp
	s.mu.Unlock()
	return nil
}

// Summary counts what the waiting updates bring.
type Summary struct {
	Updates  int   `json:"updates"`
	Security int   `json:"security"`
	Services int   `json:"services"` // updates that restart a running service
	Reboot   int   `json:"reboot"`
	Major    int   `json:"major"`
	Size     int64 `json:"size"`
	Disk     int64 `json:"disk"`
}

// View is what the page shows.
type View struct {
	updwhy.Look
	Ready   bool    `json:"ready"` // there has been a look
	Stale   bool    `json:"stale"`
	Metered bool    `json:"metered"`
	Summary Summary `json:"summary"`
}

// View returns the last look with what hearthd knows itself.
func (s *Service) View(ctx context.Context) View {
	s.mu.Lock()
	last, stamp := s.last, s.stamp
	s.mu.Unlock()
	metered, held := s.cfg.Metered(ctx)
	if last == nil {
		v := View{Stale: true, Metered: metered}
		v.Updates, v.Reasons, v.Findings, v.Sources = []updwhy.Update{}, []updwhy.Reason{}, []updwhy.Finding{}, []updwhy.Source{}
		return v
	}
	v := View{Look: *last, Ready: true, Metered: metered}
	v.Stale = stamp != s.stampOf() || time.Since(time.UnixMilli(last.Time)) >= staleAfter
	v.Updates, v.Reasons, v.Findings = slices.Clone(last.Updates), slices.Clone(last.Reasons), slices.Clone(last.Findings)

	active := map[string]bool{}
	runs := func(unit string) bool {
		on, ok := active[unit]
		if !ok && len(active) < 200 {
			on = s.cfg.Active(ctx, unit)
			active[unit] = on
		}
		return on
	}
	for i := range v.Updates {
		u := &v.Updates[i]
		on := []string{}
		for _, n := range u.Services {
			if runs(n) {
				on = append(on, n)
			}
		}
		u.Services = on
		v.Summary.Updates++
		v.Summary.Size += max(u.Size, 0)
		v.Summary.Disk += u.Disk
		count(&v.Summary.Security, u.Security)
		count(&v.Summary.Services, len(on) > 0)
		count(&v.Summary.Reboot, u.Reboot)
		count(&v.Summary.Major, u.Major)
	}
	for i := range v.Reasons {
		if r := &v.Reasons[i]; r.Kind == updwhy.WhyHeld {
			if at, err := s.cfg.Last(ctx, "package.hold", r.Name, r.Name+":"+r.Arch); err == nil && !at.IsZero() {
				r.Since = at.UnixMilli()
			}
		}
	}
	if held {
		v.Findings = append(v.Findings, updwhy.Finding{Kind: updwhy.FindMetered, Severity: "info"})
	}
	s.restarts(ctx, &v)
	s.lastRun(ctx, &v)
	rank := map[string]int{"crit": 0, "warn": 1, "info": 2}
	slices.SortStableFunc(v.Findings, func(a, b updwhy.Finding) int { return cmp.Compare(rank[a.Severity], rank[b.Severity]) })
	return v
}

func count(n *int, yes bool) {
	if yes {
		*n++
	}
}

// restarts adds the packages whose old version still runs.
func (s *Service) restarts(ctx context.Context, v *View) {
	r := s.cfg.Restart(ctx)
	if r.Reboot {
		v.Findings = append(v.Findings, updwhy.Finding{Kind: updwhy.FindReboot, Severity: "warn", Items: r.Packages})
	}
	if len(r.Services) == 0 {
		return
	}
	v.Findings = append(v.Findings, updwhy.Finding{Kind: updwhy.FindRestart, Severity: "warn", Items: r.Services, Count: len(r.Services)})
	paths := []string{}
	for _, u := range r.Services {
		paths = append(paths, "/usr/lib/systemd/system/"+u, "/lib/systemd/system/"+u)
	}
	owners, err := s.cfg.Owners(paths)
	if err != nil {
		return
	}
	by := map[string][]string{}
	for p, pkg := range owners {
		name, _, _ := strings.Cut(pkg, ":")
		if u := filepath.Base(p); !slices.Contains(by[name], u) {
			by[name] = append(by[name], u)
		}
	}
	late := []updwhy.Reason{}
	for name, units := range by {
		if slices.ContainsFunc(v.Reasons, func(o updwhy.Reason) bool { return o.Name == name }) || slices.ContainsFunc(v.Updates, func(o updwhy.Update) bool { return o.Name == name }) {
			continue // it has a reason of its own
		}
		slices.Sort(units)
		late = append(late, updwhy.Reason{Name: name, Kind: updwhy.WhyRestart, Services: units})
	}
	slices.SortFunc(late, func(a, b updwhy.Reason) int { return cmp.Compare(a.Name, b.Name) })
	v.Reasons = append(v.Reasons, late...)
}

// lastRun adds how unattended-upgrades fared.
func (s *Service) lastRun(ctx context.Context, v *View) {
	if !v.Unattended.Installed {
		return
	}
	var r *updwhy.Run
	if err := s.cfg.Broker.Call(ctx, "updates.unattended", nil, &r); err != nil || r == nil {
		return
	}
	v.Unattended.Last = r
	if r.Failed {
		v.Findings = append(v.Findings, updwhy.Finding{Kind: updwhy.FindAutoFailed, Severity: "warn", Time: r.Time, Items: r.Lines})
	}
}

// ErrMetered is the answer when something would be fetched on a network that
// counts its data, and the user has not said to do it anyway.
var ErrMetered = errors.New("this network counts its data")

func (s *Service) may(ctx context.Context, anyway bool) error {
	if anyway {
		return nil
	}
	if metered, _ := s.cfg.Metered(ctx); metered {
		return ErrMetered
	}
	return nil
}

// Check asks every source over the network, then looks again.
func (s *Service) Check(ctx context.Context, disabled, anyway bool) error {
	if err := s.may(ctx, anyway); err != nil {
		return err
	}
	s.work.Lock()
	defer s.work.Unlock()
	return s.check(ctx, disabled)
}

func (s *Service) check(ctx context.Context, disabled bool) error {
	arg := "sources"
	if disabled {
		arg = "all"
	}
	if err := s.worker(ctx, "Ask the package sources", checkFor, "updates-check", arg); err != nil {
		return err
	}
	return s.lookLocked(ctx, true)
}

// Register adds the page's routes.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/updates", func(w http.ResponseWriter, r *http.Request) { s.answer(w, r, nil) })
	mux.HandleFunc("POST /api/v1/updates/look", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Force bool `json:"force"`
		}
		if !decode(w, r, &q) {
			return
		}
		s.answer(w, r, s.look(r.Context(), q.Force))
	})
	mux.HandleFunc("POST /api/v1/updates/check", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Disabled bool `json:"disabled"`
			Anyway   bool `json:"anyway"`
		}
		if !decode(w, r, &q) {
			return
		}
		s.answer(w, r, s.Check(r.Context(), q.Disabled, q.Anyway))
	})
	mux.HandleFunc("POST /api/v1/updates/news", s.handleNews)
}

func (s *Service) answer(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, s.View(r.Context()))
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrMetered):
		refuse(w, http.StatusConflict, "nothing was fetched, because this network counts its data")
	case errors.Is(err, errUnknown):
		refuse(w, http.StatusNotFound, "this update is not waiting any more")
	default:
		s.cfg.Log.Warn("updates: a look failed", "err", err)
		refuse(w, http.StatusServiceUnavailable, "the updates could not be read")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil || d.More() {
		refuse(w, http.StatusBadRequest, "the request is not valid")
		return false
	}
	return true
}

func refuse(w http.ResponseWriter, status int, why string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": why})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// RegisterActions adds updates/refresh and updates/repair.
func (s *Service) RegisterActions(reg *actions.Registry) {
	plain := func(r actions.Request, allowed ...string) error {
		if r.Target != "all" {
			return errors.New("the target must be all")
		}
		for k, v := range r.Params {
			if !slices.Contains(allowed, k) || v != "true" {
				return errors.New("unknown param")
			}
		}
		return nil
	}
	reg.Register(actions.Action{Kind: "updates", Name: "refresh", Risk: actions.Safe,
		Validate: func(r actions.Request) error { return plain(r, "anyway") },
		Plan: func(context.Context, actions.Request) (actions.Plan, error) {
			return actions.Plan{Summary: "fetch the lists of all package sources", Items: []actions.Item{{ID: "all", Name: "all"}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			if err := s.may(ctx, r.Params["anyway"] == "true"); err != nil {
				return actions.Result{}, actions.Errorf(http.StatusConflict, "%s", "nothing was fetched, because this network counts its data")
			}
			err := s.cfg.Refresh(ctx)
			s.work.Lock()
			defer s.work.Unlock()
			// PackageKit does not say which source is in trouble; asking them
			// one by one does.
			if cerr := s.check(ctx, false); cerr != nil {
				s.cfg.Log.Warn("updates: the sources could not be asked", "err", cerr)
				if err == nil {
					err = cerr
				}
			}
			if err != nil {
				return actions.Result{Failed: []actions.Blocked{{Item: actions.Item{ID: "all", Name: "all"}, Reason: "sources"}}, Blocked: []actions.Blocked{}}, nil
			}
			return actions.Result{Done: 1, Failed: []actions.Blocked{}, Blocked: []actions.Blocked{}}, nil
		}})
	reg.Register(actions.Action{Kind: "updates", Name: "repair", Risk: actions.Destructive,
		Validate: func(r actions.Request) error { return plain(r) },
		Plan: func(ctx context.Context, _ actions.Request) (actions.Plan, error) {
			p := actions.Plan{Summary: "finish what dpkg left half done", Items: []actions.Item{}, Blocked: []actions.Blocked{}}
			if err := s.look(ctx, true); err != nil {
				return p, actions.Errorf(http.StatusServiceUnavailable, "the packages could not be read")
			}
			for _, f := range s.View(ctx).Findings {
				if f.Kind == updwhy.FindInterrupted {
					for _, i := range f.Items {
						name, state, _ := strings.Cut(i, ": ")
						p.Items = append(p.Items, actions.Item{ID: name, Name: name, Detail: state})
					}
				}
			}
			if len(p.Items) == 0 {
				return p, actions.Errorf(http.StatusNotFound, "nothing is half done")
			}
			return p, nil
		},
		Run: func(ctx context.Context, _ actions.Request, p actions.Plan) (actions.Result, error) {
			var out broker.RepairResult
			if err := s.cfg.Broker.Call(ctx, "updates.repair", nil, &out); err != nil {
				var be *broker.Error
				if errors.As(err, &be) && be.Code == broker.CodeConflict {
					return actions.Result{}, actions.Errorf(http.StatusConflict, "%s", be.Message)
				}
				return actions.Result{}, err
			}
			res := actions.Result{Failed: []actions.Blocked{}, Blocked: []actions.Blocked{}}
			for _, i := range p.Items {
				if slices.Contains(out.Left, i.Name) {
					i.Detail = strings.Join(out.Lines, "\n")
					res.Failed = append(res.Failed, actions.Blocked{Item: i, Reason: "error"})
				} else {
					res.Done++
				}
			}
			if err := s.look(ctx, true); err != nil {
				s.cfg.Log.Warn("updates: no look after the repair", "err", err)
			}
			return res, nil
		}})
}
