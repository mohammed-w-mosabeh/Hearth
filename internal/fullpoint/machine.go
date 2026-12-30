package fullpoint

import (
	"bufio"
	"cmp"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Mount is one line of /proc/self/mountinfo.
type Mount struct {
	Dev     string // major:minor
	Sub     string // which part of the file system is mounted
	At      string
	FS      string
	Source  string
	Options []string // of the file system
	RO      bool
}

func parseMounts(text string) []Mount {
	out := []Mount{}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		sep := slices.Index(f, "-")
		if len(f) < 10 || sep < 6 || len(f) < sep+4 {
			continue
		}
		m := Mount{Dev: f[2], Sub: unescape(f[3]), At: unescape(f[4]), FS: f[sep+1], Source: unescape(f[sep+2]), Options: strings.Split(f[sep+3], ",")}
		m.RO = slices.Contains(strings.Split(f[5], ","), "ro") || slices.Contains(m.Options, "ro")
		// A later mount at the same place hides the earlier one.
		out = append(slices.DeleteFunc(out, func(o Mount) bool { return o.At == m.At }), m)
	}
	return out
}

// unescape reads mountinfo's \040 and the like.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// linuxFS are file systems that can hold a point: they keep owners, links and
// extended attributes.
var linuxFS = []string{"ext4", "ext3", "ext2", "xfs", "btrfs", "f2fs"}

// Where is a folder on a disk, found again by the disk's own name even when
// fstab is broken.
type Where struct {
	UUID string `json:"uuid"`
	FS   string `json:"fs"`
	Sub  string `json:"sub"` // from the top of the file system
}

// Part is a piece of the system with a file system of its own, or one that is
// mounted from a folder elsewhere.
type Part struct {
	Path    string `json:"path"` // "" is the root
	Where   Where  `json:"where"`
	Bind    bool   `json:"bind"`
	Include bool   `json:"include"`
	From    string `json:"from,omitempty"`
	Size    int64  `json:"size"`
	Files   int    `json:"files"`
}

// Place is where points can be kept.
type Place struct {
	ID    string `json:"id"` // the file system's UUID
	At    string `json:"at"`
	FS    string `json:"fs"`
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
	Root  bool   `json:"root"` // the disk the system is on: it does not outlive that
	Where Where  `json:"-"`
	sub   string // the part of the file system that is mounted there
}

// Machine reads what this computer is. Root is "/" except in tests.
type Machine struct {
	Root   string
	Mounts func() ([]Mount, error)
	UUID   func(m Mount) string
	Space  func(dir string) (free, total uint64, err error)
}

// ThisMachine is the computer it runs on.
func ThisMachine() *Machine {
	return &Machine{Root: "/", UUID: uuidOf, Space: space, Mounts: func() ([]Mount, error) {
		// Not our own view, which has more mounts in it when a unit is boxed in.
		b, err := os.ReadFile("/proc/1/mountinfo")
		if err != nil {
			return nil, err
		}
		return parseMounts(string(b)), nil
	}}
}

func space(dir string) (free, total uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	size := uint64(st.Bsize) // #nosec G115 -- a block size
	return st.Bavail * size, st.Blocks * size, nil
}

const byUUID = "/dev/disk/by-uuid"

// uuidOf finds the UUID udev knows a mounted disk by.
func uuidOf(m Mount) string {
	if !strings.HasPrefix(m.Source, "/dev/") {
		return ""
	}
	dev, err := filepath.EvalSymlinks(m.Source)
	if err != nil {
		return ""
	}
	list, err := os.ReadDir(byUUID)
	if err != nil {
		return ""
	}
	for _, e := range list {
		if to, err := filepath.EvalSymlinks(filepath.Join(byUUID, e.Name())); err == nil && to == dev {
			return e.Name()
		}
	}
	return ""
}

func (m *Machine) read(name string) string {
	b, err := os.ReadFile(filepath.Join(m.Root, name)) // #nosec G304 -- fixed names below the root
	if err != nil || len(b) > 4<<20 {
		return ""
	}
	return string(b)
}

func (m *Machine) has(name string) bool {
	_, err := os.Stat(filepath.Join(m.Root, name)) // #nosec G703 -- fixed names below the root
	return err == nil
}

// system are the folders the parts of a system can be in. What is mounted
// elsewhere is the user's.
var system = []string{"boot", "etc", "lib", "lib64", "opt", "sbin", "bin", "usr", "var"}

func rel(p string) string { return strings.Trim(path.Clean(p), "/") }

func under(p, dir string) bool {
	return dir == "" || p == dir || strings.HasPrefix(p, dir+"/")
}

