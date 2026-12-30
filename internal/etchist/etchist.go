// Package etchist is hearthd's side of the config history (docs/specs/plus.md
// C1, SECURITY S29): it asks the broker, adds what only the user's side
// knows, and registers the two actions that write.
package etchist

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Config is what the service needs.
type Config struct {
	Broker interface {
		Call(ctx context.Context, method string, params, out any) error
	}
	Audit interface {
		AuditBetween(ctx context.Context, from, to time.Time, limit int) ([]store.AuditRow, error)
	}
	Run     func(ctx context.Context, j pkgs.Job) (string, error) // a command as the user
	Exe     string                                                // hearthd itself, for its worker
	Dir     string                                                // for a downloaded package, below the data folder
	Archive string                                                // apt's cache, default /var/cache/apt/archives
	Info    string                                                // dpkg's lists, default /var/lib/dpkg/info
	// Active reports whether a system unit runs.
	Active func(ctx context.Context, unit string) bool
	Log    *slog.Logger
}

// Service answers the page.
type Service struct {
	cfg     Config
	shipped sync.Mutex // one download at a time
}

// New makes the service.
func New(cfg Config) *Service {
	cfg.Archive = cmp.Or(cfg.Archive, "/var/cache/apt/archives")
	cfg.Info = cmp.Or(cfg.Info, "/var/lib/dpkg/info")
	return &Service{cfg: cfg}
}

func (s *Service) read(ctx context.Context, p confhist.ReadParams, out any) error {
	return s.cfg.Broker.Call(ctx, "config.history.read", p, out)
}

// Unit is a service that reads a changed file.
type Unit struct {
	Name string `json:"name"`
}

// Preview is the broker's preview with the services to reload afterwards.
type Preview struct {
	confhist.Preview
	Units []Unit `json:"units"`
}

var (
	unitPath = lazyre.New(`^systemd/system/([A-Za-z0-9:_.@-]+\.(?:service|socket|timer|mount|path))(?:\.d/[^/]+)?$`)
	service  = lazyre.New(`^/(?:usr/)?lib/systemd/system/([A-Za-z0-9:_.-]+\.service)$`)
	// byFolder covers files that a package makes itself and so does not list.
	byFolder = map[string]string{"ssh": "openssh-server", "samba": "samba", "nginx": "nginx-common", "apache2": "apache2", "cups": "cups-daemon", "postfix": "postfix"}
)

const maxUnits = 8

// units lists the running services that read any of paths.
func (s *Service) units(ctx context.Context, paths []string) []Unit {
	out := []Unit{}
	add := func(u string) {
		if len(out) < maxUnits && !strings.HasPrefix(u, "hearth") && !slices.Contains(out, Unit{u}) && s.cfg.Active(ctx, u) {
			out = append(out, Unit{u})
		}
	}
	want, owned := map[string]bool{}, map[string]bool{}
	for _, p := range paths {
		if m := unitPath.FindStringSubmatch(p); m != nil {
			if !strings.Contains(m[1], "@.") {
				add(m[1])
			}
			continue
		}
		want[p] = true
		dir, _, _ := strings.Cut(p, "/")
		if pkg := byFolder[dir]; pkg != "" {
			owned[pkg] = true
		}
	}
	if len(want) == 0 {
		return out
	}
	for _, pkg := range confhist.Owners(s.cfg.Info, want) {
		owned[pkg] = true
	}
	names := make([]string, 0, len(owned))
	for p := range owned {
		names = append(names, p)
	}
	slices.Sort(names)
	for _, pkg := range names {
		if !pkgName.MatchString(pkg) {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(s.cfg.Info, pkg+":*.list"))
		for _, f := range append(files, filepath.Join(s.cfg.Info, pkg+".list")) {
			for _, l := range lines(f) {
				if m := service.FindStringSubmatch(l); m != nil {
					add(m[1])
				}
			}
		}
	}
	return out
}

// preview asks what an undo or a merge would do.
func (s *Service) preview(ctx context.Context, p confhist.ReadParams) (*Preview, error) {
	var v Preview
	if err := s.read(ctx, p, &v.Preview); err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(v.Steps))
	for _, st := range v.Steps {
		paths = append(paths, st.Path)
	}
	v.Units = s.units(ctx, paths)
	return &v, nil
}

// Hearth's actions that make systemd write below /etc. The broker does not
// see them, because the user's side asks systemd itself.
const (
	unitActions = "unit/"
	auditReach  = 15 * time.Second
)

