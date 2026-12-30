package homepage

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// States of a service, each with a shape and a word in the UI.
const (
	StateUp      = "up"
	StateSlow    = "slow"
	StateLogin   = "login"   // asks for a password
	StateWarn    = "warn"    // answers, but its certificate is not in order
	StateDown    = "down"    // the host is there, the service is not
	StateOffline = "offline" // nothing on the host answers
	StateStopped = "stopped" // its container does not run
)

// Bad reports whether a state means that the service cannot be used.
func Bad(state string) bool {
	return state == StateDown || state == StateOffline || state == StateStopped
}

// Status is a service's last check.
type Status struct {
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"` // a fail… constant
	Code        int    `json:"code,omitempty"`
	LatencyMs   int64  `json:"latency_ms"`
	URL         string `json:"url,omitempty"` // the address that answered
	Redirect    string `json:"redirect,omitempty"`
	Helper      string `json:"helper,omitempty"`       // the helper that is down as well
	CertExpires int64  `json:"cert_expires,omitempty"` // Unix ms, once it is near or past
	Since       int64  `json:"since"`                  // Unix ms: in this state since, as far as this run knows
	Time        int64  `json:"time"`                   // Unix ms
}

// ContainerState is what the Launcher needs to know of a container.
type ContainerState struct {
	ID     string
	State  string // running, exited, restarting, ...
	Health string
	Status string // Docker's text, "Exited (137) 2 hours ago"
	Ports  []ContainerPort
	Image  string
	// ImageID is what Newer names.
	ImageID string
	// Of its labels only the few in labels.go.
	Project string
	Labels  Labelled
}

// ContainerPort is a TCP port of a container; Public is 0 if not published.
type ContainerPort struct {
	IP              string
	Private, Public int
}

// CheckerConfig says what a Checker works with.
type CheckerConfig struct {
	DB  Store
	Pub Publisher
	Log *slog.Logger
	// Dialer defaults to the system's network.
	Dialer *Dialer
	// Containers lists all containers by name. It is asked only when a
	// service with a container does not answer.
	Containers func(ctx context.Context) (map[string]ContainerState, error)
	// Down is told how the services with an alert are, by name: 1 is down, 0
	// is not. It hears nothing until each of them has been looked at.
	Down func(ctx context.Context, now time.Time, down map[string]float64)
	// CertChanged is told which services show another certificate than the
	// one the user accepted, by name.
	CertChanged func(ctx context.Context, now time.Time, changed map[string]float64)
	// Network describes the machine's own addresses; a change means the
	// network changed. Online tells whether there is any but loopback.
	Network func() (id string, online bool)
}

// Checker checks services: all of them every Interval while Topic has
// subscribers, otherwise only those with an alert, one after another within
// Background, and nothing at all when there is none.
type Checker struct {
	cfg    CheckerConfig
	prober *prober

	Interval   time.Duration
	Background time.Duration
	Fresh      time.Duration // a new subscriber gets answers no older than this
	Settle     time.Duration // after sleep or a network change nothing new is called down for this long

	mu      sync.Mutex
	status  map[int64]Status
	of      map[int64]string // what each status was of; see lookOf
	changed chan struct{}

	// Used by Run's goroutine only.
	settleUntil time.Time
	lastTick    time.Time
	lastNet     string
	lastRound   time.Time      // when every service was last checked
	fails       map[int64]int  // failures in a row of services with an alert
	known       map[int64]bool // services with an alert that were looked at
	told        bool           // each of them was, once
	next        int            // the next one to check in the background
}

// NewChecker returns a Checker; call Run.
func NewChecker(cfg CheckerConfig) *Checker {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Dialer == nil {
		cfg.Dialer = NewDialer(0)
	}
	if cfg.Network == nil {
		cfg.Network = networkID
	}
	return &Checker{cfg: cfg, prober: newProber(cfg.Dialer, nil), Interval: time.Minute, Fresh: 5 * time.Second, Background: 5 * time.Minute, Settle: 30 * time.Second,
		status: map[int64]Status{}, of: map[int64]string{}, changed: make(chan struct{}, 1), fails: map[int64]int{}, known: map[int64]bool{}}
}

