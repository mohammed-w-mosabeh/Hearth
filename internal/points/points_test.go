package points

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// world is a small system with a dpkg list, and a store.
type world struct {
	t     *testing.T
	root  string
	store *Store
	now   time.Time
	free  uint64
	calls []string
	reply func(name string, args []string) (string, error)
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, root: t.TempDir(), now: time.Unix(1_790_000_000, 0), free: 90 << 30}
	w.store = &Store{Dir: filepath.Join(t.TempDir(), "points"), Now: func() time.Time { return w.now },
		Free: func(string) (uint64, uint64, error) { return w.free, 100 << 30, nil }}
	w.write("/var/lib/dpkg/status", "", 0o644)
	return w
}

func (w *world) write(name, text string, mode os.FileMode) {
	w.t.Helper()
	at := filepath.Join(w.root, name)
	if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(text), mode); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(at, mode); err != nil {
		w.t.Fatal(err)
	}
}

// packages writes dpkg's list: "name version" or "name version source".
func (w *world) packages(list ...string) {
	var b strings.Builder
	for _, l := range list {
		f := strings.Fields(l)
		b.WriteString("Package: " + f[0] + "\nStatus: install ok installed\nInstalled-Size: 10\nArchitecture: amd64\n")
		if len(f) > 2 {
			b.WriteString("Source: " + f[2] + "\n")
		}
		b.WriteString("Version: " + f[1] + "\nDescription: test\n\n")
		w.write("/var/lib/dpkg/info/"+f[0]+".list", "/.\n/usr\n/usr/share\n/usr/share/"+f[0]+"\n", 0o644)
		w.write("/usr/share/"+f[0], f[0]+" "+f[1], 0o644)
	}
	w.write("/var/lib/dpkg/status", b.String(), 0o644)
}

func (w *world) run(_ context.Context, name string, args ...string) (safeexec.Result, error) {
	w.calls = append(w.calls, name+" "+strings.Join(args, " "))
	if w.reply == nil {
		return safeexec.Result{}, errors.New("no answer")
	}
	out, err := w.reply(name, args)
	return safeexec.Result{Stdout: []byte(out)}, err
}

func (w *world) maker() *Maker {
	return &Maker{Store: w.store, Root: w.root, Run: w.run, Fetch: filepath.Join(w.t.TempDir(), "fetch"),
		State: func(context.Context) State { return State{Kernel: "6.12"} }, Snapshot: func() string { return "20260101T000000.000" }}
}

func (w *world) make(r Request) *Result {
	w.t.Helper()
	w.now = w.now.Add(time.Minute)
	res, err := w.maker().Make(context.Background(), r)
	if err != nil {
		w.t.Fatal(err)
	}
	return res
}