// causes names Hearth where its own audit log explains a change in
// systemd's folder.
func (s *Service) causes(ctx context.Context, rows []confhist.Row) {
	var from, to int64
	fits := func(r *confhist.Row) bool {
		return r.When > 0 && strings.HasPrefix(r.Path, "systemd/") && (r.Cause.Kind == confhist.CauseUnknown || r.Cause.Kind == confhist.CauseHand)
	}
	for i := range rows {
		if r := &rows[i]; fits(r) {
			if from == 0 || r.When < from {
				from = r.When
			}
			to = max(to, r.When)
		}
	}
	if from == 0 {
		return
	}
	log, err := s.cfg.Audit.AuditBetween(ctx, time.UnixMilli(from-1000), time.UnixMilli(to).Add(auditReach), 2000)
	if err != nil {
		return
	}
	for i := range rows {
		r := &rows[i]
		if !fits(r) {
			continue
		}
		for _, a := range log {
			d := a.Time.Sub(time.UnixMilli(r.When))
			if strings.HasPrefix(a.Action, unitActions) && strings.HasPrefix(a.Target, "system/") && d > -time.Second && d < auditReach {
				r.Cause = confhist.Cause{Kind: confhist.CauseHearth, Names: []string{a.Action}}
				break
			}
		}
	}
}

// Register adds the routes.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/config/{view}", s.reply(s.view))
	mux.HandleFunc("POST /api/v1/config/refresh", s.reply(func(r *http.Request) (any, error) {
		var out confhist.Status
		return &out, s.cfg.Broker.Call(r.Context(), "config.snapshot", nil, &out)
	}))
	// A POST, so what is looked for is in no address and no log.
	mux.HandleFunc("POST /api/v1/config/search", s.reply(func(r *http.Request) (any, error) {
		var v confhist.SearchParams
		dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&v); err != nil {
			return nil, errBad
		}
		if err := confhist.CheckQuery(v.Text); err != nil {
			return nil, errBad
		}
		var out confhist.Hits
		return &out, s.cfg.Broker.Call(r.Context(), "config.search", v, &out)
	}))
	// A POST, since it may fetch a package.
	mux.HandleFunc("POST /api/v1/config/shipped/{entry}", s.reply(func(r *http.Request) (any, error) {
		if !confhist.ValidEntry(r.PathValue("entry")) {
			return nil, errBad
		}
		return s.Shipped(r.Context(), r.PathValue("entry"))
	}))
}

var errBad = errors.New("the request is not valid")

func (s *Service) view(r *http.Request) (any, error) {
	q := r.URL.Query()
	p := confhist.ReadParams{View: r.PathValue("view"), Snapshot: q.Get("snapshot"), To: q.Get("to"), Entry: q.Get("entry"), Side: q.Get("side"), Keep: q.Get("keep")}
	if v := q.Get("entries"); v != "" {
		p.Entries = strings.Split(v, ",")
	}
	if v := q.Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, errBad
		}
		p.Page = n
	}
	if p.View == "shipped" || p.Check() != nil {
		return nil, errBad
	}
	ctx := r.Context()
	switch p.View {
	case "timeline":
		var v confhist.Timeline
		err := s.read(ctx, p, &v)
		for i := range v.Points {
			s.causes(ctx, v.Points[i].Changes)
		}
		return &v, err
	case "snapshot":
		var v confhist.List
		err := s.read(ctx, p, &v)
		s.causes(ctx, v.Changes)
		return &v, err
	case "undo", "merge-plan":
		return s.preview(ctx, p)
	}
	var raw json.RawMessage
	return &raw, s.read(ctx, p, &raw)
}