// networkID reads the addresses of the interfaces that are up.
func networkID() (string, bool) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "", true
	}
	var out []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.String())
		}
	}
	slices.Sort(out)
	return strings.Join(out, " "), len(out) > 0
}

// statusOf turns what an address did into a status.
func statusOf(t store.Tile, raw string, a answer, now time.Time) Status {
	s := Status{State: StateUp, Reason: a.Fail, Code: a.Code, LatencyMs: a.Latency.Milliseconds(), Redirect: a.Redirect, Time: now.UnixMilli()}
	if !a.CertEnd.IsZero() && a.CertEnd.Sub(now) < certWarn && (t.CertSHA == "" || a.Fail != "") {
		s.CertExpires = a.CertEnd.UnixMilli()
	}
	switch a.Fail {
	case "":
		s.URL = raw
		switch {
		case s.CertExpires != 0:
			s.State = StateWarn
		case a.Code == http.StatusUnauthorized || a.Code == http.StatusForbidden:
			s.State = StateLogin
		case a.Latency >= slowAfter:
			s.State = StateSlow
		}
	case failCertExpired, failCertName, failCertTrust, failCertChanged:
		s.State, s.URL = StateWarn, raw
	default:
		s.State = StateDown
	}
	return s
}

// check asks every address of a service and reports the first, in the user's
// order, that answers; if none does, what the first one did.
func (c *Checker) check(ctx context.Context, t store.Tile, dead *deadHosts) Status {
	all := make([]Status, len(t.URLs))
	var wg sync.WaitGroup
	for i, raw := range t.URLs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			addr, err := store.SplitAddress(raw)
			if err == nil && dead.is(addr.Host) {
				all[i] = statusOf(t, raw, answer{Fail: failTimeout}, time.Now())
				return
			}
			a := c.prober.probe(ctx, t, raw)
			if err == nil && a.Fail == failTimeout {
				dead.add(addr.Host)
			}
			all[i] = statusOf(t, raw, a, time.Now())
		}()
	}
	wg.Wait()
	for _, s := range all {
		if !Bad(s.State) {
			return s
		}
	}
	if len(all) == 0 {
		return Status{State: StateDown, Reason: failNotAllowed, Time: time.Now().UnixMilli()}
	}
	return all[0]
}

// deadHosts remembers, for one round, hosts that let two checks run into
// their time limit, so that forty services on a machine that is off do not
// take forty time limits.
type deadHosts struct {
	mu sync.Mutex
	n  map[string]int
}

func (d *deadHosts) add(host string) { d.mu.Lock(); d.n[host]++; d.mu.Unlock() }
func (d *deadHosts) is(host string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.n[host] >= 2
}

// lookOf is what a status depends on. Another address or another kind of
// check makes the old status say nothing, and so does a new service that
// got the ID of a deleted one.
func lookOf(t store.Tile) string {
	return fmt.Sprintf("%q %t %d %q %q %q %d %t %q %q", t.URLs, t.HealthCheck, t.CheckPort, t.CheckPath, t.CheckMethod, t.CheckCodes, t.CheckTimeout, t.LoginDown, t.CertSHA, t.Container)
}

// Changed forgets what is not true any more and asks for a check soon
// (services were edited).
func (c *Checker) Changed(ctx context.Context) {
	if tiles, err := c.cfg.DB.Tiles(ctx); err == nil {
		now := make(map[int64]string, len(tiles))
		for _, t := range tiles {
			now[t.ID] = lookOf(t)
		}
		c.mu.Lock()
		for id := range c.status {
			if was, ok := now[id]; !ok || was != c.of[id] {
				delete(c.status, id)
				delete(c.of, id)
			}
		}
		c.mu.Unlock()
	}
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// Snapshot returns the last status of each service.
func (c *Checker) Snapshot() map[int64]Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[int64]Status, len(c.status))
	for k, v := range c.status {
		out[k] = v
	}
	return out
}

