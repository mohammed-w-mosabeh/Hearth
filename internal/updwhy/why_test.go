package updwhy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/dpkgdb"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

var now = time.Date(2099, 1, 10, 12, 0, 0, 0, time.UTC)

// machine is a system made of files, with the recorded answers of apt.
type machine struct {
	t       *testing.T
	root    string
	answers map[string]string // command, or command and last argument -> output
	asked   []string
	w       *Worker
}

func (m *machine) write(name, text string) {
	m.t.Helper()
	p := filepath.Join(m.root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil { // #nosec G703 -- the test's own folder
		m.t.Fatal(err)
	}
}

func newMachine(t *testing.T) *machine {
	m := &machine{t: t, root: t.TempDir(), answers: map[string]string{}}
	dir := filepath.Join(m.root, "hearth", "updates")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m.w = &Worker{Root: m.root, Dir: dir, Now: func() time.Time { return now }, Run: func(_ context.Context, name string, args ...string) (safeexec.Result, error) {
		if err := safeexec.Check(name, args...); err != nil {
			t.Errorf("safeexec refuses %s %q: %v", name, args, err)
		}
		m.asked = append(m.asked, name)
		for _, k := range []string{name + " " + args[len(args)-1], name} {
			if v, ok := m.answers[k]; ok {
				if rest, bad := strings.CutPrefix(v, "FAIL\n"); bad {
					return safeexec.Result{Stdout: []byte(rest), Stderr: []byte(rest), ExitCode: 100}, errors.New("exit 100")
				}
				return safeexec.Result{Stdout: []byte(v)}, nil
			}
		}
		return safeexec.Result{}, errors.New("not there")
	}}
	var status strings.Builder
	status.WriteString("Package: dpkg\nStatus: install ok installed\nArchitecture: amd64\nVersion: 1.22\n\n")
	for _, n := range []string{"plain", "sec", "held", "pinned", "back", "hand", "phased", "next", "blocked", "adds"} {
		want := "install"
		if n == "held" {
			want = "hold"
		}
		status.WriteString("Package: upd-" + n + "\nStatus: " + want + " ok installed\nArchitecture: all\nInstalled-Size: 1000\nVersion: 1.0\nDescription: x\n\n")
	}
	m.write("/var/lib/dpkg/status", status.String())
	m.write("/etc/os-release", "ID=debian\nVERSION_CODENAME=trixie\n")
	m.write("/etc/apt/sources.list.d/itest.sources", "Types: deb\nURIs: http://127.0.0.1:8199/main\nSuites: trixie\nComponents: main\n\nTypes: deb\nURIs: http://127.0.0.1:8199/security\nSuites: trixie-security\nComponents: main\n\nTypes: deb\nURIs: http://127.0.0.1:8199/back\nSuites: trixie-backports\nComponents: main\n\nEnabled: no\nTypes: deb\nURIs: http://127.0.0.1:8199/next\nSuites: forky\nComponents: main\n")
	m.write("/etc/apt/preferences.d/mine", "# mine\nPackage: upd-pinned\nPin: version 1.0\nPin-Priority: 1001\n")
	m.write("/var/lib/dpkg/info/upd-plain.list", "/.\n/usr/lib/systemd/system/upd-plain.service\n/usr/lib/systemd/system/upd@.service\n")
	m.write("/var/lib/apt/lists/partial/x", "")
	fresh := now.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(m.root, "/var/lib/apt/lists/partial"), fresh, fresh); err != nil {
		t.Fatal(err)
	}
	m.answers["apt-cache-policies"] = data(t, "policy.txt")
	m.answers["apt-cache-policy"] = data(t, "lists.txt")
	m.answers["apt-get-plain-upgrade"] = data(t, "upgrade-3.0.txt")
	m.answers["apt-get-try upd-blocked=2.0"] = "FAIL\n" + data(t, "blocked-3.0.txt")
	m.answers["apt-get-try upd-adds=2.0"] = "Reading package lists...\nInst upd-newlib (1.0 Itest:trixie [all])\nInst upd-adds [1.0] (2.0 Itest:trixie [all])\nRemv upd-rival [1.0]\n"
	m.answers["apt-cache-show"] = "Package: upd-plain\nVersion: 2.0\nInstalled-Size: 2000\nSize: 1020\nHomepage: https://example.invalid/upd-plain\nDescription: a\n\nPackage: upd-sec\nVersion: 1.1\nInstalled-Size: 900\nSize: 10\n"
	m.answers["apt-get-version"] = "apt 3.0.4 (amd64)\n"
	return m
}

func (m *machine) look() *Look {
	m.t.Helper()
	if err := m.w.Look(context.Background()); err != nil {
		m.t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(m.w.Dir, LookFile))
	var l Look
	if err != nil || json.Unmarshal(b, &l) != nil {
		m.t.Fatal(string(b), err)
	}
	return &l
}

func (l *Look) reason(name string) Reason {
	i := slices.IndexFunc(l.Reasons, func(r Reason) bool { return r.Name == name })
	if i < 0 {
		return Reason{}
	}
	return l.Reasons[i]
}

