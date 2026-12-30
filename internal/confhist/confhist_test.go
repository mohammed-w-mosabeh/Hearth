package confhist

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type world struct {
	t   *testing.T
	etc string
	now time.Time
	Taker
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dir := t.TempDir()
	w := &world{t: t, etc: filepath.Join(dir, "etc"), now: time.Now()}
	for _, d := range []string{"etc", "log", "info", "ucf"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil { // #nosec G301 -- as /etc is, in a test folder
			t.Fatal(err)
		}
	}
	w.Taker = Taker{Store: &Store{Dir: filepath.Join(dir, "store")}, Etc: w.etc, Now: func() time.Time { return w.now },
		Sources: Sources{Log: filepath.Join(dir, "log"), Info: filepath.Join(dir, "info")}}
	w.Windows = w.Store.Windows
	return w
}

func (w *world) write(name, text string, mode fs.FileMode) {
	w.t.Helper()
	p := filepath.Join(w.etc, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { // #nosec G301 -- as above
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), mode); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) snap() *Snapshot {
	w.t.Helper()
	w.now = w.now.Add(time.Hour)
	s, err := w.Take(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	// Before Linux 6.13 a file's times move with the kernel's tick, 10 ms at
	// most: a write in the same tick with the same size would look like none.
	time.Sleep(11 * time.Millisecond)
	return s
}

func (w *world) change(s *Snapshot, path string) *Change {
	w.t.Helper()
	if s == nil {
		w.t.Fatalf("no snapshot, no change of %s", path)
	}
	for i := range s.Changes {
		if s.Changes[i].At().Path == path {
			return &s.Changes[i]
		}
	}
	w.t.Fatalf("%s is not among %+v", path, s.Changes)
	return nil
}

func TestTakeStoresOnlyChanges(t *testing.T) {
	w := newWorld(t)
	w.write("fstab", "a\n", 0o644)
	w.write("x/y.conf", "one\n", 0o644)
	if err := os.Symlink("x/y.conf", filepath.Join(w.etc, "link")); err != nil {
		t.Fatal(err)
	}
	if s := w.snap(); s == nil || s.Entries != 4 || len(s.Changes) != 0 {
		t.Fatalf("%+v", s)
	}
	if s := w.snap(); s != nil {
		t.Fatalf("an unchanged folder was stored: %+v", s)
	}
	w.write("fstab", "a\nb\n", 0o644)
	w.write("new", "n", 0o600)
	if err := os.Remove(filepath.Join(w.etc, "link")); err != nil {
		t.Fatal(err)
	}
	s := w.snap()
	if c := w.change(s, "fstab"); c.Kind != KindContent || c.Cause.Kind != CauseUnknown {
		t.Errorf("%+v", c)
	}
	if c := w.change(s, "new"); c.Kind != KindAdded || c.New.Why != WhyPrivate {
		t.Errorf("%+v", c.New)
	}
	if c := w.change(s, "link"); c.Kind != KindRemoved || c.Old.Link != "x/y.conf" {
		t.Errorf("%+v", c)
	}
	if err := os.Chmod(filepath.Join(w.etc, "fstab"), 0o664); err != nil { // #nosec G302 -- the mode is what is tested
		t.Fatal(err)
	}
	if c := w.change(w.snap(), "fstab"); c.Kind != KindMeta {
		t.Errorf("%+v", c)
	}
	d, err := w.Store.Change(s.ID, entryID("fstab"))
	if err != nil || len(d.Diff.Lines) != 2 || d.Diff.Lines[1].Text != "b" || d.Diff.Lines[1].Op != "+" {
		t.Errorf("%+v %v", d, err)
	}
	st, err := w.Store.Status()
	if err != nil || st.Count != 3 || st.Bytes == 0 || st.Looked != w.now.UnixMilli() {
		t.Errorf("%+v %v", st, err)
	}
	v, err := w.Store.Versions(context.Background(), entryID("fstab"))
	if err != nil || len(v) != 3 || v[0].Kind != KindMeta || v[2].Kind != "first" {
		t.Errorf("%+v %v", v, err)
	}
	tl, err := w.Store.Timeline("")
	if err != nil || len(tl.Points) != 3 || tl.Next != "" || tl.Points[1].Total != 3 {
		t.Errorf("%+v %v", tl, err)
	}
}

// TestNothingSecretInStore plants secrets of each kind and looks for them in
// every byte of the store and in every answer.
func TestNothingSecretInStore(t *testing.T) {
	w := newWorld(t)
	const mark = "Zq7Planted"
	secrets := map[string]struct {
		text string
		mode fs.FileMode
	}{
		"shadow":      {"root:$y$j9T$" + mark, 0o644}, // even if someone opened it
		"shadow.bak1": {"root:" + mark, 0o600},
		"NetworkManager/system-connections/home.nmconnection": {"[wifi-security]\npsk=" + mark, 0o600},
		"wpa_supplicant.conf":      {"network={\n ssid=\"x\"\n psk=\"" + mark + "\"\n}", 0o644},
		"myapp/server.pem":         {"-----BEGIN RSA PRIVATE KEY-----\n" + mark, 0o644},
		"myapp/env":                {"DB_PASSWORD=" + mark + "1\n", 0o644},
		"myapp/token.yml":          {"api_token = '" + mark + "x'\n", 0o644},
		"myapp/url":                {"db: postgres://me:" + mark + "@host/db\n", 0o644},
		"wireguard/wg0.conf":       {"[Interface]\nPrivateKey = " + mark, 0o644},
		"ssh/ssh_host_ed25519_key": {mark, 0o644},
		"private.conf":             {"x " + mark, 0o640},
		"deploy.conf":              {"key ghp_" + mark + strings.Repeat("a", 30), 0o644},
		"cloud.conf":               {"id AKIA" + "ABCDEFGHIJKLMNOP # " + mark, 0o644},
		"letsencrypt/live/a/k.txt": {mark, 0o644},
		"systemd/network/a.netdev": {mark, 0o644},
		"ssl/private/x.crt":        {mark, 0o644},
		"commented.conf":           {"# password = " + mark + "\n", 0o644},
	}
	for n, s := range secrets {
		w.write(n, s.text, s.mode)
	}
	w.write("ok.conf", "plain\n", 0o644)
	first := w.snap()
	for n, s := range secrets {
		w.write(n, s.text+"!", s.mode)
	}
	second := w.snap()
	if len(second.Changes) != len(secrets) {
		t.Errorf("%d changes of %d files", len(second.Changes), len(secrets))
	}
	for _, c := range second.Changes {
		if c.New.SHA != "" || c.New.MD5 != "" || c.New.Why == "" {
			t.Errorf("%s was kept: %+v", c.New.Path, c.New)
		}
		if _, err := w.Store.Change(second.ID, c.New.ID); err != nil {
			t.Error(err)
		}
	}
	err := filepath.WalkDir(w.Store.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p) // #nosec G304 G122 -- the store of this test
		if strings.HasSuffix(p, ".gz") {
			b, err = unzip(p, maxManifest)
		}
		if bytes.Contains(b, []byte(mark)) {
			t.Errorf("%s holds a secret", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if h, err := w.Store.Search(context.Background(), mark); err != nil || len(h.Hits) != 0 {
		t.Errorf("%+v %v", h, err)
	}
	if e, _ := w.Store.Entries(first.ID); e[entryID("ok.conf")].SHA == "" {
		t.Error("a plain file was not kept")
	}
}

func TestMaskedLines(t *testing.T) {
	for _, x := range []struct{ path, in, want string }{
		{"sudoers", "%sudo ALL=(ALL:ALL) NOPASSWD: ALL", ""},
		{"sudoers", "Defaults secure_path=\"/usr/bin\"", ""},
		{"pam.d/x", "auth required pam_unix.so nullok", ""},
		{"nsswitch.conf", "passwd: files systemd", ""},
		{"ssh/sshd_config", "PasswordAuthentication no", ""},
		{"ssh/sshd_config", "AuthorizedKeysFile .ssh/authorized_keys", ""},
		{"apt/sources.list", "deb [signed-by=/usr/share/keyrings/x.gpg] http://a b c", ""},
		{"x", "# This allows root to su without passwords (normal operation)", ""},
		{"pam.d/x", "@include common-auth", ""},
		{"systemd/logind.conf", "#HandlePowerKey=poweroff", ""},
		{"x", "keys = hunter2", "keys = " + Masked},
		{"x", "# the root password is hunter2", Masked},
		{"app.conf", "admin_password = hunter2", "admin_password = " + Masked},
		{"app.conf", "admin_password: hunter2", "admin_password: " + Masked},
		{"app.conf", "requirepass hunter2", "requirepass " + Masked},
		{"app.conf", "u http://a:b@c/", Masked},
		{"app.conf", "x\x1b[31my", "x[31my"},
	} {
		got, masked := maskLine(x.path, x.in)
		want := x.want
		if want == "" {
			want = x.in
		}
		if got != want || masked != strings.Contains(want, Masked) {
			t.Errorf("%q: %q %v, want %q", x.in, got, masked, want)
		}
	}
	// A changed secret shows as a change, without either value.
	d := compareText("app.conf", []byte("a\nadmin_password one two\n"), []byte("a\nadmin_password three four\n"))
	if len(d.Lines) != 3 || d.Same || !d.Lines[1].Masked || !d.Lines[2].Masked || strings.Contains(d.Lines[1].Text+d.Lines[2].Text, "o") && d.Lines[1].Text != Masked {
		t.Errorf("%+v", d)
	}
}

func TestCauses(t *testing.T) {
	w := newWorld(t)
	w.now = time.Now().Add(-3 * time.Hour)
	for _, n := range []string{"pkg.conf", "side", "hand", "hearth", "nobody"} {
		w.write(n, "1", 0o644)
	}
	w.snap()
	w.now = time.Now().Add(-time.Hour)
	stamp := time.Now().Format("2006-01-02 15:04:05")
	list := func(s string) string { return strings.ReplaceAll(s, "@", stamp) }
	for f, s := range map[string]string{"log/dpkg.log": list("@ startup archives unpack\n@ upgrade demo:amd64 1.0 2.0\n@ configure demo:amd64 2.0 <none>\n@ status installed demo:amd64 2.0\n"),
		"info/demo:amd64.list": "/.\n/etc\n/etc/pkg.conf\n"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(w.etc), f), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w.write("pkg.conf", "2", 0o644)
	w.write("side", "2", 0o644)
	s := w.snap()
	if c := w.change(s, "pkg.conf").Cause; c.Kind != CausePackage || !c.Owner || c.Names[0] != "demo 2.0" {
		t.Errorf("%+v", c)
	}
	if c := w.change(s, "side").Cause; c.Kind != CausePackage || c.Owner {
		t.Errorf("%+v", c)
	}
	// Hearth's own window wins; then a session of root; else nothing is said.
	if err := os.Remove(filepath.Join(w.Log, "dpkg.log")); err != nil {
		t.Fatal(err)
	}
	from := time.Now()
	w.write("hearth", "2", 0o644)
	if err := w.Store.Record(Window{Method: "unit.override", From: from.UnixMilli(), To: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	w.now = time.Now().Add(-time.Hour)
	if s = w.snap(); w.change(s, "hearth").Cause.Kind != CauseHearth {
		t.Errorf("%+v", s.Changes)
	}
	time.Sleep(60 * time.Millisecond)
	w.write("hand", "2", 0o644)
	w.Sessions = func(context.Context, time.Time) []Session {
		return []Session{{From: time.Now().Add(-time.Minute), To: time.Now(), UID: 1000}}
	}
	if s = w.snap(); w.change(s, "hand").Cause.UID != 1000 {
		t.Errorf("%+v", s.Changes)
	}
	w.write("nobody", "2", 0o644)
	w.Sessions = func(context.Context, time.Time) []Session {
		return []Session{{From: time.Now().Add(-time.Hour), To: time.Now().Add(-time.Minute), UID: 1000}}
	}
	if s = w.snap(); w.change(s, "nobody").Cause.Kind != CauseUnknown {
		t.Errorf("%+v", s.Changes)
	}
}

// A change made with sudo just after an installation is by hand; one made in
// the session that ran apt is the package's.
func TestHandAfterPackage(t *testing.T) {
	w := newWorld(t)
	w.now = time.Now().Add(-3 * time.Hour)
	w.write("a", "1", 0o644)
	w.snap()
	log := time.Now().Add(-9 * time.Second)
	stamp := log.Format("2006-01-02 15:04:05")
	if err := os.WriteFile(filepath.Join(w.Log, "dpkg.log"), []byte(stamp+" upgrade demo:amd64 1.0 2.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	from := time.Now().Add(-time.Second)
	w.Sessions = func(context.Context, time.Time) []Session {
		return []Session{{From: from, To: time.Now(), UID: 1000}}
	}
	w.now = time.Now().Add(-time.Hour)
	w.write("a", "2", 0o644)
	if c := w.change(w.snap(), "a").Cause; c.Kind != CauseHand || c.UID != 1000 {
		t.Errorf("%+v", c)
	}
	from = log.Add(-time.Second)
	w.write("a", "3", 0o644)
	if c := w.change(w.snap(), "a").Cause; c.Kind != CausePackage {
		t.Errorf("%+v", c)
	}
}

func TestParseSessions(t *testing.T) {
	now := time.UnixMicro(9e12)
	out := `{"__REALTIME_TIMESTAMP":"1000000","_PID":"5","MESSAGE":"pam_unix(sudo:session): session opened for user root(uid=0) by mo(uid=1000)"}
{"__REALTIME_TIMESTAMP":"2000000","_PID":"5","MESSAGE":"pam_unix(sudo:session): session closed for user root"}
{"__REALTIME_TIMESTAMP":"3000000","_PID":"6","MESSAGE":"pam_unix(su:session): session opened for user root(uid=0) by (uid=0)"}
{"__REALTIME_TIMESTAMP":"4000000","_PID":"7","MESSAGE":"pam_unix(sudo:session): session opened for user bob(uid=1001) by mo(uid=1000)"}
{"__REALTIME_TIMESTAMP":"5000000","_PID":"8","MESSAGE":[1,2]}
nonsense`
	l := ParseSessions([]byte(out), now)
	if len(l) != 2 || l[0].UID != 1000 || l[0].To.Unix() != 2 || !l[1].To.Equal(now) || l[1].UID != 0 {
		t.Errorf("%+v", l)
	}
}

func (w *world) undo(r Request) (*Outcome, *Plan) {
	w.t.Helper()
	p, err := w.Store.PlanUndo(r)
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.Store.Preview(p); err != nil {
		w.t.Fatal(err)
	}
	if err := w.Store.Prepare(p); err != nil {
		w.t.Fatal(err)
	}
	if err := w.Store.put(checkedFile, Checked{Hash: p.Hash, OK: true}); err != nil {
		w.t.Fatal(err)
	}
	if err := w.Store.RunUndo(context.Background(), w.etc); err != nil {
		w.t.Fatal(err)
	}
	o, err := w.Store.Outcome()
	if err != nil {
		w.t.Fatal(err)
	}
	return o, p
}

func TestUndo(t *testing.T) {
	w := newWorld(t)
	w.write("a.conf", "before\n", 0o640|0o004)
	w.write("passwd", "root", 0o644)
	w.write("d/gone", "gone\n", 0o644)
	w.write("shadow", "s", 0o640)
	if err := os.Symlink("a.conf", filepath.Join(w.etc, "l")); err != nil {
		t.Fatal(err)
	}
	w.snap()
	w.write("a.conf", "after\n", 0o664)
	w.write("passwd", "root2", 0o644)
	w.write("shadow", "s2", 0o640)
	w.write("fresh/file", "f", 0o644)
	if err := os.RemoveAll(filepath.Join(w.etc, "d")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(w.etc, "l")); err != nil {
		t.Fatal(err)
	}
	s := w.snap()
	r := Request{Snapshot: s.ID, Side: "old"}
	for _, c := range s.Changes {
		r.Entries = append(r.Entries, c.At().ID)
	}
	o, p := w.undo(r)
	if len(o.Failed) != 0 || len(o.Done) != 6 {
		t.Fatalf("%+v %+v", o, p)
	}
	reasons := map[string]string{}
	for _, l := range p.Left {
		reasons[l.Path] = l.Reason
	}
	if len(reasons) != 2 || reasons["passwd"] != NoProtected || reasons["shadow"] != NoProtected {
		t.Errorf("%+v", reasons)
	}
	b, err := os.ReadFile(filepath.Join(w.etc, "a.conf"))
	fi, _ := os.Stat(filepath.Join(w.etc, "a.conf"))
	if err != nil || string(b) != "before\n" || fi.Mode().Perm() != 0o644 {
		t.Errorf("%q %v %v", b, fi.Mode(), err)
	}
	if b, _ := os.ReadFile(filepath.Join(w.etc, "d/gone")); string(b) != "gone\n" {
		t.Errorf("%q", b)
	}
	if l, _ := os.Readlink(filepath.Join(w.etc, "l")); l != "a.conf" {
		t.Errorf("%q", l)
	}
	if _, err := os.Lstat(filepath.Join(w.etc, "fresh")); err == nil {
		t.Error("the new folder is still there")
	}
	left, _ := filepath.Glob(filepath.Join(w.etc, tmpPrefix+"*"))
	if len(left) != 0 {
		t.Error(left)
	}
	// The undo is a change like any other and can be undone.
	s2 := w.snap()
	w.undo(Request{Snapshot: s2.ID, Side: "old", Entries: []string{entryID("a.conf")}})
	if b, _ := os.ReadFile(filepath.Join(w.etc, "a.conf")); string(b) != "after\n" {
		t.Errorf("%q", b)
	}
}

func TestUndoRefusesAChangedFile(t *testing.T) {
	w := newWorld(t)
	w.write("a", "1", 0o644)
	w.write("b", "1", 0o644)
	w.snap()
	w.write("a", "2", 0o644)
	w.write("b", "2", 0o644)
	s := w.snap()
	p, err := w.Store.PlanUndo(Request{Snapshot: s.ID, Side: "old", Entries: []string{entryID("a"), entryID("b")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Store.Prepare(p); err != nil {
		t.Fatal(err)
	}
	if err := w.Store.RunUndo(context.Background(), w.etc); err == nil {
		t.Error("a plan without a check was carried out")
	}
	_ = w.Store.put(checkedFile, Checked{Hash: p.Hash})
	if err := w.Store.RunUndo(context.Background(), w.etc); err == nil {
		t.Error("a plan that failed its check was carried out")
	}
	_ = w.Store.put(checkedFile, Checked{Hash: p.Hash, OK: true})
	w.write("b", "3", 0o644)
	if err := w.Store.RunUndo(context.Background(), w.etc); err != nil {
		t.Fatal(err)
	}
	o, _ := w.Store.Outcome()
	if a, _ := os.ReadFile(filepath.Join(w.etc, "a")); len(o.Done) != 0 || len(o.Failed) != 1 || string(a) != "2" {
		t.Errorf("%+v %q", o, a)
	}
	// Its hash changes with the file.
	w.snap()
	q, _ := w.Store.PlanUndo(Request{Snapshot: s.ID, Side: "old", Entries: []string{entryID("a"), entryID("b")}})
	if q.Hash == p.Hash {
		t.Error("the same hash for another state")
	}
}

// TestNoLinkFollowed: a folder that became a link leads nowhere.
func TestNoLinkFollowed(t *testing.T) {
	w := newWorld(t)
	w.write("d/f", "1", 0o644)
	w.snap()
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "f"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(w.etc, "d")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(w.etc, "d")); err != nil {
		t.Fatal(err)
	}
	s := w.snap()
	if e, _ := w.Store.Entries(s.ID); e[entryID("d")].Type != TypeLink || e[entryID("d/f")] != nil {
		t.Error("the walk followed a link")
	}
	tr, err := openTree(w.etc)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.close()
	e := &Entry{Path: "d/f", Type: TypeFile, Mode: 0o644, SHA: strings.Repeat("0", 64)}
	for _, p := range []string{"d/f", "../x", "/x", ".", "d/../f"} {
		if err := tr.apply(Step{Op: OpWrite, Path: p, Target: e}, func(string) ([]byte, error) { return []byte("in"), nil }); err == nil {
			t.Errorf("%s was written", p)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(out, "f")); string(b) != "outside" { // #nosec G304 -- a test folder
		t.Errorf("%q", b)
	}
}

func TestMineAndMerges(t *testing.T) {
	w := newWorld(t)
	base := filepath.Dir(w.etc)
	status := "Package: demo\nStatus: install ok installed\nArchitecture: amd64\nVersion: 2.0\nConffiles:\n /etc/same 0cc175b9c0f1b6a831c399e269772661\n /etc/mine 0cc175b9c0f1b6a831c399e269772661\n /etc/deleted 0cc175b9c0f1b6a831c399e269772661\n /etc/old 0cc175b9c0f1b6a831c399e269772661 obsolete\nDescription: x\n\nPackage: gone\nStatus: deinstall ok config-files\nConffiles:\n /etc/own 0cc175b9c0f1b6a831c399e269772661\n"
	for f, s := range map[string]string{"status": status, "info/demo.list": "/etc/shipped\n", "ucf/hashfile": "0cc175b9c0f1b6a831c399e269772661  /etc/u\n", "ucf/registry": "upkg /etc/u\n"} {
		if err := os.WriteFile(filepath.Join(base, f), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := Dpkg{Status: filepath.Join(base, "status"), Info: filepath.Join(base, "info"), Ucf: filepath.Join(base, "ucf")}
	for n, s := range map[string]string{"same": "a", "mine": "b", "own": "x", "shipped": "s", "u": "changed", "mine.dpkg-dist": "new", "alternatives/x": "l", "same.dpkg-old": "was"} {
		w.write(n, s, 0o644)
	}
	w.snap()
	m, err := w.Store.Mine(d)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range m.Rows {
		got[r.Path] = r.State + " " + r.Package
	}
	want := map[string]string{"mine": "changed demo", "deleted": "deleted demo", "own": "own ", "u": "changed upkg", "alternatives/x": "own "}
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s: %q, want %q", p, got[p], s)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%v", got)
	}
	l, err := w.Store.Merges(d, "")
	if err != nil || len(l) != 2 || l[0].Target != "mine" || l[0].Holds != HoldsPackage || l[0].Package != "demo" || l[1].Holds != HoldsMine {
		t.Fatalf("%+v %v", l, err)
	}
	if l, err = w.Store.Merges(d, l[0].ID); err != nil || len(l[0].Detail.Diff.Lines) != 2 || l[0].Detail.Diff.Lines[0].Text != "b" {
		t.Errorf("%+v %v", l, err)
	}
	take, err := w.Store.PlanMerge(l[0].ID, HoldsPackage)
	if err != nil || len(take.Steps) != 2 || take.Steps[0].Path != "mine" || take.Steps[1].Op != OpRemove {
		t.Fatalf("%+v %v", take, err)
	}
	keep, _ := w.Store.PlanMerge(l[0].ID, HoldsMine)
	if len(keep.Steps) != 1 || keep.Steps[0].Op != OpRemove {
		t.Errorf("%+v", keep)
	}
	if _, err := w.Store.PlanMerge(entryID("mine"), HoldsMine); err == nil {
		t.Error("a file that waits for nothing was merged")
	}
	if s, err := w.Store.Shipped(d, entryID("mine")); err != nil || s.Package != "demo" || s.Version != "2.0" || s.Lines[0] != "b" {
		t.Errorf("%+v %v", s, err)
	}
}

func TestSearch(t *testing.T) {
	w := newWorld(t)
	w.write("a", "one\nneedle 1\n", 0o644)
	w.snap()
	w.write("a", "one\n", 0o644)
	s2 := w.snap()
	w.write("b", "Needle 2\nadmin_password hay needle stack\n", 0o644)
	s3 := w.snap()
	h, err := w.Store.Search(context.Background(), "needle")
	if err != nil || len(h.Hits) != 2 {
		t.Fatalf("%+v %v", h, err)
	}
	if h.Hits[0].From != s3.ID || h.Hits[0].To != "" || h.Hits[1].To != s2.ID || !h.Hits[1].Since {
		t.Errorf("%+v", h.Hits)
	}
	if _, err := w.Store.Search(context.Background(), "a\nb"); err == nil {
		t.Error("two lines were looked for")
	}
}

func TestPrune(t *testing.T) {
	w := newWorld(t)
	start := time.Now().Add(-500 * 24 * time.Hour)
	w.now = start
	for i := range 50 {
		w.write("a", strings.Repeat("x", i), 0o644)
		w.now = start.Add(time.Duration(i) * 10 * 24 * time.Hour)
		if _, err := w.Take(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	w.now = start.Add(500 * 24 * time.Hour)
	if err := w.Store.Prune(w.now, MaxBytes); err != nil {
		t.Fatal(err)
	}
	ids, _ := w.Store.IDs()
	if ids[0] < w.now.Add(-KeepWeekly).UTC().Format(idForm) || len(ids) > 37 {
		t.Errorf("%d from %s", len(ids), ids[0])
	}
	first, _ := w.Store.Snapshot(ids[0])
	if first.Since != 0 || len(first.Changes) != 0 {
		t.Errorf("%+v", first)
	}
	// Every snapshot that stays can still be read in full.
	for _, id := range ids {
		e, err := w.Store.Entries(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Store.Content(e[entryID("a")].SHA); err != nil {
			t.Error(err)
		}
	}
	if err := w.Store.Prune(w.now, 30<<10); err != nil {
		t.Fatal(err)
	}
	if n := w.Store.Size(); n > 30<<10 {
		t.Errorf("%d bytes", n)
	}
	if ids, _ = w.Store.IDs(); len(ids) == 0 {
		t.Error("the newest went too")
	}
}
