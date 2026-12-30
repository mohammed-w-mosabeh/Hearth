package hissa

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Topic is the WebSocket topic live updates go to.
const Topic = "hissa"

// SparkPoints is how many flushes (minutes) of history each app keeps in
// memory for the Apps screen's sparklines.
const SparkPoints = 60

// Netd is the part of the helper client the service uses.
type Netd interface {
	Call(ctx context.Context, cmd string, args, result any) error
	Subscribe(ctx context.Context, fn func(name string, data json.RawMessage)) error
}

// Publisher is hearthd's WebSocket hub.
type Publisher interface {
	Publish(topic string, data any) error
}

// Service follows hearth-netd and keeps Hissa's state for the API.
type Service struct {
	Netd  Netd
	Store *Store
	Pub   Publisher
	// Containers lists Docker containers as short id (12 hex) → name,
	// through Hearth's Docker module; nil when there is none.
	Containers func(ctx context.Context) (map[string]string, error)
	// Notify sends an alert through Hearth's channels; nil sends none.
	Notify func(ctx context.Context, summary, body, severity string) error
	// Gateway is the router's address on an interface, the zero Addr without
	// one; nil when it cannot be read.
	Gateway func(iface string) netip.Addr
	// BlockedWait is how long blocked apps wait to be told together
	// (default 20 s).
	BlockedWait time.Duration
	// Actions runs the downloads that waited; Session is the user's bus, for
	// Sayl; Flatpak updates the user's Flatpak apps. Each may be nil.
	Actions Runner
	Session func(ctx context.Context) (dbusx.Bus, func(), error)
	Flatpak func(ctx context.Context) error
	Log     *slog.Logger
	Now     func() time.Time
	// Backoff bounds the wait between reconnects (default 1 s to 60 s).
	MinBackoff, MaxBackoff time.Duration

	pushMu    sync.Mutex // one SetProfile at a time (profiles.go)
	mu        sync.Mutex
	connected bool
	reason    string // why not connected: a proto error code
	status    proto.NetworkChanged
	session   string
	live      map[string]FlushApp // the current session's totals by mapped key
	spark     map[string][]int64
	part      map[string]int64 // counted since the last minute flush
	cycle     int64
	cycleFrom string
	notices   chan notice
	names     map[string]string // docker id12 → name
	namesAt   time.Time
	deferral  deferState
	pushed    string // the network whose profile this connection was sent
}

// Status is GET /api/v1/hissa/status.
type Status struct {
	Available        bool          `json:"available"`
	Unavailable      string        `json:"unavailable,omitempty"` // proto error code
	Network          proto.Network `json:"network"`
	State            string        `json:"state"`
	Reason           string        `json:"reason,omitempty"`
	SessionStartedAt string        `json:"session_started_at,omitempty"`
	Paused           bool          `json:"paused"`
	Profile          string        `json:"profile"`
	// ModeProfile is the profile a mode uses in place of the networks' own.
	ModeProfile string `json:"mode_profile,omitempty"`
	Session     Usage  `json:"session"`
	Today       Usage  `json:"today"`
	// Cycle is the network's bytes in the billing cycle since CycleStart.
	Cycle      int64  `json:"cycle"`
	CycleStart string `json:"cycle_start,omitempty"`
}

// App is one row of GET /api/v1/hissa/apps.
type App struct {
	Key     string  `json:"key"`
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Session Usage   `json:"session"`
	Today   Usage   `json:"today"`
	Spark   []int64 `json:"spark"`
	// Action and Blocked are set for apps of the current session.
	Action  string `json:"action,omitempty"`
	Blocked int64  `json:"blocked,omitempty"`
	// Day and Cycle are bytes both ways on the current network, which its
	// caps count; Capped is the period whose cap blocks it now.
	Day    int64  `json:"day,omitempty"`
	Cycle  int64  `json:"cycle,omitempty"`
	Capped string `json:"capped,omitempty"`
	// Once: the action holds for this session only.
	Once bool `json:"once,omitempty"`
}

