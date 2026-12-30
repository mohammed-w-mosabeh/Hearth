package fullpoint

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/grubcfg"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
)

// Why a point cannot go back.
const (
	NoTree    = "gone"           // the disk or the copy is not there
	NoKernel  = "no_kernel"      // nothing in it could be started
	NoModules = "kernel_modules" // the kernel that would start has no modules in it
	NoRoom    = "space"
	NoGood    = "damaged" // the copy is not what was saved
	NoOff     = "not_set_up"
)

// Pkg is a package that differs.
type Pkg struct {
	Name string `json:"name"`
	Now  string `json:"now"`  // "" when it is not installed
	Then string `json:"then"` // "" when it was not there
}

// Preview is what going back would do.
type Preview struct {
	Point      *Point       `json:"point"`
	Blocked    string       `json:"blocked"`
	Detail     string       `json:"detail"`
	Packages   []Pkg        `json:"packages"`
	Config     []Difference `json:"config"`  // in /etc
	Folders    []string     `json:"folders"` // of /var/lib whose content goes back
	Write      int          `json:"write"`
	Delete     int          `json:"delete"`
	Bytes      int64        `json:"bytes"`
	Need       int64        `json:"need"` // free room it takes on the way
	Accounts   bool         `json:"accounts"`
	Kernel     string       `json:"kernel"` // that starts afterwards
	Running    string       `json:"running"`
	BootStays  bool         `json:"boot_stays"` // /boot is not in the point
	Unfinished bool         `json:"unfinished"`
	Hash       string       `json:"hash"`
}

const maxShown = 500

// Restore errors.
var (
	ErrChanged = errors.New("the system changed since the preview")
	ErrBlocked = errors.New("this restore point cannot go back")
)

// job is one part of a restore.
type job struct {
	part     Part
	src, dst string
	r        *Restorer
}

// jobs opens the trees of a point beside the ones they belong to.
func (m *Maker) jobs(p *Point) ([]job, []Part, error) {
	c := m.Store.Settings()
	s, err := m.Machine.survey(c)
	if err != nil {
		return nil, nil, err
	}
	parts := slices.Clone(p.Parts)
	if len(parts) == 0 {
		parts = []Part{{Include: true}}
	}
	all := slices.Clone(parts)
	for _, q := range s.Parts {
		if !slices.ContainsFunc(all, func(o Part) bool { return o.Path == q.Path }) {
			all = append(all, q)
		}
	}
	skip := slices.Concat(s.Skip, p.Skip)
	out := []job{}
	for _, part := range parts {
		src, dir, err := m.source(p, part)
		if err != nil {
			return nil, nil, err
		}
		if fi, err := os.Lstat(src); err != nil || !fi.IsDir() {
			return nil, nil, fs.ErrNotExist
		}
		dst, err := open(m.Desk, part)
		if err != nil {
			return nil, nil, err
		}
		r := &Restorer{Skip: NewSkip(within(skip, part.Path, all)), Base: slot(part.Path)}
		if dir != "" {
			if r.Sums, err = readSums(filepath.Join(dir, sumsFile)); err != nil {
				return nil, nil, fmt.Errorf("%w: %w", errDamaged, err)
			}
		}
		out = append(out, job{part, src, dst, r})
	}
	return out, all, nil
}

var errDamaged = errors.New("the list of files is damaged")

// source is where a part of a point is, and the folder with its sums.
func (m *Maker) source(p *Point, part Part) (tree, dir string, err error) {
	if p.Provider == ByCopy {
		place, err := m.Desk.Find(p.Place)
		if err != nil {
			return "", "", err
		}
		dir = filepath.Join(place, p.ID)
		return treeOf(dir, part.Path), dir, nil
	}
	if part.Path != "" {
		dir = filepath.Join(m.Store.Dir, pointsDir, p.ID)
		return treeOf(dir, part.Path), dir, nil
	}
	at, err := m.Desk.Find(p.Place)
	if err != nil {
		return "", "", err
	}
	if p.Number > 0 {
		at = filepath.Join(at, fmt.Sprint(p.Number), "snapshot")
	}
	return at, "", nil
}

// Preview works out what going back would do. It changes nothing.
func (m *Maker) Preview(ctx context.Context, id string) (*Preview, error) {
	p, err := m.Store.Point(id)
	if err != nil {
		return nil, err
	}
	v, _, _, err := m.preview(ctx, p, false)
	return v, err
}

