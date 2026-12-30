package clean

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// bin is a trash folder; put adds an item deleted days ago (or, with a
// negative number, one without an info file).
type bin struct {
	t   *testing.T
	dir string
}

func newBin(t *testing.T, dir string) bin {
	t.Helper()
	for _, d := range []string{"files", "info"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return bin{t, dir}
}

func (b bin) put(name string, days int) string {
	b.t.Helper()
	p := filepath.Join(b.dir, "files", name)
	if err := os.WriteFile(p, make([]byte, 5000), 0o600); err != nil {
		b.t.Fatal(err)
	}
	if days >= 0 {
		b.date(name, time.Now().Add(-time.Duration(days)*24*time.Hour-time.Hour).Format(infoTime))
	}
	return p
}

func (b bin) date(name, at string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.dir, "info", name+".trashinfo"), []byte("[Trash Info]\nPath=/x\nDeletionDate="+at+"\n"), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

// tend has the worker carry out op and returns its last line.
func tend(t *testing.T, q Request) Line {
	t.Helper()
	q.Items = []Item{}
	b, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	req := filepath.Join(t.TempDir(), "work-trash-1.json")
	if err := os.WriteFile(req, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Work(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(Answer(req))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var l Line
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &l); err != nil || l.Trashed == nil {
		t.Fatalf("%s %v", out, err)
	}
	return l
}

func TestEmptyOnlyWhatIsOld(t *testing.T) {
	home := t.TempDir()
	top := t.TempDir()
	b := newBin(t, filepath.Join(home, ".local/share/Trash"))
	other := newBin(t, filepath.Join(top, fmt.Sprintf(".Trash-%d", os.Getuid())))
	outside := filepath.Join(home, "outside")
	if err := os.WriteFile(outside, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	gone := []string{b.put("old.txt", 31), other.put("disk.txt", 40)}
	folder := filepath.Join(b.dir, "files", "folder")
	if err := errors.Join(os.MkdirAll(filepath.Join(folder, "deep"), 0o700), os.Chmod(filepath.Join(folder, "deep"), 0o500), os.Chmod(folder, 0o500)); err != nil { // #nosec G302 -- a test's own folder
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(b.dir, "files", "link")); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"folder", "link"} {
		b.date(n, "2001-02-03T04:05:06")
		gone = append(gone, filepath.Join(b.dir, "files", n))
	}
	held := b.put("held.txt", 60)
	stay := []string{outside, held, b.put("new.txt", 29), b.put("undated.txt", -1), b.put("nonsense.txt", 0), b.put("future.txt", 0)}
	b.date("nonsense.txt", "yesterday")
	b.date("future.txt", "2999-01-01T00:00:00")

	q := Request{Op: OpTrash, Home: home, Trash: b.dir, Tops: []string{top, "/no/such"}, Except: []string{held}, Before: time.Now().Add(-30 * 24 * time.Hour).Unix()}
	l := tend(t, q)
	if got := *l.Trashed; got.Count != 8 || got.Old != 4 || got.OldBytes <= 0 || got.Bytes <= got.OldBytes || !strings.HasPrefix(got.Oldest, "2001-02-0") {
		t.Fatalf("%+v", got)
	}
	for _, p := range append(gone, stay...) {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("looking changed something: %v", err)
		}
	}
	q.Op = OpEmpty
	if l := tend(t, q); l.Reason != "" || l.Trashed.Old != 4 {
		t.Fatalf("%+v", l)
	}
	for _, p := range gone {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(filepath.Dir(p)), "info", filepath.Base(p)+".trashinfo")); err == nil {
			t.Errorf("the info of %s is still there", p)
		}
	}
	for _, p := range stay {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%v", err)
		}
	}
}

// A trash folder that is a link, or not the user's alone, is none.
func TestTrashThatIsALink(t *testing.T) {
	home, real := t.TempDir(), t.TempDir()
	b := newBin(t, filepath.Join(real, "Trash"))
	p := b.put("old.txt", 90)
	link := filepath.Join(home, "Trash")
	if err := os.Symlink(b.dir, link); err != nil {
		t.Fatal(err)
	}
	if l := tend(t, Request{Op: OpEmpty, Home: home, Trash: link, Before: time.Now().Unix()}); l.Trashed.Count != 0 {
		t.Errorf("%+v", l.Trashed)
	}
	if _, err := os.Lstat(p); err != nil {
		t.Error(err)
	}
}

