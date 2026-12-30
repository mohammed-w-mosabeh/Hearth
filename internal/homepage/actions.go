package homepage

import (
	"context"
	"errors"
	"net/http"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// RegisterActions adds launcher/check, which looks at one saved service now.
// The target is its name, as the alerts and the automations use it.
func (c *Checker) RegisterActions(reg *actions.Registry) {
	find := func(ctx context.Context, name string) (store.Tile, error) {
		tiles, err := c.cfg.DB.Tiles(ctx)
		if err != nil {
			return store.Tile{}, errors.New("the services could not be read")
		}
		var out []store.Tile
		for _, t := range tiles {
			if t.Name == name {
				out = append(out, t)
			}
		}
		switch {
		case len(out) == 0:
			return store.Tile{}, actions.Errorf(http.StatusNotFound, "no service has this name")
		case len(out) > 1:
			return store.Tile{}, actions.Errorf(http.StatusConflict, "several services have this name")
		case len(out[0].URLs) == 0 || !out[0].HealthCheck:
			return store.Tile{}, actions.Errorf(http.StatusConflict, "this service is not checked: turn its check on in the Launcher")
		}
		return out[0], nil
	}
	reg.Register(actions.Action{Kind: "launcher", Name: "check", Risk: actions.Safe, Authority: actions.AuthorityNone,
		Validate: func(r actions.Request) error {
			if !textOK(r.Target, 1, 80) || len(r.Params) != 0 {
				return errors.New("the target must be the name of a service")
			}
			return nil
		},
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			t, err := find(ctx, r.Target)
			if err != nil {
				return actions.Plan{}, err
			}
			return actions.Plan{Summary: "look whether a service answers", Items: []actions.Item{{ID: t.Name, Name: t.Name, Detail: t.URL}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			t, err := find(ctx, r.Target)
			if err != nil {
				return actions.Result{}, err
			}
			if s := c.check(ctx, t, &deadHosts{n: map[string]int{}}); Bad(s.State) {
				return actions.Result{}, actions.Errorf(http.StatusConflict, "%s does not answer: %s", t.Name, s.Reason)
			}
			return actions.Result{Done: 1, Failed: []actions.Blocked{}}, nil
		}})
}
