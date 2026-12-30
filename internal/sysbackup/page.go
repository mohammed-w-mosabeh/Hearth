package sysbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// Page is hearthd's side: it asks the broker, passes on what the user wants
// and tells when something is wrong. It sees the password only on its way to
// the page.
type Page struct {
	Broker interface {
		Call(ctx context.Context, method string, params, out any) error
	}
	Notify func(ctx context.Context, summary, body, severity string)
	Log    *slog.Logger

	mu      sync.Mutex
	trouble []Trouble
	told    map[string]bool
}

// Every is how often hearthd asks when nobody looks at the page.
const Every = time.Hour

// How long the broker may take, with some time for the password's dialog.
const setupWait = 11 * time.Minute

// Status asks the broker.
func (p *Page) Status(ctx context.Context) (*Status, error) {
	var st Status
	if err := p.Broker.Call(ctx, "backup.system.status", nil, &st); err != nil {
		return nil, err
	}
	p.see(ctx, &st)
	return &st, nil
}

// see keeps what is wrong, and tells about what was not there before.
func (p *Page) see(ctx context.Context, st *Status) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trouble = st.Trouble
	now := map[string]bool{}
	for _, t := range st.Trouble {
		key := t.Kind + " " + t.Code + " " + t.Severity
		now[key] = true
		if p.told[key] {
			continue
		}
		if summary, body, severity := words(t); summary != "" {
			p.Notify(ctx, summary, body, severity)
		}
	}
	p.told = now
}

func words(t Trouble) (summary, body, severity string) {
	const open = " Open Hearth, Backups, to see why."
	switch t.Kind {
	case "broken":
		body = "Some of what it stored cannot be read any more."
		switch {
		case t.Code == string(restic.Password):
			body = "The password that Hearth keeps does not open it."
		case t.Code == string(restic.NoRepo):
			body = "It is not at its place any more."
		case t.Test != nil && len(t.Test.Bad) > 0:
			b := t.Test.Bad[0]
			body = fmt.Sprintf("%q from the run of %s did not come back as it was.", b.Path, time.UnixMilli(b.Run).Format("2006-01-02 15:04"))
		}
		return "The system's backup did not pass its test", body + " Open Hearth, Backups, and repair it while your apps are still on this machine.", "critical"
	case "unusual":
		return "Far more changed than usual in the system's backup", "It keeps all older runs until you have looked at it in Hearth, Backups.", "critical"
	case "failed":
		if t.Severity == "crit" {
			return "The system's backup has not worked for days", "The archives of your apps have no new copy elsewhere." + open, "critical"
		}
		if t.Code == codeCut || t.Code == string(restic.Offline) || t.Code == codeDisk {
			return "", "", "" // it goes on by itself
		}
		return "The system's backup was not made", "The archives of your apps have no new copy elsewhere." + open, "warning"
	}
	return "", "", ""
}

// Trouble is what is wrong, as it was when last asked.
func (p *Page) Trouble() []Trouble {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.trouble
}

// Watch asks now and then. A machine without the broker is not asked again
// and again.
func (p *Page) Watch(ctx context.Context) {
	for wait := time.Minute; ; wait = Every {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if _, err := p.Status(ctx); err != nil {
			p.Log.Debug("system backup: status", "err", err)
		}
	}
}

var errAsk = errors.New("bad")

// Register adds the routes.
func (p *Page) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	const at = " /api/v1/backups/system"
	mux.HandleFunc("GET"+at, p.reply(func(r *http.Request) (any, error) { return p.Status(r.Context()) }))
	mux.HandleFunc("POST"+at, p.reply(func(r *http.Request) (any, error) {
		var q Setup
		if err := body(r, &q); err != nil {
			return nil, err
		}
		if _, err := q.plan(); err != nil {
			return nil, errAsk
		}
		ctx, cancel := context.WithTimeout(r.Context(), setupWait)
		defer cancel()
		var a Answer
		return &a, p.Broker.Call(ctx, "backup.system.setup", q, &a)
	}))
	mux.HandleFunc("POST"+at+"/kit", p.reply(func(r *http.Request) (any, error) {
		var k restic.Kit
		return &k, p.Broker.Call(r.Context(), "backup.system.password", nil, &k)
	}))
	mux.HandleFunc("POST"+at+"/kit/saved", p.reply(func(r *http.Request) (any, error) {
		var q tailParams
		if err := body(r, &q); err != nil {
			return nil, err
		}
		err := p.Broker.Call(r.Context(), "backup.system.kept", q, nil)
		if be := (*broker.Error)(nil); errors.As(err, &be) && be.Code == broker.CodeBadParams {
			return nil, errTail
		}
		return okay, err
	}))
}

var errTail = errors.New("tail")

