package updates

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/posture"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
	"github.com/mohammed-w-mosabeh/hearth/internal/updwhy"
)

type fake struct {
	t       *testing.T
	jobs    []string
	look    updwhy.Look
	metered bool
	refresh error
	repair  broker.RepairResult
	apt     func(j pkgs.Job) (string, error)
	calls   []string
}

func (f *fake) run(_ context.Context, j pkgs.Job) (string, error) {
	f.jobs = append(f.jobs, strings.Join(j.Argv, " "))
	if !j.Background || j.MaxMemory == 0 {
		f.t.Errorf("%v is not a background job", j.Argv)
	}
	switch {
	case len(j.Argv) == 2 && j.Argv[1] == "updates-look":
		b, _ := json.Marshal(f.look)
		return "", os.WriteFile(filepath.Join(j.Dir, updwhy.LookFile), b, 0o600)
	case j.Argv[0] == "apt-get":
		return f.apt(j)
	case j.Argv[1] == "updates-notes":
		return "", os.WriteFile(filepath.Join(j.Dir, updwhy.NotesFile), []byte(`{"changelog":"","news":"demo (2.0) unstable; urgency=low\n\n  Read me first.\n\n -- A <a@b.invalid>  Mon, 01 Jan 2024 00:00:00 +0000\n"}`), 0o600)
	}
	return "", nil
}

func (f *fake) Call(_ context.Context, method string, _, out any) error {
	f.calls = append(f.calls, method)
	var a any = f.repair
	if method == "updates.unattended" {
		a = updwhy.Run{Time: 5, Failed: true, Lines: []string{"no space"}}
	}
	b, _ := json.Marshal(a)
	return json.Unmarshal(b, out)
}

func (f *fake) Audit(context.Context, store.AuditEntry) error { return nil }

func setup(t *testing.T) (*fake, *Service, http.Handler) {
	t.Helper()
	f := &fake{t: t, look: updwhy.Look{Time: time.Now().UnixMilli(), Unattended: updwhy.Unattended{Installed: true}, Sources: []updwhy.Source{},
		Updates: []updwhy.Update{{Name: "demo", Arch: "all", Old: "1.0", New: "2.0", SourceOld: "1.0", Size: 10, Disk: -5, Security: true, Major: true, Services: []string{"demo.service", "off.service"}}},
		Reasons: []updwhy.Reason{{Name: "kept", Arch: "amd64", Kind: updwhy.WhyHeld, Installed: "1", Newest: "2", SourceOld: "1"}}, Findings: []updwhy.Finding{{Kind: updwhy.FindInterrupted, Severity: "crit", Items: []string{"demo: unpacked"}}}}}
	s := New(Config{Run: f.run, Exe: "/usr/bin/hearthd", Dir: filepath.Join(t.TempDir(), "updates"), Broker: f, Root: t.TempDir(), Archive: t.TempDir(), Log: slog.New(slog.DiscardHandler),
		Refresh: func(context.Context) error { return f.refresh },
		Last: func(_ context.Context, action string, targets ...string) (time.Time, error) {
			if action != "package.hold" || !slices.Equal(targets, []string{"kept", "kept:amd64"}) {
				t.Error(action, targets)
			}
			return time.UnixMilli(7), nil
		},
		Active:  func(_ context.Context, u string) bool { return u != "off.service" },
		Restart: func(context.Context) posture.Restart { return posture.Restart{Services: []string{"old.service"}} },
		Owners: func(p []string) (map[string]string, error) {
			return map[string]string{p[0]: "oldpkg:amd64"}, nil
		},
		Metered: func(context.Context) (bool, bool) { return f.metered, f.metered }})
	mux := http.NewServeMux()
	s.Register(mux)
	reg := actions.NewRegistry(f)
	s.RegisterActions(reg)
	mux.HandleFunc("POST /api/v1/actions/{kind}/{action}", reg.Handle)
	return f, s, mux
}

func send(t *testing.T, h http.Handler, method, path, body string, out any) int {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code == http.StatusOK && out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err, w.Body.String())
		}
	}
	return w.Code
}

