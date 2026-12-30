package fullpoint

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// Runner starts one of safeexec's commands.
type Runner func(ctx context.Context, name string, args ...string) (safeexec.Result, error)

// Maker makes full points.
type Maker struct {
	Store   *Store
	Machine *Machine
	Desk    *Desk
	Run     Runner
	Kernel  func() string
	Rescue  string // the program that is kept beside the points
}

// Errors a user can do something about.
var (
	ErrOff     = errors.New("full restore points are not set up")
	ErrSpace   = errors.New("the disk for restore points is too full")
	ErrNoWay   = errors.New("this system cannot have full restore points")
	ErrMissing = errors.New("a program is missing")
)

// Request is what the broker asks the unit to do.
type Request struct {
	Trigger  string `json:"trigger"`
	Light    string `json:"light,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
}

// deep are packages before whose update a full point is made: the kernel,
// the C library, the init system, boot loaders, the desktop session and
// graphics drivers.
var deep = lazyre.New(`^(?:linux-image-.*|linux-headers-.*|libc6|libc-bin|systemd|systemd-sysv|udev|grub-.*|shim-signed|initramfs-tools(?:-core)?|dracut|gdm3|sddm|lightdm|gnome-shell|gnome-session.*|mutter|libmutter-.*|plasma-workspace|plasma-desktop|kwin-.*|xfce4-session|cinnamon|xserver-xorg-core|xwayland|libwayland-.*|libgl1-mesa-dri|mesa-.*|libdrm2|nvidia-.*|firmware-.*)$`)

// Deep reports whether an update is one a full point is made for.
func Deep(names []string) bool {
	return len(names) > bigUpdate || slices.ContainsFunc(names, func(n string) bool {
		n, _, _ = strings.Cut(n, ":")
		return deep.MatchString(n)
	})
}

// Due reports whether a point should be made by itself before an update.
func (s *Store) Due(names []string) bool {
	c := s.Settings()
	if !c.On || !c.Auto || !Deep(names) {
		return false
	}
	if c.Provider == BySnapper && snapperHook() {
		return false // snapper's own hook makes one for this very update
	}
	list, err := s.List()
	return err == nil && !slices.ContainsFunc(list, func(p Point) bool { return s.Now().Sub(time.UnixMilli(p.Time)) < perDay && !p.Adopted })
}

func snapperHook() bool {
	if _, err := os.Stat("/etc/apt/apt.conf.d/80snapper"); err != nil {
		return false
	}
	b, _ := os.ReadFile("/etc/default/snapper")
	for l := range strings.SplitSeq(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "DISABLE_APT_SNAPSHOT="); ok && strings.Trim(v, `"'`) == "yes" {
			return false
		}
	}
	return true
}

func (s *Store) newID() string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return s.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

// Setup keeps the choices after a look at whether they can be.
func (m *Maker) Setup(ctx context.Context, c Settings) error {
	done, err := m.Store.lock()
	if err != nil {
		return err
	}
	defer done()
	if !c.On {
		old := m.Store.Settings()
		old.On = false
		return m.Store.Put(settingsFile, old)
	}
	s, err := m.Machine.survey(c)
	if err != nil {
		return err
	}
	if s.Provider == "" {
		return ErrNoWay
	}
	if s.Missing != "" {
		return ErrMissing
	}
	c.Provider, c.Place, c.Where = s.Provider, "", Where{}
	if s.Provider == ByCopy {
		c.Place = s.Place
		for _, p := range s.Places {
			if p.ID == s.Place {
				c.Where = p.Where
			}
		}
	} else if _, err := os.Stat("/etc/snapper/configs/root"); err != nil {
		if _, err := m.Run(ctx, "snapper-config", safeexec.SnapperConfig...); err != nil {
			return err
		}
		// Snapshots by the hour were not asked for.
		if _, err := m.Run(ctx, "snapper-quiet", safeexec.SnapperQuiet...); err != nil {
			return err
		}
	}
	if c.Provider == BySnapper {
		if c.Where, err = m.snapPlace(s); err != nil {
			return err
		}
	}
	before := m.Store.Settings()
	var last Done
	if m.Store.Get(readyFile, &last) == nil && last.Ready != nil {
		c.Size = last.Ready.First
	}
	if err := m.Store.Put(settingsFile, c); err != nil {
		return err
	}
	if err := m.card(s, c); err != nil {
		return err
	}
	return m.shareDebs(ctx, s, c, before.Where)
}

