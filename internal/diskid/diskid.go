// Package diskid says which physical disks hold a path (docs/specs/plus.md
// C4). A path tells nothing about that: two folders can be partitions of one
// disk, one can be a bind mount of the other, and an encrypted or a logical
// volume can lie on either. The kernel knows, and sysfs shows it.
package diskid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Reader reads one machine's /sys and /proc. The zero value is this machine.
type Reader struct {
	Root string
	// Stat gives a path's device number, stat(2) when nil.
	Stat func(path string) (uint64, error)
}

// Where is what is known about the disk under a path.
type Where struct {
	// Disks are the physical disks, as the kernel names them ("sda"),
	// sorted. A RAID or a volume group can have several.
	Disks []string
	// FS is the file system's type and Source its device or server.
	FS, Source, At string
	// UUID is the file system's, as in /dev/disk/by-uuid.
	UUID string
	// Remote is a network file system: its disk is somewhere else.
	Remote bool
	// Removable is a disk that can be unplugged.
	Removable bool
}

// ErrUnknown means that no disk could be found, so nothing may be promised.
var ErrUnknown = errors.New("the disk under this folder could not be found")

// maxDepth bounds layers of volumes, and loops among damaged links.
const maxDepth = 12

// remote are file systems whose data is on another machine.
var remote = []string{"nfs", "nfs4", "cifs", "smb3", "smbfs", "9p", "ceph", "afs", "glusterfs", "davfs", "fuse.sshfs", "fuse.rclone", "fuse.gvfsd-fuse", "fuse.davfs2", "fuse.s3fs"}

func (r Reader) path(p string) string { return filepath.Join("/", r.Root, p) }

func (r Reader) dev(p string) (uint64, error) {
	if r.Stat != nil {
		return r.Stat(p)
	}
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		return 0, &fs.PathError{Op: "stat", Path: p, Err: err}
	}
	return st.Dev, nil
}

type mount struct{ dev, root, at, fs, source string }

// Mounts reads mountinfo's lines into mounts; a bad line is skipped.
func mounts(info string) (all []mount) {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(info, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		f, g := strings.Fields(left), strings.Fields(right)
		if !ok || len(f) < 6 || len(g) < 2 {
			continue
		}
		all = append(all, mount{dev: f[2], root: unescape.Replace(f[3]), at: unescape.Replace(f[4]), fs: g[0], source: unescape.Replace(g[1])})
	}
	return all
}

// of finds the mount a path is in: the last one with its device that holds
// it, or, where a file system reports device numbers of its own for each
// subvolume, the deepest one.
func of(all []mount, dev, path string) (m mount, ok bool) {
	for _, x := range all {
		if x.at != "/" && path != x.at && !strings.HasPrefix(path, x.at+"/") {
			continue
		}
		if !ok || len(x.at) >= len(m.at) {
			m, ok = x, true
		}
	}
	return m, ok && (m.dev == dev || strings.HasPrefix(m.dev, "0:") || m.fs == "btrfs")
}

// Of finds the disks under an existing path.
func (r Reader) Of(path string) (Where, error) { return r.of(path, 0) }

func (r Reader) of(path string, depth int) (Where, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Where{}, err
	}
	n, err := r.dev(real)
	if err != nil {
		return Where{}, err
	}
	dev := number(n)
	b, err := os.ReadFile(r.path("proc/self/mountinfo"))
	if err != nil {
		return Where{}, err
	}
	m, ok := of(mounts(string(b)), dev, real)
	w := Where{FS: m.fs, Source: m.source, At: m.at}
	if ok && slices.Contains(remote, m.fs) {
		w.Remote = true
		return w, nil
	}
	if strings.HasPrefix(dev, "0:") {
		// Btrfs, and FUSE like ntfs-3g: the source names the device.
		if !ok || !strings.HasPrefix(m.source, "/dev/") {
			return w, ErrUnknown
		}
		if dev, err = r.device(m.source); err != nil {
			return w, ErrUnknown
		}
	}
	found := map[string]bool{}
	if err := r.below(dev, depth, found, &w.Removable); err != nil {
		return w, err
	}
	for d := range found {
		w.Disks = append(w.Disks, d)
	}
	slices.Sort(w.Disks)
	w.UUID = r.uuid(dev)
	if len(w.Disks) == 0 {
		return w, ErrUnknown
	}
	return w, nil
}

