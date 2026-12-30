package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const testToken = "hearth_ro_test" // #nosec G101 -- not a credential

// hearthd stands in for the daemon: it answers only with the right token.
func hearthd(t *testing.T, answers map[string]string) func(args ...string) (int, string, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("the CLI sent %s", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, ok := answers[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	cfg := t.TempDir()
	dir := filepath.Join(cfg, "hearth")
	if err := os.MkdirAll(filepath.Join(dir, "tokens"), 0o700); err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	if err := os.WriteFile(filepath.Join(dir, "config.json"), fmt.Appendf(nil, `{"port":%d}`, port), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tokens", "cli.token"), []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return cfg
		}
		return ""
	}
	return func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := run(context.Background(), args, env, &out, &errOut)
		return code, out.String(), errOut.String()
	}
}

func TestCommands(t *testing.T) {
	cli := hearthd(t, map[string]string{
		"/api/v1/alerts/events": `{"events":[{"rule_name":"Disk","instance":"/","severity":"warning","started_at":1700000000000},
			{"rule_name":"Old","severity":"info","started_at":1700000000000,"ended_at":1700000100000}]}`,
		"/api/v1/net/sockets": `{"listeners":[{"proto":"tcp","address":"127.0.0.1","port":631,"scope":"loopback","user":"root","owner":{"group_name":"cups"}}]}`,
		"/api/v1/services":    `{"units":[{"name":"ssh.service","scope":"system","active":"active","sub":"running"}]}`,
		"/api/v1/containers":  `{"state":"ok","containers":[{"name":"web","image":"nginx","state":"running","status":"Up 2 hours"}]}`,
		"/api/v1/metrics/live": `{"t":[1,2],"series":{"cpu.usage":[10,12.5],"load1":[0.5,null],"mem.used":[null,2147483648],
			"swap.used":[0,0],"disk.used:/home":[1024,2048]}}`,
	})
	for _, tc := range []struct {
		cmd  string
		want []string
	}{
		{"alerts", []string{"SEVERITY", "Disk", "open", "ended "}},
		{"ports", []string{"631", "cups", "loopback"}},
		{"units", []string{"ssh.service", "running"}},
		{"containers", []string{"web", "Up 2 hours"}},
		{"status", []string{"12.5%", "0.50", "2.0 GiB", "Used on /home", "2.0 KiB", "Open alerts    1"}},
	} {
		code, out, stderr := cli(tc.cmd)
		if code != 0 {
			t.Errorf("%s: exit %d: %s", tc.cmd, code, stderr)
		}
		for _, w := range tc.want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: no %q in:\n%s", tc.cmd, w, out)
			}
		}
	}
	// --json passes the answer on, before or after the command.
	for _, args := range [][]string{{"--json", "units"}, {"units", "--json"}} {
		if _, out, _ := cli(args...); !strings.HasPrefix(out, `{"units":[`) {
			t.Errorf("%v: %s", args, out)
		}
	}
	if _, out, _ := cli("status", "--json"); !strings.HasPrefix(out, `{"metrics":{`) || !strings.Contains(out, `"alerts":{`) {
		t.Errorf("status --json: %s", out)
	}
}

func TestEscapeSequencesAreNotPrinted(t *testing.T) {
	cli := hearthd(t, map[string]string{
		"/api/v1/containers": `{"state":"ok","containers":[{"name":"a\u001b]0;pwned\u0007b\u009b31m","image":"x\ty\nz","state":"\u202eevil","status":""}]}`,
	})
	_, out, _ := cli("containers")
	if strings.ContainsAny(out, "\x1b\x07\u009b\u202e") {
		t.Errorf("control characters reached the terminal: %q", out)
	}
	if strings.Count(out, "\n") != 2 {
		t.Errorf("a name broke the table: %q", out)
	}
}

