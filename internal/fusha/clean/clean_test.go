package clean

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/pathid"
)

type home struct {
	t    *testing.T
	dir  string
	n    int
	work string
}

func newHome(t *testing.T) *home {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &home{t: t, dir: dir, work: t.TempDir()}
}

func (h *home) put(name, text string, mode os.FileMode) string {
	h.t.Helper()
	p := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { // #nosec G301 -- a test's own folder
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		h.t.Fatal(err)
	}
	return p
}

func (h *home) item(p string) Item {
	h.t.Helper()
	id, ok := Identify(p)
	if !ok {
		h.t.Fatalf("cannot identify %s", p)
	}
	h.n++
	return Item{N: int64(h.n), Path: p, ID: id}
}

// do runs a request as the worker does and returns the last line of each item.
func (h *home) do(op string, items ...Item) map[int64]Line {
	h.t.Helper()
	h.n++
	req := filepath.Join(h.work, fmt.Sprintf("work-%s-%d.json", op, h.n))
	b, _ := json.Marshal(Request{Op: op, Home: h.dir, Trash: filepath.Join(h.dir, ".local/share/Trash"), Own: []string{filepath.Join(h.dir, "hearth-data")}, Items: items})
	if err := os.WriteFile(req, b, 0o600); err != nil {
		h.t.Fatal(err)
	}
	if err := Work(context.Background(), req); err != nil {
		h.t.Fatal(err)
	}
	text, err := os.ReadFile(Answer(req))
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[int64]Line{}
	for line := range bytes.Lines(text) {
		var l Line
		if err := json.Unmarshal(line, &l); err != nil {
			h.t.Fatal(err)
		}
		out[l.N] = l
	}
	return out
}

func (h *home) one(op string, it Item, want Reason) Line {
	h.t.Helper()
	l := h.do(op, it)[it.N]
	if l.Reason != want || l.Started {
		h.t.Fatalf("%s %s: %+v, want %q", op, it.Path, l, want)
	}
	return l
}

// shape describes a tree: names, modes, owners, times, contents and links.
func shape(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var st unix.Stat_t
		if err := unix.Lstat(p, &st); err != nil {
			return err
		}
		text := ""
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			raw, err := os.ReadFile(p) // #nosec G122 G304 -- a test's own folder
			if err != nil {
				return err
			}
			text = string(raw)
		case unix.S_IFLNK:
			text, _ = os.Readlink(p)
		}
		rel, _ := filepath.Rel(root, p)
		fmt.Fprintf(&b, "%s %o %d:%d %d %d %q\n", rel, st.Mode, st.Uid, st.Gid, st.Ino, st.Mtim.Nano(), text)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestRestoreBringsBackEverything(t *testing.T) {
	h := newHome(t)
	h.put("code/app/node_modules/a/index.js", "one", 0o640)
	h.put("code/app/node_modules/b/run", "two", 0o755)
	h.put("code/app/node_modules/ro/x", "three", 0o444)
	dir := filepath.Join(h.dir, "code/app/node_modules")
	if err := os.Symlink("../b/run", dir+"/a/link"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dir + "/ro", dir} { // read-only folders, the item itself too
		if err := os.Chmod(d, 0o555); err != nil { // #nosec G302 -- a test's own folder
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755); _ = os.Chmod(dir+"/ro", 0o755) }) // #nosec G302 -- a test's own folder
	odd := h.put("Videos/a % b\u0645 #1?.mkv", "film", 0o600)
	for _, p := range []string{dir, odd} {
		before := shape(t, p)
		it := h.item(p)
		it.Known = p == dir
		l := h.one(OpRun, it, "")
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s is still there", p)
		}
		if held := shape(t, l.Trash); held != before {
			t.Errorf("in the trash:\n%s\nbefore:\n%s", held, before)
		}
		info, err := os.ReadFile(filepath.Join(h.dir, ".local/share/Trash/info", filepath.Base(l.Trash)+".trashinfo"))
		if err != nil || !strings.HasPrefix(string(info), "[Trash Info]\nPath="+h.dir+"/") || strings.ContainsAny(string(info), "#?\u0645") {
			t.Errorf("info %q, %v", info, err)
		}
		it.Trash = l.Trash
		h.one(OpRestore, it, "")
		if after := shape(t, p); after != before {
			t.Errorf("restored:\n%s\nbefore:\n%s", after, before)
		}
		if left, _ := filepath.Glob(filepath.Join(h.dir, ".local/share/Trash/*/*")); len(left) != 0 {
			t.Errorf("left in the trash: %v", left)
		}
	}
}

