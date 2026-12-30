package fix

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Step is one step; exactly one field is set.
type Step struct {
	PackageInstall *PackageInstall `json:"package_install,omitempty"`
	ModprobeOption *ModprobeOption `json:"modprobe_option,omitempty"`
	HwdbEntry      *HwdbEntry      `json:"hwdb_entry,omitempty"`
	UdevRule       *UdevRule       `json:"udev_rule,omitempty"`
	LibinputQuirk  *LibinputQuirk  `json:"libinput_quirk,omitempty"`
	AudioConfig    *AudioConfig    `json:"audio_config,omitempty"`
	SysfsSetting   *SysfsSetting   `json:"sysfs_setting,omitempty"`
	ServiceDropin  *ServiceDropin  `json:"service_dropin,omitempty"`
	KernelParam    *KernelParam    `json:"kernel_param,omitempty"`
}

// PackageInstall installs one of the distribution's own packages.
type PackageInstall struct {
	Name string `json:"name"`
}

// ModprobeOption sets options of a kernel module.
type ModprobeOption struct {
	Module  string `json:"module"`
	Options string `json:"options"`
}

// HwdbEntry remaps keys that arrive with a wrong code or none.
type HwdbEntry struct {
	// Match is udev's evdev match: "evdev:atkbd:dmi:bvn*:pnIdeaPad*:*".
	Match string `json:"match"`
	// Keys maps scan codes (hexadecimal, as the kernel log shows them) to
	// key names: "f8": "brightnessup".
	Keys map[string]string `json:"keys"`
}

// UdevRule sets attributes or input properties of matching devices.
// Assignments that start programs do not exist here.
type UdevRule struct {
	Match map[string]string `json:"match"`
	Set   map[string]string `json:"set"`
}

// LibinputQuirk is one section of libinput's quirks.
type LibinputQuirk struct {
	Match map[string]string `json:"match"`
	Set   map[string]string `json:"set"`
}

// AudioConfig changes properties of WirePlumber's ALSA devices or nodes.
type AudioConfig struct {
	Match map[string]string `json:"match"`
	Set   map[string]string `json:"set"`
}

// SysfsSetting writes one value, now and at every boot.
type SysfsSetting struct {
	Path  string `json:"path"`
	Value string `json:"value"`
}

// ServiceDropin changes ordering and restarts of a system service. It has
// no key that names a program or its environment.
type ServiceDropin struct {
	Unit string            `json:"unit"`
	Set  map[string]string `json:"set"`
}

// KernelParam adds one kernel parameter, through a trial boot.
type KernelParam struct {
	Param string `json:"param"`
}

