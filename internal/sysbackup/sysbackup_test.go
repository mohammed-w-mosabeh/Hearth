package sysbackup

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/diskid"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/udisk"
)

type disk struct{ at string }

func (d *disk) Mount(context.Context, string) (string, bool, error) {
	if d.at == "" {
		return "", false, udisk.ErrNoDisk
	}
	return d.at, true, nil
}
func (d *disk) Unmount(context.Context, string) error { return nil }

type rig struct {
	*Service
	unit    *Unit
	disk    *disk
	methods map[string]broker.Method
}

func newRig(t *testing.T, at string) *rig {
	t.Helper()
	state, d := t.TempDir(), &disk{at}
	old := Mounts
	Mounts = append(slices.Clone(old), filepath.Dir(at))
	t.Cleanup(func() { Mounts = old })
	log := slog.New(slog.DiscardHandler)
	u := &Unit{Dir: Dir(filepath.Join(state, "sysbackup")), State: state, Run: safeexec.RunSecret, Disks: diskid.Reader{}, Volumes: d, Metered: func(context.Context) bool { return false }, Low: func() bool { return false }, Fits: func(string, int64) bool { return true }, Now: time.Now, Log: log}
	start := func(ctx context.Context, unit string) error {
		if unit != UnitName {
			t.Errorf("starts %q", unit)
		}
		return u.Main(ctx)
	}
	r := &rig{Service: &Service{Dir: u.Dir, Start: start, Kick: start, Host: "box", Now: time.Now}, unit: u, disk: d, methods: map[string]broker.Method{}}
	for _, m := range r.Methods() {
		r.methods[m.Name] = m
	}
	return r
}

// call does what the broker does, without polkit's question.
func (r *rig) call(t *testing.T, name string, params any) (any, error) {
	t.Helper()
	m, ok := r.methods["backup.system."+name]
	if !ok {
		t.Fatal(name)
	}
	p, _ := json.Marshal(params)
	if m.Check != nil {
		if err := m.Check(t.Context(), p); err != nil {
			return nil, err
		}
	}
	return m.Handle(t.Context(), broker.Caller{}, p)
}