func TestRestoreNeverOverwrites(t *testing.T) {
	h := newHome(t)
	it := h.item(h.put("a/film.mkv", "old", 0o600))
	it.Trash = h.one(OpRun, it, "").Trash
	h.put("a/film.mkv", "new", 0o600)
	h.one(OpRestore, it, Taken)
	if b, _ := os.ReadFile(it.Path); string(b) != "new" {
		t.Errorf("overwritten: %q", b)
	}
	// Its folder is gone: it is made again.
	if err := os.RemoveAll(filepath.Join(h.dir, "a")); err != nil {
		t.Fatal(err)
	}
	h.one(OpRestore, it, "")
	h.one(OpRestore, it, Gone)
	// The way there is a link now.
	it.Trash = ""
	it.Trash = h.one(OpRun, it, "").Trash
	if err := os.Remove(filepath.Join(h.dir, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(h.dir, "a")); err != nil {
		t.Fatal(err)
	}
	h.one(OpRestore, it, Changed)
}

func TestSwapsAreRefused(t *testing.T) {
	outside := t.TempDir()
	precious := filepath.Join(outside, "film.mkv")
	for name, swap := range map[string]func(h *home, p string) error{
		"a link": func(_ *home, p string) error { return errors.Join(os.Remove(p), os.Symlink(precious, p)) },
		"another file": func(_ *home, p string) error {
			return errors.Join(os.WriteFile(p+"2", []byte("other"), 0o600), os.Rename(p+"2", p))
		},
		"a linked folder": func(h *home, p string) error {
			return errors.Join(os.Rename(filepath.Dir(p), filepath.Join(h.dir, "moved")), os.Symlink(outside, filepath.Dir(p)))
		},
	} {
		for _, del := range []bool{false, true} {
			h := newHome(t)
			if err := os.WriteFile(precious, []byte("precious"), 0o600); err != nil {
				t.Fatal(err)
			}
			p := h.put("Videos/film.mkv", "film", 0o600)
			it := h.item(p)
			it.Delete = del
			next := h.item(h.put("Videos2/next.mkv", "next", 0o600))
			if err := swap(h, p); err != nil {
				t.Fatal(err)
			}
			lines := h.do(OpRun, it, next)
			if lines[it.N].Reason != Changed {
				t.Errorf("%s: %+v", name, lines)
			}
			if _, ok := lines[next.N]; ok {
				t.Errorf("%s: the run went on past a failure", name)
			}
			if b, _ := os.ReadFile(precious); string(b) != "precious" { // #nosec G304 -- a test's own folder
				t.Errorf("%s: the other file is gone", name)
			}
		}
	}
}

// What is swapped in after the check and before the move goes back.
func TestSwapDuringTheMove(t *testing.T) {
	h := newHome(t)
	p := h.put("Videos/film.mkv", "film", 0o600)
	it := h.item(p)
	w := &worker{req: Request{Home: h.dir, Trash: filepath.Join(h.dir, ".local/share/Trash")}}
	_, err := w.hold(it, func(string) error {
		if err := errors.Join(os.Rename(p, p+".old"), os.WriteFile(p, []byte("new"), 0o600)); err != nil {
			t.Fatal(err)
		}
		return nil
	})
	if !errors.Is(err, Changed) {
		t.Errorf("err = %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "new" { // #nosec G304 -- a test's own folder
		t.Errorf("the new file did not come back: %q", b)
	}
}

func TestDeleteRemovesATreeAndFollowsNothing(t *testing.T) {
	h := newHome(t)
	outside := h.put("Documents/keep/me.txt", "x", 0o600)
	dir := filepath.Join(h.dir, "code/app/target")
	for i := range 1500 {
		h.put(fmt.Sprintf("code/app/target/d%d/f%d", i%7, i), "x", 0o444)
	}
	if err := errors.Join(os.Symlink(filepath.Dir(outside), dir+"/link"), os.Chmod(dir+"/d1", 0o500), os.Chmod(dir+"/d2", 0)); err != nil { // #nosec G302 -- a test's own folder
		t.Fatal(err)
	}
	it := h.item(dir)
	w := &worker{req: Request{Home: h.dir}}
	if err := w.delete(it); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Error("it is still there")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("what a link led to was removed")
	}
	if err := w.delete(it); !errors.Is(err, Gone) {
		t.Errorf("again: %v", err)
	}
}

func TestExpireDeletesOnlyItsOwn(t *testing.T) {
	h := newHome(t)
	a, b := h.item(h.put("a/one.iso", "1", 0o600)), h.item(h.put("b/one.iso", "2", 0o600))
	a.Trash, b.Trash = h.one(OpRun, a, "").Trash, h.one(OpRun, b, "").Trash
	if a.Trash == b.Trash {
		t.Fatal("both have one name")
	}
	mine := h.put(".local/share/Trash/files/mine.txt", "mine", 0o600)
	// The owner restored b by hand and put another file in the Trash that
	// got its name.
	if err := errors.Join(os.Rename(b.Trash, b.Path), os.WriteFile(b.Trash, []byte("other"), 0o600)); err != nil {
		t.Fatal(err)
	}
	lines := h.do(OpExpire, a, b)
	if lines[a.N].Reason != "" || lines[b.N].Reason != Changed {
		t.Errorf("%+v", lines)
	}
	if _, err := os.Lstat(a.Trash); err == nil {
		t.Error("a is still held")
	}
	for _, p := range []string{mine, b.Trash, b.Path} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s was deleted", p)
		}
	}
}

