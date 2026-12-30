package fixd

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// guided.go holds the probes that need the user: the laptop sleeps for
// half a minute, a key is pressed, the touchpad is used, a picture is
// taken. The page explains each one and starts it only on a click. They
// need devices, so on a captured tree they only say that they cannot run.

// InputEvent is one evdev event.
type InputEvent struct {
	Type, Code uint16
	Value      int32
	At         time.Duration // since listening began
}

// Devices is the hardware the guided probes use.
type Devices interface {
	// Sleep suspends the machine with an alarm set to wake it after wake,
	// and returns how long it was asleep once it is back.
	Sleep(ctx context.Context, wake time.Duration) (time.Duration, error)
	// Frame takes one picture with /dev/<node>.
	Frame(ctx context.Context, node string) (image.Image, error)
	// Listen passes the events of /dev/input/<name> on, for each of names,
	// until fn returns false or ctx ends (which is not an error).
	Listen(ctx context.Context, names []string, fn func(name string, e InputEvent) bool) error
}

// Errors of Devices the probes tell apart.
var (
	ErrNeverSlept = errors.New("fixd: the machine did not go to sleep")
	ErrInhibited  = errors.New("fixd: something keeps the machine awake")
	ErrNoFormat   = errors.New("fixd: the camera offers no picture format Hearth can read")
)

const (
	sleepFor   = 30 * time.Second
	keysFor    = 20 * time.Second
	touchFor   = 25 * time.Second
	frameWidth = 320
	maxImage   = 32 << 10 // JPEG bytes; base64 of it fits one line
)

// --- sleep ----------------------------------------------------------------

const lowPowerIdle = "sys/devices/system/cpu/cpuidle/low_power_idle_system_residency_us"

var (
	sleepEntry = lazyre.New(`PM: suspend entry`)
	sleepError = lazyre.New(`(?i)(\bfailed\b|\berror\b|timed out|\btimeout\b|not responding|firmware crash)`)
	// ACPI table complaints and "error -22 reading vendor data" kinds of
	// lines come on every boot; what matters after a sleep is devices.
	sleepNoise = lazyre.New(`(?i)(ACPI (BIOS )?Error|ACPI: .*_DSM|correctable|errors=remount-ro)`)
)

func sleepProbe(p *probe) {
	r := p.env.Root
	mode := selected(r.Text("sys/power/mem_sleep"))
	stats := func(n string) int { v, _ := strconv.Atoi(r.Text("sys/power/suspend_stats/" + n)); return v }
	failed, idle := stats("fail"), r.Text(lowPowerIdle)
	asleep, err := p.env.Devices.Sleep(p.ctx, sleepFor)
	p.item("sleep", "mode", mode, "asleep", seconds(asleep))
	switch {
	case errors.Is(err, ErrInhibited):
		p.find(proto.LevelWarn, "sleep_inhibited", "", "")
		return
	case stats("fail") > failed:
		what := strings.TrimSpace(r.Text("sys/power/suspend_stats/last_failed_dev") + " " + r.Text("sys/power/suspend_stats/last_failed_step"))
		p.find(proto.LevelFail, "sleep_failed", what, "")
	case errors.Is(err, ErrNeverSlept):
		p.find(proto.LevelFail, "sleep_never", "", "")
		return
	case err != nil:
		p.broken(err)
		return
	case asleep < sleepFor*2/3:
		p.find(proto.LevelWarn, "sleep_woke_early", seconds(asleep), "")
	default:
		p.find(proto.LevelInfo, "sleep_ok", seconds(asleep), "")
	}
	// Modern standby that never reaches the chip's low-power state drains
	// the battery. Machines without the counter say nothing.
	if mode == "s2idle" && idle != "" && r.Text(lowPowerIdle) == idle && asleep > 0 {
		p.find(proto.LevelWarn, "sleep_shallow", "", "")
	}
	if l, ok := p.env.Sources.(interface{ Forget() }); ok {
		l.Forget() // the log from before the sleep
	}
	log := p.kernelLog()
	if at := sleepEntry.FindAllStringIndex(log, -1); len(at) > 0 {
		n := 0
		for l := range strings.Lines(log[at[len(at)-1][0]:]) {
			if sleepError.MatchString(l) && !sleepNoise.MatchString(l) {
				n++
				p.line(l)
			}
		}
		if n > 0 {
			p.find(proto.LevelWarn, "sleep_errors", strconv.Itoa(n), "")
		}
	}
}

func seconds(d time.Duration) string {
	return strconv.Itoa(int(d.Round(time.Second)/time.Second)) + " s"
}

// selected is the bracketed word of a sysfs choice: "s2idle [deep]".
func selected(s string) string {
	if _, v, ok := strings.Cut(s, "["); ok {
		v, _, _ = strings.Cut(v, "]")
		return v
	}
	return s
}

// broken reports a device that could not be used. The error text is the
// kernel's; it goes to the evidence, not to the finding's words.
func (p *probe) broken(err error) {
	if p.ctx.Err() != nil {
		return // RunProbe reports the ended call
	}
	p.find(proto.LevelFail, "device_error", err.Error(), "")
}