func (r *rig) must(t *testing.T, name string, params any) any {
	t.Helper()
	v, err := r.call(t, name, params)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func onDisk() Setup {
	return Setup{Target: restic.Target{Kind: restic.Disk, UUID: "1111-2222"}, When: Daily, Same: true}
}

const (
	stamp1 = "20261201T100000Z"
	stamp2 = "20261202T100000Z"
)

func TestWhole(t *testing.T) {
	if _, err := os.Stat("/usr/bin/restic"); err != nil {
		t.Skip("no restic")
	}
	at := filepath.Join(t.TempDir(), "disk")
	if err := os.Mkdir(at, 0o700); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, at)
	backups := filepath.Join(r.unit.State, "backups")
	for _, s := range []string{stamp1, stamp2} {
		put(t, filepath.Join(backups, "blog", s+".tar.zst"), "archive "+s)
		put(t, filepath.Join(backups, "blog", s+".json"), "{}")
	}
	put(t, filepath.Join(backups, "blog", "."+stamp2+".partial"), "not finished")
	put(t, filepath.Join(r.unit.State, "confhist/snaps/a.gz"), "history")
	put(t, filepath.Join(r.unit.State, "points/p/point.json"), "{}")
	put(t, filepath.Join(r.unit.State, "points/debs/x.deb"), "a package")
	put(t, filepath.Join(r.unit.State, "points/fulls/x/tree/root/bin/sh"), "a copy of everything")

	if a := r.must(t, "setup", onDisk()).(*Answer); a.Code != "" {
		t.Fatalf("%+v", a)
	}
	st := r.must(t, "status", nil).(*Status)
	if st.Plan == nil || len(st.Trouble) != 1 || st.Trouble[0].Kind != "kit_missing" || st.Busy {
		t.Fatalf("%+v", st)
	}
	if _, err := r.call(t, "run", nil); err == nil {
		t.Fatal("it runs before anybody has the password")
	}
	kit := r.must(t, "password", nil).(*restic.Kit)
	for _, f := range []string{planFile, stateFile, answerFile} {
		if b, _ := os.ReadFile(r.Dir.at(f)); strings.Contains(string(b), kit.Password) {
			t.Error("the password is in", f)
		}
	}
	if fi, err := os.Stat(r.Dir.at(secretFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error("who may read the password?", fi, err)
	}
	if _, err := r.call(t, "kept", tailParams{"nonsense"}); err == nil {
		t.Fatal("any end of the password is taken")
	}
	r.must(t, "kept", tailParams{restic.Tail(kit.Password)}) // and the first run with its tests

	st = r.must(t, "status", nil).(*Status)
	if len(st.Runs) != 1 || st.Runs[0].Result != proof.OK || st.Proven == 0 || len(st.Trouble) != 0 || len(st.Stored) != 1 {
		t.Fatalf("%+v", st)
	}
	if got := st.Stored[0].Archives; len(got) != 2 || got[0].App != "blog" || got[0].File != stamp1+".tar.zst" {
		t.Fatalf("%+v", got)
	}
	repo, err := r.unit.repo(t.Context(), *st.Plan, at)
	if err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{filepath.Join(r.unit.State, "points"): "p,fulls", filepath.Join(backups, "blog"): stamp1 + ".json," + stamp1 + ".tar.zst," + stamp2 + ".json," + stamp2 + ".tar.zst"} {
		l, _, _, err := repo.List(t.Context(), st.Stored[0].Snapshot, dir)
		names := []string{}
		for _, n := range l {
			names = append(names, filepath.Base(n.Path))
		}
		exp := strings.Split(want, ",")
		slices.Sort(names)
		slices.Sort(exp)
		if err != nil || !slices.Equal(names, exp) {
			t.Errorf("%s holds %v, %v", dir, names, err)
		}
	}

	// One is lost, one is another now: only the lost one comes back.
	gone, there := filepath.Join(backups, "blog", stamp1+".tar.zst"), filepath.Join(backups, "blog", stamp2+".tar.zst")
	if err := errors.Join(os.Remove(gone), os.Remove(filepath.Join(backups, "blog", stamp1+".json")), os.WriteFile(there, []byte("mine"), 0o600)); err != nil {
		t.Fatal(err)
	}
	r.unit.Fits = func(string, int64) bool { return false }
	r.must(t, "restore", restoreParams{st.Stored[0].Snapshot})
	if a := r.must(t, "status", nil).(*Status).Answer; a == nil || a.Code != codeRoom {
		t.Fatalf("a full disk: %+v", a)
	}
	r.unit.Fits = func(string, int64) bool { return true }
	r.must(t, "restore", restoreParams{st.Stored[0].Snapshot})
	st = r.must(t, "status", nil).(*Status)
	if st.Answer == nil || st.Answer.Code != "" || len(st.Answer.Put) != 1 || len(st.Answer.Kept) != 1 {
		t.Fatalf("%+v", st.Answer)
	}
	if b, _ := os.ReadFile(gone); string(b) != "archive "+stamp1 { // #nosec G304 -- test file
		t.Errorf("%q", b)
	}
	if b, _ := os.ReadFile(there); string(b) != "mine" { // #nosec G304 -- test file
		t.Errorf("%q was replaced", b)
	}
	if fi, err := os.Stat(gone); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error(fi, err)
	}
	if _, err := os.Stat(filepath.Join(r.unit.State, "backups", ".system-restore")); err == nil {
		t.Error("the staging folder stays")
	}

	// Full rehearsal, or a clear word that there is no room.
	r.must(t, "test", testParams{Full: true})
	st = r.must(t, "status", nil).(*Status)
	if x := st.Tests[0]; x.Kind != proof.Rehearsal || x.Result != proof.OK && x.Code != proof.CodeNoRoom {
		t.Errorf("%+v", x)
	}
	if _, err := os.Stat(r.Dir.at("tmp")); err == nil {
		t.Error("what the test restored stays")
	}

	// A machine that starts anew finds it, with the password alone.
	n := newRig(t, at)
	if a := n.must(t, "setup", onDisk()).(*Answer); a.Code != string(restic.Password) {
		t.Fatalf("%+v", a)
	}
	if n.must(t, "status", nil).(*Status).Plan != nil {
		t.Error("a setup that failed is kept")
	}
	q := onDisk()
	q.Password = kit.Password
	if a := n.must(t, "setup", q).(*Answer); a.Code != "" {
		t.Fatalf("%+v", a)
	}
	st = n.must(t, "status", nil).(*Status)
	if len(st.Stored) != 1 || len(st.Stored[0].Archives) != 0 {
		t.Logf("another folder of Hearth's: %+v", st.Stored) // its paths are those of the first rig
	}

	// A run after a cut says so, and one without the disk does not hang.
	put(t, r.Dir.at("running.json"), `{"started":5}`)
	r.disk.at = ""
	r.must(t, "run", nil)
	st = r.must(t, "status", nil).(*Status)
	if st.Runs[0].Code != codeDisk || st.Runs[1].Code != codeCut || st.Trouble[0].Kind != "failed" {
		t.Errorf("%+v %+v", st.Runs[:2], st.Trouble)
	}
	before := len(st.Runs)
	if err := r.unit.Main(t.Context()); err != nil || len(r.Dir.state().Runs) != before {
		t.Error("the timer counts a disk in a drawer as a failure", err)
	}

	r.must(t, "forget", nil)
	if b, err := os.ReadFile(r.Dir.at(secretFile)); err == nil {
		t.Errorf("%s", b)
	}
	if _, err := os.Stat(filepath.Join(at, Folder, "config")); err != nil {
		t.Error("the backup itself is gone:", err)
	}
}