func TestWhatIsLeftAlone(t *testing.T) {
	h := newHome(t)
	big := func(name string) Item { return h.item(h.put(name, "x", 0o600)) }
	known := func(it Item) Item { it.Known = true; return it }
	h.put("app/node_modules/.env", "x", 0o600)
	h.put("app/vendor/pkg/test/cert.pem", "x", 0o600)
	h.put("app/plain/pkg/cert.pem", "x", 0o600)
	h.put("app/nested/x/.git/HEAD", "x", 0o600)
	for _, c := range []struct {
		it   Item
		want Reason
	}{
		{big("Videos/a.mkv"), ""},
		{known(h.item(filepath.Join(h.dir, "app/vendor"))), ""},
		{known(h.item(filepath.Join(h.dir, "app/node_modules"))), Secret},
		{h.item(filepath.Join(h.dir, "app/plain")), Secret},
		{h.item(filepath.Join(h.dir, "app/nested")), Git},
		{h.item(filepath.Join(h.dir, "Videos")), Protected},
		{big("hearth-data/hearth.db"), Protected},
		{big(".config/app/state"), Protected},
		{known(big(".ssh/id")), Protected},
		{big("work/.git/objects/pack"), Protected},
		{big("keys/server.key"), Protected},
	} {
		h.one(OpCheck, c.it, c.want)
	}
	gone := big("Videos/b.mkv")
	if err := os.Remove(gone.Path); err != nil {
		t.Fatal(err)
	}
	h.one(OpCheck, gone, Gone)
	// Open in this very process does not count, in another one it does.
	open := big("Videos/c.mkv")
	use := &Use{paths: map[string]string{filepath.Join(h.dir, "app/vendor/pkg/x"): "node"}, files: map[[2]uint64]string{{open.Dev, open.Ino}: "mpv"}}
	if use.By("/elsewhere", open.Dev, open.Ino) != "mpv" || use.By(filepath.Join(h.dir, "app/vendor"), 1, 1) != "node" || use.By(filepath.Join(h.dir, "app/ven"), 1, 1) != "" {
		t.Error("in use")
	}
}

