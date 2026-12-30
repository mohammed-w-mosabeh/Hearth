package fixd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// capture.go writes what the probes read to a fixture tree. The list below
// is closed and holds nothing with a serial number, MAC address or user
// name in it: files that could (uevent, the kernel log, cpuinfo) are cut
// down to the lines the probes use, and links are written as plain files.

// A keep function returns what is written of a file; nil leaves it out.
type keep func(c *capture, name string, b []byte) []byte

type rule struct {
	glob string
	keep keep
}

func whole(_ *capture, _ string, b []byte) []byte { return b }

// lines keeps the lines re matches.
func lines(re string) keep {
	rx := regexp.MustCompile(re)
	return func(_ *capture, _ string, b []byte) []byte {
		var out strings.Builder
		for l := range strings.Lines(string(b)) {
			if rx.MatchString(l) {
				out.WriteString(strings.TrimRight(l, "\n") + "\n")
			}
		}
		if out.Len() == 0 {
			return nil
		}
		return []byte(out.String())
	}
}

// PRODUCT, PCI_ID and MODALIAS are model ids; HID_UNIQ, for one, would be
// a Bluetooth address.
var ueventKeep = lines(`^(DRIVER|PCI_CLASS|PCI_ID|PCI_SUBSYS_ID|PRODUCT|MODALIAS)=`)

// ofTouchpad keeps input files of touchpads only: other input devices can
// be named after their owner ("Someone's keyboard").
func ofTouchpad(c *capture, name string, b []byte) []byte {
	dir := strings.Join(strings.Split(name, "/")[:4], "/") + "/"
	if !isTouchpad(c.env.Root, dir) {
		return nil
	}
	return b
}

func ofSystemBattery(c *capture, name string, b []byte) []byte {
	if !systemBattery(c.env.Root, path.Dir(name)+"/") {
		return nil
	}
	return b
}

// fingerprintProduct keeps a USB product name only when it says it is a
// fingerprint reader; a phone's is often its owner's name.
func fingerprintProduct(_ *capture, _ string, b []byte) []byte {
	if !fingerprintName.Match(b) {
		return nil
	}
	return b
}

// presentUSB keeps the section comments of libfprint's list and the
// entries of devices this machine has.
func presentUSB(c *capture, _ string, b []byte) []byte {
	have := map[string]bool{}
	for _, d := range c.env.Root.List(usbDir) {
		have[usbID(c.env.Root, d)] = true
	}
	var out strings.Builder
	for l := range strings.Lines(string(b)) {
		if id := hwdbID(l); id != "" && have[id] || strings.HasPrefix(l, "# Supported by libfprint") || strings.HasPrefix(l, "# Known unsupported") {
			out.WriteString(l)
		}
	}
	return []byte(out.String())
}

