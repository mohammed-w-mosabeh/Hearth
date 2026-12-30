package netd

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

type fakeEngine struct {
	mu        sync.Mutex
	installed *Ruleset
	apps      []uint32
	scopes    map[uint64]RuleScope
	counters  map[string]uint64
	teardowns int
	failNext  error
	verdicts  map[uint32]Verdict
	onInstall func()
}

func (e *fakeEngine) Install(rs Ruleset) error {
	e.mu.Lock()
	f := e.onInstall
	e.mu.Unlock()
	if f != nil {
		f()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failNext != nil {
		err := e.failNext
		e.failNext = nil
		return err
	}
	e.installed = &rs
	e.verdicts = map[uint32]Verdict{}
	for id, v := range rs.Verdicts {
		e.verdicts[id] = v
	}
	e.scopes = map[uint64]RuleScope{}
	for _, s := range rs.Scopes {
		e.scopes[s.CgroupID] = s
	}
	e.apps = append([]uint32{}, rs.AppIDs...)
	return nil
}

func (e *fakeEngine) AddApp(id uint32, v Verdict) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.apps = append(e.apps, id)
	e.verdicts[id] = v
	return nil
}

func (e *fakeEngine) SetVerdict(id uint32, v Verdict) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.verdicts[id] = v
	return nil
}

func (e *fakeEngine) verdict(id uint32) Verdict {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.verdicts[id]
}

func (e *fakeEngine) AddScope(s RuleScope) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.scopes[s.CgroupID] = s
	return nil
}

func (e *fakeEngine) RemoveScope(id uint64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.scopes, id)
	return nil
}

func (e *fakeEngine) Counters() (map[string]uint64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.installed == nil {
		return nil, errNoTable
	}
	out := map[string]uint64{}
	for k, v := range e.counters {
		out[k] = v
	}
	return out, nil
}

func (e *fakeEngine) Present() (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.installed != nil, nil
}

func (e *fakeEngine) Teardown() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.installed = nil
	e.teardowns++
	return nil
}

func (e *fakeEngine) set(name string, v uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.counters == nil {
		e.counters = map[string]uint64{}
	}
	e.counters[name] = v
}

func (e *fakeEngine) scopeFor(id uint64) (RuleScope, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.scopes[id]
	return s, ok
}

type fakeNM struct {
	mu      sync.Mutex
	cur     NMNetwork
	ch      chan struct{}
	metered map[string]string
}

func (n *fakeNM) Current(context.Context) (NMNetwork, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cur, nil
}

func (n *fakeNM) SetMetered(_ context.Context, uuid, v string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.metered == nil {
		n.metered = map[string]string{}
	}
	n.metered[uuid] = v
	return nil
}

func (n *fakeNM) Changes(context.Context) (<-chan struct{}, error) { return n.ch, nil }

func (n *fakeNM) switchTo(t *testing.T, net NMNetwork) {
	n.mu.Lock()
	n.cur = net
	n.mu.Unlock()
	n.ch <- struct{}{}
}

var (
	hotspot = NMNetwork{Connected: true, UUID: testUUID, Name: "Phone", Kind: "wifi", Interface: "wlp2s0", Metered: "guess-yes"}
	home    = NMNetwork{Connected: true, UUID: "11111111-2222-4333-8444-555555555555", Name: "Home", Kind: "wifi",
		Interface: "wlp2s0", Metered: "no"}
)

type rig struct {
	d       *Daemon
	e       *fakeEngine
	nm      *fakeNM
	root    string
	cancel  context.CancelFunc
	done    chan struct{}
	events  chan event
	history []event
	dir     string
}

func newRig(t *testing.T, start NMNetwork, dir string) *rig {
	t.Helper()
	return newRigAt(t, start, dir, nil)
}

func newRigAt(t *testing.T, start NMNetwork, dir string, now func() time.Time) *rig {
	t.Helper()
	return newRigWith(t, start, dir, func(d *Daemon) { d.Now = now })
}

func newRigWith(t *testing.T, start NMNetwork, dir string, set func(d *Daemon)) *rig {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	root := filepath.Join(dir, "cgroup")
	for _, d := range []string{
		"user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-firefox-4211.scope",
		"system.slice/apt-daily.service",
	} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	r := &rig{e: &fakeEngine{}, nm: &fakeNM{cur: start, ch: make(chan struct{}, 4)}, root: root, done: make(chan struct{}), dir: dir}
	r.d = &Daemon{Engine: r.e, NM: r.nm, Policies: &Policies{Path: filepath.Join(dir, "networks.json")},
		StatePath: filepath.Join(dir, "state.json"), CgroupRoot: root, Log: slog.New(slog.DiscardHandler),
		Poll: 20 * time.Millisecond, Flush: 60 * time.Millisecond}
	set(r.d)
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() {
		defer close(r.done)
		_ = r.d.Run(ctx)
	}()
	waitFor(t, "daemon start", func() bool { return r.d.Status().Network.NMUUID == start.UUID })
	r.events = make(chan event, 256)
	go r.d.Stream(ctx, func(name string, data any) bool {
		r.events <- event{name, data}
		return true
	})
	// What happens before the stream is there is not sent to it.
	waitFor(t, "subscription", func() bool {
		r.d.mu.Lock()
		defer r.d.mu.Unlock()
		return len(r.d.subs) > 0
	})
	return r
}