func TestTrackedFiles(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("git is not installed")
	}
	h := newHome(t)
	// A repository made by hand: an index with one entry, "big.bin".
	h.put("repo/.git/HEAD", "ref: refs/heads/main\n", 0o600)
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(h.dir, "repo/.git", d), 0o755); err != nil { // #nosec G301 -- a test's own folder
			t.Fatal(err)
		}
	}
	ran := filepath.Join(h.dir, "ran")
	h.put("repo/.git/config", "[core]\n\trepositoryformatversion = 0\n\tfsmonitor = /usr/bin/touch "+ran+"\n", 0o600)
	h.put("repo/.git/index", string(index("big.bin")), 0o600)
	h.one(OpCheck, h.item(h.put("repo/big.bin", "x", 0o600)), Git)
	h.one(OpCheck, h.item(h.put("repo/new.bin", "x", 0o600)), "")
	if _, err := os.Stat(ran); err == nil {
		t.Error("the repository's own settings started a program")
	}
	// A repository nobody can read is one that may track it.
	h.put("bad/.git", "nonsense", 0o600)
	h.one(OpCheck, h.item(h.put("bad/x.bin", "x", 0o600)), Git)
}

func TestTrashOnItsOwnDisk(t *testing.T) {
	h := newHome(t)
	it := h.item(h.put("Videos/a.mkv", "x", 0o600))
	// Its file system has no trash and none can be made: another device.
	if _, err := trashFor(filepath.Join(h.dir, ".local/share/Trash"), it.Path, it.Dev+1); !errors.Is(err, NoTrash) {
		t.Errorf("err = %v", err)
	}
	// A link in place of the trash is not used.
	if err := errors.Join(os.MkdirAll(filepath.Join(h.dir, ".local/share"), 0o700), os.RemoveAll(filepath.Join(h.dir, ".local/share/Trash")), os.Symlink(t.TempDir(), filepath.Join(h.dir, ".local/share/Trash"))); err != nil {
		t.Fatal(err)
	}
	if (trash{dir: filepath.Join(h.dir, ".local/share/Trash")}).ready(it.Dev, true) {
		t.Error("a linked trash was used")
	}
}

// Whatever path is made up from these parts, none that is allowed is a
// shared folder, holds one, or is in a sealed one.
func TestGuardProperties(t *testing.T) {
	const home = "/home/u"
	g := NewGuard(home, []string{"/home/u/data/hearth"}, []string{"/home/u/Films"})
	parts := []string{"/", "home", "u", "other", ".config", ".local", "share", "Trash", ".cache", "npm", ".ssh", "..", ".", "", "Downloads", "Films", "x", ".git", ".env", "id_rsa", "data", "hearth", "a\nb", "snap", "Code"}
	rng := rand.New(rand.NewPCG(1, 2)) // #nosec G404 -- a test
	allowed := 0
	for range 300_000 {
		p := ""
		for range 1 + rng.IntN(7) {
			p += "/" + parts[rng.IntN(len(parts))]
		}
		if rng.IntN(2) == 0 {
			p = home + p
		}
		known := rng.IntN(2) == 0
		if g.Path(p, known) {
			allowed++
			check(t, g, home, p, known)
		}
	}
	if allowed < 1000 {
		t.Errorf("only %d were allowed: the test says little", allowed)
	}
	for _, p := range []string{home, "/", "/etc/passwd", "/home/other/x", home + "/.config", home + "/.cache", home + "/Films", home + "/data", home + "/data/hearth/db", home + "/x/../.ssh", home + "/x/", home + "/.env", ""} {
		if g.Path(p, true) {
			t.Errorf("%q is allowed", p)
		}
	}
	for _, p := range []string{home + "/Films/a.mkv", home + "/x"} {
		if !g.Path(p, false) {
			t.Errorf("%q is refused", p)
		}
	}
	// Of what is hidden, only a program's whole cache folder goes without
	// the catalog knowing it.
	for p, want := range map[string]bool{"/.cache/npm": true, "/.cache/npm/x": false, "/.cache/.x": false, "/.config/npm": false, "/x/.cache/npm": false, "/.cache/id_rsa": false} {
		if g.Path(home+p, false) != want {
			t.Errorf("%q: %v", p, !want)
		}
	}
	if !g.Path(home+"/.cache/npm/x", true) {
		t.Error("the catalog's folders are refused")
	}
}

