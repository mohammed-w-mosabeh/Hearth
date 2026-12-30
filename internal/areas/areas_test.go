package areas

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func fake(answers map[string]string) *Service {
	return &Service{Log: slog.New(slog.DiscardHandler), Now: time.Now, Get: func(_ context.Context, route string, q url.Values) ([]byte, int, error) {
		if !slices.Contains(Routes, route) {
			return nil, 0, errors.New("not a route to read")
		}
		if b := q.Get("before"); b != "" {
			route += "?" + b
		}
		if a, ok := answers[route]; ok {
			return []byte(a), http.StatusOK, nil
		}
		return []byte(`{"code":"no_broker","error":"x"}`), http.StatusServiceUnavailable, nil
	}}
}

var full = map[string]string{
	"restore":           `{"points":[{"id":"b","time":5000},{"id":"a","time":1000}]}`,
	"restore/full":      `{"points":[{"id":"f","time":3000}]}`,
	"restore/attention": `{"point":"b","trouble":[{"kind":"failed","unit":"x.service"}]}`,
	"backups":           `{"backups":[{"name":"Home","last_ok":9000,"proven":8000},{"name":"Photos","last_ok":7000,"proven":0}]}`,
	"backups/attention": `{"items":[{"kind":"unproven"}]}`,
	"config/timeline":   `{"next":"c","points":[{"changes":[{"id":"1","path":"fstab","when":9000},{"id":"2","path":"hosts","when":6000}]},{"changes":[{"id":"1","path":"fstab","when":5500},{"id":"3","path":"old","when":4000}]}]}`,
	"updates":           `{"reasons":[{"name":"a","security":true},{"name":"b"}]}`,
	"flatpak/attention": `{"items":[]}`,
	"flatpak/rights":    `{"apps":[]}`,
	"samba":             `{"installed":true,"shares":[{"name":"s","guest":"no"}]}`,
	"tailnet":           `{"installed":true,"served":[{"public":true},{"public":false}]}`,
	"launcher": `{"services":[{"id":1,"name":"NAS","url":"http://10.0.0.2/?token=hunter2hunter2"},{"id":2,"name":"Blog"},{"id":3,"name":"Off","paused":true}],
		"status":{"1":{"state":"up"},"2":{"state":"down","reason":"refused"},"3":{"state":"down"}}}`,
	"mcp":         `{"on":true,"paused":false,"command":"/usr/bin/hearth","clients":[{"id":"c1","name":"Desk","kind":"claude","groups":["system"],"goes":"leaves","expires":10,"file":"/home/u/.config/hearth/mcp/c1.token"}]}`,
	"mcp/calls":   `{"more":true,"calls":[{"id":9,"time":9000},{"id":8,"time":8000}]}`,
	"mcp/calls?8": `{"more":false,"calls":[{"id":7,"time":5000},{"id":6,"time":1000}]}`,
}

func TestRecovery(t *testing.T) {
	r := fake(full).Recovery(context.Background())
	if r.Light != 5000 || r.Full != 3000 || r.Backups != 2 || r.Stored != 9000 || r.Proven != 8000 || r.Changed != 2 || r.More || len(r.Unknown) != 0 {
		t.Errorf("%+v", r)
	}
	// Nothing answers: that is said, and nothing is claimed.
	r = fake(nil).Recovery(context.Background())
	if r.Light+r.Full+r.Stored+r.Proven != 0 || strings.Join(r.Unknown, ",") != "restore,backups" {
		t.Errorf("%+v", r)
	}
	r = fake(map[string]string{"restore": `{"points":[]}`, "backups": `{"backups":[]}`}).Recovery(context.Background())
	if len(r.Unknown) != 0 || r.Changed != 0 {
		t.Errorf("a new machine: %+v", r)
	}
	r = fake(map[string]string{"restore": `{"points":[{"time":100}]}`, "backups": `{}`, "config/timeline": `{"next":"x","points":[{"changes":[{"path":"a","when":200}]}]}`}).Recovery(context.Background())
	if r.Changed != 1 || !r.More {
		t.Errorf("more pages: %+v", r)
	}
}

func TestLines(t *testing.T) {
	got := map[string]Line{}
	var ids []string
	for _, l := range fake(full).Lines(context.Background(), time.UnixMilli(5000)) {
		got[l.ID] = l
		ids = append(ids, l.ID)
	}
	for id, want := range map[string]Line{
		"restore": {State: "look", At: 5000}, "backups": {State: "look", N: 1, At: 8000}, "config": {State: "ok", N: 2}, "updates": {State: "look", N: 2},
		"permissions": {State: "ok"}, "shares": {State: "ok", N: 1}, "tailscale": {State: "look", N: 1}, "launcher": {State: "look", N: 1}, "ai": {State: "ok", N: 3},
	} {
		want.ID = id
		if got[id] != want {
			t.Errorf("%s: %+v, want %+v", id, got[id], want)
		}
	}
	if len(ids) != len(Names) {
		t.Errorf("%v", ids)
	}
	for _, l := range fake(nil).Lines(context.Background(), time.Now()) {
		if l.State != "unknown" {
			t.Errorf("nothing was read, yet %+v", l)
		}
	}
	for _, l := range fake(map[string]string{"samba": `{}`, "tailnet": `{}`, "mcp": `{}`, "launcher": `{}`, "restore": `{}`, "backups": `{}`}).Lines(context.Background(), time.Now()) {
		if slices.Contains([]string{"shares", "tailscale", "ai", "launcher", "restore", "backups"}, l.ID) && l.State != "none" {
			t.Errorf("%+v", l)
		}
	}
}

func TestAreas(t *testing.T) {
	mux := http.NewServeMux()
	fake(full).Register(mux)
	ask := func(path string) (int, string) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/"+path, http.NoBody))
		return w.Code, w.Body.String()
	}
	for _, n := range Names {
		if code, b := ask("areas/" + n); code != http.StatusOK || !strings.HasPrefix(b, "{") {
			t.Errorf("%s: %d %s", n, code, b)
		}
	}
	if _, b := ask("areas/launcher"); strings.Contains(b, "hunter2") || !strings.Contains(b, "10.0.0.2") || !strings.Contains(b, `"reason":"refused"`) {
		t.Errorf("a secret, or a name that is hidden from its owner: %s", b)
	}
	if _, b := ask("areas/ai"); strings.Contains(b, ".token") || !strings.Contains(b, "Desk") {
		t.Errorf("%s", b)
	}
	if _, b := ask("areas/updates"); !strings.Contains(b, "not_arriving") {
		t.Errorf("%s", b)
	}
	if code, _ := ask("areas/journal"); code != http.StatusNotFound {
		t.Errorf("another area: %d", code)
	}
	if code, b := ask("recovery"); code != http.StatusOK || !strings.Contains(b, `"proven":8000`) {
		t.Errorf("%d %s", code, b)
	}
	mux = http.NewServeMux()
	fake(nil).Register(mux)
	if code, b := ask("areas/restore"); code != http.StatusServiceUnavailable || !strings.Contains(b, "root helper is not running") {
		t.Errorf("%d %s", code, b)
	}
}