func (w *world) point(id string) *Point {
	w.t.Helper()
	p, err := w.store.Point(id)
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func (w *world) planner() *Planner {
	return &Planner{Store: w.store, Root: w.root, Run: w.run, Stage: filepath.Join(w.store.Dir, "stage"),
		Before: func(ctx context.Context, spare string, names []string) error {
			m := w.maker()
			m.Spare = spare
			_, err := m.Make(ctx, Request{Trigger: ByRollback, Packages: names, Download: No})
			return err
		}}
}

// untar lists a member of a package file.
func untar(t *testing.T, deb, member string) (map[string]*tar.Header, map[string]string) {
	t.Helper()
	b, err := os.ReadFile(deb) // #nosec G304 -- the test made it
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.TrimPrefix(b, []byte("!<arch>\n"))
	for len(b) >= 60 {
		size, err := strconv.Atoi(strings.TrimSpace(string(b[48:58])))
		if err != nil {
			t.Fatal(err)
		}
		name, body := strings.TrimSpace(string(b[:16])), b[60:60+size]
		b = b[60+size+size%2:]
		if name != member {
			continue
		}
		z, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		heads, texts := map[string]*tar.Header{}, map[string]string{}
		for r := tar.NewReader(z); ; {
			h, err := r.Next()
			if errors.Is(err, io.EOF) {
				return heads, texts
			}
			if err != nil {
				t.Fatal(err)
			}
			text, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			heads[h.Name], texts[h.Name] = h, string(text)
		}
	}
	t.Fatalf("no %s", member)
	return nil, nil
}

func TestRepack(t *testing.T) {
	w := newWorld(t)
	w.write("/var/lib/dpkg/status", "Package: other\nStatus: install ok installed\nArchitecture: amd64\nVersion: 1\n\n"+
		"Package: tool\nStatus: install ok installed\nPriority: optional\nArchitecture: amd64\nMulti-Arch: same\nVersion: 1:2.0-1\n"+
		"Conffiles:\n /etc/tool.conf 0123456789abcdef0123456789abcdef\n /etc/tool.old 0123456789abcdef0123456789abcdef obsolete\n /etc/tool.gone 0123456789abcdef0123456789abcdef\n"+
		"Description: a tool\n of many words\n", 0o644)
	w.write("/var/lib/dpkg/info/tool:amd64.list", "/.\n/etc\n/etc/tool.conf\n/etc/tool.gone\n/lib\n/lib/tool.so\n/usr\n/usr/bin\n/usr/bin/tool\n/usr/bin/tool2\n/usr/bin/moved\n/usr/bin/link\n/usr/../etc/shadow\n", 0o644)
	w.write("/var/lib/dpkg/info/tool:amd64.postinst", "#!/bin/sh\n", 0o755)
	w.write("/var/lib/dpkg/diversions", "/usr/bin/moved\n/usr/bin/moved.tool\nother\n", 0o644)
	w.write("/etc/tool.conf", "mine\n", 0o600)
	w.write("/etc/shadow", "secret", 0o600)
	w.write("/usr/lib/tool.so", "so", 0o644)
	w.write("/usr/bin/tool", "tool", 0o755)
	w.write("/usr/bin/moved", "of other", 0o755)
	w.write("/usr/bin/moved.tool", "of tool", 0o755)
	for _, err := range []error{os.Link(filepath.Join(w.root, "/usr/bin/tool"), filepath.Join(w.root, "/usr/bin/tool2")),
		os.Symlink("tool", filepath.Join(w.root, "/usr/bin/link")), os.Symlink("usr/lib", filepath.Join(w.root, "/lib"))} {
		if err != nil {
			t.Fatal(err)
		}
	}
	p := Package{Name: "tool", Arch: "amd64", Version: "1:2.0-1"}
	dst := filepath.Join(t.TempDir(), debName(p))
	if err := (packer{w.root}).pack(context.Background(), p, dst); err != nil {
		t.Fatal(err)
	}
	heads, texts := untar(t, dst, "control.tar.gz")
	if want := "Package: tool\nPriority: optional\nArchitecture: amd64\nMulti-Arch: same\nVersion: 1:2.0-1\nDescription: a tool\n of many words\n"; texts["./control"] != want {
		t.Errorf("control = %q", texts["./control"])
	}
	if texts["./conffiles"] != "/etc/tool.conf\n" || heads["./postinst"] == nil || heads["./postinst"].Mode != 0o755 {
		t.Errorf("conffiles %q, postinst %v", texts["./conffiles"], heads["./postinst"])
	}
	heads, texts = untar(t, dst, "data.tar.gz")
	if h := heads["./lib/"]; h == nil || h.Typeflag != tar.TypeDir {
		t.Errorf("a folder that is a link now: %+v", h)
	}
	if h := heads["./usr/bin/tool2"]; h == nil || h.Typeflag != tar.TypeLink || h.Linkname != "./usr/bin/tool" {
		t.Errorf("hard link: %+v", h)
	}
	if h := heads["./usr/bin/link"]; h == nil || h.Linkname != "tool" {
		t.Errorf("link: %+v", h)
	}
	if texts["./usr/bin/moved"] != "of tool" || texts["./etc/tool.conf"] != "mine\n" || heads["./etc/tool.conf"].Mode != 0o600 || texts["./lib/tool.so"] != "so" {
		t.Errorf("content: %q", texts)
	}
	for n := range heads {
		if strings.Contains(n, "shadow") || strings.Contains(n, "gone") {
			t.Errorf("%s is in it", n)
		}
	}
	// dpkg itself can read it.
	if _, err := os.Stat("/usr/bin/dpkg-deb"); err == nil {
		res, err := safeexec.Run(context.Background(), "points-deb", "-f", dst, "Package", "Version", "Architecture")
		if err != nil || string(res.Stdout) != "Package: tool\nVersion: 1:2.0-1\nArchitecture: amd64\n" {
			t.Errorf("dpkg-deb: %v %q %q", err, res.Stdout, res.Stderr)
		}
	}
	if err := (packer{w.root}).pack(context.Background(), Package{Name: "tool", Arch: "amd64", Version: "9"}, dst+"x"); err == nil {
		t.Error("a version that is not installed was packed")
	}
}

func TestMakeFromFiles(t *testing.T) {
	w := newWorld(t)
	w.packages("app 1.0", "lib 2.0")
	res := w.make(Request{Trigger: ByUpdate, Packages: []string{"app:amd64", "app", "gone:amd64"}, Download: No})
	p := w.point(res.ID)
	if res.Saved != 1 || res.Not != 0 || len(p.Changes) != 1 || p.Changes[0].File == nil || p.Changes[0].File.From != FromFiles || p.Count != 2 {
		t.Fatalf("%+v %+v", res, p)
	}
	if err := w.store.verify(p.Changes[0].File); err != nil {
		t.Error(err)
	}
	list, err := w.store.Packages(res.ID)
	if err != nil || len(list) != 2 {
		t.Errorf("packages: %v %v", list, err)
	}
	// The same version again comes from the first point.
	p = w.point(w.make(Request{Trigger: ByHand, Packages: []string{"app"}, Download: No}).ID)
	if p.Changes[0].File == nil || p.Changes[0].File.From != FromEarlier {
		t.Errorf("%+v", p.Changes[0])
	}
}

func TestMakeSpaceAndTime(t *testing.T) {
	w := newWorld(t)
	w.packages("app 1.0")
	w.free = 15 << 30 // exactly what is never used
	p := w.point(w.make(Request{Trigger: ByUpdate, Packages: []string{"app"}, Download: No}).ID)
	if p.Changes[0].File != nil || p.Changes[0].Not != NotSpace {
		t.Errorf("%+v", p.Changes[0])
	}
	w.free = 90 << 30
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := w.maker().Make(ctx, Request{Trigger: ByHook, Packages: []string{"app"}, Download: No})
	if err != nil {
		t.Fatal(err)
	}
	if p = w.point(res.ID); p.Changes[0].Not != NotTime {
		t.Errorf("%+v", p.Changes[0])
	}
}

const policy = `app:
  Installed: 1.0
  Candidate: 1.1
  Version table:
     1.1 500
        500 http://deb.example/debian trixie/main amd64 Packages
 *** 1.0 500
        500 http://deb.example/debian trixie/main amd64 Packages
        100 /var/lib/dpkg/status
old:
  Installed: 1.0
  Candidate: 1.1
  Version table:
     1.1 500
        500 http://deb.example/debian trixie/main amd64 Packages
 *** 1.0 100
        100 /var/lib/dpkg/status
`

func TestMakeAsksAndFetches(t *testing.T) {
	w := newWorld(t)
	w.packages("app 1.0", "old 1.0")
	m := w.maker()
	serve := func(dir string, names ...string) {
		for _, n := range names {
			if err := os.WriteFile(filepath.Join(dir, n+"_1.0_amd64.deb"), []byte("deb "+n), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.reply = func(name string, args []string) (string, error) {
		switch name {
		case "apt-cache-policies":
			return policy, nil
		case "apt-cache-show":
			return "Package: app\nArchitecture: amd64\nVersion: 1.0\nSize: 1000\n\n", nil
		case "points-download":
			if strings.Contains(strings.Join(args, " "), "--snapshot=") {
				serve(m.dir(), "old")
			} else {
				serve(m.dir(), "app")
			}
			return "", nil
		case "points-deb":
			n, _, _ := strings.Cut(filepath.Base(args[1]), "_")
			return "Package: " + n + "\nVersion: 1.0\nArchitecture: amd64\n", nil
		}
		return "", nil
	}
	req := Request{Trigger: ByUpdate, Packages: []string{"app:amd64", "old:amd64"}, Download: Ask}
	res, err := m.Make(context.Background(), req)
	if err != nil || res.Need == nil || res.ID != "" || res.Need.Bytes != 1000+snapshotLists || res.Need.Packages != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if l, _ := w.store.List(); len(l) != 0 {
		t.Error("a question left a point")
	}
	req.Download = Yes
	if res, err = m.Make(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	from := map[string]string{}
	for _, c := range w.point(res.ID).Changes {
		if c.File != nil {
			from[c.Name] = c.File.From
		}
	}
	if from["app"] != FromSource || from["old"] != FromSnapshot {
		t.Errorf("%v\n%s", from, strings.Join(w.calls, "\n"))
	}
	for _, c := range w.calls {
		f := strings.Fields(c)
		if f[0] == "points-deb" {
			continue // its folder is the test's own
		}
		if err := safeexec.Check(f[0], f[1:]...); err != nil {
			t.Errorf("%s: %v", c, err)
		}
	}
}

// A file that says it is another package is not taken.
func TestTakeChecksFields(t *testing.T) {
	w := newWorld(t)
	w.packages("app 1.0")
	w.write("/var/cache/apt/archives/app_1.0_amd64.deb", "x", 0o644)
	w.reply = func(name string, _ []string) (string, error) {
		return "Package: evil\nVersion: 1.0\nArchitecture: amd64\n", nil
	}
	p := w.point(w.make(Request{Trigger: ByUpdate, Packages: []string{"app"}, Download: No}).ID)
	if p.Changes[0].File.From != FromFiles {
		t.Errorf("%+v", p.Changes[0].File)
	}
	// Nor one that others may write to.
	w = newWorld(t)
	w.packages("app 1.0")
	w.write("/var/cache/apt/archives/app_1.0_amd64.deb", "x", 0o666)
	w.make(Request{Trigger: ByUpdate, Packages: []string{"app"}, Download: No})
	if len(w.calls) != 0 {
		t.Errorf("it was looked at: %v", w.calls)
	}
}

func TestKeepPinDelete(t *testing.T) {
	w := newWorld(t)
	w.packages("app 1.0")
	if err := w.store.Set(Settings{Keep: MinKeep}); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for i := range 6 {
		id := w.make(Request{Trigger: ByHand, Download: No}).ID
		ids = append(ids, id)
		p := w.point(id)
		switch i {
		case 0:
			if err := w.store.Pin(id, true); err != nil {
				t.Fatal(err)
			}
		case 1:
			p.After = &After{Health: Health{OK: true}}
		default:
			p.After = &After{Health: Health{Trouble: []Trouble{{Kind: "names"}}}}
		}
		if i > 0 {
			if err := w.store.update(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	list, err := w.store.List()
	if err != nil {
		t.Fatal(err)
	}
	have := []string{}
	for _, p := range list {
		have = append(have, p.ID)
	}
	if want := []string{ids[5], ids[4], ids[3], ids[1], ids[0]}; !slices.Equal(have, want) {
		t.Errorf("kept %v, want %v", have, want)
	}
	for _, id := range ids[:2] {
		if err := w.store.Delete(id); !errors.Is(err, ErrKept) {
			t.Errorf("deleted %s: %v", id, err)
		}
	}
	if err := w.store.Delete(ids[4]); err != nil {
		t.Error(err)
	}
	for _, id := range []string{ids[4], "../x", "", "20260101T000000Z-zzzzzz"} {
		if err := w.store.Delete(id); !errors.Is(err, ErrNoPoint) {
			t.Errorf("%q: %v", id, err)
		}
	}
}

func TestSweepKeepsSharedFiles(t *testing.T) {
	w := newWorld(t)
	w.packages("app 1.0")
	a := w.make(Request{Trigger: ByUpdate, Packages: []string{"app"}, Download: No}).ID
	b := w.make(Request{Trigger: ByUpdate, Packages: []string{"app"}, Download: No}).ID
	if err := w.store.Delete(a); err != nil {
		t.Fatal(err)
	}
	if err := w.store.verify(w.point(b).Changes[0].File); err != nil {
		t.Error("the file of the other point is gone")
	}
	if err := w.store.Delete(b); err != nil {
		t.Fatal(err)
	}
	if w.store.Used() != 0 {
		t.Error("a file nobody names is still there")
	}
}

// updated makes a point, installs newer versions and records what happened.
func (w *world) updated(before, after []string, names ...string) string {
	w.packages(before...)
	id := w.make(Request{Trigger: ByUpdate, Packages: names, Download: No}).ID
	w.packages(after...)
	w.watch(nil)
	return id
}

func (w *world) watch(trouble []Trouble) {
	w.t.Helper()
	c := &Watcher{Store: w.store, Root: w.root, Busy: func() bool { return false }, Wait: func(context.Context, time.Duration) error { return nil },
		See:     func(context.Context) State { return State{} },
		Compare: func(context.Context, State, State) []Trouble { return trouble }}
	if err := c.Check(context.Background()); err != nil {
		w.t.Fatal(err)
	}
}

func item(l []Item, name string) *Item {
	for i := range l {
		if l[i].Name == name {
			return &l[i]
		}
	}
	return nil
}

func TestPlanRules(t *testing.T) {
	w := newWorld(t)
	id := w.updated([]string{"app 1.0", "libc6 2.40 glibc", "grub-common 2.12 grub2", "linux-image-amd64 6.12 linux-signed-amd64", "postgresql-17 17.1", "same 1", "removed 1.0"},
		[]string{"app 1.1", "libc6 2.41 glibc", "grub-common 2.13 grub2", "linux-image-amd64 6.13 linux-signed-amd64", "postgresql-17 17.2", "same 1", "added 3"},
		"app", "libc6", "grub-common", "linux-image-amd64", "postgresql-17", "removed", "same")
	w.reply = func(string, []string) (string, error) {
		return read + "Inst app [1.1] (1.0 local-deb [amd64])\nInst removed (1.0 local-deb [amd64])\nRemv added [3]\n", nil
	}
	p, err := w.planner().Plan(context.Background(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Back) != 2 || item(p.Back, "app").Then != "1.0" || item(p.Back, "removed") == nil || len(p.Remove) != 1 || item(p.Remove, "added") == nil || len(p.Blocked) != 0 {
		t.Errorf("%+v", p)
	}
	for n, why := range map[string]string{"libc6": StayCore, "grub-common": StayBoot, "linux-image-amd64": StayKernel, "postgresql-17": StayData} {
		if i := item(p.Stay, n); i == nil || i.Why != why || i.File != nil {
			t.Errorf("%s: %+v", n, i)
		}
	}
	// Databases go back only when the user says so, core packages never.
	with, err := w.planner().Plan(context.Background(), id, []string{"postgresql-17:amd64", "libc6:amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if item(with.Back, "postgresql-17") == nil || item(with.Stay, "libc6") == nil || with.Hash == p.Hash {
		t.Errorf("%+v", with)
	}
	if len(with.Blocked) != 0 {
		t.Errorf("blocked: %v", with.Blocked)
	}
}

func TestPlanAlteredAndMissing(t *testing.T) {
	w := newWorld(t)
	id := w.updated([]string{"app 1.0", "late 1.0"}, []string{"app 1.1", "late 1.1"}, "app")
	f := w.point(id).Changes[0].File
	b, err := os.ReadFile(w.store.deb(f.SHA))
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 1
	if err := os.WriteFile(w.store.deb(f.SHA), b, 0o600); err != nil { // #nosec G703 -- in the test's folder
		t.Fatal(err)
	}
	p, err := w.planner().Plan(context.Background(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if i := item(p.Stay, "app"); i == nil || i.Why != StayAltered {
		t.Errorf("app: %+v", p)
	}
	if i := item(p.Stay, "late"); i == nil || i.Why != StayMissing {
		t.Errorf("late: %+v", p)
	}
	if len(p.Back) != 0 || len(w.calls) != 0 {
		t.Errorf("%+v %v", p, w.calls)
	}
}

func TestPlanNeededAndBlocked(t *testing.T) {
	w := newWorld(t)
	id := w.updated([]string{"app 1.0"}, []string{"app 1.1", "added 1"}, "app")
	w.reply = func(_ string, args []string) (string, error) {
		out := read + "Inst app [1.1] (1.0 local-deb [amd64])\n"
		if slices.Contains(args, "added:amd64-") {
			out += "Remv user [1]\nRemv added [1]\n"
		}
		return out, nil
	}
	p, err := w.planner().Plan(context.Background(), id, nil)
	if err != nil || len(p.Remove) != 0 || item(p.Stay, "added") == nil || item(p.Stay, "added").Why != StayNeeded || len(p.Blocked) != 0 {
		t.Errorf("%+v %v", p, err)
	}
	w.reply = func(string, []string) (string, error) {
		return read + "Inst app [1.1] (1.0 local-deb [amd64])\nInst surprise (1 local-deb [amd64])\n", nil
	}
	p, err = w.planner().Plan(context.Background(), id, nil)
	if err != nil || len(p.Blocked) == 0 || item(p.Remove, "added") == nil {
		t.Errorf("%+v %v", p, err)
	}
	// And then nothing is installed.
	w.calls = nil
	out, err := w.planner().Rollback(context.Background(), RollbackRequest{Point: id, Hash: p.Hash})
	if err != nil || out.Error != "blocked" || slices.ContainsFunc(w.calls, func(c string) bool { return strings.HasPrefix(c, "points-rollback") }) {
		t.Errorf("%+v %v", out, err)
	}
}

func TestRollback(t *testing.T) {
	w := newWorld(t)
	id := w.updated([]string{"app 1.0"}, []string{"app 1.1", "added 1"}, "app")
	fail := false
	w.reply = func(name string, args []string) (string, error) {
		if name == "points-rollback" {
			for _, a := range args {
				if strings.HasSuffix(a, ".deb") {
					if _, err := os.Stat(a); err != nil {
						t.Error(err)
					}
				}
			}
			if fail {
				return "dpkg: error\npassword=hunter2\n", errors.New("100")
			}
			w.packages("app 1.0")
			return "", nil
		}
		return read + "Inst app [1.1] (1.0 local-deb [amd64])\nRemv added [1]\n", nil
	}
	p, err := w.planner().Plan(context.Background(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := w.planner().Rollback(context.Background(), RollbackRequest{Point: id, Hash: strings.Repeat("0", 64)})
	if err != nil || out.Error != "changed" {
		t.Errorf("another plan was carried out: %+v %v", out, err)
	}
	fail = true
	w.now = w.now.Add(time.Minute)
	out, err = w.planner().Rollback(context.Background(), RollbackRequest{Point: id, Hash: p.Hash})
	if err != nil || out.Done || out.Error != "failed" || len(out.Left) != 2 || strings.Contains(strings.Join(out.Lines, " "), "hunter2") {
		t.Errorf("%+v %v", out, err)
	}
	fail = false
	w.now = w.now.Add(time.Minute)
	out, err = w.planner().Rollback(context.Background(), RollbackRequest{Point: id, Hash: p.Hash})
	if err != nil || !out.Done {
		t.Errorf("%+v %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(w.store.Dir, "stage")); !errors.Is(err, os.ErrNotExist) {
		t.Error("the stage is still there")
	}
	l, _ := w.store.List()
	if l[0].Trigger != ByRollback || len(l[0].Changes) != 2 || l[0].Changes[0].File == nil {
		t.Errorf("no point from before: %+v", l[0])
	}
}

func TestWatch(t *testing.T) {
	w := newWorld(t)
	w.packages("app 1.0", "stays 1", "goes 1")
	id := w.make(Request{Trigger: ByUpdate, Packages: []string{"app", "stays"}, Download: No}).ID
	w.packages("app 1.1", "stays 1", "new 1")
	w.watch([]Trouble{{Kind: "failed", Unit: "app.service"}})
	p := w.point(id)
	got := map[string]string{}
	for _, c := range p.Changes {
		got[c.Name] = c.Old + ">" + c.New + " " + c.Not
	}
	want := map[string]string{"app": "1.0>1.1 ", "stays": "1>1 ", "goes": "1> unplanned", "new": ">1 "}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if p.After == nil || p.After.Health.OK || len(p.After.Health.Trouble) != 1 {
		t.Errorf("%+v", p.After)
	}
	if _, err := os.Stat(filepath.Join(w.store.Dir, openFile)); err == nil {
		t.Error("still open")
	}
	w.watch(nil) // a second time there is nothing to do
	if w.point(id).After.Health.OK {
		t.Error("the second look changed the first")
	}
}

func TestCompare(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"/etc/systemd/system/web.service", "/usr/lib/systemd/system/db@.service", "/usr/lib/systemd/system/gdm.service", "/usr/lib/systemd/system/port.service"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, n)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/usr/lib/systemd/system/gdm.service", filepath.Join(root, "/etc/systemd/system/display-manager.service")); err != nil {
		t.Fatal(err)
	}
	e := &Eyes{Root: root, Run: func(context.Context, string, ...string) (safeexec.Result, error) {
		return safeexec.Result{Stdout: []byte("line one\nDB_PASSWORD=hunter2\n")}, nil
	}}
	yes, no := true, false
	before := State{Failed: []string{"old.service"}, Active: []string{"web.service", "db@main.service", "gone.service", "gdm.service", "port.service"},
		Ports: []Port{{"tcp", 80, "web.service"}, {"tcp", 99, "port.service"}}, Resolves: &yes, Audit: []string{"known"}}
	now := State{Failed: []string{"old.service", "web.service"}, Active: []string{"port.service"}, Resolves: &no, Audit: []string{"known", "half installed"}}
	got := []string{}
	for _, tr := range e.Compare(context.Background(), before, now) {
		got = append(got, tr.Kind+" "+tr.Unit)
		if strings.Contains(strings.Join(tr.Lines, " "), "hunter2") {
			t.Error("a secret is in the lines")
		}
	}
	if want := []string{"failed web.service", "stopped db@main.service", "display gdm.service", "port port.service", "names ", "audit "}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if l := e.Compare(context.Background(), before, before); len(l) != 0 {
		t.Errorf("nothing changed: %+v", l)
	}
}

// read is how every simulation of apt begins.
const read = "Reading package lists...\n"

const hookText = "VERSION 3\nAPT::Architecture=amd64\nDPkg::x=password\n\n" +
	"app 1.0 amd64 none < 1.1 amd64 none /var/cache/apt/archives/app_1.1_amd64.deb\n" +
	"fresh - - none < 1.0 all none /var/cache/apt/archives/fresh_1.0_all.deb\n" +
	"goes 1 amd64 same > - - none **REMOVE**\n" +
	"app 1.0 amd64 none < 1.1 amd64 none **CONFIGURE**\n" +
	"-x;rm 1 amd64 none < 2 amd64 none /x\n"

func TestHook(t *testing.T) {
	got, err := parseHook(hookText)
	if err != nil || !slices.Equal(got, []string{"app:amd64", "goes:amd64"}) {
		t.Errorf("%v %v", got, err)
	}
	if _, err := parseHook("app_1.0.deb\n"); err == nil {
		t.Error("version 1 was read")
	}
	w := newWorld(t)
	w.packages("app 1.0", "goes 1")
	hook := func() int {
		w.now = w.now.Add(time.Minute)
		if err := w.maker().RunHook(context.Background(), strings.NewReader(hookText)); err != nil {
			t.Fatal(err)
		}
		l, _ := w.store.List()
		return len(l)
	}
	if n := hook(); n != 0 {
		t.Fatal("it worked without consent")
	}
	if err := w.store.Set(Settings{Hook: true, Keep: 20}); err != nil {
		t.Fatal(err)
	}
	if n := hook(); n != 1 {
		t.Fatalf("%d points", n)
	}
	if n := hook(); n != 1 {
		t.Errorf("%d points for the same update", n)
	}
	w.packages("app 1.0", "goes 1", "third 1")
	if n := hook(); n != 2 {
		t.Errorf("%d points after a change", n)
	}
	if err := w.store.Set(Settings{Keep: 20}); err != nil {
		t.Fatal(err)
	}
	w.packages("app 1.0", "goes 1")
	if n := hook(); n != 2 {
		t.Error("it worked after consent was taken back")
	}
}

func TestListening(t *testing.T) {
	proc := t.TempDir()
	put := func(name, text string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(proc, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proc, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("net/tcp", "  sl  local_address rem_address   st\n"+
		"   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 111 1\n"+
		"   1: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 222 1\n"+
		"   2: 0100007F:0051 0100007F:0001 01 00000000:00000000 00:00000000 00000000     0        0 333 1\nbad\n")
	for pid, c := range map[string][2]string{"10": {"111", "0::/system.slice/web.service\n"}, "20": {"222", "0::/user.slice/user-1000.slice/app.scope\n"}, "30": {"333", "0::/system.slice/web.service\n"}} {
		put(pid+"/cgroup", c[1])
		if err := os.Mkdir(filepath.Join(proc, pid, "fd"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("socket:["+c[0]+"]", filepath.Join(proc, pid, "fd", "3")); err != nil {
			t.Fatal(err)
		}
	}
	if got := listening(proc); !slices.Equal(got, []Port{{"tcp", 80, "web.service"}}) {
		t.Errorf("%+v", got)
	}
}

func TestSourceHost(t *testing.T) {
	for text, want := range map[string]string{ // #nosec G101 -- made up
		"# x\ndeb [signed-by=/a] http://user:pw@deb.example.org/debian trixie main\n": "deb.example.org",
		"Types: deb\nURIs: https://a.example/\n":                                      "a.example",
		"deb http://127.0.0.1:81/ x y\n":                                              "",
		"deb cdrom:[x]/ y\n":                                                          "",
	} {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "etc/apt"), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "etc/apt/sources.list"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := (&Eyes{Root: root}).host(); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

func TestMethods(t *testing.T) {
	w := newWorld(t)
	w.packages("app 1.0")
	started := []string{}
	s := &Service{Store: w.store, Record: func(context.Context, string) {}, Kick: func(_ context.Context, u string) error { started = append(started, u); return nil }}
	s.Start = func(ctx context.Context, unit string) error {
		started = append(started, unit)
		if unit == MakeUnit {
			w.now = w.now.Add(time.Minute)
			return w.maker().RunMake(ctx)
		}
		return w.planner().RunPlan(ctx)
	}
	by := map[string]broker.Method{}
	for _, m := range s.Methods() {
		by[m.Name] = m
	}
	call := func(name, params string) (any, error) {
		return by[name].Handle(context.Background(), broker.Caller{}, json.RawMessage(params))
	}
	for name, action := range map[string]string{"restore.rollback": ActionRollback, "restore.setup": ActionManage, "restore.pin": ActionManage, "restore.delete": ActionManage} {
		if m := by[name]; !m.Privileged || m.Action != action || m.Check == nil {
			t.Errorf("%s: %+v", name, m)
		}
	}
	for name, bad := range map[string][]string{
		"restore.list":     {`{"a":1}`},
		"restore.read":     {``, `{}`, `{"id":"../../etc"}`, `{"id":"20260101T000000Z-abcdef","x":1}`},
		"restore.create":   {`{}`, `{"trigger":"hook","packages":[],"download":"no"}`, `{"trigger":"update","packages":["a;b"],"download":"no"}`, `{"trigger":"update","packages":["/x.deb"],"download":"no"}`, `{"trigger":"update","packages":[],"download":"maybe"}`},
		"restore.preview":  {`{}`, `{"point":"x"}`, `{"point":"20260101T000000Z-abcdef","include":["-x"]}`},
		"restore.rollback": {`{"point":"20260101T000000Z-abcdef"}`, `{"point":"20260101T000000Z-abcdef","hash":"x"}`},
		"restore.setup":    {`{"hook":true,"keep":0}`, `{"keep":1000}`, `{"keep":5,"path":"/x"}`},
		"restore.pin":      {`{"id":"x","on":true}`},
		"restore.delete":   {`{"id":""}`},
	} {
		for _, p := range bad {
			var e *broker.Error
			if _, err := call(name, p); !errors.As(err, &e) || e.Code != broker.CodeBadParams {
				t.Errorf("%s %s: %v", name, p, err)
			}
			if c := by[name].Check; c != nil {
				if err := c(context.Background(), json.RawMessage(p)); err == nil {
					t.Errorf("%s %s: asked for a password first", name, p)
				}
			}
		}
	}
	// The ID of a point that is gone raises no password dialog.
	for name, p := range map[string]string{"restore.rollback": `{"point":"20260101T000000Z-abcdef","include":[],"hash":"` + strings.Repeat("a", 64) + `"}`, "restore.pin": `{"id":"20260101T000000Z-abcdef","on":true}`, "restore.delete": `{"id":"20260101T000000Z-abcdef"}`} {
		var e *broker.Error
		if err := by[name].Check(context.Background(), json.RawMessage(p)); !by[name].ConflictFirst || !errors.As(err, &e) || e.Code != broker.CodeNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(started) != 0 {
		t.Fatalf("a bad request started %v", started)
	}
	for i := range maxPerDay + 1 {
		_, err := call("restore.create", `{"trigger":"update","packages":["app:amd64"],"download":"no"}`)
		if (err != nil) != (i == maxPerDay) {
			t.Fatalf("point %d: %v", i, err)
		}
	}
	l, err := s.list()
	if err != nil || len(l.Points) != maxPerDay || !l.Open || l.Points[0].Saved != 1 || l.Points[0].Names[0].Old != "1.0" {
		t.Errorf("%+v %v", l, err)
	}
	a, err := call("restore.preview", `{"point":"`+l.Points[0].ID+`","include":[]}`)
	if err != nil || a.(*Plan).Hash == "" {
		t.Errorf("%+v %v", a, err)
	}
}

func FuzzHook(f *testing.F) {
	f.Add(hookText)
	f.Fuzz(func(t *testing.T, s string) {
		l, err := parseHook(s)
		if err != nil {
			return
		}
		for _, n := range l {
			if safeexec.DebPackageArch(n) != nil {
				t.Errorf("%q", n)
			}
		}
	})
}

func FuzzControl(f *testing.F) {
	f.Add("Package: a\nConffiles:\n /etc/a 0123 obsolete\n /etc/b 0123\nDescription: x\n y")
	f.Fuzz(func(t *testing.T, s string) {
		st := slices.DeleteFunc(strings.Split(s, "\n"), func(l string) bool { return l == "" })
		text, conf := control(st)
		if strings.HasPrefix(text, "Status:") || slices.ContainsFunc(conf, func(c string) bool { return !strings.HasPrefix(c, "/") }) {
			t.Errorf("%q %q", text, conf)
		}
	})
}

// Another file in the place of the one that was looked at is not saved under
// its owner and mode.
func TestSaveNoSwappedFile(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	for _, n := range []string{a, b} {
		if err := os.WriteFile(n, []byte("same size"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fi, err := os.Lstat(a)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := copyFile(&out, a, fi); err != nil || out.String() != "same size" {
		t.Error(err)
	}
	out.Reset()
	if err := copyFile(&out, b, fi); err == nil || out.Len() != 0 {
		t.Errorf("%q %v", out.String(), err)
	}
}
