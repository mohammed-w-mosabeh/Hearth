package netd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Deferral (spec 5.6, Phase 8): while a metered network's profile says so,
// background downloads wait. Two sources are told to wait: apt's timers are
// stopped and snapd's own refresh.metered is set. The others are blocked
// like any app, unless the profile has a rule for them.

// aptTimers start apt's background downloads and upgrades.
var aptTimers = []string{"apt-daily.timer", "apt-daily-upgrade.timer"}

// deferKeys are the apps blocked while updates wait, by source.
var deferKeys = map[string][]string{
	proto.SourceApt:      {"unit:apt-daily.service", "unit:apt-daily-upgrade.service"},
	proto.SourceSoftware: {"unit:packagekit.service", "unit:flatpak-system-helper.service"},
	proto.SourceDocker:   {"unit:docker.service"},
}

// HoldHost is what Holder changes; tests fake it.
type HoldHost interface {
	// ActiveTimers returns which of names are running.
	ActiveTimers(ctx context.Context, names []string) ([]string, error)
	StopTimer(ctx context.Context, name string) error
	StartTimer(ctx context.Context, name string) error
	// SnapMetered reads snapd's refresh.metered, "" when it is not set.
	// ok is false on a system without snapd.
	SnapMetered(ctx context.Context) (value string, ok bool, err error)
	// SetSnapMetered sets it; "" unsets it.
	SetSnapMetered(ctx context.Context, value string) error
}

// held is hold.json: what was changed, written before it is, so that a
// netd that was killed can still put it back.
type held struct {
	Timers []string `json:"timers,omitempty"`
	// Snap is refresh.metered before; nil when it was not changed.
	Snap *string `json:"snap,omitempty"`
}

func (h held) empty() bool { return len(h.Timers) == 0 && h.Snap == nil }

const snapHold = "hold"

// Holder stops and restarts the sources that are told to wait. It works in
// its own goroutine: snapd and systemd may take seconds, and packets must
// not wait for them.
type Holder struct {
	Host HoldHost
	// Path is /var/lib/hearth/netd/hold.json.
	Path string
	Log  *slog.Logger
	// Retry is the first wait after a failure; it doubles up to an hour.
	Retry time.Duration
	// Done is called after every attempt.
	Done func()
	// Audit records one change (SECURITY S26): cmd is audit.CmdHold or
	// audit.CmdRelease, args what was changed.
	Audit func(cmd string, args map[string]string, ok bool) error

	mu     sync.Mutex
	want   bool
	states map[string]string // source → proto.Defer*
	kick   chan struct{}
	once   sync.Once
}

func (h *Holder) init() {
	h.once.Do(func() {
		h.kick = make(chan struct{}, 1)
		h.states = map[string]string{}
		if h.Retry <= 0 {
			h.Retry = 30 * time.Second
		}
		if h.Log == nil {
			h.Log = slog.Default()
		}
	})
}

// Set says whether updates should wait. It does not block.
func (h *Holder) Set(want bool) {
	h.init()
	h.mu.Lock()
	h.want = want
	h.mu.Unlock()
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

// State is a source's state after the last attempt; "" before the first.
func (h *Holder) State(source string) string {
	h.init()
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.states[source]
}

// Run works until ctx ends, then puts everything back: a netd that was
// stopped can no longer say when the network changes.
func (h *Holder) Run(ctx context.Context) {
	h.init()
	wait := h.Retry
	var again <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = h.apply(end, false)
			return
		case <-h.kick:
			wait = h.Retry
		case <-again:
		}
		again = nil
		h.mu.Lock()
		want := h.want
		h.mu.Unlock()
		// Long: a busy snapd finishes a change late, and giving up on one
		// that still succeeds would take a hold the user sets next for ours.
		actx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		err := h.apply(actx, want)
		cancel()
		if err != nil {
			h.Log.Warn("hissa: background updates", "hold", want, "err", err.Error())
			again = time.After(wait)
			wait = min(2*wait, time.Hour)
		}
		if h.Done != nil {
			h.Done()
		}
	}
}

func (h *Holder) load() (held, error) {
	var s held
	b, err := os.ReadFile(h.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		_ = os.Rename(h.Path, h.Path+".bad")
		// Stopped timers come back at the next boot, and these are the ones
		// it can have been.
		h.Log.Warn("hissa: hold file unreadable, set aside")
		empty := ""
		return held{Timers: slices.Clone(aptTimers), Snap: &empty}, nil
	}
	s.Timers = slices.DeleteFunc(s.Timers, func(n string) bool { return !slices.Contains(aptTimers, n) })
	return s, nil
}

