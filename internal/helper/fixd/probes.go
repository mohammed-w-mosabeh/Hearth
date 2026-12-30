package fixd

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Bounds on one probe's evidence, so a reply stays well under the
// protocol's 64 KiB.
const (
	maxFindings = 24
	maxItems    = 20
	maxFacts    = 12
	maxFact     = 120 // bytes, names and values
	maxLogLines = 20
)

// probe collects one probe's evidence.
type probe struct {
	ctx     context.Context
	env     *Env
	scrub   *Scrubber
	ev      proto.Evidence
	worst   string // highest level found, kept findings or not
	skipped bool
	ask     bool   // only the user can tell
	image   string // base64 JPEG
}

var probes = map[string]func(p *probe){
	proto.ProbeBrightness:  brightness,
	proto.ProbeCamera:      camera,
	proto.ProbeTouchpad:    touchpad,
	proto.ProbeFingerprint: fingerprint,
	proto.ProbeWireless:    wireless,
	proto.ProbeBattery:     battery,
	proto.ProbeDrivers:     drivers,
	proto.ProbeFirmware:    firmware,

	proto.ProbeSleep:          sleepProbe,
	proto.ProbeBrightnessKeys: brightnessKeys,
	proto.ProbeTouchpadUse:    touchpadUse,
	proto.ProbeCameraFrame:    cameraFrame,
}

// RunProbe runs one probe. The automatic ones only read; the guided ones
// use a device (guided.go).
func RunProbe(ctx context.Context, env *Env, key string) (proto.RunProbeResult, error) {
	fn, ok := probes[key]
	if !ok {
		return proto.RunProbeResult{}, proto.Errorf(proto.CodeBadArgs, "unknown probe")
	}
	p := &probe{ctx: ctx, env: env, scrub: hostScrubber(env.Root),
		ev: proto.Evidence{Findings: []proto.Finding{}, Items: []proto.Item{}, Log: []string{}}}
	if slices.Contains(proto.GuidedProbes, key) && env.Devices == nil {
		p.skip("guided_unavailable")
	} else {
		fn(p)
	}
	if err := ctx.Err(); err != nil {
		return proto.RunProbeResult{}, err
	}
	return proto.RunProbeResult{Probe: key, Status: p.status(), Evidence: p.ev, Image: p.image}, nil
}

// status follows from the findings: any failure fails, any warning makes
// it partial.
func (p *probe) status() string {
	switch {
	case p.worst == proto.LevelFail:
		return proto.StatusFail
	case p.worst == proto.LevelWarn:
		return proto.StatusPartial
	case p.skipped:
		return proto.StatusSkipped
	case p.ask:
		return proto.StatusNeedsUser
	}
	return proto.StatusPass
}

func (p *probe) find(level, code, subject, pkg string) {
	if level == proto.LevelFail || level == proto.LevelWarn && p.worst == "" {
		p.worst = level
	}
	if len(p.ev.Findings) < maxFindings {
		p.ev.Findings = append(p.ev.Findings, proto.Finding{Code: code, Level: level, Subject: sysroot.Clean(subject, 300), Package: pkg})
	}
}

// skip ends a probe with nothing to test.
func (p *probe) skip(code string) {
	p.skipped = true
	p.find(proto.LevelInfo, code, "", "")
}

// absent reports hardware every laptop has: missing there is a failure,
// on a desktop there is nothing to test.
func (p *probe) absent(code string) {
	if isLaptop(p.env.Root) {
		p.find(proto.LevelFail, code, "", "")
	} else {
		p.skip(code)
	}
}

// item adds a device; facts are key, value pairs, empty values left out.
func (p *probe) item(name string, facts ...string) {
	if len(p.ev.Items) == maxItems {
		return
	}
	it := proto.Item{Name: sysroot.Clean(name, maxFact), Facts: []proto.Fact{}}
	for i := 0; i+1 < len(facts) && len(it.Facts) < maxFacts; i += 2 {
		if v := sysroot.Clean(facts[i+1], maxFact); v != "" {
			it.Facts = append(it.Facts, proto.Fact{Key: facts[i], Value: v})
		}
	}
	p.ev.Items = append(p.ev.Items, it)
}

func (p *probe) line(l string) {
	l = p.scrub.Line(l)
	if len(p.ev.Log) < maxLogLines && !slices.Contains(p.ev.Log, l) {
		p.ev.Log = append(p.ev.Log, l)
	}
}

