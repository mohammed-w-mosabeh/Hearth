package etchist

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// fake answers like the broker and keeps what it was asked.
type fake struct {
	answers map[string]any // by method, or view for config.history.read
	calls   []string
	err     error
}

func (f *fake) Call(_ context.Context, method string, params, out any) error {
	b, _ := json.Marshal(params)
	f.calls = append(f.calls, method+" "+string(b))
	if f.err != nil {
		return f.err
	}
	key := method
	if p, ok := params.(confhist.ReadParams); ok {
		key = p.View
	}
	a, _ := json.Marshal(f.answers[key])
	return json.Unmarshal(a, out)
}

func (f *fake) AuditBetween(_ context.Context, from, _ time.Time, _ int) ([]store.AuditRow, error) {
	return []store.AuditRow{{Time: from.Add(3 * time.Second), Action: "unit/enable", Target: "system/a.service"}}, nil
}

func (f *fake) Audit(context.Context, store.AuditEntry) error { return nil }

func serve(t *testing.T, f *fake) (*Service, http.Handler, *actions.Registry) {
	t.Helper()
	info := t.TempDir()
	for n, s := range map[string]string{"nginx-common.list": "/etc/nginx/nginx.conf\n/usr/lib/systemd/system/nginx.service\n", "demo:amd64.list": "/etc/demo.conf\n/lib/systemd/system/demo.service\n/lib/systemd/system/off.service\n"} {
		if err := os.WriteFile(filepath.Join(info, n), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Config{Broker: f, Audit: f, Info: info, Dir: t.TempDir(), Log: slog.New(slog.DiscardHandler),
		Active: func(_ context.Context, u string) bool { return u != "off.service" }})
	mux := http.NewServeMux()
	s.Register(mux)
	reg := actions.NewRegistry(f)
	s.RegisterActions(reg)
	return s, mux, reg
}

func get(t *testing.T, h http.Handler, method, path, body string) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w.Code, w.Body.String()
}

const (
	snapID  = "20261223T100000.000"
	entryID = "0123456789abcdef"
)