func (h *Holder) save(s held) error {
	if s.empty() {
		if err := os.Remove(h.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeAtomic(h.Path, append(b, '\n'))
}

func (h *Holder) apply(ctx context.Context, want bool) error {
	s, err := h.load()
	if err != nil {
		return err
	}
	var apt, snap error
	aptState, snapState := proto.DeferNone, proto.DeferNone
	if want {
		aptState, apt = h.holdApt(ctx, &s)
		snapState, snap = h.holdSnap(ctx, &s)
	} else {
		apt = h.releaseApt(ctx, &s)
		snap = h.releaseSnap(ctx, &s)
	}
	if apt != nil {
		aptState = proto.DeferFailed
	}
	if snap != nil {
		snapState = proto.DeferFailed
	}
	h.mu.Lock()
	h.states[proto.SourceApt], h.states[proto.SourceSnap] = aptState, snapState
	h.mu.Unlock()
	return errors.Join(apt, snap)
}

// change runs one change to the system and records it.
func (h *Holder) change(cmd string, args map[string]string, f func() error) error {
	err := f()
	if h.Audit != nil {
		err = errors.Join(err, h.Audit(cmd, args, err == nil))
	}
	return err
}

func (h *Holder) holdApt(ctx context.Context, s *held) (string, error) {
	active, err := h.Host.ActiveTimers(ctx, aptTimers)
	if err != nil {
		return "", fmt.Errorf("apt timers: %w", err)
	}
	for _, n := range active {
		if !slices.Contains(s.Timers, n) {
			s.Timers = append(s.Timers, n)
		}
	}
	if len(s.Timers) == 0 {
		return proto.DeferNone, nil // turned off by the user, or no apt
	}
	if err := h.save(*s); err != nil {
		return "", err
	}
	for _, n := range active {
		if err := h.change(audit.CmdHold, map[string]string{"timer": n}, func() error { return h.Host.StopTimer(ctx, n) }); err != nil {
			return "", fmt.Errorf("stop %s: %w", n, err)
		}
	}
	return proto.DeferHeld, nil
}

func (h *Holder) releaseApt(ctx context.Context, s *held) error {
	for _, n := range slices.Clone(s.Timers) {
		if err := h.change(audit.CmdRelease, map[string]string{"timer": n}, func() error { return h.Host.StartTimer(ctx, n) }); err != nil {
			return fmt.Errorf("start %s: %w", n, err)
		}
		s.Timers = slices.DeleteFunc(s.Timers, func(x string) bool { return x == n })
		if err := h.save(*s); err != nil {
			return err
		}
	}
	return nil
}

func (h *Holder) holdSnap(ctx context.Context, s *held) (string, error) {
	now, ok, err := h.Host.SnapMetered(ctx)
	if err != nil {
		return "", fmt.Errorf("snapd: %w", err)
	}
	if !ok {
		return proto.DeferNone, nil
	}
	if now == snapHold {
		return proto.DeferHeld, nil // ours from before, or the user's own
	}
	s.Snap = &now
	if err := h.save(*s); err != nil {
		return "", err
	}
	if err := h.change(audit.CmdHold, map[string]string{"snap_refresh_metered": snapHold}, func() error { return h.Host.SetSnapMetered(ctx, snapHold) }); err != nil {
		return "", fmt.Errorf("snapd: %w", err)
	}
	return proto.DeferHeld, nil
}

func (h *Holder) releaseSnap(ctx context.Context, s *held) error {
	if s.Snap == nil {
		return nil
	}
	now, ok, err := h.Host.SnapMetered(ctx)
	if err != nil {
		return fmt.Errorf("snapd: %w", err)
	}
	if ok && now == snapHold { // otherwise the user has changed it since
		if err := h.change(audit.CmdRelease, map[string]string{"snap_refresh_metered": *s.Snap}, func() error { return h.Host.SetSnapMetered(ctx, *s.Snap) }); err != nil {
			return fmt.Errorf("snapd: %w", err)
		}
	}
	s.Snap = nil
	return h.save(*s)
}

// SystemHost is HoldHost on the running system: systemd over the system bus
// and snapd over its socket. Both know root by its uid, so it needs no
// capability.
type SystemHost struct {
	Dial func(ctx context.Context) (dbusx.Bus, error)
	// Snapd is snapd's socket.
	Snapd string

	mu  sync.Mutex
	bus dbusx.Bus
}

const (
	systemdDest = "org.freedesktop.systemd1"
	systemdPath = dbus.ObjectPath("/org/freedesktop/systemd1")
	systemdMgr  = "org.freedesktop.systemd1.Manager"
)

func (s *SystemHost) call(ctx context.Context, method string, out []any, args ...any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for try := range 2 {
		if s.bus == nil {
			b, err := s.Dial(ctx)
			if err != nil {
				return err
			}
			s.bus = b
		}
		err := s.bus.Call(ctx, systemdDest, systemdPath, systemdMgr+"."+method, out, args...)
		if errors.Is(err, dbus.ErrClosed) && try == 0 {
			s.bus = nil // the bus was restarted
			continue
		}
		return err
	}
	return nil
}

// unitStatus is one entry of ListUnitsByNames.
type unitStatus struct {
	Name, Description, Load, Active, Sub, Followed string
	Path                                           dbus.ObjectPath
	JobID                                          uint32
	JobType                                        string
	JobPath                                        dbus.ObjectPath
}

// ActiveTimers implements HoldHost.
func (s *SystemHost) ActiveTimers(ctx context.Context, names []string) ([]string, error) {
	var units []unitStatus
	if err := s.call(ctx, "ListUnitsByNames", []any{&units}, names); err != nil {
		return nil, err
	}
	var out []string
	for _, u := range units {
		if u.Active == "active" && slices.Contains(names, u.Name) {
			out = append(out, u.Name)
		}
	}
	return out, nil
}

// StopTimer implements HoldHost.
func (s *SystemHost) StopTimer(ctx context.Context, name string) error {
	return s.job(ctx, "StopUnit", name)
}

// StartTimer implements HoldHost.
func (s *SystemHost) StartTimer(ctx context.Context, name string) error {
	return s.job(ctx, "StartUnit", name)
}

// job uses mode "fail": it never cancels another job, such as a shutdown.
func (s *SystemHost) job(ctx context.Context, method, name string) error {
	if !slices.Contains(aptTimers, name) {
		return errors.New("not one of apt's timers")
	}
	var path dbus.ObjectPath
	return s.call(ctx, method, []any{&path}, name, "fail")
}

func (s *SystemHost) snapd(ctx context.Context, method, path string, body any) (int, snapReply, error) {
	var r snapReply
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", s.Snapd)
	}}}
	b, err := json.Marshal(body)
	if err != nil {
		return 0, r, err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(b))
	if err != nil {
		return 0, r, err
	}
	res, err := c.Do(req)
	if err != nil {
		return 0, r, err
	}
	defer func() { _ = res.Body.Close() }()
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&r); err != nil {
		return 0, r, errors.New("an answer that is not JSON")
	}
	return res.StatusCode, r, nil
}

