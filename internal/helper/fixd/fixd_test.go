package fixd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/jsonschema"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/recipes"
)

const trees = "testdata/sysroots"

func openTree(t testing.TB, dir string) *Env {
	t.Helper()
	r, err := sysroot.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return &Env{Root: r, Sources: Tree{Root: r}}
}

// valid checks v against the schema its Go type generates, which the drift
// test keeps equal to the committed one the Hearth side uses.
func valid(t testing.TB, v any) {
	t.Helper()
	s, err := jsonschema.For(reflect.TypeOf(v))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(b); err != nil {
		t.Errorf("breaks its schema: %v\n%s", err, b)
	}
}

// outcome is a result as "status: code code ...".
func outcome(r proto.RunProbeResult) string {
	out := r.Status + ":"
	for _, f := range r.Evidence.Findings {
		out += " " + f.Code
	}
	return out
}

// Every probe on every example tree. Trees captured from real machines
// join the folder and are covered by TestEveryTree.
func TestProbesOnExampleTrees(t *testing.T) {
	want := map[string]map[string]string{
		"example-laptop-healthy": {
			"brightness":  "pass: backlight_single",
			"camera":      "pass: camera_found",
			"touchpad":    "pass: touchpad_found",
			"fingerprint": "pass: fingerprint_supported fprintd_ready",
			"wireless":    "pass: radios_ready",
			"battery":     "pass: battery_healthy temperatures_ok",
			"drivers":     "pass: drivers_complete",
			"firmware":    "pass: firmware_current",
		},
		"example-laptop-broken": {
			"brightness":  "partial: backlight_competing",
			"camera":      "fail: camera_mipi",
			"touchpad":    "fail: touchpad_missing touchpad_i2c_errors touchpad_other_bus",
			"fingerprint": "fail: fingerprint_unsupported",
			"wireless":    "fail: radio_hard_blocked radio_soft_blocked firmware_missing bluetooth_errors",
			"battery":     "fail: battery_failing temperature_critical temperature_high",
			"drivers":     "partial: pci_display_no_driver pci_card_reader_no_driver firmware_missing firmware_missing microcode_missing",
			"firmware":    "partial: firmware_update",
		},
		"example-desktop": {
			"brightness":  "skipped: backlight_missing",
			"camera":      "skipped: camera_missing",
			"touchpad":    "skipped: touchpad_missing",
			"fingerprint": "skipped: fingerprint_none",
			"wireless":    "skipped: radio_missing",
			"battery":     "pass: temperatures_ok",
			"drivers":     "pass: drivers_complete",
			"firmware":    "skipped: fwupd_missing",
		},
		"example-bare": {
			"brightness":  "fail: backlight_missing",
			"camera":      "fail: camera_missing",
			"touchpad":    "fail: kernel_log_unreadable touchpad_missing",
			"fingerprint": "skipped: fingerprint_none",
			"wireless":    "fail: kernel_log_unreadable radio_missing",
			"battery":     "pass: battery_healthy sensors_missing",
			"drivers":     "partial: kernel_log_unreadable",
			"firmware":    "skipped: fwupd_missing",
		},
	}
	for tree, probes := range want {
		env := openTree(t, filepath.Join(trees, tree))
		if len(probes) != len(proto.Probes) {
			t.Errorf("%s: %d probes in the table, want %d", tree, len(probes), len(proto.Probes))
		}
		for key, w := range probes {
			res, err := RunProbe(context.Background(), env, key)
			if err != nil {
				t.Errorf("%s %s: %v", tree, key, err)
				continue
			}
			if got := outcome(res); got != w {
				t.Errorf("%s %s\n got %s\nwant %s", tree, key, got, w)
			}
		}
	}
}