func (r *rig) stop() {
	r.cancel()
	<-r.done
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 300 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (r *rig) waitEvent(t *testing.T, name string, match func(any) bool) any {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		for _, e := range r.history {
			if e.name == name && (match == nil || match(e.data)) {
				return e.data
			}
		}
		select {
		case e := <-r.events:
			r.history = append(r.history, e)
		case <-deadline:
			t.Fatalf("no %s event", name)
		}
	}
}

func cgroupID(t *testing.T, root, rel string) uint64 {
	t.Helper()
	var st syscallStat
	if err := stat(filepath.Join(root, rel), &st); err != nil {
		t.Fatal(err)
	}
	return st.Ino
}

func TestDaemonUnmeteredCostsNothing(t *testing.T) {
	r := newRig(t, home, "")
	defer r.stop()
	waitFor(t, "unmetered", func() bool { return r.d.Status().Network.NMUUID == home.UUID })
	st := r.d.Status()
	if st.State != proto.StateUnmetered || st.TablePresent || st.Network.Metered {
		t.Fatalf("status %+v", st)
	}
	if ok, _ := r.e.Present(); ok {
		t.Fatal("table installed on an unmetered network")
	}
	r.d.mu.Lock()
	tr := r.d.tracker
	r.d.mu.Unlock()
	if tr != nil {
		t.Fatal("tracker running while unmetered")
	}
}

func TestDaemonMeteredSession(t *testing.T) {
	r := newRig(t, home, "")
	defer r.stop()
	r.nm.switchTo(t, hotspot)
	r.waitEvent(t, "NetworkChanged", func(d any) bool { return d.(proto.NetworkChanged).State == proto.StateMetering })
	ff := cgroupID(t, r.root, "user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-firefox-4211.scope")
	s, ok := r.e.scopeFor(ff)
	if !ok || s.Level != 5 {
		t.Fatalf("firefox scope not installed: %+v", s)
	}
	r.waitEvent(t, "UnitSeen", func(d any) bool { return d.(proto.UnitSeen).Key == "desktop:firefox" })

	// A terminal scope appears, then has traffic: named after its command.
	sess := filepath.Join(r.root, "user.slice/user-1000.slice/session-3.scope")
	if err := os.MkdirAll(sess, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sess, "cgroup.procs"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var sessScope RuleScope
	waitFor(t, "session scope rule", func() bool {
		var ok bool
		sessScope, ok = r.e.scopeFor(cgroupID(t, r.root, "user.slice/user-1000.slice/session-3.scope"))
		return ok
	})
	r.e.set(OutCounter(s.AppID), 5000)
	r.e.set(InCounter(s.AppID), 90000)
	r.e.set(OutCounter(sessScope.AppID), 700)
	r.e.set(CounterUnknownOut, 40)
	self, _ := os.ReadFile("/proc/self/comm")
	me := "cmd:" + sanitize(string(self[:len(self)-1]))
	r.waitEvent(t, "UnitSeen", func(d any) bool { return d.(proto.UnitSeen).Key == me })

	f := r.waitEvent(t, "CountersFlush", func(d any) bool {
		f := d.(proto.CountersFlush)
		return f.Reason == "minute" && len(f.Apps) > 0 && f.Apps[0].In+f.Apps[0].Out > 0
	}).(proto.CountersFlush)
	got := map[string]proto.AppCounters{}
	for _, a := range f.Apps {
		got[a.Key] = a
	}
	if got["desktop:firefox"].In != 90000 || got["desktop:firefox"].Out != 5000 || got[me].Out != 700 || got[UnknownKey].Out != 40 {
		t.Fatalf("flush %+v", f.Apps)
	}
	for _, a := range f.Apps {
		if !keyRE.MatchString(a.Key) {
			t.Errorf("key %q breaks the pattern", a.Key)
		}
	}
	b, err := os.ReadFile(r.d.StatePath)
	if err != nil {
		t.Fatal("no state file while metered:", err)
	}
	var st savedState
	if err := json.Unmarshal(b, &st); err != nil || st.Network.NMUUID != testUUID || st.Counters["desktop:firefox"].In != 90000 {
		t.Fatalf("state file %s %v", b, err)
	}
	if apps := r.d.Apps(); len(apps.Apps) < 3 || apps.SessionStartedAt == "" {
		t.Fatalf("ListApps %+v", apps)
	}

	// Back home: last flush ends the session, table and state file go.
	r.history = nil
	r.nm.switchTo(t, home)
	end := r.waitEvent(t, "CountersFlush", func(d any) bool { return d.(proto.CountersFlush).Ended }).(proto.CountersFlush)
	if end.Reason != "network_change" {
		t.Fatalf("end flush %+v", end)
	}
	r.waitEvent(t, "NetworkChanged", func(d any) bool { return d.(proto.NetworkChanged).State == proto.StateUnmetered })
	if ok, _ := r.e.Present(); ok {
		t.Fatal("table left on an unmetered network")
	}
	if _, err := os.Stat(r.d.StatePath); !os.IsNotExist(err) {
		t.Fatal("state file left after the session ended")
	}
}

func TestDaemonResumesAfterRestart(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t, hotspot, dir)
	r.waitEvent(t, "NetworkChanged", func(d any) bool { return d.(proto.NetworkChanged).State == proto.StateMetering })
	ff := cgroupID(t, r.root, "user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-firefox-4211.scope")
	s, _ := r.e.scopeFor(ff)
	r.e.set(InCounter(s.AppID), 1000)
	waitFor(t, "poll", func() bool { return r.d.Status().In == 1000 })
	r.stop() // writes state.json, removes the table
	if ok, _ := r.e.Present(); ok {
		t.Fatal("table left after stop")
	}
	started := r.d.Status().SessionStartedAt

	r2 := newRig(t, hotspot, dir)
	defer r2.stop()
	waitFor(t, "resumed", func() bool { return r2.d.Status().State == proto.StateMetering })
	s2, _ := r2.e.scopeFor(ff)
	r2.e.set(InCounter(s2.AppID), 500) // the new table starts at zero
	waitFor(t, "carried totals", func() bool { return r2.d.Status().In == 1500 })
	if r2.d.Status().SessionStartedAt != started {
		t.Fatalf("session restarted: %s vs %s", r2.d.Status().SessionStartedAt, started)
	}
}