func (m *Maker) preview(ctx context.Context, p *Point, deep bool) (*Preview, []job, [][]Difference, error) {
	r := m.Store.Restoring()
	v := &Preview{Point: p, Packages: []Pkg{}, Config: []Difference{}, Folders: []string{}, Running: m.Kernel(), Unfinished: r != nil}
	blocked := func(why, detail string) (*Preview, []job, [][]Difference, error) {
		v.Blocked, v.Detail = why, detail
		return v, nil, nil, nil
	}
	if p.Provider == BySnapper && p.Place.UUID == "" {
		return blocked(NoOff, "")
	}
	jobs, _, err := m.jobs(p)
	switch {
	case errors.Is(err, errDamaged):
		return blocked(NoGood, "")
	case err != nil:
		return blocked(NoTree, err.Error())
	}
	if why, detail := m.starts(p, jobs, v); why != "" {
		return blocked(why, detail)
	}
	lists := [][]Difference{}
	folders := map[string]bool{}
	grow, largest := map[string]int64{}, int64(0)
	for _, j := range jobs {
		j.r.Deep = deep
		list, err := j.r.Diff(ctx, j.src, j.dst)
		if err != nil {
			return nil, nil, nil, err
		}
		lists = append(lists, list)
		for _, d := range list {
			full := path.Join(j.part.Path, d.Path)
			switch d.Do {
			case Write:
				v.Write++
				v.Bytes += d.size
				grow[j.dst] += d.size - d.now
				largest = max(largest, d.size)
			case Delete:
				v.Delete++
			}
			if under(full, "etc") && d.Do != Rights {
				if len(v.Config) < maxShown {
					v.Config = append(v.Config, Difference{Path: "/" + full, Do: d.Do})
				}
				v.Accounts = v.Accounts || slices.Contains([]string{"etc/passwd", "etc/shadow", "etc/group"}, full)
			}
			if f := strings.Split(full, "/"); len(f) > 3 && f[0] == "var" && f[1] == "lib" && f[2] != "dpkg" && f[2] != "apt" && f[2] != "systemd" {
				folders["/var/lib/"+f[2]] = true
			}
		}
	}
	for f := range folders {
		v.Folders = append(v.Folders, f)
	}
	slices.Sort(v.Folders)
	v.Folders = v.Folders[:min(len(v.Folders), maxShown)]
	for _, j := range jobs {
		need := max(grow[j.dst], 0) + largest + 32<<20
		v.Need = max(v.Need, need)
		if free, _, err := m.Machine.Space(j.dst); err == nil && int64(free) < need { // #nosec G115 -- bytes of a disk
			v.Blocked, v.Detail = NoRoom, "/"+j.part.Path
		}
	}
	if err := m.packages(v, jobs[0]); err != nil && v.Blocked == "" {
		v.Blocked = NoGood
	}
	return v, jobs, lists, nil
}

// packages compares dpkg's list then and now, and seals what was shown.
func (m *Maker) packages(v *Preview, root job) error {
	then, err := points.ListPackages(root.src)
	if err != nil {
		return err
	}
	now, _ := points.ListPackages(root.dst) // it may be what is broken
	is, was := map[string]string{}, map[string]string{}
	h := sha256.New()
	_, _ = fmt.Fprintln(h, v.Point.ID)
	for _, p := range now {
		is[p.ID()] = p.Version
		_, _ = fmt.Fprintln(h, p.ID(), p.Version)
	}
	for _, p := range then {
		was[p.ID()] = p.Version
		if is[p.ID()] != p.Version {
			v.Packages = append(v.Packages, Pkg{Name: p.ID(), Now: is[p.ID()], Then: p.Version})
		}
	}
	for _, p := range now {
		if was[p.ID()] == "" {
			v.Packages = append(v.Packages, Pkg{Name: p.ID(), Now: p.Version})
		}
	}
	slices.SortFunc(v.Packages, func(a, b Pkg) int { return cmp.Compare(a.Name, b.Name) })
	v.Hash = hex.EncodeToString(h.Sum(nil))
	return nil
}

// starts checks that the machine would start afterwards: the menu's first
// kernel is there, with its first file system and its modules.
func (m *Maker) starts(p *Point, jobs []job, v *Preview) (why, detail string) {
	boot, modules := filepath.Join(jobs[0].src, "boot"), jobs[0].src
	for _, j := range jobs {
		if j.part.Path == "boot" {
			boot = j.src
		}
	}
	if l, _ := filepath.Glob(filepath.Join(boot, "vmlinu*")); len(l) == 0 {
		boot, v.BootStays = filepath.Join(m.Machine.Root, "boot"), true
	}
	cfg, err := os.ReadFile(filepath.Join(boot, "grub/grub.cfg")) // #nosec G304 -- in a point or in /boot
	if err != nil {
		return NoKernel, ""
	}
	e := grubcfg.Default(string(cfg))
	if e == nil || strings.Contains(e.Kernel, "/") {
		return NoKernel, ""
	}
	v.Kernel = e.Kernel
	have := func(names ...string) bool {
		for _, n := range names {
			if fi, err := os.Stat(n); err == nil && (fi.IsDir() || fi.Size() > 0) { // #nosec G703 -- a file name in /boot: no slash is let through
				return true
			}
		}
		return false
	}
	if !have(filepath.Join(boot, "vmlinuz-"+e.Kernel), filepath.Join(boot, "vmlinux-"+e.Kernel)) || !have(filepath.Join(boot, "initrd.img-"+e.Kernel)) {
		return NoKernel, e.Kernel
	}
	if !have(filepath.Join(modules, "usr/lib/modules", e.Kernel, "modules.dep"), filepath.Join(modules, "lib/modules", e.Kernel, "modules.dep")) {
		return NoModules, e.Kernel
	}
	return "", ""
}