var (
	// Not ending in "-": to apt-get install, "name-" means remove name.
	packageRE = lazyre.New(`^[a-z0-9][a-z0-9+.-]{0,98}[a-z0-9+.]$`)
	moduleRE  = lazyre.New(`^[a-zA-Z0-9_]{1,56}$`)
	optionRE  = lazyre.New(`^[a-zA-Z0-9_]{1,64}=[a-zA-Z0-9_,.:+-]{1,128}$`)
	hwdbRE    = lazyre.New(`^evdev:(atkbd|input|name):[A-Za-z0-9:*?._ ()/+-]{1,300}$`)
	scanRE    = lazyre.New(`^[0-9a-f]{1,8}$`)
	keyNameRE = lazyre.New(`^!?[a-z0-9_]{1,40}$`)

	// Values that stand between quotes in a rule: no quote, no backslash
	// and none of udev's substitutions ($ and %).
	udevValueRE = lazyre.New(`^[A-Za-z0-9 :*?|._/\[\]!,+-]{1,200}$`)
	udevMatchRE = lazyre.New(`^(SUBSYSTEMS?|KERNELS?|DRIVERS?|ACTION|ATTRS?\{[A-Za-z0-9_./-]{1,64}\}|ENV\{ID_[A-Z0-9_]{1,60}\})$`)
	udevSetRE   = lazyre.New(`^(ATTR\{(power/(control|wakeup|autosuspend_delay_ms|autosuspend)|authorized_default|inhibited)\}|ENV\{(ID_INPUT[A-Z0-9_]{0,40}|LIBINPUT_[A-Z0-9_]{1,40})\})$`)

	quirkMatchRE = lazyre.New(`^Match(Name|UdevType|Bus|Vendor|Product|Version|DMIModalias)$`)
	quirkSetRE   = lazyre.New(`^(Attr|Model)[A-Za-z0-9]{2,60}$`)
	quirkValueRE = lazyre.New(`^[A-Za-z0-9 :*?|._/;+()-]{1,200}$`)

	audioMatchRE = lazyre.New(`^(node\.name|node\.nick|device\.name|device\.nick|alsa\.card_name)$`)
	audioValueRE = lazyre.New(`^~?[A-Za-z0-9 ._*:-]{1,200}$`)
	audioSetRE   = lazyre.New(`^(api\.alsa\.(headroom|period-size|period-num|disable-batch|disable-mmap|use-acp|soft-mixer|ignore-dB)|api\.acp\.(auto-port|auto-profile)|session\.suspend-timeout-seconds|node\.disabled|device\.disabled|priority\.session|audio\.rate|audio\.channels)$`)
	audioPropRE  = lazyre.New(`^(true|false|[0-9]{1,6})$`)

	sysfsRE = lazyre.New(`^/sys/(module/[a-zA-Z0-9_]{1,56}/parameters/[a-zA-Z0-9_]{1,64}` +
		`|power/mem_sleep` +
		`|bus/(pci|usb|i2c|acpi|serio)/devices/[A-Za-z0-9:._-]{1,64}/power/(control|wakeup|autosuspend_delay_ms)` +
		`|class/(leds|backlight)/[A-Za-z0-9:._-]{1,64}/brightness` +
		`|class/scsi_host/host[0-9]{1,3}/link_power_management_policy` +
		`|class/power_supply/[A-Za-z0-9_-]{1,32}/charge_control_(start|end)_threshold)$`)
	sysfsValueRE = lazyre.New(`^[A-Za-z0-9_.:+-]{1,64}$`)
	// Modules whose parameters guard the system.
	guarded = []string{"kernel", "module", "ima", "evm", "lockdown", "apparmor", "selinux", "tpm", "firmware_class", "sg", "vt", "sysrq", "printk"}

	unitRE   = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9@_.-]{0,100}\.service$`)
	dropinRE = map[string]*lazyre.Regexp{
		"Unit.After":                 lazyre.New(`^[A-Za-z0-9@_.-]{1,100}\.(service|target|socket|device)$`),
		"Unit.Before":                lazyre.New(`^[A-Za-z0-9@_.-]{1,100}\.(service|target|socket|device)$`),
		"Unit.StartLimitIntervalSec": lazyre.New(`^[0-9]{1,5}$`),
		"Unit.StartLimitBurst":       lazyre.New(`^[0-9]{1,3}$`),
		"Service.Restart":            lazyre.New(`^(no|on-failure|on-abnormal|always)$`),
		"Service.RestartSec":         lazyre.New(`^[0-9]{1,4}$`),
		"Service.TimeoutStartSec":    lazyre.New(`^[0-9]{1,4}$`),
		"Service.TimeoutStopSec":     lazyre.New(`^[0-9]{1,4}$`),
	}

	paramRE = lazyre.New(`^[a-zA-Z0-9_.-]{1,64}(=[a-zA-Z0-9_,.:+-]{1,128})?$`)
	// Parameters that would open the machine or change what it starts.
	badParams = []string{"init", "rdinit", "root", "rootflags", "rootfstype", "ro", "rw", "single", "emergency", "rescue", "break", "panic", "oops",
		"mitigations", "nokaslr", "nosmep", "nosmap", "nopti", "pti", "lockdown", "security", "lsm", "apparmor", "selinux", "enforcing", "audit",
		"module.sig_enforce", "ima_appraise", "efi", "initrd", "console", "debug", "systemd.unit", "systemd.debug_shell", "systemd.run", "1", "s", "b"}
)

func all(m map[string]string, key, value *lazyre.Regexp) error {
	if len(m) == 0 || len(m) > 12 {
		return errors.New("wants 1 to 12 entries")
	}
	for k, v := range m {
		if !key.MatchString(k) {
			return fmt.Errorf("key %q is not allowed", k)
		}
		if !value.MatchString(v) {
			return fmt.Errorf("the value of %s is not allowed", k)
		}
	}
	return nil
}

func (s Step) kind() string {
	switch {
	case s.PackageInstall != nil:
		return "package_install"
	case s.ModprobeOption != nil:
		return "modprobe_option"
	case s.HwdbEntry != nil:
		return "hwdb_entry"
	case s.UdevRule != nil:
		return "udev_rule"
	case s.LibinputQuirk != nil:
		return "libinput_quirk"
	case s.AudioConfig != nil:
		return "audio_config"
	case s.SysfsSetting != nil:
		return "sysfs_setting"
	case s.ServiceDropin != nil:
		return "service_dropin"
	case s.KernelParam != nil:
		return "kernel_param"
	}
	return ""
}

func (s Step) check() error {
	n := 0
	for _, set := range []bool{s.PackageInstall != nil, s.ModprobeOption != nil, s.HwdbEntry != nil, s.UdevRule != nil, s.LibinputQuirk != nil,
		s.AudioConfig != nil, s.SysfsSetting != nil, s.ServiceDropin != nil, s.KernelParam != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return errors.New("a step has exactly one type")
	}
	var err error
	switch {
	case s.PackageInstall != nil:
		if !packageRE.MatchString(s.PackageInstall.Name) {
			err = errors.New("bad package name")
		}
	case s.ModprobeOption != nil:
		opts := strings.Split(s.ModprobeOption.Options, " ")
		if !moduleRE.MatchString(s.ModprobeOption.Module) || slices.Contains(guarded, s.ModprobeOption.Module) || len(opts) > 8 ||
			slices.ContainsFunc(opts, func(o string) bool { return !optionRE.MatchString(o) }) {
			err = errors.New("bad module or options")
		}
	case s.HwdbEntry != nil:
		if !hwdbRE.MatchString(s.HwdbEntry.Match) {
			return errors.New("hwdb_entry: bad match")
		}
		err = all(s.HwdbEntry.Keys, scanRE, keyNameRE)
	case s.UdevRule != nil:
		if err = all(s.UdevRule.Match, udevMatchRE, udevValueRE); err == nil {
			err = all(s.UdevRule.Set, udevSetRE, udevValueRE)
		}
	case s.LibinputQuirk != nil:
		if err = all(s.LibinputQuirk.Match, quirkMatchRE, quirkValueRE); err == nil {
			err = all(s.LibinputQuirk.Set, quirkSetRE, quirkValueRE)
		}
	case s.AudioConfig != nil:
		if err = all(s.AudioConfig.Match, audioMatchRE, audioValueRE); err == nil {
			err = all(s.AudioConfig.Set, audioSetRE, audioPropRE)
		}
	case s.SysfsSetting != nil:
		p := s.SysfsSetting.Path
		mod, inMod := strings.CutPrefix(p, "/sys/module/")
		mod, _, _ = strings.Cut(mod, "/")
		if !sysfsRE.MatchString(p) || strings.Contains(p, "/../") || strings.Contains(p, "/./") || inMod && slices.Contains(guarded, mod) || !sysfsValueRE.MatchString(s.SysfsSetting.Value) {
			err = errors.New("bad path or value")
		}
	case s.ServiceDropin != nil:
		if !unitRE.MatchString(s.ServiceDropin.Unit) || strings.HasPrefix(s.ServiceDropin.Unit, "hearth") || len(s.ServiceDropin.Set) == 0 {
			return errors.New("service_dropin: bad unit")
		}
		for k, v := range s.ServiceDropin.Set {
			if re := dropinRE[k]; re == nil || !re.MatchString(v) {
				return fmt.Errorf("service_dropin: %q is not allowed", k)
			}
		}
	case s.KernelParam != nil:
		name, _, _ := strings.Cut(s.KernelParam.Param, "=")
		if !paramRE.MatchString(s.KernelParam.Param) || slices.Contains(badParams, strings.ToLower(name)) || strings.HasPrefix(name, "systemd.") || strings.HasPrefix(name, "rd.") {
			err = errors.New("bad parameter")
		}
	}
	if err != nil {
		return fmt.Errorf("%s: %w", s.kind(), err)
	}
	return nil
}

// Regenerators, run after the files of a recipe are in place, and again
// after they are gone. Each is a fixed systemd unit of the package.
const (
	unitInitramfs = "hearth-fix-initramfs.service"
	unitHwdb      = "hearth-fix-hwdb.service"
	unitUdev      = "hearth-fix-udev.service"
	unitSysfs     = "hearth-fix-sysfs.service"
	unitApt       = "hearth-fix-apt.service"
	daemonReload  = "daemon-reload"
)

// shownAs is what each regenerator runs, for the preview.
var shownAs = map[string]string{
	unitInitramfs: "update-initramfs -u",
	unitHwdb:      "systemd-hwdb --usr update && udevadm trigger --subsystem-match=input",
	unitUdev:      "udevadm control --reload && udevadm trigger",
	daemonReload:  "systemctl daemon-reload",

	unitGrub:       "update-grub",
	unitGrubOnce:   "grub-reboot " + trialID,
	unitSdboot:     "kernel-install add",
	unitSdbootOnce: "bootctl set-oneshot " + trialID + ".conf",
}

// work is a recipe turned into changes.
type work struct {
	files    []file // new files of our own, one per path
	sections []file // sections in a shared file
	settings []SysfsSetting
	packages []string
	regen    []string
	audio    bool
	needs    []need
	param    string
}

// need is a file that must hold a text, for a step that works only with a
// newer version of a program.
type need struct{ path, has string }

type file struct {
	path    string // relative to the root
	content string
	mode    fs.FileMode // of a boot-level file; the others are 0644
}

const head = "# Written by Hearth (Tabib) for the recipe %s. Undo it on the Tabib page\n# or with: sudo hearth-tabib revert-all\n"

func sorted(m map[string]string) []string { return slices.Sorted(maps.Keys(m)) }

func (r *Recipe) work() work {
	var w work
	name := "hearth-tabib-" + r.ID
	add := func(path, line string) {
		i := slices.IndexFunc(w.files, func(f file) bool { return f.path == path })
		if i < 0 {
			w.files = append(w.files, file{path: path, content: fmt.Sprintf(head, r.ID)})
			i = len(w.files) - 1
		}
		w.files[i].content += line
	}
	regen := func(u string) {
		if !slices.Contains(w.regen, u) {
			w.regen = append(w.regen, u)
		}
	}
	for _, s := range r.Steps {
		switch {
		case s.PackageInstall != nil:
			w.packages = append(w.packages, s.PackageInstall.Name)
		case s.ModprobeOption != nil:
			add("etc/modprobe.d/"+name+".conf", "options "+s.ModprobeOption.Module+" "+s.ModprobeOption.Options+"\n")
			regen(unitInitramfs)
		case s.HwdbEntry != nil:
			b := "\n" + s.HwdbEntry.Match + "\n"
			for _, k := range sorted(s.HwdbEntry.Keys) {
				b += " KEYBOARD_KEY_" + k + "=" + s.HwdbEntry.Keys[k] + "\n"
			}
			add("etc/udev/hwdb.d/"+name+".hwdb", b)
			regen(unitHwdb)
		case s.UdevRule != nil:
			var terms []string
			for _, k := range sorted(s.UdevRule.Match) {
				terms = append(terms, k+`=="`+s.UdevRule.Match[k]+`"`)
			}
			for _, k := range sorted(s.UdevRule.Set) {
				terms = append(terms, k+`="`+s.UdevRule.Set[k]+`"`)
			}
			add("etc/udev/rules.d/90-"+name+".rules", strings.Join(terms, ", ")+"\n")
			regen(unitUdev)
		case s.LibinputQuirk != nil:
			b := "# hearth-tabib begin " + r.ID + "\n[Hearth Tabib " + r.ID + " " + strconv.Itoa(len(w.sections)+1) + "]\n"
			for _, k := range sorted(s.LibinputQuirk.Match) {
				b += k + "=" + s.LibinputQuirk.Match[k] + "\n"
			}
			for _, k := range sorted(s.LibinputQuirk.Set) {
				b += k + "=" + s.LibinputQuirk.Set[k] + "\n"
			}
			w.sections = append(w.sections, file{path: "etc/libinput/local-overrides.quirks", content: b + "# hearth-tabib end " + r.ID + "\n"})
		case s.AudioConfig != nil:
			b := "monitor.alsa.rules = [\n  { matches = [ {"
			for _, k := range sorted(s.AudioConfig.Match) {
				b += " " + k + " = \"" + s.AudioConfig.Match[k] + "\""
			}
			b += " } ]\n    actions = { update-props = {"
			for _, k := range sorted(s.AudioConfig.Set) {
				b += " " + k + " = " + s.AudioConfig.Set[k]
			}
			// WirePlumber joins the rules of all its files.
			add("etc/wireplumber/wireplumber.conf.d/"+name+"-"+strconv.Itoa(len(w.files)+1)+".conf", b+" } } }\n]\n")
			// 0.4 has a file of this name too, and would ignore ours.
			w.needs = append(w.needs, need{"usr/share/wireplumber/wireplumber.conf", "wireplumber.profiles"})
			w.audio = true
		case s.SysfsSetting != nil:
			add("etc/tmpfiles.d/"+name+".conf", "w "+s.SysfsSetting.Path+" - - - - "+s.SysfsSetting.Value+"\n")
			w.settings = append(w.settings, *s.SysfsSetting)
		case s.ServiceDropin != nil:
			sect := ""
			b := ""
			for _, k := range sorted(s.ServiceDropin.Set) {
				in, key, _ := strings.Cut(k, ".")
				if in != sect {
					b, sect = b+"["+in+"]\n", in
				}
				b += key + "=" + s.ServiceDropin.Set[k] + "\n"
			}
			add("etc/systemd/system/"+s.ServiceDropin.Unit+".d/"+name+".conf", b)
			regen(daemonReload)
		case s.KernelParam != nil:
			w.param = s.KernelParam.Param
		}
	}
	return w
}