func TestDaemonFailsOpen(t *testing.T) {
	r := newRig(t, home, "")
	defer r.stop()
	r.e.mu.Lock()
	r.e.failNext = errors.New("netlink says no")
	r.e.mu.Unlock()
	r.nm.switchTo(t, hotspot)
	ev := r.waitEvent(t, "NetworkChanged", func(d any) bool { return d.(proto.NetworkChanged).State == proto.StateDegraded }).(proto.NetworkChanged)
	if ev.Reason == "" {
		t.Fatal("degraded without a reason")
	}
	if ok, _ := r.e.Present(); ok {
		t.Fatal("table left after a failure")
	}
	// The next NetworkManager change retries.
	r.nm.ch <- struct{}{}
	r.waitEvent(t, "NetworkChanged", func(d any) bool { return d.(proto.NetworkChanged).State == proto.StateMetering })
}

func TestDaemonSetPolicy(t *testing.T) {
	r := newRig(t, hotspot, "")
	defer r.stop()
	waitFor(t, "metering", func() bool { return r.d.Status().State == proto.StateMetering })
	res, err := r.d.SetPolicy(context.Background(), testUUID, proto.PolicyNever)
	if err != nil {
		t.Fatal(err)
	}
	if !res.NMUpdated || res.Current.Metered || res.Current.Policy != proto.PolicyNever {
		t.Fatalf("result %+v", res)
	}
	r.d.Policies.mu.Lock()
	rec, ok := r.d.Policies.m[testUUID]
	r.d.Policies.mu.Unlock()
	if !ok || rec.Name != "Phone" || rec.Policy != proto.PolicyNever {
		t.Fatalf("network memory %+v", rec)
	}
	if r.nm.metered[testUUID] != "no" {
		t.Fatalf("NetworkManager told %q", r.nm.metered[testUUID])
	}
	if st := r.d.Status(); st.State != proto.StateUnmetered {
		t.Fatalf("still %s after never", st.State)
	}
	res, err = r.d.SetPolicy(context.Background(), home.UUID, proto.PolicyAlways)
	if err != nil || res.Current.Connected {
		t.Fatalf("policy for another network: %+v %v", res, err)
	}
	if _, err := r.d.SetPolicy(context.Background(), "x", proto.PolicyAlways); err == nil {
		t.Fatal("bad uuid accepted")
	}
}

type syscallStat = syscall.Stat_t

func stat(path string, st *syscall.Stat_t) error { return syscall.Stat(path, st) }
