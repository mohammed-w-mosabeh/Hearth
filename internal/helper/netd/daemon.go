package netd

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Daemon is Hissa's side of hearth-netd. While the current network is
// unmetered it holds no table, no tracker and no timer: it waits for a
// NetworkManager signal. While metered it counts per app and applies the
// network's profile (spec 5.6).
type Daemon struct {
	Engine   Engine
	NM       NetworkManager
	Policies *Policies
	// Controls holds the profiles and the pause; nil means neither.
	Controls *Controls
	// StatePath is /var/lib/hearth/netd/state.json.
	StatePath string
	// Ledger is what was used per day; nil keeps it beside StatePath.
	Ledger *Ledger
	// Holder makes background updates wait; nil only blocks them.
	Holder *Holder
	// CgroupRoot is the cgroup2 mount.
	CgroupRoot string
	Log        *slog.Logger
	Now        func() time.Time
	// Poll is how often counters are read while metered (5 s); Flush how
	// often a CountersFlush is sent and the state file written (1 min).
	Poll, Flush time.Duration
	// Retry is how often NetworkManager is looked for while it is not on
	// the bus (the only waiting done with a timer while unmetered).
	Retry time.Duration

	mu        sync.Mutex
	nm        NMNetwork
	nmOK      bool
	net       proto.Network
	state     string
	reason    string
	session   time.Time
	apps      map[uint32]*appState
	byKey     map[string]uint32 // non-resolving keys → id
	scopeApp  map[uint64]uint32 // cgroup id → app id
	nextID    uint32
	carry     map[string]proto.AppCounters // totals restored from state.json
	seenKeys  map[string]bool
	subs      map[chan event]struct{}
	tracker   *Tracker
	stopTrack context.CancelFunc
	policy    policy
	buckets   map[uint32]Verdict   // TargetUnknown and TargetFwd as installed
	closed    bool                 // the installed table is fail-closed
	sent      proto.NetworkChanged // the last one broadcast
	plan      proto.Plan
	holding   bool // updates wait; set together with net and policy
	changing  bool // evaluate is at work: DeferChanged follows NetworkChanged
	deferSent proto.DeferChanged
	booked    map[string]int64  // session totals already in the ledger
	once      map[string]string // actions chosen for this session only
	capped    map[string]string // key → the period whose cap blocks it
	capSent   map[string]bool   // CapEvents sent
	blockSent map[string]bool   // AppBlocked sent

	reqs     chan request
	initOnce sync.Once
}

type appState struct {
	key, kind, name string
	resolve         bool
	rel             string
	in, out, drop   uint64
	scopes          int
	essential       bool
	verdict         Verdict // as installed
}

type event struct {
	name string
	data any
}

type request struct {
	fn   func(ctx context.Context)
	done chan struct{}
}

// setup fills defaults; every exported method calls it, so the server may
// answer before Run starts.
func (d *Daemon) setup() { d.initOnce.Do(d.init) }

func (d *Daemon) init() {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Poll <= 0 {
		d.Poll = 5 * time.Second
	}
	if d.Flush <= 0 {
		d.Flush = time.Minute
	}
	if d.Retry <= 0 {
		d.Retry = 30 * time.Second
	}
	if d.Controls == nil {
		d.Controls = &Controls{Path: d.StatePath + ".control"}
	}
	if d.Ledger == nil {
		dir := filepath.Dir(d.StatePath)
		d.Ledger = &Ledger{Path: filepath.Join(dir, "usage.json"), DaysPath: filepath.Join(dir, "usage-days.json")}
	}
	d.policy, d.plan = compilePolicy(noProfile), noPlan
	d.capSent = map[string]bool{}
	d.buckets = map[uint32]Verdict{}
	d.state = proto.StateUnmetered
	d.subs = map[chan event]struct{}{}
	d.reqs = make(chan request)
	d.resetSession()
}

func (d *Daemon) resetSession() {
	d.apps = map[uint32]*appState{}
	d.byKey = map[string]uint32{}
	d.scopeApp = map[uint64]uint32{}
	d.nextID = 0
	d.carry = map[string]proto.AppCounters{}
	d.seenKeys = map[string]bool{}
	d.session = time.Time{}
	d.booked = map[string]int64{}
	d.once = map[string]string{}
	d.capped = map[string]string{}
	d.blockSent = map[string]bool{}
}