func skipped(p string, skip []string) bool {
	return slices.ContainsFunc(skip, func(s string) bool { return under(p, strings.TrimSuffix(strings.Trim(s, "/"), "/*")) })
}

// parts lists the root and what else belongs to the system. choice is what
// the user said about folders mounted from elsewhere.
func (m *Machine) parts(mounts []Mount, choice map[string]bool) (out []Part, root Mount) {
	for _, x := range mounts {
		if x.At == "/" {
			root = x
		}
	}
	out = []Part{{Path: "", Include: true, Where: Where{UUID: m.UUID(root), FS: root.FS, Sub: rel(root.Sub)}}}
	skip := Excluded()
	for _, x := range mounts {
		p := rel(x.At)
		top, _, _ := strings.Cut(p, "/")
		if x.At == "/" || !slices.Contains(system, top) || !slices.Contains(linuxFS, x.FS) {
			continue
		}
		part := Part{Path: p, Include: true, Where: Where{UUID: m.UUID(x), FS: x.FS, Sub: rel(x.Sub)}}
		// A folder shown a second time. A Btrfs subvolume looks the same but
		// is a file system of its own.
		if x.FS != "btrfs" && x.Sub != "/" || x.FS == "btrfs" && !slices.Contains(x.Options, "subvol="+x.Sub) {
			part.Bind = true
			part.From = x.Sub
			for _, o := range mounts {
				if o.Dev == x.Dev && o.At != x.At && under(rel(x.Sub), rel(o.Sub)) {
					part.From = path.Join(o.At, strings.TrimPrefix(rel(x.Sub), rel(o.Sub)))
				}
			}
			on, said := choice[p]
			part.Include = on || !said && !skipped(p, skip) && m.owned(p)
		} else if skipped(p, skip) {
			continue
		}
		if part.Where.UUID == "" {
			part.Include = false
		}
		out = append(out, part)
	}
	slices.SortFunc(out, func(a, b Part) int { return cmp.Compare(a.Path, b.Path) })
	return out, root
}

// owned reports whether a package has files in the folder, so that they have
// to go back together with the packages.
func (m *Machine) owned(p string) bool {
	dir := filepath.Join(m.Root, "var/lib/dpkg/info")
	list, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	want := "\n/" + p + "/"
	for _, e := range list {
		if strings.HasSuffix(e.Name(), ".list") {
			if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && strings.Contains(string(b), want) { // #nosec G304 -- in dpkg's folder
				return true
			}
		}
	}
	return false
}

// places lists where points can be kept, the best first.
func (m *Machine) places(mounts []Mount) []Place {
	var root Mount
	for _, x := range mounts {
		if x.At == "/" {
			root = x
		}
	}
	out := []Place{}
	for _, x := range mounts {
		p := rel(x.At)
		if !slices.Contains(linuxFS, x.FS) || x.RO || !strings.HasPrefix(x.Source, "/dev/") || p == "boot" || skipped(p, passing) && p != "" || m.removable(x) {
			continue
		}
		id := m.UUID(x)
		if id == "" || slices.ContainsFunc(out, func(o Place) bool { return o.ID == id }) {
			continue
		}
		if x.Sub != "/" && x.FS != "btrfs" { // a folder of a disk; its own mount is in the list too
			continue
		}
		free, total, err := m.Space(filepath.Join(m.Root, p))
		if err != nil {
			continue
		}
		pl := Place{ID: id, At: x.At, FS: x.FS, Free: free, Total: total, Root: x.Dev == root.Dev, sub: x.Sub, Where: Where{UUID: id, FS: x.FS, Sub: path.Join(rel(x.Sub), placeDir)}}
		if pl.Root {
			pl.Where.Sub = path.Join(rel(x.Sub), "var/lib/hearth/points/full")
		}
		out = append(out, pl)
	}
	slices.SortStableFunc(out, func(a, b Place) int {
		if a.Root != b.Root {
			if a.Root {
				return 1
			}
			return -1
		}
		return cmp.Compare(b.Free, a.Free)
	})
	return out
}

// placeDir is the folder on a disk that is not the system's.
const placeDir = "hearth-points"

func (m *Machine) removable(x Mount) bool {
	for _, up := range []string{"/", "/../"} { // a partition's disk is above it
		b, err := os.ReadFile(filepath.Join(m.Root, "sys/dev/block") + "/" + x.Dev + up + "removable") // #nosec G304 -- numbers out of mountinfo
		if err == nil {
			return strings.TrimSpace(string(b)) == "1"
		}
	}
	return false
}

