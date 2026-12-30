package filetrash

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

type fixture struct {
	a    *Trasher
	home string
	runs [][]string
	reg  *actions.Registry
}

func write(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) *fixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gio := filepath.Join(home, "fake-gio")
	write(t, gio, 0)
	f := &fixture{home: home}
	f.a = &Trasher{Home: home, Gio: gio, Run: func(_ context.Context, _, _ string, argv, _ []string) (string, error) {
		f.runs = append(f.runs, argv)
		return "", nil
	}}
	f.reg = actions.NewRegistry(audit{})
	f.a.Register(f.reg)
	return f
}

type audit struct{}

func (audit) Audit(context.Context, store.AuditEntry) error { return nil }

func (f *fixture) files(t *testing.T, target string, params map[string]string) (actions.Action, actions.Request, actions.Plan) {
	t.Helper()
	a, ok := f.reg.Lookup("files/trash")
	if !ok {
		t.Fatal("files/trash")
	}
	r := actions.Request{Target: target, Params: params}
	if err := a.Validate(r); err != nil {
		t.Fatal(err)
	}
	p, err := a.Plan(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return a, r, p
}

func old(t *testing.T, path string, days int) {
	t.Helper()
	when := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func TestFilesValidate(t *testing.T) {
	f := setup(t)
	a, _ := f.reg.Lookup("files/trash")
	if a.Risk != actions.Destructive || f.reg.AuthorityOf("files/trash", actions.Request{}) != actions.AuthorityNone {
		t.Fatal("files/trash is destructive and never asks for a password")
	}
	bad := []actions.Request{
		{Target: "Downloads", Params: map[string]string{"pattern": "*"}},
		{Target: "/tmp", Params: map[string]string{"pattern": "*"}},
		{Target: "~/../etc", Params: map[string]string{"pattern": "*"}},
		{Target: "~/a/../../etc", Params: map[string]string{"pattern": "*"}},
		{Target: "~/.ssh", Params: map[string]string{"pattern": "*"}},
		{Target: "~/a/.git", Params: map[string]string{"pattern": "*"}},
		{Target: "~/Downloads", Params: map[string]string{}},
		{Target: "~/Downloads", Params: map[string]string{"pattern": "a/b"}},
		{Target: "~/Downloads", Params: map[string]string{"pattern": "[a-z]*"}},
		{Target: "~/Downloads", Params: map[string]string{"pattern": `\*`}},
		{Target: "~/Downloads", Params: map[string]string{"pattern": "*", "days": "-1"}},
		{Target: "~/Downloads", Params: map[string]string{"pattern": "*", "days": "07"}},
		{Target: "~/Downloads", Params: map[string]string{"pattern": "*", "days": "99999"}},
		{Target: "~/Downloads", Params: map[string]string{"pattern": "*", "rm": "-rf"}},
	}
	for _, r := range bad {
		if a.Validate(r) == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	if err := a.Validate(actions.Request{Target: "~/Downloads/old isos", Params: map[string]string{"pattern": "*.iso", "days": "30"}}); err != nil {
		t.Fatal(err)
	}
}

func TestFilesPlanAndRun(t *testing.T) {
	f := setup(t)
	dir := filepath.Join(f.home, "Downloads")
	for _, n := range []string{"a.iso", "b.iso", "new.iso", "c.txt", ".hidden.iso", "sub/d.iso"} {
		write(t, filepath.Join(dir, n), 10)
	}
	for _, n := range []string{"a.iso", "b.iso", "c.txt", ".hidden.iso", "sub/d.iso"} {
		old(t, filepath.Join(dir, n), 40)
	}
	if err := os.Symlink(filepath.Join(dir, "a.iso"), filepath.Join(dir, "link.iso")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.iso"), 0o700); err != nil {
		t.Fatal(err)
	}
	a, r, p := f.files(t, "~/Downloads", map[string]string{"pattern": "*.iso", "days": "30"})
	var names []string
	for _, it := range p.Items {
		names = append(names, it.Name)
	}
	if !slices.Equal(names, []string{"a.iso", "b.iso"}) || len(p.Blocked) != 0 {
		t.Fatalf("only old, matching, direct, regular, non-hidden files: %v %+v", names, p.Blocked)
	}
	res, err := a.Run(context.Background(), r, p)
	if err != nil || res.Done != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	want := []string{"gio", "trash", "--", filepath.Join(dir, "a.iso"), filepath.Join(dir, "b.iso")}
	if len(f.runs) != 1 || !slices.Equal(f.runs[0], want) {
		t.Fatalf("%v", f.runs)
	}
}

func TestFilesAtMost16OldestFirst(t *testing.T) {
	f := setup(t)
	dir := filepath.Join(f.home, "Downloads")
	for i := range 20 {
		p := filepath.Join(dir, fmt.Sprintf("f%02d.log", i))
		write(t, p, 1)
		old(t, p, 100-i)
	}
	_, _, p := f.files(t, "~/Downloads", map[string]string{"pattern": "*.log"})
	if len(p.Items) != maxSelected || p.Items[0].Name != "f00.log" || len(p.Blocked) != 4 {
		t.Fatalf("%d items, first %s, %d blocked", len(p.Items), p.Items[0].Name, len(p.Blocked))
	}
}

func TestFilesRefusesLinkedFolderAndSwaps(t *testing.T) {
	f := setup(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "x.iso"), 1)
	if err := os.Symlink(outside, filepath.Join(f.home, "Linked")); err != nil {
		t.Fatal(err)
	}
	_, _, p := f.files(t, "~/Linked", map[string]string{"pattern": "*"})
	if len(p.Items) != 0 || len(p.Blocked) != 1 || !strings.Contains(p.Blocked[0].Detail, "link") {
		t.Fatalf("%+v", p)
	}
	_, _, p = f.files(t, "~/Missing", map[string]string{"pattern": "*"})
	if len(p.Items) != 0 || len(p.Blocked) != 1 {
		t.Fatalf("%+v", p)
	}
	// A file swapped after the preview is not trashed.
	file := filepath.Join(f.home, "Downloads/a.iso")
	write(t, file, 1)
	a, r, p := f.files(t, "~/Downloads", map[string]string{"pattern": "*.iso"})
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.home, "busy"), 1)
	write(t, file, 2)
	res, err := a.Run(context.Background(), r, p)
	if err != nil || res.Done != 0 || len(res.Failed) != 1 || len(f.runs) != 0 {
		t.Fatalf("%v %+v %v", err, res, f.runs)
	}
}

