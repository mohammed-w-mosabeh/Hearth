//go:build netns

package netd

// Namespace test of the nftables engine against the real kernel (spec
// Phase 2 tests). Root only, run by test/helpers/netns.sh, which creates
// network namespaces hissa-host and hissa-peer joined by a veth pair
// (hissa0, 10.77.0.1 / hissa1, 10.77.0.2) and runs this binary inside
// hissa-host, so the host's own ruleset is never touched.
//
// No process is started (SECURITY S7): the test moves itself into test
// cgroups and opens a socket in each (a socket keeps the cgroup it was
// made in), and a goroutine locked to a thread in hissa-peer serves the
// other end.

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/nftables"
	"github.com/google/nftables/expr"
	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

func netnsEnv(t *testing.T) (iface, peerNS string) {
	iface, peerNS = os.Getenv("HISSA_IFACE"), os.Getenv("HISSA_PEER_NETNS")
	if os.Geteuid() != 0 || iface == "" || peerNS == "" {
		t.Skip("run by test/helpers/netns.sh as root")
	}
	return iface, peerNS
}

// peerServer listens in the peer namespace: it reads everything a client
// sends, and sends n bytes to a client that writes "get <n>\n".
func peerServer(t *testing.T, peerNS string) {
	peerOnce.Do(func() { peerErr = startPeer(peerNS) })
	if peerErr != nil {
		t.Fatal(peerErr)
	}
}

var (
	peerOnce sync.Once
	peerErr  error
)

func startPeer(peerNS string) error {
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // this thread stays in the peer namespace and dies with it
		fd, err := unix.Open(peerNS, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			ready <- err
			return
		}
		if err := unix.Setns(fd, unix.CLONE_NEWNET); err != nil {
			ready <- err
			return
		}
		ln, err := net.Listen("tcp4", "10.77.0.2:7777")
		ready <- err
		if err != nil {
			return
		}
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				var hdr [32]byte
				n, _ := c.Read(hdr[:])
				if s, ok := strings.CutPrefix(string(hdr[:n]), "get "); ok {
					size, _ := strconv.Atoi(strings.TrimSpace(s))
					_, _ = c.Write(make([]byte, size))
					return
				}
				_, _ = io.Copy(io.Discard, c)
			}()
		}
	}()
	return <-ready
}

// inCgroup runs fn with this process in cgroup dir, then moves it back.
func inCgroup(t *testing.T, dir string, fn func()) {
	t.Helper()
	self, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		t.Fatal(err)
	}
	root, err := CgroupRoot()
	if err != nil {
		t.Fatal(err)
	}
	var orig string
	for _, l := range strings.Split(string(self), "\n") {
		if p, ok := strings.CutPrefix(l, "0::"); ok {
			orig = filepath.Join(root, p)
		}
	}
	pid := []byte(strconv.Itoa(os.Getpid()))
	if err := os.WriteFile(filepath.Join(dir, "cgroup.procs"), pid, 0); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.WriteFile(filepath.Join(orig, "cgroup.procs"), pid, 0); err != nil { // #nosec G703 -- the test's own cgroup from /proc/self/cgroup
			t.Fatal(err)
		}
	}()
	fn()
}

func send(t *testing.T, n int) {
	t.Helper()
	c, err := net.DialTimeout("tcp4", "10.77.0.2:7777", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(make([]byte, n)); err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}

func fetch(t *testing.T, n int) {
	t.Helper()
	c, err := net.DialTimeout("tcp4", "10.77.0.2:7777", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write([]byte("get " + strconv.Itoa(n) + "\n")); err != nil {
		t.Fatal(err)
	}
	got, err := io.Copy(io.Discard, c)
	if err != nil || got != int64(n) {
		t.Fatalf("fetched %d of %d: %v", got, n, err)
	}
}

// txBytes reads an interface's byte counter from /proc/net/dev, which
// follows this process's network namespace (/sys/class/net would show
// the namespace /sys was mounted in).
func txBytes(t *testing.T, iface, dir string) uint64 {
	// thread-self: the peer server's thread (perhaps the main one, which
	// /proc/self names) is in the other namespace.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b, err := os.ReadFile("/proc/thread-self/net/dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		name, rest, ok := strings.Cut(l, ":")
		if !ok || strings.TrimSpace(name) != iface {
			continue
		}
		f := strings.Fields(rest)
		i := 0 // rx bytes
		if dir == "tx" {
			i = 8
		}
		v, _ := strconv.ParseUint(f[i], 10, 64)
		return v
	}
	t.Fatalf("no %s in /proc/net/dev", iface)
	return 0
}

func mkScope(t *testing.T, root, rel string) Scope {
	t.Helper()
	dir := filepath.Join(root, rel)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(dir) })
	var st syscall.Stat_t
	if err := syscall.Stat(dir, &st); err != nil {
		t.Fatal(err)
	}
	app, ok := Classify(rel)
	if !ok {
		t.Fatalf("%s not classified", rel)
	}
	return Scope{Rel: rel, ID: st.Ino, Level: strings.Count(rel, "/") + 1, App: app}
}

