package netd

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

func day(s string) time.Time {
	t, err := time.ParseInLocation(time.DateTime, s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func TestCycleStart(t *testing.T) {
	for _, c := range []struct {
		now   string
		start int64
		want  string
	}{
		{"2026-12-21 10:00:00", 1, "2026-12-01"},
		{"2026-12-21 10:00:00", 21, "2026-12-21"},
		{"2026-12-21 10:00:00", 22, "2026-11-22"},
		{"2027-01-05 00:00:00", 15, "2026-12-15"},
		{"2027-02-28 12:00:00", 31, "2027-02-28"},
		{"2027-03-01 12:00:00", 31, "2027-02-28"},
		{"2027-03-30 12:00:00", 31, "2027-02-28"},
		{"2028-03-01 00:00:00", 30, "2028-02-29"},
	} {
		if got := proto.CycleStart(day(c.now), c.start).Format(time.DateOnly); got != c.want {
			t.Errorf("CycleStart(%s, %d) = %s, want %s", c.now, c.start, got, c.want)
		}
	}
}

func TestLedgerDaysAndCycles(t *testing.T) {
	dir := t.TempDir()
	open := func() *Ledger {
		l := &Ledger{Path: filepath.Join(dir, "u.json"), DaysPath: filepath.Join(dir, "d.json")}
		if err := l.Load(); err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := open()
	const ff = "desktop:firefox"
	l.at(testUUID, day("2026-12-10 09:00:00"), 1).add(ff, 100)
	l.at(testUUID, day("2026-12-20 09:00:00"), 1).add(ff, 20)
	l.at(testUUID, day("2026-12-21 09:00:00"), 1).add(ff, 3)
	l.at(testUUID, day("2026-12-21 09:00:00"), 1).add("cmd:curl", 7)
	if err := l.Save(); err != nil {
		t.Fatal(err)
	}
	l = open() // a reboot
	check := func(at string, start, wantDay, wantCycle, wantTotal int64) {
		t.Helper()
		n := l.at(testUUID, day(at), start)
		if d, c := n.app(ff); d != wantDay || c != wantCycle || n.total() != wantTotal {
			t.Errorf("%s from day %d: day %d cycle %d total %d, want %d %d %d", at, start, d, c, n.total(), wantDay, wantCycle, wantTotal)
		}
	}
	check("2026-12-21 10:00:00", 1, 3, 123, 130)
	check("2026-12-21 10:00:00", 15, 3, 23, 30) // another billing day loses nothing
	check("2026-12-21 10:00:00", 1, 3, 123, 130)
	check("2026-12-22 00:00:00", 1, 0, 123, 130)
	check("2026-12-21 10:00:00", 1, 3, 123, 130) // the clock went back
	check("2027-01-01 00:00:00", 1, 0, 0, 0)
	if n := l.at(testUUID, day("2027-03-01 00:00:00"), 1); len(n.days) != 0 {
		t.Errorf("old days kept: %v", n.days)
	}
	n := l.at(testUUID, day("2027-03-01 00:00:00"), 1)
	n.add(UnknownKey, 50)
	n.add(UnknownKey, -50) // it got its name
	n.add(ff, 50)
	if d, _ := n.app(ff); d != 50 || n.total() != 50 {
		t.Errorf("moved bytes counted twice: %d of %d", d, n.total())
	}
}

const mb = 1_000_000

func capRig(t *testing.T, dir string, now *atomic.Pointer[time.Time]) *rig {
	t.Helper()
	r := newRigAt(t, hotspot, dir, func() time.Time { return *now.Load() })
	waitFor(t, "metering", metering(r))
	return r
}

func (r *rig) setFirefox(t *testing.T, bytes uint64) {
	t.Helper()
	s, ok := r.e.scopeFor(cgroupID(t, r.root, ffScope))
	if !ok {
		t.Fatal("no firefox rule")
	}
	r.e.set(InCounter(s.AppID), bytes)
}

func (r *rig) ffApp() proto.AppCounters {
	for _, a := range r.d.Apps().Apps {
		if a.Key == "desktop:firefox" {
			return a
		}
	}
	return proto.AppCounters{}
}

func isCap(key, period, level string) func(any) bool {
	return func(d any) bool {
		e := d.(proto.CapEvent)
		return e.Key == key && e.Period == period && e.Level == level
	}
}

func TestDayCapBlocksWarnsAndEndsWithTheDay(t *testing.T) {
	dir := t.TempDir()
	var now atomic.Pointer[time.Time]
	set := func(s string) { v := day(s); now.Store(&v) }
	set("2026-12-21 10:00:00")
	r := capRig(t, dir, &now)
	p := proto.Profile{Name: "Travel", DefaultAction: proto.ActionAllow, FailMode: proto.FailOpen,
		Rules: []proto.Rule{{Key: "desktop:firefox", Action: proto.ActionAllow, DayMB: 50}}}
	ctx := context.Background()
	if _, err := r.d.SetProfile(ctx, testUUID, p, proto.Plan{StartDay: 1, CapMB: 60}); err != nil {
		t.Fatal(err)
	}
	r.setFirefox(t, 39*mb)
	waitFor(t, "counted", func() bool { return r.ffApp().Day == 39*mb })
	r.setFirefox(t, 41*mb)
	r.waitEvent(t, "CapEvent", isCap("desktop:firefox", "day", "near"))
	if r.verdictOfScope(t, ffScope) != Accept {
		t.Fatal("blocked before the cap")
	}
	r.setFirefox(t, 51*mb)
	r.waitEvent(t, "CapEvent", isCap("desktop:firefox", "day", "reached"))
	r.waitEvent(t, "CapEvent", isCap("", "cycle", "near"))
	waitFor(t, "blocked", func() bool { return r.verdictOfScope(t, ffScope) == Drop })
	if a := r.ffApp(); a.Capped != "day" {
		t.Fatalf("app: %+v", a)
	}
	r.stop()

	// A reboot while metered: the cap still holds, without hearthd.
	r = capRig(t, dir, &now)
	defer func() { r.stop() }()
	if r.verdictOfScope(t, ffScope) != Drop || r.ffApp().Day != 51*mb || r.ffApp().In != 51*mb {
		t.Fatalf("after a restart: %v %+v", r.verdictOfScope(t, ffScope), r.ffApp())
	}
	// Raising it frees the app, lowering it blocks again.
	for _, c := range []struct {
		mb   int64
		want Verdict
	}{{100, Accept}, {50, Drop}} {
		p.Rules[0].DayMB = c.mb
		if _, err := r.d.SetProfile(ctx, testUUID, p, noPlan); err != nil {
			t.Fatal(err)
		}
		if v := r.verdictOfScope(t, ffScope); v != c.want {
			t.Fatalf("cap %d MB: %v", c.mb, v)
		}
	}
	set("2026-12-22 00:00:01")
	waitFor(t, "a new day frees it", func() bool { return r.verdictOfScope(t, ffScope) == Accept })
	if a := r.ffApp(); a.Day != 0 || a.Cycle != 51*mb {
		t.Fatalf("new day: %+v", a)
	}
}

func TestSessionCapAndThrottleVerdicts(t *testing.T) {
	r := newRig(t, hotspot, "")
	defer r.stop()
	waitFor(t, "metering", metering(r))
	p := strictProfile(proto.Rule{Key: "desktop:firefox", Action: proto.ActionThrottle, RateKB: 100, SessionMB: 5},
		proto.Rule{Key: UnknownKey, Action: proto.ActionThrottle, RateKB: 8})
	if _, err := r.d.SetProfile(context.Background(), testUUID, p, noPlan); err != nil {
		t.Fatal(err)
	}
	if v := r.verdictOfScope(t, ffScope); v != Limit(100) {
		t.Fatalf("verdict %v", v)
	}
	if v := r.e.verdict(TargetUnknown); v != Limit(8) {
		t.Fatalf("unknown %v", v)
	}
	r.setFirefox(t, 6*mb)
	r.waitEvent(t, "CapEvent", isCap("desktop:firefox", "session", "reached"))
	waitFor(t, "blocked", func() bool { return r.verdictOfScope(t, ffScope) == Drop })
}

func TestBlockedAppIsReportedAndAllowedOnce(t *testing.T) {
	dir := t.TempDir()
	r := newRig(t, hotspot, dir)
	ctx := context.Background()
	waitFor(t, "metering", metering(r))
	if _, err := r.d.SetProfile(ctx, testUUID, strictProfile(proto.Rule{Key: "unit:apt-daily.service", Action: proto.ActionBlock}), noPlan); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{ffScope, "system.slice/apt-daily.service"} {
		s, _ := r.e.scopeFor(cgroupID(t, r.root, rel))
		r.e.set(DropCounter(s.AppID), 60)
	}
	r.waitEvent(t, "AppBlocked", func(d any) bool { return d.(proto.AppBlocked).Key == "desktop:firefox" })
	if ok, err := r.d.SetOnce(ctx, testUUID, "desktop:firefox", proto.ActionAllow); err != nil || !ok {
		t.Fatalf("SetOnce: %v %v", ok, err)
	}
	if a := r.ffApp(); r.verdictOfScope(t, ffScope) != Accept || !a.Once || a.Action != proto.ActionAllow {
		t.Fatalf("after allow once: %+v", a)
	}
	if _, err := r.d.SetOnce(ctx, home.UUID, "desktop:firefox", proto.ActionAllow); err == nil {
		t.Fatal("a choice for a network that is not current accepted")
	}
	for _, e := range r.history {
		if b, ok := e.data.(proto.AppBlocked); ok && strings.HasPrefix(b.Key, "unit:") {
			t.Error("an app the user blocked was reported as new")
		}
	}
	r.stop()
	r = newRig(t, hotspot, dir) // the same session after a restart
	defer func() { r.stop() }()
	waitFor(t, "metering", metering(r))
	if r.verdictOfScope(t, ffScope) != Accept {
		t.Fatal("the session's choice was lost by a restart")
	}
	r.nm.switchTo(t, home)
	waitFor(t, "home", func() bool { return r.d.Status().Network.NMUUID == home.UUID })
	r.nm.switchTo(t, hotspot)
	waitFor(t, "metering again", metering(r))
	if r.verdictOfScope(t, ffScope) != Drop {
		t.Fatal("allow once outlived its session")
	}
}

func TestFlushFitsOneLine(t *testing.T) {
	apps := make([]proto.AppCounters, 2000)
	for i := range apps {
		apps[i] = proto.AppCounters{Key: "flatpak:" + strings.Repeat("x", 100), Kind: "flatpak", Name: strings.Repeat("x", 100), In: 1 << 50}
	}
	got := fitLine(apps)
	if len(got) == 0 || len(got) == len(apps) {
		t.Fatalf("%d apps kept", len(got))
	}
}
