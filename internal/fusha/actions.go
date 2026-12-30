package fusha

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/unattended"
)

// RegisterActions adds what a rule may ask of the page (SECURITY S16t).
// Nothing here removes anything for good: space/prepare-plan looks again, so
// that the page opens with a plan to review; space/hold-rebuildable moves the
// build output of projects at rest to the hold area. space/preview is the
// first one's older name, without the look.
func (s *Service) RegisterActions(reg *actions.Registry) {
	target := func(want string) func(actions.Request) error {
		return func(r actions.Request) error {
			if r.Target != want || len(r.Params) != 0 {
				return fmt.Errorf("target must be %q and params empty", want)
			}
			return nil
		}
	}
	reg.Register(actions.Action{Kind: "space", Name: "preview", Risk: actions.Safe, Authority: actions.AuthorityNone, Validate: target("space"), Plan: s.previewAction,
		Run: func(_ context.Context, _ actions.Request, p actions.Plan) (actions.Result, error) {
			return actions.Result{Done: len(p.Items), Failed: []actions.Blocked{}}, nil
		}})
	reg.Register(actions.Action{Kind: "space", Name: "prepare-plan", Risk: actions.Safe, Authority: actions.AuthorityNone, Validate: target("space"), Plan: s.previewAction,
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			if err := s.fresh(ctx); err != nil {
				return actions.Result{}, err
			}
			p, err := s.previewAction(ctx, r)
			return actions.Result{Done: len(p.Items), Failed: []actions.Blocked{}}, err
		}})
	reg.Register(actions.Action{Kind: "space", Name: "hold-rebuildable", Risk: actions.Reversible, Authority: actions.AuthorityNone, Validate: target("projects"), Plan: s.holdPlan, Run: s.holdRun})
}

// scanAge is how old a scan an action may work from.
const scanAge = time.Hour

