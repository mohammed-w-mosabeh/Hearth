package updwhy

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The files in testdata were printed by apt 3.0.4 (Debian 13) and 3.3.9 over
// the sources that test/itest/updrepo.sh makes.
func data(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name)) // #nosec G304 -- testdata
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseSim(t *testing.T) {
	s, err := parseSim(data(t, "upgrade-3.0.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Kept, []string{"upd-adds", "upd-blocked", "upd-held", "upd-mid", "upd-removes"}) || !slices.Equal(s.Phased, []string{"upd-phased"}) || len(s.Inst) != 6 {
		t.Errorf("%+v", s)
	}
	if i := s.Inst[0]; i != (Step{Name: "libc6", Old: "2.41-12+deb13u4", New: "2.41-12+deb13u6", From: "Debian-Security:13/stable-security"}) {
		t.Errorf("%+v", i)
	}
	if s, err = parseSim(data(t, "removes.txt")); err != nil || !reflect.DeepEqual(s.Remv, []Step{{Name: "upd-rival", Old: "1.0"}}) {
		t.Errorf("%+v %v", s, err)
	}
	if s, err = parseSim(data(t, "interrupted.txt")); err != nil || s.Unfinished != 1 {
		t.Errorf("%+v %v", s, err)
	}
	// Another language is refused, not misread.
	if _, err := parseSim("Paketlisten werden gelesen…\nDie folgenden Pakete sind zurückgehalten worden:\n  a\n"); err == nil {
		t.Error("German was taken")
	}
	if _, err := parseSim("جارٍ قراءة قوائم الحزم...\n"); err == nil {
		t.Error("Arabic was taken")
	}
}

func TestChain(t *testing.T) {
	for _, f := range []string{"blocked-3.0.txt", "blocked-3.3.txt"} {
		text := data(t, f)
		got := chain(text, text)
		if len(got) < 6 || !strings.Contains(got[0], "Depends: upd-") || !slices.Contains(got, "2. upd-mid:amd64=2.0 Depends upd-absent (>= 3)") || !slices.Contains(got, "but none of the choices are installable:") {
			t.Errorf("%s: %q", f, got)
		}
	}
}

func TestParsePolicy(t *testing.T) {
	p, err := parsePolicy(data(t, "policy.txt"))
	if err != nil || len(p) != 10 {
		t.Fatal(len(p), err)
	}
	if v := p["upd-pinned"]; v.Candidate != "1.0" || v.Versions[1].Priority != 1001 || !v.Versions[1].Installed || newest(v).Version != "2.0" {
		t.Errorf("%+v", v)
	}
	if v := p["upd-phased"]; v.Versions[0].Phased != 1 || v.Versions[0].From[0].Dist != "trixie/main" {
		t.Errorf("%+v", v)
	}
	if newest(p["upd-hand"]) != nil {
		t.Error("dpkg's own list counts as a source")
	}
	l := parseLists(data(t, "lists.txt"))
	if len(l) != 6 || l[0].Priority != 100 || l[0].Fields["a"] != "trixie-backports" || l[1].Fields["l"] != "Debian-Security" || l[5].Fields["site"] != "deb.debian.org" {
		t.Errorf("%+v", l)
	}
}

func TestParseCheck(t *testing.T) {
	back := "http://127.0.0.1:8199/back trixie-backports"
	for file, want := range map[string][3]string{
		"ok": {}, "expired": {SourceExpired, back}, "renamed": {SourceRenamed, back, "other-backports"}, "tampered": {SourceTampered, back},
		"unsigned": {SourceUnsigned, back}, "gone": {SourceNotFound, back}, "otherkey": {SourceKey, back, "389137429EEC1AABB80C66F7F38D026CCB955CAB"},
		"suite-404": {SourceNotFound, "http://127.0.0.1:8199/main bookworm-gone"}, "dns": {SourceUnreachable, "http://no-such-host.invalid/x trixie"},
		"key-missing": {SourceKey, "http://127.0.0.1:8199/security trixie-security", "5FA4708839CE0394D7AD2EAD7EAE7D54C8813566"},
		"key-file":    {SourceKey, "http://127.0.0.1:8199/security trixie-security"},
		"component":   {SourceComponent, "http://127.0.0.1:8199/main trixie", "contrib"},
	} {
		got, answered := parseCheck(data(t, "check-"+file+".txt"))
		if !answered {
			t.Errorf("%s: no answer", file)
		}
		if want[0] == "" {
			if len(got) != 0 {
				t.Errorf("%s: %+v", file, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Kind != want[0] || got[0].URI+" "+got[0].Suite != want[1] || got[0].Value != want[2] || got[0].Detail == "" {
			t.Errorf("%s: %+v, want %v", file, got, want)
		}
	}
	got, _ := parseCheck(data(t, "check-refused.txt"))
	if len(got) != 2 || got[0].Kind != SourceUnreachable || got[1].Kind != SourceUnreachable {
		t.Errorf("%+v", got)
	}
	got, answered := parseCheck(data(t, "check-malformed.txt"))
	if !answered || len(got) != 1 || got[0].Kind != SourceMalformed || got[0].File != "/etc/apt/sources.list.d/bad.sources" || got[0].Entry != 1 {
		t.Errorf("%+v", got)
	}
	// A password in an address stays out of what is shown.
	got, _ = parseCheck("W: Failed to fetch https://me:pw123@x.lan/deb/dists/a/InRelease  401  Unauthorized\n")
	if len(got) != 1 || got[0].Kind != SourceDenied || strings.Contains(got[0].URI+got[0].Detail, "pw123") {
		t.Errorf("%+v", got)
	}
}

func TestSources(t *testing.T) {
	l := parseList("/etc/apt/sources.list", "# a comment about deb files\ndeb [arch=amd64 signed-by=/k.gpg] https://me:pw@x.lan/debian trixie main contrib # mine\n#deb http://deb.debian.org/debian trixie-backports main\ndeb-src http://x a b\ndeb http://flat.lan/ ./\n# deb http://words that are a sentence\n")
	if len(l) != 3 {
		t.Fatalf("%+v", l)
	}
	if s := l[0]; !s.Enabled || s.Line != 2 || s.URI != "https://x.lan/debian" || s.SignedBy != "/k.gpg" || s.arch != "amd64" || !slices.Equal(s.Components, []string{"main", "contrib"}) || !s.is("https://x.lan/debian/", "trixie") {
		t.Errorf("%+v", s)
	}
	if s := l[1]; s.Enabled || s.Line != 3 || s.Suite != "trixie-backports" {
		t.Errorf("%+v", s)
	}
	l = parseDeb822("/x.sources", "# head\nTypes: deb deb-src\nURIs: http://a http://b\nSuites: s t\nComponents: main\nSigned-By:\n -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n abc\n\nEnabled: no\nTypes: deb\nURIs: http://c\nSuites: u/\n\nTypes: deb-src\nURIs: http://d\nSuites: x\n")
	if len(l) != 5 || l[0].Line != 2 || !l[3].Enabled || l[3].SignedBy != "" || l[4].Enabled || l[4].Line != 11 {
		t.Fatalf("%+v", l)
	}
	if text := disabledList(l); text != "Types: deb\nURIs: http://c\nSuites: u/\n\n" {
		t.Errorf("%q", text)
	}
	if n := listName("https://me@deb.debian.org:80/debian_x/", "trixie"); n != "deb.debian.org:80_debian%5fx_dists_trixie_InRelease" {
		t.Error(n)
	}
}

func TestPins(t *testing.T) {
	p := parsePins("/p", "Explanation: why\nPackage: linux-* foo\nPin: version 1.*\nPin-Priority: 1001\n\nPackage: /^lib.*x$/\nPin: release a=y\nPin-Priority: -1\n\nPackage: *\nPin: release o=Debian,a=testing\nPin-Priority: 50\n\nPackage: *\nPin: origin \"x.lan\"\nPin-Priority: 1\n")
	if len(p) != 4 || p[0].Line != 2 || p[1].Priority != -1 {
		t.Fatalf("%+v", p)
	}
	if !p[0].names("linux-image:amd64") || !p[0].names("foo") || p[0].names("food") || !p[1].names("libfoox") || p[2].names("foo") {
		t.Error("names")
	}
	if !p[2].covers(List{Fields: map[string]string{"o": "Debian", "a": "testing"}}) || p[2].covers(List{Fields: map[string]string{"o": "Debian", "a": "stable"}}) || !p[3].covers(List{Fields: map[string]string{"site": "x.lan"}}) {
		t.Error("covers")
	}
}

func TestChangelog(t *testing.T) {
	text := "x (3.0-1) unstable; urgency=high\n\n  * Fixes CVE-2099-1234, CVE-2099-1234 and CVE-2099-99.\n  * <script>alert(1)</script>\n\n -- A B <a@example.invalid>  Wed, 01 Jan 2099 00:00:00 +0000\n\nx (2.0-1) trixie-security; urgency=medium\n\n  * Two.\n\n -- A B <a@example.invalid>  Tue, 01 Jan 2098 00:00:00 +0000\n\nx (1.0-1) trixie; urgency=medium\n\n  * One.\n"
	l, more := ParseChangelog(text, "1.0-1")
	if len(l) != 2 || more || l[0].Version != "3.0-1" || l[0].Urgency != "high" || !slices.Equal(l[0].CVEs, []string{"CVE-2099-1234"}) || !strings.Contains(l[0].Text, "<script>") || l[1].Date != "Tue, 01 Jan 2098 00:00:00 +0000" {
		t.Errorf("%+v", l)
	}
	if l, _ := ParseChangelog("garbage", "1"); l == nil || len(l) != 0 {
		t.Error(l)
	}
	if l, more := ParseChangelog(strings.Repeat("x (9-1) a; urgency=low\n\n  * y\n\n -- A <a@b>  d\n\n", 200), "1"); len(l) != maxEntries || !more {
		t.Error(len(l), more)
	}
}

func TestUnattended(t *testing.T) {
	r := ParseUnattendedLog(data(t, "unattended.log"), time.UTC)
	if r == nil || r.Failed || !r.Finished || !slices.Equal(r.Lines, []string{"All upgrades installed"}) {
		t.Errorf("%+v", r)
	}
	r = ParseUnattendedLog(data(t, "unattended.log")+"2026-12-24 06:00:00,000 INFO Starting unattended upgrades script\n2026-12-24 06:00:01,000 ERROR Installing the upgrades failed!\nTraceback\n2026-12-24 06:00:01,000 ERROR error message: installArchives() failed\n", time.UTC)
	if r == nil || !r.Failed || r.Finished || len(r.Lines) != 2 || time.UnixMilli(r.Time).UTC().Day() != 24 {
		t.Errorf("%+v", r)
	}
	if ParseUnattendedLog("", time.UTC) != nil {
		t.Error("a run out of nothing")
	}
	u := parseUnattendedConf(data(t, "unattended.conf") + "Unattended-Upgrade::Allowed-Origins:: Ubuntu:noble\nUnattended-Upgrade::Package-Blacklist:: linux-\n")
	lists := parseLists(data(t, "lists.txt"))
	var took []string
	for _, l := range lists {
		if u.takes(l, "Debian", "trixie") {
			took = append(took, l.Dist)
		}
	}
	if len(u.Patterns) != 4 || !slices.Equal(took, []string{"trixie-security/main", "trixie/main"}) || !u.skips("linux-image-amd64") || u.skips("gnu-linux-") {
		t.Errorf("%+v %v", u, took)
	}
}

func FuzzAnswers(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.txt")
	for _, n := range files {
		f.Add(data(f, filepath.Base(n)))
	}
	f.Fuzz(func(_ *testing.T, text string) {
		_, _ = parseSim(text)
		_, _ = parsePolicy(text)
		_ = parseLists(text)
		_, _ = parseCheck(text)
		_ = chain(text, text)
		_ = ParseUnattendedLog(text, time.UTC)
		_ = parseUnattendedConf(text)
	})
}

func FuzzSources(f *testing.F) {
	f.Add("deb [signed-by=/k] http://a b c\n#deb http://a b c", "a")
	f.Add("Types: deb\nURIs: http://u:p@a\nSuites: b\nSigned-By:\n x\n\nPackage: /a(/\nPin: release a=b\nPin-Priority: 1\n", "a")
	f.Fuzz(func(t *testing.T, text, name string) {
		for _, s := range append(parseList("/f", text), parseDeb822("/f", text)...) {
			if strings.Contains(s.URI, "@") && userinfo.MatchString(s.URI) {
				t.Fatalf("a password shows: %q", s.URI)
			}
			_ = listName(s.raw, s.Suite)
		}
		for _, p := range parsePins("/f", text) {
			_ = p.names(name)
			_ = p.covers(List{Fields: map[string]string{"a": name}})
		}
	})
}

func FuzzChangelog(f *testing.F) {
	f.Add("x (3.0-1) unstable; urgency=high\n\n  * Fixes CVE-2099-1234.\n\n -- A B <a@example.invalid>  Wed\n", "1")
	f.Fuzz(func(t *testing.T, text, v string) {
		l, _ := ParseChangelog(text, v)
		if l == nil || len(l) > maxEntries {
			t.Fatal(len(l))
		}
	})
}