func (l *Look) finding(kind string) *Finding {
	i := slices.IndexFunc(l.Findings, func(f Finding) bool { return f.Kind == kind })
	if i < 0 {
		return nil
	}
	return &l.Findings[i]
}

func TestLook(t *testing.T) {
	m := newMachine(t)
	l := m.look()
	want := map[string]string{"upd-held": WhyHeld, "upd-pinned": WhyPinned, "upd-back": WhyOther, "upd-hand": WhyNoSource, "upd-phased": WhyPhased, "upd-blocked": WhyBlocked, "upd-adds": WhyChanges}
	got := map[string]string{}
	for _, r := range l.Reasons {
		got[r.Name] = r.Kind
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	if r := l.reason("upd-pinned"); r.File != "/etc/apt/preferences.d/mine" || r.Line != 2 || r.Priority != 1001 || r.Newest != "2.0" {
		t.Errorf("%+v", r)
	}
	if r := l.reason("upd-back"); r.Source != "http://127.0.0.1:8199/back trixie-backports" || r.Line != 11 || r.Priority != 100 {
		t.Errorf("%+v", r)
	}
	if r := l.reason("upd-adds"); len(r.Add) != 1 || r.Add[0].Name != "upd-newlib" || len(r.Remove) != 1 {
		t.Errorf("%+v", r)
	}
	if r := l.reason("upd-blocked"); len(r.Chain) < 6 || r.Detail != nil {
		t.Errorf("%+v", r)
	}
	if r := l.reason("upd-phased"); r.Percent != 1 {
		t.Errorf("%+v", r)
	}
	if len(l.Updates) != 2 || l.Updates[0].Name != "upd-sec" || !l.Updates[0].Security || l.Updates[0].Major || !l.Updates[1].Major {
		t.Fatalf("%+v", l.Updates)
	}
	if u := l.Updates[1]; u.Size != 1020 || u.Disk != 1000<<10 || u.Homepage != "https://example.invalid/upd-plain" || !slices.Equal(u.Services, []string{"upd-plain.service"}) || u.SourceOld != "1.0" || u.Source != "http://127.0.0.1:8199/main trixie" {
		t.Errorf("%+v", u)
	}
	if len(l.Findings) != 1 || l.finding(FindAutoOff) == nil {
		t.Errorf("%+v", l.Findings)
	}
	if len(l.Sources) != 4 || l.Sources[0].Updates != 1 || !l.Sources[1].Security {
		t.Errorf("%+v", l.Sources)
	}
}

func TestLookSystem(t *testing.T) {
	m := newMachine(t)
	// No security source, two releases, old lists, an interrupted dpkg.
	m.write("/etc/apt/sources.list.d/itest.sources", "Types: deb\nURIs: http://127.0.0.1:8199/main\nSuites: trixie\nComponents: main\nSigned-By: /usr/share/keyrings/none.gpg\n\nEnabled: no\nTypes: deb\nURIs: http://127.0.0.1:8199/security\nSuites: trixie-security\nComponents: main\n")
	old := now.Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(m.root, "/var/lib/apt/lists/partial"), old, old); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(m.root, "/var/lib/dpkg/status"))
	if err != nil {
		t.Fatal(err)
	}
	m.write("/var/lib/dpkg/status", strings.Replace(string(b), "Package: upd-plain\nStatus: install ok installed", "Package: upd-plain\nStatus: install ok half-configured", 1))
	m.answers["apt-cache-policy"] = "Package files:\n 500 http://a trixie/main amd64 Packages\n     release o=Debian,a=stable,n=trixie,l=Debian,c=main\n     origin a\n 500 http://127.0.0.1:8199/main trixie/main amd64 Packages\n     release o=Debian,a=testing,n=forky,l=Debian,c=main\n     origin b\nPinned packages:\n"
	m.write("/usr/bin/unattended-upgrade", "")
	m.answers["apt-config-periodic"] = "U='1'\nL='1'\n"
	m.answers["apt-config-unattended"] = data(t, "unattended.conf")
	l := m.look()
	if f := l.finding(FindSecurity); f == nil || f.Severity != "crit" || f.Line != 7 {
		t.Errorf("%+v", f)
	}
	if f := l.finding(FindOldLists); f == nil || f.Time != old.UnixMilli() {
		t.Errorf("%+v", f)
	}
	if f := l.finding(FindInterrupted); f == nil || !slices.Equal(f.Items, []string{"upd-plain: half-configured"}) {
		t.Errorf("%+v", f)
	}
	if f := l.finding(FindMixed); f == nil || !slices.Contains(f.Groups["forky"], "upd-held") {
		t.Errorf("%+v", f)
	}
	if f := l.finding(FindSource); f == nil || f.Problem.Kind != SourceKey || f.Problem.Value != "/usr/share/keyrings/none.gpg" {
		t.Errorf("%+v", f)
	}
	if f := l.finding(FindAutoSkips); f == nil || f.Count != 1 {
		t.Errorf("%+v", l.Findings)
	}
}

