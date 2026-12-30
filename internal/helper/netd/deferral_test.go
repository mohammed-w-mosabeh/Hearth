package netd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// fakeHost is a system with apt's timers and snapd.
type fakeHost struct {
	mu     sync.Mutex
	timers map[string]bool // name → running
	snap   string
	noSnap bool
	fail   string // the operation that fails
	log    []string
}

func newHost() *fakeHost {
	return &fakeHost{timers: map[string]bool{"apt-daily.timer": true, "apt-daily-upgrade.timer": true}}
}

func (h *fakeHost) op(name string) error {
	h.log = append(h.log, name)
	if h.fail == name {
		return errors.New("no")
	}
	return nil
}

func (h *fakeHost) ActiveTimers(_ context.Context, names []string) ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, n := range names {
		if h.timers[n] {
			out = append(out, n)
		}
	}
	return out, nil
}

func (h *fakeHost) StopTimer(_ context.Context, n string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.op("stop " + n); err != nil {
		return err
	}
	h.timers[n] = false
	return nil
}

func (h *fakeHost) StartTimer(_ context.Context, n string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.op("start " + n); err != nil {
		return err
	}
	h.timers[n] = true
	return nil
}

func (h *fakeHost) SnapMetered(context.Context) (string, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snap, !h.noSnap, nil
}

func (h *fakeHost) SetSnapMetered(_ context.Context, v string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.op("snap " + v); err != nil {
		return err
	}
	h.snap = v
	return nil
}

func (h *fakeHost) running() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, on := range h.timers {
		if on {
			n++
		}
	}
	return n
}

func (h *fakeHost) snapIs(v string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snap == v
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestHolderPutsBackWhatItChanged(t *testing.T) {
	for _, c := range []struct {
		name      string
		prepare   func(h *fakeHost)
		apt, snap string // states while held
		timers    int    // running after the release
		snapAfter string
		untouched bool
	}{
		{"usual", func(*fakeHost) {}, proto.DeferHeld, proto.DeferHeld, 2, "", false},
		{"one timer off", func(h *fakeHost) { h.timers["apt-daily-upgrade.timer"] = false }, proto.DeferHeld, proto.DeferHeld, 1, "", false},
		{"no snapd", func(h *fakeHost) { h.noSnap = true }, proto.DeferHeld, proto.DeferNone, 2, "", false},
		{"nothing there", func(h *fakeHost) { h.noSnap, h.timers = true, map[string]bool{} }, proto.DeferNone, proto.DeferNone, 0, "", true},
		{"snap held by the user", func(h *fakeHost) { h.snap = "hold" }, proto.DeferHeld, proto.DeferHeld, 2, "hold", false},
		{"snap allowed by the user", func(h *fakeHost) { h.snap = "allow" }, proto.DeferHeld, proto.DeferHeld, 2, "allow", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := newHost()
			c.prepare(fake)
			var log []string
			h := &Holder{Host: fake, Path: filepath.Join(t.TempDir(), "hold.json"), Audit: func(cmd string, args map[string]string, ok bool) error {
				log = append(log, fmt.Sprint(cmd, args, ok))
				return nil
			}}
			h.init()
			for range 2 { // holding twice changes nothing
				if err := h.apply(t.Context(), true); err != nil {
					t.Fatal(err)
				}
			}
			if fake.running() != 0 || h.State(proto.SourceApt) != c.apt || h.State(proto.SourceSnap) != c.snap {
				t.Errorf("held: %d timers, apt %s, snap %s", fake.running(), h.State(proto.SourceApt), h.State(proto.SourceSnap))
			}
			if c.untouched && len(fake.log) != 0 {
				t.Errorf("changed %v", fake.log)
			}
			if err := h.apply(t.Context(), false); err != nil {
				t.Fatal(err)
			}
			if fake.running() != c.timers || !fake.snapIs(c.snapAfter) || exists(h.Path) {
				t.Errorf("released: %d timers, snap %q, file %v", fake.running(), fake.snap, exists(h.Path))
			}
			if len(log) != len(fake.log) {
				t.Errorf("audited %v\nchanged %v", log, fake.log)
			}
		})
	}
}

