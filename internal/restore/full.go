package restore

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/fullpoint"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// Full restore points (docs/specs/plus.md C3 level 2, SECURITY S32).

const fullWait = 3*time.Hour + 5*time.Minute

var placeRe = lazyre.New(`^[0-9A-Fa-f-]{0,79}$`)

func validBind(b string) bool {
	return b != "" && len(b) <= 1024 && !strings.HasPrefix(b, "/") && !strings.ContainsAny(b, "\x00\n")
}

// auto makes a full point before an update, when the user allowed that and
// the update goes deep. The answer has no ID when there is no need for one.
func (s *Service) auto(ctx context.Context, op, target, light string) (map[string]string, error) {
	if op != "update-all" && op != "update" || light != "" && !idRe.MatchString(light) {
		return nil, errBad
	}
	plan, err := s.cfg.Plan(ctx, op, target)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, i := range plan.Items {
		if safeexec.DebPackageArch(i.ID) == nil {
			names = append(names, i.ID)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, fullWait)
	defer cancel()
	var out map[string]string
	return out, s.cfg.Broker.Call(ctx, "restore.full.auto", fullpoint.CreateParams{Trigger: points.ByUpdate, Packages: names, Light: light}, &out)
}

func (s *Service) fullPreview(ctx context.Context, id string) (*fullpoint.Preview, error) {
	if !idRe.MatchString(id) {
		return nil, errBad
	}
	ctx, cancel := context.WithTimeout(ctx, 21*time.Minute)
	defer cancel()
	var v fullpoint.Preview
	return &v, s.cfg.Broker.Call(ctx, "restore.full.preview", map[string]string{"id": id}, &v)
}

// fulls lists the full points, and notes whether a restore was cut off.
func (s *Service) fulls(ctx context.Context) (*fullpoint.List, error) {
	var l fullpoint.List
	if err := s.cfg.Broker.Call(ctx, "restore.full.list", nil, &l); err != nil {
		return nil, err
	}
	l.Restart = l.Restored.NeedsRestart()
	s.mu.Lock()
	s.cut = l.Restoring != nil && (l.Work == nil || l.Work.Kind != "restore")
	s.mu.Unlock()
	return &l, nil
}

func (s *Service) registerFull(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/restore/full", s.reply(func(r *http.Request) (any, error) { return s.fulls(r.Context()) }))
	// POSTs, since they start work that reads the whole system.
	mux.HandleFunc("POST /api/v1/restore/full/ready", s.reply(func(r *http.Request) (any, error) {
		var v fullpoint.ReadyParams
		if err := body(r, &v); err != nil {
			return nil, err
		}
		if !placeRe.MatchString(v.Place) || len(v.Binds) > 100 {
			return nil, errBad
		}
		for b := range v.Binds {
			if !validBind(b) {
				return nil, errBad
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 21*time.Minute)
		defer cancel()
		var out fullpoint.Ready
		return &out, s.cfg.Broker.Call(ctx, "restore.full.ready", v, &out)
	}))
	mux.HandleFunc("POST /api/v1/restore/full/auto", s.reply(func(r *http.Request) (any, error) {
		var v struct {
			Op     string `json:"op"`
			Target string `json:"target"`
			Light  string `json:"light"`
		}
		if err := body(r, &v); err != nil {
			return nil, err
		}
		return s.auto(r.Context(), v.Op, v.Target, v.Light)
	}))
	mux.HandleFunc("POST /api/v1/restore/full/points/{id}/preview", s.reply(func(r *http.Request) (any, error) {
		return s.fullPreview(r.Context(), r.PathValue("id"))
	}))
}

func fullSetup(r actions.Request) (fullpoint.SetupParams, error) {
	bad := errors.New("params must be on, auto, keep, place and binds")
	keep, err := strconv.Atoi(r.Params["keep"])
	truth := func(k string) bool { return r.Params[k] == "true" || r.Params[k] == "false" }
	if r.Target != "full" || len(r.Params) != 5 || err != nil || keep < fullpoint.MinKeep || keep > fullpoint.MaxKeep || !truth("on") || !truth("auto") || !placeRe.MatchString(r.Params["place"]) {
		return fullpoint.SetupParams{}, bad
	}
	out := fullpoint.SetupParams{On: r.Params["on"] == "true", Auto: r.Params["auto"] == "true", Keep: keep, Place: r.Params["place"], Binds: map[string]bool{}}
	for l := range strings.Lines(r.Params["binds"]) { // "+opt" or "-var/lib/flatpak"
		l = strings.TrimSuffix(l, "\n")
		if len(l) < 2 || l[0] != '+' && l[0] != '-' || !validBind(l[1:]) || len(out.Binds) >= 100 {
			return out, bad
		}
		out.Binds[l[1:]] = l[0] == '+'
	}
	return out, nil
}

// Confirm is what is typed before the whole system goes back.
const Confirm = "RESTORE"

func (s *Service) registerFullActions(reg *actions.Registry) {
	plain := func(r actions.Request) error {
		if len(r.Params) != 0 {
			return errors.New("no params")
		}
		return pointID(r)
	}
	reg.Register(actions.Action{Kind: "restore", Name: "full-setup", Risk: actions.Reversible,
		Validate: func(r actions.Request) error { _, err := fullSetup(r); return err },
		Plan: func(_ context.Context, r actions.Request) (actions.Plan, error) {
			return actions.Plan{Summary: "change how full restore points are made", Items: []actions.Item{{ID: "full", Name: "full restore points",
				Detail: fmt.Sprintf("on %s, before updates %s, keep %s, disk %s", r.Params["on"], r.Params["auto"], r.Params["keep"], r.Params["place"])}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			v, err := fullSetup(r)
			if err != nil {
				return actions.Result{}, err
			}
			ctx, cancel := context.WithTimeout(ctx, 16*time.Minute)
			defer cancel()
			return s.call(ctx, "restore.full.setup", v)
		}})
	reg.Register(actions.Action{Kind: "restore", Name: "full-create", Risk: actions.Reversible,
		Validate: func(r actions.Request) error {
			if r.Target != "full" || len(r.Params) != 0 {
				return errors.New("the target must be full")
			}
			return nil
		},
		Plan: one("make a full restore point", ""),
		Run: func(ctx context.Context, _ actions.Request, _ actions.Plan) (actions.Result, error) {
			ctx, cancel := context.WithTimeout(ctx, fullWait)
			defer cancel()
			return s.call(ctx, "restore.full.create", fullpoint.CreateParams{Trigger: points.ByHand, Packages: []string{}})
		}})
	for name, on := range map[string]bool{"full-pin": true, "full-unpin": false} {
		reg.Register(actions.Action{Kind: "restore", Name: name, Risk: actions.Reversible, Validate: plain, Plan: one(name, ""),
			Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
				return s.call(ctx, "restore.full.pin", map[string]any{"id": r.Target, "on": on})
			}})
	}
	reg.Register(actions.Action{Kind: "restore", Name: "full-delete", Risk: actions.Destructive, Validate: plain,
		Plan: one("delete a full restore point", "deleted for good"),
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			ctx, cancel := context.WithTimeout(ctx, 31*time.Minute)
			defer cancel()
			return s.call(ctx, "restore.full.delete", map[string]string{"id": r.Target})
		}})
	reg.Register(actions.Action{Kind: "restore", Name: "full-rollback", Risk: actions.Destructive,
		Validate: func(r actions.Request) error {
			if len(r.Params) != 1 || !hashRe.MatchString(r.Params["hash"]) {
				return errors.New("params must be the preview's hash")
			}
			return pointID(r)
		},
		// The preview the user saw took minutes, so it is not made again: the
		// unit compares its hash before it changes anything.
		Plan: func(_ context.Context, r actions.Request) (actions.Plan, error) {
			return actions.Plan{Summary: "put the whole system back to a restore point", Items: []actions.Item{{ID: r.Target, Name: r.Target, Detail: "preview " + r.Params["hash"][:12]}},
				Blocked: []actions.Blocked{}, Confirm: Confirm}, nil
		},
		Run: func(ctx context.Context, r actions.Request, p actions.Plan) (actions.Result, error) {
			out := actions.Result{Failed: []actions.Blocked{}, Blocked: p.Blocked}
			ctx, cancel := context.WithTimeout(ctx, fullWait)
			defer cancel()
			var res fullpoint.Outcome
			if err := s.cfg.Broker.Call(ctx, "restore.full.rollback", map[string]string{"id": r.Target, "hash": r.Params["hash"]}, &res); err != nil {
				return out, mapped(err)
			}
			if !res.Done {
				return out, actions.Errorf(http.StatusConflict, "full_%s\n%s", res.Error, res.Detail)
			}
			out.Done = max(res.Files, 1)
			for _, f := range slices.Sorted(slices.Values(res.Failed)) {
				out.Failed = append(out.Failed, actions.Blocked{Item: actions.Item{ID: f, Name: f}, Reason: "failed"})
			}
			return out, nil
		}})
}