// kernelLog returns the log, or records that it could not be read: a
// probe that did not see the log must not claim a clean one.
func (p *probe) kernelLog() string {
	log, cut, err := p.env.KernelLog(p.ctx)
	if err != nil {
		p.find(proto.LevelWarn, "kernel_log_unreadable", "", "")
		return ""
	}
	if cut {
		p.find(proto.LevelInfo, "kernel_log_cut", "", "")
	}
	return log
}

// matching adds the lines of log that match re and returns how many
// there were.
func (p *probe) matching(log string, re *lazyre.Regexp) int {
	n := 0
	for l := range strings.Lines(log) {
		if re.MatchString(l) {
			n++
			p.line(l)
		}
	}
	return n
}

// --- brightness ----------------------------------------------------------

func brightness(p *probe) {
	r := p.env.Root
	names := r.List("sys/class/backlight")
	if len(names) == 0 {
		p.absent("backlight_missing")
		return
	}
	for _, n := range names {
		d := "sys/class/backlight/" + n + "/"
		top, err := strconv.Atoi(r.Text(d + "max_brightness"))
		p.item(n, "type", r.Text(d+"type"), "brightness", r.Text(d+"brightness"),
			"actual", r.Text(d+"actual_brightness"), "max", r.Text(d+"max_brightness"))
		if err != nil || top < 1 {
			p.find(proto.LevelFail, "backlight_no_range", n, "")
		}
	}
	if len(names) > 1 {
		p.find(proto.LevelWarn, "backlight_competing", strings.Join(names, ", "), "")
	} else {
		p.find(proto.LevelInfo, "backlight_single", names[0], "")
	}
}

// --- camera --------------------------------------------------------------

// Intel image processors that need the libcamera stack for a MIPI camera
// (kernel drivers intel-ipu6 and intel-ipu7).
var ipuIDs = map[string]string{
	"8086:9a19": "IPU6", "8086:4e19": "IPU6", "8086:465d": "IPU6", "8086:462e": "IPU6",
	"8086:a75d": "IPU6", "8086:7d19": "IPU6", "8086:645d": "IPU7", "8086:b05d": "IPU7",
}

func camera(p *probe) {
	r := p.env.Root
	ipu := ""
	for _, d := range pciDevices(r) {
		if k := ipuIDs[d.id()]; k != "" {
			ipu = "Intel " + k
			p.item(ipu, "id", d.id(), "driver", d.driver)
		}
	}
	cams := map[string]bool{}
	for _, c := range cameras(r) {
		p.item(c.name, "node", c.node, "driver", c.driver)
		cams[c.name] = true
	}
	switch {
	case len(cams) > 0:
		p.find(proto.LevelInfo, "camera_found", strings.Join(sortedKeys(cams), ", "), "")
	case ipu != "":
		p.find(proto.LevelFail, "camera_mipi", ipu, "")
	default:
		p.absent("camera_missing")
	}
}

type cameraNode struct{ node, name, driver string }