func treeNames(t testing.TB) []string {
	t.Helper()
	es, err := os.ReadDir(trees)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// Any tree, captured ones included: every probe returns a status and
// evidence that the protocol accepts and that fits one line.
func TestEveryTree(t *testing.T) {
	for _, tree := range treeNames(t) {
		env := openTree(t, filepath.Join(trees, tree))
		valid(t, Machine(env.Root, []byte("salt")))
		for _, key := range proto.Probes {
			res, err := RunProbe(context.Background(), env, key)
			if err != nil {
				t.Errorf("%s %s: %v", tree, key, err)
				continue
			}
			valid(t, res)
			if len(res.Evidence.Findings) == 0 {
				t.Errorf("%s %s: no finding", tree, key)
			}
			if _, err := proto.EncodeLine(res); err != nil {
				t.Errorf("%s %s: %v", tree, key, err)
			}
		}
	}
}

func TestProbeListsAgree(t *testing.T) {
	if len(probes) != len(proto.HelperProbes()) {
		t.Fatalf("%d probes, protocol lists %d", len(probes), len(proto.HelperProbes()))
	}
	helper := proto.HelperProbes()
	for _, typ := range []reflect.Type{reflect.TypeFor[proto.RunProbeArgs](), reflect.TypeFor[proto.RunProbeResult]()} {
		f, _ := typ.FieldByName("Probe")
		if got := f.Tag.Get("schema"); got != "enum="+strings.Join(helper, "|") {
			t.Errorf("%s: %s", typ, got)
		}
	}
	for _, k := range []string{"", "microphone", "../x"} {
		var pe *proto.Error
		if _, err := RunProbe(context.Background(), openTree(t, filepath.Join(trees, "example-bare")), k); !errors.As(err, &pe) || pe.Code != proto.CodeBadArgs {
			t.Errorf("probe %q: %v", k, err)
		}
	}
}

func TestFindingDetails(t *testing.T) {
	env := openTree(t, filepath.Join(trees, "example-laptop-broken"))
	res, err := RunProbe(context.Background(), env, proto.ProbeDrivers)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range res.Evidence.Findings {
		got[f.Subject] = f.Package
	}
	want := map[string]string{
		"rtw89/rtw8852b_fw-1.bin": "firmware-realtek",
		"i915/adlp_dmc.bin":       "firmware-misc-nonfree", // Debian 12; trixie has firmware-intel-graphics
		"":                        "intel-microcode",
		"10de:25a2 NVIDIA Corporation GA107M [GeForce RTX 3050 Mobile]": "",
		"10ec:522a": "",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if n := len(res.Evidence.Log); n != 2 {
		t.Errorf("%d log lines: %q", n, res.Evidence.Log)
	}
}

func TestMachine(t *testing.T) {
	env := openTree(t, filepath.Join(trees, "example-laptop-healthy"))
	m := Machine(env.Root, []byte("one"))
	if m.ProductVersion != "ExampleBook 14 Gen 1" || !m.Laptop || m.Threads != 4 || m.OSID != "debian" || m.OSVersion != "13" ||
		m.Kernel != "6.12.57+deb13-amd64" || m.CPU != "12th Gen Intel(R) Core(TM) i5-1240P" {
		t.Errorf("%+v", m)
	}
	if len(m.GPUs) != 1 || m.GPUs[0] != (proto.GPU{ID: "8086:46a6", Name: "Intel Corporation Alder Lake-P GT2 [Iris Xe Graphics]", Driver: "i915"}) {
		t.Errorf("gpus %+v", m.GPUs)
	}
	if again := Machine(env.Root, []byte("one")); again.MachineHash != m.MachineHash {
		t.Error("the hash is not stable")
	}
	if other := Machine(env.Root, []byte("two")); other.MachineHash == m.MachineHash {
		t.Error("the hash does not depend on the salt")
	}
	d := Machine(openTree(t, filepath.Join(trees, "example-desktop")).Root, nil)
	if d.ProductName != "" || d.ProductVersion != "" || d.Laptop {
		t.Errorf("unset DMI fields kept: %+v", d)
	}
}

func TestSalt(t *testing.T) {
	dir := t.TempDir()
	a, err := Salt(dir)
	if err != nil || len(a) != saltSize {
		t.Fatalf("%d bytes, %v", len(a), err)
	}
	b, err := Salt(dir)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("a second call changed it: %v", err)
	}
	fi, err := os.Stat(filepath.Join(dir, saltName))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", fi.Mode(), err)
	}
	if err := os.WriteFile(filepath.Join(dir, saltName), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Salt(dir); err == nil {
		t.Fatal("a damaged salt was used")
	}
}

func TestScrub(t *testing.T) {
	s := NewScrubber("thinkbox", "ab", "sami")
	for in, want := range map[string]string{
		"usb 1-4: SerialNumber: 200901010001":                         "usb 1-4: SerialNumber: <serial>",
		"wlp0s20f3: authenticate with 9c:3d:cf:00:11:22 (local)":      "wlp0s20f3: authenticate with <mac> (local)",
		"[UFW BLOCK] MAC=9c:3d:cf:00:11:22:aa:bb:cc:dd:ee:ff:08:00 x": "[UFW BLOCK] MAC=<mac> x",
		"SRC=192.168.1.20 DST=fe80:0:0:0:12:34:56:78":                 "SRC=<ip> DST=<ip>",
		"root=UUID=3f6d1c2a-8b4e-4f1a-9c3d-2e5f7a8b9c0d ro":           "root=UUID=<uuid> ro",
		"/dev/mapper/thinkbox--vg-root on /home/sami/x":               "/dev/mapper/<name>--vg-root on /home/<user>/x",
		"iwlwifi 0000:00:14.3: loaded firmware version 89.4d42c933.0": "iwlwifi 0000:00:14.3: loaded firmware version 89.4d42c933.0",
		"abacus thinkboxes ab":                                        "abacus thinkboxes ab",
		"Hostname set to <thinkbox>.":                                 "Hostname set to <<name>>.",
	} {
		for _, end := range []string{"", "\n", "\r\n"} {
			if got := s.Line(in + end); got != want {
				t.Errorf("%q\n got %q\nwant %q", in+end, got, want)
			}
		}
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for n, b := range files {
		p := filepath.Join(dir, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func capTo(t *testing.T, env *Env, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	out, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	if _, err := Capture(context.Background(), env, out, names...); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A captured tree must answer every probe exactly as the machine did: this
// is what fails when a probe starts reading a file capture does not save.
func TestCaptureKeepsEveryAnswer(t *testing.T) {
	for _, tree := range treeNames(t) {
		env := openTree(t, filepath.Join(trees, tree))
		again := openTree(t, capTo(t, env))
		if a, b := Machine(env.Root, nil), Machine(again.Root, nil); !reflect.DeepEqual(a, b) {
			t.Errorf("%s: machine\n%+v\n%+v", tree, a, b)
		}
		for _, key := range proto.Probes {
			a, err1 := RunProbe(context.Background(), env, key)
			b, err2 := RunProbe(context.Background(), again, key)
			if err1 != nil || err2 != nil || !reflect.DeepEqual(a, b) {
				t.Errorf("%s %s differs after capture\n%+v %v\n%+v %v", tree, key, a, err1, b, err2)
			}
		}
	}
}

// Everything that names the machine or its owner, planted where a real
// system has it, must be missing from the capture and from the evidence.
func TestNothingPersonalLeaves(t *testing.T) {
	dir := t.TempDir()
	copyTree(t, filepath.Join(trees, "example-laptop-healthy"), dir)
	log, err := os.ReadFile(filepath.Join(dir, treeLog)) // #nosec G304 -- test file
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, map[string]string{
		"etc/hostname":                                                    "samisbox\n",
		"etc/machine-id":                                                  "5ec7e75ec7e75ec7e75ec7e75ec7e700\n",
		"sys/class/dmi/id/product_serial":                                 "SERIAL-A1\n",
		"sys/class/dmi/id/product_uuid":                                   "3f6d1c2a-8b4e-4f1a-9c3d-2e5f7a8b9c0d\n",
		"sys/class/dmi/id/chassis_asset_tag":                              "ASSET-77\n",
		"sys/class/net/wlp0s20f3/address":                                 "9c:3d:cf:00:11:22\n",
		"sys/bus/usb/devices/1-9/idVendor":                                "05ac\n",
		"sys/bus/usb/devices/1-9/idProduct":                               "12a8\n",
		"sys/bus/usb/devices/1-9/product":                                 "Sami's iPhone\n",
		"sys/bus/usb/devices/1-9/serial":                                  "SERIAL-B2\n",
		"sys/class/input/input20/name":                                    "Sami's Keyboard\n",
		"sys/class/input/input7/uniq":                                     "SERIAL-C3\n",
		"sys/class/power_supply/BAT0/serial_number":                       "SERIAL-D4\n",
		"sys/class/power_supply/hid-9c:3d:cf:00:11:22-battery/type":       "Battery\n",
		"sys/class/power_supply/hid-9c:3d:cf:00:11:22-battery/scope":      "Device\n",
		"sys/class/power_supply/hid-9c:3d:cf:00:11:22-battery/model_name": "Sami's Mouse\n",
		"sys/class/video4linux/video0/device/uevent":                      "DRIVER=uvcvideo\nHID_UNIQ=SERIAL-E5\n",
		"proc/cpuinfo":                                                    "processor : 0\nvendor_id : GenuineIntel\nmodel name : X\nSerial : SERIAL-F6\n",
		treeLog: string(log) + "usb 1-9: SerialNumber: SERIAL-B2\n" +
			"Command line: root=UUID=3f6d1c2a-8b4e-4f1a-9c3d-2e5f7a8b9c0d hostname=samisbox\n" +
			"Bluetooth: hci0: samisbox failed for 9c:3d:cf:00:11:22 owner sami\n" +
			"i2c_hid_acpi i2c-X:00: failed on samisbox SerialNumber: SERIAL-G7\n",
	})
	env := openTree(t, dir)
	banned := []string{"samisbox", "sami", "serial-", "asset-77", "9c:3d", "3f6d1c2a", "5ec7e75e"}
	check := func(where, s string) {
		for _, b := range banned {
			if strings.Contains(strings.ToLower(s), b) {
				t.Errorf("%s holds %q:\n%s", where, b, s)
			}
		}
	}
	out := capTo(t, env, "sami")
	err = filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		check("path", strings.TrimPrefix(p, out))
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(p) // #nosec G304 G122 -- test file
		check(p, string(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := json.Marshal(Machine(env.Root, nil))
	check("machine", string(m))
	// The user's name is only known to capture; probes know the hostname.
	banned = slices.DeleteFunc(banned, func(s string) bool { return s == "sami" })
	for _, key := range proto.Probes {
		res, err := RunProbe(context.Background(), env, key)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(res)
		check(key, string(b))
	}
}

// Hostile firmware strings: long, many, with control characters. The
// evidence stays bounded and valid.
func TestEvidenceIsBounded(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("Ж\x1b[31m\u202e", 600)
	files := map[string]string{"sys/class/dmi/id/chassis_type": "10\n", "sys/class/dmi/id/sys_vendor": long}
	for i := range 60 {
		d := "sys/class/hwmon/hwmon" + string(rune('A'+i%26)) + string(rune('a'+i/26)) + "/"
		files[d+"name"] = long
		for _, j := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13", "14"} {
			files[d+"temp"+j+"_input"], files[d+"temp"+j+"_crit"], files[d+"temp"+j+"_label"] = "99000", "100000", long
		}
	}
	var log strings.Builder
	for i := range 500 {
		log.WriteString("i2c_hid_acpi x" + string(rune('a'+i%26)) + ": failed " + long + "\n")
	}
	files[treeLog] = log.String()
	put(t, dir, files)
	env := openTree(t, dir)
	valid(t, Machine(env.Root, nil))
	for _, key := range proto.Probes {
		res, err := RunProbe(context.Background(), env, key)
		if err != nil {
			t.Fatal(err)
		}
		valid(t, res)
		if b, err := proto.EncodeLine(res); err != nil || len(b) > 60<<10 {
			t.Errorf("%s: %d bytes, %v", key, len(b), err)
		}
	}
}

func TestCancelledProbeIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunProbe(ctx, openTree(t, filepath.Join(trees, "example-bare")), proto.ProbeCamera); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestTreeName(t *testing.T) {
	for tree, want := range map[string]string{
		"example-laptop-healthy": "example-examplebook-14-gen-1",
		"example-laptop-broken":  "example-ex200",
		"example-desktop":        "example-boards-inc",
	} {
		if got := TreeName(openTree(t, filepath.Join(trees, tree)).Root); got != want {
			t.Errorf("%s: %s", tree, got)
		}
	}
	if got := TreeName(openTree(t, t.TempDir()).Root); got != "unknown-machine" {
		t.Error(got)
	}
}

// --- live sources --------------------------------------------------------

type fakeBus struct {
	dbusx.Bus
	err     error
	devices map[dbus.ObjectPath]map[string]dbus.Variant
	readers []dbus.ObjectPath
}

func (f *fakeBus) Call(_ context.Context, _ string, _ dbus.ObjectPath, method string, out []any, _ ...any) error {
	if f.err != nil {
		return f.err
	}
	switch method {
	case "org.freedesktop.UPower.EnumerateDevices":
		var ps []dbus.ObjectPath
		for p := range f.devices {
			ps = append(ps, p)
		}
		*out[0].(*[]dbus.ObjectPath) = ps
	case "net.reactivated.Fprint.Manager.GetDevices":
		*out[0].(*[]dbus.ObjectPath) = f.readers
	default:
		return errors.New("unexpected " + method)
	}
	return nil
}

func (f *fakeBus) GetAll(_ context.Context, _ string, p dbus.ObjectPath, _ string) (map[string]dbus.Variant, error) {
	return f.devices[p], nil
}

func live(b *fakeBus) *Live {
	return &Live{Bus: func(context.Context) (dbusx.Bus, func(), error) { return b, func() {}, nil }}
}

func TestLiveBatteries(t *testing.T) {
	v := dbus.MakeVariant
	b := &fakeBus{devices: map[dbus.ObjectPath]map[string]dbus.Variant{
		"/bat": {"Type": v(uint32(2)), "PowerSupply": v(true), "IsPresent": v(true), "NativePath": v("BAT0"), "Serial": v("S-1"),
			"EnergyFull": v(40.0), "EnergyFullDesign": v(50.0), "Percentage": v(70.0), "ChargeCycles": v(int32(-1))},
		"/mouse": {"Type": v(uint32(2)), "PowerSupply": v(false), "IsPresent": v(true)},
		"/line":  {"Type": v(uint32(1)), "PowerSupply": v(true)},
	}}
	got, err := live(b).Batteries(context.Background())
	if err != nil || !reflect.DeepEqual(got, []Battery{{Name: "BAT0", Health: 80, Charge: 70}}) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := live(&fakeBus{err: errors.New("gone")}).Batteries(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestLiveFingerprintReaders(t *testing.T) {
	n, err := live(&fakeBus{readers: []dbus.ObjectPath{"/a"}}).FingerprintReaders(context.Background())
	if n != 1 || err != nil {
		t.Fatal(n, err)
	}
	n, err = live(&fakeBus{err: dbus.Error{Name: noFprintDev}}).FingerprintReaders(context.Background())
	if n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if _, err = live(&fakeBus{err: dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}}).FingerprintReaders(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestLiveKernelLog(t *testing.T) {
	calls, out := 0, ""
	l := &Live{Run: func(_ context.Context, name string, args ...string) (safeexec.Result, error) {
		calls++
		if err := safeexec.Check(name, args...); err != nil {
			t.Error(err)
		}
		return safeexec.Result{Stdout: []byte(out)}, nil
	}}
	// Exit 0 with nothing to show is what a refused journal looks like.
	if _, _, err := l.KernelLog(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	out = "Linux version 6\n"
	for range 3 {
		if s, _, err := l.KernelLog(context.Background()); s != out || err != nil {
			t.Fatal(s, err)
		}
	}
	if calls != 2 {
		t.Errorf("%d journalctl runs, want one kept for the run", calls)
	}
}

func FuzzProbeLog(f *testing.F) {
	f.Add("iwlwifi 0000:00:14.3: Direct firmware load for iwlwifi-1.ucode failed with error -2\n")
	f.Add("r8169 0000:02:00.0: firmware: failed to load ../../etc/x (-2)\nBluetooth: hci0: error\n")
	f.Fuzz(func(t *testing.T, log string) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, treeDir), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, treeLog), []byte(log), 0o600); err != nil {
			t.Fatal(err)
		}
		env := openTree(t, dir)
		for _, key := range []string{proto.ProbeTouchpad, proto.ProbeWireless, proto.ProbeDrivers} {
			res, err := RunProbe(context.Background(), env, key)
			if err != nil {
				t.Fatal(err)
			}
			valid(t, res)
		}
	})
}

// Each firmware package a probe can name has a recipe that installs it.
func TestFirmwarePackagesHaveRecipes(t *testing.T) {
	for _, p := range firmwarePackages {
		for _, pkg := range []string{p.pkg, p.before13} {
			if pkg == "" {
				continue
			}
			if b, err := recipes.FS.ReadFile(pkg + ".json"); err != nil || !strings.Contains(string(b), `"package": "`+pkg+`"`) {
				t.Errorf("%s: no recipe (%v)", pkg, err)
			}
		}
	}
}