// Containers are what must stay out of a point because containers use it.
type Containers struct {
	Roots  []string `json:"roots"`  // where engines keep everything
	Mounts []string `json:"mounts"` // folders containers write to
	Risky  []string `json:"risky"`  // such folders that are the system's own
}

// containers reads Docker's own settings and the settings of its containers.
func (m *Machine) containers(mounts []Mount) Containers {
	c := Containers{Roots: []string{}, Mounts: []string{}, Risky: []string{}}
	root := "/var/lib/docker"
	var conf struct {
		Root string `json:"data-root"`
		Old  string `json:"graph"`
	}
	if json.Unmarshal([]byte(m.read("etc/docker/daemon.json")), &conf) == nil {
		root = cmp.Or(conf.Root, conf.Old, root)
	}
	if path.IsAbs(root) && m.has(root) {
		c.Roots = append(c.Roots, path.Clean(root))
	}
	for _, x := range mounts { // a storage folder nobody told us of
		if x.FS != "overlay" {
			continue
		}
		for _, o := range x.Options {
			if up, ok := strings.CutPrefix(o, "upperdir="); ok {
				for _, mark := range []string{"/overlay2/", "/overlay/", "/overlay-containers/", "/io.containerd."} {
					if i := strings.Index(up, mark); i > 0 && !slices.ContainsFunc(c.Roots, func(r string) bool { return under(rel(up), rel(r)) }) {
						c.Roots = append(c.Roots, path.Clean(up[:i]))
					}
				}
			}
		}
	}
	if len(c.Roots) > 0 {
		list, _ := filepath.Glob(filepath.Join(m.Root, c.Roots[0], "containers/*/config.v2.json"))
		for _, f := range list {
			var v struct {
				MountPoints map[string]struct {
					Source string
					Type   string
					RW     bool
				}
			}
			b, err := os.ReadFile(f) // #nosec G304 -- in Docker's own folder
			if err != nil || json.Unmarshal(b, &v) != nil {
				continue
			}
			for _, p := range v.MountPoints {
				src := path.Clean(p.Source)
				if p.Type != "bind" || !p.RW || !path.IsAbs(src) || slices.ContainsFunc(c.Roots, func(r string) bool { return under(rel(src), rel(r)) }) || skipped(rel(src), Excluded()) {
					continue
				}
				switch {
				case strings.Count(rel(src), "/") == 0 || strings.HasPrefix(src, "/usr/") || strings.HasPrefix(src, "/etc/"):
					c.Risky = append(c.Risky, src)
				default:
					c.Mounts = append(c.Mounts, src)
				}
			}
		}
	}
	for _, l := range []*[]string{&c.Roots, &c.Mounts, &c.Risky} {
		slices.Sort(*l)
		*l = slices.Compact(*l)
	}
	return c
}

// swapFiles are files the kernel swaps to.
func (m *Machine) swapFiles() []string {
	out := []string{"swapfile", "swap.img"}
	for l := range strings.SplitSeq(m.read("proc/swaps"), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[1] == "file" {
			out = append(out, unescape(f[0]))
		}
	}
	return out
}

// within turns a list of paths from the root into one for a part.
func within(list []string, part string, others []Part) []string {
	out := []string{}
	for _, l := range list {
		l = strings.Trim(l, "/")
		if part == "" {
			out = append(out, l)
		} else if r, ok := strings.CutPrefix(l, part+"/"); ok {
			out = append(out, r)
		}
	}
	// What is mounted in the part is another part, or not ours: the folder
	// it is mounted on stays, whatever lies hidden under it.
	for _, o := range others {
		if o.Path != part && under(o.Path, part) {
			out = append(out, strings.TrimPrefix(strings.TrimPrefix(o.Path, part), "/")+"/*")
		}
	}
	return out
}

// Restartable reports whether GRUB can forget a one-time choice: it writes
// only to a plain ext or FAT file system, and would else start the chosen
// entry for ever.
func (m *Machine) Restartable() bool {
	mounts, err := m.Mounts()
	if err != nil {
		return false
	}
	var best Mount
	for _, x := range mounts {
		if under("boot/grub", rel(x.At)) && len(x.At) >= len(best.At) {
			best = x
		}
	}
	if !slices.Contains([]string{"ext2", "ext3", "ext4", "vfat"}, best.FS) {
		return false
	}
	for _, layer := range []string{"/dm", "/md", "/bcache", "/../dm", "/../md", "/../bcache"} {
		if _, err := os.Stat(filepath.Join(m.Root, "sys/dev/block") + "/" + best.Dev + layer); err == nil { // #nosec G703 -- numbers out of mountinfo
			return false
		}
	}
	return true
}
