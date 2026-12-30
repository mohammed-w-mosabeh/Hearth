package broker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// spaceRig is the methods with a folder for each place and a systemd whose
// apt unit deletes the packages.
type spaceRig struct {
	ms              map[string]Method
	archives, dumps string
	sd              *oneshot
	ran             [][]string
	fail            bool
}

func newSpace(t *testing.T) *spaceRig {
	t.Helper()
	r := &spaceRig{ms: map[string]Method{}, archives: t.TempDir(), dumps: t.TempDir()}
	clean := func() bool {
		debs, _ := filepath.Glob(filepath.Join(r.archives, "*.deb"))
		for _, d := range debs {
			_ = os.Remove(d)
		}
		return true
	}
	r.sd = &oneshot{do: map[string]func() bool{"hearth-space-apt@clean.service": clean, "hearth-space-apt@autoclean.service": func() bool { return true }}}
	for _, m := range SpaceMethods(SpaceConfig{Archives: r.archives, Dumps: r.dumps, Poll: time.Millisecond,
		Bus: func(context.Context) (SystemBus, error) { return r.sd, nil },
		Run: func(_ context.Context, name string, args ...string) (safeexec.Result, error) {
			r.ran = append(r.ran, append([]string{name}, args...))
			if r.fail {
				return safeexec.Result{ExitCode: 1, Stderr: []byte("no journal")}, nil
			}
			return safeexec.Result{}, safeexec.Check(name, args...)
		}}) {
		if !m.Privileged || m.Action != ActionSpaceClean || m.Check == nil {
			t.Errorf("%s is not behind polkit, or asks before it checks", m.Name)
		}
		r.ms[m.Name] = m
	}
	return r
}

func (r *spaceRig) call(name, params string) (any, error) {
	return r.ms[name].Handle(context.Background(), Caller{}, json.RawMessage(params))
}

func codeOf(err error) int {
	var be *Error
	if errors.As(err, &be) {
		return be.Code
	}
	return 0
}

// A method's Check refuses before polkit is asked, and Handle does too.
func TestSpaceParams(t *testing.T) {
	r := newSpace(t)
	for name, bad := range map[string][]string{
		"space.apt_clean": {``, `null`, `{}`, `{"mode":""}`, `{"mode":"dist-upgrade"}`, `{"mode":"clean "}`, `{"mode":["clean"]}`, `{"mode":"clean","dir":"/etc"}`},
		"space.journal_vacuum": {``, `{}`, `{"max_size_mb":99}`, `{"max_size_mb":4097}`, `{"max_size_mb":-100}`, `{"max_size_mb":"100"}`, `{"max_size_mb":100.5}`,
			`{"max_age_days":6}`, `{"max_age_days":3651}`, `{"max_age_days":0}`, `{"max_size_mb":100,"max_age_days":7}`, `{"max_size_mb":100,"x":1}`},
		"space.coredump_clean": {``, `{}`, `{"older_than_days":0}`, `{"older_than_days":3651}`, `{"older_than_days":-1}`, `{"older_than_days":"7"}`, `{"older_than_days":7,"path":"/etc"}`},
	} {
		for _, p := range bad {
			if err := r.ms[name].Check(context.Background(), json.RawMessage(p)); codeOf(err) != CodeBadParams {
				t.Errorf("%s %s: %v", name, p, err)
			}
			if _, err := r.call(name, p); codeOf(err) != CodeBadParams {
				t.Errorf("%s %s ran: %v", name, p, err)
			}
		}
	}
	if len(r.ran) != 0 {
		t.Fatalf("ran %v", r.ran)
	}
}

func TestJournalVacuum(t *testing.T) {
	r := newSpace(t)
	for p, want := range map[string]string{
		`{"max_size_mb":100}`: "--vacuum-size=100M", `{"max_size_mb":4096}`: "--vacuum-size=4096M", `{"max_size_mb":750}`: "--vacuum-size=750M",
		`{"max_age_days":7}`: "--vacuum-time=7d", `{"max_age_days":3650}`: "--vacuum-time=3650d",
	} {
		r.ran = nil
		if _, err := r.call("space.journal_vacuum", p); err != nil || len(r.ran) != 1 || !slices.Equal(r.ran[0], []string{"journal-vacuum", want}) {
			t.Errorf("%s: %v %v", p, r.ran, err)
		}
	}
	r.fail = true
	if _, err := r.call("space.journal_vacuum", `{"max_size_mb":100}`); codeOf(err) != CodeFailed {
		t.Errorf("%v", err)
	}
	for _, bad := range []string{"--vacuum-size=1M", "--vacuum-size=99M", "--vacuum-size=0100M", "--vacuum-size=+100M", "--vacuum-size=100G", "--vacuum-size=100", "--vacuum-time=1s", "--vacuum-time=6d", "--vacuum-time=7", "--flush", ""} {
		if safeexec.Check("journal-vacuum", bad) == nil {
			t.Errorf("%q allowlisted", bad)
		}
	}
}