// ownCache says whether p is directly in the cache folder and not hidden there.
func ownCache(home, p string) bool {
	return filepath.Dir(p) == home+"/.cache" && !strings.HasPrefix(filepath.Base(p), ".")
}

func check(t *testing.T, g Guard, home, p string, known bool) {
	t.Helper()
	if !strings.HasPrefix(p, home+"/") || filepath.Clean(p) != p {
		t.Fatalf("%q is outside", p)
	}
	if slices.Contains(strings.Split(p, "/"), ".git") || !known && strings.Contains(p, "/.") && !ownCache(home, p) {
		t.Fatalf("%q is hidden", p)
	}
	for _, d := range append(slices.Clone(g.shared), g.sealed...) {
		if p == d || strings.HasPrefix(d, p+"/") {
			t.Fatalf("%q is or holds %q", p, d)
		}
	}
	for _, d := range g.sealed {
		if strings.HasPrefix(p, d+"/") {
			t.Fatalf("%q is in %q", p, d)
		}
	}
}

func FuzzGuard(f *testing.F) {
	for _, s := range []string{"/home/u/x", "/home/u/.cache/npm", "/home/u/.ssh/x", "/home/u/../x", "/home/u"} {
		f.Add(s, true)
		f.Add(s, false)
	}
	g := NewGuard("/home/u", []string{"/home/u/data/hearth"}, nil)
	f.Fuzz(func(t *testing.T, p string, known bool) {
		if g.Path(p, known) {
			check(t, g, "/home/u", p, known)
		}
	})
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte(`{"op":"run","home":"/home/u","trash":"/home/u/.local/share/Trash","own":[],"user":[],"items":[{"n":1,"path":"/home/u/x","dev":1,"ino":2,"born":3}]}`))
	f.Add([]byte(`{"op":"restore","home":"/home/u","trash":"/home/u/T","items":[{"n":1,"path":"/home/u/x","dev":1,"ino":2,"born":3,"trash":"/home/u/T/files/x"}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		q, err := Decode(bytes.NewReader(b))
		if err != nil {
			return
		}
		for _, it := range q.Items {
			if !strings.HasPrefix(it.Path, q.Home+"/") || !CleanPath(it.Path) {
				t.Fatalf("%+v", it)
			}
			if q.Op == OpRestore || q.Op == OpExpire {
				if d, n, ok := inTrash(it.Trash); !ok || filepath.Join(d.dir, "files", n) != it.Trash {
					t.Fatalf("%+v", it)
				}
			}
		}
	})
}

func TestWorkRefusesOtherFiles(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"x.json", "work-run-1.txt", "scan-1.json"} {
		if err := Work(context.Background(), filepath.Join(dir, n)); err == nil {
			t.Errorf("%s was taken", n)
		}
	}
	if err := Work(context.Background(), "work-run-1.json"); err == nil {
		t.Error("a relative path was taken")
	}
	if pathid.Born(dir) == 0 {
		t.Log("this file system keeps no creation time")
	}
}