func cameras(r *sysroot.Root) []cameraNode {
	var out []cameraNode
	for _, v := range r.List("sys/class/video4linux") {
		d := "sys/class/video4linux/" + v + "/"
		name := r.Text(d + "name")
		// A camera has more nodes (metadata, and dozens of raw IPU ones);
		// index 0 is the picture.
		if idx := r.Text(d + "index"); idx != "" && idx != "0" || strings.HasPrefix(name, "Intel IPU") {
			continue
		}
		out = append(out, cameraNode{node: v, name: name, driver: uevent(r, d+"device/")["DRIVER"]})
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// --- touchpad ------------------------------------------------------------

const btnToolFinger = 0x145 // input-event-codes.h

// bit reads one bit of a sysfs capability bitmap: hex longs, highest
// first, 64 bits each on every machine Hearth runs on.
func bit(bitmap string, n int) bool {
	words := strings.Fields(bitmap)
	i := len(words) - 1 - n/64
	if i < 0 {
		return false
	}
	w, ok := new(big.Int).SetString(words[i], 16)
	return ok && w.Bit(n%64) == 1
}

// isTouchpad is udev's test: absolute position and a finger tool, no pen.
func isTouchpad(r *sysroot.Root, dir string) bool {
	keys := r.Text(dir + "capabilities/key")
	return bit(r.Text(dir+"capabilities/abs"), 0) && bit(keys, btnToolFinger) && !bit(keys, 0x140) &&
		!bit(r.Text(dir+"properties"), 1) // not a touchscreen (INPUT_PROP_DIRECT)
}

var (
	i2cHidError = lazyre.New(`(?i)\bi2c[_-]hid.*(fail|error|time[d ]*out|incomplete report|did not ack|unexpected)`)
	otherBus    = lazyre.New(`(?i)Your touchpad .* says it can support a different bus`)
)

func touchpad(p *probe) {
	r := p.env.Root
	log := p.kernelLog()
	n := 0
	for _, in := range r.List("sys/class/input") {
		d := "sys/class/input/" + in + "/"
		if !strings.HasPrefix(in, "input") || !isTouchpad(r, d) {
			continue
		}
		n++
		name := r.Text(d + "name")
		p.item(name, "bus", inputBus(r.Text(d+"id/bustype")), "id", r.Text(d+"id/vendor")+":"+r.Text(d+"id/product"))
		p.find(proto.LevelInfo, "touchpad_found", name, "")
	}
	errs := p.matching(log, i2cHidError)
	if n == 0 {
		p.absent("touchpad_missing")
	}
	if errs > 0 {
		p.find(proto.LevelWarn, "touchpad_i2c_errors", strconv.Itoa(errs), "")
	}
	if p.matching(log, otherBus) > 0 {
		p.find(proto.LevelInfo, "touchpad_other_bus", "", "")
	}
}

func inputBus(hex string) string {
	switch hex {
	case "0003":
		return "USB"
	case "0005":
		return "Bluetooth"
	case "0011":
		return "PS/2"
	case "0018":
		return "I2C"
	case "001d":
		return "RMI4"
	}
	return hex
}

// --- fingerprint ---------------------------------------------------------

// Vendors that make (almost) only fingerprint readers for laptops, so an
// unlisted device of theirs is still a reader.
var fingerprintVendors = []string{"27c6", "138a", "147e", "1c7a", "10a5", "08ff"}

var fingerprintName = lazyre.New(`(?i)finger ?print|\bfingerp|\bbiometric`)

// hwdbFiles list libfprint's devices: systemd ships the list libfprint
// generates, so it follows the installed release.
var hwdbFiles = []string{"usr/lib/udev/hwdb.d/*fingerprint*.hwdb", "usr/lib/udev/hwdb.d/*libfprint*.hwdb"}

// fprintList reads which USB ids libfprint supports ("vid:pid" to true)
// or knows and does not (false).
func fprintList(r *sysroot.Root) map[string]bool {
	out := map[string]bool{}
	for _, pat := range hwdbFiles {
		for _, f := range r.Glob(pat) {
			supported := false
			_ = r.Lines(f, 1<<20, func(line string) bool {
				if c, ok := strings.CutPrefix(line, "# "); ok {
					if strings.HasPrefix(c, "Supported by libfprint") {
						supported = true
					} else if strings.HasPrefix(c, "Known unsupported") {
						supported = false
					}
					return true
				}
				if id := hwdbID(line); id != "" {
					out[id] = out[id] || supported
				}
				return true
			})
		}
	}
	return out
}

var hwdbLine = lazyre.New(`^usb:v([0-9A-Fa-f]{4})p([0-9A-Fa-f]{4})`)

func hwdbID(line string) string {
	m := hwdbLine.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1] + ":" + m[2])
}

// usbID is a USB device's id, or "" for an interface or a hub's root.
func usbID(r *sysroot.Root, dev string) string {
	v, d := strings.ToLower(r.Text(usbDir+"/"+dev+"/idVendor")), strings.ToLower(r.Text(usbDir+"/"+dev+"/idProduct"))
	if !hex4.MatchString(v) || !hex4.MatchString(d) {
		return ""
	}
	return v + ":" + d
}

