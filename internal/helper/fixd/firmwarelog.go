package fixd

import (
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// missingFile is a firmware file a driver asked for and did not get.
type missingFile struct {
	driver, file string
	line         string
}

var (
	// iwlwifi 0000:00:14.3: Direct firmware load for iwlwifi-x.ucode failed with error -2
	directLoad = lazyre.New(`^(\S+) (\S+): Direct firmware load for (\S+) failed with error -\d+`)
	// Debian's kernels: r8169 0000:02:00.0: firmware: failed to load rtl_nic/rtl8168h-2.fw (-2)
	failedLoad = lazyre.New(`^(?:(\S+) \S+: )?firmware(?:_class)?: failed to load (\S+) \(-\d+\)`)
	// iwlwifi 0000:00:14.3: loaded firmware version 83.e8f84e98.0 so-a0-gf-a0-83.ucode
	iwlLoaded = lazyre.New(`iwlwifi .*loaded firmware version`)
	fwName    = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._+/-]{0,199}$`)
)

// missingFirmware lists the files drivers failed to load this boot, minus
// what is no problem: iwlwifi tries newer versions than it needs and
// debug files nobody ships, and a file that is installed now was only
// asked for before the disk was mounted.
func missingFirmware(r *sysroot.Root, log string) []missingFile {
	iwlOK := iwlLoaded.MatchString(log)
	seen := map[string]bool{}
	var out []missingFile
	for line := range strings.Lines(log) {
		line = strings.TrimSpace(line)
		var f missingFile
		if m := directLoad.FindStringSubmatch(line); m != nil {
			f = missingFile{driver: m[1], file: m[3], line: line}
		} else if m := failedLoad.FindStringSubmatch(line); m != nil {
			f = missingFile{driver: m[1], file: m[2], line: line}
		} else {
			continue
		}
		if !fwName.MatchString(f.file) || strings.Contains(f.file, "..") || seen[f.file] || len(out) == 64 {
			continue
		}
		if strings.HasPrefix(f.file, "iwl-debug") || strings.HasPrefix(f.file, "iwlwifi-") && iwlOK {
			continue
		}
		seen[f.file] = true
		if !firmwareInstalled(r, f.file) {
			out = append(out, f)
		}
	}
	return out
}

const firmwareDir = "usr/lib/firmware/"

func firmwareInstalled(r *sysroot.Root, file string) bool {
	for _, ext := range []string{"", ".xz", ".zst"} {
		if r.Exists(firmwareDir + file + ext) {
			return true
		}
	}
	return false
}

// firmwarePackages maps a file's start to the Debian package that most
// likely ships it. trixie split firmware-misc-nonfree, so some names
// depend on the release.
var firmwarePackages = []struct{ prefix, pkg, before13 string }{
	{"iwlwifi-", "firmware-iwlwifi", ""},
	{"intel/ibt-", "firmware-iwlwifi", ""},
	{"intel/iwlwifi/", "firmware-iwlwifi", ""},
	{"intel/sof", "firmware-sof-signed", ""},
	{"i915/", "firmware-intel-graphics", "firmware-misc-nonfree"},
	{"xe/", "firmware-intel-graphics", "firmware-misc-nonfree"},
	{"amdgpu/", "firmware-amd-graphics", ""},
	{"radeon/", "firmware-amd-graphics", ""},
	{"nvidia/", "firmware-nvidia-graphics", "firmware-misc-nonfree"},
	{"rtl_nic/", "firmware-realtek", ""},
	{"rtl_bt/", "firmware-realtek", ""},
	{"rtlwifi/", "firmware-realtek", ""},
	{"rtw88/", "firmware-realtek", ""},
	{"rtw89/", "firmware-realtek", ""},
	{"ath", "firmware-atheros", ""}, // ath9k_htc/, ath10k/, ath11k/, ath12k/
	{"qca/", "firmware-atheros", ""},
	{"brcm/", "firmware-brcm80211", ""},
	{"mediatek/", "firmware-mediatek", "firmware-misc-nonfree"},
	{"mt76", "firmware-mediatek", "firmware-misc-nonfree"},
	{"regulatory.db", "wireless-regdb", ""},
}

// firmwarePackage names the likely package for file, or "". Only Debian's
// names are known.
func firmwarePackage(osr map[string]string, file string) string {
	if osr["ID"] != "debian" {
		return ""
	}
	for _, p := range firmwarePackages {
		if strings.HasPrefix(file, p.prefix) {
			if osr["VERSION_ID"] == "12" && p.before13 != "" {
				return p.before13
			}
			return p.pkg
		}
	}
	return ""
}

// wirelessFirmware says a file belongs to Wi-Fi or Bluetooth.
var wirelessFirmware = lazyre.New(`^(iwlwifi-|intel/(ibt|iwlwifi)|rtl_bt/|rtlwifi/|rtw8|ath|qca/|brcm/|mediatek/|mt7|mrvl/|regulatory\.db)`)

// packages reads dpkg's status file for the installed packages want names.
func packages(r *sysroot.Root, want func(name string) bool) map[string]bool {
	out := map[string]bool{}
	name := ""
	_ = r.Lines(dpkgStatus, 64<<20, func(line string) bool {
		if n, ok := strings.CutPrefix(line, "Package: "); ok {
			name = n
		} else if s, ok := strings.CutPrefix(line, "Status: "); ok && want(name) && strings.HasSuffix(s, " installed") {
			out[name] = true
		}
		return true
	})
	return out
}

const dpkgStatus = "var/lib/dpkg/status"

func installed(r *sysroot.Root, name string) bool {
	return packages(r, func(n string) bool { return n == name })[name]
}