// Run checks as the type's comment says, until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	watch := c.cfg.Pub.Watch(Topic)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	c.lastTick = time.Now()
	c.lastNet, _ = c.cfg.Network()
	subs, alerts := 0, c.alerts(ctx)
	for {
		wait := time.Duration(0)
		switch {
		case subs > 0:
			wait = c.Interval
			if time.Now().Before(c.settleUntil) {
				wait = min(wait, c.Settle)
			}
		case len(alerts) > 0:
			wait = c.Background / time.Duration(len(alerts))
			if c.suspect() != 0 { // look again soon before saying that it is down
				wait = min(wait, c.Settle)
			}
		}
		if wait > 0 {
			timer.Reset(wait)
		} else {
			timer.Stop()
		}
		c.lastTick = time.Now()
		select {
		case <-ctx.Done():
			return
		case <-watch:
			n := c.cfg.Pub.Subscribers(Topic)
			switch {
			// A page that was reloaded can leave and come back between two
			// looks here, so the age of the last round counts, not subs.
			case n > 0 && n >= subs && time.Since(c.lastRound) > c.Fresh:
				c.settle(0)
				c.round(ctx, nil)
			case n > 0 && n >= subs:
				c.publish() // a new subscriber
			}
			subs = n
		case <-c.changed:
			alerts = c.alerts(ctx)
			c.lastRound = time.Time{} // it knows nothing of the edit
			if subs > 0 {
				c.settle(0)
				c.round(ctx, nil)
			}
		case <-timer.C:
			c.settle(wait)
			if subs > 0 {
				c.round(ctx, nil)
			} else {
				alerts = c.background(ctx, alerts)
			}
		}
	}
}

// settle notices sleep (the wall clock went on without us) and a changed
// network. Both make services look down that are not.
func (c *Checker) settle(wait time.Duration) {
	now := time.Now()
	id, _ := c.cfg.Network()
	slept := now.Round(0).Sub(c.lastTick.Round(0)) > wait+time.Minute && wait > 0
	if slept || id != c.lastNet {
		c.settleUntil = now.Add(c.Settle)
	}
	c.lastNet = id
}

// alerts returns the services to check in the background.
func (c *Checker) alerts(ctx context.Context) []int64 {
	tiles, err := c.cfg.DB.Tiles(ctx)
	if err != nil {
		c.cfg.Log.Warn("launcher: services", "err", err)
		return nil
	}
	var out []int64
	for _, t := range tiles {
		if t.Alert && t.HealthCheck && !t.Paused {
			out = append(out, t.ID)
		}
	}
	for id := range c.fails {
		if !slices.Contains(out, id) {
			delete(c.fails, id)
		}
	}
	if len(out) == 0 && c.cfg.Down != nil {
		c.cfg.Down(ctx, time.Now(), nil) // nothing is watched: open incidents end
	}
	return out
}

// background checks the next service with an alert, or the one that just
// failed.
func (c *Checker) background(ctx context.Context, alerts []int64) []int64 {
	if len(alerts) == 0 {
		return alerts
	}
	id := c.suspect()
	if id == 0 {
		id = alerts[c.next%len(alerts)]
		c.next++
	}
	c.round(ctx, func(t store.Tile) bool { return t.ID == id })
	return alerts
}

// suspect is a service that failed once, or 0.
func (c *Checker) suspect() int64 {
	for id, n := range c.fails {
		if n == 1 {
			return id
		}
	}
	return 0
}

const checkWorkers = 16

// round checks the services pick names (nil: all) and publishes.
func (c *Checker) round(ctx context.Context, pick func(store.Tile) bool) {
	if pick == nil {
		c.lastRound = time.Now()
	}
	tiles, err := c.cfg.DB.Tiles(ctx)
	if err != nil {
		c.cfg.Log.Warn("launcher: services", "err", err)
		return
	}
	enabled := map[int64]bool{}
	var due []store.Tile
	for _, t := range tiles {
		if t.HealthCheck && !t.Paused {
			enabled[t.ID] = true
			if pick == nil || pick(t) {
				due = append(due, t)
			}
		}
	}
	fresh := make(map[int64]Status, len(due))
	type result struct {
		id int64
		st Status
	}
	results := make(chan result, len(due))
	work := make(chan store.Tile)
	dead := &deadHosts{n: map[string]int{}}
	var wg sync.WaitGroup
	for range min(checkWorkers, len(due)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range work {
				results <- result{t.ID, c.check(ctx, t, dead)}
			}
		}()
	}
	go func() {
		for _, t := range due {
			work <- t
		}
		close(work)
		wg.Wait()
		close(results)
	}()
	for r := range results {
		fresh[r.id] = r.st
	}
	if ctx.Err() != nil {
		return
	}
	c.explain(ctx, due, fresh)

	settling := time.Now().Before(c.settleUntil)
	c.mu.Lock()
	for id := range c.status {
		if !enabled[id] {
			delete(c.status, id)
			delete(c.of, id)
		}
	}
	for _, t := range due {
		c.of[t.ID] = lookOf(t)
	}
	for id, s := range fresh {
		old, had := c.status[id]
		if settling && Bad(s.State) && (!had || !Bad(old.State)) {
			continue // not before the network has had time to come back
		}
		s.Since = s.Time
		if had && old.State == s.State {
			s.Since = old.Since
		}
		c.status[id] = s
	}
	c.mu.Unlock()
	c.report(ctx, tiles, fresh, settling)
	c.publish()
}