func TestViewsRefuseWhatIsNoID(t *testing.T) {
	f := &fake{answers: map[string]any{}}
	_, h, _ := serve(t, f)
	for _, p := range []string{"nothing", "change?snapshot=" + snapID, "change?snapshot=/etc/shadow&entry=" + entryID, "compare?entry=../x", "snapshot?snapshot=" + snapID + "&page=x",
		"snapshot?snapshot=" + snapID + "&page=-1", "undo?snapshot=" + snapID + "&side=old", "undo?snapshot=" + snapID + "&side=up&entries=" + entryID, "shipped?entry=" + entryID, "merge-plan?entry=" + entryID + "&keep=both"} {
		if code, _ := get(t, h, "GET", "/api/v1/config/"+p, ""); code != http.StatusBadRequest {
			t.Errorf("%s: %d", p, code)
		}
	}
	for _, b := range []string{"", "{}", `{"text":"a"}`, `{"text":"ab","x":1}`, `{"text":"a\nb"}`} {
		if code, _ := get(t, h, "POST", "/api/v1/config/search", b); code != http.StatusBadRequest {
			t.Errorf("%s: %d", b, code)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("the broker was asked: %v", f.calls)
	}
}

func TestErrorsHaveCodes(t *testing.T) {
	f := &fake{}
	_, h, _ := serve(t, f)
	for _, x := range []struct {
		err  error
		code int
		word string
	}{{broker.ErrNotMember, 403, "not_member"}, {broker.ErrUnavailable, 503, "no_broker"}, {broker.Errorf(broker.CodeNotFound, "x"), 404, "gone"}, {broker.Errorf(broker.CodeFailed, "x"), 500, "failed"}} {
		f.err = x.err
		if code, body := get(t, h, "GET", "/api/v1/config/status", ""); code != x.code || !strings.Contains(body, `"code":"`+x.word+`"`) {
			t.Errorf("%v: %d %s", x.err, code, body)
		}
	}
}

func TestTimelineNamesHearth(t *testing.T) {
	now := time.Now().UnixMilli()
	row := func(p, cause string) confhist.Row {
		return confhist.Row{ID: entryID, Path: p, When: now, Cause: confhist.Cause{Kind: cause}}
	}
	f := &fake{answers: map[string]any{"timeline": confhist.Timeline{Points: []confhist.Point{{ID: snapID, Changes: []confhist.Row{
		row("systemd/system/multi-user.target.wants/a.service", confhist.CauseUnknown), row("fstab", confhist.CauseHand), row("systemd/system/b.service", confhist.CausePackage)}}}}}}
	_, h, _ := serve(t, f)
	code, body := get(t, h, "GET", "/api/v1/config/timeline", "")
	var v confhist.Timeline
	if json.Unmarshal([]byte(body), &v) != nil || code != 200 {
		t.Fatal(code, body)
	}
	c := v.Points[0].Changes
	if c[0].Cause.Kind != confhist.CauseHearth || c[0].Cause.Names[0] != "unit/enable" || c[1].Cause.Kind != confhist.CauseHand || c[2].Cause.Kind != confhist.CausePackage {
		t.Errorf("%+v", c)
	}
}

func TestUnits(t *testing.T) {
	s, _, _ := serve(t, &fake{})
	got := s.units(context.Background(), []string{"demo.conf", "nginx/sites-enabled/x", "systemd/system/x.service.d/a.conf", "systemd/system/t@.service", "hosts"})
	if len(got) != 3 || got[0].Name != "x.service" || got[1].Name != "demo.service" || got[2].Name != "nginx.service" {
		t.Errorf("%+v", got)
	}
}

func post(t *testing.T, reg *actions.Registry, name, body string) (int, string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/actions/{kind}/{action}", reg.Handle)
	return get(t, mux, "POST", "/api/v1/actions/config/"+name, body)
}

func TestUndoAction(t *testing.T) {
	hash := strings.Repeat("a", 64)
	step := confhist.PreviewStep{Op: confhist.OpWrite, Detail: confhist.Detail{ID: entryID, Path: "fstab"}}
	f := &fake{answers: map[string]any{"undo": confhist.Preview{Hash: hash, Steps: []confhist.PreviewStep{step}},
		"config.undo": confhist.UndoResult{Checked: confhist.Checked{OK: true}, Outcome: &confhist.Outcome{Done: []string{"fstab"}}}}}
	_, _, reg := serve(t, f)
	req := func(hash, extra string) string {
		return `{"target":"` + snapID + `","params":{"side":"old","entries":"` + entryID + `","hash":"` + hash + `"}` + extra + `}`
	}
	if code, body := post(t, reg, "undo", req(strings.Repeat("b", 64), `,"preview":true`)); code != http.StatusConflict {
		t.Errorf("another preview's hash: %d %s", code, body)
	}
	if code, _ := post(t, reg, "undo", `{"target":"/etc/fstab","params":{"side":"old","entries":"`+entryID+`","hash":"`+hash+`"},"preview":true}`); code != http.StatusBadRequest {
		t.Errorf("a path as target: %d", code)
	}
	code, body := post(t, reg, "undo", req(hash, `,"preview":true`))
	var v struct {
		Token string `json:"token"`
	}
	if json.Unmarshal([]byte(body), &v) != nil || code != 200 || v.Token == "" || !strings.Contains(body, "/etc/fstab") {
		t.Fatal(code, body)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "config.undo") {
			t.Fatal("it ran before the confirmation")
		}
	}
	if code, body = post(t, reg, "undo", req(hash, `,"token":"`+v.Token+`"`)); code != 200 || !strings.Contains(body, `"done":1`) {
		t.Errorf("%d %s", code, body)
	}
	// A failed check names the program and gives its words.
	f.answers["config.undo"] = confhist.UndoResult{Checked: confhist.Checked{Results: []confhist.CheckResult{{Name: "visudo -c", Output: []string{"syntax error"}}}}}
	_, body = post(t, reg, "undo", req(hash, `,"preview":true`))
	_ = json.Unmarshal([]byte(body), &v)
	if code, body = post(t, reg, "undo", req(hash, `,"token":"`+v.Token+`"`)); code != http.StatusConflict || !strings.Contains(body, `check_failed\nvisudo -c\nsyntax error`) {
		t.Errorf("%d %s", code, body)
	}
}

func FuzzFromTar(f *testing.F) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	_ = w.WriteHeader(&tar.Header{Name: "./etc/a", Typeflag: tar.TypeReg, Size: 2, Mode: 0o644})
	_, _ = w.Write([]byte("hi"))
	_ = w.Close()
	f.Add(b.Bytes())
	f.Fuzz(func(t *testing.T, b []byte) {
		if got, err := fromTar(bytes.NewReader(b), "etc/a"); err == nil && len(got) > len(b) {
			t.Fatalf("%d bytes from %d", len(got), len(b))
		}
	})
}