// Live is what Topic carries: the status after every event, and the
// apps after every flush.
type Live struct {
	Status Status `json:"status"`
	Apps   []App  `json:"apps,omitempty"`
	// Deferred: the waiting list changed.
	Deferred bool `json:"deferred,omitempty"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Run subscribes to hearth-netd until ctx ends, reconnecting with
// backoff. While netd is not installed, not running or not permitted
// (hearthd's user is not in group hearth), it only retries.
func (s *Service) Run(ctx context.Context) {
	minB, maxB := s.MinBackoff, s.MaxBackoff
	if minB <= 0 {
		minB = time.Second
	}
	if maxB <= 0 {
		maxB = time.Minute
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	if s.Notify != nil {
		wg.Go(func() { s.notifier(ctx) })
	}
	wg.Go(func() { s.releaser(ctx) })
	wait := minB
	for {
		start := time.Now()
		err := s.Netd.Subscribe(ctx, s.handle)
		if ctx.Err() != nil {
			return
		}
		code := proto.CodeInternal
		var pe *proto.Error
		if errors.As(err, &pe) {
			code = pe.Code
		}
		s.mu.Lock()
		was := s.connected
		s.connected, s.reason, s.pushed, s.deferral.settled = false, code, "", false
		s.mu.Unlock()
		if was {
			s.log().Warn("hissa: lost hearth-netd", "err", errString(err))
			s.publish(false)
		}
		if time.Since(start) > maxB {
			wait = minB
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, maxB)
	}
}

func errString(err error) string {
	if err == nil {
		return "stream ended"
	}
	return err.Error()
}

func (s *Service) handle(name string, data json.RawMessage) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.mu.Lock()
	s.connected, s.reason = true, ""
	s.mu.Unlock()
	switch name {
	case "NetworkChanged":
		var ev proto.NetworkChanged
		if proto.DecodeStrict(data, &ev) != nil {
			return
		}
		s.mu.Lock()
		// An unmetered network holds nothing, so no DeferChanged need follow.
		same := ev.Network.NMUUID == s.status.Network.NMUUID && ev.Network.Since == s.status.Network.Since
		s.deferral.settled = !ev.Network.Metered || same && s.deferral.settled
		s.status = ev
		s.mu.Unlock()
		s.maybeRelease()
		if ev.Network.Connected && ev.Network.NMUUID != "" {
			if _, err := s.Store.SaveNetwork(ctx, ev.Network, s.now()); err != nil {
				s.log().Warn("hissa: save network", "err", err.Error())
			}
			s.networkSeen(ctx, ev.Network)
			s.lookForTether(ctx, ev.Network)
			s.syncProfile(ctx, ev.Network.NMUUID)
		}
		s.publish(false)
	case "UnitSeen":
		var ev proto.UnitSeen
		if proto.DecodeStrict(data, &ev) != nil {
			return
		}
		if dockerIDRE.MatchString(ev.Key) {
			s.newContainer(ctx, strings.TrimPrefix(ev.Key, "docker:"))
		}
		a := s.mapApps(ctx, []proto.AppCounters{{Key: ev.Key, Kind: ev.Kind, Name: ev.Name}})
		if len(a) == 1 {
			if _, err := s.Store.SaveApp(ctx, a[0].Key, a[0].Kind, a[0].Name, s.now()); err != nil {
				s.log().Warn("hissa: save app", "err", err.Error())
			}
		}
	case "CountersFlush":
		var f proto.CountersFlush
		if proto.DecodeStrict(data, &f) != nil {
			return
		}
		s.flush(ctx, f)
		s.pauseSayl(ctx)
	case "DeferChanged":
		var ev proto.DeferChanged
		if proto.DecodeStrict(data, &ev) != nil {
			return
		}
		s.deferChanged(ctx, ev)
	case "CapEvent":
		var ev proto.CapEvent
		if proto.DecodeStrict(data, &ev) != nil {
			return
		}
		if ev.Key != "" {
			ev.Key, ev.Name = s.mapKey(ctx, ev.Key, ev.Name)
		}
		s.capHit(ctx, ev)
	case "AppBlocked":
		var ev proto.AppBlocked
		if proto.DecodeStrict(data, &ev) != nil {
			return
		}
		ev.Key, ev.Name = s.mapKey(ctx, ev.Key, ev.Name)
		s.appBlocked(ctx, ev)
	}
}

func (s *Service) mapKey(ctx context.Context, key, name string) (string, string) {
	a := s.mapApps(ctx, []proto.AppCounters{{Key: key, Name: name}})[0]
	return a.Key, a.Name
}

// syncProfile sends a network's profile when it becomes the current one on
// this connection, so netd has what hearth.db says even after changes it
// missed.
func (s *Service) syncProfile(ctx context.Context, uuid string) {
	s.mu.Lock()
	done := s.pushed == uuid
	s.mu.Unlock()
	if done || !s.push(ctx, uuid) {
		return
	}
	s.mu.Lock()
	s.pushed = uuid
	s.mu.Unlock()
}

// newContainer sends the profile again when a container starts that a rule
// names: netd knows containers by id only.
func (s *Service) newContainer(ctx context.Context, id string) {
	s.mu.Lock()
	uuid := s.status.Network.NMUUID
	if _, known := s.names[id]; !known {
		s.names = nil // read again
	}
	s.mu.Unlock()
	name := s.containerNames(ctx)[id]
	if name == "" || uuid == "" {
		return
	}
	p, has, err := s.Store.networkProfile(ctx, uuid)
	if err != nil || !has {
		return
	}
	for _, r := range p.Rules {
		if r.Key == "docker:"+name {
			s.push(ctx, uuid)
			return
		}
	}
}

func (s *Service) flush(ctx context.Context, f proto.CountersFlush) {
	apps := s.mapApps(ctx, f.Apps)
	at, err := time.Parse(time.RFC3339, f.At)
	if err != nil {
		at = s.now()
	}
	day := at.Local().Format(time.DateOnly)
	deltas, err := s.Store.ApplyFlush(ctx, f.NMUUID, f.SessionStartedAt, f.At, f.Ended, apps, day, s.now())
	if err != nil {
		// The totals stay in netd's memory and state file; the next flush
		// carries them again.
		s.log().Warn("hissa: store flush", "err", err.Error())
	}
	s.mu.Lock()
	if s.session != f.SessionStartedAt {
		s.session, s.spark, s.part = f.SessionStartedAt, map[string][]int64{}, map[string]int64{}
	}
	s.live = map[string]FlushApp{}
	if !f.Ended {
		for _, a := range apps {
			s.live[a.Key] = a
		}
	}
	if f.Reason != "subscribe" {
		for _, a := range apps {
			d := deltas[a.Key]
			// A flush after a changed rule comes between two minutes.
			s.part[a.Key] += d.In + d.Out
			if f.Reason != "rule" {
				s.spark[a.Key] = appendSpark(s.spark[a.Key], s.part[a.Key])
				delete(s.part, a.Key)
			}
		}
	}
	s.cycle, s.cycleFrom = f.Cycle, f.CycleStart
	if f.Ended {
		s.session, s.spark, s.part = "", map[string][]int64{}, map[string]int64{}
	}
	s.mu.Unlock()
	s.reconcileCaps(ctx, f, apps, day)
	s.publish(true)
}

func appendSpark(p []int64, v int64) []int64 {
	p = append(p, v)
	if len(p) > SparkPoints {
		p = p[len(p)-SparkPoints:]
	}
	return p
}

var (
	keyRE      = lazyre.New(proto.AppKeyPattern)
	dockerIDRE = lazyre.New(`^docker:[0-9a-f]{12}$`)
)

// mapApps names Docker containers (docker:<id12> → docker:<name>, so a
// recreated container keeps its usage) and merges keys that meet.
func (s *Service) mapApps(ctx context.Context, in []proto.AppCounters) []FlushApp {
	var names map[string]string
	for _, a := range in {
		if dockerIDRE.MatchString(a.Key) {
			names = s.containerNames(ctx)
			break
		}
	}
	byKey := map[string]*FlushApp{}
	var order []string
	for _, a := range in {
		key, name := a.Key, a.Name
		if dockerIDRE.MatchString(key) {
			if n := names[strings.TrimPrefix(key, "docker:")]; n != "" && keyRE.MatchString("docker:"+n) {
				key, name = "docker:"+n, n
			}
		}
		if b, ok := byKey[key]; ok {
			b.Blocked += a.Blocked
			b.In += a.In
			b.Out += a.Out
			b.Day += a.Day
			b.Cycle += a.Cycle
			b.Capped = cmp.Or(b.Capped, a.Capped)
			b.Once = b.Once || a.Once
			continue
		}
		byKey[key] = &FlushApp{Key: key, Kind: a.Kind, Name: name, In: a.In, Out: a.Out, Action: a.Action, Blocked: a.Blocked,
			Day: a.Day, Cycle: a.Cycle, Capped: a.Capped, Once: a.Once}
		order = append(order, key)
	}
	out := make([]FlushApp, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	return out
}

// containerNames is cached for a minute: a flush comes once a minute.
func (s *Service) containerNames(ctx context.Context) map[string]string {
	if s.Containers == nil {
		return nil
	}
	s.mu.Lock()
	if s.names != nil && s.now().Sub(s.namesAt) < time.Minute {
		n := s.names
		s.mu.Unlock()
		return n
	}
	s.mu.Unlock()
	n, err := s.Containers(ctx)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	s.names, s.namesAt = n, s.now()
	s.mu.Unlock()
	return n
}

func (s *Service) publish(withApps bool) {
	if s.Pub == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	l := Live{Status: s.Status(ctx)}
	if withApps {
		l.Apps = s.Apps(ctx)
	}
	_ = s.Pub.Publish(Topic, l)
}

func (s *Service) publishDeferred() {
	if s.Pub == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.Pub.Publish(Topic, Live{Status: s.Status(ctx), Deferred: true})
}

// Status is the status strip's data, from the subscription's last events
// and today's usage in hearth.db.
func (s *Service) Status(ctx context.Context) Status {
	s.mu.Lock()
	st := Status{Available: s.connected, Unavailable: s.reason, Network: s.status.Network, State: s.status.State,
		Reason: s.status.Reason, SessionStartedAt: s.session,
		Paused: s.status.Paused, Profile: s.status.Profile, Cycle: s.cycle, CycleStart: s.cycleFrom}
	for _, a := range s.live {
		st.Session.In += a.In
		st.Session.Out += a.Out
	}
	s.mu.Unlock()
	if !st.Available {
		st.Network, st.State, st.Reason, st.SessionStartedAt, st.Session = proto.Network{}, "", "", "", Usage{}
		st.Paused, st.Profile, st.Cycle, st.CycleStart = false, "", 0, ""
		if st.Unavailable == "" {
			st.Unavailable = proto.CodeUnavailable
		}
	}
	if st.State == "" {
		st.State = proto.StateUnmetered
	}
	if name, err := s.ModeProfileName(ctx); err == nil && st.Network.Policy != proto.PolicyWatch {
		st.ModeProfile = name
	}
	if st.Network.NMUUID != "" {
		if u, err := s.Store.NetworkDay(ctx, st.Network.NMUUID, s.now().Format(time.DateOnly)); err == nil {
			st.Today = u
		}
	}
	return st
}

// Apps merges the current session's totals with today's usage, busiest
// first.
func (s *Service) Apps(ctx context.Context) []App {
	today, names, err := s.Store.Day(ctx, s.now().Format(time.DateOnly))
	if err != nil {
		s.log().Warn("hissa: today", "err", err.Error())
	}
	rows := map[string]*App{}
	for k, u := range today {
		rows[k] = &App{Key: k, Kind: names[k][0], Name: names[k][1], Today: u, Spark: []int64{}}
	}
	s.mu.Lock()
	for k, a := range s.live {
		r, ok := rows[k]
		if !ok {
			r = &App{Key: k, Kind: a.Kind, Name: a.Name, Spark: []int64{}}
			rows[k] = r
		}
		r.Session = Usage{In: a.In, Out: a.Out}
		r.Action, r.Blocked = a.Action, a.Blocked
		r.Day, r.Cycle, r.Capped, r.Once = a.Day, a.Cycle, a.Capped, a.Once
		if a.Name != "" {
			r.Name = a.Name
		}
	}
	for k, p := range s.spark {
		if r, ok := rows[k]; ok {
			r.Spark = append([]int64(nil), p...)
		}
	}
	s.mu.Unlock()
	out := make([]App, 0, len(rows))
	for _, r := range rows {
		if r.Name == "" {
			r.Name = r.Key
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		ti := out[i].Session.In + out[i].Session.Out + out[i].Today.In + out[i].Today.Out
		tj := out[j].Session.In + out[j].Session.Out + out[j].Today.In + out[j].Today.Out
		if ti != tj {
			return ti > tj
		}
		return out[i].Key < out[j].Key
	})
	return out
}