// reply answers with JSON. Errors carry a code the page has words for.
func (s *Service) reply(do func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := do(r)
		status := http.StatusOK
		if err != nil {
			var code string
			status, code = failure(err)
			if status == http.StatusInternalServerError {
				s.cfg.Log.Warn("config history: request failed", "view", r.PathValue("view"), "err", err)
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
	switch {
	case errors.Is(err, errBad):
		return http.StatusBadRequest, "bad"
	case errors.Is(err, errNoPackage):
		return http.StatusNotFound, "no_package"
	case errors.Is(err, broker.ErrNotMember):
		return http.StatusForbidden, "not_member"
	case errors.Is(err, broker.ErrUnavailable):
		return http.StatusServiceUnavailable, "no_broker"
	case errors.As(err, &be):
		switch be.Code {
		case broker.CodeUnauthorized:
			return http.StatusForbidden, "refused"
		case broker.CodeNotFound:
			return http.StatusNotFound, "gone"
		case broker.CodeConflict:
			return http.StatusConflict, "changed"
		case broker.CodeBadParams:
			return http.StatusBadRequest, "bad"
		}
	}
	return http.StatusInternalServerError, "failed"
}

// RegisterActions adds config/undo and config/merge. Both show their plan
// first, and polkit asks for the administrator's password each time.
func (s *Service) RegisterActions(reg *actions.Registry) {
	hash := func(r actions.Request) error {
		if !confhist.ValidHash(r.Params["hash"]) {
			return errors.New("hash must be the preview's hash")
		}
		return nil
	}
	undo := func(r actions.Request) (confhist.Request, error) {
		v := confhist.Request{Snapshot: r.Target, Side: r.Params["side"], Entries: strings.Split(r.Params["entries"], ",")}
		if len(r.Params) != 3 {
			return v, errors.New("params must be entries, side and hash")
		}
		if err := hash(r); err != nil {
			return v, err
		}
		return v, v.Check()
	}
	merge := func(r actions.Request) (confhist.MergeParams, error) {
		v := confhist.MergeParams{Entry: r.Target, Keep: r.Params["keep"], Hash: r.Params["hash"]}
		if len(r.Params) != 2 || !confhist.ValidEntry(v.Entry) || (v.Keep != confhist.HoldsMine && v.Keep != confhist.HoldsPackage) {
			return v, errors.New("the target must be a waiting file, and keep mine or package")
		}
		return v, hash(r)
	}
	plan := func(ctx context.Context, summary string, p confhist.ReadParams, want string) (actions.Plan, error) {
		v, err := s.preview(ctx, p)
		if err != nil {
			status, _ := failure(err)
			return actions.Plan{}, actions.Errorf(status, "%s", err.Error())
		}
		if v.Hash != want {
			return actions.Plan{}, actions.Errorf(http.StatusConflict, "%s", confhist.ErrChanged.Error())
		}
		out := actions.Plan{Summary: summary, Items: []actions.Item{}, Blocked: []actions.Blocked{}}
		for _, st := range v.Steps {
			out.Items = append(out.Items, actions.Item{ID: st.ID, Name: "/etc/" + st.Path, Detail: st.Op})
		}
		for _, l := range v.Left {
			out.Blocked = append(out.Blocked, actions.Blocked{Item: actions.Item{ID: l.ID, Name: "/etc/" + l.Path}, Reason: l.Reason})
		}
		return out, nil
	}
	reg.Register(actions.Action{Kind: "config", Name: "undo", Risk: actions.Destructive,
		Validate: func(r actions.Request) error { _, err := undo(r); return err },
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			v, err := undo(r)
			if err != nil {
				return actions.Plan{}, err
			}
			return plan(ctx, "undo changes in /etc", confhist.ReadParams{View: "undo", Snapshot: v.Snapshot, Entries: v.Entries, Side: v.Side}, r.Params["hash"])
		},
		Run: func(ctx context.Context, r actions.Request, p actions.Plan) (actions.Result, error) {
			v, err := undo(r)
			if err != nil {
				return actions.Result{}, err
			}
			return s.write(ctx, "config.undo", confhist.UndoParams{Request: v, Hash: r.Params["hash"]}, p)
		}})
	reg.Register(actions.Action{Kind: "config", Name: "merge", Risk: actions.Destructive,
		Validate: func(r actions.Request) error { _, err := merge(r); return err },
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			v, err := merge(r)
			if err != nil {
				return actions.Plan{}, err
			}
			return plan(ctx, "settle a waiting file in /etc", confhist.ReadParams{View: "merge-plan", Entry: v.Entry, Keep: v.Keep}, v.Hash)
		},
		Run: func(ctx context.Context, r actions.Request, p actions.Plan) (actions.Result, error) {
			v, err := merge(r)
			if err != nil {
				return actions.Result{}, err
			}
			return s.write(ctx, "config.merge", v, p)
		}})
}

// CheckFailed opens the message of an undo that a check program refused. The
// program's name and its words, masked by the broker, follow on lines of
// their own.
const CheckFailed = "check_failed"

func (s *Service) write(ctx context.Context, method string, params any, p actions.Plan) (actions.Result, error) {
	out := actions.Result{Failed: []actions.Blocked{}, Blocked: p.Blocked}
	var res confhist.UndoResult
	if err := s.cfg.Broker.Call(ctx, method, params, &res); err != nil {
		status, _ := failure(err)
		return out, actions.Errorf(status, "%s", err.Error())
	}
	if res.Outcome == nil {
		msg := []string{CheckFailed}
		for _, c := range res.Checked.Results {
			if !c.OK && !c.Before {
				msg = append(append(msg, c.Name), c.Output...)
			}
		}
		return out, actions.Errorf(http.StatusConflict, "%s", strings.Join(msg, "\n"))
	}
	out.Done = len(res.Outcome.Done)
	for _, f := range res.Outcome.Failed {
		out.Failed = append(out.Failed, actions.Blocked{Item: actions.Item{ID: f.Path, Name: "/etc/" + f.Path, Detail: f.Text}, Reason: "error"})
	}
	return out, nil
}
