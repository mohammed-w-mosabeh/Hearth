package broker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

const (
	// NeedrestartUnit lists what runs old libraries. It is a unit of its
	// own because that takes CAP_SYS_PTRACE, which the broker does not
	// hold: run from here, needrestart would see nothing and say all is
	// well (SECURITY S16g).
	NeedrestartUnit = "hearth-needrestart.service"
	// NeedrestartOutput is where the unit writes.
	NeedrestartOutput = "/var/lib/hearth/needrestart.out"
	// NeedrestartBinary tells whether the optional tool is there.
	NeedrestartBinary = "/usr/sbin/needrestart"

	needrestartFresh = 5 * time.Minute // a member cannot make it run more often
	maxRestartItems  = 200
	maxRestartOutput = 1 << 20
	sdDest           = "org.freedesktop.systemd1"
	sdPath           = dbus.ObjectPath("/org/freedesktop/systemd1")
	sdManager        = "org.freedesktop.systemd1.Manager"
	sdUnit           = "org.freedesktop.systemd1.Unit"
)

// NeedrestartResult is system.needrestart's result.
type NeedrestartResult struct {
	Installed bool     `json:"installed"`
	Services  []string `json:"services"` // units running old libraries
	Sessions  []string `json:"sessions"` // user sessions doing so
}

// SystemBus is what the method needs from the system bus.
type SystemBus interface {
	Call(ctx context.Context, dest string, path dbus.ObjectPath, method string, out []any, args ...any) error
	GetAll(ctx context.Context, dest string, path dbus.ObjectPath, iface string) (map[string]dbus.Variant, error)
	Close() error
}

// NeedrestartConfig configures NeedrestartMethods.
type NeedrestartConfig struct {
	Bus    func(ctx context.Context) (SystemBus, error)
	Output string // default NeedrestartOutput
	Binary string // default NeedrestartBinary
	Poll   time.Duration
}

// parseNeedrestart reads `needrestart -b`. The version line is always
// printed, so output without it is a failed run, not a clean machine.
func parseNeedrestart(r io.Reader) (NeedrestartResult, error) {
	out := NeedrestartResult{Installed: true, Services: []string{}, Sessions: []string{}}
	seen := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ": ")
		if !ok {
			continue
		}
		switch key {
		case "NEEDRESTART-VER":
			seen = true
		case "NEEDRESTART-SVC":
			if safeexec.UnitName(val) == nil && len(out.Services) < maxRestartItems {
				out.Services = append(out.Services, val)
			}
		case "NEEDRESTART-SESS":
			if s := cleanText(val, 120); s != "" && len(out.Sessions) < maxRestartItems {
				out.Sessions = append(out.Sessions, s)
			}
		}
	}
	if err := sc.Err(); err != nil || !seen {
		return out, Errorf(CodeFailed, "needrestart: no usable output")
	}
	return out, nil
}

func (c NeedrestartConfig) read() (NeedrestartResult, error) {
	f, err := os.Open(c.Output) // #nosec G304 -- a fixed path in the 0700 state directory
	if err != nil {
		return NeedrestartResult{}, Errorf(CodeFailed, "needrestart: no output")
	}
	defer func() { _ = f.Close() }()
	return parseNeedrestart(io.LimitReader(f, maxRestartOutput))
}

// oneshotPatience is how long systemd may give no answer while a oneshot
// runs. On a machine that is busy writing, one question can take longer than
// a call may, and an update can restart the bus; the work goes on meanwhile.
var oneshotPatience = 2 * time.Minute

// holdUnit loads a unit and keeps it loaded for as long as the returned
// connection lives: systemd unloads an inactive unit, and then its state
// cannot be read.
func holdUnit(ctx context.Context, dial func(context.Context) (SystemBus, error), name, unitName string) (SystemBus, dbus.ObjectPath, error) {
	bus, err := dial(ctx)
	if err != nil {
		return nil, "", Errorf(CodeFailed, "the system bus is not available")
	}
	var unit dbus.ObjectPath
	if err := bus.Call(ctx, sdDest, sdPath, sdManager+".LoadUnit", []any{&unit}, unitName); err != nil {
		_ = bus.Close()
		return nil, "", Errorf(CodeFailed, "%s: the unit is not installed", name)
	}
	if err := bus.Call(ctx, sdDest, unit, sdUnit+".Ref", nil); err != nil {
		_ = bus.Close()
		return nil, "", Errorf(CodeFailed, "%s: the unit could not be held", name)
	}
	return bus, unit, nil
}

