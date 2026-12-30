package fusha

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

type audit struct{}

func (audit) Audit(context.Context, store.AuditEntry) error { return nil }

func TestPreviewAction(t *testing.T) {
	f, h := docked(t)
	reg := actions.NewRegistry(audit{})
	f.RegisterActions(reg)
	a, ok := reg.Lookup("space/preview")
	r := actions.Request{Target: "space"}
	if !ok || a.Risk != actions.Safe || reg.AuthorityOf("space/preview", r) != actions.AuthorityNone || a.Validate(r) != nil || a.Validate(actions.Request{Target: "trash"}) == nil {
		t.Fatal("space/preview is safe, asks nothing and has one target")
	}
	p, err := a.Plan(context.Background(), r)
	// Neither the named volume nor what is used or an app's counts.
	if err != nil || len(p.Items) != 1 || p.Items[0].ID != "docker" || p.Items[0].Detail != "12 MB" {
		t.Fatalf("%+v %v", p, err)
	}
	if res, err := a.Run(context.Background(), r, p); err != nil || res.Done != 1 || len(h.calls) != 0 {
		t.Fatalf("a preview changes nothing: %v %+v %v", err, res, h.calls)
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 999: "999 B", 1500: "2 kB", 1_500_000: "1.5 MB", 12_400_000_000: "12 GB"} {
		if got := size(n); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

// ruled is a home with a project at rest and an old scan, and the actions.
func ruled(t *testing.T) (*fixture, *actions.Registry) {
	f := oneProject(t, map[string]int{"Videos/a.mkv": 12 * mb})
	f.scan()
	reg := actions.NewRegistry(audit{})
	f.RegisterActions(reg)
	return f, reg
}

func (f *fixture) autoHold(on bool) {
	set := defaults()
	set.AutoHold = on
	if err := f.SaveSettings(f.t.Context(), set); err != nil {
		f.t.Fatal(err)
	}
}

func TestPreparePlanLooksAgain(t *testing.T) {
	f, reg := ruled(t)
	req := actions.Request{Target: "space"}
	first := must(f.Summary(t.Context())).User.ID
	if u, err := reg.RunUnattended(t.Context(), "space/prepare-plan", req, "automation:1"); err != nil || u.Result.Done == 0 {
		t.Fatalf("%+v %v", u, err)
	}
	if got := must(f.Summary(t.Context())).User.ID; got != first {
		t.Error("a new scan though the last one is fresh")
	}
	f.now = f.now.Add(2 * time.Hour)
	if _, err := reg.RunUnattended(t.Context(), "space/prepare-plan", req, "automation:1"); err != nil {
		t.Fatal(err)
	}
	if got := must(f.Summary(t.Context())).User.ID; got == first {
		t.Error("the scan is old and was not made again")
	}
	if !exists(f.home+"/code/app/.next") || len(f.ops().Past) != 0 {
		t.Error("a prepared plan moves nothing")
	}
}

func TestHoldRebuildable(t *testing.T) {
	f, reg := ruled(t)
	req := actions.Request{Target: "projects"}
	next := f.home + "/code/app/.next"
	// Not allowed in the settings: it waits for the owner.
	if _, err := reg.RunUnattended(t.Context(), "space/hold-rebuildable", req, "automation:1"); !errors.Is(err, actions.ErrNeedsApproval) || !exists(next) {
		t.Fatalf("ran without leave: %v", err)
	}
	f.autoHold(true)
	u, err := reg.RunUnattended(t.Context(), "space/hold-rebuildable", req, "automation:1")
	if err != nil || u.Result.Done != 1 || len(u.Result.Failed) != 0 {
		t.Fatalf("%+v %v", u, err)
	}
	// What downloads again and what does not come back stay.
	if exists(next) || !exists(f.home+"/code/app/node_modules") || !exists(f.home+"/Videos/a.mkv") {
		t.Error("the wrong things were moved")
	}
	held := f.ops().Held
	if len(held) != 1 || held[0].Path != next {
		t.Fatalf("held = %+v", held)
	}
	var origin string
	if err := f.cfg.DB.QueryRowContext(t.Context(), `SELECT origin FROM fusha_plans`).Scan(&origin); err != nil || origin != "automation" {
		t.Errorf("origin %q %v", origin, err)
	}
	// Nothing left: it does nothing, without failing.
	if u, err := reg.RunUnattended(t.Context(), "space/hold-rebuildable", req, "automation:1"); err != nil || u.Result.Done != 0 {
		t.Errorf("%+v %v", u, err)
	}
}

func TestHoldRebuildableLooksAgain(t *testing.T) {
	f, reg := ruled(t)
	f.autoHold(true)
	// The scan is old, and somebody works on the project since.
	put(t, f.home+"/code/app/index.js", 10)
	at := f.now.Add(2 * time.Hour)
	if err := os.Chtimes(f.home+"/code/app/index.js", at, at); err != nil {
		t.Fatal(err)
	}
	f.now = at
	u, err := reg.RunUnattended(t.Context(), "space/hold-rebuildable", actions.Request{Target: "projects"}, "automation:1")
	if err != nil || u.Result.Done != 0 || len(u.Plan.Items) != 1 || !exists(f.home+"/code/app/.next") {
		t.Fatalf("%+v %v", u, err)
	}
}

// A rule never gets a permanent step, whatever is chosen or allowed.
func TestRulesHoldOnly(t *testing.T) {
	f, h := docked(t)
	f.autoHold(true)
	reg := actions.NewRegistry(audit{})
	f.RegisterActions(reg)
	for _, a := range []struct{ key, target string }{{"space/preview", "space"}, {"space/prepare-plan", "space"}, {"space/hold-rebuildable", "projects"}} {
		got, ok := reg.Lookup(a.key)
		if !ok || got.Risk == actions.Destructive || got.Validate(actions.Request{Target: "/home"}) == nil || got.Validate(actions.Request{Target: a.target, Params: map[string]string{"mode": "emergency"}}) == nil {
			t.Errorf("%s takes more than its name says", a.key)
		}
		if _, err := reg.RunUnattended(t.Context(), a.key, actions.Request{Target: a.target}, "automation:1"); err != nil {
			t.Errorf("%s: %v", a.key, err)
		}
	}
	for _, c := range h.calls {
		if strings.Contains(c, "remove") || strings.Contains(c, "prune") || strings.Contains(c, "clean") {
			t.Errorf("a rule had %s run", c)
		}
	}
	var gone int
	if err := f.cfg.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM fusha_ops WHERE method != 'hold' OR label != 'rebuild'`).Scan(&gone); err != nil || gone != 0 {
		t.Errorf("%d steps that are no hold: %v", gone, err)
	}
}

func TestOffer(t *testing.T) {
	f, _ := ruled(t)
	if got := f.Offer(t.Context(), f.home); !strings.Contains(got, "2.0 MB comes back") || !strings.Contains(got, "downloads again. Review it in Hearth") {
		t.Errorf("%q", got)
	}
	if got := f.Offer(t.Context(), "/proc"); got != "" {
		t.Errorf("/proc: %q", got)
	}
}