func TestView(t *testing.T) {
	f, s, h := setup(t)
	var v View
	if c := send(t, h, "GET", "/api/v1/updates", "", &v); c != 200 || v.Ready || !v.Stale || v.Updates == nil {
		t.Errorf("%d %+v", c, v)
	}
	if c := send(t, h, "POST", "/api/v1/updates/look", `{}`, &v); c != 200 || !v.Ready || v.Stale {
		t.Fatalf("%d %+v", c, v)
	}
	want := Summary{Updates: 1, Security: 1, Services: 1, Major: 1, Size: 10, Disk: -5}
	if v.Summary != want || !slices.Equal(v.Updates[0].Services, []string{"demo.service"}) {
		t.Errorf("%+v", v.Summary)
	}
	if len(v.Reasons) != 2 || v.Reasons[0].Since != 7 || v.Reasons[1].Name != "oldpkg" || v.Reasons[1].Kind != updwhy.WhyRestart {
		t.Errorf("%+v", v.Reasons)
	}
	kinds := []string{}
	for _, x := range v.Findings {
		kinds = append(kinds, x.Kind)
	}
	if !slices.Equal(kinds, []string{updwhy.FindInterrupted, updwhy.FindRestart, updwhy.FindAutoFailed}) {
		t.Error(kinds)
	}
	// Nothing changed: no second worker, unless asked.
	send(t, h, "POST", "/api/v1/updates/look", `{}`, nil)
	if len(f.jobs) != 1 {
		t.Error(f.jobs)
	}
	send(t, h, "POST", "/api/v1/updates/look", `{"force":true}`, nil)
	if len(f.jobs) != 2 {
		t.Error(f.jobs)
	}
	// The answer survives a restart of hearthd, as an old one.
	if v := New(s.cfg).View(context.Background()); !v.Ready || !v.Stale {
		t.Errorf("%+v", v)
	}
	for _, body := range []string{``, `{"path":"/etc"}`, `{} {}`, `[]`} {
		if c := send(t, h, "POST", "/api/v1/updates/look", body, nil); c != 400 {
			t.Errorf("%q: %d", body, c)
		}
	}
}

func TestCheckMetered(t *testing.T) {
	f, _, h := setup(t)
	f.metered = true
	if c := send(t, h, "POST", "/api/v1/updates/check", `{}`, nil); c != 409 || len(f.jobs) != 0 {
		t.Error(c, f.jobs)
	}
	var v View
	if c := send(t, h, "POST", "/api/v1/updates/check", `{"anyway":true,"disabled":true}`, &v); c != 200 || !slices.Equal(f.jobs, []string{"hearthd updates-check all", "hearthd updates-look"}) {
		t.Error(c, f.jobs)
	}
	if !slices.ContainsFunc(v.Findings, func(x updwhy.Finding) bool { return x.Kind == updwhy.FindMetered }) || !v.Metered {
		t.Errorf("%+v", v.Findings)
	}
}

