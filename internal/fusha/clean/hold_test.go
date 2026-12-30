package clean

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func (h *home) worker() *worker {
	return &worker{req: Request{Home: h.dir, Trash: filepath.Join(h.dir, ".local/share/Trash")}, guard: NewGuard(h.dir, nil, nil)}
}

func TestHoldFindsAFreeName(t *testing.T) {
	h := newHome(t)
	bin := filepath.Join(h.dir, ".local/share/Trash")
	long := strings.Repeat("é", 125) + ".iso" // 254 bytes: no room for .trashinfo
	for i, name := range []string{"a/" + long, "b/" + long, "c/" + long} {
		it := h.item(h.put(name, name, 0o600))
		it.Trash = h.one(OpRun, it, "").Trash
		if filepath.Dir(it.Trash) != bin+"/files" || len(filepath.Base(it.Trash)) > 240 || strings.ContainsRune(it.Trash, '\uFFFD') {
			t.Errorf("%d: held as %q", i, it.Trash)
		}
		h.one(OpRestore, it, "")
	}
	// A file somebody put in files/ without an info file keeps its name.
	mine := h.put(".local/share/Trash/files/x.iso", "mine", 0o600)
	it := h.item(h.put("d/x.iso", "x", 0o600))
	if to := h.one(OpRun, it, "").Trash; to != mine+".2" {
		t.Errorf("held as %q", to)
	}
	if b, _ := os.ReadFile(mine); string(b) != "mine" { // #nosec G304 -- a test's own folder
		t.Error("the file in the trash was replaced")
	}
	if _, err := os.Lstat(bin + "/info/x.iso.trashinfo"); err == nil {
		t.Error("an info file was left for a file Hearth did not move")
	}
}

// On a disk of its own the item goes to that disk's trash.
func TestTrashOfAnotherDisk(t *testing.T) {
	const top = "/dev/shm"
	var st, here unix.Stat_t
	made, _ := filepath.Glob(top + "/.Trash*")
	if unix.Lstat(top, &st) != nil || unix.Lstat(t.TempDir(), &here) != nil || st.Dev == here.Dev || len(made) > 0 || unix.Access(top, unix.W_OK) != nil {
		t.Skip("no second file system to test on")
	}
	dir, err := os.MkdirTemp(top, "hearth-test-")
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
		if list, _ := filepath.Glob(top + "/.Trash*"); len(list) > 0 {
			for _, p := range list {
				_ = os.RemoveAll(p)
			}
		}
	})
	h := &home{t: t, dir: dir, work: t.TempDir()}
	w := h.worker()
	w.req.Trash = filepath.Join(t.TempDir(), "Trash") // on the other disk
	hold := func(name string) Item {
		it := h.item(h.put(name, "x", 0o600))
		if it.Trash, err = w.hold(it, noted); err != nil {
			t.Fatal(err)
		}
		return it
	}
	it := hold("a.iso")
	if !strings.HasPrefix(it.Trash, top+"/.Trash-") {
		t.Fatalf("held in %q", it.Trash)
	}
	bin, name, _ := inTrash(it.Trash)
	if b, _ := os.ReadFile(bin.info(name)); !strings.Contains(string(b), "\nPath="+filepath.Base(dir)+"/a.iso\n") {
		t.Errorf("the path is not relative to the disk: %q", b)
	}
	if err := w.restore(it); err != nil {
		t.Error(err)
	}
	// The administrator's shared trash comes first, if it is sticky.
	if err := errors.Join(os.Mkdir(top+"/.Trash", 0o700), unix.Chmod(top+"/.Trash", 0o1777)); err != nil {
		t.Fatal(err)
	}
	if it := hold("b.iso"); !strings.HasPrefix(it.Trash, top+"/.Trash/") {
		t.Errorf("held in %q", it.Trash)
	}
	if err := errors.Join(os.RemoveAll(top+"/.Trash"), os.RemoveAll(bin.dir), os.WriteFile(bin.dir, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	last := h.item(h.put("c.iso", "x", 0o600))
	if _, err := w.hold(last, noted); !errors.Is(err, NoTrash) {
		t.Errorf("no trash can be made there: %v", err)
	}
	if _, err := os.Lstat(last.Path); err != nil {
		t.Error("it is gone all the same")
	}
}

// Whatever is wrong on the way, the file stays where it is.
func TestHoldThatCannotBe(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(h *home, bin string) error
		want  error
	}{
		"the folder is gone": {func(h *home, _ string) error {
			return os.Rename(filepath.Join(h.dir, "a"), filepath.Join(h.dir, "b"))
		}, Gone},
		"another user's": {func(h *home, _ string) error {
			if os.Getuid() != 0 {
				return errSkip
			}
			return os.Lchown(filepath.Join(h.dir, "a/x.iso"), 1234, 1234)
		}, Foreign},
		"info cannot be written": {func(h *home, bin string) error {
			if os.Getuid() == 0 {
				return errSkip
			}
			return errors.Join(os.MkdirAll(bin+"/files", 0o700), os.MkdirAll(bin+"/info", 0o500))
		}, unix.EACCES},
		"files cannot be read": {func(h *home, bin string) error {
			if os.Getuid() == 0 {
				return errSkip
			}
			return errors.Join(os.MkdirAll(bin+"/info", 0o700), os.MkdirAll(bin+"/files", 0o300))
		}, unix.EACCES},
		"its folder is read-only": {func(h *home, _ string) error {
			if os.Getuid() == 0 {
				return errSkip
			}
			return os.Chmod(filepath.Join(h.dir, "a"), 0o500) // #nosec G302 -- a test's own folder
		}, unix.EACCES},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			it := h.item(h.put("a/x.iso", "x", 0o600))
			w := h.worker()
			err := c.spoil(h, w.req.Trash)
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(h.dir, "a"), 0o700) }) // #nosec G302 -- a test's own folder
			if errors.Is(err, errSkip) {
				t.Skip("not as this user")
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.hold(it, noted); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
			if left, _ := os.ReadDir(w.req.Trash + "/info"); len(left) > 0 {
				t.Errorf("an info file is left: %v", left)
			}
		})
	}
}

