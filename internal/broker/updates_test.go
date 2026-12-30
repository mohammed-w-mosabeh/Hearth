package broker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func updatesMethods(t *testing.T, repair func(status string) error) (map[string]Method, string) {
	t.Helper()
	dir := t.TempDir()
	put := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "updates"), 0o700); err != nil {
		t.Fatal(err)
	}
	put("status", "Package: a\nStatus: install ok installed\nDescription: x\n Status: install ok unpacked\n\nPackage: b\nStatus: install ok half-configured\n\n")
	put("lock", "")
	out := map[string]Method{}
	for _, m := range UpdatesMethods(UpdatesConfig{Dpkg: dir, Log: filepath.Join(dir, "u.log"), Output: filepath.Join(dir, "out"),
		LastRun: func(text string) any { return len(text) },
		Repair:  func(context.Context) error { return repair(filepath.Join(dir, "status")) }}) {
		out[m.Name] = m
	}
	return out, dir
}

func TestUpdatesRepair(t *testing.T) {
	ctx := context.Background()
	fails := true
	ms, dir := updatesMethods(t, func(status string) error {
		if fails {
			_ = os.WriteFile(filepath.Join(filepath.Dir(status), "out"), []byte("first\n\nlast\xff line\n"), 0o600)
			return errors.New("failed")
		}
		return os.WriteFile(status, []byte("Package: b\nStatus: install ok installed\n"), 0o600)
	})
	m := ms["updates.repair"]
	if !m.Privileged || m.Action != ActionUpdatesRepair {
		t.Fatalf("%+v", m)
	}
	if err := m.Check(ctx, json.RawMessage(`{"unit":"x"}`)); code(err) != CodeBadParams {
		t.Error(err)
	}
	if err := m.Check(ctx, nil); err != nil {
		t.Error(err)
	}
	// dpkg at work: the lock is another open file's.
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDWR, 0) // #nosec G304 -- the test's own folder
	if err != nil {
		t.Fatal(err)
	}
	l := unix.Flock_t{Type: unix.F_WRLCK}
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &l); err != nil {
		t.Fatal(err)
	}
	if err := m.Check(ctx, nil); code(err) != CodeConflict {
		t.Error(err)
	}
	_ = f.Close()

	v, err := m.Handle(ctx, Caller{}, nil)
	if r, ok := v.(RepairResult); err != nil || !ok || r.Done || !slices.Equal(r.Left, []string{"b"}) || !slices.Equal(r.Lines, []string{"first", "last line"}) {
		t.Errorf("%+v %v", v, err)
	}
	fails = false
	v, err = m.Handle(ctx, Caller{}, nil)
	if r, ok := v.(RepairResult); err != nil || !ok || !r.Done || len(r.Left)+len(r.Lines) != 0 {
		t.Errorf("%+v %v", v, err)
	}
	if err := m.Check(ctx, nil); code(err) != CodeConflict {
		t.Error("nothing to repair:", err)
	}
	if _, err := m.Handle(ctx, Caller{}, nil); code(err) != CodeConflict || !m.ConflictFirst {
		t.Error("the state is not looked at again:", err)
	}
	// dpkg died before it wrote its list.
	if err := os.WriteFile(filepath.Join(dir, "updates", "0001"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Check(ctx, nil); err != nil {
		t.Error(err)
	}
}

func TestUpdatesUnattended(t *testing.T) {
	ctx := context.Background()
	ms, dir := updatesMethods(t, nil)
	m := ms["updates.unattended"]
	if v, err := m.Handle(ctx, Caller{}, nil); v != nil || err != nil {
		t.Error(v, err)
	}
	if _, err := m.Handle(ctx, Caller{}, json.RawMessage(`{"file":"/etc/shadow"}`)); code(err) != CodeBadParams {
		t.Error(err)
	}
	name := filepath.Join(dir, "u.log")
	if err := os.WriteFile(name, []byte(strings.Repeat("0123456789abcde\n", maxUnattendedLog/8)), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, err := m.Handle(ctx, Caller{}, nil); err != nil || v != maxUnattendedLog-16 {
		t.Error(v, err)
	}
	// Never through a link.
	if err := os.Rename(name, name+"2"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(name+"2", name); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Handle(ctx, Caller{}, nil); code(err) != CodeFailed {
		t.Error(err)
	}
}
