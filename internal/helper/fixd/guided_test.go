package fixd

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
)

// fakeDevices acts out what the user and the hardware do.
type fakeDevices struct {
	sleep  func() (time.Duration, error)
	frame  image.Image
	err    error
	events []InputEvent
	during func()
	asked  []string
}

func (f *fakeDevices) Sleep(context.Context, time.Duration) (time.Duration, error) { return f.sleep() }
func (f *fakeDevices) Frame(_ context.Context, node string) (image.Image, error) {
	f.asked = append(f.asked, node)
	return f.frame, f.err
}
func (f *fakeDevices) Listen(_ context.Context, names []string, fn func(string, InputEvent) bool) error {
	f.asked = append(f.asked, names...)
	if f.during != nil {
		f.during()
	}
	for _, e := range f.events {
		if len(names) == 0 || !fn(names[0], e) {
			break
		}
	}
	return f.err
}

// guidedTree is a tree of the given files.
func guidedTree(t *testing.T, files map[string]string, d Devices) (*Env, func(name, text string)) {
	t.Helper()
	dir := t.TempDir()
	put := func(name, text string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil { // #nosec G703 -- a test folder
			t.Fatal(err)
		}
	}
	for n, s := range files {
		put(n, s)
	}
	r, err := sysroot.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return &Env{Root: r, Sources: Tree{Root: r}, Devices: d}, put
}

func runGuided(t *testing.T, env *Env, key string) proto.RunProbeResult {
	t.Helper()
	res, err := RunProbe(context.Background(), env, key)
	if err != nil {
		t.Fatal(err)
	}
	valid(t, res)
	if _, err := proto.EncodeLine(res); err != nil {
		t.Error(err)
	}
	return res
}

func TestGuidedNeedsDevices(t *testing.T) {
	env, _ := guidedTree(t, nil, nil)
	for _, k := range proto.HelperProbes() {
		if got := outcome(runGuided(t, env, k)); strings.HasSuffix(got, "guided_unavailable") != (k == "sleep" || strings.Contains(k, "_")) {
			t.Errorf("%s: %s", k, got)
		}
	}
}