func TestCheck(t *testing.T) {
	m := newMachine(t)
	past := now.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(m.root, "/etc/apt/sources.list.d/itest.sources"), past, past); err != nil {
		t.Fatal(err)
	}
	m.answers["apt-get-check"] = data(t, "check-expired.txt")
	m.answers["apt-cache-check-policies"] = "upd-next:\n  Installed: 1.0\n  Candidate: 2.0\n  Version table:\n     2.0 500\n        500 http://127.0.0.1:8199/next forky/main amd64 Packages\n *** 1.0 100\n        100 /var/lib/dpkg/status\n"
	if err := m.w.Check(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	l := m.look()
	if f := l.finding(FindSource); f == nil || f.Problem.Kind != SourceExpired || f.Line != 11 || l.Checked != now.UnixMilli() {
		t.Errorf("%+v", l.Findings)
	}
	if r := l.reason("upd-next"); r.Kind != WhyDisabled || r.Newest != "2.0" || r.Line != 16 {
		t.Errorf("%+v", r)
	}
	if l, _ := filepath.Glob(m.w.Dir + "/*"); len(l) != 4 { // lists, archives and the two answers
		t.Error(l)
	}
	// A file that was changed since is not judged by what was said before.
	m.w.Now = func() time.Time { return now.Add(time.Hour) }
	m.write("/etc/apt/sources.list.d/other.list", "")
	later := now.Add(time.Minute)
	if err := os.Chtimes(filepath.Join(m.root, "/etc/apt/sources.list.d/other.list"), later, later); err != nil {
		t.Fatal(err)
	}
	if l := m.look(); l.finding(FindSource) != nil {
		t.Errorf("%+v", l.Findings)
	}
	// All of them down is one finding: no connection.
	if err := os.Chtimes(filepath.Join(m.root, "/etc/apt/sources.list.d/other.list"), past, past); err != nil {
		t.Fatal(err)
	}
	var down strings.Builder
	for _, s := range []string{"main/dists/trixie", "security/dists/trixie-security", "back/dists/trixie-backports"} {
		down.WriteString("W: Failed to fetch http://127.0.0.1:8199/" + s + "/InRelease  Could not resolve '127.0.0.1'\n")
	}
	m.answers["apt-get-check"] = "Reading package lists...\n" + down.String()
	if err := m.w.Check(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	l = m.look()
	if f := l.finding(FindOffline); f == nil || f.Count != 3 || l.finding(FindSource) != nil || l.reason("upd-next").Kind != WhyDisabled {
		t.Errorf("%+v", l.Findings)
	}
}

func TestMajor(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.0", "2.0", true}, {"1:9.1-1", "1:10.0-1", true}, {"1.0", "1.9", false}, {"2026c-0", "2027a-0", false}, {"20260101", "20270101", false}, {"r1", "r2", false}} {
		if major(c.a, c.b) != c.want {
			t.Errorf("%s %s", c.a, c.b)
		}
	}
}

func TestWhyNot(t *testing.T) {
	m := newMachine(t)
	m.answers["apt-get-version"] = "apt 3.3.9 (amd64)\n"
	m.answers["apt-why-not"] = "upd-mid:amd64 is not marked\n"
	if r := m.look().reason("upd-blocked"); !slices.Equal(r.Detail, []string{"upd-mid:amd64 is not marked"}) {
		t.Errorf("%+v", r)
	}
}

func TestSecurityLabel(t *testing.T) {
	f := facts{Policy: map[string]*Policy{"a": {Installed: "1", Versions: []Version{{Version: "2", From: []Origin{{URI: "http://s", Dist: "trixie-security/main"}}}}}},
		Packages: []dpkgdb.Package{{Name: "a", Arch: "amd64", Version: "1", State: "installed", Hold: true}}, Native: "amd64", Plain: &Sim{}}
	if r := f.explain(); len(r) != 1 || !r[0].Security || r[0].Kind != WhyHeld {
		t.Errorf("%+v", r)
	}
}

// One line apt cannot read, and apt answers nothing at all.
func TestLookUnreadable(t *testing.T) {
	m := newMachine(t)
	m.write("/etc/apt/sources.list.d/bad.list", "deb http://127.0.0.1:8199/main\n")
	m.answers["apt-cache-policies"] = "FAIL\nE: Malformed entry 1 in list file /etc/apt/sources.list.d/bad.list (Suite)\nE: The list of sources could not be read.\n"
	l := m.look()
	if !l.Unreadable || len(l.Findings) != 1 || len(l.Updates)+len(l.Reasons) != 0 {
		t.Fatalf("%+v", l)
	}
	if f := l.Findings[0]; f.Kind != FindSource || f.Severity != "crit" || f.File != "/etc/apt/sources.list.d/bad.list" || f.Line != 1 || f.Problem.Kind != SourceMalformed {
		t.Errorf("%+v", f)
	}
	// Any other failure is one.
	m.answers["apt-cache-policies"] = "FAIL\nE: something else\n"
	if err := m.w.Look(context.Background()); err == nil {
		t.Error("no error")
	}
}
