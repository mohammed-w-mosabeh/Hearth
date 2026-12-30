package hissa

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

type noAudit struct {
	mu  sync.Mutex
	got []store.AuditEntry
}

func (a *noAudit) Audit(_ context.Context, e store.AuditEntry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.got = append(a.got, e)
	return nil
}

// saylBus is a session bus with (or without) Sayl on it.
type saylBus struct {
	dbusx.Bus
	mu    sync.Mutex
	runs  bool
	calls []string
}

func (b *saylBus) Call(_ context.Context, _ string, _ dbus.ObjectPath, method string, out []any, _ ...any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if strings.HasSuffix(method, "NameHasOwner") {
		*(out[0].(*bool)) = b.runs
		return nil
	}
	b.calls = append(b.calls, method)
	return nil
}

func (b *saylBus) got() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

// deferRig is a Service with its registry; pulls are recorded.
type deferRig struct {
	t       *testing.T
	s       *Service
	nd      *fakeNetd
	mux     *http.ServeMux
	audit   *noAudit
	sayl    *saylBus
	stop    func()
	mu      sync.Mutex
	pulled  []string
	fail    error
	flatpak int
}

func newDeferRig(t *testing.T) *deferRig {
	t.Helper()
	r := &deferRig{t: t, nd: &fakeNetd{}, mux: http.NewServeMux(), audit: &noAudit{}, sayl: &saylBus{runs: true}}
	r.s, _ = newService(t, r.nd)
	reg := actions.NewRegistry(r.audit)
	for _, k := range []string{"image/pull", "stack/deploy", "stack/stop"} {
		kind, name, _ := strings.Cut(k, "/")
		reg.Register(actions.Action{Kind: kind, Name: name, Risk: actions.Safe,
			Validate: func(actions.Request) error { return nil },
			Plan: func(_ context.Context, q actions.Request) (actions.Plan, error) {
				return actions.Plan{Items: []actions.Item{{ID: q.Target, Name: q.Target}}}, nil
			},
			Run: func(_ context.Context, q actions.Request, _ actions.Plan) (actions.Result, error) {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.pulled = append(r.pulled, q.Target)
				return actions.Result{Done: 1}, r.fail
			}})
	}
	r.s.Actions = reg
	r.s.Session = func(context.Context) (dbusx.Bus, func(), error) { return r.sayl, func() {}, nil }
	r.s.Flatpak = func(context.Context) error { r.mu.Lock(); r.flatpak++; r.mu.Unlock(); return nil }
	reg.Intercept = r.s.Intercept
	r.s.Register(r.mux)
	r.mux.HandleFunc("POST /api/v1/actions/{kind}/{action}", reg.Handle)
	r.start()
	return r
}

func (r *deferRig) start() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.s.releaser(ctx); close(done) }()
	r.stop = func() { cancel(); <-done }
	r.t.Cleanup(r.stop)
}

func (r *deferRig) do(want int, method, path, body string) string {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body)))
	if rec.Code != want {
		r.t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func (r *deferRig) list() DeferredReply {
	r.t.Helper()
	var out DeferredReply
	if err := json.Unmarshal([]byte(r.do(200, "GET", "/hissa/deferred", "")), &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// rows is "source ref state" for each row, sorted.
func (r *deferRig) rows() []string {
	out := []string{}
	for _, d := range r.list().Rows {
		out = append(out, strings.Join(strings.Fields(d.Source+" "+d.Ref+" "+d.State), " "))
	}
	slices.Sort(out)
	return out
}

func (r *deferRig) wantRows(want ...string) {
	r.t.Helper()
	slices.Sort(want)
	var got []string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if got = r.rows(); slices.Equal(got, want) {
			return
		}
	}
	r.t.Fatalf("rows %q\nwant %q", got, want)
}

func (r *deferRig) event(name string, v any) {
	r.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		r.t.Fatal(err)
	}
	r.s.handle(name, b)
}

const homeUUID = "11111111-2222-4333-8444-555555555555"

func (r *deferRig) hotspot() {
	r.event("NetworkChanged", proto.NetworkChanged{Network: proto.Network{Connected: true, NMUUID: uuid, Name: "Phone", Kind: "wifi", Metered: true, Since: "2026-12-22T08:00:00Z"}, State: proto.StateMetering})
	r.event("DeferChanged", heldEvent(proto.DeferHeld))
}

func heldEvent(docker string) proto.DeferChanged {
	return proto.DeferChanged{Active: true, NMUUID: uuid, Sources: []proto.DeferSource{
		{Source: proto.SourceApt, State: proto.DeferHeld}, {Source: proto.SourceSnap, State: proto.DeferNone},
		{Source: proto.SourceSoftware, State: proto.DeferHeld}, {Source: proto.SourceDocker, State: docker}}}
}

func (r *deferRig) home() {
	r.event("NetworkChanged", proto.NetworkChanged{Network: proto.Network{Connected: true, NMUUID: homeUUID, Name: "Home", Kind: "ethernet", Since: "2026-12-22T09:00:00Z"}, State: proto.StateUnmetered})
	r.event("DeferChanged", proto.DeferChanged{Sources: []proto.DeferSource{}})
}

func (r *deferRig) pull(name string) string {
	r.t.Helper()
	return r.do(200, "POST", "/actions/image/pull", `{"target":"`+name+`"}`)
}

func TestDownloadsWaitForAnUnmeteredNetwork(t *testing.T) {
	r := newDeferRig(t)
	r.do(200, "PUT", "/hissa/deferred", `{"flatpak_after":true}`)
	if r.pull("before"); len(r.list().Rows) != 0 {
		t.Fatal("queued without a hold")
	}
	r.hotspot()
	for range 2 { // asking twice queues it once
		if got := r.pull("nginx:1"); !strings.Contains(got, `"waiting":true`) {
			t.Fatal(got)
		}
	}
	r.do(200, "POST", "/actions/stack/stop", `{"target":"web"}`)                               // no download
	r.do(http.StatusConflict, "POST", "/actions/stack/deploy", `{"target":"web","params":{}}`) // not queued, not lost
	held := []string{"apt waiting", "software waiting", "flatpak waiting", "sayl waiting", "docker image/pull nginx:1 waiting"}
	r.wantRows(held...)
	if l := r.list(); !l.Active || !l.FlatpakAfter || len(l.Sources) != 4 {
		t.Errorf("%+v", l)
	}
	if got := r.audit.got[1].Result; !strings.HasPrefix(got, "queued") {
		t.Errorf("audit says %q", got)
	}

	// Between networks nothing goes.
	r.event("NetworkChanged", proto.NetworkChanged{State: proto.StateUnmetered})
	time.Sleep(20 * time.Millisecond)
	r.wantRows(held...)

	r.home()
	r.wantRows("apt released", "software released", "flatpak released", "sayl released", "docker image/pull nginx:1 released")
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Equal(r.pulled, []string{"before", "web", "nginx:1"}) || r.flatpak != 1 {
		t.Errorf("pulled %q, flatpak %d", r.pulled, r.flatpak)
	}
	if got := r.sayl.got(); !slices.Equal(got, []string{"org.sayl.Queue.Pause", "org.sayl.Queue.Resume"}) {
		t.Errorf("sayl %q", got)
	}
	// The event follows the last row.
	seen := map[string]int{}
	for end := time.Now().Add(5 * time.Second); seen["released"] == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		es, err := r.s.Store.Events(t.Context(), 20)
		if err != nil {
			t.Fatal(err)
		}
		clear(seen)
		for _, e := range es {
			seen[e.Type]++
		}
	}
	if seen["deferred"] != 1 || seen["released"] != 1 {
		t.Errorf("events %v", seen)
	}
}