func fingerprint(p *probe) {
	r := p.env.Root
	list := fprintList(r)
	found, usable := 0, false
	for _, dev := range r.List(usbDir) {
		id := usbID(r, dev)
		if id == "" {
			continue
		}
		supported, listed := list[id]
		if !listed && !slices.Contains(fingerprintVendors, id[:4]) && !fingerprintName.MatchString(r.Text(usbDir+"/"+dev+"/product")) {
			continue
		}
		found++
		p.item("USB "+id, "id", id)
		switch {
		case supported:
			usable = true
			p.find(proto.LevelInfo, "fingerprint_supported", id, "")
		case len(list) == 0:
			p.find(proto.LevelWarn, "fingerprint_unknown", id, "")
		default:
			p.find(proto.LevelFail, "fingerprint_unsupported", id, "")
		}
	}
	if found == 0 {
		p.skip("fingerprint_none")
		return
	}
	if !usable {
		return
	}
	if !installed(r, "fprintd") {
		p.find(proto.LevelWarn, "fprintd_missing", "", "fprintd")
		return
	}
	switch n, err := p.env.FingerprintReaders(p.ctx); {
	case err != nil:
		p.find(proto.LevelWarn, "fprintd_silent", "", "")
	case n == 0:
		p.find(proto.LevelFail, "fprintd_no_reader", "", "")
	default:
		p.find(proto.LevelInfo, "fprintd_ready", strconv.Itoa(n), "")
	}
}

// --- Wi-Fi and Bluetooth -------------------------------------------------

var (
	wifiCrash = lazyre.New(`(?i)(iwlwifi .*(microcode sw error|firmware error)|ath1\dk.*firmware crashed|rtw8\d.*(firmware failed|failed to (download|validate) firmware)|mt7\d+e.*(message .* timeout|chip reset failed))`)
	btError   = lazyre.New(`(?i)^Bluetooth: hci\d+: .*(fail|error|timed? ?out|timeout)`)
)

