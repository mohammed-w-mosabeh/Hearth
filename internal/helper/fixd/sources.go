// Package fixd is Tabib's side of hearth-fixd (docs/specs/hissa-tabib.md,
// section 5.7; SECURITY S26). Phase 3 is diagnosis only: the machine
// fingerprint, the automatic probes and the fixture capture. Nothing here
// changes the system.
//
// Every probe reads through an Env: files under a root path (sysroot) and
// a few service answers (Sources). On the live system the services are
// journald, UPower, fwupd and fprintd; on a captured tree the same answers
// come from files under hearth/, so CI runs every probe on fixtures.
package fixd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/hardware"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// ErrUnavailable means the service is not installed or did not answer.
var ErrUnavailable = errors.New("fixd: service not available")

// Battery is one system battery as UPower reports it, without its serial
// number.
type Battery struct {
	Name   string `json:"name"` // BAT0
	Vendor string `json:"vendor,omitempty"`
	Model  string `json:"model,omitempty"`
	// Health is the full charge as a percentage of the design, 0 when
	// unknown.
	Health float64 `json:"health"`
	Charge float64 `json:"charge"`
	Cycles int     `json:"cycles,omitempty"`
}

// FirmwareDevice is one device fwupd can update.
type FirmwareDevice struct {
	Name    string `json:"name"`
	Vendor  string `json:"vendor,omitempty"`
	Version string `json:"version,omitempty"`
	Update  string `json:"update,omitempty"` // newest version offered
}

// Sources are the answers that do not come from files. A method returns
// ErrUnavailable (wrapped or not) when the service is not there.
type Sources interface {
	// KernelLog is this boot's kernel log; truncated when it was cut.
	KernelLog(ctx context.Context) (log string, truncated bool, err error)
	Batteries(ctx context.Context) ([]Battery, error)
	Firmware(ctx context.Context) ([]FirmwareDevice, error)
	// FingerprintReaders is how many readers fprintd can use.
	FingerprintReaders(ctx context.Context) (int, error)
}

// Env is what a probe may look at.
type Env struct {
	Root *sysroot.Root
	Sources
	// Devices is nil on a captured tree.
	Devices Devices
	// Snapshot, if set, saves /etc in the config history before a fix is
	// applied or undone (SECURITY S29). A failure holds up nothing.
	Snapshot func(ctx context.Context)
}

func (e *Env) snapshot(ctx context.Context) {
	if e.Snapshot != nil {
		e.Snapshot(ctx)
	}
}

// KernelLogFile is where a captured tree keeps its kernel log.
const KernelLogFile = "hearth/kernel.log"

// Files in a captured tree that stand for Sources.
const (
	treeDir      = "hearth"
	treeLog      = KernelLogFile
	treePower    = treeDir + "/upower.json"
	treeFirmware = treeDir + "/fwupd.json"
	treeFprint   = treeDir + "/fprintd.json"
)

// maxLog bounds the kernel log, as safeexec bounds a command's output.
const maxLog = 1 << 20

// Tree serves Sources from a captured tree. A missing file is a service
// that was not available when it was captured.
type Tree struct {
	Root *sysroot.Root
}

func (t Tree) KernelLog(context.Context) (string, bool, error) {
	b, err := t.Root.Read(treeLog, maxLog)
	if err != nil {
		return "", false, ErrUnavailable
	}
	return string(b), false, nil
}

func (t Tree) json(name string, v any) error {
	b, err := t.Root.Read(name, maxLog)
	if err != nil {
		return ErrUnavailable
	}
	return json.Unmarshal(b, v)
}

func (t Tree) Batteries(context.Context) (b []Battery, err error) {
	return b, t.json(treePower, &b)
}

func (t Tree) Firmware(context.Context) (d []FirmwareDevice, err error) {
	return d, t.json(treeFirmware, &d)
}

func (t Tree) FingerprintReaders(context.Context) (n int, err error) {
	return n, t.json(treeFprint, &n)
}

// logTTL is how long Live keeps the kernel log: one full run asks for it
// in most probes, seconds apart.
const logTTL = 30 * time.Second

// Live serves Sources from the running system.
type Live struct {
	// Bus opens the system bus; default dbusx.SystemBus. Run runs an
	// allowlisted command; default safeexec.Run.
	Bus func(ctx context.Context) (dbusx.Bus, func(), error)
	Run func(ctx context.Context, name string, args ...string) (safeexec.Result, error)

	mu    sync.Mutex
	log   string
	cut   bool
	logAt time.Time
}