func number(n uint64) string {
	return strconv.FormatUint(uint64(unix.Major(n)), 10) + ":" + strconv.FormatUint(uint64(unix.Minor(n)), 10)
}

// device is the number of a block device's name.
func (r Reader) device(name string) (string, error) {
	real, err := filepath.EvalSymlinks(r.path(name))
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(r.path("sys/class/block/" + filepath.Base(real) + "/dev"))
	return strings.TrimSpace(string(b)), err
}

// below goes down from a block device to the disks it is made of.
func (r Reader) below(dev string, depth int, found map[string]bool, removable *bool) error {
	if depth > maxDepth {
		return ErrUnknown
	}
	dir, err := filepath.EvalSymlinks(r.path("sys/dev/block/" + dev))
	if err != nil {
		return ErrUnknown
	}
	if _, err := os.Stat(filepath.Join(dir, "partition")); err == nil {
		dir = filepath.Dir(dir)
	}
	// A loop device is a file on some other disk.
	if b, err := os.ReadFile(filepath.Join(dir, "loop/backing_file")); err == nil { // #nosec G304 -- sysfs
		w, err := r.of(strings.TrimSpace(string(b)), depth+1)
		if err != nil {
			return ErrUnknown
		}
		for _, d := range w.Disks {
			found[d] = true
		}
		return nil
	}
	parts, _ := os.ReadDir(filepath.Join(dir, "slaves"))
	for _, p := range parts {
		b, err := os.ReadFile(filepath.Join(dir, "slaves", p.Name(), "dev")) // #nosec G304 -- sysfs
		if err != nil {
			return ErrUnknown
		}
		if err := r.below(strings.TrimSpace(string(b)), depth+1, found, removable); err != nil {
			return err
		}
	}
	if len(parts) > 0 {
		return nil
	}
	found[filepath.Base(dir)] = true
	if b, _ := os.ReadFile(filepath.Join(dir, "removable")); strings.TrimSpace(string(b)) == "1" || strings.Contains(dir, "/usb") { // #nosec G304 -- sysfs
		*removable = true
	}
	return nil
}

// uuid finds a device's name in /dev/disk/by-uuid.
func (r Reader) uuid(dev string) string {
	dir := r.path("dev/disk/by-uuid")
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		if n, err := r.device(filepath.Join("dev/disk/by-uuid", e.Name())); err == nil && n == dev {
			return e.Name()
		}
	}
	return ""
}

// Mounted finds where a file system is mounted, "" when it is not. Of several
// places the one that shows all of it comes first.
func (r Reader) Mounted(uuid string) string {
	if uuid == "" || strings.ContainsAny(uuid, "/\x00") {
		return ""
	}
	dev, err := r.device("dev/disk/by-uuid/" + uuid)
	if err != nil {
		return ""
	}
	b, _ := os.ReadFile(r.path("proc/self/mountinfo"))
	part := ""
	for _, m := range mounts(string(b)) {
		same := m.dev == dev
		if !same && strings.HasPrefix(m.dev, "0:") && strings.HasPrefix(m.source, "/dev/") {
			n, err := r.device(m.source)
			same = err == nil && n == dev
		}
		if same && m.root == "/" {
			return m.at
		}
		if same && part == "" {
			part = m.at
		}
	}
	return part
}

// Shared are the disks two places have in common.
func Shared(a, b Where) (both []string) {
	for _, d := range a.Disks {
		if slices.Contains(b.Disks, d) {
			both = append(both, d)
		}
	}
	return both
}