func TestNetnsCountsPerScope(t *testing.T) {
	iface, peerNS := netnsEnv(t)
	root, err := CgroupRoot()
	if err != nil {
		t.Fatal(err)
	}
	base := "hissa-netns-test.slice"
	t.Cleanup(func() { _ = os.Remove(filepath.Join(root, base)) })
	ff := mkScope(t, root, base+"/app-gnome-firefox-1.scope")
	apt := mkScope(t, root, base+"/apt-daily.service")
	late := mkScope(t, root, base+"/app-flatpak-org.example.Late-2.scope")
	peerServer(t, peerNS)

	e := &NFT{}
	// Another table must survive Hissa's install and teardown.
	if err := installOther(); err != nil {
		t.Fatal(err)
	}
	ids := map[string]uint32{ff.App.Key: 1, apt.App.Key: 2}
	if err := e.Install(Compile(iface, []Scope{ff, apt}, ByKey(ids))); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.Teardown() })

	tx0, rx0 := txBytes(t, iface, "tx"), txBytes(t, iface, "rx")
	inCgroup(t, filepath.Join(root, ff.Rel), func() { send(t, 4<<20) })
	inCgroup(t, filepath.Join(root, apt.Rel), func() { fetch(t, 3<<20) })
	send(t, 256<<10) // from the test's own cgroup: Unknown

	// A scope that appears while metered.
	if err := e.AddApp(3, Accept); err != nil {
		t.Fatal(err)
	}
	if err := e.AddScope(RuleScope{Level: late.Level, CgroupID: late.ID, AppID: 3, Rel: late.Rel}); err != nil {
		t.Fatal(err)
	}
	inCgroup(t, filepath.Join(root, late.Rel), func() { fetch(t, 1<<20) })

	c, err := e.Counters()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("counters %v", c)
	atLeast := func(name string, n uint64) {
		if c[name] < n || c[name] > n+n/5 {
			t.Errorf("%s = %d; want about %d", name, c[name], n)
		}
	}
	atLeast(OutCounter(1), 4<<20)
	atLeast(InCounter(2), 3<<20)
	atLeast(InCounter(3), 1<<20)
	atLeast(CounterUnknownOut, 256<<10)
	if c[InCounter(1)] > 1<<20 || c[OutCounter(2)] > 1<<20 {
		t.Errorf("acks counted as payload: %v", c)
	}

	// The acceptance check: the sum per app matches the interface within
	// 5% (the interface adds 14 bytes of Ethernet header a packet).
	var out, in uint64
	for k, v := range c {
		switch {
		case strings.HasSuffix(k, "-out"):
			out += v
		case strings.HasSuffix(k, "-in"):
			in += v
		}
	}
	tx, rx := txBytes(t, iface, "tx")-tx0, txBytes(t, iface, "rx")-rx0
	for _, p := range []struct {
		name        string
		hissa, link uint64
	}{{"tx", out, tx}, {"rx", in, rx}} {
		diff := float64(p.link) - float64(p.hissa)
		if diff < 0 || diff/float64(p.link) > 0.05 {
			t.Errorf("%s: hissa %d, interface %d: off by more than 5%%", p.name, p.hissa, p.link)
		}
	}

	if err := e.RemoveScope(ff.ID); err != nil {
		t.Fatal(err)
	}
	inCgroup(t, filepath.Join(root, ff.Rel), func() { send(t, 64<<10) })
	c2, _ := e.Counters()
	if c2[OutCounter(1)] != c[OutCounter(1)] {
		t.Errorf("a removed scope still counts: %d → %d", c[OutCounter(1)], c2[OutCounter(1)])
	}

	if err := e.Teardown(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := e.Present(); ok {
		t.Error("table still present after Teardown")
	}
	if !otherPresent() {
		t.Error("Teardown removed another table")
	}
	if err := e.Teardown(); err != nil {
		t.Errorf("Teardown without a table: %v", err)
	}
}

