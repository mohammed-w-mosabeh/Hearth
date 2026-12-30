package clean

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec/gittest"
)

func TestProjectGit(t *testing.T) {
	h := newHome(t)
	h.put("app/package.json", "{}", 0o600)
	h.put("app/pnpm-lock.yaml", "", 0o600)
	h.put("app/a b.txt", "one", 0o600)
	h.put("app/.gitignore", "node_modules\n", 0o600)
	app := filepath.Join(h.dir, "app")
	look := func() *Info {
		t.Helper()
		return h.one(OpProject, h.item(app), "").Info
	}
	if i := look(); i.Git != "none" || i.Commit != 0 || !slices.Equal(i.Files, []string{"pnpm-lock.yaml"}) || i.Keep || i.By != "" {
		t.Errorf("no repository: %+v", i)
	}
	gittest.Init(t, app)
	if i := look(); i.Git != "dirty" || i.Commit != 0 {
		t.Errorf("no commit: %+v", i)
	}
	gittest.Commit(t, app)
	h.put("app/node_modules/x.js", "x", 0o600) // ignored
	if i := look(); i.Git != "clean" || time.Since(time.Unix(i.Commit, 0)) > time.Hour {
		t.Errorf("committed: %+v", i)
	}
	h.put("app/new.txt", "x", 0o600)
	if i := look(); i.Git != "dirty" {
		t.Errorf("a new file: %+v", i)
	}
	if err := os.Remove(filepath.Join(app, "new.txt")); err != nil {
		t.Fatal(err)
	}
	h.put("app/a b.txt", "two", 0o600)
	if i := look(); i.Git != "dirty" {
		t.Errorf("a changed file: %+v", i)
	}

	// Looking runs nothing the repository's settings name.
	ran := filepath.Join(h.dir, "ran")
	gittest.Config(t, app, "filter.evil.clean", "touch "+ran+"; cat")
	gittest.Config(t, app, "core.fsmonitor", "touch "+ran)
	h.put("app/.gitattributes", "* filter=evil\n", 0o600)
	look()
	if _, err := os.Lstat(ran); err == nil {
		t.Error("a program of the repository was run")
	}
}

func TestProjectKeepAndRunning(t *testing.T) {
	h := newHome(t)
	h.put("app/package.json", "{}", 0o600)
	app := filepath.Join(h.dir, "app")
	h.put("app/.hearth-keep", "# mine\ntarget\n./web/dist/\n", 0o600)
	if i := h.one(OpProject, h.item(app), "").Info; i.Keep || !slices.Equal(i.Kept, []string{"target", "web/dist"}) {
		t.Errorf("kept = %+v", i)
	}
	// A link in its place cannot be read, so everything stays.
	if err := os.Remove(filepath.Join(app, KeepFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hostname", filepath.Join(app, KeepFile)); err != nil {
		t.Fatal(err)
	}
	if i := h.one(OpProject, h.item(app), "").Info; !i.Keep {
		t.Errorf("a linked keep file: %+v", i)
	}

	// A program that works in the project locks what was built there; a
	// shell that stands in it does not.
	proc := t.TempDir()
	add := func(pid int, comm string) {
		d := filepath.Join(proc, strconv.Itoa(pid))
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "comm"), []byte(comm+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(app, "src"), filepath.Join(d, "cwd")); err != nil {
			t.Fatal(err)
		}
	}
	add(1<<30, "bash")
	if u, err := InUse(proc); err != nil || u.Working(app) != "" {
		t.Errorf("a shell counts as work: %v", err)
	}
	add(1<<30+1, "node")
	u, err := InUse(proc)
	if err != nil || u.Working(app) != "node" || u.Working(app+"2") != "" {
		t.Errorf("working = %q, %v", u.Working(app), err)
	}
	h.put("app/node_modules/x.js", "x", 0o600)
	it := h.item(filepath.Join(app, "node_modules"))
	it.Known, it.Project = true, app
	free := it
	free.Project = ""
	w := &worker{req: Request{Home: h.dir}, guard: NewGuard(h.dir, nil, nil)}
	if _, by, err := w.check(context.Background(), it, u); err != Busy || by != "node" { //nolint:errorlint // a Reason
		t.Errorf("check = %q, %v", by, err)
	}
	// A program can lock what it has not open, and so can a folder in use.
	for _, c := range []struct {
		programs, unless []string
		by               string
	}{
		{[]string{"code", "node"}, nil, "node"},
		{[]string{"nod"}, []string{filepath.Join(h.dir, "none")}, ""},
		{nil, []string{filepath.Join(app, "node_modules")}, "node_modules"},
	} {
		x := free
		x.Programs, x.Unless = c.programs, c.unless
		want := error(nil)
		if c.by != "" {
			want = Busy
		}
		if _, by, err := w.check(context.Background(), x, u); err != want || by != c.by { //nolint:errorlint // a Reason
			t.Errorf("programs %q, unless %q: %q, %v", c.programs, c.unless, by, err)
		}
	}
}

func TestParseKeep(t *testing.T) {
	for in, want := range map[string]struct {
		all   bool
		names []string
	}{
		"":                  {true, nil},
		"# a note\n":        {true, nil},
		"target\r\n/x\n":    {true, nil}, // not understood
		"../x\n":            {true, nil},
		"a/../b":            {true, nil},
		".":                 {true, nil},
		"a\x00b":            {true, nil},
		"\xff":              {true, nil},
		"target\n a/b/ \n":  {false, []string{"target", "a/b"}},
		"node_modules\r\n#": {false, []string{"node_modules"}},
	} {
		if all, names := ParseKeep([]byte(in)); all != want.all || !slices.Equal(names, want.names) {
			t.Errorf("ParseKeep(%q) = %v %q", in, all, names)
		}
	}
}

func FuzzParseKeep(f *testing.F) {
	for _, s := range []string{"", "target\n", "# x\n./a/b/\n", "../a", "/", "a\x00", "\xff"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		all, names := ParseKeep(b)
		if all != (len(names) == 0) {
			t.Fatalf("%v with %q", all, names)
		}
		for _, n := range names {
			if !filepath.IsLocal(n) || filepath.Clean(n) != n || n == "." {
				t.Fatalf("%q is no folder of the project", n)
			}
		}
	})
}

func FuzzGitIndex(f *testing.F) {
	f.Add([]byte("a.txt\n  ctime: 1:2\n  mtime: 1:2\n  dev: 1\tino: 2\n  uid: 0\tgid: 0\n  size: 3\tflags: 0\n"))
	f.Add([]byte("\"a\\303\\251\"\n  mtime: x\n  size: \n"))
	f.Add([]byte("../../etc/passwd\n  mtime: 1:0\n  size: 1\tflags: 0\n"))
	dir := f.TempDir()
	f.Fuzz(func(_ *testing.T, b []byte) { changed(dir, b) })
}
