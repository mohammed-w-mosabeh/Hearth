package netd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

const ffScope = "user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-firefox-4211.scope"

func strictProfile(rules ...proto.Rule) proto.Profile {
	return proto.Profile{Name: "Hotspot strict", DefaultAction: proto.ActionBlock, FailMode: proto.FailOpen, Rules: rules}
}

func (r *rig) verdictOfScope(t *testing.T, rel string) Verdict {
	t.Helper()
	s, ok := r.e.scopeFor(cgroupID(t, r.root, rel))
	if !ok {
		t.Fatalf("no rule for %s", rel)
	}
	return r.e.verdict(s.AppID)
}

func (r *rig) mkdir(t *testing.T, rel string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(r.root, rel), 0o750); err != nil {
		t.Fatal(err)
	}
}

func metering(r *rig) func() bool {
	return func() bool { return r.d.Status().State == proto.StateMetering }
}

func TestProfileBlocksAllButAllowedAndEssential(t *testing.T) {
	dir := t.TempDir()
	const (
		resolved = "system.slice/systemd-resolved.service"
		hearthd  = "user.slice/user-1000.slice/user@1000.service/app.slice/hearthd.service"
		// A user's own unit under a system service's name.
		fake = "user.slice/user-1000.slice/user@1000.service/app.slice/systemd-resolved.service"
	)
	for _, rel := range []string{resolved, hearthd, fake} {
		if err := os.MkdirAll(filepath.Join(dir, "cgroup", rel), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	r := newRig(t, hotspot, dir)
	defer r.stop()
	ctx := context.Background()
	waitFor(t, "metering", metering(r))
	if v := r.verdictOfScope(t, ffScope); v != Accept {
		t.Fatalf("no profile, but firefox has verdict %v", v)
	}
	installs := r.e.installed

	applied, err := r.d.SetProfile(ctx, testUUID, strictProfile(proto.Rule{Key: "desktop:firefox", Action: proto.ActionAllow}), noPlan)
	if err != nil || !applied {
		t.Fatalf("SetProfile: %v %v", applied, err)
	}
	for rel, want := range map[string]Verdict{
		ffScope: Accept, "system.slice/apt-daily.service": Drop, resolved: Accept, hearthd: Accept, fake: Drop,
	} {
		if v := r.verdictOfScope(t, rel); v != want {
			t.Errorf("%s: verdict %v, want %v", rel, v, want)
		}
	}
	if r.e.verdict(TargetUnknown) != Drop || r.e.verdict(TargetFwd) != Drop {
		t.Error("Unknown or forwarded traffic not blocked")
	}
	if r.e.installed != installs {
		t.Error("a new table for a rule change: the counters were lost")
	}
	r.waitEvent(t, "NetworkChanged", func(d any) bool { return d.(proto.NetworkChanged).Profile == "Hotspot strict" })

	// An app that starts later gets its verdict with its first rule.
	const tg = "user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-telegram-9.scope"
	r.mkdir(t, tg)
	waitFor(t, "telegram rule", func() bool { _, ok := r.e.scopeFor(cgroupID(t, r.root, tg)); return ok })
	if v := r.verdictOfScope(t, tg); v != Drop {
		t.Fatalf("new app verdict %v", v)
	}
	if ok, err := r.d.SetRule(ctx, testUUID, "desktop:telegram", proto.ActionAllow); err != nil || !ok {
		t.Fatalf("SetRule: %v %v", ok, err)
	}
	if v := r.verdictOfScope(t, tg); v != Accept {
		t.Fatalf("after allow: %v", v)
	}
	if _, err := r.d.SetRule(ctx, testUUID, "desktop:telegram", proto.ActionDefault); err != nil {
		t.Fatal(err)
	}
	if v := r.verdictOfScope(t, tg); v != Drop {
		t.Fatalf("after default: %v", v)
	}

	// Blocked bytes are reported, but are not usage.
	s, _ := r.e.scopeFor(cgroupID(t, r.root, tg))
	r.e.set(DropCounter(s.AppID), 600)
	waitFor(t, "blocked bytes", func() bool {
		for _, a := range r.d.Apps().Apps {
			if a.Key == "desktop:telegram" {
				return a.Blocked == 600 && a.Out == 0 && a.Action == proto.ActionBlock
			}
		}
		return false
	})
	if st := r.d.Status(); st.Out != 0 {
		t.Fatalf("blocked bytes counted as sent: %+v", st)
	}

	// Removing the profile allows everything again.
	if _, err := r.d.SetProfile(ctx, testUUID, noProfile, noPlan); err != nil {
		t.Fatal(err)
	}
	if v := r.verdictOfScope(t, tg); v != Accept {
		t.Fatalf("without a profile: %v", v)
	}
}

// A blocked terminal still gets its name, and then its own rule.
func TestBlockedTerminalIsNamedAndThenAllowed(t *testing.T) {
	r := newRig(t, hotspot, "")
	defer r.stop()
	waitFor(t, "metering", metering(r))
	self, _ := os.ReadFile("/proc/self/comm")
	me := "cmd:" + sanitize(string(self[:len(self)-1]))
	if _, err := r.d.SetProfile(context.Background(), testUUID, strictProfile(proto.Rule{Key: me, Action: proto.ActionAllow}), noPlan); err != nil {
		t.Fatal(err)
	}
	const sess = "user.slice/user-1000.slice/session-3.scope"
	r.mkdir(t, sess)
	if err := os.WriteFile(filepath.Join(r.root, sess, "cgroup.procs"), []byte("self\n"+strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "session rule", func() bool { _, ok := r.e.scopeFor(cgroupID(t, r.root, sess)); return ok })
	if v := r.verdictOfScope(t, sess); v != Drop {
		t.Fatalf("unnamed session verdict %v", v)
	}
	s, _ := r.e.scopeFor(cgroupID(t, r.root, sess))
	r.e.set(DropCounter(s.AppID), 60) // its first SYN
	waitFor(t, "named and allowed", func() bool { return r.e.verdict(s.AppID) == Accept })
}

func TestProfileSurvivesARestartAndFollowsItsNetwork(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t, hotspot, dir)
	waitFor(t, "metering", metering(r))
	if _, err := r.d.SetProfile(context.Background(), testUUID, strictProfile(), noPlan); err != nil {
		t.Fatal(err)
	}
	r.stop()
	if fi, err := os.Stat(r.d.Controls.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("control file: %v %v", fi, err)
	}

	r2 := newRig(t, hotspot, dir)
	defer r2.stop()
	waitFor(t, "metering", metering(r2))
	if v := r2.verdictOfScope(t, ffScope); v != Drop {
		t.Fatalf("after a restart: %v", v)
	}
	other := home
	other.Metered = "yes"
	r2.nm.switchTo(t, other)
	waitFor(t, "other network", func() bool {
		st := r2.d.Status()
		return st.Network.NMUUID == other.UUID && st.State == proto.StateMetering
	})
	if v := r2.verdictOfScope(t, ffScope); v != Accept || r2.d.Status().Profile != "" {
		t.Fatalf("the hotspot's profile followed to another network: %v", v)
	}
}

func TestPauseAndResume(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t, hotspot, dir)
	ctx := context.Background()
	waitFor(t, "metering", metering(r))
	if _, err := r.d.SetProfile(ctx, testUUID, strictProfile(), noPlan); err != nil {
		t.Fatal(err)
	}
	res, err := r.d.SetPaused(ctx, true)
	if err != nil || !res.Paused || res.State != proto.StatePaused {
		t.Fatalf("pause: %+v %v", res, err)
	}
	if ok, _ := r.e.Present(); ok {
		t.Fatal("table left while paused")
	}
	r.waitEvent(t, "CountersFlush", func(d any) bool { f := d.(proto.CountersFlush); return f.Ended && f.Reason == "pause" })
	r.waitEvent(t, "NetworkChanged", func(d any) bool { return d.(proto.NetworkChanged).Paused })
	r.nm.ch <- struct{}{} // a NetworkManager change does not end the pause
	r.stop()

	r2 := newRig(t, hotspot, dir)
	defer r2.stop()
	if st := r2.d.Status(); st.State != proto.StatePaused || !st.Paused || st.TablePresent {
		t.Fatalf("the pause did not survive a restart: %+v", st)
	}
	res, err = r2.d.SetPaused(ctx, false)
	if err != nil || res.Paused || res.State != proto.StateMetering {
		t.Fatalf("resume: %+v %v", res, err)
	}
	if v := r2.verdictOfScope(t, ffScope); v != Drop {
		t.Fatalf("after resume: %v", v)
	}
}

func TestFailClosedKeepsTheTable(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t, hotspot, dir)
	ctx := context.Background()
	waitFor(t, "metering", metering(r))
	s, _ := r.e.scopeFor(cgroupID(t, r.root, ffScope))
	r.e.set(OutCounter(s.AppID), 700)
	waitFor(t, "counted", func() bool { return r.d.Status().Out == 700 })
	r.e.mu.Lock()
	open := r.e.installed.Closed
	r.e.mu.Unlock()
	p := strictProfile()
	p.FailMode = proto.FailClosed
	if _, err := r.d.SetProfile(ctx, testUUID, p, noPlan); err != nil {
		t.Fatal(err)
	}
	r.e.mu.Lock()
	closed := r.e.installed != nil && r.e.installed.Closed
	r.e.counters = nil // a new table starts at zero
	r.e.mu.Unlock()
	if open || !closed {
		t.Fatalf("closed before %v, after %v", open, closed)
	}
	waitFor(t, "session kept over the new table", func() bool { return r.d.Status().Out == 700 })

	r.d.degrade("test")
	if ok, _ := r.e.Present(); !ok || r.d.Status().State != proto.StateDegraded {
		t.Fatal("a fail-closed table was removed on a failure")
	}
	// A clean stop is the administrator's: it removes the table, but a
	// netd that finds one left by a crash does not open a gap.
	r.stop()

	c := &Controls{Path: r.d.Controls.Path}
	if err := c.Load(); err != nil || !c.AnyClosed() {
		t.Fatalf("AnyClosed after reload: %v", err)
	}
	_ = c.SetPaused(true)
	if c.AnyClosed() {
		t.Fatal("paused, but a leftover table would be kept")
	}
}