func TestSleepProbe(t *testing.T) {
	const good = "[1.0] PM: suspend entry (deep)\n[1.1] usb 1-1: device not responding\n[2.0] PM: suspend entry (deep)\n[2.1] ACPI: PM: Waking up\n[2.2] ACPI Error: AE_NOT_FOUND\n[3] PM: suspend exit\n"
	base := map[string]string{
		"sys/power/mem_sleep": "s2idle [deep]\n", "sys/power/suspend_stats/fail": "0\n", lowPowerIdle: "5\n", treeLog: good,
	}
	for _, c := range []struct {
		name string
		put  map[string]string
		d    time.Duration
		err  error
		want string
	}{
		{"works", nil, 30 * time.Second, nil, "pass: sleep_ok"},
		{"woke early", nil, 4 * time.Second, nil, "partial: sleep_woke_early"},
		{"never slept", nil, 0, ErrNeverSlept, "fail: sleep_never"},
		{"kept awake", nil, 0, ErrInhibited, "partial: sleep_inhibited"},
		{"no alarm", nil, 0, errors.New("alarm timer: operation not supported"), "fail: device_error"},
		{"a driver refused", map[string]string{"sys/power/suspend_stats/fail": "1\n", "sys/power/suspend_stats/last_failed_dev": "i2c-SYNA\n"},
			0, ErrNeverSlept, "fail: sleep_failed"},
		{"errors after", map[string]string{treeLog: good + "[4] iwlwifi 0000:01:00.0: Failed to start INIT ucode: -110\n"},
			30 * time.Second, nil, "partial: sleep_ok sleep_errors"},
		{"shallow", map[string]string{"sys/power/mem_sleep": "[s2idle] deep\n"}, 30 * time.Second, nil, "partial: sleep_ok sleep_shallow"},
		{"deep enough", map[string]string{"sys/power/mem_sleep": "[s2idle] deep\n", lowPowerIdle: "9005\n"}, 30 * time.Second, nil, "pass: sleep_ok"},
	} {
		var put func(string, string)
		d := &fakeDevices{}
		env, put := guidedTree(t, base, d)
		if c.name == "deep enough" {
			put("sys/power/mem_sleep", "[s2idle] deep\n")
		}
		d.sleep = func() (time.Duration, error) {
			for n, s := range c.put {
				put(n, s)
			}
			return c.d, c.err
		}
		if c.name == "shallow" {
			put("sys/power/mem_sleep", "[s2idle] deep\n")
		}
		if got := outcome(runGuided(t, env, proto.ProbeSleep)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func press(code uint16) InputEvent { return InputEvent{Type: evKey, Code: code, Value: 1} }

func TestBrightnessKeys(t *testing.T) {
	// Bits 224 and 225 are in the fourth 64-bit word.
	files := map[string]string{
		"sys/class/input/input3/capabilities/key": "300000000 0 0 0\n",
		"sys/class/input/input3/name":             "Video Bus\n",
		"sys/class/input/input3/event3/dev":       "13:67\n",
		"sys/class/input/input4/capabilities/key": "fffffffffffffffe\n",
		"sys/class/input/input4/event4/dev":       "13:68\n",
		"sys/class/backlight/intel/brightness":    "50\n",
		treeLog:                                   "atkbd serio0: Unknown key pressed (translated set 2, code 0x99 on isa0060/serio0).\n",
	}
	both := []InputEvent{{Type: evKey, Code: 30, Value: 1}, press(keyBrightnessUp), press(keyBrightnessDown)}
	for _, c := range []struct {
		name   string
		events []InputEvent
		put    map[string]string
		want   string
	}{
		{"work", both, map[string]string{"sys/class/backlight/intel/brightness": "60\n"}, "pass: keys_work"},
		{"no effect", both, nil, "fail: keys_no_effect"},
		{"one", both[:2], nil, "partial: keys_one_only"},
		{"firmware", nil, map[string]string{"sys/class/backlight/intel/brightness": "60\n"}, "pass: keys_by_firmware"},
		{"silent", both[:1], nil, "fail: keys_silent"},
		{"no code", nil, map[string]string{treeLog: files[treeLog] + "atkbd serio0: Unknown key pressed (translated set 2, code 0xf8 on isa0060/serio0).\n"},
			"fail: keys_silent keys_unknown_code"},
	} {
		d := &fakeDevices{events: c.events}
		env, put := guidedTree(t, files, d)
		d.during = func() {
			for n, s := range c.put {
				put(n, s)
			}
		}
		res := runGuided(t, env, proto.ProbeBrightnessKeys)
		if got := outcome(res); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if strings.Join(d.asked, " ") != "event3" {
			t.Errorf("%s: listened to %v; only devices with the keys may be read", c.name, d.asked)
		}
		if c.name == "no code" && res.Evidence.Findings[1].Subject != "0xf8" {
			t.Errorf("subject %q", res.Evidence.Findings[1].Subject)
		}
	}
}

func TestTouches(t *testing.T) {
	at := func(ms int, e InputEvent) InputEvent { e.At = time.Duration(ms) * time.Millisecond; return e }
	touch := func(ms int, v int32) InputEvent {
		return at(ms, InputEvent{Type: evKey, Code: btnTouch, Value: v})
	}
	x := func(v int32) InputEvent { return InputEvent{Type: evAbs, Code: absX, Value: v} }
	for _, c := range []struct {
		name string
		in   []InputEvent
		want touches
	}{
		{"tap", []InputEvent{touch(0, 1), x(100), x(105), touch(90, 0)}, touches{tap: true}},
		{"long press", []InputEvent{touch(0, 1), touch(900, 0)}, touches{}},
		{"swipe", []InputEvent{touch(0, 1), x(100), x(400), touch(90, 0)}, touches{moved: true}},
		{"jump between touches", []InputEvent{touch(0, 1), x(100), touch(900, 0), touch(1000, 1), x(900), touch(2000, 0)}, touches{}},
		{"two fingers", []InputEvent{press(btnToolFinger), press(btnToolDouble), press(btnLeft)}, touches{click: true, fingers: 2}},
	} {
		var got touches
		for _, e := range c.in {
			got.add(e)
		}
		if got.moved != c.want.moved || got.tap != c.want.tap || got.click != c.want.click || got.fingers != c.want.fingers {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

func TestTouchpadUse(t *testing.T) {
	dir := t.TempDir()
	copyTree(t, filepath.Join(trees, "example-laptop-healthy"), dir)
	if err := os.MkdirAll(filepath.Join(dir, "sys/class/input/input7/event7"), 0o750); err != nil {
		t.Fatal(err)
	}
	r, err := sysroot.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	x := func(v int32) InputEvent { return InputEvent{Type: evAbs, Code: absX, Value: v} }
	for want, events := range map[string][]InputEvent{
		"fail: touchpad_silent":                          nil,
		"pass: touchpad_works":                           {press(btnTouch), x(1), x(900), press(btnToolDouble), press(btnLeft)},
		"partial: touchpad_one_finger":                   {press(btnTouch), x(1), x(900), press(btnToolFinger), press(btnLeft)},
		"partial: touchpad_no_move touchpad_one_finger":  {press(btnLeft)},
		"partial: touchpad_one_finger touchpad_no_press": {press(btnTouch), x(1), x(900)},
	} {
		env := &Env{Root: r, Sources: Tree{Root: r}, Devices: &fakeDevices{events: events}}
		if got := outcome(runGuided(t, env, proto.ProbeTouchpadUse)); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

func picture(w, h int, f func(x, y int) color.Color) image.Image {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, f(x, y))
		}
	}
	return m
}

func TestCameraFrame(t *testing.T) {
	files := map[string]string{"sys/class/video4linux/video0/name": "Cam\n", "sys/class/video4linux/video0/index": "0\n",
		"sys/class/video4linux/video1/name": "Cam\n", "sys/class/video4linux/video1/index": "1\n"}
	noise := func(x, y int) color.Color {
		v := uint32(x*2654435761+y*40503) * 2246822519               // #nosec G115 -- a hash
		return color.RGBA{byte(v), byte(v >> 8), byte(v >> 16), 255} // #nosec G115 -- the low byte is meant
	}
	for want, d := range map[string]*fakeDevices{
		"needs_user: camera_picture": {frame: picture(1280, 720, noise)},
		"partial: camera_blank":      {frame: picture(640, 480, func(int, int) color.Color { return color.Black })},
		"fail: camera_no_picture":    {err: ErrNoFormat},
	} {
		env, _ := guidedTree(t, files, d)
		res := runGuided(t, env, proto.ProbeCameraFrame)
		if got := outcome(res); got != want {
			t.Errorf("%s, want %s", got, want)
		}
		if strings.Join(d.asked, " ") != "video0" {
			t.Errorf("asked %v", d.asked)
		}
		if d.frame == nil {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(res.Image)
		if err != nil {
			t.Fatal(err)
		}
		if m, err := jpeg.Decode(bytes.NewReader(b)); err != nil || m.Bounds().Dx() != 320 {
			t.Errorf("%s: %v", want, err)
		}
	}
	env, _ := guidedTree(t, nil, &fakeDevices{})
	if got := outcome(runGuided(t, env, proto.ProbeCameraFrame)); !strings.HasSuffix(got, ": camera_missing") {
		t.Error(got)
	}
}

func TestDecodeFrame(t *testing.T) {
	near := func(m image.Image, x, y int, want color.RGBA) {
		t.Helper()
		r, g, b, _ := m.At(x, y).RGBA()
		for i, p := range [][2]int{{int(r >> 8), int(want.R)}, {int(g >> 8), int(want.G)}, {int(b >> 8), int(want.B)}} {
			if d := p[0] - p[1]; d > 12 || d < -12 {
				t.Errorf("(%d,%d) channel %d is %d, want about %d", x, y, i, p[0], p[1])
			}
		}
	}
	white, red := color.RGBA{255, 255, 255, 255}, color.RGBA{255, 0, 0, 255}
	// 4 x 2: white on the left, red on the right, rows padded to 12 bytes.
	row := []byte{235, 128, 235, 128, 81, 90, 81, 240, 0, 0, 0, 0}
	m, err := decodeFrame(pixYUYV, 4, 2, 12, append(bytes.Clone(row), row...))
	if err != nil {
		t.Fatal(err)
	}
	near(m, 0, 1, white)
	near(m, 3, 1, red)
	luma := []byte{235, 235, 81, 81, 235, 235, 81, 81}
	if m, err = decodeFrame(pixNV12, 4, 2, 4, append(bytes.Clone(luma), 128, 128, 90, 240)); err != nil {
		t.Fatal(err)
	}
	near(m, 0, 0, white)
	near(m, 2, 1, red)
	if m, err = decodeFrame(pixYU12, 4, 2, 4, append(bytes.Clone(luma), 128, 90, 128, 240)); err != nil {
		t.Fatal(err)
	}
	near(m, 1, 1, white)
	near(m, 3, 0, red)

	// A motion JPEG frame without its Huffman tables.
	var b bytes.Buffer
	if err := jpeg.Encode(&b, picture(16, 16, func(int, int) color.Color { return red }), nil); err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(b.Bytes(), huffman)
	if i < 0 {
		t.Fatal("no tables to remove")
	}
	bare := append(bytes.Clone(b.Bytes()[:i]), b.Bytes()[i+len(huffman):]...)
	if _, err := jpeg.Decode(bytes.NewReader(bare)); err == nil {
		t.Fatal("the tables were not needed")
	}
	if m, err = decodeFrame(pixMJPG, 16, 16, 0, bare); err != nil {
		t.Fatal(err)
	}
	near(m, 8, 8, red)
}

func FuzzDecodeFrame(f *testing.F) {
	f.Add(uint8(0), uint16(4), uint16(2), uint16(8), []byte("0123456789abcdef"))
	f.Add(uint8(1), uint16(4), uint16(2), uint16(4), []byte{0xff, 0xd8, 0xff, 0xda, 0, 1})
	f.Fuzz(func(_ *testing.T, k uint8, w, h, stride uint16, b []byte) {
		if h == 0 || int(w)*int(h) > 1<<16 {
			return
		}
		_, _ = decodeFrame([]uint32{pixYUYV, pixMJPG, pixNV12, pixYU12, 0}[k%5], int(w), int(h), int(stride), b)
	})
}