// FuzzCheckFiles: an accepted files/trash request names a visible folder
// strictly inside the home and a pattern that matches names, never paths.
func FuzzCheckFiles(f *testing.F) {
	f.Add("~/Downloads", "*.iso", "30")
	f.Add("~/a/../b", "*", "0")
	f.Add("~/.ssh", "id_*", "1")
	f.Add("~/a", "../*", "-1")
	f.Fuzz(func(t *testing.T, target, pattern, days string) {
		if validate(actions.Request{Target: target, Params: map[string]string{"pattern": pattern, "days": days}}) != nil {
			return
		}
		const home = "/home/u"
		dir := filepath.Join(home, strings.TrimPrefix(target, "~/"))
		rel, err := filepath.Rel(home, dir)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
			t.Fatalf("%q leaves the home: %q", target, dir)
		}
		for _, part := range strings.Split(rel, "/") {
			if part == "" || strings.HasPrefix(part, ".") {
				t.Fatalf("%q has a hidden or empty part", target)
			}
		}
		if strings.ContainsAny(target+pattern, "\x00\n\r") || strings.ContainsAny(pattern, `/\[`) {
			t.Fatalf("pattern %q or target %q holds a separator or control character", pattern, target)
		}
		if n, err := strconv.Atoi(days); err != nil || n < 0 || n > MaxDays {
			t.Fatalf("days %q", days)
		}
	})
}

func TestTrashChecks(t *testing.T) {
	f := setup(t)
	file := filepath.Join(f.home, "Videos/a.mkv")
	write(t, file, 10)
	write(t, filepath.Join(f.home, ".ssh/id_ed25519"), 10)
	if err := os.Symlink(filepath.Join(f.home, ".ssh"), filepath.Join(f.home, "Videos/keys")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		ok   bool
	}{
		{file, true},
		{f.home, false},
		{filepath.Join(f.home, "Videos"), false},
		{filepath.Join(f.home, ".ssh/id_ed25519"), false},
		{filepath.Join(f.home, "Videos/keys/id_ed25519"), false},
		{filepath.Join(f.home, "Videos/keys"), false},
		{"/etc/passwd", false},
		{filepath.Join(f.home, "Videos/../.ssh/id_ed25519"), false},
	} {
		if _, _, err := f.a.check(c.path); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.path, err)
		}
	}
}

func TestTrashReportsWhatGioDid(t *testing.T) {
	f := setup(t)
	one, two := filepath.Join(f.home, "d/a"), filepath.Join(f.home, "d/b")
	write(t, one, 10)
	write(t, two, 10)
	a, r, p := f.files(t, "~/d", map[string]string{"pattern": "*"})
	f.a.Run = func(context.Context, string, string, []string, []string) (string, error) {
		_ = os.Remove(one)
		return "", errors.New("gio: no room")
	}
	res, err := a.Run(context.Background(), r, p)
	if err != nil || res.Done != 1 || len(res.Failed) != 1 || res.Failed[0].ID != two {
		t.Fatalf("%v %+v", err, res)
	}
}