var rules = []rule{
	{dmi + "sys_vendor", whole},
	{dmi + "product_name", whole},
	{dmi + "product_version", whole},
	{dmi + "board_name", whole},
	{dmi + "bios_version", whole},
	{dmi + "bios_date", whole},
	{dmi + "chassis_type", whole},
	{"proc/cpuinfo", lines(`^(processor|vendor_id|model name|flags)\s*:`)},
	{"proc/sys/kernel/osrelease", whole},
	{"etc/os-release", whole},
	{"etc/debian_version", whole},
	{"sys/power/mem_sleep", whole},
	{"sys/power/suspend_stats/success", whole},
	{"sys/power/suspend_stats/fail", whole},
	{"sys/power/suspend_stats/last_failed_dev", whole},
	{"sys/power/suspend_stats/last_failed_step", whole},
	{lowPowerIdle, whole},
	{"sys/class/backlight/*/type", whole},
	{"sys/class/backlight/*/brightness", whole},
	{"sys/class/backlight/*/actual_brightness", whole},
	{"sys/class/backlight/*/max_brightness", whole},
	{"sys/class/video4linux/*/name", whole},
	{"sys/class/video4linux/*/index", whole},
	{"sys/class/video4linux/*/device/uevent", ueventKeep},
	{"sys/class/input/input*/name", ofTouchpad},
	{"sys/class/input/input*/properties", ofTouchpad},
	{"sys/class/input/input*/capabilities/abs", ofTouchpad},
	{"sys/class/input/input*/capabilities/key", ofTouchpad},
	{"sys/class/input/input*/id/bustype", ofTouchpad},
	{"sys/class/input/input*/id/vendor", ofTouchpad},
	{"sys/class/input/input*/id/product", ofTouchpad},
	{pciDir + "/*/class", whole},
	{pciDir + "/*/vendor", whole},
	{pciDir + "/*/device", whole},
	{pciDir + "/*/uevent", ueventKeep},
	{usbDir + "/*/idVendor", whole},
	{usbDir + "/*/idProduct", whole},
	{usbDir + "/*/product", fingerprintProduct},
	{"sys/class/rfkill/*/type", whole},
	{"sys/class/rfkill/*/name", whole},
	{"sys/class/rfkill/*/soft", whole},
	{"sys/class/rfkill/*/hard", whole},
	{"sys/class/power_supply/*/type", ofSystemBattery},
	{"sys/class/power_supply/*/present", ofSystemBattery},
	{"sys/class/power_supply/*/capacity", ofSystemBattery},
	{"sys/class/power_supply/*/energy_full", ofSystemBattery},
	{"sys/class/power_supply/*/energy_full_design", ofSystemBattery},
	{"sys/class/power_supply/*/charge_full", ofSystemBattery},
	{"sys/class/power_supply/*/charge_full_design", ofSystemBattery},
	{"sys/class/power_supply/*/cycle_count", ofSystemBattery},
	{"sys/class/power_supply/*/manufacturer", ofSystemBattery},
	{"sys/class/power_supply/*/model_name", ofSystemBattery},
	{"sys/class/hwmon/*/name", whole},
	{"sys/class/hwmon/*/temp*_input", whole},
	{"sys/class/hwmon/*/temp*_label", whole},
	{"sys/class/hwmon/*/temp*_crit", whole},
	{"sys/class/hwmon/*/fan*_input", whole},
	{hwdbFiles[0], presentUSB},
	{hwdbFiles[1], presentUSB},
}

// logTopics are the subsystems whose kernel lines a capture keeps; every
// other line stays on the machine.
var logTopics = lazyre.New(`(?i)firmware|microcode|i2c[_-]hid|iwlwifi|rtw8|rtl8|ath\d|mt7\d|brcm|bluetooth|uvcvideo|ipu\d|sof-audio|snd_|backlight|i915|\bxe |amdgpu|nouveau|nvidia|psmouse|touchpad|elan_i2c|goodix|\bPM: (suspend|resume)`)

// probePackages are the packages whose presence a probe checks.
var probePackages = []string{"fprintd", "fwupd", "intel-microcode", "amd64-microcode"}

const maxCaptureFile = 8 << 20

type capture struct {
	env   *Env
	out   *os.Root
	files []string
}

func (c *capture) write(name string, b []byte) error {
	if slices.Contains(c.files, name) {
		return nil
	}
	if err := c.out.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}
	if err := c.out.WriteFile(name, b, 0o644); err != nil {
		return err
	}
	c.files = append(c.files, name)
	return nil
}

func (c *capture) writeJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return c.write(name, append(b, '\n'))
}

