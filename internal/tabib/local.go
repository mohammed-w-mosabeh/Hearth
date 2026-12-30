package tabib

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

func (l Local) path(rel string) string {
	root := l.Root
	if root == "" {
		root = "/"
	}
	return filepath.Join(root, rel)
}

func (l Local) text(rel string) string {
	f, err := os.Open(l.path(rel))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, 4096))
	return clip(string(b))
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// --- brightness -------------------------------------------------------------

const login1 = "org.freedesktop.login1"

// brightness changes each backlight through logind for a moment, as the
// desktop does, and reads back what the hardware reports. Whether the
// screen followed, only the user can see.
func (l Local) brightness(ctx context.Context, e *evidence) {
	const dir = "sys/class/backlight"
	names, _ := os.ReadDir(l.path(dir))
	if len(names) == 0 {
		e.skipped("backlight_missing", "")
		return
	}
	bus, done, err := l.System(ctx)
	if err != nil {
		e.skipped("brightness_no_session", "")
		return
	}
	defer done()
	var display struct {
		ID   string
		Path dbus.ObjectPath
	}
	props, err := bus.GetAll(ctx, login1, "/org/freedesktop/login1/user/self", login1+".User")
	if err == nil {
		err = dbus.Store([]any{props["Display"].Value()}, &display)
	}
	if err != nil || display.Path == "" || display.Path == "/" {
		e.skipped("brightness_no_session", "")
		return
	}
	set := func(ctx context.Context, name string, v uint32) error {
		return bus.Call(ctx, login1, display.Path, login1+".Session.SetBrightness", nil, "backlight", name, v)
	}
	num := func(name, attr string) (uint32, bool) {
		v, err := strconv.ParseUint(l.text(dir+"/"+name+"/"+attr), 10, 32)
		return uint32(v), err == nil
	}
	for _, n := range names {
		name := n.Name()
		top, ok1 := num(name, "max_brightness")
		old, ok2 := num(name, "brightness")
		if !ok1 || !ok2 || top < 2 {
			e.find(proto.LevelWarn, "backlight_no_range", name)
			continue
		}
		was, _ := num(name, "actual_brightness")
		// A third of the range is easy to see; never dark.
		want := old - min(old, max(1, top/3))
		if old < top/2 {
			want = min(top, old+max(1, top/3))
		}
		err := set(ctx, name, want)
		if err == nil {
			pause(ctx, 1200*time.Millisecond)
		}
		got, now := uint32(0), uint32(0)
		if err == nil {
			got, _ = num(name, "brightness")
			now, _ = num(name, "actual_brightness")
			// Put it back even if the probe's time is over.
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			if set(rctx, name, old) != nil {
				e.find(proto.LevelWarn, "brightness_not_restored", name)
			}
			cancel()
		}
		pct := func(v uint32) string { return strconv.Itoa(int((uint64(v)*100+uint64(top)/2)/uint64(top))) + "%" } // #nosec G115 -- a percentage
		e.item(name, "brightness", pct(old), "wanted", pct(want), "actual", pct(now))
		switch {
		case err != nil:
			e.find(proto.LevelFail, "brightness_refused", name)
		case got != want:
			e.find(proto.LevelFail, "brightness_ignored", name)
		case now == was:
			e.find(proto.LevelFail, "brightness_no_effect", name)
		default:
			e.find(proto.LevelInfo, "brightness_changed", name)
			e.ask = true
		}
	}
}

// --- microphone ---------------------------------------------------------------

const micRate = 16000

// microphone records about 3 s of the default source and measures how loud
// it is. The recording is deleted at once and never leaves this function.
func (l Local) microphone(ctx context.Context, e *evidence) {
	base := l.TempDir
	if base == "" {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "hearth-mic-") // mode 0700
	if err != nil {
		e.skipped("mic_no_recorder", "")
		return
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "r.wav")
	// pw-record records until it is stopped; its time limit in the
	// allowlist stops it. An early end is a failure of its own.
	_, err = l.Command(ctx, "pw-record", "--rate", strconv.Itoa(micRate), "--channels", "1", "--format", "s16", file)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		e.skipped("mic_no_recorder", "")
		return
	}
	peak, rms, secs := level(file)
	db := func(v float64) string {
		if v == 0 {
			return "-inf dB"
		}
		return strconv.FormatFloat(20*math.Log10(v), 'f', 0, 64) + " dB"
	}
	e.item("microphone", "peak", db(peak), "level", db(rms), "recorded", strconv.FormatFloat(secs, 'f', 1, 64)+" s")
	switch {
	case secs < 0.5:
		e.find(proto.LevelFail, "mic_no_data", "")
	case peak < 1.5/32768:
		// Not even noise: muted, or nothing behind the driver.
		e.find(proto.LevelFail, "mic_silent", "")
	case peak < 0.01: // -40 dB
		e.find(proto.LevelWarn, "mic_quiet", db(peak))
	default:
		e.find(proto.LevelInfo, "mic_heard", db(peak))
	}
}

// level reads a mono 16-bit WAV file: the loudest sample and the average
// level, 1 being full scale, and the length in seconds. The sizes in the
// header are ignored: pw-record was stopped before it could fill them in.
// The first 300 ms are left out, as many microphones click when they start.
func level(file string) (peak, rms, seconds float64) {
	f, err := os.Open(file) // #nosec G304 -- our own temporary file
	if err != nil {
		return 0, 0, 0
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, micRate*2*20))
	i := strings.Index(string(b[:min(len(b), 4096)]), "data")
	if i < 0 || len(b) < i+8 {
		return 0, 0, 0
	}
	b = b[i+8:]
	seconds = float64(len(b)/2) / micRate
	b = b[min(len(b), micRate*2*3/10):]
	n := len(b) / 2
	if n == 0 {
		return 0, 0, seconds
	}
	// Some microphones sit off zero; that is not sound.
	var sum, sq float64
	for j := range n {
		sum += float64(int16(binary.LittleEndian.Uint16(b[2*j:]))) // #nosec G115 -- samples are signed
	}
	mean := sum / float64(n)
	for j := range n {
		v := (float64(int16(binary.LittleEndian.Uint16(b[2*j:]))) - mean) / 32768 // #nosec G115 -- as above
		peak = max(peak, math.Abs(v))
		sq += v * v
	}
	return peak, math.Sqrt(sq / float64(n)), seconds
}