type snapReply struct {
	Change string          `json:"change"`
	Result json.RawMessage `json:"result"`
}

func (r snapReply) kind() string {
	var e struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(r.Result, &e)
	if e.Kind != "" {
		return e.Kind
	}
	return truncate(e.Message, 200)
}

var snapChangeRE = lazyre.New(`^[0-9]{1,12}$`)

const snapConf = "/v2/snaps/system/conf"

// SnapMetered implements HoldHost.
func (s *SystemHost) SnapMetered(ctx context.Context) (string, bool, error) {
	if _, err := os.Stat(s.Snapd); errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	code, r, err := s.snapd(ctx, http.MethodGet, snapConf+"?keys=refresh.metered", nil)
	if err != nil {
		return "", true, err
	}
	if code != http.StatusOK {
		if r.kind() == "option-not-found" {
			return "", true, nil
		}
		return "", true, fmt.Errorf("reading refresh.metered: %s", r.kind())
	}
	var conf map[string]any
	if err := json.Unmarshal(r.Result, &conf); err != nil {
		return "", true, err
	}
	v, _ := conf["refresh.metered"].(string)
	return v, true, nil
}

// SetSnapMetered implements HoldHost. snapd answers with a change, which is
// followed to its end: a setting that did not take must not look set.
func (s *SystemHost) SetSnapMetered(ctx context.Context, value string) error {
	var v any
	if value != "" {
		v = value
	}
	code, r, err := s.snapd(ctx, http.MethodPut, snapConf, map[string]any{"refresh.metered": v})
	if err != nil {
		return err
	}
	if code != http.StatusAccepted || !snapChangeRE.MatchString(r.Change) {
		return fmt.Errorf("setting refresh.metered: %s", r.kind())
	}
	for {
		_, c, err := s.snapd(ctx, http.MethodGet, "/v2/changes/"+r.Change, nil)
		if err != nil {
			return err
		}
		var ch struct {
			Ready  bool   `json:"ready"`
			Status string `json:"status"`
		}
		if err := json.Unmarshal(c.Result, &ch); err != nil {
			return err
		}
		if ch.Ready {
			if ch.Status != "Done" {
				return fmt.Errorf("setting refresh.metered ended as %s", truncate(ch.Status, 40))
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
