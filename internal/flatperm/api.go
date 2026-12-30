package flatperm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
)

// Register adds the routes.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/flatpak/rights", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.View(r.Context())
		if err != nil {
			s.c.Log.Warn("flatpak rights", "err", err)
			reply(w, http.StatusInternalServerError, map[string]string{"error": "failed", "code": "failed"})
			return
		}
		reply(w, http.StatusOK, v)
	})
	mux.HandleFunc("GET /api/v1/flatpak/attention", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, map[string]any{"items": s.Attention()})
	})
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func mapped(err error) error {
	var e *Err
	if errors.As(err, &e) {
		return actions.Errorf(e.Status, "%s", e.Code)
	}
	return err
}

const kind = "flatperm"

// RegisterActions adds set, reset, undo, seen and stop. The page sends the
// ID of an app and of a right that Hearth listed, never a path or a word for
// Flatpak.
func (s *Service) RegisterActions(reg *actions.Registry) {
	target := func(r actions.Request, params ...string) error {
		_, app, ok := strings.Cut(r.Target, "/")
		if !ok || !validApp(app) || len(r.Target) > 400 {
			return errors.New("the target must be an installed Flatpak app")
		}
		for k, v := range r.Params {
			if !slices.Contains(params, k) || len(v) > 4096 {
				return errors.New("unknown parameter " + strconv.Quote(k))
			}
		}
		return nil
	}
	item := func(d *draft) []actions.Item {
		return []actions.Item{{ID: d.app.ID, Name: d.app.Name}}
	}
	done := func(err error) (actions.Result, error) {
		if err != nil {
			return actions.Result{}, mapped(err)
		}
		return actions.Result{Done: 1, Failed: []actions.Blocked{}, Blocked: []actions.Blocked{}}, nil
	}
	reg.Register(actions.Action{Kind: kind, Name: "set", Risk: actions.Reversible, Authority: actions.AuthorityNone,
		Validate: func(r actions.Request) error {
			if err := target(r, "right", "want"); err != nil {
				return err
			}
			if r.Params["right"] == "" || r.Params["want"] == "" {
				return errors.New("right and want are needed")
			}
			return nil
		},
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			d, err := s.plan(ctx, r.Target, r.Params["right"], r.Params["want"])
			if err != nil {
				return actions.Plan{}, mapped(err)
			}
			p := actions.Plan{Summary: "set " + d.what.Right.ID + " of " + d.app.App + " to " + d.what.Want, Items: item(d), Blocked: []actions.Blocked{}}
			// A right that opens the sandbox is asked about first.
			for _, x := range d.after.Doors {
				if slices.Contains(OutRules, x.Rule) && !slices.Contains(d.app.Doors, x) {
					p.Risk = actions.Destructive
					p.Items[0].Detail = x.Rule // they come worst first
					break
				}
			}
			return p, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			return done(s.set(ctx, r.Target, r.Params["right"], r.Params["want"]))
		}})
	reg.Register(actions.Action{Kind: kind, Name: "reset", Risk: actions.Destructive, Authority: actions.AuthorityNone,
		Validate: func(r actions.Request) error { return target(r) },
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			d, err := s.planReset(ctx, r.Target)
			if err != nil {
				return actions.Plan{}, mapped(err)
			}
			return actions.Plan{Summary: "forget the changed permissions of " + d.app.App, Items: item(d), Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			return done(s.reset(ctx, r.Target))
		}})
	changeID := func(r actions.Request) (int64, error) {
		id, err := strconv.ParseInt(r.Target, 10, 64)
		if err != nil || id <= 0 || len(r.Params) != 0 {
			return 0, errors.New("the target must be the number of a change, without parameters")
		}
		return id, nil
	}
	reg.Register(actions.Action{Kind: kind, Name: "undo", Risk: actions.Reversible, Authority: actions.AuthorityNone,
		Validate: func(r actions.Request) error { _, err := changeID(r); return err },
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			id, err := changeID(r)
			if err != nil {
				return actions.Plan{}, err
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			c, err := s.change(ctx, id)
			if err != nil {
				return actions.Plan{}, mapped(err)
			}
			return actions.Plan{Summary: "undo a permission change of " + c.App, Items: []actions.Item{{ID: r.Target, Name: c.App}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			id, err := changeID(r)
			if err != nil {
				return actions.Result{}, err
			}
			return done(s.undo(ctx, id))
		}})
	installed := func(summary string) func(context.Context, actions.Request) (actions.Plan, error) {
		return func(_ context.Context, r actions.Request) (actions.Plan, error) {
			for _, a := range s.c.Apps() {
				if a.ID == r.Target {
					return actions.Plan{Summary: summary + a.App, Items: []actions.Item{{ID: a.ID, Name: a.Name}}, Blocked: []actions.Blocked{}}, nil
				}
			}
			return actions.Plan{}, mapped(errNoApp)
		}
	}
	reg.Register(actions.Action{Kind: kind, Name: "seen", Risk: actions.Safe, Authority: actions.AuthorityNone,
		Validate: func(r actions.Request) error { return target(r) }, Plan: installed("looked at the new permissions of "),
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			return done(s.seen(ctx, r.Target))
		}})
	reg.Register(actions.Action{Kind: kind, Name: "stop", Risk: actions.Destructive, Authority: actions.AuthorityNone,
		Validate: func(r actions.Request) error { return target(r) }, Plan: installed("stop "),
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			_, app, _ := strings.Cut(r.Target, "/")
			return done(s.stop(ctx, app))
		}})
}
