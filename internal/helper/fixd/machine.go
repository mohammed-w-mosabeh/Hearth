package fixd

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

const (
	dmi      = "sys/class/dmi/id/"
	pciDir   = "sys/bus/pci/devices"
	usbDir   = "sys/bus/usb/devices"
	saltName = "salt"
	saltSize = 32
	maxIDs   = 8 << 20 // pci.ids is about 1.5 MB
	maxGPUs  = 8
)

// unset is what vendors leave in DMI fields they never filled.
func unset(s string) string {
	switch strings.ToLower(s) {
	case "default string", "to be filled by o.e.m.", "not specified", "not applicable",
		"system product name", "system manufacturer", "system version", "none", "unknown", "invalid", "n/a", "0123456789":
		return ""
	}
	return s
}

// laptopChassis are SMBIOS chassis types with a built-in screen and
// battery: portable, laptop, notebook, sub-notebook, tablet, convertible,
// detachable.
var laptopChassis = []string{"8", "9", "10", "14", "30", "31", "32"}

func isLaptop(r *sysroot.Root) bool {
	return slices.Contains(laptopChassis, r.Text(dmi+"chassis_type"))
}

// Machine reads the fingerprint. salt keys the hash.
func Machine(r *sysroot.Root, salt []byte) proto.GetMachineResult {
	field := func(n string) string { return unset(r.Text(dmi + n)) }
	m := proto.GetMachineResult{
		SysVendor:      field("sys_vendor"),
		ProductName:    field("product_name"),
		ProductVersion: field("product_version"),
		BoardName:      field("board_name"),
		BIOSVersion:    field("bios_version"),
		BIOSDate:       field("bios_date"),
		Laptop:         isLaptop(r),
		GPUs:           gpus(r),
		Kernel:         r.Text("proc/sys/kernel/osrelease"),
	}
	m.CPU, m.Threads = cpu(r)
	osr := osRelease(r)
	m.OS, m.OSID, m.OSVersion = osr["PRETTY_NAME"], osr["ID"], osr["VERSION_ID"]
	// Only the model: a BIOS update or a new disk leaves the hash as it
	// was, and no serial number is ever read.
	h := hmac.New(sha256.New, salt)
	for _, f := range []string{m.SysVendor, m.ProductName, m.ProductVersion, m.BoardName, m.CPU} {
		_, _ = fmt.Fprintf(h, "%d:%s\n", len(f), f)
	}
	m.MachineHash = hex.EncodeToString(h.Sum(nil))
	return m
}

func cpu(r *sysroot.Root) (model string, threads int) {
	_ = r.Lines("proc/cpuinfo", 4<<20, func(line string) bool {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return true
		}
		switch strings.TrimSpace(k) {
		case "processor":
			threads++
		case "model name":
			if model == "" {
				model = sysroot.Clean(v, sysroot.MaxValue)
			}
		}
		return true
	})
	return model, threads
}

func osRelease(r *sysroot.Root) map[string]string {
	out := map[string]string{}
	_ = r.Lines("etc/os-release", 64<<10, func(line string) bool {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = sysroot.Clean(strings.Trim(strings.TrimSpace(v), `"'`), sysroot.MaxValue)
		}
		return true
	})
	return out
}

// pciDevice is one PCI function. IDs are four lowercase hex digits.
type pciDevice struct {
	addr, vendor, device, class, driver string
}

func (d pciDevice) id() string { return d.vendor + ":" + d.device }

var hex4 = lazyre.New(`^[0-9a-f]{4}$`)

func pciDevices(r *sysroot.Root) []pciDevice {
	var out []pciDevice
	for _, a := range r.List(pciDir) {
		p := pciDir + "/" + a + "/"
		trim := func(n string) string { return strings.TrimPrefix(strings.ToLower(r.Text(p+n)), "0x") }
		d := pciDevice{addr: a, vendor: trim("vendor"), device: trim("device"), class: trim("class"), driver: uevent(r, p)["DRIVER"]}
		if hex4.MatchString(d.vendor) && hex4.MatchString(d.device) {
			out = append(out, d)
		}
	}
	return out
}

// uevent reads a device's uevent file; dir ends in a slash.
func uevent(r *sysroot.Root, dir string) map[string]string {
	out := map[string]string{}
	_ = r.Lines(dir+"uevent", 64<<10, func(line string) bool {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = sysroot.Clean(v, 64)
		}
		return true
	})
	return out
}

func gpus(r *sysroot.Root) []proto.GPU {
	out := []proto.GPU{}
	for _, d := range pciDevices(r) {
		if strings.HasPrefix(d.class, "03") && len(out) < maxGPUs {
			out = append(out, proto.GPU{ID: d.id(), Driver: d.driver})
		}
	}
	names := pciNames(r, func(id string) bool {
		return slices.ContainsFunc(out, func(g proto.GPU) bool { return g.ID == id })
	})
	for i := range out {
		out[i].Name = names[out[i].ID]
	}
	return out
}

const pciIDs = "usr/share/misc/pci.ids"

// pciNames looks up device names in pci.ids for the wanted ids.
func pciNames(r *sysroot.Root, want func(id string) bool) map[string]string {
	out := map[string]string{}
	vendor, vendorName := "", ""
	_ = r.Lines(pciIDs, maxIDs, func(line string) bool {
		switch {
		case strings.HasPrefix(line, "C "): // the class list follows the vendors
			return false
		case len(line) > 6 && hex4.MatchString(line[:4]) && line[4:6] == "  ":
			vendor, vendorName = line[:4], line[6:]
		case len(line) > 7 && line[0] == '\t' && hex4.MatchString(line[1:5]) && vendor != "":
			if id := vendor + ":" + line[1:5]; want(id) {
				out[id] = sysroot.Clean(vendorName+" "+line[7:], sysroot.MaxValue)
			}
		}
		return true
	})
	return out
}

// Salt returns the machine hash's key from dir (/var/lib/hearth/tabib),
// making it on first use. It is random, root's alone, and never leaves
// hearth-fixd.
func Salt(dir string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("state folder: %w", err)
	}
	defer func() { _ = root.Close() }()
	b, err := root.ReadFile(saltName)
	if err == nil {
		if len(b) != saltSize {
			return nil, fmt.Errorf("%s is not %d bytes", filepath.Join(dir, saltName), saltSize)
		}
		return b, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	b = make([]byte, saltSize)
	_, _ = rand.Read(b) // never fails (crypto/rand, Go 1.24+)
	tmp := saltName + ".tmp"
	_ = root.Remove(tmp) // left by a power cut
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, saltName)
	}
	if err != nil {
		return nil, err
	}
	if d, err := root.Open("."); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return b, nil
}