// --- brightness keys --------------------------------------------------------

// Key codes of input-event-codes.h.
const (
	evKey = 1
	evAbs = 3

	keyBrightnessDown  = 224
	keyBrightnessUp    = 225
	keyBrightnessCycle = 243

	absX, absY     = 0, 1
	btnLeft        = 0x110
	btnTouch       = 0x14a
	btnToolDouble  = 0x14d
	btnToolTriple  = 0x14e
	btnToolQuad    = 0x14f
	tapMax         = 300 * time.Millisecond
	touchMoveUnits = 40
)

// atkbd's report of a key without a code (drivers/input/keyboard/atkbd.c).
var unknownKey = lazyre.New(`atkbd .*Unknown key (?:pressed|released) .*code (0x[0-9a-f]+)`)

func brightnessKeys(p *probe) {
	r := p.env.Root
	var names []string
	for _, in := range r.List("sys/class/input") {
		d := "sys/class/input/" + in + "/"
		keys := r.Text(d + "capabilities/key")
		if strings.HasPrefix(in, "input") && (bit(keys, keyBrightnessUp) || bit(keys, keyBrightnessDown) || bit(keys, keyBrightnessCycle)) {
			names = append(names, eventNodes(p, d)...)
		}
	}
	levels := func() string {
		var b strings.Builder
		for _, n := range r.List("sys/class/backlight") {
			b.WriteString(r.Text("sys/class/backlight/"+n+"/brightness") + " ")
		}
		return b.String()
	}
	before := levels()
	log, _, _ := p.env.KernelLog(p.ctx)
	old := len(unknownKey.FindAllString(log, -1))
	up, down := false, false
	ctx, cancel := context.WithTimeout(p.ctx, keysFor)
	defer cancel()
	// Only these three codes are looked at: what else is typed meanwhile
	// is nobody's business.
	err := p.env.Devices.Listen(ctx, names, func(_ string, e InputEvent) bool {
		if e.Type == evKey && e.Value == 1 {
			up = up || e.Code == keyBrightnessUp || e.Code == keyBrightnessCycle
			down = down || e.Code == keyBrightnessDown || e.Code == keyBrightnessCycle
		}
		return !up || !down
	})
	if err != nil {
		p.broken(err)
		return
	}
	if up || down {
		// The desktop acts on the key a moment later.
		select {
		case <-p.ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	changed := levels() != before
	p.item("keys", "key_up", yesNo(up), "key_down", yesNo(down), "changed", yesNo(changed))
	switch {
	case up && down && changed:
		p.find(proto.LevelInfo, "keys_work", "", "")
	case up && down:
		p.find(proto.LevelFail, "keys_no_effect", "", "")
	case up || down:
		p.find(proto.LevelWarn, "keys_one_only", map[bool]string{true: "+", false: "-"}[up], "")
	case changed:
		p.find(proto.LevelInfo, "keys_by_firmware", "", "") // the keys never reach Linux
	default:
		p.find(proto.LevelFail, "keys_silent", "", "")
		if l, ok := p.env.Sources.(interface{ Forget() }); ok {
			l.Forget()
		}
		log, _, _ := p.env.KernelLog(p.ctx)
		if all := unknownKey.FindAllStringSubmatch(log, -1); len(all) > old {
			seen := map[string]bool{}
			for _, m := range all[old:] {
				seen[m[1]] = true
			}
			p.find(proto.LevelFail, "keys_unknown_code", strings.Join(sortedKeys(seen), ", "), "")
		}
	}
}

// eventNodes are an input device's event nodes ("event5").
func eventNodes(p *probe, dir string) []string {
	var out []string
	for _, n := range p.env.Root.List(dir) {
		if strings.HasPrefix(n, "event") {
			out = append(out, n)
		}
	}
	return out
}

// --- touchpad -------------------------------------------------------------

// touches follows what a touchpad was used for.
type touches struct {
	moved, tap, click bool
	fingers           int
	down              time.Duration
	touching          bool
	from              [2]int32
	have              [2]bool
	travelled         bool // since the finger came down
}

func (t *touches) add(e InputEvent) {
	switch e.Type {
	case evAbs:
		if e.Code != absX && e.Code != absY {
			return
		}
		i := e.Code - absX
		if !t.have[i] {
			t.from[i], t.have[i] = e.Value, true
			return
		}
		if d := e.Value - t.from[i]; d > touchMoveUnits || d < -touchMoveUnits {
			t.moved, t.travelled = true, true
		}
	case evKey:
		switch e.Code {
		case btnTouch:
			if e.Value == 1 {
				t.touching, t.down, t.travelled, t.have = true, e.At, false, [2]bool{}
			} else if t.touching {
				t.touching = false
				t.tap = t.tap || !t.travelled && e.At-t.down <= tapMax
			}
		case btnLeft:
			t.click = t.click || e.Value == 1
		case btnToolFinger, btnToolDouble, btnToolTriple, btnToolQuad:
			if e.Value == 1 {
				n := map[uint16]int{btnToolFinger: 1, btnToolDouble: 2, btnToolTriple: 3, btnToolQuad: 4}[e.Code]
				t.fingers = max(t.fingers, n)
			}
		}
	}
}

func (t *touches) all() bool { return t.moved && t.fingers >= 2 && (t.tap || t.click) }

func touchpadUse(p *probe) {
	r := p.env.Root
	var names []string
	for _, in := range r.List("sys/class/input") {
		d := "sys/class/input/" + in + "/"
		if strings.HasPrefix(in, "input") && isTouchpad(r, d) {
			names = append(names, eventNodes(p, d)...)
		}
	}
	if len(names) == 0 {
		p.absent("touchpad_missing")
		return
	}
	pads := map[string]*touches{}
	ctx, cancel := context.WithTimeout(p.ctx, touchFor)
	defer cancel()
	err := p.env.Devices.Listen(ctx, names, func(n string, e InputEvent) bool {
		if pads[n] == nil {
			pads[n] = &touches{}
		}
		pads[n].add(e)
		return !pads[n].all()
	})
	if err != nil {
		p.broken(err)
		return
	}
	var t touches
	for _, x := range pads {
		t.moved, t.tap, t.click, t.fingers = t.moved || x.moved, t.tap || x.tap, t.click || x.click, max(t.fingers, x.fingers)
	}
	p.item("touchpad", "moved", yesNo(t.moved), "tap", yesNo(t.tap), "click", yesNo(t.click), "fingers", strconv.Itoa(t.fingers))
	switch {
	case !t.moved && t.fingers == 0 && !t.click && !t.tap:
		p.find(proto.LevelFail, "touchpad_silent", "", "")
		return
	case t.all():
		p.find(proto.LevelInfo, "touchpad_works", "", "")
		return
	}
	if !t.moved {
		p.find(proto.LevelWarn, "touchpad_no_move", "", "")
	}
	if t.fingers < 2 {
		p.find(proto.LevelWarn, "touchpad_one_finger", "", "")
	}
	if !t.tap && !t.click {
		p.find(proto.LevelWarn, "touchpad_no_press", "", "")
	}
}

// --- camera frame -----------------------------------------------------------

func cameraFrame(p *probe) {
	node, name := "", ""
	for _, c := range cameras(p.env.Root) {
		if node == "" {
			node, name = c.node, c.name
		}
	}
	if node == "" {
		p.absent("camera_missing")
		return
	}
	img, err := p.env.Devices.Frame(p.ctx, node)
	if err != nil {
		if p.ctx.Err() == nil {
			p.find(proto.LevelFail, "camera_no_picture", name+": "+err.Error(), "")
		}
		return
	}
	small := shrink(img, frameWidth)
	mean, spread := brightnessOf(small)
	p.item(name, "node", node, "size", fmt.Sprintf("%d x %d", img.Bounds().Dx(), img.Bounds().Dy()),
		"light", strconv.Itoa(int(mean/2.55+0.5))+"%")
	if spread < 3 {
		// One colour all over: a closed shutter, or a sensor that sends
		// nothing.
		p.find(proto.LevelWarn, "camera_blank", name, "")
	}
	for q := 75; q >= 25; q -= 10 {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, small, &jpeg.Options{Quality: q}); err != nil {
			p.broken(err)
			return
		}
		if b.Len() <= maxImage {
			p.image = base64.StdEncoding.EncodeToString(b.Bytes())
			break
		}
	}
	if p.worst == "" {
		p.find(proto.LevelInfo, "camera_picture", name, "")
		p.ask = true
	}
}

// shrink averages blocks of pixels down to at most width across.
func shrink(img image.Image, width int) *image.RGBA {
	b := img.Bounds()
	k := max(1, (b.Dx()+width-1)/width)
	out := image.NewRGBA(image.Rect(0, 0, max(1, b.Dx()/k), max(1, b.Dy()/k)))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			var r, g, bl, n uint32
			for dy := range k {
				for dx := range k {
					if pt := (image.Point{X: b.Min.X + x*k + dx, Y: b.Min.Y + y*k + dy}); pt.In(b) {
						cr, cg, cb, _ := img.At(pt.X, pt.Y).RGBA()
						r, g, bl, n = r+cr>>8, g+cg>>8, bl+cb>>8, n+1
					}
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = byte(r/n), byte(g/n), byte(bl/n), 255 // #nosec G115 -- means of bytes
		}
	}
	return out
}

// brightnessOf is the mean and the standard deviation of a picture's
// light, 0 to 255.
func brightnessOf(m *image.RGBA) (mean, spread float64) {
	var sum, sq float64
	n := float64(len(m.Pix) / 4)
	for i := 0; i+3 < len(m.Pix); i += 4 {
		v := 0.299*float64(m.Pix[i]) + 0.587*float64(m.Pix[i+1]) + 0.114*float64(m.Pix[i+2])
		sum += v
		sq += v * v
	}
	mean = sum / n
	return mean, math.Sqrt(max(0, sq/n-mean*mean))
}