// RunOneshot starts a fixed oneshot unit and waits until it has ended after
// started. The state alone cannot tell: before the job begins it still reads
// inactive. name opens its error messages.
func RunOneshot(ctx context.Context, dial func(context.Context) (SystemBus, error), poll time.Duration, name, unitName string) error {
	bus, unit, err := holdUnit(ctx, dial, name, unitName)
	if err != nil {
		return err
	}
	defer func() { _ = bus.Close() }()
	begin := time.Now()
	started := uint64(begin.UnixMicro()) // #nosec G115 -- after 1970
	var job dbus.ObjectPath
	err = bus.Call(ctx, sdDest, sdPath, sdManager+".StartUnit", []any{&job}, unitName, "replace")
	unsure := errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil // it may have been started all the same
	if err != nil && !unsure {
		return Errorf(CodeFailed, "%s: the unit did not start", name)
	}
	if poll == 0 {
		poll = 500 * time.Millisecond
	}
	answered, again := time.Now(), false
	for {
		select {
		case <-ctx.Done():
			return Errorf(CodeFailed, "%s: took too long", name)
		case <-time.After(poll):
		}
		props, err := bus.GetAll(ctx, sdDest, unit, sdUnit)
		if err != nil {
			if time.Since(answered) > oneshotPatience {
				return Errorf(CodeFailed, "%s: its state could not be read", name)
			}
			// The new connection holds the unit before the old one lets go.
			if b, u, err := holdUnit(ctx, dial, name, unitName); err == nil {
				_ = bus.Close()
				bus, unit, again = b, u, true
			}
			continue
		}
		answered = time.Now()
		state, _ := props["ActiveState"].Value().(string)
		changed, _ := props["StateChangeTimestamp"].Value().(uint64)
		if again && !unsure && changed == 0 && state == "inactive" {
			return nil // it ended and was unloaded in between; one that failed is kept
		}
		if changed < started && unsure && time.Since(begin) > oneshotPatience {
			return Errorf(CodeFailed, "%s: the unit did not start", name)
		}
		if changed < started || (state != "inactive" && state != "failed") {
			continue
		}
		if state == "failed" {
			return Errorf(CodeFailed, "%s: it failed; see the journal of %s", name, unitName)
		}
		return nil
	}
}

// stopUnit stops a oneshot whose caller has left.
func stopUnit(ctx context.Context, dial func(context.Context) (SystemBus, error), unitName string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	bus, err := dial(ctx)
	if err != nil {
		return
	}
	defer func() { _ = bus.Close() }()
	var job dbus.ObjectPath
	_ = bus.Call(ctx, sdDest, sdPath, sdManager+".StopUnit", []any{&job}, unitName, "replace")
}

// NeedrestartMethods is system.needrestart (SECURITY S16g). It needs no
// polkit: it changes nothing, and it runs a fixed unit at most every five
// minutes.
func NeedrestartMethods(c NeedrestartConfig) []Method {
	if c.Output == "" {
		c.Output = NeedrestartOutput
	}
	if c.Binary == "" {
		c.Binary = NeedrestartBinary
	}
	return []Method{{
		Name: "system.needrestart", Timeout: 150 * time.Second,
		Handle: func(ctx context.Context, _ Caller, p json.RawMessage) (any, error) {
			if err := noParams(p); err != nil {
				return nil, err
			}
			if _, err := os.Stat(c.Binary); errors.Is(err, fs.ErrNotExist) {
				return NeedrestartResult{Services: []string{}, Sessions: []string{}}, nil
			}
			if fi, err := os.Stat(c.Output); err == nil && fi.Size() > 0 && time.Since(fi.ModTime()) < needrestartFresh {
				return c.read()
			}
			if err := RunOneshot(ctx, c.Bus, c.Poll, "needrestart", NeedrestartUnit); err != nil {
				return nil, err
			}
			return c.read()
		},
	}}
}