func installOther() error {
	c, err := nftables.New()
	if err != nil {
		return err
	}
	t := c.AddTable(&nftables.Table{Name: "other", Family: nftables.TableFamilyINet})
	c.AddChain(&nftables.Chain{Name: "keep", Table: t})
	return c.Flush()
}

func otherPresent() bool {
	c, err := nftables.New()
	if err != nil {
		return false
	}
	t, err := c.ListTableOfFamily("other", nftables.TableFamilyINet)
	return err == nil && t != nil
}

// TestNetnsDaemon runs the whole daemon on the real kernel: NetworkManager
// is faked to say the veth is a metered hotspot.
func TestNetnsDaemon(t *testing.T) {
	iface, peerNS := netnsEnv(t)
	root, err := CgroupRoot()
	if err != nil {
		t.Fatal(err)
	}
	peerServer(t, peerNS)
	base := "hissa-daemon-test.slice"
	t.Cleanup(func() { _ = os.Remove(filepath.Join(root, base)) })
	// 200 scopes, as on a busy desktop (spec Phase 2 resource test).
	for i := range 200 {
		mkScope(t, root, base+"/app-gnome-filler"+strconv.Itoa(i)+"-"+strconv.Itoa(i)+".scope")
	}

	dir := t.TempDir()
	nw := hotspot
	nw.Interface = iface
	nm := &fakeNM{cur: nw, ch: make(chan struct{}, 4)}
	e := &NFT{}
	d := &Daemon{Engine: e, NM: nm, Policies: &Policies{Path: filepath.Join(dir, "networks.json")},
		StatePath: filepath.Join(dir, "state.json"), CgroupRoot: root,
		Poll: 100 * time.Millisecond, Flush: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = d.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	waitFor(t, "metering", func() bool { return d.Status().State == proto.StateMetering })
	if ok, _ := e.Present(); !ok {
		t.Fatal("no table while metered")
	}

	// A desktop app that starts while metered.
	ff := mkScope(t, root, base+"/app-gnome-firefox-77.scope")
	app := func(key string) proto.AppCounters {
		for _, a := range d.Apps().Apps {
			if a.Key == key {
				return a
			}
		}
		return proto.AppCounters{}
	}
	waitFor(t, "firefox rule", func() bool { return app("desktop:firefox").Scopes == 1 })
	inCgroup(t, filepath.Join(root, ff.Rel), func() { send(t, 2<<20) })
	waitFor(t, "firefox counted", func() bool { return app("desktop:firefox").Out >= 2<<20 })

	// A terminal session: named after its youngest process when it has
	// traffic, which needs the process still in it.
	sess := mkScope(t, root, base+"/session-77.scope")
	comm, _ := os.ReadFile("/proc/self/comm")
	me := "cmd:" + sanitize(strings.TrimSpace(string(comm)))
	inCgroup(t, filepath.Join(root, sess.Rel), func() {
		waitFor(t, "session rule", func() bool { return hasScope(d, sess) })
		fetch(t, 1<<20)
		waitFor(t, "session named", func() bool { return app(me).In >= 1<<20 })
	})

	// The cost of a minute's polls (12 at 5 s) with 200+ scopes: under
	// 0.5% of a minute, 300 ms.
	var r0, r1 syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &r0)
	for range 12 {
		if err := d.poll(); err != nil {
			t.Fatal(err)
		}
	}
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &r1)
	used := time.Duration(r1.Utime.Nano()+r1.Stime.Nano()-r0.Utime.Nano()-r0.Stime.Nano()) * time.Nanosecond
	t.Logf("12 polls with %d scopes: %v CPU", len(d.Apps().Apps), used)
	if used > 300*time.Millisecond {
		t.Errorf("a minute of polls costs %v CPU", used)
	}

	// Fail-open stop: table gone, totals kept in the state file.
	cancel()
	<-done
	if ok, _ := e.Present(); ok {
		t.Error("table left after stop")
	}
	b, err := os.ReadFile(d.StatePath)
	if err != nil || !strings.Contains(string(b), `"desktop:firefox"`) {
		t.Errorf("state file %s: %v", b, err)
	}
}