func TestAptClean(t *testing.T) {
	r := newSpace(t)
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(r.archives, name), []byte("12345"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"a.deb", "b.deb", "lock"} {
		write(n)
	}
	res, err := r.call("space.apt_clean", `{"mode":"autoclean"}`)
	if got, _ := res.(CleanResult); err != nil || got.Removed != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	res, err = r.call("space.apt_clean", `{"mode":"clean"}`)
	if got, _ := res.(CleanResult); err != nil || got.Removed != 2 || got.Freed <= 0 {
		t.Fatalf("%+v %v", res, err)
	}

	// While somebody holds apt's lock nothing is started.
	write("c.deb")
	held, err := os.OpenFile(filepath.Join(r.archives, "lock"), os.O_RDWR, 0) // #nosec G304 -- the test's own file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	fl := syscall.Flock_t{Type: syscall.F_WRLCK}
	if err := syscall.FcntlFlock(held.Fd(), fOFDSetLk, &fl); err != nil {
		t.Fatal(err)
	}
	if _, err := r.call("space.apt_clean", `{"mode":"clean"}`); codeOf(err) != CodeConflict {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(filepath.Join(r.archives, "c.deb")); err != nil {
		t.Error("removed while apt held the lock")
	}
}

// fOFDSetLk is F_OFD_SETLK: unlike apt's fcntl lock it belongs to the open
// file, so it conflicts within one process too, as apt's does across two.
const fOFDSetLk = 37

func TestCoreDumpClean(t *testing.T) {
	r := newSpace(t)
	outside := filepath.Join(t.TempDir(), "keep")
	put := func(p string, days int) {
		t.Helper()
		if err := os.WriteFile(p, []byte("12345"), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-time.Duration(days)*24*time.Hour - time.Hour)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(r.dumps, "core.old.zst"), 8)
	put(filepath.Join(r.dumps, "core.new.zst"), 6)
	put(outside, 100)
	if err := os.Symlink(outside, filepath.Join(r.dumps, "core.link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(r.dumps, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	put(filepath.Join(r.dumps, "sub", "core.deep"), 100)
	res, err := r.call("space.coredump_clean", `{"older_than_days":7}`)
	if got, _ := res.(CleanResult); err != nil || got.Removed != 1 || got.Freed <= 0 {
		t.Fatalf("%+v %v", res, err)
	}
	var left []string
	entries, _ := os.ReadDir(r.dumps)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if !slices.Equal(left, []string{"core.link", "core.new.zst", "sub"}) {
		t.Errorf("%v", left)
	}
	for _, p := range []string{outside, filepath.Join(r.dumps, "sub", "core.deep")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%v", err)
		}
	}

	// The folder itself may not be a link; without one there is nothing to do.
	link := filepath.Join(t.TempDir(), "dumps")
	if err := os.Symlink(r.dumps, link); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanDumps(context.Background(), link, time.Now()); err == nil {
		t.Error("a link was followed")
	}
	if res, err := cleanDumps(context.Background(), filepath.Join(r.dumps, "none"), time.Now()); err != nil || res.Removed != 0 {
		t.Errorf("%+v %v", res, err)
	}
}

func FuzzSpaceParams(f *testing.F) {
	for _, s := range []string{`{"mode":"clean"}`, `{"max_size_mb":100}`, `{"max_age_days":7}`, `{"older_than_days":1}`, `{"max_size_mb":1e2}`, `{"max_size_mb":null,"max_age_days":7}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var a AptCleanParams
		if decodeParams(json.RawMessage(s), &a) == nil && a.Check() == nil && a.Mode != "clean" && a.Mode != "autoclean" {
			t.Fatalf("mode %q", a.Mode)
		}
		var j JournalParams
		if decodeParams(json.RawMessage(s), &j) == nil {
			if arg, err := j.arg(); err == nil && safeexec.Check("journal-vacuum", arg) != nil {
				t.Fatalf("%q passed the params and not the allowlist", arg)
			}
		}
		var c CoreDumpParams
		if decodeParams(json.RawMessage(s), &c) == nil && c.check() == nil && (c.OlderThanDays < 1 || c.OlderThanDays > 3650) {
			t.Fatalf("days %d", c.OlderThanDays)
		}
	})
}
