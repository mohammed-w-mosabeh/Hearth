package hissa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

const uuid = "3f6d1c2a-8b4e-4f1a-9c3d-2e5f7a8b9c0d"

func newStore(t *testing.T) *Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hearth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &Store{DB: db.DB}
}

type fakeNetd struct {
	mu     sync.Mutex
	events [][2]string // name, JSON
	subErr error
	calls  []proto.SetNetworkPolicyArgs
	callFn func(args proto.SetNetworkPolicyArgs) (proto.SetNetworkPolicyResult, error)

	profiles []proto.SetProfileArgs
	rules    []proto.SetRuleArgs
	paused   bool
	down     bool // every other command fails
}

func (f *fakeNetd) lastProfile() (proto.SetProfileArgs, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.profiles) == 0 {
		return proto.SetProfileArgs{}, 0
	}
	return f.profiles[len(f.profiles)-1], len(f.profiles)
}

func (f *fakeNetd) Subscribe(ctx context.Context, fn func(string, json.RawMessage)) error {
	f.mu.Lock()
	evs, err := f.events, f.subErr
	f.mu.Unlock()
	if err != nil {
		return err
	}
	for _, e := range evs {
		fn(e[0], json.RawMessage(e[1]))
	}
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeNetd) Call(_ context.Context, cmd string, args, result any) error {
	f.mu.Lock()
	down := f.down
	f.mu.Unlock()
	if down && cmd != "SetNetworkPolicy" {
		return proto.Errorf(proto.CodeUnavailable, "not running")
	}
	switch cmd {
	case "SetProfile":
		f.mu.Lock()
		f.profiles = append(f.profiles, args.(proto.SetProfileArgs))
		f.mu.Unlock()
		return nil
	case "SetRule":
		f.mu.Lock()
		f.rules = append(f.rules, args.(proto.SetRuleArgs))
		f.mu.Unlock()
		*(result.(*proto.SetRuleResult)) = proto.SetRuleResult{NMUUID: uuid, Applied: true}
		return nil
	case "PauseHissa", "ResumeHissa":
		f.mu.Lock()
		f.paused = cmd == "PauseHissa"
		*(result.(*proto.PauseResult)) = proto.PauseResult{Paused: f.paused, State: proto.StatePaused}
		f.mu.Unlock()
		return nil
	}
	if cmd != "SetNetworkPolicy" {
		return proto.Errorf(proto.CodeUnknownCmd, "%s", cmd)
	}
	a := args.(proto.SetNetworkPolicyArgs)
	f.mu.Lock()
	f.calls = append(f.calls, a)
	f.mu.Unlock()
	res, err := f.callFn(a)
	if err != nil {
		return err
	}
	*(result.(*proto.SetNetworkPolicyResult)) = res
	return nil
}

type fakePub struct {
	mu  sync.Mutex
	got []Live
}

func (p *fakePub) Publish(topic string, data any) error {
	if topic != Topic {
		return errors.New("wrong topic")
	}
	p.mu.Lock()
	p.got = append(p.got, data.(Live))
	p.mu.Unlock()
	return nil
}

func (p *fakePub) last() Live {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.got) == 0 {
		return Live{}
	}
	return p.got[len(p.got)-1]
}

func usage(t *testing.T, s *Store, day, key string) Usage {
	t.Helper()
	u, _, err := s.Day(context.Background(), day)
	if err != nil {
		t.Fatal(err)
	}
	return u[key]
}

func TestApplyFlushWritesOnlyWhatChanged(t *testing.T) {
	s, ctx := newStore(t), t.Context()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	flush := func(apps ...FlushApp) error {
		_, err := s.ApplyFlush(ctx, uuid, "2026-12-21T08:00:00Z", "2026-12-21T09:00:00Z", false, apps, "2026-12-21", now)
		return err
	}
	idle := FlushApp{Key: "unit:idle.service", Kind: "unit", In: 5, Out: 1} // its name is its key
	busy := FlushApp{Key: "desktop:busy", Kind: "desktop", Name: "Busy", In: 10, Out: 1}
	if err := flush(idle, busy); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TRIGGER t1 BEFORE UPDATE ON hissa_session_apps WHEN OLD.app_id = (SELECT id FROM hissa_apps WHERE app_key = 'unit:idle.service') BEGIN SELECT RAISE(ABORT, 'written'); END`,
		`CREATE TRIGGER t2 BEFORE UPDATE ON hissa_apps WHEN OLD.app_key = 'unit:idle.service' BEGIN SELECT RAISE(ABORT, 'written'); END`,
	} {
		if _, err := s.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	busy.In, busy.Name = 30, "Busier"
	if err := flush(idle, busy); err != nil {
		t.Fatalf("an app that moved nothing was written: %v", err)
	}
	var name string
	var in, total int64
	if err := s.DB.QueryRowContext(ctx, `SELECT a.display_name, u.bytes_in, (SELECT bytes_total FROM hissa_sessions) FROM hissa_usage u JOIN hissa_apps a ON a.id = u.app_id
		WHERE a.app_key = 'desktop:busy'`).Scan(&name, &in, &total); err != nil || name != "Busier" || in != 30 || total != 37 {
		t.Errorf("%q in %d total %d %v", name, in, total, err)
	}
	busy.Name = "Busiest" // only the name
	if err := flush(idle, busy); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT display_name FROM hissa_apps WHERE app_key = 'desktop:busy'`).Scan(&name); err != nil || name != "Busiest" {
		t.Errorf("%q %v", name, err)
	}
}