func hasScope(d *Daemon, s Scope) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.scopeApp[s.ID]
	return ok
}

// tryConnect says whether a TCP connection opens within d.
func tryConnect(d time.Duration) bool {
	c, err := net.DialTimeout("tcp4", "10.77.0.2:7777", d)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// TestNetnsProfile enforces profiles on the real kernel: only allowed and
// essential cgroups connect, a change takes effect on an open connection,
// and Hissa's accept does not override another table's drop (ufw).
func TestNetnsProfile(t *testing.T) {
	iface, peerNS := netnsEnv(t)
	root, err := CgroupRoot()
	if err != nil {
		t.Fatal(err)
	}
	peerServer(t, peerNS)
	base := "hissa-profile-test.slice"
	t.Cleanup(func() { _ = os.Remove(filepath.Join(root, base)) })
	ff := mkScope(t, root, base+"/app-gnome-firefox-1.scope")
	apt := mkScope(t, root, base+"/apt-daily.service")
	dns := mkScope(t, root, base+"/systemd-resolved.service")
	in := func(s Scope, fn func()) { t.Helper(); inCgroup(t, filepath.Join(root, s.Rel), fn) }

	e := &NFT{}
	t.Cleanup(func() { _ = e.Teardown() })
	// firefox allowed, the resolver essential, everything else blocked.
	rs := Compile(iface, []Scope{ff, apt, dns}, ByKey(map[string]uint32{ff.App.Key: 1, apt.App.Key: 2, dns.App.Key: 3}))
	rs.Verdicts = map[uint32]Verdict{TargetUnknown: Drop, TargetFwd: Drop, 2: Drop}
	if err := e.Install(rs); err != nil {
		t.Fatal(err)
	}
	const short = 400 * time.Millisecond
	in(ff, func() { fetch(t, 256<<10) })
	in(dns, func() { fetch(t, 1<<10) })
	in(apt, func() {
		if tryConnect(short) {
			t.Error("a blocked app connected")
		}
	})
	if tryConnect(short) { // the test's own cgroup
		t.Error("unknown traffic connected")
	}
	c, err := e.Counters()
	if err != nil {
		t.Fatal(err)
	}
	if c[DropCounter(2)] == 0 || c[OutCounter(2)] != 0 || c[CounterUnknownDrop] == 0 {
		t.Errorf("drops not counted apart: %v", c)
	}

	// Allow it: the counters go on, and it connects.
	if err := e.SetVerdict(2, Accept); err != nil {
		t.Fatal(err)
	}
	in(apt, func() { fetch(t, 1<<10) })
	if c2, _ := e.Counters(); c2[DropCounter(2)] != c[DropCounter(2)] || c2[OutCounter(1)] < c[OutCounter(1)] {
		t.Errorf("a verdict change lost counters: %v then %v", c, c2)
	}

	// Block firefox while it has a connection open.
	in(ff, func() {
		conn, err := net.DialTimeout("tcp4", "10.77.0.2:7777", 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		if err := e.SetVerdict(1, Drop); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write([]byte("get 1000\n")); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(short))
		if n, _ := conn.Read(make([]byte, 1)); n != 0 {
			t.Error("an open connection went on after its app was blocked")
		}
		if err := e.SetVerdict(1, Accept); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if n, err := conn.Read(make([]byte, 1)); n != 1 {
			t.Errorf("the connection did not recover once allowed: %v", err)
		}
	})

	// A firewall of the user's still decides: its drop beats our accept.
	if err := installFirewall(7777); err != nil {
		t.Fatal(err)
	}
	in(ff, func() {
		if tryConnect(short) {
			t.Error("Hissa's accept overrode another table's drop")
		}
	})
	if err := e.Teardown(); err != nil {
		t.Fatal(err)
	}
	if ok := removeTable("firewall"); !ok {
		t.Error("the other table is gone after Teardown")
	}
	if !tryConnect(5 * time.Second) {
		t.Error("no full access after Teardown")
	}
}

// timed runs fn and returns how long it took.
func timed(fn func()) time.Duration {
	start := time.Now()
	fn()
	return time.Since(start)
}

// upload sends n bytes and waits until the peer has read them all, which
// send does not: its last bytes may still be in the socket's buffer.
func upload(t *testing.T, n int) {
	t.Helper()
	c, err := net.DialTimeout("tcp4", "10.77.0.2:7777", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write(make([]byte, n)); err != nil {
		t.Fatal(err)
	}
	_ = c.(*net.TCPConn).CloseWrite()
	_, _ = io.Copy(io.Discard, c) // ends when the peer closes
}

// TestNetnsThrottleAndCap checks a throttle's rate both ways on the real
// kernel, and through the daemon that an app over its cap is stopped
// within one poll while others go on.
func TestNetnsThrottleAndCap(t *testing.T) {
	iface, peerNS := netnsEnv(t)
	root, err := CgroupRoot()
	if err != nil {
		t.Fatal(err)
	}
	peerServer(t, peerNS)
	base := "hissa-cap-test.slice"
	t.Cleanup(func() { _ = os.Remove(filepath.Join(root, base)) })
	ff := mkScope(t, root, base+"/app-gnome-firefox-1.scope")
	tg := mkScope(t, root, base+"/app-gnome-telegram-2.scope")
	in := func(s Scope, fn func()) { t.Helper(); inCgroup(t, filepath.Join(root, s.Rel), fn) }

	e := &NFT{}
	t.Cleanup(func() { _ = e.Teardown() })
	const rate, size = 400, 1_600_000 // kB/s, bytes
	rs := Compile(iface, []Scope{ff, tg}, ByKey(map[string]uint32{ff.App.Key: 1, tg.App.Key: 2}))
	rs.Verdicts = map[uint32]Verdict{1: Limit(rate)}
	if err := e.Install(rs); err != nil {
		t.Fatal(err)
	}
	for name, fn := range map[string]func(){
		"download": func() { fetch(t, size) },
		"upload":   func() { upload(t, size) },
	} {
		var slow, fast time.Duration
		in(ff, func() { slow = timed(fn) })
		in(tg, func() { fast = timed(fn) })
		// A full bucket passes at once; the rate shows after it.
		got := float64(size-rate*1000-limitBurst) / slow.Seconds() / 1000
		t.Logf("%s: throttled %.0f kB/s of %d allowed; the other app took %v", name, got, rate, fast)
		if got > rate*1.1 || got < rate/4 {
			t.Errorf("%s: %.0f kB/s under a limit of %d", name, got, rate)
		}
		if fast > slow/4 {
			t.Errorf("%s: the app without a limit was slowed down: %v", name, fast)
		}
	}
	if err := e.SetVerdict(1, Accept); err != nil {
		t.Fatal(err)
	}
	in(ff, func() {
		if d := timed(func() { fetch(t, size) }); d > time.Second {
			t.Errorf("still slow after the limit went: %v", d)
		}
	})
	if err := e.Teardown(); err != nil {
		t.Fatal(err)
	}

	// The daemon: 50 MB in a session, polled every 200 ms here.
	dir := t.TempDir()
	const poll = 200 * time.Millisecond
	d := &Daemon{Engine: e, NM: &fakeNM{cur: NMNetwork{Connected: true, UUID: testUUID, Name: "Phone", Kind: "wifi", Interface: iface, Metered: "yes"},
		ch: make(chan struct{})}, Policies: &Policies{Path: filepath.Join(dir, "n.json")}, StatePath: filepath.Join(dir, "state.json"),
		CgroupRoot: root, Poll: poll, Flush: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = d.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitFor(t, "metering", func() bool { return d.Status().State == proto.StateMetering })
	reached := make(chan proto.CapEvent, 1)
	go d.Stream(ctx, func(_ string, data any) bool {
		if c, ok := data.(proto.CapEvent); ok && c.Level == proto.LevelReached {
			reached <- c
			return false
		}
		return true
	})
	if _, err := d.SetProfile(ctx, testUUID, proto.Profile{Name: "Travel", DefaultAction: proto.ActionAllow, FailMode: proto.FailOpen,
		Rules: []proto.Rule{{Key: ff.App.Key, Action: proto.ActionAllow, SessionMB: 50}}}, noPlan); err != nil {
		t.Fatal(err)
	}
	in(ff, func() { fetch(t, 51_000_000) })
	over := time.Now()
	select {
	case c := <-reached:
		if c.Key != ff.App.Key || c.Period != proto.PeriodSession || c.Used < 50*mb {
			t.Errorf("cap event %+v", c)
		}
	case <-time.After(5 * poll):
		t.Fatal("no cap event")
	}
	var blocked time.Duration
	in(ff, func() {
		for tryConnect(50 * time.Millisecond) {
			if time.Since(over) > 5*time.Second {
				t.Fatal("never blocked")
			}
		}
		blocked = time.Since(over)
	})
	t.Logf("blocked %v after passing 50 MB (poll %v)", blocked, poll)
	if blocked > 2*poll+100*time.Millisecond {
		t.Errorf("blocked only after %v", blocked)
	}
	in(tg, func() { fetch(t, 1<<10) })
}

// installFirewall drops TCP to port in a table of its own, at the usual
// filter priority.
func installFirewall(port uint16) error {
	c, err := nftables.New()
	if err != nil {
		return err
	}
	t := c.AddTable(&nftables.Table{Name: "firewall", Family: nftables.TableFamilyINet})
	ch := c.AddChain(baseChain(t, "out", nftables.ChainHookOutput, 0))
	c.AddRule(&nftables.Rule{Table: t, Chain: ch, Exprs: []expr.Any{
		&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{unix.IPPROTO_TCP}},
		&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseTransportHeader, Offset: 2, Len: 2},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{byte(port >> 8), byte(port)}},
		&expr.Verdict{Kind: expr.VerdictDrop},
	}})
	return c.Flush()
}

