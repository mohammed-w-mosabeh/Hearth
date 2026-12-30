package hissa

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

const started = "2026-12-21T08:00:00Z"

type told struct{ summary, body, severity string }

// eventRig is a service on a metered network with a profile, its notifier
// running and its notices in the channel.
func eventRig(t *testing.T) (*Service, *fakeNetd, Profile, int64, chan told) {
	t.Helper()
	s, nd, p, id, got, start := stoppedRig(t)
	start()
	return s, nd, p, id, got
}

// stoppedRig is eventRig before its notifier runs.
func stoppedRig(t *testing.T) (*Service, *fakeNetd, Profile, int64, chan told, func()) {
	t.Helper()
	nd := &fakeNetd{}
	s, _ := newService(t, nd)
	got := make(chan told, 32)
	s.Notify = func(_ context.Context, summary, body, severity string) error {
		got <- told{summary, body, severity}
		return nil
	}
	s.BlockedWait = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	start := func() {
		done := make(chan struct{})
		go func() { defer close(done); s.notifier(ctx) }()
		t.Cleanup(func() { cancel(); <-done })
	}
	t.Cleanup(cancel)
	id, err := s.Store.SaveNetwork(ctx, proto.Network{Connected: true, NMUUID: uuid, Name: "Phone", Kind: "wifi"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := profileByName(t, s.Store, "Hotspot strict")
	if err := s.Store.SetNetworkProfile(ctx, id, p.ID); err != nil {
		t.Fatal(err)
	}
	emit(t, s, "NetworkChanged", proto.NetworkChanged{State: proto.StateMetering, Network: proto.Network{Connected: true, NMUUID: uuid,
		Name: "Phone", Kind: "wifi", Metered: true, Since: started}})
	return s, nd, p, id, got, start
}

func emit(t *testing.T, s *Service, name string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	s.handle(name, b)
}

func next(t *testing.T, ch chan told) told {
	t.Helper()
	select {
	case n := <-ch:
		return n
	case <-time.After(5 * time.Second):
		t.Fatal("no notification")
		return told{}
	}
}

func quiet(t *testing.T, ch chan told) {
	t.Helper()
	select {
	case n := <-ch:
		t.Fatalf("told again: %+v", n)
	case <-time.After(150 * time.Millisecond):
	}
}

func n64(v int64) *int64 { return &v }

func TestCapEventsNotifyOnce(t *testing.T) {
	s, _, p, _, got := eventRig(t)
	ctx := context.Background()
	if err := s.Store.SetRule(ctx, p.ID, RuleUpdate{Key: "docker:pihole", Action: proto.ActionAllow, SessionMB: n64(50)}); err != nil {
		t.Fatal(err)
	}
	ev := proto.CapEvent{NMUUID: uuid, Key: "docker:0123456789ab", Name: "0123456789ab", Period: proto.PeriodSession, Since: started,
		Level: proto.LevelNear, Used: 41e6, CapMB: 50}
	emit(t, s, "CapEvent", ev)
	if n := next(t, got); n.severity != "info" || n.summary != "pihole is near its session cap" || !strings.Contains(n.body, "41 MB of 50 MB used on Phone") {
		t.Fatalf("near: %+v", n)
	}
	ev.Level, ev.Used = proto.LevelReached, 51e6
	emit(t, s, "CapEvent", ev)
	if n := next(t, got); n.severity != "warning" || !strings.Contains(n.body, "blocked until you reconnect") {
		t.Fatalf("reached: %+v", n)
	}
	// The same again, and the flush that shows the app capped: said already.
	emit(t, s, "CapEvent", ev)
	f := proto.CountersFlush{NMUUID: uuid, SessionStartedAt: started, At: "2026-12-21T09:00:00Z", Reason: "minute", CycleStart: "2026-12-01",
		Apps: []proto.AppCounters{{Key: "docker:0123456789ab", Kind: "docker", Name: "0123456789ab", In: 51e6, Action: "allow", Capped: "session"}}}
	emit(t, s, "CountersFlush", f)
	quiet(t, got)
	es, err := s.Store.Events(ctx, 10)
	if err != nil || len(es) != 3 {
		t.Fatalf("events %+v %v", es, err)
	}
	if e := es[0]; e.Type != EventCapReached || e.Key != "docker:pihole" || e.Name != "pihole" || e.Network != "Phone" ||
		e.Detail != (EventDetail{Period: "session", Used: 51e6, CapMB: 50}) || es[2].Type != EventNetworkSwitch {
		t.Fatalf("events %+v", es)
	}
	// The next session is a new period.
	ev.Since = "2026-12-21T12:00:00Z"
	emit(t, s, "CapEvent", ev)
	next(t, got)
}

// hearthd was not running when a cap was reached: the next flush says so.
func TestFlushReconcilesCaps(t *testing.T) {
	s, _, p, net, got := eventRig(t)
	ctx := context.Background()
	if err := s.Store.SetRule(ctx, p.ID, RuleUpdate{Key: "desktop:steam", Action: proto.ActionAllow, DayMB: n64(100)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.SetPlan(ctx, net, 1000, 5); err != nil {
		t.Fatal(err)
	}
	f := proto.CountersFlush{NMUUID: uuid, SessionStartedAt: started, At: time.Now().UTC().Format(time.RFC3339), Reason: "minute",
		Cycle: 850e6, CycleStart: "2026-12-05",
		Apps: []proto.AppCounters{{Key: "desktop:steam", Kind: "desktop", Name: "Steam", In: 30e6, Action: "allow", Day: 101e6, Cycle: 400e6, Capped: "day"}}}
	emit(t, s, "CountersFlush", f)
	a, b := next(t, got), next(t, got)
	if a.summary != "The data plan is nearly used up" || a.severity != "warning" || b.summary != "Steam reached its daily cap" ||
		!strings.Contains(b.body, "101 MB of 100 MB") || !strings.Contains(b.body, "until midnight") {
		t.Fatalf("told %+v %+v", a, b)
	}
	f.Cycle = 1001e6
	emit(t, s, "CountersFlush", f)
	if n := next(t, got); n.severity != "critical" || !strings.Contains(n.body, "does not block for it") {
		t.Fatalf("plan: %+v", n)
	}
	emit(t, s, "CountersFlush", f)
	quiet(t, got)
	st, apps := s.Status(ctx), s.Apps(ctx)
	if st.Cycle != 1001e6 || st.CycleStart != "2026-12-05" || len(apps) != 1 || apps[0].Capped != "day" || apps[0].Day != 101e6 || apps[0].Cycle != 400e6 {
		t.Fatalf("status %+v apps %+v", st, apps)
	}
}

func TestBlockedAppsAreToldTogether(t *testing.T) {
	// All of them wait before the notifier runs, so a slow machine does not
	// split them.
	s, _, _, _, got, start := stoppedRig(t)
	for _, n := range []string{"Slack", "Steam", "Zoom", "Telegram", "Dropbox", "Spotify", "Discord", "Slack"} {
		emit(t, s, "AppBlocked", proto.AppBlocked{NMUUID: uuid, SessionStartedAt: started, Key: "desktop:" + strings.ToLower(n), Kind: "desktop", Name: n})
	}
	start()
	if n := next(t, got); n.summary != "7 apps were blocked on Phone" || !strings.HasPrefix(n.body, "Slack, Steam, Zoom, Telegram, Dropbox and 2 more.") {
		t.Fatalf("told %+v", n)
	}
	quiet(t, got)
}

func TestSparkCountsMinutes(t *testing.T) {
	s, _, _, _, _ := eventRig(t)
	flush := func(reason string, in int64) {
		emit(t, s, "CountersFlush", proto.CountersFlush{NMUUID: uuid, SessionStartedAt: started, At: "2026-12-21T09:00:00Z", Reason: reason,
			Apps: []proto.AppCounters{{Key: "desktop:a", Kind: "desktop", Name: "A", In: in, Action: "allow"}}})
	}
	flush("minute", 100)
	flush("rule", 130) // a changed rule, between two minutes
	flush("minute", 200)
	if a := s.Apps(context.Background()); len(a) != 1 || !slices.Equal(a[0].Spark, []int64{100, 100}) {
		t.Fatalf("spark %+v", a)
	}
}

func TestLimitsAPI(t *testing.T) {
	s, nd, p, net, _ := eventRig(t)
	mux := http.NewServeMux()
	s.Register(mux)
	do := func(want int, method, path, body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1/hissa"+path, strings.NewReader(body)))
		if rec.Code != want {
			t.Fatalf("%s %s %s: %d %s", method, path, body, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	rules := "/profiles/" + itoa(p.ID) + "/rules"
	do(400, "PUT", rules, `{"key":"desktop:a","action":"throttle"}`)
	for _, bad := range []string{`"rate_kb":7`, `"rate_kb":0`, `"rate_kb":1000001`, `"session_mb":-1`, `"cycle_mb":10000001`, `"day_mb":1.5`} {
		do(400, "PUT", rules, `{"key":"desktop:a","action":"allow",`+bad+`}`)
	}
	sent := func() proto.Rule {
		t.Helper()
		got, _ := nd.lastProfile()
		if len(got.Profile.Rules) != 1 {
			t.Fatalf("sent %+v", got)
		}
		return got.Profile.Rules[0]
	}
	do(200, "PUT", rules, `{"key":"desktop:a","action":"throttle","rate_kb":200,"session_mb":50,"day_mb":100}`)
	if r := sent(); r != (proto.Rule{Key: "desktop:a", Action: "throttle", RateKB: 200, SessionMB: 50, DayMB: 100}) {
		t.Fatalf("sent %+v", r)
	}
	// Another action keeps the numbers; netd gets a rate for a throttle only.
	do(200, "PUT", rules, `{"key":"desktop:a","action":"allow","session_mb":0}`)
	if r := sent(); r != (proto.Rule{Key: "desktop:a", Action: "allow", DayMB: 100}) {
		t.Fatalf("sent %+v", r)
	}
	if b := do(200, "PUT", rules, `{"key":"desktop:a","action":"throttle"}`); !strings.Contains(b, `"rate_kb":200`) {
		t.Fatalf("rate forgotten: %s", b)
	}

	path := "/networks/" + itoa(net)
	for _, bad := range []string{`{"cycle_cap_mb":-1}`, `{"cycle_start_day":0}`, `{"cycle_start_day":32}`} {
		do(400, "PUT", path, bad)
	}
	if b := do(200, "PUT", path, `{"cycle_cap_mb":20000,"cycle_start_day":31}`); !strings.Contains(b, `"applied":true`) || !strings.Contains(b, `"cycle_cap_mb":20000`) {
		t.Fatalf("plan: %s", b)
	}
	if got, _ := nd.lastProfile(); got.Plan != (proto.Plan{StartDay: 31, CapMB: 20000}) || got.Profile.Name != "Hotspot strict" {
		t.Fatalf("sent %+v", got)
	}
	// A plan stays with its network when the profile goes.
	do(200, "PUT", path, `{"profile_id":0}`)
	if got, _ := nd.lastProfile(); got.Plan != (proto.Plan{StartDay: 31, CapMB: 20000}) || got.Profile.Name != "" {
		t.Fatalf("sent %+v", got)
	}

	do(409, "POST", "/once", `{"key":"desktop:a","action":"allow"}`) // no session yet
	emit(t, s, "CountersFlush", proto.CountersFlush{NMUUID: uuid, SessionStartedAt: started, At: started, Reason: "subscribe"})
	do(400, "POST", "/once", `{"key":"desktop:a","action":"throttle"}`)
	do(409, "POST", "/once", `{"key":"docker:gone","action":"allow"}`)
	do(200, "POST", "/once", `{"key":"docker:pihole","action":"allow"}`)
	if len(nd.rules) != 1 || nd.rules[0] != (proto.SetRuleArgs{NMUUID: uuid, Key: "docker:0123456789ab", Action: "allow", Once: true}) {
		t.Fatalf("once sent %+v", nd.rules)
	}
	if b := do(200, "GET", "/events?limit=5", ""); !strings.Contains(b, `"network_switch"`) {
		t.Fatalf("events: %s", b)
	}
	for _, q := range []string{"0", "201", "x"} {
		do(400, "GET", "/events?limit="+q, "")
	}
}

func TestEventsAreBounded(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	if _, err := s.SaveNetwork(ctx, proto.Network{NMUUID: uuid, Kind: "wifi"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < ?)
		INSERT INTO hissa_events (ts, type, network_id, ident) SELECT 'x', 'cap_near', 1, 'i' || i FROM n`, MaxEvents); err != nil {
		t.Fatal(err)
	}
	if added, err := s.AddEvent(ctx, uuid, "new", Event{Type: EventCapNear}, time.Now()); !added || err != nil {
		t.Fatal(added, err)
	}
	var n, low int
	if err := s.DB.QueryRow(`SELECT COUNT(*), MIN(id) FROM hissa_events`).Scan(&n, &low); err != nil || n != MaxEvents || low != 2 {
		t.Fatalf("%d events from %d, %v", n, low, err)
	}
}