func (d *Daemon) ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// Run serves until ctx ends, then flushes, writes the state file and
// removes the table.
func (d *Daemon) Run(ctx context.Context) error {
	d.setup()
	if err := d.Policies.Load(); err != nil {
		d.Log.Warn("hissa: network memory", "err", err.Error())
	}
	if err := d.Controls.Load(); err != nil {
		d.Log.Warn("hissa: controls", "err", err.Error())
	}
	if err := d.Ledger.Load(); err != nil {
		d.Log.Warn("hissa: usage", "err", err.Error())
	}
	// A table left by an earlier run is removed (the state file holds the
	// counts), unless it may be a fail-closed one: that keeps blocking
	// until the first evaluate replaces or removes it.
	if !d.Controls.AnyClosed() {
		if err := d.Engine.Teardown(); err != nil {
			d.Log.Warn("hissa: remove old table", "err", err.Error())
		}
	}
	saved := d.loadState()
	if d.Holder != nil {
		d.Holder.Done = d.announceDefer
		hctx, stop := context.WithCancel(context.WithoutCancel(ctx))
		ended := make(chan struct{})
		go func() { d.Holder.Run(hctx); close(ended) }()
		defer func() { stop(); <-ended }()
	}

	var nmCh <-chan struct{}
	var retry <-chan time.Time
	connect := func() {
		ch, err := d.NM.Changes(ctx)
		if err != nil {
			d.mu.Lock()
			d.nmOK = false
			d.reason = "NetworkManager is not reachable"
			d.mu.Unlock()
			retry = time.After(d.Retry)
			nmCh = nil
			return
		}
		nmCh, retry = ch, nil
	}
	connect()
	d.evaluate(ctx, &saved)

	var poll, flush <-chan time.Time
	var pollT, flushT *time.Ticker
	var scopes <-chan ScopeEvent
	var again <-chan time.Time // the next try while degraded
	sync := func() {
		d.mu.Lock()
		metering := d.state == proto.StateMetering
		degraded := d.state == proto.StateDegraded
		tr := d.tracker
		d.mu.Unlock()
		switch {
		case metering && pollT == nil:
			pollT, flushT = time.NewTicker(d.Poll), time.NewTicker(d.Flush)
			poll, flush = pollT.C, flushT.C
		case !metering && pollT != nil:
			pollT.Stop()
			flushT.Stop()
			pollT, flushT, poll, flush = nil, nil, nil, nil
		}
		if !degraded {
			again = nil
		} else if again == nil {
			again = time.After(d.Retry)
		}
		scopes = nil
		if tr != nil {
			scopes = tr.Events()
		}
	}
	sync()
	for {
		select {
		case <-ctx.Done():
			d.shutdown()
			if pollT != nil {
				pollT.Stop()
				flushT.Stop()
			}
			return nil
		case _, ok := <-nmCh:
			if !ok {
				connect()
			}
			// Let a burst of property changes settle.
			time.Sleep(300 * time.Millisecond)
			d.evaluate(ctx, nil)
			sync()
		case <-retry:
			connect()
			d.evaluate(ctx, nil)
			sync()
		case ev, ok := <-scopes:
			if !ok {
				scopes = nil
				continue
			}
			d.scope(ev)
			sync()
		case <-again:
			again = nil
			d.evaluate(ctx, nil)
			sync()
		case <-poll:
			d.pollOrDegrade()
			sync()
		case <-flush:
			d.pollOrDegrade()
			d.flush("minute", false)
			sync()
		case r := <-d.reqs:
			r.fn(ctx)
			close(r.done)
			sync()
		}
	}
}