func TestDownloadNowAndCancel(t *testing.T) {
	r := newDeferRig(t)
	r.sayl.runs = false
	r.hotspot()
	r.pull("a")
	r.pull("b")
	id := func(ref string) string {
		for _, d := range r.list().Rows {
			if strings.HasSuffix(d.Ref, ref) || d.Source == ref {
				return itoa(d.ID)
			}
		}
		t.Fatal("no row", ref)
		return ""
	}
	r.do(404, "DELETE", "/hissa/deferred/"+id("apt"), "") // apt is hearth-netd's to hold
	r.do(204, "DELETE", "/hissa/deferred/"+id(" a"), "")
	r.do(409, "DELETE", "/hissa/deferred/"+id(" a"), "")
	r.do(409, "POST", "/hissa/deferred/"+id(" a")+"/run", "")

	r.nd.down = true
	r.do(503, "POST", "/hissa/deferred/"+id(" b")+"/run", "")
	r.nd.down = false
	r.do(202, "POST", "/hissa/deferred/"+id(" b")+"/run", "")
	r.wantRows("apt waiting", "software waiting", "docker image/pull a cancelled", "docker image/pull b released")
	if want := (proto.SetRuleArgs{NMUUID: uuid, Key: dockerKey, Action: proto.ActionAllow, Once: true}); len(r.nd.rules) != 1 || r.nd.rules[0] != want {
		t.Errorf("rules %+v", r.nd.rules)
	}
	// Docker is free for this session: the next pull runs at once.
	if got := r.pull("c"); strings.Contains(got, "waiting") {
		t.Error(got)
	}
}

func TestFailedDownloadStaysAndCanBeRetried(t *testing.T) {
	r := newDeferRig(t)
	r.hotspot()
	r.pull("a")
	r.fail = errors.New("no such image")
	r.home()
	r.wantRows("apt released", "software released", "sayl released", "docker image/pull a failed")
	r.mu.Lock()
	r.fail = nil
	r.mu.Unlock()
	for _, d := range r.list().Rows {
		if d.State == failed {
			if d.Error != "no such image" {
				t.Errorf("error %q", d.Error)
			}
			r.do(202, "POST", "/hissa/deferred/"+itoa(d.ID)+"/run", "")
		}
	}
	r.wantRows("apt released", "software released", "sayl released", "docker image/pull a released")
}

// A list left by a hearthd that stopped is released by the next one, and a
// download that was cut off runs again.
func TestWaitingListOutlivesHearthd(t *testing.T) {
	r := newDeferRig(t)
	r.hotspot()
	r.pull("a")
	r.pull("b")
	r.stop()
	if _, err := r.s.Store.DB.ExecContext(t.Context(), `UPDATE hissa_deferred SET state = 'running' WHERE ref LIKE '% a'`); err != nil {
		t.Fatal(err)
	}
	next := newDeferRig(t)
	next.stop()
	next.s.Store = r.s.Store
	next.start()
	next.home()
	next.wantRows("apt released", "software released", "sayl released", "docker image/pull a released", "docker image/pull b released")
}

func TestFlatpakChoiceTakenBack(t *testing.T) {
	r := newDeferRig(t)
	r.sayl.runs = false
	r.hotspot()
	r.wantRows("apt waiting", "software waiting")
	r.do(200, "PUT", "/hissa/deferred", `{"flatpak_after":true}`)
	r.wantRows("apt waiting", "software waiting", "flatpak waiting")
	r.do(200, "PUT", "/hissa/deferred", `{"flatpak_after":false}`)
	r.wantRows("apt waiting", "software waiting", "flatpak cancelled")
	r.do(400, "PUT", "/hissa/deferred", `{}`)
	r.do(400, "PUT", "/hissa/deferred", `{"x":1}`)
}