// Outcome is what a restore did.
type Outcome struct {
	Done    bool     `json:"done"`
	Error   string   `json:"error,omitempty"` // changed, busy, cut, or why it is blocked
	Detail  string   `json:"detail,omitempty"`
	Files   int      `json:"files"`
	Failed  []string `json:"failed"`
	Restart bool     `json:"restart"`
}

// Restore makes the system what it was at a point. hash is what Preview gave;
// a restore that was cut off is finished without one.
func (m *Maker) Restore(ctx context.Context, id, hash string) (*Outcome, error) {
	done, err := m.Store.lock()
	if err != nil {
		return nil, err
	}
	defer done()
	defer func() { _ = m.Store.Drop(workFile) }()
	p, err := m.Store.Point(id)
	if err != nil {
		return nil, err
	}
	free, err := lockDpkg(m.Machine.Root)
	if err != nil {
		return nil, points.ErrBusy
	}
	defer free()
	out := &Outcome{Failed: []string{}}
	v, jobs, lists, err := m.preview(ctx, p, true)
	if err != nil {
		return nil, err
	}
	going := m.Store.Restoring()
	switch {
	case v.Blocked != "":
		out.Error, out.Detail = v.Blocked, v.Detail
		return out, nil
	case v.Hash != hash && (going == nil || going.Point != id):
		return nil, ErrChanged
	}
	for i, j := range jobs { // all of it is read before anything is changed
		bad, err := j.r.Check(ctx, j.src, lists[i])
		if err != nil {
			return nil, err
		}
		if len(bad) > 0 {
			out.Error, out.Detail = NoGood, "/"+path.Join(j.part.Path, bad[0])
			return out, nil
		}
	}
	if p.Provider == BySnapper && going == nil {
		if err := m.replaced(ctx, p); err != nil {
			return nil, err
		}
	}
	note := Restoring{Point: id, Began: time.Now().UnixMilli(), Boot: bootID()}
	if err := m.Store.Put(restoringFile, note); err != nil {
		return nil, err
	}
	if p.Provider == ByCopy {
		if place, err := m.Desk.Find(p.Place); err == nil {
			_ = putJSON(filepath.Join(place, restoringFile), note)
		}
	}
	unix.Sync()
	total, moved, last := v.Bytes, int64(0), time.Time{}
	for _, j := range jobs {
		j.r.Tick = func(n int64) {
			if moved += n; time.Since(last) > time.Second {
				last = time.Now()
				_ = m.Store.Put(workFile, Work{Kind: "restore", Point: id, Done: moved, Total: total, Time: last.UnixMilli()})
			}
		}
	}
	for range 2 { // the second time for what was written to meanwhile
		out.Failed = out.Failed[:0]
		if err := m.apply(ctx, jobs, lists, out); err != nil {
			return nil, err // Restoring stays: it can be finished
		}
		for i, j := range jobs {
			j.r.Deep = false
			if lists[i], err = j.r.Diff(ctx, j.src, j.dst); err != nil {
				return nil, err
			}
		}
	}
	for i, j := range jobs {
		for _, d := range lists[i] {
			if name := "/" + path.Join(j.part.Path, d.Path); d.Do == Write && !under(name, "/var/lib") && len(out.Failed) < 50 {
				out.Failed = append(out.Failed, strings.TrimPrefix(name, "/")+": not as in the point")
			}
		}
	}
	slices.Sort(out.Failed)
	out.Failed = slices.Compact(out.Failed)
	unix.Sync()
	out.Done, out.Restart = true, true
	err = m.Store.Put(restoredFile, Restored{Point: id, Time: time.Now().UnixMilli(), Boot: bootID(), Files: out.Files, Failed: out.Failed})
	if p.Provider == ByCopy {
		if place, err := m.Desk.Find(p.Place); err == nil {
			_ = os.Remove(filepath.Join(place, restoringFile))
		}
	}
	return out, errors.Join(err, m.Store.Drop(restoringFile))
}