func BenchmarkApplyFlush(b *testing.B) {
	db, err := store.Open(context.Background(), filepath.Join(b.TempDir(), "hearth.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	s, now := &Store{DB: db.DB}, time.Now()
	apps := make([]FlushApp, 60)
	for i := range apps {
		apps[i] = FlushApp{Key: fmt.Sprintf("unit:u%d.service", i), Kind: "unit", In: 1}
	}
	for b.Loop() {
		apps[0].In++
		if _, err := s.ApplyFlush(b.Context(), uuid, "2026-12-21T08:00:00Z", "2026-12-21T09:00:00Z", false, apps, "2026-12-21", now); err != nil {
			b.Fatal(err)
		}
	}
}

func TestApplyFlushAddsOnlyDifferences(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	now := time.Now()
	app := func(in, out int64) []FlushApp {
		return []FlushApp{{Key: "desktop:firefox", Kind: "desktop", Name: "Firefox", In: in, Out: out}}
	}
	const day = "2026-12-21"
	for i, step := range []struct {
		in, out int64
		want    Usage
	}{
		{1000, 100, Usage{1000, 100}},
		{1000, 100, Usage{1000, 100}}, // the same flush again: nothing added
		{3000, 200, Usage{3000, 200}},
		{500, 50, Usage{3500, 250}}, // netd lost its totals: counted from zero
	} {
		if _, err := s.ApplyFlush(ctx, uuid, "2026-12-21T08:00:00Z", "2026-12-21T09:00:00Z", false, app(step.in, step.out), day, now); err != nil {
			t.Fatal(err)
		}
		if got := usage(t, s, day, "desktop:firefox"); got != step.want {
			t.Fatalf("step %d: %+v, want %+v", i, got, step.want)
		}
	}
	if _, err := s.ApplyFlush(ctx, uuid, "2026-12-21T08:00:00Z", "2026-12-21T09:30:00Z", true, app(600, 60), day, now); err != nil {
		t.Fatal(err)
	}
	var ended string
	var total int64
	if err := s.DB.QueryRow(`SELECT ended_at, bytes_total FROM hissa_sessions`).Scan(&ended, &total); err != nil {
		t.Fatal(err)
	}
	if ended != "2026-12-21T09:30:00Z" || total != 660 {
		t.Fatalf("session ended %q total %d", ended, total)
	}
	if u, _ := s.NetworkDay(ctx, uuid, day); u != (Usage{3600, 260}) {
		t.Fatalf("network day %+v", u)
	}
}

func flushJSON(t *testing.T, f proto.CountersFlush) string {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newService(t *testing.T, nd *fakeNetd) (*Service, *fakePub) {
	t.Helper()
	pub := &fakePub{}
	s := &Service{Netd: nd, Store: newStore(t), Pub: pub, MinBackoff: 10 * time.Millisecond, MaxBackoff: 20 * time.Millisecond,
		Containers: func(context.Context) (map[string]string, error) {
			return map[string]string{"0123456789ab": "pihole"}, nil
		}}
	return s, pub
}

func TestServiceFollowsNetd(t *testing.T) {
	hotspot := proto.Network{Connected: true, NMUUID: uuid, Name: "Phone", SSID: "Phone", Kind: "wifi",
		Interface: "wlp2s0", NMMetered: "guess-yes", Policy: "auto", Metered: true, Since: "2026-12-21T08:00:00Z"}
	nc, _ := json.Marshal(proto.NetworkChanged{Network: hotspot, State: proto.StateMetering})
	at := time.Now().UTC().Format(time.RFC3339)
	f := proto.CountersFlush{NMUUID: uuid, SessionStartedAt: "2026-12-21T08:00:00Z", At: at, Reason: "minute",
		Apps: []proto.AppCounters{
			{Key: "desktop:firefox", Kind: "desktop", Name: "Firefox", In: 9000, Out: 1000, Scopes: 1},
			{Key: "docker:0123456789ab", Kind: "docker", Name: "0123456789ab", In: 50, Out: 5, Scopes: 1},
			{Key: "unknown", Kind: "unknown", Name: "Unknown", In: 7, Out: 3},
		}}
	nd := &fakeNetd{events: [][2]string{{"NetworkChanged", string(nc)}, {"CountersFlush", flushJSON(t, f)}}}
	s, pub := newService(t, nd)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	defer func() { cancel(); <-done }()

	deadline := time.Now().Add(5 * time.Second)
	for len(pub.last().Apps) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	live := pub.last()
	if !live.Status.Available || live.Status.State != proto.StateMetering || live.Status.Session != (Usage{9057, 1008}) {
		t.Fatalf("status %+v", live.Status)
	}
	if live.Status.Today != (Usage{9057, 1008}) {
		t.Fatalf("today %+v", live.Status.Today)
	}
	keys := map[string]App{}
	for _, a := range live.Apps {
		keys[a.Key] = a
	}
	if a := keys["docker:pihole"]; a.Name != "pihole" || a.Session.In != 50 {
		t.Fatalf("docker not named: %+v", live.Apps)
	}
	if a := keys["desktop:firefox"]; len(a.Spark) != 1 || a.Spark[0] != 10000 || live.Apps[0].Key != "desktop:firefox" {
		t.Fatalf("firefox row %+v", a)
	}
	ns, err := s.Store.Networks(context.Background())
	if err != nil || len(ns) != 1 || ns[0].Name != "Phone" || ns[0].Kind != "wifi" {
		t.Fatalf("networks %+v %v", ns, err)
	}
}

func TestServiceReportsUnavailable(t *testing.T) {
	nd := &fakeNetd{subErr: proto.Errorf(proto.CodeNotPermitted, "not in group hearth")}
	s, _ := newService(t, nd)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	s.Run(ctx)
	st := s.Status(context.Background())
	if st.Available || st.Unavailable != proto.CodeNotPermitted || st.State != proto.StateUnmetered {
		t.Fatalf("status %+v", st)
	}
}

func TestAPI(t *testing.T) {
	nd := &fakeNetd{callFn: func(a proto.SetNetworkPolicyArgs) (proto.SetNetworkPolicyResult, error) {
		return proto.SetNetworkPolicyResult{NMUUID: a.NMUUID, Policy: a.Policy, NMUpdated: true}, nil
	}}
	s, _ := newService(t, nd)
	id, err := s.Store.SaveNetwork(context.Background(), proto.Network{Connected: true, NMUUID: uuid, Name: "Phone", Kind: "wifi"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	if rec := do("GET", "/api/v1/hissa/status", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"available":false`) {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/api/v1/hissa/apps", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"apps":[]`) {
		t.Fatalf("apps %d %s", rec.Code, rec.Body)
	}
	if rec := do("GET", "/api/v1/hissa/networks", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"Phone"`) {
		t.Fatalf("networks %d %s", rec.Code, rec.Body)
	}
	path := "/api/v1/hissa/networks/" + itoa(id)
	for _, bad := range []string{``, `{"metered_policy":"sometimes"}`, `{"metered_policy":"never","x":1}`, `[]`} {
		if rec := do("PUT", path, bad); rec.Code != 400 {
			t.Errorf("PUT %s: %d", bad, rec.Code)
		}
	}
	if rec := do("PUT", "/api/v1/hissa/networks/999", `{"metered_policy":"never"}`); rec.Code != 404 {
		t.Errorf("unknown network: %d", rec.Code)
	}
	if rec := do("PUT", "/api/v1/hissa/networks/x", `{"metered_policy":"never"}`); rec.Code != 400 {
		t.Errorf("bad id: %d", rec.Code)
	}
	if rec := do("PUT", path, `{"metered_policy":"always"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"metered_policy":"always"`) {
		t.Fatalf("PUT %d %s", rec.Code, rec.Body)
	}
	if len(nd.calls) != 1 || nd.calls[0].NMUUID != uuid || nd.calls[0].Policy != "always" {
		t.Fatalf("netd calls %+v", nd.calls)
	}
	// "watch" is kept in a column of its own, also when the network is seen again.
	if rec := do("PUT", path, `{"metered_policy":"watch"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"metered_policy":"watch"`) {
		t.Fatalf("PUT watch %d %s", rec.Code, rec.Body)
	}
	for _, p := range []string{proto.PolicyWatch, proto.PolicyAuto, proto.PolicyWatch} {
		if _, err := s.Store.SaveNetwork(context.Background(), proto.Network{NMUUID: uuid, Name: "Phone", Kind: "wifi", Policy: p}, time.Now()); err != nil {
			t.Fatal(err)
		}
		if n, _ := s.Store.Network(context.Background(), id); n.MeteredPolicy != p {
			t.Fatalf("saved %q, read %q", p, n.MeteredPolicy)
		}
	}
	if rec := do("PUT", path, `{"metered_policy":"always"}`); rec.Code != 200 {
		t.Fatalf("PUT %d %s", rec.Code, rec.Body)
	}
	nd.callFn = func(proto.SetNetworkPolicyArgs) (proto.SetNetworkPolicyResult, error) {
		return proto.SetNetworkPolicyResult{}, proto.Errorf(proto.CodeUnavailable, "not running")
	}
	if rec := do("PUT", path, `{"metered_policy":"never"}`); rec.Code != 503 {
		t.Fatalf("netd down: %d", rec.Code)
	}
	if n, _ := s.Store.Network(context.Background(), id); n.MeteredPolicy != "always" {
		t.Fatalf("policy saved although netd refused: %+v", n)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
