package restore

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
)

func mapped(err error) error {
	status, _ := failure(err)
	return actions.Errorf(status, "%s", err.Error())
}

func pointID(r actions.Request) error {
	if !idRe.MatchString(r.Target) {
		return errors.New("the target must be a restore point")
	}
	return nil
}

func include(r actions.Request) []string {
	if r.Params["include"] == "" {
		return []string{}
	}
	return strings.Split(r.Params["include"], ",")
}

// call runs a method that answers only that it worked.
func (s *Service) call(ctx context.Context, method string, params any) (actions.Result, error) {
	if err := s.cfg.Broker.Call(ctx, method, params, nil); err != nil {
		return actions.Result{}, mapped(err)
	}
	return actions.Result{Done: 1, Failed: []actions.Blocked{}}, nil
}

func one(summary, id string) func(context.Context, actions.Request) (actions.Plan, error) {
	return func(_ context.Context, r actions.Request) (actions.Plan, error) {
		return actions.Plan{Summary: summary, Items: []actions.Item{{ID: r.Target, Name: r.Target, Detail: id}}, Blocked: []actions.Blocked{}}, nil
	}
}

// RegisterActions adds restore/rollback, delete, pin, unpin and setup.
// Polkit asks for the administrator's password; for a rollback each time.
func (s *Service) RegisterActions(reg *actions.Registry) {
	s.registerFullActions(reg)
	// The broker asks for no password: a light point only adds. Nobody is
	// asked about a download either: over AskOver, or where data is counted,
	// the point is made without those package files.
	reg.Register(actions.Action{Kind: "restore", Name: "make", Risk: actions.Safe, Authority: actions.AuthorityNone,
		Validate: func(r actions.Request) error {
			if r.Target != points.Light || len(r.Params) != 0 {
				return errors.New("the target must be light")
			}
			return nil
		},
		Plan: one("make a light restore point", ""),
		Run: func(ctx context.Context, _ actions.Request, _ actions.Plan) (actions.Result, error) {
			m, err := s.Create(ctx, Wish{Download: points.Ask})
			if err == nil && m.Need != nil {
				m, err = s.Create(ctx, Wish{Download: points.No})
			}
			if err != nil {
				return actions.Result{}, mapped(err)
			}
			if m.ID == "" {
				return actions.Result{}, actions.Errorf(http.StatusConflict, "no point was made")
			}
			return actions.Result{Done: 1, Failed: []actions.Blocked{}}, nil
		}})
	reg.Register(actions.Action{Kind: "restore", Name: "rollback", Risk: actions.Destructive,
		Validate: func(r actions.Request) error {
			if err := pointID(r); err != nil {
				return err
			}
			if len(r.Params) != 2 || !hashRe.MatchString(r.Params["hash"]) || !validInclude(include(r)) {
				return errors.New("params must be the preview's hash and the packages to include")
			}
			return nil
		},
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			p, err := s.preview(ctx, r.Target, include(r))
			if err != nil {
				return actions.Plan{}, mapped(err)
			}
			if p.Hash != r.Params["hash"] {
				return actions.Plan{}, actions.Errorf(http.StatusConflict, "the system has changed since this was shown")
			}
			if len(p.Blocked) > 0 {
				return actions.Plan{}, actions.Errorf(http.StatusConflict, "%s", strings.Join(p.Blocked, "\n"))
			}
			out := actions.Plan{Summary: "go back to a restore point", Items: []actions.Item{}, Blocked: []actions.Blocked{}}
			for _, i := range p.Back {
				out.Items = append(out.Items, actions.Item{ID: i.ID(), Name: i.Name, Detail: strings.TrimSpace(i.Now + " → " + i.Then)})
			}
			for _, i := range p.Remove {
				out.Items = append(out.Items, actions.Item{ID: i.ID(), Name: i.Name, Detail: "remove " + i.Now})
			}
			for _, i := range p.Stay {
				out.Blocked = append(out.Blocked, actions.Blocked{Item: actions.Item{ID: i.ID(), Name: i.Name}, Reason: "stays-" + strings.ReplaceAll(i.Why, "_", "-")})
			}
			return out, nil
		},
		Run: func(ctx context.Context, r actions.Request, p actions.Plan) (actions.Result, error) {
			out := actions.Result{Failed: []actions.Blocked{}, Blocked: p.Blocked}
			ctx, cancel := context.WithTimeout(ctx, rollbackWait)
			defer cancel()
			var res points.Outcome
			if err := s.cfg.Broker.Call(ctx, "restore.rollback", points.RollbackRequest{Point: r.Target, Include: include(r), Hash: r.Params["hash"]}, &res); err != nil {
				return out, mapped(err)
			}
			switch res.Error {
			case "":
			case "changed", "busy", "blocked":
				return out, actions.Errorf(http.StatusConflict, "%s", strings.Join(append([]string{"rollback_" + res.Error}, res.Lines...), "\n"))
			default:
				return out, actions.Errorf(http.StatusInternalServerError, "%s", strings.Join(append([]string{"rollback_failed"}, append(res.Left, res.Lines...)...), "\n"))
			}
			out.Done = len(p.Items)
			return out, nil
		}})
	reg.Register(actions.Action{Kind: "restore", Name: "delete", Risk: actions.Destructive,
		Validate: func(r actions.Request) error {
			if len(r.Params) != 0 {
				return errors.New("no params")
			}
			return pointID(r)
		},
		Plan: one("delete a restore point", "deleted for good"),
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			return s.call(ctx, "restore.delete", map[string]string{"id": r.Target})
		}})
	for name, on := range map[string]bool{"pin": true, "unpin": false} {
		reg.Register(actions.Action{Kind: "restore", Name: name, Risk: actions.Reversible,
			Validate: func(r actions.Request) error {
				if len(r.Params) != 0 {
					return errors.New("no params")
				}
				return pointID(r)
			},
			Plan: one(name+" a restore point", ""),
			Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
				return s.call(ctx, "restore.pin", map[string]any{"id": r.Target, "on": on})
			}})
	}
	settings := func(r actions.Request) (points.Settings, error) {
		keep, err := strconv.Atoi(r.Params["keep"])
		if r.Target != "light" || len(r.Params) != 2 || err != nil || keep < points.MinKeep || keep > points.MaxKeep || (r.Params["hook"] != "true" && r.Params["hook"] != "false") {
			return points.Settings{}, errors.New("params must be hook, true or false, and how many points to keep")
		}
		return points.Settings{Hook: r.Params["hook"] == "true", Keep: keep}, nil
	}
	reg.Register(actions.Action{Kind: "restore", Name: "setup", Risk: actions.Reversible,
		Validate: func(r actions.Request) error { _, err := settings(r); return err },
		Plan: func(_ context.Context, r actions.Request) (actions.Plan, error) {
			return actions.Plan{Summary: "change how restore points are made", Items: []actions.Item{{ID: "light", Name: "restore points", Detail: "hook " + r.Params["hook"] + ", keep " + r.Params["keep"]}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			v, err := settings(r)
			if err != nil {
				return actions.Result{}, err
			}
			return s.call(ctx, "restore.setup", v)
		}})
}