func wireless(p *probe) {
	r := p.env.Root
	log := p.kernelLog()
	have := map[string]bool{}
	for _, n := range r.List("sys/class/rfkill") {
		d := "sys/class/rfkill/" + n + "/"
		kind := r.Text(d + "type")
		if kind != "wlan" && kind != "bluetooth" {
			continue
		}
		name := r.Text(d + "name")
		soft, hard := r.Text(d+"soft") == "1", r.Text(d+"hard") == "1"
		p.item(name, "radio", kind, "soft_blocked", yesNo(soft), "hard_blocked", yesNo(hard))
		have[kind] = true
		switch {
		case hard:
			p.find(proto.LevelFail, "radio_hard_blocked", kind+" ("+name+")", "")
		case soft:
			p.find(proto.LevelWarn, "radio_soft_blocked", kind+" ("+name+")", "")
		}
	}
	for _, d := range pciDevices(r) {
		if !strings.HasPrefix(d.class, "0280") {
			continue
		}
		p.item("PCI "+d.id(), "id", d.id(), "driver", d.driver)
		if d.driver == "" {
			have["wlan"] = true
			p.find(proto.LevelFail, "wifi_no_driver", d.id(), "")
		} else if !have["wlan"] {
			have["wlan"] = true
			p.find(proto.LevelFail, "wifi_not_working", d.driver+" ("+d.id()+")", "")
		}
	}
	osr := osRelease(r)
	for _, f := range missingFirmware(r, log) {
		if wirelessFirmware.MatchString(f.file) {
			p.line(f.line)
			p.find(proto.LevelWarn, "firmware_missing", f.file, firmwarePackage(osr, f.file))
		}
	}
	if n := p.matching(log, wifiCrash); n > 0 {
		p.find(proto.LevelWarn, "wifi_firmware_crash", strconv.Itoa(n), "")
	}
	if n := p.matching(log, btError); n > 0 {
		p.find(proto.LevelWarn, "bluetooth_errors", strconv.Itoa(n), "")
	}
	switch {
	case !have["wlan"] && !have["bluetooth"]:
		p.absent("radio_missing")
	case !have["bluetooth"]:
		p.find(proto.LevelInfo, "bluetooth_missing", "", "")
	case !have["wlan"]:
		p.find(proto.LevelInfo, "wifi_missing", "", "")
	}
	if p.status() == proto.StatusPass && !p.skipped {
		p.find(proto.LevelInfo, "radios_ready", "", "")
	}
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// --- battery and temperatures -------------------------------------------

// A battery is worn below 80% of its design and failing below 50%.
const (
	wornBelow    = 80
	failingBelow = 50
	// hotWithin is how close to a sensor's critical point is a failure, in
	// degrees.
	hotWithin = 5
)

func battery(p *probe) {
	bats, err := p.env.Batteries(p.ctx)
	source := "UPower"
	if err != nil {
		bats, source = sysfsBatteries(p.env.Root), "sysfs"
	}
	for _, b := range bats {
		p.item(b.Name, "vendor", b.Vendor, "model", b.Model, "health", pct(b.Health), "charge", pct(b.Charge),
			"cycles", count(b.Cycles), "source", source)
		switch {
		case b.Health == 0:
			p.find(proto.LevelInfo, "battery_health_unknown", b.Name, "")
		case b.Health < failingBelow:
			p.find(proto.LevelFail, "battery_failing", b.Name+": "+pct(b.Health), "")
		case b.Health < wornBelow:
			p.find(proto.LevelWarn, "battery_worn", b.Name+": "+pct(b.Health), "")
		default:
			p.find(proto.LevelInfo, "battery_healthy", b.Name+": "+pct(b.Health), "")
		}
	}
	if len(bats) == 0 && isLaptop(p.env.Root) {
		p.find(proto.LevelFail, "battery_missing", "", "")
	}
	sensors := temperatures(p)
	switch {
	case sensors > 0 && p.status() == proto.StatusPass:
		p.find(proto.LevelInfo, "temperatures_ok", strconv.Itoa(sensors), "")
	case sensors == 0 && len(bats) == 0 && !isLaptop(p.env.Root):
		p.skip("sensors_missing")
	case sensors == 0:
		p.find(proto.LevelInfo, "sensors_missing", "", "")
	}
}

func pct(v float64) string {
	if v <= 0 {
		return ""
	}
	return strconv.FormatFloat(v, 'f', -1, 64) + "%"
}

func count(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// sysfsBatteries is what UPower would read, for a system without it.
func sysfsBatteries(r *sysroot.Root) []Battery {
	var out []Battery
	for _, n := range r.List("sys/class/power_supply") {
		d := "sys/class/power_supply/" + n + "/"
		if !systemBattery(r, d) || len(out) == maxBatteries {
			continue
		}
		num := func(name string) float64 { v, _ := strconv.ParseFloat(r.Text(d+name), 64); return v }
		h := percent(num("energy_full"), num("energy_full_design"))
		if h == 0 {
			h = percent(num("charge_full"), num("charge_full_design"))
		}
		out = append(out, Battery{Name: n, Vendor: r.Text(d + "manufacturer"), Model: r.Text(d + "model_name"),
			Health: h, Charge: num("capacity"), Cycles: int(num("cycle_count"))})
	}
	return out
}

// systemBattery leaves out the batteries of mice and headsets.
func systemBattery(r *sysroot.Root, dir string) bool {
	return r.Text(dir+"type") == "Battery" && r.Text(dir+"scope") != "Device" && r.Text(dir+"present") != "0"
}

// temperatures lists the sensors, hottest finding first, and returns how
// many gave a reading.
func temperatures(p *probe) int {
	r := p.env.Root
	n := 0
	for _, hw := range r.List("sys/class/hwmon") {
		d := "sys/class/hwmon/" + hw + "/"
		chip := r.Text(d + "name")
		var facts []string
		for _, in := range r.Glob(d + "temp*_input") {
			base := strings.TrimSuffix(path.Base(in), "_input")
			t, ok := degrees(r.Text(in))
			if !ok {
				continue
			}
			n++
			label := r.Text(d + base + "_label")
			if label == "" {
				label = base
			}
			crit, hasCrit := degrees(r.Text(d + base + "_crit"))
			val := fmt.Sprintf("%s: %d °C", label, t)
			if hasCrit && crit > 40 {
				val += fmt.Sprintf(" / %d °C", crit)
				if t >= crit-hotWithin {
					p.find(proto.LevelFail, "temperature_critical", fmt.Sprintf("%s %s", chip, val), "")
				} else if t >= crit*9/10 {
					p.find(proto.LevelWarn, "temperature_high", fmt.Sprintf("%s %s", chip, val), "")
				}
			}
			facts = append(facts, "temperature", val)
		}
		for _, in := range r.Glob(d + "fan*_input") {
			if v, err := strconv.Atoi(r.Text(in)); err == nil && v >= 0 {
				facts = append(facts, "fan", strconv.Itoa(v)+" RPM")
			}
		}
		if len(facts) > 0 {
			p.item(chip, facts...)
		}
	}
	return n
}

// degrees reads a millidegree value and drops the nonsense some drivers
// report for a sensor or limit they do not have.
func degrees(s string) (int, bool) {
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 || v > 150000 {
		return 0, false
	}
	return v / 1000, true
}

// --- missing firmware and drivers ---------------------------------------

// needsDriver are the PCI classes a user misses when nothing drives them.
var needsDriver = []struct{ prefix, code string }{
	{"02", "pci_network_no_driver"},
	{"03", "pci_display_no_driver"},
	{"0401", "pci_audio_no_driver"},
	{"0403", "pci_audio_no_driver"},
	{"0805", "pci_card_reader_no_driver"},
	{"0d11", "pci_bluetooth_no_driver"},
}

func drivers(p *probe) {
	r := p.env.Root
	log := p.kernelLog()
	osr := osRelease(r)
	devs := pciDevices(r)
	idle := map[string]string{}
	for _, d := range devs {
		if d.driver != "" {
			continue
		}
		for _, c := range needsDriver {
			if strings.HasPrefix(d.class, c.prefix) {
				idle[d.id()] = c.code
			}
		}
	}
	names := pciNames(r, func(id string) bool { return idle[id] != "" })
	seen := map[string]bool{}
	for _, d := range devs {
		code := idle[d.id()]
		if code == "" || d.driver != "" || seen[d.id()] {
			continue
		}
		seen[d.id()] = true
		p.item("PCI "+d.id(), "id", d.id(), "name", names[d.id()], "class", d.class)
		p.find(proto.LevelWarn, code, strings.TrimSpace(d.id()+" "+names[d.id()]), "")
	}
	for _, f := range missingFirmware(r, log) {
		p.line(f.line)
		p.item(f.file, "driver", f.driver)
		p.find(proto.LevelWarn, "firmware_missing", f.file, firmwarePackage(osr, f.file))
	}
	if pkg := microcodePackage(r, osr); pkg != "" && !installed(r, pkg) {
		p.find(proto.LevelWarn, "microcode_missing", "", pkg)
	}
	if p.status() == proto.StatusPass {
		p.find(proto.LevelInfo, "drivers_complete", strconv.Itoa(len(devs)), "")
	}
}

// microcodePackage is the CPU's microcode package on Debian and its
// derivatives; "" elsewhere, and in a virtual machine, whose host loads
// it.
func microcodePackage(r *sysroot.Root, osr map[string]string) string {
	if osr["ID"] != "debian" {
		return ""
	}
	pkg := ""
	_ = r.Lines("proc/cpuinfo", 64<<10, func(line string) bool {
		k, v, _ := strings.Cut(line, ":")
		switch strings.TrimSpace(k) {
		case "vendor_id":
			switch strings.TrimSpace(v) {
			case "GenuineIntel":
				pkg = "intel-microcode"
			case "AuthenticAMD":
				pkg = "amd64-microcode"
			}
		case "flags":
			if slices.Contains(strings.Fields(v), "hypervisor") {
				pkg = ""
			}
			return false
		}
		return true
	})
	return pkg
}

// --- firmware updates ----------------------------------------------------

// fwupdMetadata is where fwupd keeps the LVFS list it last downloaded.
const fwupdMetadata = "var/lib/fwupd/metadata/lvfs"

func firmware(p *probe) {
	devs, err := p.env.Firmware(p.ctx)
	switch {
	case errors.Is(err, ErrUnavailable) && !installed(p.env.Root, "fwupd"):
		p.skipped = true
		p.find(proto.LevelInfo, "fwupd_missing", "", "fwupd")
		return
	case err != nil:
		p.find(proto.LevelWarn, "fwupd_silent", "", "")
		return
	}
	updates := 0
	for _, d := range devs {
		p.item(d.Name, "vendor", d.Vendor, "version", d.Version, "update", d.Update)
		if d.Update != "" {
			updates++
			p.find(proto.LevelWarn, "firmware_update", d.Name+": "+d.Version+" → "+d.Update, "")
		}
	}
	// Without LVFS metadata fwupd knows of no update, which is not the
	// same as there being none.
	if len(p.env.Root.List(fwupdMetadata)) == 0 {
		p.find(proto.LevelWarn, "fwupd_no_metadata", "", "")
		return
	}
	if updates == 0 {
		p.find(proto.LevelInfo, "firmware_current", strconv.Itoa(len(devs)), "")
	}
}