func TestErrorsSayWhatToDo(t *testing.T) {
	cli := hearthd(t, map[string]string{})
	if code, _, stderr := cli("units"); code != 1 || !strings.Contains(stderr, "read-only token") {
		t.Errorf("refused route: %d %q", code, stderr)
	}
	if code, _, stderr := cli("reboot"); code != 2 || !strings.Contains(stderr, "unknown command") {
		t.Errorf("unknown command: %d %q", code, stderr)
	}
	if code, _, _ := cli(); code != 2 {
		t.Errorf("no command: %d", code)
	}
	if code, out, _ := cli("--help"); code != 0 || !strings.Contains(out, "usage:") {
		t.Errorf("help: %d %q", code, out)
	}
	other := filepath.Join(t.TempDir(), "other.token")
	if err := os.WriteFile(other, []byte("wrong\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := cli("--token-file", other, "units"); code != 1 || !strings.Contains(stderr, "refused") {
		t.Errorf("wrong token: %d %q", code, stderr)
	}
	if err := os.Chmod(other, 0o644); err != nil { // #nosec G302 -- the case under test
		t.Fatal(err)
	}
	if code, _, stderr := cli("--token-file", other, "units"); code != 1 || !strings.Contains(stderr, "chmod 600") {
		t.Errorf("readable token: %d %q", code, stderr)
	}
	if code, _, stderr := cli("--token-file", other+"-none", "units"); code != 1 || !strings.Contains(stderr, "Tokens page") {
		t.Errorf("no token: %d %q", code, stderr)
	}
}

func TestBadPortInConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"port":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readPort(path); err == nil {
		t.Error("a port under 1024 was accepted")
	}
}

func FuzzClean(f *testing.F) {
	for _, s := range []string{"web", "\x1b[31m", "a\nb", "\u202e", "\xff", "مرحبا"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, r := range clean(s) {
			if r < 0x20 || (r >= 0x7f && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
				t.Fatalf("%q survived in %q", r, clean(s))
			}
		}
	})
}

func TestSpace(t *testing.T) {
	cli := hearthd(t, map[string]string{"/api/v1/fusha/summary": `{"mounts":[{"path":"/","size":1073741824,"used":536870912,"free":536870912,"reclaim":{"rebuild":2048}}],
		"user":{"finished":"2026-12-22T10:00:00Z"},"held":{"count":2,"bytes":1024}}`})
	code, out, stderr := cli("space")
	for _, w := range []string{"1.0 GiB", "2.0 KiB", "2026-12-22T10:00:00Z", "2 items, 1.0 KiB"} {
		if code != 0 || !strings.Contains(out, w) {
			t.Errorf("no %q in %q %s", w, out, stderr)
		}
	}
	if _, out, _ := cli("space", "--json"); !strings.HasPrefix(out, `{"mounts":[`) {
		t.Errorf("--json: %s", out)
	}
}

func TestSpaceScan(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, n := range map[string]int{"code/app/package.json": 2, "code/app/node_modules/x.js": 2_000_000, "Videos/\x1b[2Ja.mkv": 3_000_000} {
		p := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc", filepath.Join(home, "out")); err != nil {
		t.Fatal(err)
	}
	cli := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := run(t.Context(), args, func(k string) string { return map[string]string{"HOME": home}[k] }, &out, &errOut)
		return code, out.String(), errOut.String()
	}
	code, out, stderr := cli("space", "scan")
	if code != 0 || !strings.Contains(out, "Videos") || !strings.Contains(out, "made again  1.9 MiB") || strings.Contains(out, "\x1b") {
		t.Errorf("%d %q %s", code, out, stderr)
	}
	code, out, _ = cli("--json", "space", "scan", "--root", filepath.Join(home, "code"))
	if code != 0 || !strings.Contains(out, `"files":2`) || !strings.Contains(out, `"name":"app"`) {
		t.Errorf("%d %s", code, out)
	}
	for _, root := range []string{"/etc", filepath.Join(home, ".."), filepath.Join(home, "out"), filepath.Join(home, "none"), filepath.Join(home, "code/app/package.json")} {
		if code, out, _ := cli("space", "scan", "--root", root); code != 1 || out != "" {
			t.Errorf("%s was scanned: %s", root, out)
		}
	}
	for _, args := range [][]string{{"space", "clean"}, {"space", "scan", "scan"}, {"space", "--root", home}, {"units", "scan"}, {"space", "scan", "--root"}, {"space", "scan", "--root="}} {
		if code, _, _ := cli(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}

// FuzzArgs: whatever is typed, a scan stays in the home.
func FuzzArgs(f *testing.F) {
	f.Add("space scan --root /etc", "../x")
	f.Add("--json space scan --root=a", "a")
	f.Add("open my-nas", "a")
	home, err := filepath.EvalSymlinks(f.TempDir())
	if err != nil {
		f.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "a/b"), 0o700); err != nil {
		f.Fatal(err)
	}
	f.Chdir(home)
	f.Fuzz(func(t *testing.T, line, root string) {
		o, err := parseArgs(strings.Fields(line))
		if err == nil && (commands[o.command] == nil && o.command != "open" || (o.command == "open") != aliasRe.MatchString(o.alias) || o.scan && o.command != "space" || o.root != "" && !o.scan) {
			t.Fatalf("%q gave %+v", line, o)
		}
		for _, r := range []string{root, o.root} {
			if got, err := scanRoot(r, home); err == nil && got != home && !strings.HasPrefix(got, home+"/") {
				t.Fatalf("%q leads to %q", r, got)
			}
		}
	})
}