func (l *Live) KernelLog(ctx context.Context) (string, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.log != "" && time.Since(l.logAt) < logTTL {
		return l.log, l.cut, nil
	}
	run := l.Run
	if run == nil {
		run = safeexec.Run
	}
	res, err := run(ctx, "journalctl-kernel", "-k", "-b", "-q", "-o", "cat", "--no-pager")
	if err != nil {
		return "", false, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	// journalctl exits 0 with no output when it may not read the journal;
	// a running kernel always has messages.
	if len(strings.TrimSpace(string(res.Stdout))) == 0 {
		return "", false, ErrUnavailable
	}
	l.log, l.cut, l.logAt = string(res.Stdout), res.Truncated, time.Now()
	return l.log, l.cut, nil
}

// Forget drops the kept kernel log, so the next read sees new lines.
func (l *Live) Forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.log = ""
}

func (l *Live) bus(ctx context.Context) (dbusx.Bus, func(), error) {
	if l.Bus != nil {
		return l.Bus(ctx)
	}
	c, err := dbusx.SystemBus(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return c, func() { _ = c.Close() }, nil
}

const (
	upowerDest  = "org.freedesktop.UPower"
	fprintDest  = "net.reactivated.Fprint"
	fprintPath  = dbus.ObjectPath("/net/reactivated/Fprint/Manager")
	fprintIface = "net.reactivated.Fprint.Manager"
	noFprintDev = "net.reactivated.Fprint.Error.NoSuchDevice"
	// upowerBattery is UPower's device type for a battery.
	upowerBattery = 2
	maxBatteries  = 8
)

func (l *Live) Batteries(ctx context.Context) ([]Battery, error) {
	bus, done, err := l.bus(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var paths []dbus.ObjectPath
	if err := bus.Call(ctx, upowerDest, "/org/freedesktop/UPower", upowerDest+".EnumerateDevices", []any{&paths}); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	out := []Battery{}
	for _, p := range paths {
		m, err := bus.GetAll(ctx, upowerDest, p, upowerDest+".Device")
		if err != nil {
			continue // unplugged since
		}
		b, ok := upowerDevice(m)
		if ok && len(out) < maxBatteries {
			out = append(out, b)
		}
	}
	return out, nil
}

// upowerDevice keeps batteries that power the machine: a mouse's battery
// has PowerSupply false. Serial is not read.
func upowerDevice(m map[string]dbus.Variant) (Battery, bool) {
	str := func(k string) string {
		s, _ := m[k].Value().(string)
		return sysroot.Clean(s, sysroot.MaxValue)
	}
	num := func(k string) float64 { f, _ := m[k].Value().(float64); return f }
	kind, _ := m["Type"].Value().(uint32)
	supply, _ := m["PowerSupply"].Value().(bool)
	present, _ := m["IsPresent"].Value().(bool)
	if kind != upowerBattery || !supply || !present {
		return Battery{}, false
	}
	b := Battery{Name: str("NativePath"), Vendor: str("Vendor"), Model: str("Model"),
		Charge: num("Percentage"), Health: percent(num("EnergyFull"), num("EnergyFullDesign"))}
	if c, _ := m["ChargeCycles"].Value().(int32); c > 0 {
		b.Cycles = int(c)
	}
	return b, true
}

// percent is part of whole in percent, 0 when unknown. A new battery can
// hold more than its design.
func percent(part, whole float64) float64 {
	if part <= 0 || whole <= 0 {
		return 0
	}
	p := part / whole * 100
	return float64(int(p*10+0.5)) / 10
}

func (l *Live) Firmware(ctx context.Context) ([]FirmwareDevice, error) {
	bus, done, err := l.bus(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	r := hardware.ReadFirmware(ctx, bus)
	if !r.Available {
		return nil, ErrUnavailable
	}
	out := make([]FirmwareDevice, 0, len(r.Devices))
	for _, d := range r.Devices {
		out = append(out, FirmwareDevice{Name: d.Name, Vendor: d.Vendor, Version: d.Version, Update: d.Update})
	}
	return out, nil
}

func (l *Live) FingerprintReaders(ctx context.Context) (int, error) {
	bus, done, err := l.bus(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	var paths []dbus.ObjectPath
	if err := bus.Call(ctx, fprintDest, fprintPath, fprintIface+".GetDevices", []any{&paths}); err != nil {
		var de dbus.Error
		if errors.As(err, &de) && de.Name == noFprintDev {
			return 0, nil
		}
		return 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return len(paths), nil
}