// explain improves "down" with what is known beside the check itself: a
// container that does not run, a host on which nothing answers, a helper
// that is down too.
func (c *Checker) explain(ctx context.Context, due []store.Tile, fresh map[int64]Status) {
	var containers map[string]ContainerState
	asked := false
	alive := map[int64]bool{} // hosts
	for _, t := range due {
		if s := fresh[t.ID]; !Bad(s.State) || (s.Reason != failTimeout && s.Reason != failRoute && s.Reason != failName) {
			alive[t.HostID] = true
		}
	}
	for _, t := range due {
		s := fresh[t.ID]
		if !Bad(s.State) {
			continue
		}
		if t.Container != "" && c.cfg.Containers != nil {
			if !asked {
				containers, _ = c.cfg.Containers(ctx)
				asked = true
			}
			if x, ok := containers[t.Container]; ok && x.State != "running" {
				s.State = StateStopped
				fresh[t.ID] = s
				continue
			}
		}
		if !alive[t.HostID] && (s.Reason == failTimeout || s.Reason == failRoute) {
			s.State = StateOffline
			fresh[t.ID] = s
		}
	}
	for _, helper := range due {
		s, ok := fresh[helper.ParentID]
		if ok && Bad(s.State) && Bad(fresh[helper.ID].State) && s.Helper == "" {
			s.Helper = helper.Name
			fresh[helper.ParentID] = s
		}
	}
}

// report tells the alert engine which watched services are down: only after
// two failures in a row, and not while this machine has no network at all.
func (c *Checker) report(ctx context.Context, tiles []store.Tile, fresh map[int64]Status, settling bool) {
	_, online := c.cfg.Network()
	down, changed := map[string]float64{}, map[string]float64{}
	watched, accepted, unknown := false, false, false
	c.mu.Lock()
	for _, t := range tiles {
		if t.CertSHA != "" {
			accepted = true
			if c.status[t.ID].Reason == failCertChanged {
				changed[t.Name] = 1
			}
		}
	}
	c.mu.Unlock()
	if accepted && c.cfg.CertChanged != nil {
		c.cfg.CertChanged(ctx, time.Now(), changed)
	}
	for _, t := range tiles {
		if !t.Alert || !t.HealthCheck || t.Paused {
			continue
		}
		watched = true
		if s, ok := fresh[t.ID]; ok && !settling {
			switch {
			case !Bad(s.State):
				delete(c.fails, t.ID)
			case online || onSelf(t):
				c.fails[t.ID]++
			}
		}
		if s, ok := fresh[t.ID]; ok && !settling && !Bad(s.State) || c.fails[t.ID] >= 2 {
			c.known[t.ID] = true
		}
		if !c.known[t.ID] {
			unknown = true
		}
		down[t.Name] = max(down[t.Name], 0)
		if c.fails[t.ID] >= 2 {
			down[t.Name] = 1
		}
	}
	// After a start, what is not known yet would end an incident that is
	// still open.
	c.told = c.told || !unknown
	if watched && c.told && c.cfg.Down != nil {
		c.cfg.Down(ctx, time.Now(), down)
	}
}

func onSelf(t store.Tile) bool {
	a, err := store.SplitAddress(t.URL)
	return err == nil && store.SelfHost(a.Host)
}

func (c *Checker) publish() {
	_ = c.cfg.Pub.Publish(Topic, map[string]any{"kind": "status", "status": c.Snapshot()})
}