func TestOpenService(t *testing.T) {
	good := `{"name":"NAS\u001b[31m","url":"http://nas.lan:5000/"}`
	cli := hearthd(t, map[string]string{"/api/v1/launcher/open": good})
	if code, out, stderr := cli("open", "nas", "--json"); code != 0 || strings.TrimSpace(out) != good {
		t.Errorf("%d %q %q", code, out, stderr)
	}
	for _, args := range [][]string{{"open"}, {"open", "../x"}, {"open", "NAS"}, {"open", "a", "b"}, {"open", "http://evil/"}} {
		if code, _, _ := cli(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}

	c := clientFor(t, good)
	var out bytes.Buffer
	opened := ""
	open := func(_ context.Context, link string) error { opened = link; return nil }
	if err := openService(context.Background(), c, options{alias: "nas"}, &out, open); err != nil || opened != "http://nas.lan:5000/" || strings.Contains(out.String(), "\x1b") {
		t.Errorf("%v %q %q", err, opened, out.String())
	}
	// Whatever answers, only a link that may be opened is opened.
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "ssh://-oProxyCommand=x", ""} {
		c = clientFor(t, `{"name":"x","url":"`+bad+`"}`)
		opened = ""
		if err := openService(context.Background(), c, options{alias: "nas"}, &out, open); err == nil || opened != "" {
			t.Errorf("%q: %v, opened %q", bad, err, opened)
		}
	}
}

func clientFor(t *testing.T, body string) *client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "alias=nas" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &client{base: srv.URL, token: testToken, http: srv.Client()}
}

func TestAreas(t *testing.T) {
	answers := map[string]string{
		"/api/v1/areas/launcher": `{"total":2,"services":[{"name":"NAS\u001b[2J","address":"http://10.0.0.2/","state":"up"},{"name":"Blog","state":"down","reason":"refused","paused":true}]}`,
		"/api/v1/areas/restore":  `{"space_used":"1.2 GB","light_points":[{"id":"a","trouble_afterwards":[{"kind":"failed","unit":"x.service"}]}],"full_points_on":false}`,
		"/api/v1/areas/shares":   `{"installed":false}`,
	}
	for _, a := range areas {
		if answers["/api/v1/areas/"+a] == "" {
			answers["/api/v1/areas/"+a] = `{"list":[],"texts":["one","two"],"part":{"name":"n"}}`
		}
	}
	cli := hearthd(t, answers)
	for cmd, want := range map[string][]string{
		"launcher": {"total: 2", "services", "NAME", "ADDRESS", "NAS?[2J", "Blog", "refused", "yes"},
		"restore":  {"space used: 1.2 GB", "full points on: no", "TROUBLE AFTERWARDS", "kind failed, unit x.service"},
		"shares":   {"installed: no"},
		"ai":       {"none", "one\n", "part", "NAME"},
	} {
		code, out, errOut := cli(cmd)
		if code != 0 {
			t.Fatalf("%s: %s", cmd, errOut)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s misses %q:\n%s", cmd, w, out)
			}
		}
	}
	for _, a := range areas {
		if code, out, errOut := cli("--json", a); code != 0 || strings.TrimSpace(out) != answers["/api/v1/areas/"+a] {
			t.Errorf("%s --json: %d %s %s", a, code, out, errOut)
		}
		if !strings.Contains(usage, "\n  "+a+" ") {
			t.Errorf("the help does not name %s", a)
		}
	}
}