// fresh scans the home if the last look at it is old, and waits for it.
func (s *Service) fresh(ctx context.Context) error {
	sc, _, ok, err := s.lastScan(ctx)
	if err != nil {
		return err
	}
	if at, err := time.Parse(iso, sc.Finished); ok && err == nil && s.cfg.Now().Sub(at) < scanAge {
		return nil
	}
	started, err := s.StartScan(ctx, "user", "")
	if err != nil {
		return err
	}
	tick := time.NewTicker(scanPoll)
	defer tick.Stop()
	for {
		if r := s.Running(); r == nil || r.ID != started.ID {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
	if sc, _, ok, err = s.lastScan(ctx); err == nil && (!ok || sc.ID != started.ID) {
		err = errors.New("the scan did not finish")
	}
	return err
}

const scanPoll = 200 * time.Millisecond

// restable are the items a rule may hold: build output that comes back
// without a download, of projects nobody works on, by moving it. By path:
// the next scan numbers them anew.
func (s *Service) restable(ctx context.Context) (map[string]Finding, error) {
	found, err := s.Findings(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]Finding{}
	for _, f := range found {
		if f.Preselect && f.offered() && f.Category == "artifact" && f.Label == "rebuild" && len(out) < clean.MaxItems {
			out[f.Path] = f
		}
	}
	return out, nil
}

// holdPlan lists them. With nobody at the screen it runs only if the owner
// allowed that in the page's settings; otherwise it waits for approval.
func (s *Service) holdPlan(ctx context.Context, _ actions.Request) (actions.Plan, error) {
	p := actions.Plan{Summary: "hold the build output of projects at rest (it can be restored until the hold ends)", Items: []actions.Item{}, Blocked: []actions.Blocked{}}
	set, err := s.Settings(ctx)
	if err != nil {
		return p, err
	}
	if !set.AutoHold && unattended.Is(ctx) {
		p.Risk = actions.Destructive
	}
	found, err := s.restable(ctx)
	if err != nil {
		return p, err
	}
	for _, path := range slices.Sorted(maps.Keys(found)) {
		p.Items = append(p.Items, actions.Item{ID: path, Name: found[path].Title, Detail: size(found[path].Bytes)})
	}
	return p, nil
}

// holdRun looks again and holds what was previewed and still qualifies.
func (s *Service) holdRun(ctx context.Context, _ actions.Request, p actions.Plan) (actions.Result, error) {
	out := actions.Result{Failed: []actions.Blocked{}}
	if err := s.fresh(ctx); err != nil {
		return out, err
	}
	found, err := s.restable(ctx)
	if err != nil {
		return out, err
	}
	var ids []int64
	for _, it := range p.Items {
		if f, ok := found[it.ID]; ok {
			ids = append(ids, f.ID)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	plan, err := s.NewPlan(ctx, ids, "hold", "automation")
	if err != nil || len(plan.Steps) == 0 {
		return out, err
	}
	for _, st := range plan.Steps {
		if st.Method != "hold" || st.Label != "rebuild" {
			return out, errors.New("fusha: a rule may only hold what rebuilds")
		}
	}
	done, err := s.start(ctx, plan.ID, plan.Token, "")
	if err != nil {
		return out, err
	}
	select {
	case <-done:
	case <-ctx.Done():
		return out, ctx.Err()
	}
	ended, _, err := s.loadPlan(ctx, plan.ID)
	if err != nil {
		return out, err
	}
	for _, st := range ended.Steps {
		if st.Status == "done" {
			out.Done++
		} else {
			out.Failed = append(out.Failed, actions.Blocked{Item: actions.Item{ID: st.Path, Name: st.Title, Detail: st.Error}, Reason: "failed"})
		}
	}
	return out, nil
}

// Offer says what of a mount could go, for an alert about it; "" if nothing
// was found. It reads the last scan.
func (s *Service) Offer(ctx context.Context, mount string) string {
	found, err := s.Findings(ctx)
	if err != nil {
		return ""
	}
	by := s.reclaim(found, mount)
	var parts []string
	for _, l := range []struct{ label, says string }{{"rebuild", "comes back with one command or by itself"}, {"redownload", "downloads again"}} {
		if by[l.label] > 0 {
			parts = append(parts, size(by[l.label])+" "+l.says)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, ", ") + ". Review it in Hearth, under Disk space."
}

var groupNames = []struct{ id, name string }{
	{"projects", "Project leftovers"}, {"tools", "Tool caches"}, {"ai", "AI models"}, {"editors", "Editors"}, {"desktop", "Desktop and browsers"},
	{"files", "Large files"}, {"system", "System"}, {"docker", "Docker"},
}

func (s *Service) previewAction(ctx context.Context, _ actions.Request) (actions.Plan, error) {
	p := actions.Plan{Summary: "say what could be freed (the Disk space page)", Items: []actions.Item{}, Blocked: []actions.Blocked{}}
	found, err := s.Findings(ctx)
	if err != nil {
		return p, err
	}
	sum := map[string]int64{}
	for _, f := range found {
		if f.offered() {
			sum[f.Group] += f.Bytes - f.Shared
		}
	}
	for _, g := range groupNames {
		if sum[g.id] > 0 {
			p.Items = append(p.Items, actions.Item{ID: g.id, Name: g.name, Detail: size(sum[g.id])})
		}
	}
	slices.SortStableFunc(p.Items, func(a, b actions.Item) int { return int(min(1, max(-1, sum[b.ID]-sum[a.ID]))) })
	return p, nil
}

// offered says whether f can be part of a plan with others.
func (f Finding) offered() bool { return f.InUseBy == "" && !f.Readonly && !f.Alone }

// size is how the page writes n bytes.
func size(n int64) string {
	units := []string{"B", "kB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1000 && i < len(units)-1 {
		v, i = v/1000, i+1
	}
	if v < 10 && i > 1 {
		return strconv.FormatFloat(v, 'f', 1, 64) + " " + units[i]
	}
	return strconv.FormatFloat(v, 'f', 0, 64) + " " + units[i]
}
