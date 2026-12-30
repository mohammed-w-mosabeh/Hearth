package samba

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

var errBad = &Err{Status: http.StatusBadRequest, Code: "bad"}

func fromBroker(err error) error {
	var be *broker.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, broker.ErrUnauthorized):
		return &Err{Status: http.StatusForbidden, Code: "unauthorized"}
	case errors.Is(err, broker.ErrNotMember):
		return &Err{Status: http.StatusForbidden, Code: "group"}
	case errors.Is(err, broker.ErrUnavailable):
		return &Err{Status: http.StatusServiceUnavailable, Code: "away"}
	case errors.As(err, &be) && be.Code == broker.CodeNotFound:
		return no("not_installed", "")
	case errors.As(err, &be) && be.Code == broker.CodeRefused:
		return no("refused", "")
	}
	return &Err{Status: http.StatusBadGateway, Code: "failed"}
}

// Register adds the routes. Both POSTs hold a password, so they are no
// actions: those keep what they were asked for a while.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/samba", reply(func(r *http.Request) (any, error) { return s.View(r.Context()), nil }))
	mux.HandleFunc("POST /api/v1/samba/password", reply(func(r *http.Request) (any, error) {
		var q struct {
			Password string `json:"password"`
		}
		if !body(r, &q) {
			return nil, errBad
		}
		if safeexec.SambaPassword(q.Password) != nil {
			return nil, &Err{Status: http.StatusBadRequest, Code: "password_form"}
		}
		if err := s.c.Broker.Call(r.Context(), "samba.set_password", broker.SambaPasswordParams{Password: q.Password}, nil); err != nil {
			return nil, fromBroker(err)
		}
		return map[string]bool{"ok": true}, nil
	}))
	mux.HandleFunc("POST /api/v1/samba/test", reply(func(r *http.Request) (any, error) {
		var q struct {
			Share    string `json:"share"`
			Password string `json:"password"`
		}
		if !body(r, &q) {
			return nil, errBad
		}
		return s.Try(r.Context(), q.Share, q.Password)
	}))
}

func body(r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && !d.More()
}

func reply(do func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := do(r)
		status := http.StatusOK
		if err != nil {
			e := &Err{Status: http.StatusInternalServerError, Code: "failed"}
			_ = errors.As(err, &e)
			status, v = e.Status, map[string]string{"error": e.Code, "code": e.Code, "detail": e.Detail}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
}

func mapped(err error) error {
	var e *Err
	if errors.As(err, &e) {
		if e.Detail != "" {
			return actions.Errorf(e.Status, "%s|%s", e.Code, e.Detail)
		}
		return actions.Errorf(e.Status, "%s", e.Code)
	}
	return err
}

const kind = "samba"

func wish(r actions.Request) (Wish, error) {
	w := Wish{Name: r.Target, Others: map[string]string{}}
	for k, v := range r.Params {
		switch k {
		case "path":
			w.Path = v
		case "comment":
			w.Comment = v
		case "write":
			if v != "yes" && v != "no" {
				return w, errors.New("write must be yes or no")
			}
			w.Write = v == "yes"
		case "others":
			for x := range strings.SplitSeq(v, ",") {
				name, mode, ok := strings.Cut(x, ":")
				if v == "" {
					break
				}
				if !ok || safeexec.UnixName(name) != nil || mode != "read" && mode != "full" || len(w.Others) == 50 {
					return w, errors.New("others must be a list of account:read or account:full")
				}
				w.Others[name] = mode
			}
		default:
			return w, errors.New("unknown parameter " + strconv.Quote(k))
		}
	}
	if safeexec.ShareName(w.Name) != nil || w.Path == "" || len(w.Path) > maxText {
		return w, errors.New("a share needs a name and a folder")
	}
	return w, nil
}

// RegisterActions adds share, unshare and join.
func (s *Service) RegisterActions(reg *actions.Registry) {
	done := func(err error) (actions.Result, error) {
		if err != nil {
			return actions.Result{}, mapped(err)
		}
		return actions.Result{Done: 1, Failed: []actions.Blocked{}, Blocked: []actions.Blocked{}}, nil
	}
	reg.Register(actions.Action{Kind: kind, Name: "share", Risk: actions.Destructive,
		Validate: func(r actions.Request) error { _, err := wish(r); return err },
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			w, err := wish(r)
			if err != nil {
				return actions.Plan{}, err
			}
			dir, acl, err := s.check(ctx, w)
			if err != nil {
				return actions.Plan{}, mapped(err)
			}
			return actions.Plan{Summary: "share " + dir + " as " + w.Name + " with " + acl, Items: []actions.Item{{ID: w.Name, Name: w.Name, Detail: dir}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			w, err := wish(r)
			if err != nil {
				return actions.Result{}, err
			}
			return done(s.Add(ctx, w)) // looks at the folder again
		}})
	reg.Register(actions.Action{Kind: kind, Name: "unshare", Risk: actions.Destructive,
		Validate: func(r actions.Request) error {
			if safeexec.ShareName(r.Target) != nil || len(r.Params) != 0 {
				return errors.New("the target must be the name of a share, without parameters")
			}
			return nil
		},
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			x, err := s.mine(ctx, r.Target)
			if err != nil {
				return actions.Plan{}, mapped(err)
			}
			return actions.Plan{Summary: "stop sharing " + x.Path, Items: []actions.Item{{ID: x.Name, Name: x.Name, Detail: x.Path}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			return done(s.Remove(ctx, r.Target))
		}})
	reg.Register(actions.Action{Kind: kind, Name: "join", Risk: actions.Destructive,
		Validate: func(r actions.Request) error {
			if r.Target != broker.SambaGroup || len(r.Params) != 0 {
				return errors.New("the target must be " + broker.SambaGroup + ", without parameters")
			}
			return nil
		},
		Plan: func(ctx context.Context, _ actions.Request) (actions.Plan, error) {
			v := s.View(ctx)
			if v.Broker != "" || !v.Installed || v.Me.User == "" {
				return actions.Plan{}, mapped(no("broker", ""))
			}
			if v.Me.Member {
				return actions.Plan{}, mapped(no("same", ""))
			}
			return actions.Plan{Summary: "let " + v.Me.User + " share folders", Items: []actions.Item{{ID: broker.SambaGroup, Name: v.Me.User}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, _ actions.Request, _ actions.Plan) (actions.Result, error) {
			return done(fromBroker(s.c.Broker.Call(ctx, "samba.enable_user", nil, nil)))
		}})
}