// Killed at any point, the next netd puts everything back.
func TestHolderAfterAKill(t *testing.T) {
	for _, op := range []string{"stop apt-daily.timer", "stop apt-daily-upgrade.timer", "snap hold"} {
		fake := newHost()
		path := filepath.Join(t.TempDir(), "hold.json")
		fake.fail = op
		h := &Holder{Host: fake, Path: path}
		h.init()
		if h.apply(t.Context(), true) == nil {
			t.Fatal("no error")
		}
		fake.fail = ""
		next := &Holder{Host: fake, Path: path}
		next.init()
		if err := next.apply(t.Context(), false); err != nil || fake.running() != 2 || !fake.snapIs("") || exists(path) {
			t.Errorf("%s: %v, %d timers, snap %q", op, err, fake.running(), fake.snap)
		}
	}
}

func TestHolderDamagedFile(t *testing.T) {
	fake := newHost()
	fake.timers["apt-daily.timer"] = false
	fake.snap = "hold"
	path := filepath.Join(t.TempDir(), "hold.json")
	if err := os.WriteFile(path, []byte(`{"timers":["ssh.serv`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &Holder{Host: fake, Path: path}
	h.init()
	if err := h.apply(t.Context(), false); err != nil || fake.running() != 2 || !fake.snapIs("") {
		t.Errorf("%v %v", err, fake.log)
	}
	// Names that are not apt's timers are never started.
	if err := os.WriteFile(path, []byte(`{"timers":["ssh.service"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fake.log = nil
	if err := h.apply(t.Context(), false); err != nil || len(fake.log) != 0 {
		t.Errorf("%v %v", err, fake.log)
	}
}

func TestHolderKeepsTheUsersNewSnapChoice(t *testing.T) {
	fake := newHost()
	h := &Holder{Host: fake, Path: filepath.Join(t.TempDir(), "hold.json")}
	h.init()
	if err := h.apply(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	fake.snap = "allow"
	if err := h.apply(t.Context(), false); err != nil || !fake.snapIs("allow") || exists(h.Path) {
		t.Errorf("%v %q", err, fake.snap)
	}
}

func TestHolderTriesAgainAndReleasesAtTheEnd(t *testing.T) {
	fake := newHost()
	fake.fail = "snap hold"
	h := &Holder{Host: fake, Path: filepath.Join(t.TempDir(), "hold.json"), Retry: 5 * time.Millisecond}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	h.Set(true)
	waitFor(t, "the failure", func() bool { return h.State(proto.SourceSnap) == proto.DeferFailed })
	fake.mu.Lock()
	fake.fail = ""
	fake.mu.Unlock()
	waitFor(t, "the next try", func() bool { return h.State(proto.SourceSnap) == proto.DeferHeld })
	cancel()
	<-done
	if fake.running() != 2 || !fake.snapIs("") {
		t.Errorf("left behind: %d timers, snap %q", fake.running(), fake.snap)
	}
}

func hold(rules ...proto.Rule) proto.Profile {
	return proto.Profile{Name: "Travel", DefaultAction: proto.ActionAllow, FailMode: proto.FailOpen, Rules: rules, DeferUpdates: true}
}

func sources(states ...string) []proto.DeferSource {
	names := []string{proto.SourceApt, proto.SourceSnap, proto.SourceSoftware, proto.SourceDocker}
	out := []proto.DeferSource{}
	for i, s := range states {
		out = append(out, proto.DeferSource{Source: names[i], State: s})
	}
	return out
}

func TestDaemonDefersOnlyOnMeteredNetworks(t *testing.T) {
	dir := t.TempDir()
	const apt, docker = "system.slice/apt-daily.service", "system.slice/docker.service"
	if err := os.MkdirAll(filepath.Join(dir, "cgroup", docker), 0o750); err != nil {
		t.Fatal(err)
	}
	fake := newHost()
	r := newRigWith(t, home, dir, func(d *Daemon) { d.Holder = &Holder{Host: fake, Path: filepath.Join(dir, "hold.json")} })
	defer r.stop()
	ctx := t.Context()
	held := func(want []proto.DeferSource) func(any) bool {
		return func(v any) bool {
			ev, ok := v.(proto.DeferChanged)
			return ok && ev.Active && ev.NMUUID == hotspot.UUID && reflect.DeepEqual(ev.Sources, want)
		}
	}
	if _, err := r.d.SetProfile(ctx, hotspot.UUID, hold(), noPlan); err != nil {
		t.Fatal(err)
	}
	if fake.running() != 2 {
		t.Fatal("held at home")
	}

	r.nm.switchTo(t, hotspot)
	r.waitEvent(t, "DeferChanged", held(sources("held", "held", "held", "held")))
	if fake.running() != 0 || !fake.snapIs("hold") {
		t.Errorf("%d timers run, snap %q", fake.running(), fake.snap)
	}
	if r.verdictOfScope(t, apt) != Drop || r.verdictOfScope(t, docker) != Drop || r.verdictOfScope(t, ffScope) != Accept {
		t.Error("wrong verdicts while held")
	}

	// Docker may be let through for this session.
	if _, err := r.d.SetOnce(ctx, hotspot.UUID, "unit:docker.service", proto.ActionAllow); err != nil {
		t.Fatal(err)
	}
	r.waitEvent(t, "DeferChanged", held(sources("held", "held", "held", "free")))
	if r.verdictOfScope(t, docker) != Accept {
		t.Error("docker is still blocked")
	}

	// The hotspot drops: nothing is let go until another network is there.
	r.nm.switchTo(t, NMNetwork{})
	waitFor(t, "no network", func() bool { return !r.d.Status().Network.Connected })
	time.Sleep(50 * time.Millisecond)
	if fake.running() != 0 {
		t.Error("released without a network")
	}
	r.history = nil
	r.nm.switchTo(t, home)
	r.waitEvent(t, "DeferChanged", func(v any) bool { ev, _ := v.(proto.DeferChanged); return !ev.Active && len(ev.Sources) == 0 })
	waitFor(t, "the release", func() bool { return fake.running() == 2 && fake.snapIs("") })
}

// Someone who subscribes while the table is still being built must not hear
// that a metered network holds nothing: hearthd would let everything go.
func TestSubscribeWhileTheHoldBegins(t *testing.T) {
	r := newRig(t, home, "")
	defer r.stop()
	_, err := r.d.SetProfile(t.Context(), hotspot.UUID, hold(), noPlan)
	must(t, err)
	var got []event
	r.e.mu.Lock()
	r.e.onInstall = func() {
		r.d.Stream(t.Context(), func(name string, data any) bool {
			got = append(got, event{name, data})
			return name != "DeferChanged"
		})
	}
	r.e.mu.Unlock()
	r.nm.switchTo(t, hotspot)
	r.waitEvent(t, "DeferChanged", func(v any) bool { ev, _ := v.(proto.DeferChanged); return ev.Active })
	if len(got) != 2 {
		t.Fatalf("%d events", len(got))
	}
	n, _ := got[0].data.(proto.NetworkChanged)
	if ev, _ := got[1].data.(proto.DeferChanged); !n.Network.Metered || !ev.Active {
		t.Errorf("metered %v, active %v", n.Network.Metered, ev.Active)
	}
}

func TestDaemonStopsDeferring(t *testing.T) {
	for name, f := range map[string]func(t *testing.T, r *rig){
		"pause": func(t *testing.T, r *rig) { _, err := r.d.SetPaused(t.Context(), true); must(t, err) },
		"profile off": func(t *testing.T, r *rig) {
			_, err := r.d.SetProfile(t.Context(), hotspot.UUID, noProfile, noPlan)
			must(t, err)
		},
		"stop": func(_ *testing.T, r *rig) { r.stop() },
	} {
		t.Run(name, func(t *testing.T) {
			dir, fake := t.TempDir(), newHost()
			r := newRigWith(t, hotspot, dir, func(d *Daemon) { d.Holder = &Holder{Host: fake, Path: filepath.Join(dir, "hold.json")} })
			defer r.stop()
			_, err := r.d.SetProfile(t.Context(), hotspot.UUID, hold(proto.Rule{Key: "unit:docker.service", Action: proto.ActionAllow}), noPlan)
			must(t, err)
			waitFor(t, "the hold", func() bool { return fake.running() == 0 && fake.snapIs("hold") })
			f(t, r)
			waitFor(t, "the release", func() bool { return fake.running() == 2 && fake.snapIs("") })
		})
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// An app the deferral blocks is not told as an app without a rule.
func TestDeferredAppIsNoUnknownApp(t *testing.T) {
	p := hold()
	p.DefaultAction = proto.ActionBlock
	c := compilePolicy(p)
	for _, keys := range deferKeys {
		for _, k := range keys {
			if r, own := c.rule(k); !own || r.Action != proto.ActionBlock {
				t.Errorf("%s: %+v %v", k, r, own)
			}
		}
	}
	if _, own := c.rule("desktop:firefox"); own {
		t.Error("firefox has a rule")
	}
	p.DeferUpdates = false
	if len(compilePolicy(p).rules) != 0 {
		t.Error("rules without deferral")
	}
}

// snapdServer speaks snapd's REST API over a socket.
func snapdServer(t *testing.T, conf map[string]any, status string) string {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "s")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", sock)
	must(t, err)
	polls := 0
	reply := func(w http.ResponseWriter, code int, v map[string]any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v2/snaps/system/conf", func(w http.ResponseWriter, _ *http.Request) {
		if v, ok := conf["refresh.metered"]; ok {
			reply(w, 200, map[string]any{"type": "sync", "result": map[string]any{"refresh.metered": v}})
			return
		}
		reply(w, 400, map[string]any{"type": "error", "result": map[string]any{"message": "no such option", "kind": "option-not-found"}})
	})
	mux.HandleFunc("PUT /v2/snaps/system/conf", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var in map[string]any
		if json.Unmarshal(b, &in) != nil {
			reply(w, 400, map[string]any{"result": map[string]any{"message": "bad"}})
			return
		}
		if v := in["refresh.metered"]; v == nil {
			delete(conf, "refresh.metered")
		} else {
			conf["refresh.metered"] = v
		}
		reply(w, 202, map[string]any{"type": "async", "change": "42"})
	})
	mux.HandleFunc("GET /v2/changes/42", func(w http.ResponseWriter, _ *http.Request) {
		polls++
		reply(w, 200, map[string]any{"result": map[string]any{"ready": polls > 1, "status": status}})
	})
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}}
	srv.Start()
	t.Cleanup(srv.Close)
	return sock
}

func TestSnapd(t *testing.T) {
	conf := map[string]any{}
	h := &SystemHost{Snapd: snapdServer(t, conf, "Done")}
	if v, ok, err := h.SnapMetered(t.Context()); v != "" || !ok || err != nil {
		t.Fatal(v, ok, err)
	}
	must(t, h.SetSnapMetered(t.Context(), snapHold))
	if v, _, err := h.SnapMetered(t.Context()); v != snapHold || err != nil {
		t.Fatal(v, err)
	}
	must(t, h.SetSnapMetered(t.Context(), ""))
	if len(conf) != 0 {
		t.Error(conf)
	}
	if err := (&SystemHost{Snapd: snapdServer(t, conf, "Error")}).SetSnapMetered(t.Context(), snapHold); err == nil {
		t.Error("a failed change passed")
	}
	if _, ok, err := (&SystemHost{Snapd: "/nonexistent/s"}).SnapMetered(t.Context()); ok || err != nil {
		t.Error("snapd without a socket:", ok, err)
	}
}

// systemdBus answers the three systemd calls.
type systemdBus struct {
	dbusx.Bus
	calls  []string
	closed bool
}

func (b *systemdBus) Call(_ context.Context, dest string, _ dbus.ObjectPath, method string, out []any, args ...any) error {
	if b.closed {
		return dbus.ErrClosed
	}
	b.calls = append(b.calls, fmt.Sprint(method, args))
	if dest != systemdDest {
		return errors.New("wrong name")
	}
	if u, ok := out[0].(*[]unitStatus); ok {
		*u = []unitStatus{{Name: "apt-daily.timer", Active: "active"}, {Name: "apt-daily-upgrade.timer", Active: "inactive"}, {Name: "ssh.service", Active: "active"}}
	}
	return nil
}

func TestSystemdTimers(t *testing.T) {
	first, second := &systemdBus{closed: true}, &systemdBus{}
	buses := []dbusx.Bus{first, second}
	h := &SystemHost{Dial: func(context.Context) (dbusx.Bus, error) { b := buses[0]; buses = buses[1:]; return b, nil }}
	got, err := h.ActiveTimers(t.Context(), aptTimers) // the first bus was restarted
	if err != nil || !slices.Equal(got, []string{"apt-daily.timer"}) {
		t.Fatal(got, err)
	}
	must(t, h.StopTimer(t.Context(), "apt-daily.timer"))
	must(t, h.StartTimer(t.Context(), "apt-daily.timer"))
	if h.StopTimer(t.Context(), "ssh.service") == nil {
		t.Error("stopped ssh")
	}
	want := []string{"org.freedesktop.systemd1.Manager.StopUnit[apt-daily.timer fail]", "org.freedesktop.systemd1.Manager.StartUnit[apt-daily.timer fail]"}
	if !slices.Equal(second.calls[1:], want) {
		t.Error(second.calls)
	}
}

// A watched network is counted and its profile applies, but nobody is told
// that data is scarce there: updates are not held.
func TestDaemonWatchesWithoutMetering(t *testing.T) {
	dir := t.TempDir()
	fake := newHost()
	r := newRigWith(t, home, dir, func(d *Daemon) { d.Holder = &Holder{Host: fake, Path: filepath.Join(dir, "hold.json")} })
	defer r.stop()
	ctx := t.Context()
	p := strictProfile()
	p.DeferUpdates = true
	if _, err := r.d.SetProfile(ctx, home.UUID, p, proto.Plan{StartDay: 1}); err != nil {
		t.Fatal(err)
	}
	set := func(policy, state string, metered bool) proto.SetNetworkPolicyResult {
		t.Helper()
		res, err := r.d.SetPolicy(ctx, home.UUID, policy)
		must(t, err)
		if st := r.d.Status(); st.State != state || st.Network.Metered != metered || st.TablePresent != (state == proto.StateMetering) {
			t.Fatalf("%s: %+v", policy, st)
		}
		return res
	}
	if res := set(proto.PolicyWatch, proto.StateMetering, false); !res.Current.Active || r.nm.metered[home.UUID] != "unknown" {
		t.Fatalf("watch: %+v, NetworkManager told %q", res, r.nm.metered[home.UUID])
	}
	if v := r.verdictOfScope(t, "user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-firefox-4211.scope"); !v.Block {
		t.Errorf("the profile does not apply: %+v", v)
	}
	holding := func() bool {
		r.d.mu.Lock()
		defer r.d.mu.Unlock()
		return r.d.holding
	}
	if holding() || fake.running() != 2 {
		t.Error("updates are held on a network that is not metered")
	}
	// The same session goes on when the network becomes metered, and now
	// updates wait; watching it again lets them go.
	before := r.d.Status().SessionStartedAt
	set(proto.PolicyAlways, proto.StateMetering, true)
	if !holding() || r.d.Status().SessionStartedAt != before {
		t.Error("always: updates are not held, or a new session began")
	}
	set(proto.PolicyWatch, proto.StateMetering, false)
	if holding() {
		t.Error("still held")
	}
	if _, err := r.d.SetPaused(ctx, true); err != nil || r.d.Status().State != proto.StatePaused {
		t.Errorf("pause: %v %+v", err, r.d.Status())
	}
	if _, err := r.d.SetPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	set(proto.PolicyNever, proto.StateUnmetered, false)
}