// The saved package files of light points are large too, so they move to the
// place with the full ones. hearth-points-debs' mount unit shows them where
// the light points' units look, through this link.
const (
	debsDir  = "debs"
	debsLink = "place"
)

func (m *Maker) card(s *survey, c Settings) error {
	at := ""
	for _, p := range s.Places {
		if p.ID == c.Place && c.Provider == ByCopy {
			at = filepath.Join(p.At, strings.TrimPrefix(c.Where.Sub, rel(p.sub)))
		}
	}
	return m.Store.Put(cardFile, m.Machine.Card(at))
}

func (m *Maker) shareDebs(ctx context.Context, s *survey, c Settings, before Where) error {
	local, link := filepath.Join(m.Store.Dir, debsDir), filepath.Join(m.Store.Dir, debsLink)
	want := ""
	for _, p := range s.Places {
		if p.ID == c.Place && c.Provider == ByCopy && !p.Root {
			want = filepath.Join(p.At, placeDir, debsDir)
		}
	}
	from := []string{local}
	if old, err := os.Readlink(link); err == nil {
		if old == want {
			return nil
		}
		// Without the disk they were on, they stay there.
		if place, err := m.place(before); err == nil {
			from = append(from, filepath.Join(place, debsDir))
		}
	}
	to := local
	if want != "" {
		place, err := m.place(c.Where)
		if err != nil {
			return err
		}
		to = filepath.Join(place, debsDir)
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	for _, dir := range from {
		list, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, e := range list {
			src, dst := filepath.Join(dir, e.Name()), filepath.Join(to, e.Name())
			if src == dst || !e.Type().IsRegular() || !debRe.MatchString(e.Name()) {
				continue
			}
			tmp := dst + ".new"
			_ = os.Remove(tmp)
			if _, err := copyFile(ctx, src, tmp); err != nil {
				return errors.Join(err, os.Remove(tmp))
			}
			if err := errors.Join(os.Rename(tmp, dst), flush(to)); err != nil {
				return err
			}
			if err := os.Remove(src); err != nil {
				return err
			}
		}
	}
	if err := os.Remove(link); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if want == "" {
		return nil
	}
	return os.Symlink(want, link)
}

var debRe = lazyre.New(`^[0-9a-f]{64}\.deb$`)

// snapPlace is where snapper keeps its snapshots: in the root's own folder,
// or in a subvolume that is mounted there.
func (m *Maker) snapPlace(s *survey) (Where, error) {
	for _, x := range s.mounts {
		if x.At == "/.snapshots" && x.FS == "btrfs" {
			return Where{UUID: m.Machine.UUID(x), FS: x.FS, Sub: rel(x.Sub)}, nil
		}
	}
	if !m.Machine.has(".snapshots") {
		return Where{}, ErrNoWay
	}
	top := s.Parts[0].Where
	return Where{UUID: top.UUID, FS: top.FS, Sub: filepath.Join(top.Sub, ".snapshots")}, nil
}

// Make makes a point.
func (m *Maker) Make(ctx context.Context, r Request) (*Point, error) {
	done, err := m.Store.lock()
	if err != nil {
		return nil, err
	}
	defer done()
	c := m.Store.Settings()
	if !c.On {
		return nil, ErrOff
	}
	s, err := m.Machine.survey(c)
	if err != nil {
		return nil, err
	}
	if s.Provider != c.Provider {
		return nil, ErrNoWay
	}
	defer func() { _ = m.Store.Drop(workFile) }()
	p := &Point{ID: m.Store.newID(), Time: m.Store.Now().UnixMilli(), Trigger: r.Trigger, Provider: c.Provider, Place: c.Where, Kernel: m.Kernel(), Light: r.Light, Snapshot: r.Snapshot, Skip: s.Skip,
		Parts: slices.DeleteFunc(slices.Clone(s.Parts), func(p Part) bool { return !p.Include })}
	for _, q := range s.Parts {
		if !q.Include { // left out for good, also when it is not mounted some day
			p.Skip = append(p.Skip, q.Path+"/*")
		}
	}
	if list, err := points.ListPackages(m.Machine.Root); err == nil {
		p.Packages = len(list)
	}
	if c.Provider == BySnapper {
		err = m.snap(ctx, p)
	} else {
		err = m.copy(ctx, c, p, s.Parts)
	}
	if err != nil {
		return nil, err
	}
	if err := m.Store.save(p); err != nil {
		return nil, err
	}
	return p, errors.Join(m.card(s, c), m.prune(ctx, c))
}

// snap lets snapper make the snapshot. A /boot of its own is not in it, so it
// is copied into Hearth's folder.
func (m *Maker) snap(ctx context.Context, p *Point) error {
	res, err := m.Run(ctx, "snapper-create", safeexec.SnapperCreate...)
	if err != nil {
		return err
	}
	if p.Number, err = strconv.Atoi(strings.TrimSpace(string(res.Stdout))); err != nil || p.Number <= 0 {
		return errors.New("snapper did not say which snapshot it made")
	}
	dir := filepath.Join(m.Store.Dir, pointsDir, p.ID)
	out, err := newDir(dir)
	if err != nil {
		return err
	}
	defer func() { _ = out.close() }()
	keep := []Part{}
	for _, part := range p.Parts {
		if part.Path == "" {
			keep = append(keep, part)
			continue
		}
		if part.Path != "boot" { // another disk: a snapshot of the root says nothing of it
			continue
		}
		if err := m.part(ctx, part, p, p.Parts, dir, "", nil, out, nil); err != nil {
			return errors.Join(err, os.RemoveAll(dir))
		}
		keep = append(keep, part)
	}
	p.Parts = keep
	return nil
}

func newDir(dir string) (*sums, error) {
	if err := os.MkdirAll(filepath.Join(dir, treeDir), 0o700); err != nil {
		return nil, err
	}
	return newSums(filepath.Join(dir, sumsFile))
}

// slot is the folder of a part in a point.
func slot(part string) string { return "root/" + part }

func treeOf(dir, part string) string {
	if part == "" {
		return filepath.Join(dir, treeDir, "root")
	}
	return filepath.Join(dir, treeDir, "part-"+strings.ReplaceAll(part, "/", "-"))
}

func (m *Maker) part(ctx context.Context, part Part, p *Point, all []Part, dir, prev string, prevSums map[string]string, out *sums, room func() error) error {
	from, err := open(m.Desk, part)
	if err != nil {
		return err
	}
	c := &Copier{Skip: NewSkip(within(p.Skip, part.Path, all)), Sums: prevSums, Out: out, Base: slot(part.Path)}
	if prev != "" {
		c.Prev = treeOf(prev, part.Path)
	}
	var full error
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	base := Counts{Files: p.Files, Bytes: p.Bytes}
	c.Tick = every(time.Second, func(n Counts) {
		_ = m.Store.Put(workFile, Work{Kind: "make", Point: p.ID, Done: base.Bytes + n.Bytes, Total: max(p.expected(), m.Store.Settings().Size), Time: time.Now().UnixMilli()})
		if room != nil {
			if full = room(); full != nil {
				stop()
			}
		}
	})
	if err := c.Copy(ctx, from, treeOf(dir, part.Path)); err != nil {
		return cmp.Or(full, err)
	}
	p.Files += c.Count.Files
	p.Bytes += c.Count.Bytes
	p.Written += c.Count.Written
	return nil
}

func (p *Point) expected() (n int64) {
	for _, x := range p.Parts {
		n += x.Size
	}
	return n
}

func (m *Maker) copy(ctx context.Context, c Settings, p *Point, all []Part) error {
	place, err := m.place(c.Where)
	if err != nil {
		return err
	}
	m.sweep(place)
	room := func() error {
		free, total, err := m.Machine.Space(place)
		if err == nil && free < max(leastFree, total/100*keepFree) {
			return ErrSpace
		}
		return err
	}
	if err := room(); err != nil {
		return err
	}
	prev, prevSums := "", map[string]string(nil)
	list, err := m.Store.List()
	if err != nil {
		return err
	}
	for _, e := range list {
		if e.Provider == ByCopy && e.Place == c.Where {
			prev = filepath.Join(place, e.ID)
			if prevSums, err = readSums(filepath.Join(prev, sumsFile)); err == nil {
				for i := range p.Parts { // for the progress shown
					for _, q := range e.Parts {
						if q.Path == p.Parts[i].Path {
							p.Parts[i].Size = q.Size
						}
					}
				}
				break
			}
			prev = ""
		}
	}
	dir := filepath.Join(place, p.ID+partSuffix)
	out, err := newDir(dir)
	if err != nil {
		return err
	}
	for i := range p.Parts {
		before := p.Bytes
		if err := m.part(ctx, p.Parts[i], p, all, dir, prev, prevSums, out, room); err != nil {
			if errors.Is(err, unix.ENOSPC) {
				err = ErrSpace
			}
			return errors.Join(err, out.close(), os.RemoveAll(dir))
		}
		p.Parts[i].Size = p.Bytes - before
	}
	err = errors.Join(out.close(), putJSON(filepath.Join(dir, "point.json"), p), m.keepRescue(place), putJSON(filepath.Join(place, settingsFile), c))
	if err == nil {
		err = flush(place)
	}
	if err == nil {
		err = os.Rename(dir, filepath.Join(place, p.ID))
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	return flush(place)
}

func flush(dir string) error {
	f, err := os.Open(dir) // #nosec G304 -- the place
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return unix.Syncfs(int(f.Fd())) // #nosec G115 -- a descriptor
}

// place opens the folder with the points, and makes it if it is not there.
func (m *Maker) place(w Where) (string, error) {
	place, err := m.Desk.Find(w)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(place, 0o700); err != nil {
		return "", err
	}
	var st unix.Stat_t
	if err := unix.Lstat(place, &st); err != nil {
		return "", err
	}
	if int(st.Uid) != os.Geteuid() || st.Mode&0o077 != 0 {
		return "", errors.New("the folder for restore points is not root's alone")
	}
	return place, nil
}

// sweep deletes what a cut left half made.
func (m *Maker) sweep(place string) {
	list, _ := os.ReadDir(place)
	for _, e := range list {
		if id, ok := strings.CutSuffix(e.Name(), partSuffix); ok && idRe.MatchString(id) {
			_ = os.RemoveAll(filepath.Join(place, e.Name()))
		}
	}
}

// keepRescue puts hearth-rescue beside the points, since a restore replaces
// the root it is in.
func (m *Maker) keepRescue(place string) error {
	in, err := os.Open(m.Rescue)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp := filepath.Join(place, rescueName+".new")
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|unix.O_NOFOLLOW, 0o700) // #nosec G302,G304 -- a program, in root's folder
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(place, rescueName))
}