// do runs fn on the daemon's loop and waits. fn gets the loop's context:
// what it starts (the cgroup tracker) must outlive the call.
func (d *Daemon) do(ctx context.Context, fn func(ctx context.Context)) error {
	r := request{fn: fn, done: make(chan struct{})}
	select {
	case d.reqs <- r:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// evaluate reads NetworkManager, applies the policy and starts, keeps,
// restarts or stops metering. saved, on the first call, is the state file
// to resume from.
func (d *Daemon) evaluate(ctx context.Context, saved *savedState) {
	n, err := d.NM.Current(ctx)
	now := d.ts(d.Now())
	paused := d.Controls.Paused()
	d.mu.Lock()
	if err != nil && d.policy.closed && d.state != proto.StateUnmetered && !paused {
		// Fail-closed: not being able to ask NetworkManager (it restarts
		// on an upgrade) is no reason to stop blocking.
		d.nmOK = false
		d.reason = nmGone
		d.mu.Unlock()
		d.announce()
		return
	}
	if err != nil {
		d.nmOK = false
		n = NMNetwork{}
	} else {
		d.nmOK = true
	}
	oldNet, oldState := d.net, d.state
	d.nm = n
	since := oldNet.Since
	if !n.Connected || !oldNet.Connected || n.UUID != oldNet.NMUUID {
		since = now
	}
	d.mu.Unlock()
	if n.Connected {
		_ = d.Policies.Seen(n, now)
	}
	nw := Effective(n, d.Policies.Get(n.UUID), since)
	if !n.Connected && err == nil {
		nw.Since = ""
	}
	prof, _ := d.Controls.Profile(n.UUID)
	pol := compilePolicy(prof)
	plan := d.Controls.Plan(n.UUID)
	active := oldState == proto.StateMetering || oldState == proto.StateDegraded
	same := active && nw.Active && !paused && nw.NMUUID == oldNet.NMUUID && nw.Interface == oldNet.Interface

	switch {
	case same && oldState == proto.StateMetering && d.closed == pol.closed:
		d.mu.Lock()
		d.net, d.policy, d.plan, d.reason = nw, pol, plan, ""
		d.holdLocked(paused)
		caps := d.judgeLocked()
		d.mu.Unlock()
		d.applyVerdicts()
		d.sendAll(caps)
	case same:
		// Degraded on this network, or a new fail mode, which needs a new
		// table: start again, keeping the session.
		if oldState == proto.StateMetering {
			d.suspend()
		}
		d.mu.Lock()
		d.net, d.policy, d.plan = nw, pol, plan
		d.holdLocked(paused)
		d.mu.Unlock()
		d.startMetering(ctx, nil, true)
	default:
		switch oldState {
		case proto.StateMetering:
			if paused {
				d.stopMetering("pause", true)
			} else {
				d.stopMetering("network_change", true)
			}
		case proto.StateDegraded:
			d.flush("network_change", true)
		}
		// A degraded fail-closed table, or one left by an earlier run.
		if left := oldState == proto.StateDegraded || (saved != nil && err == nil); left && (paused || !nw.Active) {
			if err := d.Engine.Teardown(); err != nil {
				d.Log.Warn("hissa: remove table", "err", err.Error())
			}
		}
		d.mu.Lock()
		d.resetSession()
		d.net, d.policy, d.plan = nw, pol, plan
		d.holdLocked(paused)
		d.state = proto.StateUnmetered
		if nw.Active && paused {
			d.state = proto.StatePaused
		}
		d.reason = ""
		d.mu.Unlock()
		if nw.Active && !paused {
			d.startMetering(ctx, saved, false)
		} else {
			d.removeStateFile()
		}
	}
	d.mu.Lock()
	if !d.nmOK {
		d.reason = nmGone
	}
	d.mu.Unlock()
	d.announce()
	d.deferral()
}

// holdLocked decides whether updates wait. It is set in the same step as
// the network, so nobody who subscribes meanwhile hears that a metered
// network holds nothing. Without a network nothing changes: a hotspot that
// drops for a minute is no reason to let them go.
func (d *Daemon) holdLocked(paused bool) {
	d.changing = true
	if d.net.Connected {
		d.holding = d.policy.hold && d.net.Metered && !paused
	} else if paused {
		d.holding = false
	}
}

// deferral tells Holder and the subscribers what holdLocked decided.
func (d *Daemon) deferral() {
	d.mu.Lock()
	d.changing = false
	want, known := d.holding, d.net.Connected || d.Controls.Paused()
	d.mu.Unlock()
	if d.Holder != nil && known {
		d.Holder.Set(want)
	}
	d.announceDefer()
}

func (d *Daemon) deferLocked() proto.DeferChanged {
	out := proto.DeferChanged{Active: d.holding, Sources: []proto.DeferSource{}}
	if d.holding {
		out.NMUUID = d.net.NMUUID
	}
	for _, src := range []string{proto.SourceApt, proto.SourceSnap, proto.SourceSoftware, proto.SourceDocker} {
		state := ""
		switch {
		case src == proto.SourceApt || src == proto.SourceSnap:
			if d.Holder != nil {
				state = d.Holder.State(src)
			}
		case d.holding && d.verdictLocked(deferKeys[src][0]).Block:
			state = proto.DeferHeld
		case d.holding:
			state = proto.DeferFree
		}
		if state == "" || !d.holding && state != proto.DeferFailed {
			continue
		}
		out.Sources = append(out.Sources, proto.DeferSource{Source: src, State: state})
	}
	return out
}

// announceDefer broadcasts DeferChanged if anything in it changed.
func (d *Daemon) announceDefer() {
	d.mu.Lock()
	if d.changing {
		d.mu.Unlock()
		return
	}
	ev := d.deferLocked()
	same := ev.Active == d.deferSent.Active && ev.NMUUID == d.deferSent.NMUUID && slices.Equal(ev.Sources, d.deferSent.Sources)
	d.deferSent = ev
	d.mu.Unlock()
	if !same {
		d.broadcast("DeferChanged", ev)
	}
}

const nmGone = "NetworkManager is not reachable"

func (d *Daemon) changedLocked() proto.NetworkChanged {
	return proto.NetworkChanged{Network: d.net, State: d.state, Profile: d.policy.name, Paused: d.Controls.Paused(), Reason: d.reason}
}

// announce broadcasts NetworkChanged if anything in it changed.
func (d *Daemon) announce() {
	d.mu.Lock()
	ev := d.changedLocked()
	same := ev == d.sent
	d.sent = ev
	d.mu.Unlock()
	if !same {
		d.broadcast("NetworkChanged", ev)
	}
}

// wantLocked is what an app should get now. A scope that has no name yet
// gets the Unknown bucket's.
func (d *Daemon) wantLocked(a *appState) Verdict {
	switch {
	case a.essential:
		return Accept
	case a.resolve:
		return d.verdictLocked(UnknownKey)
	}
	return d.verdictLocked(a.key)
}

// verdictLocked is a key's verdict: its reached cap, the choice made for
// this session, or the profile.
func (d *Daemon) verdictLocked(key string) Verdict {
	r, _ := d.policy.rule(key)
	switch {
	case d.capped[key] != "":
		return Drop
	case d.once[key] == proto.ActionAllow:
		return Accept
	case d.once[key] == proto.ActionBlock:
		return Drop
	case r.Action == proto.ActionBlock:
		return Drop
	case r.Action == proto.ActionThrottle:
		return Limit(r.RateKB)
	}
	return Accept
}

// applyVerdicts brings every verdict chain in line with the profile.
func (d *Daemon) applyVerdicts() {
	type change struct {
		target uint32
		v      Verdict
	}
	var changes []change
	d.mu.Lock()
	if d.state != proto.StateMetering {
		d.mu.Unlock()
		return
	}
	for t, key := range map[uint32]string{TargetUnknown: UnknownKey, TargetFwd: ForwardedKey} {
		if v := d.verdictLocked(key); v != d.buckets[t] {
			changes = append(changes, change{t, v})
		}
	}
	for id, a := range d.apps {
		if id == TargetUnknown || id == TargetFwd {
			continue
		}
		if v := d.wantLocked(a); v != a.verdict {
			changes = append(changes, change{id, v})
		}
	}
	d.mu.Unlock()
	for _, c := range changes {
		if err := d.Engine.SetVerdict(c.target, c.v); err != nil {
			d.degrade("cannot change a rule: " + err.Error())
			return
		}
		d.mu.Lock()
		if c.target == TargetUnknown || c.target == TargetFwd {
			d.buckets[c.target] = c.v
		} else if a := d.apps[c.target]; a != nil {
			a.verdict = c.v
		}
		d.mu.Unlock()
	}
}

// suspend stops following cgroups and carries the counts over, so that
// startMetering can install a new table for the same session.
func (d *Daemon) suspend() {
	if err := d.poll(); err != nil {
		d.Log.Warn("hissa: last counter read", "err", err.Error())
	}
	d.mu.Lock()
	d.carryLocked()
	stop, tr := d.stopTrack, d.tracker
	d.tracker, d.stopTrack = nil, nil
	d.mu.Unlock()
	if stop != nil {
		stop()
		tr.Stop()
	}
}

// carryLocked moves the live counts to carry, before the table that holds
// them goes.
func (d *Daemon) carryLocked() {
	carry := map[string]proto.AppCounters{}
	for _, a := range d.totalsLocked() {
		carry[a.Key] = a
	}
	d.carry = carry
	d.apps, d.byKey, d.scopeApp = map[uint32]*appState{}, map[string]uint32{}, map[uint64]uint32{}
}

// startMetering follows the cgroups and installs the table. keep: a
// retry after a failure on the same network, so the session and its
// carried totals stay.
func (d *Daemon) startMetering(ctx context.Context, saved *savedState, keep bool) {
	d.mu.Lock()
	if !keep {
		d.resetSession()
		d.session = d.Now()
		if saved != nil && saved.Network.NMUUID == d.net.NMUUID && saved.Network.Metered {
			if t, err := time.Parse(time.RFC3339, saved.SessionStartedAt); err == nil {
				d.session = t
			}
			for k, c := range saved.Counters {
				if keyRE.MatchString(k) {
					d.carry[k] = proto.AppCounters{Key: k, In: max(c.In, 0), Out: max(c.Out, 0)}
					d.booked[k] = d.carry[k].In + d.carry[k].Out // the ledger has it
				}
			}
			for k, a := range saved.Once {
				if keyRE.MatchString(k) && (a == proto.ActionAllow || a == proto.ActionBlock) {
					d.once[k] = a
				}
			}
		}
	}
	d.apps, d.byKey, d.scopeApp, d.nextID = map[uint32]*appState{}, map[string]uint32{}, map[uint64]uint32{}, 0
	iface := d.net.Interface
	caps := d.judgeLocked() // a cap reached before still blocks
	d.mu.Unlock()

	tctx, cancel := context.WithCancel(ctx)
	tr := &Tracker{Root: d.CgroupRoot}
	found, err := tr.Start(tctx)
	if err != nil {
		cancel()
		d.degrade("cannot follow cgroups: " + err.Error())
		return
	}
	d.mu.Lock()
	for _, s := range found {
		d.attachLocked(s)
	}
	rs := Compile(iface, found, func(s Scope) uint32 { return d.scopeApp[s.ID] })
	rs.Closed = d.policy.closed
	d.buckets = map[uint32]Verdict{
		TargetUnknown: d.verdictLocked(UnknownKey),
		TargetFwd:     d.verdictLocked(ForwardedKey),
	}
	rs.Verdicts = map[uint32]Verdict{TargetUnknown: d.buckets[TargetUnknown], TargetFwd: d.buckets[TargetFwd]}
	for id, a := range d.apps {
		rs.Verdicts[id] = a.verdict
	}
	d.closed = rs.Closed
	d.tracker, d.stopTrack = tr, cancel
	d.mu.Unlock()
	if err := d.Engine.Install(rs); err != nil {
		d.degrade("cannot install the hissa table: " + err.Error())
		return
	}
	d.mu.Lock()
	d.state = proto.StateMetering
	d.reason = ""
	var first []*appState
	for _, a := range d.apps {
		if !a.resolve {
			first = append(first, a)
		}
	}
	d.mu.Unlock()
	for _, a := range first {
		d.seen(a.key, a.kind, a.name)
	}
	d.sendAll(caps)
	d.Log.Info("hissa: metering", "interface", iface, "scopes", len(rs.Scopes))
}

// attachLocked gives a scope its app id (a new one for a new key, or for
// every scope whose key is resolved later). d.mu is held.
func (d *Daemon) attachLocked(s Scope) (id uint32, isNewApp bool) {
	// An essential scope has an app id of its own, so one that only shares
	// its key does not share its verdict.
	essential := Essential(s.Rel)
	idKey := s.App.Key
	if essential {
		idKey = "essential " + idKey
	}
	if !s.App.Resolve {
		if id, ok := d.byKey[idKey]; ok {
			d.scopeApp[s.ID] = id
			d.apps[id].scopes++
			return id, false
		}
	}
	if d.nextID >= MaxAppID {
		return 0, false // counted as Unknown
	}
	d.nextID++
	id = d.nextID
	a := &appState{key: s.App.Key, kind: s.App.Kind, name: s.App.Name, resolve: s.App.Resolve, rel: s.Rel, scopes: 1, essential: essential}
	a.verdict = d.wantLocked(a)
	d.apps[id] = a
	if !s.App.Resolve {
		d.byKey[idKey] = id
	}
	d.scopeApp[s.ID] = id
	return id, true
}

// scope applies one tracker event to the table.
func (d *Daemon) scope(ev ScopeEvent) {
	d.mu.Lock()
	if d.state != proto.StateMetering {
		d.mu.Unlock()
		return
	}
	if ev.Gone {
		id, ok := d.scopeApp[ev.Scope.ID]
		delete(d.scopeApp, ev.Scope.ID)
		if ok && d.apps[id] != nil && d.apps[id].scopes > 0 {
			d.apps[id].scopes--
		}
		d.mu.Unlock()
		if ok {
			if err := d.Engine.RemoveScope(ev.Scope.ID); err != nil {
				d.Log.Warn("hissa: remove scope", "err", err.Error())
			}
		}
		return
	}
	if _, known := d.scopeApp[ev.Scope.ID]; known {
		d.mu.Unlock()
		return
	}
	id, isNew := d.attachLocked(ev.Scope)
	a := d.apps[id]
	d.mu.Unlock()
	if id == 0 {
		return
	}
	if isNew {
		if err := d.Engine.AddApp(id, a.verdict); err != nil {
			d.degrade("cannot add an app counter: " + err.Error())
			return
		}
	}
	if err := d.Engine.AddScope(RuleScope{Level: ev.Scope.Level, CgroupID: ev.Scope.ID, AppID: id, Rel: ev.Scope.Rel}); err != nil {
		d.Log.Warn("hissa: add scope", "err", err.Error())
		return
	}
	if isNew && !a.resolve {
		d.seen(a.key, a.kind, a.name)
	}
}

func (d *Daemon) seen(key, kind, name string) {
	d.mu.Lock()
	first := !d.seenKeys[key]
	d.seenKeys[key] = true
	d.mu.Unlock()
	if first {
		d.broadcast("UnitSeen", proto.UnitSeen{Key: key, Kind: kind, Name: name})
	}
}

// poll reads the counters; a terminal or session scope with traffic is
// named after its command.
func (d *Daemon) poll() error {
	c, err := d.Engine.Counters()
	if err != nil {
		return err
	}
	var named []*appState
	d.mu.Lock()
	for id, a := range d.apps {
		if id == 0 || id > MaxAppID {
			continue
		}
		a.in, a.out, a.drop = c[InCounter(id)], c[OutCounter(id)], c[DropCounter(id)]
		if a.resolve && a.in+a.out+a.drop > 0 {
			app := CommandApp(Comms(d.CgroupRoot, a.rel))
			a.key, a.kind, a.name, a.resolve = app.Key, app.Kind, app.Name, false
			named = append(named, a)
		}
	}
	d.carryCounters(c)
	evs := d.judgeLocked()
	d.mu.Unlock()
	for _, a := range named {
		d.seen(a.key, a.kind, a.name)
	}
	d.applyVerdicts() // a new name may have a rule, a cap may be reached
	d.sendAll(evs)
	return nil
}

func (d *Daemon) sendAll(evs []event) {
	for _, e := range evs {
		d.broadcast(e.name, e.data)
	}
}

// judgeLocked books what was counted since the last time in the ledger
// and decides which apps are over a cap. It returns the events to send.
func (d *Daemon) judgeLocked() []event {
	if d.session.IsZero() {
		return nil
	}
	now := d.Now()
	use := d.Ledger.at(d.net.NMUUID, now, d.plan.StartDay)
	totals := map[string]int64{}
	var evs []event
	for _, a := range d.totalsLocked() {
		totals[a.Key] = a.In + a.Out
		if _, own := d.policy.rule(a.Key); a.Blocked > 0 && !own && a.Action == proto.ActionBlock && d.once[a.Key] == "" && !d.blockSent[a.Key] {
			d.blockSent[a.Key] = true
			evs = append(evs, event{"AppBlocked", proto.AppBlocked{NMUUID: d.net.NMUUID, SessionStartedAt: d.ts(d.session),
				Key: a.Key, Kind: a.Kind, Name: a.Name}})
		}
	}
	for k := range d.booked {
		if _, ok := totals[k]; !ok {
			totals[k] = 0 // Unknown traffic that got its name
		}
	}
	for k, v := range totals {
		use.add(k, v-d.booked[k])
		d.booked[k] = v
	}
	capEvent := func(key, period, since string, used, capMB int64) (reached bool) {
		if capMB <= 0 || used < capMB*proto.NearPercent*10_000 {
			return false
		}
		level := proto.LevelNear
		if used >= capMB*1_000_000 {
			level = proto.LevelReached
		}
		id := strings.Join([]string{d.net.NMUUID, key, period, since, level, strconv.FormatInt(capMB, 10)}, "|")
		if !d.capSent[id] {
			if len(d.capSent) > 4096 {
				clear(d.capSent) // hearthd drops what it has seen
			}
			d.capSent[id] = true
			evs = append(evs, event{"CapEvent", proto.CapEvent{NMUUID: d.net.NMUUID, Key: key, Name: d.nameLocked(key), Period: period,
				Since: since, Level: level, Used: used, CapMB: capMB}})
		}
		return level == proto.LevelReached
	}
	clear(d.capped)
	for _, r := range d.policy.rules {
		day, cycle := use.app(r.Key)
		for _, c := range []struct {
			period, since string
			used, mb      int64
		}{
			{proto.PeriodCycle, use.cycleStart, cycle, r.CycleMB},
			{proto.PeriodDay, use.Day, day, r.DayMB},
			{proto.PeriodSession, d.ts(d.session), totals[r.Key], r.SessionMB},
		} {
			// The longest period that is over is the one worth telling.
			if capEvent(r.Key, c.period, c.since, c.used, c.mb) && d.capped[r.Key] == "" {
				d.capped[r.Key] = c.period
			}
		}
	}
	capEvent("", proto.PeriodCycle, use.cycleStart, use.total(), d.plan.CapMB)
	return evs
}

func (d *Daemon) nameLocked(key string) string {
	if key == "" {
		return truncate(d.net.Name, 128)
	}
	for _, a := range d.apps {
		if a.key == key && !a.resolve {
			return a.name
		}
	}
	return shortName(key)
}

func shortName(key string) string {
	if _, n, ok := strings.Cut(key, ":"); ok {
		return truncate(n, 128)
	}
	return key
}

func (d *Daemon) pollOrDegrade() {
	if err := d.poll(); err != nil {
		d.degrade("cannot read counters: " + err.Error())
	}
}

// live counters of the buckets that are not apps, kept in carry-free
// fields of their own.
func (d *Daemon) carryCounters(c map[string]uint64) {
	d.apps[0] = &appState{key: UnknownKey, kind: KindUnknown, name: "Unknown", in: c[CounterUnknownIn], out: c[CounterUnknownOut], drop: c[CounterUnknownDrop]}
	d.apps[MaxAppID+1] = &appState{key: ForwardedKey, kind: KindDocker, name: "Containers and VMs (forwarded)",
		in: c[CounterFwdIn], out: c[CounterFwdOut], drop: c[CounterFwdDrop]}
}

// totalsLocked sums the session per key: live counters plus what was
// carried over from before a restart. Apps still waiting for a name are
// listed under Unknown until they have one.
func (d *Daemon) totalsLocked() []proto.AppCounters {
	m := map[string]*proto.AppCounters{}
	use := d.Ledger.nets[d.net.NMUUID]
	add := func(key, kind, name string, in, out, blocked int64, scopes int) {
		c := m[key]
		if c == nil {
			r, _ := d.policy.rule(key)
			c = &proto.AppCounters{Key: key, Kind: kind, Name: name, Action: r.Action, Capped: d.capped[key]}
			if a := d.once[key]; a != "" {
				c.Action, c.Once = a, true
			}
			if use != nil {
				c.Day, c.Cycle = use.app(key)
			}
			m[key] = c
		}
		c.Blocked += blocked
		c.In += in
		c.Out += out
		c.Scopes += scopes
	}
	for _, a := range d.apps {
		key, kind, name := a.key, a.kind, a.name
		if a.resolve {
			key, kind, name = UnknownKey, KindUnknown, "Unknown"
		}
		add(key, kind, name, i64(a.in), i64(a.out), i64(a.drop), a.scopes)
		if a.essential {
			m[key].Action, m[key].Capped, m[key].Once = proto.ActionEssential, "", false
		}
	}
	for k, c := range d.carry {
		kind, _, _ := strings.Cut(k, ":")
		if k == UnknownKey {
			kind = KindUnknown
		}
		name := shortName(k)
		if prev, ok := m[k]; ok {
			name = prev.Name
		}
		add(k, kind, truncate(name, 128), c.In, c.Out, c.Blocked, 0)
	}
	out := make([]proto.AppCounters, 0, len(m))
	for _, c := range m {
		if c.In+c.Out+c.Blocked == 0 && c.Scopes == 0 {
			continue
		}
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		ti, tj := out[i].In+out[i].Out, out[j].In+out[j].Out
		if ti != tj {
			return ti > tj
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// flush sends the session's totals and writes the state file.
func (d *Daemon) flush(reason string, ended bool) {
	d.mu.Lock()
	if d.session.IsZero() {
		d.mu.Unlock()
		return
	}
	f := d.flushLocked(reason)
	f.Ended = ended
	st := savedState{Network: savedNetwork{NMUUID: d.net.NMUUID, Metered: !ended, Since: d.net.Since},
		SessionStartedAt: f.SessionStartedAt, Counters: map[string]savedCounter{}, Once: maps.Clone(d.once)}
	for _, a := range f.Apps {
		st.Counters[a.Key] = savedCounter{In: a.In, Out: a.Out}
	}
	f.Apps = fitLine(f.Apps)
	d.mu.Unlock()
	// The ledger before the state file, which says what is booked in it.
	if err := d.Ledger.Save(); err != nil {
		d.Log.Warn("hissa: usage", "err", err.Error())
	}
	// The state file first: a subscriber that sees the flush can rely on it.
	if ended {
		d.removeStateFile()
	} else if err := d.writeState(st); err != nil {
		d.Log.Warn("hissa: state file", "err", err.Error())
	}
	d.broadcast("CountersFlush", f)
}

func (d *Daemon) flushLocked(reason string) proto.CountersFlush {
	f := proto.CountersFlush{NMUUID: d.net.NMUUID, SessionStartedAt: d.ts(d.session), At: d.ts(d.Now()), Reason: reason, Apps: d.totalsLocked()}
	if use := d.Ledger.nets[d.net.NMUUID]; use != nil {
		f.Cycle, f.CycleStart = use.total(), use.cycleStart
	}
	return f
}

// fitLine drops the least busy apps until the list fits a protocol line.
// Totals are cumulative, so one that is left out now loses nothing.
func fitLine(apps []proto.AppCounters) []proto.AppCounters {
	size := 0
	for i, a := range apps {
		b, err := json.Marshal(a)
		if size += len(b) + 1; err != nil || size > proto.MaxLine-4096 {
			return apps[:i]
		}
	}
	return apps
}

// stopMetering ends the session: last counts, flush, table removed.
func (d *Daemon) stopMetering(reason string, ended bool) {
	if err := d.poll(); err != nil {
		d.Log.Warn("hissa: last counter read", "err", err.Error())
	}
	d.flush(reason, ended)
	d.mu.Lock()
	stop := d.stopTrack
	tr := d.tracker
	d.tracker, d.stopTrack = nil, nil
	d.state = proto.StateUnmetered
	d.mu.Unlock()
	if stop != nil {
		stop()
		tr.Stop()
	}
	if err := d.Engine.Teardown(); err != nil {
		d.Log.Warn("hissa: remove table", "err", err.Error())
	}
}

// degrade removes the table (fail-open: nothing is blocked because
// counting failed) and reports why. Under a fail-closed profile the table
// stays as it is and keeps blocking.
func (d *Daemon) degrade(reason string) {
	d.Log.Error("hissa: degraded", "reason", reason)
	d.mu.Lock()
	// What was counted so far survives the table.
	d.carryLocked()
	stop, tr := d.stopTrack, d.tracker
	d.tracker, d.stopTrack = nil, nil
	d.state = proto.StateDegraded
	d.reason = truncate(reason, 256)
	keep := d.policy.closed
	d.mu.Unlock()
	if stop != nil {
		stop()
		tr.Stop()
	}
	if !keep {
		_ = d.Engine.Teardown()
	}
	d.announce()
}

func (d *Daemon) shutdown() {
	d.mu.Lock()
	metering := d.state == proto.StateMetering
	d.mu.Unlock()
	if metering {
		// The session goes on after a restart: state.json keeps it.
		d.stopMetering("stop", false)
	}
	d.mu.Lock()
	for ch := range d.subs {
		close(ch)
		delete(d.subs, ch)
	}
	d.mu.Unlock()
}

// broadcast sends an event to every subscriber; one that cannot keep up
// is dropped (it reconnects, and flushes are cumulative, so nothing is
// lost).
func (d *Daemon) broadcast(name string, data any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for ch := range d.subs {
		select {
		case ch <- event{name, data}:
		default:
			close(ch)
			delete(d.subs, ch)
		}
	}
}

// Status answers GetStatus.
func (d *Daemon) Status() proto.GetStatusResult {
	d.setup()
	left, _ := d.Engine.Present() // a degraded fail-closed table may remain
	d.mu.Lock()
	defer d.mu.Unlock()
	r := proto.GetStatusResult{Network: d.net, State: d.state, Reason: d.reason, NetworkManager: d.nmOK,
		Profile: d.policy.name, Paused: d.Controls.Paused(),
		TablePresent: left, SessionStartedAt: d.ts(d.session)}
	if d.state == proto.StateMetering {
		for _, a := range d.totalsLocked() {
			r.In += a.In
			r.Out += a.Out
		}
	}
	return r
}

// Apps answers ListApps.
func (d *Daemon) Apps() proto.ListAppsResult {
	d.setup()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state != proto.StateMetering {
		return proto.ListAppsResult{Apps: []proto.AppCounters{}}
	}
	return proto.ListAppsResult{SessionStartedAt: d.ts(d.session), Apps: fitLine(d.totalsLocked())}
}

// SetPolicy answers SetNetworkPolicy.
func (d *Daemon) SetPolicy(ctx context.Context, uuid, policy string) (proto.SetNetworkPolicyResult, error) {
	d.setup()
	d.mu.Lock()
	cur := d.nm
	d.mu.Unlock()
	if err := d.Policies.Set(uuid, policy, cur, d.ts(d.Now())); err != nil {
		return proto.SetNetworkPolicyResult{}, proto.Errorf(proto.CodeBadArgs, "%s", err.Error())
	}
	value := map[string]string{proto.PolicyAuto: "unknown", proto.PolicyAlways: "yes", proto.PolicyNever: "no", proto.PolicyWatch: "unknown"}[policy]
	nmErr := d.NM.SetMetered(ctx, uuid, value)
	if nmErr != nil {
		d.Log.Warn("hissa: set connection.metered", "err", nmErr.Error())
	}
	if err := d.do(ctx, func(ctx context.Context) { d.evaluate(ctx, nil) }); err != nil {
		return proto.SetNetworkPolicyResult{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	cur2 := d.net
	if cur2.NMUUID != uuid {
		cur2 = proto.Network{}
	}
	return proto.SetNetworkPolicyResult{NMUUID: uuid, Policy: policy, NMUpdated: nmErr == nil, Current: cur2}, nil
}

// SetProfile answers SetProfile.
func (d *Daemon) SetProfile(ctx context.Context, uuid string, p proto.Profile, plan proto.Plan) (bool, error) {
	d.setup()
	if err := d.Controls.SetProfile(uuid, p, plan); err != nil {
		return false, err
	}
	return d.reapply(ctx, uuid)
}

// SetRule answers SetRule.
func (d *Daemon) SetRule(ctx context.Context, uuid, key, action string) (bool, error) {
	d.setup()
	if err := d.Controls.SetRule(uuid, key, action); err != nil {
		return false, err
	}
	return d.reapply(ctx, uuid)
}

// SetOnce answers SetRule for the current session only.
func (d *Daemon) SetOnce(ctx context.Context, uuid, key, action string) (bool, error) {
	d.setup()
	if !keyRE.MatchString(key) {
		return false, proto.Errorf(proto.CodeBadArgs, "bad app key")
	}
	var err error
	if derr := d.do(ctx, func(context.Context) {
		d.mu.Lock()
		if d.session.IsZero() || d.net.NMUUID != uuid {
			d.mu.Unlock()
			err = proto.Errorf(proto.CodeBadArgs, "the network has no session now")
			return
		}
		switch {
		case action == proto.ActionDefault:
			delete(d.once, key)
		case d.once[key] == "" && len(d.once) >= proto.MaxRules:
			d.mu.Unlock()
			err = proto.Errorf(proto.CodeBadArgs, "more than %d choices for one session", proto.MaxRules)
			return
		default:
			d.once[key] = action
		}
		d.mu.Unlock()
		d.applyVerdicts()
		d.flush("rule", false)
		d.announceDefer()
	}); derr != nil {
		return false, derr
	}
	if err != nil {
		return false, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state == proto.StateMetering, nil
}

// reapply evaluates again and says whether uuid's profile is in force.
func (d *Daemon) reapply(ctx context.Context, uuid string) (bool, error) {
	if err := d.do(ctx, func(ctx context.Context) { d.evaluate(ctx, nil) }); err != nil {
		return false, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state == proto.StateMetering && d.net.NMUUID == uuid, nil
}

// SetPaused answers PauseHissa and ResumeHissa.
func (d *Daemon) SetPaused(ctx context.Context, v bool) (proto.PauseResult, error) {
	d.setup()
	if err := d.Controls.SetPaused(v); err != nil {
		return proto.PauseResult{}, err
	}
	if err := d.do(ctx, func(ctx context.Context) { d.evaluate(ctx, nil) }); err != nil {
		return proto.PauseResult{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return proto.PauseResult{Paused: d.Controls.Paused(), State: d.state}, nil
}

// Stream serves a subscriber: the current network and counts first,
// then every event until the subscriber or the daemon goes.
func (d *Daemon) Stream(ctx context.Context, emit func(string, any) bool) {
	d.setup()
	ch := make(chan event, 64)
	d.mu.Lock()
	d.subs[ch] = struct{}{}
	first := []event{{"NetworkChanged", d.changedLocked()}, {"DeferChanged", d.deferLocked()}}
	if d.state == proto.StateMetering {
		f := d.flushLocked("subscribe")
		f.Apps = fitLine(f.Apps)
		first = append(first, event{"CountersFlush", f})
	}
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if _, ok := d.subs[ch]; ok {
			delete(d.subs, ch)
			close(ch)
		}
		d.mu.Unlock()
	}()
	for _, e := range first {
		if !emit(e.name, e.data) {
			return
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-ch:
			if !ok || !emit(e.name, e.data) {
				return
			}
		}
	}
}

// savedState is state.json (spec section 7).
type savedState struct {
	Network          savedNetwork            `json:"network"`
	SessionStartedAt string                  `json:"session_started_at"`
	Counters         map[string]savedCounter `json:"counters"`
	Once             map[string]string       `json:"once,omitempty"`
}

type savedNetwork struct {
	NMUUID  string `json:"nm_uuid"`
	Metered bool   `json:"metered"` // a session was open
	Since   string `json:"since"`
}

type savedCounter struct {
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

func (d *Daemon) loadState() savedState {
	var s savedState
	b, err := os.ReadFile(d.StatePath)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.Log.Warn("hissa: state file", "err", err.Error())
		}
		return s
	}
	if len(b) > 1<<20 || json.Unmarshal(b, &s) != nil || !uuidRE.MatchString(s.Network.NMUUID) {
		d.Log.Warn("hissa: state file unreadable; starting a new session")
		return savedState{}
	}
	if len(s.Counters) > 4096 {
		keys := make([]string, 0, len(s.Counters))
		for k := range s.Counters {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys[4096:] {
			delete(s.Counters, k)
		}
	}
	return s
}

func (d *Daemon) writeState(s savedState) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeAtomic(d.StatePath, append(b, '\n'))
}

func (d *Daemon) removeStateFile() {
	if err := os.Remove(d.StatePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		d.Log.Warn("hissa: state file", "err", err.Error())
	}
}

// i64 converts a byte counter for the wire, saturating.
func i64(u uint64) int64 {
	if u > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(u) // #nosec G115 -- checked above
}