func TestTrashRequests(t *testing.T) {
	ok := Request{Op: OpEmpty, Home: "/home/me", Trash: "/home/me/.local/share/Trash", Before: 1, Except: []string{"/home/me/.local/share/Trash/files/x"}, Tops: []string{"/data"}}
	if err := ok.check(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Request){
		"no time":          func(q *Request) { q.Before = 0 },
		"a negative time":  func(q *Request) { q.Before = -1 },
		"items":            func(q *Request) { q.Items = []Item{{ID: ID{Ino: 1}, Path: "/home/me/x"}} },
		"a relative mount": func(q *Request) { q.Tops = []string{"data"} },
		"dots in a mount":  func(q *Request) { q.Tops = []string{"/data/../etc"} },
		"held elsewhere":   func(q *Request) { q.Except = []string{"/etc/passwd"} },
		"another op":       func(q *Request) { q.Op = OpRun },
	} {
		q := ok
		if change(&q); q.check() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func FuzzDeletionDate(f *testing.F) {
	for _, s := range []string{"[Trash Info]\nPath=/x\nDeletionDate=2024-01-02T03:04:05\n", "DeletionDate=2024-01-02T03:04:05", "[Trash Info]\r\nDeletionDate=0001-01-01T00:00:00", "[X]\n[Trash Info]\nDeletionDate=2024-13-02T03:04:05", "[Trash Info]\nDeletionDate=2000-01-01T0:00:00"} {
		f.Add(s)
	}
	or := time.Unix(1_700_000_000, 0)
	f.Fuzz(func(t *testing.T, s string) {
		if at := DeletionDate(s, or); !at.Equal(or) && (at.Year() < 1990 || !strings.Contains(s, at.Format(infoTime))) {
			t.Fatalf("%q gave %v", s, at)
		}
	})
}

// What cannot be deleted stays, is named, and does not keep the others.
func TestEmptyWithTrouble(t *testing.T) {
	home := t.TempDir()
	b := newBin(t, filepath.Join(home, "Trash"))
	a, z := b.put("a.txt", 90), b.put("z.txt", 90)
	if err := errors.Join(os.Remove(a), os.MkdirAll(filepath.Join(a, "in"), 0o700)); err != nil {
		t.Fatal(err)
	}
	w := &worker{req: Request{Op: OpEmpty, Home: home, Trash: b.dir, Before: time.Now().Unix()}}
	var last Line
	w.say = func(l Line) error {
		last = l
		return nil
	}
	if os.Getuid() != 0 {
		if err := os.Chmod(filepath.Join(b.dir, "files"), 0o500); err != nil { // #nosec G302 -- a test's own folder
			t.Fatal(err)
		}
		if err := w.trash(t.Context()); err != nil || last.Reason != Failed || last.Detail == "" || last.Trashed.Count != 0 {
			t.Errorf("%+v, %v", last, err)
		}
		if err := os.Chmod(filepath.Join(b.dir, "files"), 0o700); err != nil { // #nosec G302 -- a test's own folder
			t.Fatal(err)
		}
	}
	dir, err := unix.Open(filepath.Join(b.dir, "files"), dirFlags|unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(dir) }()
	if err := discard(dir, "z.txt", ID{Ino: 1}); !errors.Is(err, Changed) {
		t.Errorf("another file: %v", err)
	}
	if err := discard(dir, "none", ID{Ino: 1}); !errors.Is(err, Gone) {
		t.Errorf("no file: %v", err)
	}
	full := errors.New("disk full")
	w.say = func(Line) error { return full }
	if err := w.trash(t.Context()); !errors.Is(err, full) {
		t.Errorf("%v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.say = func(Line) error { return nil }
	if err := w.trash(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	none := 0
	if err := w.each(t.Context(), trash{dir: b.dir}, 1, &none, func(int, string, ID, time.Time) { t.Error("past the limit") }); err != nil {
		t.Error(err)
	}
	for _, p := range []string{a, z} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%v", err)
		}
	}
}

func TestWeigh(t *testing.T) {
	h := newHome(t)
	p := h.put("d/a", strings.Repeat("x", 9000), 0o600)
	d := h.item(filepath.Join(h.dir, "d"))
	one := weigh(t.Context(), d.Path, d.Dev)
	if err := os.Link(p, filepath.Join(h.dir, "d/b")); err != nil {
		t.Fatal(err)
	}
	if two := weigh(t.Context(), d.Path, d.Dev); one < 9000 || two != one {
		t.Errorf("a second name counts again: %d and %d", one, two)
	}
	if n := weigh(t.Context(), d.Path, d.Dev+1) + weigh(t.Context(), p, d.Dev+1) + weigh(t.Context(), h.dir+"/none", d.Dev); n != 0 {
		t.Errorf("another disk counts: %d", n)
	}
}