// Whoever may write to the disk cannot send root somewhere else.
func TestLink(t *testing.T) {
	at, other := filepath.Join(t.TempDir(), "disk"), t.TempDir()
	if err := errors.Join(os.Mkdir(at, 0o700), os.Symlink(other, filepath.Join(at, Folder))); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, at)
	if a := r.must(t, "setup", onDisk()).(*Answer); a.Code != proof.CodeNoPlace {
		t.Fatalf("%+v", a)
	}
	if l, _ := os.ReadDir(other); len(l) > 0 {
		t.Error(l)
	}
	Mounts = Mounts[:len(Mounts)-1]
	if a := r.must(t, "setup", onDisk()).(*Answer); a.Code != codeMounted {
		t.Fatalf("%+v", a)
	}
}

func TestSameDisk(t *testing.T) {
	at := filepath.Join(t.TempDir(), "disk")
	if err := os.Mkdir(at, 0o700); err != nil {
		t.Fatal(err)
	}
	q := onDisk()
	q.Same = false
	if a := newRig(t, at).must(t, "setup", q).(*Answer); a.Code != codeSame {
		t.Fatalf("%+v", a)
	}
}

func TestSetup(t *testing.T) {
	keys := restic.Keys{ID: "key-id", Secret: "key-secret"}
	s3 := restic.Target{Kind: restic.S3, URL: "https://s3.example.org", Bucket: "box"}
	for name, q := range map[string]Setup{
		"a path":        {Target: restic.Target{Kind: restic.Disk, UUID: "1111-2222", Path: "etc"}, When: Daily},
		"a folder":      {Target: restic.Target{Kind: restic.Folder, Path: "/etc"}, When: Daily},
		"ssh":           {Target: restic.Target{Kind: restic.SFTP, Host: "h", User: "u"}, When: Daily},
		"rclone":        {Target: restic.Target{Kind: restic.Rclone, Remote: "r"}, When: Daily},
		"no keys":       {Target: s3, When: Daily},
		"no time":       {Target: s3, Keys: keys},
		"a bad uuid":    {Target: restic.Target{Kind: restic.Disk, UUID: "../x"}, When: Daily},
		"a bad address": {Target: restic.Target{Kind: restic.Rest, URL: "file:///etc"}, When: Daily},
		"a line break":  {Target: s3, When: Daily, Keys: restic.Keys{ID: "a\nb", Secret: "c"}},
		"keys, a disk":  {Target: restic.Target{Kind: restic.Disk, UUID: "1111-2222"}, When: Daily, Keys: keys},
	} {
		if p, err := q.plan(); err == nil {
			t.Errorf("%s is taken: %+v", name, p)
		}
	}
	q := Setup{Target: s3, When: Weekly, Keys: keys, Password: "an-old-password"}
	if p, err := q.plan(); err != nil || p.Target.Path != Folder {
		t.Fatal(p, err)
	}
	b, _ := json.Marshal(q) // #nosec G117 -- a test value
	m := newRig(t, "/nowhere/x").methods["backup.system.setup"]
	if got := string(m.Redact(b)); strings.Contains(got, "key-") || strings.Contains(got, "old-password") || !strings.Contains(got, "s3.example.org") {
		t.Error(got)
	}
	for name, m := range newRig(t, "/nowhere/x").methods {
		if m.Privileged && (m.Action != Action || m.Check == nil) {
			t.Error(name)
		}
		if _, err := m.Handle(t.Context(), broker.Caller{}, json.RawMessage(`{"extra":1}`)); err == nil {
			t.Error(name, "takes anything")
		}
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	ago := func(h int) int64 { return now.Add(-time.Duration(h) * time.Hour).UnixMilli() }
	p := Plan{When: Daily, ReadyAt: 1, KitAt: 1}
	ok, bad := func(h int) proof.Run { return proof.Run{Started: ago(h), Ended: ago(h), Result: proof.OK} }, func(h int) proof.Run { return proof.Run{Started: ago(h), Ended: ago(h), Result: proof.Failed} }
	for _, c := range []struct {
		name string
		p    Plan
		runs []proof.Run
		want bool
	}{
		{"the first", p, nil, true},
		{"no kit", Plan{When: Daily, ReadyAt: 1}, nil, false},
		{"by hand", Plan{When: ByHand, ReadyAt: 1, KitAt: 1}, nil, false},
		{"just now", p, []proof.Run{ok(2)}, false},
		{"yesterday", p, []proof.Run{ok(23)}, true},
		{"weekly", Plan{When: Weekly, ReadyAt: 1, KitAt: 1}, []proof.Run{ok(100)}, false},
		{"weekly, late", Plan{When: Weekly, ReadyAt: 1, KitAt: 1}, []proof.Run{ok(170)}, true},
		{"it just failed", p, []proof.Run{bad(0), ok(30)}, false},
		{"it failed an hour ago", p, []proof.Run{bad(1), ok(30)}, true},
		{"it failed three times", p, []proof.Run{bad(1), bad(2), bad(3), ok(30)}, false},
	} {
		if got := c.p.due(now, &State{Runs: c.runs}); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	kinds := func(p Plan, s *State) (out []string) {
		for _, x := range p.troubles(now, s) {
			out = append(out, x.Kind+" "+x.Severity)
		}
		return out
	}
	p.KitAt = ago(2000)
	good := proof.Test{Kind: proof.Structure, Result: proof.OK, Started: ago(3)}
	proved := proof.Test{Kind: proof.Restore, Result: proof.OK, Started: ago(3)}
	for name, c := range map[string]struct {
		s    State
		want []string
	}{
		"well":      {State{Runs: []proof.Run{ok(3)}, Tests: proof.History{good, proved}}, nil},
		"late":      {State{Runs: []proof.Run{ok(100)}, Tests: proof.History{proved}}, []string{"overdue warn"}},
		"failed":    {State{Runs: []proof.Run{bad(2), ok(20)}, Tests: proof.History{proved}}, []string{"failed warn"}},
		"long":      {State{Runs: []proof.Run{bad(2), ok(200)}, Tests: proof.History{proved}}, []string{"failed crit"}},
		"unusual":   {State{Runs: []proof.Run{{Started: ago(3), Result: proof.OK, Unusual: true}}, Tests: proof.History{proved}}, []string{"unusual crit"}},
		"looked at": {State{Runs: []proof.Run{{Started: ago(3), Result: proof.OK, Unusual: true}}, Tests: proof.History{proved}, Cleared: ago(1)}, nil},
		"damaged":   {State{Runs: []proof.Run{ok(3)}, Tests: proof.History{{Kind: proof.Data, Result: proof.Failed, Code: "damaged", Started: ago(2)}, proved}}, []string{"broken crit"}},
		"unproven":  {State{Runs: []proof.Run{ok(3), ok(1500)}, Tests: proof.History{good}}, []string{"unproven warn"}},
	} {
		if got := kinds(p, &c.s); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// The unit may write where the code looks for disks, and nowhere else.
func TestUnitFile(t *testing.T) {
	b, err := os.ReadFile("../../packaging/systemd/hearth-system-backup.service")
	if err != nil {
		t.Fatal(err)
	}
	if want := "\nReadWritePaths=-" + strings.Join(Mounts, " -") + "\n"; !strings.Contains(string(b), want) {
		t.Errorf("no %q", want)
	}
}

func TestLowBattery(t *testing.T) {
	dir := t.TempDir()
	set := func(name, file, v string) { put(t, filepath.Join(dir, "class/power_supply", name, file), v+"\n") }
	if LowBattery(dir) {
		t.Error("a desktop")
	}
	set("BAT0", "type", "Battery")
	set("BAT0", "capacity", "20")
	set("AC", "type", "Mains")
	set("AC", "online", "0")
	if !LowBattery(dir) {
		t.Error("nearly empty")
	}
	set("AC", "online", "1")
	if LowBattery(dir) {
		t.Error("plugged in")
	}
	set("AC", "online", "0")
	set("BAT0", "scope", "Device")
	if LowBattery(dir) {
		t.Error("a mouse")
	}
}

func FuzzSetup(f *testing.F) {
	f.Add([]byte(`{"target":{"kind":"disk","uuid":"1111-2222"},"when":"daily","same":true}`))
	f.Add([]byte(`{"target":{"kind":"s3","url":"https://a.example","bucket":"b"},"when":"weekly","keys":{"id":"a","secret":"b"}}`))
	f.Add([]byte(`{"target":{"kind":"rest","url":"http://h:8000/x"},"when":"hand"}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		var q Setup
		if parse(b, &q) != nil {
			return
		}
		p, err := q.plan()
		if err != nil {
			return
		}
		repo, err := p.Target.Repository("/media/x")
		if err != nil {
			return
		}
		if p.Target.Kind == restic.Disk && repo != "/media/x/"+Folder || strings.HasPrefix(repo, "-") || strings.ContainsAny(repo, "\x00\n") {
			t.Fatalf("%q from %s", repo, b)
		}
	})
}

func FuzzArchiveAt(f *testing.F) {
	f.Add("/s/backups/blog/" + stamp1 + ".tar.zst")
	f.Add("/s/backups/blog/" + stamp1 + ".json")
	f.Add("/s/backups/../x/y")
	f.Fuzz(func(t *testing.T, p string) {
		app, file, ok := archiveAt("/s/backups", p)
		if ok && (filepath.Join("/s/backups", app, file) != p || filepath.Dir(filepath.Dir(p)) != "/s/backups" || strings.HasPrefix(file, ".")) {
			t.Fatalf("%q", p)
		}
	})
}