// apply writes in an order that leaves something that starts at any time: the
// system first, then the kernels, the boot menu after them, and only then is
// anything deleted.
func (m *Maker) apply(ctx context.Context, jobs []job, lists [][]Difference, out *Outcome) error {
	stage := func(j job, d Difference) int {
		p := path.Join(j.part.Path, d.Path)
		switch {
		case d.Do == Delete:
			return 3
		case p == "boot/grub/grub.cfg":
			return 2
		case under(p, "boot"):
			return 1
		}
		return 0
	}
	for s := range 4 {
		for i, j := range jobs {
			list := slices.DeleteFunc(slices.Clone(lists[i]), func(d Difference) bool { return stage(j, d) != s })
			failed, err := j.r.Apply(ctx, j.src, j.dst, list)
			if err != nil {
				return err
			}
			for _, f := range failed {
				if len(out.Failed) < 50 {
					out.Failed = append(out.Failed, path.Join(j.part.Path, f))
				}
			}
			out.Files += len(list) - len(failed)
		}
		unix.Sync()
	}
	for _, j := range jobs {
		if err := j.r.Times(ctx, j.src, j.dst); err != nil {
			return err
		}
	}
	return nil
}

// lockDpkg keeps apt and dpkg away.
func lockDpkg(root string) (func(), error) {
	files := []*os.File{}
	free := func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
	for _, n := range []string{"lock-frontend", "lock"} {
		f, err := os.OpenFile(filepath.Join(root, "var/lib/dpkg", n), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o640) // #nosec G302,G304 -- dpkg's own lock
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) { // the folder is what is broken
				continue
			}
			free()
			return nil, err
		}
		files = append(files, f)
		if err := unix.FcntlFlock(f.Fd(), unix.F_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}); err != nil {
			free()
			return nil, err
		}
	}
	return free, nil
}

// replacedDir is on the top of a Btrfs file system.
const replacedDir = "hearth-replaced"

// replaced keeps the root that a restore on Btrfs is about to change, as a
// point of its own for seven days. It needs no program, so hearth-rescue can
// do it too.
func (m *Maker) replaced(ctx context.Context, target *Point) error {
	s, err := m.Machine.survey(m.Store.Settings())
	if err != nil {
		return err
	}
	top := s.Parts[0].Where
	at, err := m.Desk.Find(Where{UUID: top.UUID, FS: top.FS, Sub: replacedDir})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(at, 0o700); err != nil {
		return err
	}
	p := &Point{ID: m.Store.newID(), Time: m.Store.Now().UnixMilli(), Trigger: points.ByRollback, Provider: BySnapper, Kernel: m.Kernel(), Skip: s.Skip, Parts: []Part{s.Parts[0]}, Note: target.ID}
	p.Place = Where{UUID: top.UUID, FS: top.FS, Sub: path.Join(replacedDir, p.ID)}
	root, err := m.Desk.Root()
	if err != nil {
		return err
	}
	if list, err := points.ListPackages(root); err == nil {
		p.Packages = len(list)
	}
	if err := snapshot(root, at, p.ID); err != nil {
		return fmt.Errorf("the present system could not be kept: %w", err)
	}
	for _, part := range s.Parts {
		if part.Path == "boot" && part.Where.UUID != "" {
			dir := filepath.Join(m.Store.Dir, pointsDir, p.ID)
			sums, err := newDir(dir)
			if err != nil {
				return err
			}
			err = m.part(ctx, part, p, s.Parts, dir, "", nil, sums, nil)
			if err := errors.Join(err, sums.close()); err != nil {
				return errors.Join(err, os.RemoveAll(dir), unsnapshot(at, p.ID))
			}
			p.Parts = append(p.Parts, part)
		}
	}
	return m.Store.save(p)
}

// Btrfs's own calls, from linux/btrfs.h.
const (
	btrfsSnapCreate  = 0x50009417
	btrfsSnapDestroy = 0x5000940f
	btrfsReadOnly    = 1 << 1
)

func snapshot(subvol, dir, name string) error {
	var a struct {
		fd      int64
		transid uint64
		flags   uint64
		unused  [4]uint64
		name    [4040]byte
	}
	src, err := os.Open(subvol) // #nosec G304 -- the root
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	a.fd, a.flags = int64(src.Fd()), btrfsReadOnly // #nosec G115 -- a descriptor
	copy(a.name[:len(a.name)-1], name)
	return btrfs(dir, btrfsSnapCreate, unsafe.Pointer(&a)) // #nosec G103 -- the kernel reads it
}

func unsnapshot(dir, name string) error {
	var a struct {
		fd   int64
		name [4088]byte
	}
	copy(a.name[:len(a.name)-1], name)
	return btrfs(dir, btrfsSnapDestroy, unsafe.Pointer(&a)) // #nosec G103 -- as above
}

func btrfs(dir string, call uintptr, arg unsafe.Pointer) error {
	d, err := os.Open(dir) // #nosec G304 -- a folder of ours
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, d.Fd(), call, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}