var errSkip = errors.New("skip")

func noted(string) error { return nil }

func TestRestoreAndExpireThatCannotBe(t *testing.T) {
	h := newHome(t)
	w := h.worker()
	it := h.item(h.put("a/x.iso", "x", 0o600))
	it.Trash = h.one(OpRun, it, "").Trash
	other := it
	other.Trash = filepath.Join(h.dir, "elsewhere/files/x.iso")
	moved := it
	moved.Trash += ".9"
	for _, c := range []Item{other, moved} {
		if err := w.restore(c); !errors.Is(err, Gone) {
			t.Errorf("restore %s: %v", c.Trash, err)
		}
		if err := w.expire(c); !errors.Is(err, Gone) {
			t.Errorf("expire %s: %v", c.Trash, err)
		}
	}
	// The way back leads through what is now a file, or out by a link.
	if err := errors.Join(os.Remove(filepath.Join(h.dir, "a")), os.WriteFile(filepath.Join(h.dir, "a"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := w.restore(it); !errors.Is(err, Changed) {
		t.Errorf("through a file: %v", err)
	}
	deep := it
	deep.Path = filepath.Join(h.dir, "a/b/c/x.iso")
	if err := w.restore(deep); !errors.Is(err, Changed) {
		t.Errorf("a folder below a file: %v", err)
	}
	if err := errors.Join(os.Remove(filepath.Join(h.dir, "a")), os.Symlink(t.TempDir(), filepath.Join(h.dir, "a"))); err != nil {
		t.Fatal(err)
	}
	if err := w.restore(it); !errors.Is(err, Changed) {
		t.Errorf("through a link: %v", err)
	}
	if _, err := os.Lstat(it.Trash); err != nil {
		t.Fatal("it is no longer held")
	}
	if err := w.restore(Item{Path: filepath.Join(h.dir, "new/way/x.iso"), ID: it.ID, Trash: it.Trash}); err != nil {
		t.Errorf("to a folder that has to be made: %v", err)
	}
}

func TestRemoveChecksWhatItOpened(t *testing.T) {
	h := newHome(t)
	h.put("d/x", "x", 0o600)
	h.put("f", "x", 0o600)
	d, f := h.item(filepath.Join(h.dir, "d")), h.item(filepath.Join(h.dir, "f"))
	dir, err := openDir(h.dir, h.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(dir) }()
	wrong := ID{Dev: d.Dev, Ino: d.Ino + 1_000_000}
	if err := remove(dir, "d", wrong); !errors.Is(err, Changed) {
		t.Errorf("another folder: %v", err)
	}
	if err := remove(dir, "f", wrong); !errors.Is(err, Changed) {
		t.Errorf("another file: %v", err)
	}
	if err := remove(dir, "none", wrong); !errors.Is(err, Gone) {
		t.Errorf("nothing: %v", err)
	}
	// Another file system below is not entered.
	fd, err := openDir(h.dir, d.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := empty(fd, d.Dev+1, 0); !errors.Is(err, Foreign) {
		t.Errorf("another disk: %v", err)
	}
	if err := errors.Join(h.worker().delete(f), h.worker().delete(d)); err != nil {
		t.Error(err)
	}
	if err := h.worker().delete(Item{Path: filepath.Join(h.dir, "no/way"), ID: d.ID}); !errors.Is(err, Gone) {
		t.Errorf("no folder: %v", err)
	}
	// Without the read bit, which only a user that is not root meets.
	for _, mode := range []os.FileMode{0, 0o300} {
		h.put("shut/in/x", "x", 0o600)
		shut := h.item(filepath.Join(h.dir, "shut"))
		if err := errors.Join(os.Chmod(shut.Path+"/in", mode), os.Chmod(shut.Path, mode)); err != nil {
			t.Fatal(err)
		}
		if err := h.worker().delete(shut); err != nil {
			t.Errorf("mode %o: %v", mode, err)
		}
	}
}

func TestMeasure(t *testing.T) {
	h := newHome(t)
	p := h.put("d/a", strings.Repeat("x", 9000), 0o600)
	d := h.item(filepath.Join(h.dir, "d"))
	one, err := measure(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(p, filepath.Join(h.dir, "d/b")); err != nil {
		t.Fatal(err)
	}
	if two, err := measure(t.Context(), d); err != nil || two != one {
		t.Errorf("a second name counts again: %d and %d, %v", one, two, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := measure(ctx, d); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	far := d
	far.Dev++
	if _, err := measure(t.Context(), far); !errors.Is(err, Foreign) {
		t.Errorf("another disk: %v", err)
	}
	if os.Getuid() != 0 {
		h.put("d/shut/x", "x", 0o600)
		shut := filepath.Join(h.dir, "d/shut")
		if err := os.Chmod(shut, 0); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(shut, 0o700) }() // #nosec G302 -- a test's own folder
		if _, err := measure(t.Context(), d); !errors.Is(err, Foreign) {
			t.Errorf("a folder nobody can look into: %v", err)
		}
	}
	for _, p := range []string{"none", "../x"} {
		if _, ok := Identify(filepath.Join(h.dir, p)); ok {
			t.Errorf("%s was identified", p)
		}
	}
	if _, ok := Identify("/dev/null"); ok {
		t.Error("a device was identified")
	}
}

func TestRequestsThatAreRefused(t *testing.T) {
	good := func() Request {
		return Request{Op: OpRun, Home: "/home/me", Trash: "/home/me/.local/share/Trash", Items: []Item{{N: 1, Path: "/home/me/a/b", ID: ID{Dev: 1, Ino: 2}}}}
	}
	if err := good().check(); err != nil {
		t.Fatal(err)
	}
	many := make([]string, maxNames+1)
	for i := range many {
		many[i] = "/home/me/x"
	}
	for name, spoil := range map[string]func(q *Request){
		"operation":           func(q *Request) { q.Op = "wipe" },
		"a time":              func(q *Request) { q.Before = 5 },
		"no time":             func(q *Request) { q.Op = OpTrash },
		"items to empty":      func(q *Request) { q.Op, q.Before = OpEmpty, 5 },
		"home":                func(q *Request) { q.Home = "/" },
		"trash":               func(q *Request) { q.Trash = "Trash" },
		"own":                 func(q *Request) { q.Own = []string{"/a/../b"} },
		"user":                func(q *Request) { q.User = []string{"b"} },
		"top":                 func(q *Request) { q.Op, q.Before, q.Items, q.Tops = OpTrash, 5, nil, []string{"x"} },
		"except":              func(q *Request) { q.Op, q.Before, q.Items, q.Except = OpTrash, 5, nil, []string{"/home/me/x"} },
		"outside the home":    func(q *Request) { q.Items[0].Path = "/etc/passwd" },
		"the home":            func(q *Request) { q.Items[0].Path = "/home/me" },
		"no inode":            func(q *Request) { q.Items[0].Ino = 0 },
		"twice":               func(q *Request) { q.Items = append(q.Items, q.Items[0]) },
		"another project":     func(q *Request) { q.Items[0].Project = "/home/me/c" },
		"many programs":       func(q *Request) { q.Items[0].Programs = many },
		"condition elsewhere": func(q *Request) { q.Items[0].Unless = []string{"/etc"} },
		"held already":        func(q *Request) { q.Items[0].Trash = "/home/me/.local/share/Trash/files/b" },
		"not held":            func(q *Request) { q.Op = OpRestore },
		"no trash":            func(q *Request) { q.Op, q.Items[0].Trash = OpExpire, "/home/me/a/b" },
		"too many": func(q *Request) {
			for i := range int64(MaxItems) {
				q.Items = append(q.Items, Item{N: i + 2, Path: "/home/me/a/c", ID: ID{Ino: 1}})
			}
		},
	} {
		q := good()
		if spoil(&q); q.check() == nil {
			t.Errorf("%s was taken", name)
		}
	}
	for _, text := range []string{"", "{}{}", `{"op":"run","path":"/x"}`, `[]`} {
		if _, err := Decode(strings.NewReader(text)); err == nil {
			t.Errorf("%q was taken", text)
		}
	}
	if Busy.Error() != "in_use" {
		t.Error(Busy.Error())
	}
}

func TestWorkStopsWhenItCannotAnswer(t *testing.T) {
	h := newHome(t)
	it := h.item(h.put("a/x.iso", "x", 0o600))
	w := h.worker()
	w.req.Op, w.req.Items = OpRun, []Item{it}
	full := errors.New("disk full")
	w.proc, w.say = "/proc", func(Line) error { return full }
	// The place is noted before the move; if that fails the caller hears it.
	if err := w.run(t.Context()); !errors.Is(err, full) {
		t.Errorf("%v", err)
	}
	it.Delete = true
	w.req.Items = []Item{it}
	if err := w.run(t.Context()); !errors.Is(err, full) {
		t.Errorf("%v", err)
	}
	if _, err := os.Lstat(it.Path); err != nil {
		t.Error("moved or deleted though it could not be noted")
	}
	w.proc = "/none"
	if err := w.run(t.Context()); err == nil || errors.Is(err, full) {
		t.Errorf("nobody can say what is in use: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := w.run(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	// An answer is never written over.
	req := filepath.Join(h.work, "work-run-7.json")
	if err := errors.Join(os.WriteFile(req, []byte(`{"op":"run","home":"`+h.dir+`","trash":"`+h.dir+`/T","items":[]}`), 0o600), os.WriteFile(Answer(req), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := Work(t.Context(), req); !errors.Is(err, os.ErrExist) {
		t.Errorf("%v", err)
	}
	if err := errors.Join(os.Remove(Answer(req)), os.WriteFile(req, []byte("{"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := Work(t.Context(), req); err == nil {
		t.Error("half a request was taken")
	}
	if err := Work(t.Context(), filepath.Join(h.work, "work-run-8.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%v", err)
	}
}