func removeTable(name string) bool {
	c, err := nftables.New()
	if err != nil {
		return false
	}
	c.DelTable(&nftables.Table{Name: name, Family: nftables.TableFamilyINet})
	return c.Flush() == nil
}

// TestHold and TestAfterKill are two halves of the failure test, driven by
// test/helpers/netns.sh: the first installs a table that blocks everything
// and waits to be killed (SIGKILL: no code of ours runs), the second
// checks what is left.
func TestHold(t *testing.T) {
	iface, _ := netnsEnv(t)
	mode := os.Getenv("HISSA_HOLD")
	if mode == "" {
		t.Skip("run by test/helpers/netns.sh")
	}
	rs := Compile(iface, nil, ByKey(nil))
	rs.Closed = mode == proto.FailClosed
	rs.Verdicts = map[uint32]Verdict{TargetUnknown: Drop, TargetFwd: Drop}
	// coexist.sh names the bucket that stays allowed.
	switch os.Getenv("HISSA_ALLOW") {
	case "host":
		delete(rs.Verdicts, TargetUnknown)
	case "containers":
		delete(rs.Verdicts, TargetFwd)
	case "all":
		rs.Verdicts = nil
	}
	if err := (&NFT{}).Install(rs); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("HISSA_READY"), []byte("ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Minute)
}

func TestAfterKill(t *testing.T) {
	_, peerNS := netnsEnv(t)
	mode := os.Getenv("HISSA_HOLD")
	if mode == "" {
		t.Skip("run by test/helpers/netns.sh")
	}
	e := &NFT{}
	peerServer(t, peerNS)
	present, err := e.Present()
	if err != nil {
		t.Fatal(err)
	}
	switch mode {
	case proto.FailOpen:
		if present || !tryConnect(5*time.Second) {
			t.Fatalf("fail-open: table present %v after SIGKILL", present)
		}
	case proto.FailClosed:
		if !present || tryConnect(400*time.Millisecond) {
			t.Fatalf("fail-closed: table present %v after SIGKILL, or traffic passed", present)
		}
		if err := e.Teardown(); err != nil {
			t.Fatal(err)
		}
		if !tryConnect(5 * time.Second) {
			t.Fatal("no full access after removing the leftover table")
		}
	}
}

// TestPeer serves the peer's end until it is killed, and TestReach checks
// whether it can be reached: on the host and, this binary being static,
// inside a container. Both are driven by test/helpers/coexist.sh.
func TestPeer(t *testing.T) {
	ready := os.Getenv("HISSA_PEER_READY")
	if ready == "" {
		t.Skip("run by test/helpers/coexist.sh")
	}
	_, peerNS := netnsEnv(t)
	peerServer(t, peerNS)
	if err := os.WriteFile(ready, []byte("ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Minute)
}

func TestReach(t *testing.T) {
	var want bool
	switch os.Getenv("HISSA_REACH") {
	case "yes":
		want = true
	case "no":
	default:
		t.Skip("run by test/helpers/coexist.sh")
	}
	wait := time.Second
	if want {
		wait = 5 * time.Second
	}
	if got := tryConnect(wait); got != want {
		t.Fatalf("connected: %v, want %v", got, want)
	}
}