// --- fingerprint ----------------------------------------------------------------

const (
	fprint      = "net.reactivated.Fprint"
	fprintIface = fprint + ".Device"
	touchWait   = 25 * time.Second
	enrollWait  = 60 * time.Second
)

// fingerprint asks for one touch of the reader. With an enrolled finger it
// verifies; without one it starts to enroll and stops after the first
// good touch, so nothing is stored.
func (l Local) fingerprint(ctx context.Context, e *evidence) {
	bus, done, err := l.System(ctx)
	if err != nil {
		e.skipped("fprintd_silent", "")
		return
	}
	defer done()
	var dev dbus.ObjectPath
	if err := bus.Call(ctx, fprint, "/net/reactivated/Fprint/Manager", fprint+".Manager.GetDefaultDevice", []any{&dev}); err != nil {
		switch dbusx.ErrorName(err) {
		case fprint + ".Error.NoSuchDevice":
			e.skipped("fprintd_no_reader", "")
		case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner":
			e.skipped("fprintd_missing", "")
		default:
			e.skipped("fprintd_silent", "")
		}
		return
	}
	call := func(ctx context.Context, m string, out []any, args ...any) error {
		return bus.Call(ctx, fprint, dev, fprintIface+"."+m, out, args...)
	}
	clean := func(m string, args ...any) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = call(cctx, m, nil, args...)
	}
	var fingers []string
	if err := call(ctx, "ListEnrolledFingers", []any{&fingers}, ""); err != nil && dbusx.ErrorName(err) != fprint+".Error.NoEnrolledPrints" {
		e.find(proto.LevelFail, "fingerprint_error", dbusx.ErrorName(err))
		return
	}
	if err := call(ctx, "Claim", nil, ""); err != nil {
		if dbusx.ErrorName(err) == fprint+".Error.AlreadyInUse" {
			e.skipped("fingerprint_busy", "")
			return
		}
		e.find(proto.LevelFail, "fingerprint_error", dbusx.ErrorName(err))
		return
	}
	defer clean("Release")

	wctx, cancel := context.WithTimeout(ctx, enrollWait+touchWait)
	defer cancel()
	sigs, err := bus.Watch(wctx, dbus.WithMatchObjectPath(dev), dbus.WithMatchInterface(fprintIface))
	if err != nil {
		e.find(proto.LevelFail, "fingerprint_error", "")
		return
	}
	verify := len(fingers) > 0
	const finger = "right-index-finger"
	if verify {
		err = call(ctx, "VerifyStart", nil, "any")
		if err == nil {
			defer clean("VerifyStop")
		}
	} else {
		// Enrolling asks for the password, through the desktop's dialog.
		ask, ok := bus.(interface {
			CallInteractive(ctx context.Context, dest string, path dbus.ObjectPath, method string, out []any, args ...any) error
		})
		if ok {
			err = ask.CallInteractive(ctx, fprint, dev, fprintIface+".EnrollStart", nil, finger)
		} else {
			err = call(ctx, "EnrollStart", nil, finger)
		}
		if err == nil {
			defer clean("EnrollStop")
		}
	}
	if err != nil {
		if n := dbusx.ErrorName(err); n == fprint+".Error.PermissionDenied" || strings.HasSuffix(n, ".NotAuthorized") || strings.HasSuffix(n, ".AccessDenied") {
			e.skipped("fingerprint_not_allowed", "")
			return
		}
		e.find(proto.LevelFail, "fingerprint_error", dbusx.ErrorName(err))
		return
	}
	limit := time.After(touchWait)
	bad := ""
	for {
		var sig *dbus.Signal
		select {
		case <-limit:
		case <-wctx.Done():
		case sig = <-sigs:
		}
		if sig == nil {
			if bad != "" {
				e.find(proto.LevelWarn, "fingerprint_retries", bad)
				return
			}
			e.find(proto.LevelFail, "fingerprint_no_touch", "")
			return
		}
		if sig.Name != fprintIface+".VerifyStatus" && sig.Name != fprintIface+".EnrollStatus" || len(sig.Body) < 1 {
			continue
		}
		result, _ := sig.Body[0].(string)
		switch {
		case result == "verify-match":
			e.find(proto.LevelInfo, "fingerprint_match", "")
			return
		case result == "verify-no-match":
			// Another finger; the reader did its work.
			e.find(proto.LevelInfo, "fingerprint_read", "")
			return
		case result == "enroll-stage-passed":
			e.find(proto.LevelInfo, "fingerprint_read", "")
			return
		case result == "enroll-completed":
			// A reader with a single stage has stored the print already.
			clean("EnrollStop")
			clean("DeleteEnrolledFinger", finger)
			e.find(proto.LevelInfo, "fingerprint_read", "")
			return
		case slices.Contains(retries, strings.TrimPrefix(strings.TrimPrefix(result, "verify-"), "enroll-")):
			bad = result // the reader felt a finger; let the user try again
		default:
			e.find(proto.LevelFail, "fingerprint_error", result)
			return
		}
	}
}

var retries = []string{"retry-scan", "swipe-too-short", "finger-not-centered", "remove-and-retry"}