// What a call starts must outlive the call (its context ends with it).
func TestTrackerOutlivesTheCallThatStartedIt(t *testing.T) {
	r := newRig(t, home, "")
	defer r.stop()
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := r.d.SetPolicy(ctx, home.UUID, proto.PolicyAlways); err != nil {
		t.Fatal(err)
	}
	cancel()
	waitFor(t, "metering", metering(r))
	const tg = "user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-telegram-9.scope"
	r.mkdir(t, tg)
	waitFor(t, "a rule for an app started after the call", func() bool {
		_, ok := r.e.scopeFor(cgroupID(t, r.root, tg))
		return ok
	})
}

func TestControlsRefuseBadProfiles(t *testing.T) {
	c := &Controls{Path: filepath.Join(t.TempDir(), "control.json")}
	if err := c.Load(); err != nil {
		t.Fatal(err)
	}
	ok := strictProfile()
	long := make([]proto.Rule, proto.MaxRules+1)
	for i := range long {
		long[i] = proto.Rule{Key: "cmd:a" + strconv.Itoa(i), Action: proto.ActionAllow}
	}
	for name, p := range map[string]proto.Profile{
		"default":       {Name: "x", DefaultAction: "drop", FailMode: proto.FailOpen},
		"fail mode":     {Name: "x", DefaultAction: proto.ActionAllow},
		"key":           strictProfile(proto.Rule{Key: "desktop:a\nb", Action: proto.ActionAllow}),
		"action":        strictProfile(proto.Rule{Key: "desktop:a", Action: "accept; drop"}),
		"no rate":       strictProfile(proto.Rule{Key: "desktop:a", Action: "throttle"}),
		"rate on allow": strictProfile(proto.Rule{Key: "desktop:a", Action: "allow", RateKB: 50}),
		"negative cap":  strictProfile(proto.Rule{Key: "desktop:a", Action: "allow", DayMB: -1}),
		"twice":         strictProfile(proto.Rule{Key: "desktop:a", Action: "allow"}, proto.Rule{Key: "desktop:a", Action: "block"}),
		"too many":      strictProfile(long...),
		"name too long": {Name: string(make([]byte, 65)), DefaultAction: proto.ActionAllow, FailMode: proto.FailOpen},
	} {
		if err := c.SetProfile(testUUID, p, noPlan); !errors.Is(err, &proto.Error{Code: proto.CodeBadArgs}) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := c.SetProfile("../x", ok, noPlan); err == nil {
		t.Error("bad uuid accepted")
	}
	if err := c.SetRule(testUUID, "desktop:a", proto.ActionAllow); err == nil {
		t.Error("a rule for a network without a profile accepted")
	}
	// The largest profile fits one protocol line.
	big := strictProfile(long[:proto.MaxRules]...)
	for i := range big.Rules {
		big.Rules[i] = proto.Rule{Key: "flatpak:" + sanitize("a"+strconv.Itoa(1000+i)+strings.Repeat("x", 120)), Action: proto.ActionThrottle,
			RateKB: proto.MaxRateKB, SessionMB: proto.MaxCapMB, DayMB: proto.MaxCapMB, CycleMB: proto.MaxCapMB}
	}
	if err := c.SetProfile(testUUID, big, noPlan); err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(proto.SetProfileArgs{NMUUID: testUUID, Profile: big})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := proto.EncodeLine(proto.Request{V: proto.Version, ID: testUUID, Cmd: "SetProfile", Args: args}); err != nil {
		t.Fatalf("the largest profile does not fit a line: %v", err)
	}
	// A damaged file blocks nothing and is kept for a look.
	if err := os.WriteFile(c.Path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.Load(); err == nil {
		t.Error("damaged file loaded")
	}
	if _, has := c.Profile(testUUID); has {
		t.Error("a profile from a damaged file")
	}
	if _, err := os.Stat(c.Path + ".bad"); err != nil {
		t.Error("damaged file not set aside")
	}
}
