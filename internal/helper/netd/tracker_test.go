package netd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// The tracker on a plain directory tree: inotify reports mkdir and rmdir
// the same way on cgroupfs (the root-only namespace test covers the real
// one).
func TestTrackerFollowsCgroups(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "user.slice/user-1000.slice/user@1000.service/app.slice")
	if err := os.MkdirAll(app, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "system.slice/apt-daily.service"), 0o750); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := &Tracker{Root: root}
	initial, err := tr.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Stop()
	if len(initial) != 2 || !slices.ContainsFunc(initial, func(s Scope) bool { return s.App.Key == "unit:apt-daily.service" && s.Level == 2 }) {
		t.Fatalf("initial %+v", initial)
	}

	ff := filepath.Join(app, "app-gnome-firefox-4211.scope")
	if err := os.Mkdir(ff, 0o750); err != nil {
		t.Fatal(err)
	}
	ev := next(t, tr)
	if ev.Gone || ev.Scope.App.Key != "desktop:firefox" || ev.Scope.Level != 5 || ev.Scope.ID == 0 {
		t.Fatalf("added %+v", ev)
	}
	// A cgroup made with a child already inside (the walk catches what
	// the watch could not).
	nested := filepath.Join(app, "app-flatpak-org.mozilla.firefox-5.scope")
	if err := os.MkdirAll(filepath.Join(nested, "inner.scope"), 0o750); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for range 2 {
		got[next(t, tr).Scope.App.Key] = true
	}
	if !got["flatpak:org.mozilla.firefox"] || !got["cmd:inner"] {
		t.Fatalf("nested %v", got)
	}
	if err := os.Remove(ff); err != nil {
		t.Fatal(err)
	}
	if ev := next(t, tr); !ev.Gone || ev.Scope.App.Key != "desktop:firefox" {
		t.Fatalf("removed %+v", ev)
	}
	if n := len(tr.Scopes()); n != 4 {
		t.Fatalf("%d scopes left", n)
	}
}

func next(t *testing.T, tr *Tracker) ScopeEvent {
	t.Helper()
	select {
	case ev := <-tr.Events():
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no scope event")
	}
	return ScopeEvent{}
}

func TestCgroupRoot(t *testing.T) {
	root, err := CgroupRoot()
	if err != nil {
		t.Skip("no cgroup2 here:", err)
	}
	if fi, err := os.Stat(filepath.Join(root, "cgroup.procs")); err != nil || fi.IsDir() {
		t.Fatalf("%s is not a cgroup2 root", root)
	}
}