// Delete deletes a point, but not the pinned one or the newest after which
// everything worked.
func (m *Maker) Delete(ctx context.Context, id string) error {
	done, err := m.Store.lock()
	if err != nil {
		return err
	}
	defer done()
	p, err := m.Store.Point(id)
	if err != nil {
		return err
	}
	if p.Pinned || p.Kept {
		return points.ErrKept
	}
	if r := m.Store.Restoring(); r != nil && r.Point == id {
		return points.ErrBusy
	}
	return m.delete(ctx, *p)
}

func (m *Maker) delete(ctx context.Context, p Point) error {
	if p.Provider == BySnapper {
		if p.Number > 0 {
			if _, err := m.Run(ctx, "snapper-delete", safeexec.SnapperDelete(p.Number)...); err != nil {
				return err
			}
		} else { // the root a restore replaced
			at, err := m.Desk.Find(Where{UUID: p.Place.UUID, FS: p.Place.FS, Sub: replacedDir})
			if err != nil {
				return err
			}
			if err := unsnapshot(at, p.ID); err != nil && !errors.Is(err, unix.ENOENT) {
				return err
			}
		}
		if err := os.RemoveAll(filepath.Join(m.Store.Dir, pointsDir, p.ID)); err != nil {
			return err
		}
	} else {
		place, err := m.place(p.Place)
		if err != nil {
			return err
		}
		// Renamed first, so that half a point is never taken for one.
		half := filepath.Join(place, p.ID+partSuffix)
		if err := os.Rename(filepath.Join(place, p.ID), half); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.RemoveAll(half); err != nil {
			return err
		}
	}
	return m.Store.Drop(filepath.Join(pointsDir, p.ID+".json"))
}

// prune keeps the newest points and the ones that must stay. The root that a
// restore replaced goes after seven days.
func (m *Maker) prune(ctx context.Context, c Settings) error {
	list, err := m.Store.List()
	if err != nil {
		return err
	}
	n := 0
	for _, p := range list {
		if p.Adopted {
			continue // snapper looks after its own
		}
		if p.Trigger == points.ByRollback {
			if m.Store.Now().Sub(time.UnixMilli(p.Time)) > keepOld*time.Hour && !p.Pinned {
				if err := m.delete(ctx, p); err != nil {
					return err
				}
			}
			continue
		}
		if n++; n > c.Keep && !p.Pinned && !p.Kept {
			if err := m.delete(ctx, p); err != nil {
				return err
			}
		}
	}
	return nil
}
