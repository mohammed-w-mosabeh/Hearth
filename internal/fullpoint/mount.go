package fullpoint

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// Desk is where disks are opened for the time of one piece of work. In a unit
// it is in a mount namespace of its own; hearth-rescue closes it at the end.
type Desk struct {
	Dir  string
	RO   bool // nothing is to be written
	open []string
	seen map[string]string
}

// NewDesk makes one in dir, which is on a file system in memory.
func NewDesk(dir string) *Desk { return &Desk{Dir: dir, seen: map[string]string{}} }

// Close takes the disks away again, the last first.
func (d *Desk) Close() {
	for _, m := range slices.Backward(d.open) {
		_ = unix.Unmount(m, 0)
		_ = os.Remove(m)
	}
	d.open, d.seen = nil, map[string]string{}
}

func (d *Desk) slot(name string) (string, error) {
	at := filepath.Join(d.Dir, name)
	return at, os.MkdirAll(at, 0o700)
}

// Root shows the root's own file system, without what is mounted in it.
func (d *Desk) Root() (string, error) {
	if at := d.seen[""]; at != "" {
		return at, nil
	}
	at, err := d.slot("root")
	if err != nil {
		return "", err
	}
	if err := unix.Mount("/", at, "", unix.MS_BIND, ""); err != nil {
		return "", fmt.Errorf("the root could not be opened: %w", err)
	}
	d.open, d.seen[""] = append(d.open, at), at
	return at, nil
}

// Find opens a disk by its UUID and returns the folder w names.
func (d *Desk) Find(w Where) (string, error) {
	if !slices.Contains(linuxFS, w.FS) || !plainName(w.UUID) {
		return "", errors.New("the disk is not known")
	}
	at := d.seen[w.UUID]
	if at == "" {
		dev, err := DeviceOf(w.UUID)
		if err != nil {
			return "", err
		}
		if at, err = d.slot(w.UUID); err != nil {
			return "", err
		}
		opts := ""
		if w.FS == "btrfs" {
			opts = "subvolid=5"
		}
		err = unix.Mount(dev, at, w.FS, unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOATIME, opts)
		if errors.Is(err, unix.ENODEV) && loadModule(w.FS) == nil {
			err = unix.Mount(dev, at, w.FS, unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOATIME, opts)
		}
		if err != nil {
			return "", fmt.Errorf("the disk %s could not be opened: %w", w.UUID, err)
		}
		d.open, d.seen[w.UUID] = append(d.open, at), at
		if d.RO {
			if err := unix.Mount("", at, "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOATIME, ""); err != nil {
				return "", err
			}
		}
	}
	// The folder must be a real one all the way, or a link could lead a
	// writer elsewhere.
	p := at
	for part := range strings.SplitSeq(w.Sub, "/") {
		if part == "" {
			continue
		}
		p = filepath.Join(p, part)
		if fi, err := os.Lstat(p); err == nil && !fi.IsDir() {
			return "", errors.New("the folder on that disk is not a folder")
		}
	}
	return p, nil
}

func plainName(s string) bool {
	return s != "" && len(s) < 80 && strings.Trim(s, "0123456789abcdefABCDEF-") == ""
}

// DeviceOf finds a disk by UUID: through udev's links, or else by reading
// what the disks say of themselves.
func DeviceOf(uuid string) (string, error) {
	if dev, err := filepath.EvalSymlinks(filepath.Join(byUUID, uuid)); err == nil {
		return dev, nil
	}
	list, _ := os.ReadDir("/sys/class/block")
	for _, e := range list {
		dev := filepath.Join("/dev", strings.ReplaceAll(e.Name(), "!", "/"))
		if diskUUID(dev) == uuid {
			return dev, nil
		}
	}
	return "", fmt.Errorf("there is no disk with the UUID %s", uuid)
}

// diskUUID reads the UUID of an ext, XFS or Btrfs file system.
func diskUUID(dev string) string {
	f, err := os.Open(dev) // #nosec G304 -- a block device out of /sys
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b := make([]byte, 0x10000+0x100)
	if n, _ := io.ReadFull(f, b); n < 0x800 {
		return ""
	}
	id := []byte(nil)
	switch {
	case string(b[:4]) == "XFSB":
		id = b[32:48]
	case binary.LittleEndian.Uint16(b[0x438:]) == 0xEF53:
		id = b[0x468:0x478]
	case string(b[0x10040:0x10048]) == "_BHRfS_M":
		id = b[0x10020:0x10030]
	default:
		return ""
	}
	h := hex.EncodeToString(id)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// loadModule loads a file system's kernel module without any program's help.
func loadModule(name string) error {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return err
	}
	dir := filepath.Join("/lib/modules", unix.ByteSliceToString(u.Release[:]))
	deps, err := os.ReadFile(filepath.Join(dir, "modules.dep")) // #nosec G304 -- the running kernel's
	if err != nil {
		return err
	}
	for l := range strings.SplitSeq(string(deps), "\n") {
		file, needs, ok := strings.Cut(l, ":")
		base, _, _ := strings.Cut(filepath.Base(file), ".")
		if !ok || base != name {
			continue
		}
		for _, m := range slices.Backward(append([]string{file}, strings.Fields(needs)...)) {
			if err := insert(filepath.Join(dir, m)); err != nil && !errors.Is(err, unix.EEXIST) {
				return err
			}
		}
		return nil
	}
	return errors.New("the kernel has no module for it")
}

func insert(name string) error {
	f, err := os.Open(name) // #nosec G304 -- out of modules.dep
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	flags := 0
	if !strings.HasSuffix(name, ".ko") {
		flags = unix.MODULE_INIT_COMPRESSED_FILE
	}
	return unix.FinitModule(int(f.Fd()), "", flags) // #nosec G115 -- a descriptor
}
