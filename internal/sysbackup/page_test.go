package sysbackup

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

type fakeBroker struct {
	st    Status
	err   error
	calls []string
}

func (f *fakeBroker) Call(_ context.Context, method string, params, out any) error {
	p, _ := json.Marshal(params)
	f.calls = append(f.calls, method+" "+string(p))
	if f.err != nil && method != "backup.system.status" {
		return f.err
	}
	var v any = okay
	switch method {
	case "backup.system.status":
		v = f.st
	case "backup.system.password":
		v = restic.Kit{Password: "abcd"}
	case "backup.system.setup":
		v = Answer{Code: "same", Detail: "sda"}
	}
	if out == nil {
		return nil
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

func newPage(f *fakeBroker) (*Page, *[]string) {
	told := []string{}
	return &Page{Broker: f, Log: slog.New(slog.DiscardHandler), Notify: func(_ context.Context, s, b, sev string) { told = append(told, sev+": "+s+". "+b) }}, &told
}

func TestPage(t *testing.T) {
	f := &fakeBroker{}
	p, _ := newPage(f)
	mux := http.NewServeMux()
	p.Register(mux)
	post := func(path, body string) (int, string) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/backups/system"+path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	if c, b := post("", `{"target":{"kind":"disk","uuid":"1111-2222"},"when":"daily"}`); c != 200 || !strings.Contains(b, `"code":"same"`) {
		t.Error(c, b)
	}
	if c, b := post("/kit", ""); c != 200 || !strings.Contains(b, "abcd") {
		t.Error(c, b)
	}
	n := len(f.calls)
	for _, bad := range []string{`{"target":{"kind":"folder","path":"/etc"},"when":"daily"}`, `{"target":{"kind":"disk","uuid":"1111-2222"},"when":"daily","more":1}`, `[]`} {
		if c, _ := post("", bad); c != 400 {
			t.Error(bad, c)
		}
	}
	if len(f.calls) != n {
		t.Error("root is asked for nonsense", f.calls[n:])
	}
	f.err = broker.Errorf(broker.CodeBadParams, "x")
	if c, b := post("/kit/saved", `{"tail":"no"}`); c != 400 || !strings.Contains(b, `"error":"tail"`) {
		t.Error(c, b)
	}
}

func TestAlerts(t *testing.T) {
	f := &fakeBroker{st: Status{Trouble: []Trouble{{Kind: "broken", Severity: "crit", Code: "files", Test: &proof.Test{Bad: []proof.Bad{{Path: "/var/lib/hearth/backups/blog/x", Run: 1}}}}}}}
	p, told := newPage(f)
	for range 3 {
		if _, err := p.Status(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(*told) != 1 || !strings.HasPrefix((*told)[0], "critical: ") || !strings.Contains((*told)[0], "blog/x") || len(p.Trouble()) != 1 {
		t.Fatal(*told)
	}
	f.st.Trouble = nil
	_, _ = p.Status(t.Context())
	f.st.Trouble = []Trouble{{Kind: "failed", Severity: "warn", Code: "offline"}, {Kind: "failed", Severity: "crit", Code: "offline"}, {Kind: "unusual", Severity: "crit"}, {Kind: "kit_missing", Severity: "warn"}}
	_, _ = p.Status(t.Context())
	if len(*told) != 3 {
		t.Error(*told)
	}
}

func TestActions(t *testing.T) {
	id := strings.Repeat("a", 64)
	f := &fakeBroker{st: Status{Plan: &Plan{}, Place: "a disk", Stored: []Stored{{Snapshot: id, Archives: []Archive{{App: "blog", File: "f", Size: 3}}}}}}
	p, _ := newPage(f)
	reg := actions.NewRegistry(nil)
	p.RegisterActions(reg)
	for name, params := range map[string]map[string]string{"run": {}, "test": {}, "rehearse": {}, "seen": {}, "mend": {}, "forget": {}, "restore": {"snapshot": id}} {
		a, ok := reg.Lookup("sysbackup/" + name)
		if !ok {
			t.Fatal(name)
		}
		r := actions.Request{Target: "system", Params: params}
		if err := a.Validate(r); err != nil {
			t.Error(name, err)
		}
		if a.Validate(actions.Request{Target: "other", Params: params}) == nil || a.Validate(actions.Request{Target: "system", Params: map[string]string{"x": "y"}}) == nil {
			t.Error(name, "takes anything")
		}
		plan, err := a.Plan(t.Context(), r)
		if err != nil || len(plan.Items) != 1 {
			t.Error(name, plan, err)
		}
		if _, err := a.Run(t.Context(), r, plan); err != nil {
			t.Error(name, err)
		}
	}
	for _, want := range []string{`backup.system.test {"full":true}`, `backup.system.restore {"snapshot":"` + id + `"}`, "backup.system.forget null"} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("no %s in %v", want, f.calls)
		}
	}
	a, _ := reg.Lookup("sysbackup/restore")
	if _, err := a.Plan(t.Context(), actions.Request{Target: "system", Params: map[string]string{"snapshot": strings.Repeat("b", 64)}}); err == nil {
		t.Error("a run that is not there")
	}
}