// Capture writes what the probes read from env to out, an empty folder,
// and returns the files it wrote, sorted. names are words to remove from
// the kernel log besides the hostname. A source that is not available is
// left out, as it is to a probe.
func Capture(ctx context.Context, env *Env, out *os.Root, names ...string) ([]string, error) {
	c := &capture{env: env, out: out}
	r := env.Root
	for _, ru := range rules {
		for _, f := range r.Glob(ru.glob) {
			b, err := r.Read(f, maxCaptureFile)
			if err != nil {
				continue // sysfs attributes may refuse a read
			}
			if b = ru.keep(c, f, b); b == nil {
				continue
			}
			if err := c.write(f, b); err != nil {
				return nil, err
			}
		}
	}

	// dpkg: only the packages a probe asks about.
	var status strings.Builder
	have := packages(r, func(n string) bool { return slices.Contains(probePackages, n) })
	for _, n := range sortedKeys(have) {
		_, _ = fmt.Fprintf(&status, "Package: %s\nStatus: install ok installed\n\n", n)
	}
	if err := c.write(dpkgStatus, []byte(status.String())); err != nil {
		return nil, err
	}

	if err := c.pciNames(); err != nil {
		return nil, err
	}
	if len(r.List(fwupdMetadata)) > 0 {
		if err := c.write(fwupdMetadata+"/present", nil); err != nil {
			return nil, err
		}
	}

	log, _, err := env.KernelLog(ctx)
	if err == nil {
		s := hostScrubber(r, names...)
		var kept strings.Builder
		for l := range strings.Lines(log) {
			if logTopics.MatchString(l) {
				kept.WriteString(s.Line(l) + "\n")
			}
		}
		if err := c.write(treeLog, []byte(kept.String())); err != nil {
			return nil, err
		}
		if err := c.firmwareMarkers(log); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, ErrUnavailable) {
		return nil, err
	}

	if b, err := env.Batteries(ctx); err == nil {
		if err := c.writeJSON(treePower, b); err != nil {
			return nil, err
		}
	}
	if d, err := env.Firmware(ctx); err == nil {
		if err := c.writeJSON(treeFirmware, d); err != nil {
			return nil, err
		}
	}
	if n, err := env.FingerprintReaders(ctx); err == nil {
		if err := c.writeJSON(treeFprint, n); err != nil {
			return nil, err
		}
	}
	slices.Sort(c.files)
	return c.files, ctx.Err()
}

// pciNames keeps the lines of pci.ids that name this machine's devices.
func (c *capture) pciNames() error {
	want := map[string]bool{}
	for _, d := range pciDevices(c.env.Root) {
		want[d.vendor], want[d.id()] = true, true
	}
	var out strings.Builder
	vendor := ""
	err := c.env.Root.Lines(pciIDs, maxIDs, func(l string) bool {
		switch {
		case strings.HasPrefix(l, "C "):
			return false
		case len(l) > 6 && hex4.MatchString(l[:4]):
			if vendor = l[:4]; want[vendor] {
				out.WriteString(l + "\n")
			}
		case len(l) > 7 && l[0] == '\t' && hex4.MatchString(l[1:5]) && want[vendor+":"+l[1:5]]:
			out.WriteString(l + "\n")
		}
		return true
	})
	if err != nil || out.Len() == 0 {
		return nil // no pci.ids on this system
	}
	return c.write(pciIDs, []byte(out.String()))
}

// firmwareMarkers writes an empty file for each firmware file the log
// calls missing that is installed now, so the captured tree gives the same
// answer.
func (c *capture) firmwareMarkers(log string) error {
	for l := range strings.Lines(log) {
		l = strings.TrimSpace(l)
		file := ""
		if m := directLoad.FindStringSubmatch(l); m != nil {
			file = m[3]
		} else if m := failedLoad.FindStringSubmatch(l); m != nil {
			file = m[2]
		}
		if !fwName.MatchString(file) || strings.Contains(file, "..") || !firmwareInstalled(c.env.Root, file) {
			continue
		}
		if err := c.write(firmwareDir+file, nil); err != nil {
			return err
		}
	}
	return nil
}

var notSlug = lazyre.New(`[^a-z0-9]+`)

// TreeName names a machine's fixture folder after its model.
func TreeName(r *sysroot.Root) string {
	m := Machine(r, nil)
	model := m.ProductVersion
	// Lenovo puts the readable model in the version; others leave a
	// revision there.
	if len(model) < 6 || !strings.ContainsAny(model, " ") {
		model = m.ProductName
	}
	s := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(m.SysVendor+" "+model), "-"), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	if s == "" {
		return "unknown-machine"
	}
	return s
}