func TestNews(t *testing.T) {
	f, _, h := setup(t)
	ask := func(body string) (int, News) {
		var n News
		c := send(t, h, "POST", "/api/v1/updates/news", body, &n)
		return c, n
	}
	if c, _ := ask(`{"name":"demo","arch":"all"}`); c != 404 {
		t.Error("before a look:", c)
	}
	send(t, h, "POST", "/api/v1/updates/look", `{}`, nil)
	for _, b := range []string{`{"name":"../demo","arch":"all"}`, `{"name":"other","arch":"all"}`, `{"name":"demo","arch":"arm64"}`} {
		if c, _ := ask(b); c != 404 {
			t.Error(b, c)
		}
	}
	f.metered = true
	if c, n := ask(`{"name":"demo","arch":"all"}`); c != 200 || n.Skipped != "metered" {
		t.Errorf("%d %+v", c, n)
	}
	f.apt = func(pkgs.Job) (string, error) { return "E: Could not resolve 'deb.debian.org'", errors.New("exit 100") }
	if _, n := ask(`{"name":"demo","arch":"all","anyway":true}`); n.Skipped != "offline" {
		t.Errorf("%+v", n)
	}
	f.metered = false
	var asked []string
	f.apt = func(j pkgs.Job) (string, error) {
		asked = append(asked, strings.Join(j.Argv, " "))
		if slices.Contains(j.Argv, "changelog") {
			return "", os.WriteFile(filepath.Join(j.Dir, "demo.changelog"), []byte("demo (2.0) unstable; urgency=high\n\n  * <b>Fix</b> CVE-2099-12345.\n\n -- A <a@b.invalid>  Mon, 01 Jan 2024 00:00:00 +0000\n\ndemo (1.0) unstable; urgency=low\n\n  * Old.\n\n -- A <a@b.invalid>  Sun, 01 Jan 2023 00:00:00 +0000\n"), 0o600)
		}
		return "", os.WriteFile(filepath.Join(j.Dir, "demo_2.0_all.deb"), nil, 0o600)
	}
	_, n := ask(`{"name":"demo","arch":"all"}`)
	if len(n.Entries) != 1 || n.From != "source" || n.More || !strings.Contains(n.Entries[0].Text, "<b>Fix</b>") || !slices.Equal(n.Entries[0].CVEs, []string{"CVE-2099-12345"}) {
		t.Errorf("%+v", n)
	}
	ask(`{"name":"demo","arch":"all"}`) // from the cache
	if len(asked) != 1 || asked[0] != "apt-get -q -d changelog demo=2.0" {
		t.Error(asked)
	}
	if _, n := ask(`{"name":"demo","arch":"all","package":true}`); len(n.News) != 1 || n.From != "package" {
		t.Errorf("%+v", n)
	}
	// A source without a changelog says so.
	f.apt = func(pkgs.Job) (string, error) {
		return "E: Failed to fetch  Changelog unavailable", errors.New("exit 100")
	}
	if c, n := ask(`{"name":"kept","arch":"amd64"}`); c != 200 || n.From != "" || n.Skipped != "" || n.Size != -1 {
		t.Errorf("%d %+v", c, n)
	}
}

func TestActions(t *testing.T) {
	f, _, h := setup(t)
	do := func(name, extra string) (int, actions.Result) {
		var r actions.Result
		c := send(t, h, "POST", "/api/v1/actions/updates/"+name, `{"target":"all"`+extra+`}`, &r)
		return c, r
	}
	if c, _ := do("refresh", `,"params":{"path":"/x"}`); c != 400 {
		t.Error(c)
	}
	f.metered = true
	if c, _ := do("refresh", ""); c != 409 {
		t.Error(c)
	}
	if c, r := do("refresh", `,"params":{"anyway":"true"}`); c != 200 || r.Done != 1 {
		t.Error(c, r)
	}
	f.metered, f.refresh = false, errors.New("no")
	if c, r := do("refresh", ""); c != 200 || len(r.Failed) != 1 || f.jobs[len(f.jobs)-2] != "hearthd updates-check sources" {
		t.Error(c, r, f.jobs)
	}
	if c, _ := do("repair", ""); c != 409 {
		t.Error("no preview needed:", c)
	}
	var p struct {
		Token string
		Plan  actions.Plan
	}
	if c := send(t, h, "POST", "/api/v1/actions/updates/repair", `{"target":"all","preview":true}`, &p); c != 200 || p.Token == "" {
		t.Fatal(c, p)
	}
	f.repair = broker.RepairResult{Left: []string{"demo"}, Lines: []string{"<i>bad</i>"}}
	if c, r := do("repair", `,"token":"`+p.Token+`"`); c != 200 || len(r.Failed) != 1 || r.Failed[0].Detail != "<i>bad</i>" {
		t.Error(c, r)
	}
	f.look.Findings = nil
	if c := send(t, h, "POST", "/api/v1/actions/updates/repair", `{"target":"all","preview":true}`, nil); c != 404 {
		t.Error(c)
	}
}