// RegisterActions adds sysbackup/run, test, rehearse, mend, restore, seen and
// forget.
// The safe ones store and test what the user set up with a password, so the
// broker asks for none.
func (p *Page) RegisterActions(reg *actions.Registry) {
	add := func(name string, risk actions.Risk, summary, method string, params func(r actions.Request) (any, error), items func(st *Status, r actions.Request) []actions.Item) {
		auth := actions.AuthorityPolkit
		if risk == actions.Safe {
			auth = actions.AuthorityNone
		}
		reg.Register(actions.Action{Kind: "sysbackup", Name: name, Risk: risk, Authority: auth,
			Validate: func(r actions.Request) error {
				if r.Target != "system" {
					return errors.New("the target must be system")
				}
				_, err := params(r)
				return err
			},
			Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
				st, err := p.Status(ctx)
				if err != nil {
					return actions.Plan{}, mapped(err)
				}
				if st.Plan == nil {
					return actions.Plan{}, actions.Errorf(http.StatusNotFound, "not_ready")
				}
				out := actions.Plan{Summary: summary, Items: []actions.Item{{ID: "system", Name: "system", Detail: st.Place}}, Blocked: []actions.Blocked{}}
				if items != nil {
					out.Items = items(st, r)
				}
				if len(out.Items) == 0 {
					return actions.Plan{}, actions.Errorf(http.StatusConflict, "none")
				}
				return out, nil
			},
			Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
				v, err := params(r)
				if err != nil {
					return actions.Result{}, err
				}
				if err := p.Broker.Call(ctx, method, v, nil); err != nil {
					return actions.Result{}, mapped(err)
				}
				return actions.Result{Done: 1, Failed: []actions.Blocked{}}, nil
			}})
	}
	bare := func(r actions.Request) (any, error) {
		if len(r.Params) != 0 {
			return nil, errors.New("no params")
		}
		return nil, nil
	}
	test := func(full bool) func(r actions.Request) (any, error) {
		return func(r actions.Request) (any, error) { _, err := bare(r); return testParams{full}, err }
	}
	add("run", actions.Safe, "back up the system's part", "backup.system.run", bare, nil)
	add("test", actions.Safe, "test the system's backup", "backup.system.test", test(false), nil)
	add("rehearse", actions.Safe, "restore the system's backup as a rehearsal", "backup.system.test", test(true), nil)
	add("seen", actions.Safe, "the changes were wanted", "backup.system.seen", bare, nil)
	add("mend", actions.Destructive, "repair the system's backup", "backup.system.mend", bare, nil)
	add("forget", actions.Destructive, "forget the system's backup", "backup.system.forget", bare, nil)
	add("restore", actions.Reversible, "put archives of apps back", "backup.system.restore", func(r actions.Request) (any, error) {
		if len(r.Params) != 1 || !snapshotRe.MatchString(r.Params["snapshot"]) {
			return nil, errors.New("params must be a run")
		}
		return restoreParams{r.Params["snapshot"]}, nil
	}, func(st *Status, r actions.Request) (l []actions.Item) {
		for _, x := range st.Stored {
			if x.Snapshot == r.Params["snapshot"] {
				for _, a := range x.Archives {
					l = append(l, actions.Item{ID: a.App + "/" + a.File, Name: a.App, Detail: a.File})
				}
			}
		}
		return l
	})
}

func mapped(err error) error {
	status, code := failure(err)
	return actions.Errorf(status, "%s", code)
}

func body(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.More() {
		return errAsk
	}
	return nil
}

func (p *Page) reply(do func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := do(r)
		status := http.StatusOK
		if err != nil {
			var code string
			if status, code = failure(err); status == http.StatusInternalServerError {
				p.Log.Warn("system backup: request failed", "path", r.Pattern, "err", err)
			}
			v = map[string]string{"error": code, "code": code}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
}

// failure turns an error into a code that the page has words for.
func failure(err error) (int, string) {
	var be *broker.Error
	switch {
	case errors.Is(err, errAsk):
		return http.StatusBadRequest, "bad"
	case errors.Is(err, errTail):
		return http.StatusBadRequest, "tail"
	case errors.Is(err, broker.ErrNotMember):
		return http.StatusForbidden, "not_member"
	case errors.Is(err, broker.ErrUnavailable):
		return http.StatusServiceUnavailable, "no_broker"
	case errors.As(err, &be):
		switch be.Code {
		case broker.CodeUnauthorized:
			return http.StatusForbidden, "refused"
		case broker.CodeNotFound:
			return http.StatusNotFound, "not_ready"
		case broker.CodeConflict:
			return http.StatusConflict, "busy"
		case broker.CodeBadParams:
			return http.StatusBadRequest, "bad"
		}
	}
	return http.StatusInternalServerError, "failed"
}
