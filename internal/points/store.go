// Package points is root's side of restore points (docs/specs/plus.md C3,
// SECURITY S31). A light point holds the list of packages with their exact
// versions, the package files of what an update is about to replace, and how
// the system was doing. It lives in a folder that is root's alone; hearthd and
// the browser name a point by its ID and never send a file or a path.
package points

import (
	"cmp"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Levels and triggers of a point.
const (
	Light = "light"

	ByUpdate   = "update"   // Hearth made it before an update
	ByHook     = "hook"     // apt's hook did, for an update made elsewhere
	ByHand     = "manual"   // the user asked
	ByRollback = "rollback" // the state before a rollback
)

// Where a saved package file came from.
const (
	FromEarlier  = "earlier" // an earlier point has it
	FromCache    = "cache"
	FromSource   = "source"
	FromSnapshot = "snapshot"
	FromFiles    = "files" // packed again from what is installed
)

// Why a version was not saved.
const (
	NotSpace  = "space"
	NotTime   = "time" // the hook had to end
	NotPacked = "failed"
	NotAsked  = "unplanned" // nothing said it would change
)

// Package is one installed package at the time of the point.
type Package struct {
	Name    string `json:"name"`
	Arch    string `json:"arch"`
	Version string `json:"version"`
	Source  string `json:"source,omitempty"`
	Hold    bool   `json:"hold,omitempty"`
	Auto    bool   `json:"auto,omitempty"`
}

// ID is name:arch.
func (p Package) ID() string { return p.Name + ":" + p.Arch }

// File is a package file in the store, named by its SHA-256.
type File struct {
	SHA  string `json:"sha"`
	Size int64  `json:"size"`
	From string `json:"from"`
}

// Change is one package the update was to change, or did.
type Change struct {
	Name string `json:"name"`
	Arch string `json:"arch"`
	Old  string `json:"old,omitempty"` // empty: it was added
	New  string `json:"new,omitempty"` // empty: removed, or not known yet
	File *File  `json:"file,omitempty"`
	Not  string `json:"not,omitempty"` // why there is no file
}

// ID is name:arch.
func (c Change) ID() string { return c.Name + ":" + c.Arch }

// Port is a program that listens.
type Port struct {
	Proto string `json:"proto"`
	Port  int    `json:"port"`
	Unit  string `json:"unit,omitempty"`
}

// State is how the system was doing.
type State struct {
	Kernel   string   `json:"kernel"`
	Kernels  []string `json:"kernels"`
	Failed   []string `json:"failed"`
	Active   []string `json:"active"`
	Ports    []Port   `json:"ports"`
	Resolves *bool    `json:"resolves,omitempty"` // nil: there was no network to ask
	Audit    []string `json:"audit"`              // dpkg --audit
}

// Trouble is one thing that got worse after an update.
type Trouble struct {
	Kind  string   `json:"kind"` // failed, stopped, port, names, audit, display
	Unit  string   `json:"unit,omitempty"`
	Port  int      `json:"port,omitempty"`
	Lines []string `json:"lines,omitempty"` // of its log, masked
}

// Health is the comparison after an update.
type Health struct {
	Time    int64     `json:"time"`
	OK      bool      `json:"ok"`
	Trouble []Trouble `json:"trouble"`
}

// After is what the update did.
type After struct {
	Time     int64  `json:"time"`
	Snapshot string `json:"snapshot,omitempty"`
	Health   Health `json:"health"`
}

// Point is a restore point without its list of packages.
type Point struct {
	ID       string   `json:"id"`
	Time     int64    `json:"time"`
	Level    string   `json:"level"`
	Trigger  string   `json:"trigger"`
	Count    int      `json:"count"` // of packages
	Changes  []Change `json:"changes"`
	State    State    `json:"state"`
	Snapshot string   `json:"snapshot,omitempty"` // of the config history, taken before
	Pinned   bool     `json:"pinned,omitempty"`
	After    *After   `json:"after,omitempty"`
}

// Settings are the user's choices.
type Settings struct {
	Hook bool `json:"hook"` // record updates made outside Hearth
	Keep int  `json:"keep"`
}

// Limits.
const (
	DefaultKeep = 20
	MinKeep     = 3
	MaxKeep     = 100
	keepFree    = 15 // percent of the disk that is never used
	maxMeta     = 32 << 20
	maxPackages = 20000
)

const (
	settingsFile = "settings.json"
	hookFlag     = "hook" // apt's hook runs only when it is there
	openFile     = "open" // the ID of a point whose update has not been looked at
	lockFile     = "lock"
	debsDir      = "debs"
	pointFile    = "point.json"
	packagesFile = "packages.json.gz"
)

var idRe = lazyre.New(`^\d{8}T\d{6}Z-[0-9a-f]{6}$`)

// ErrNoPoint is the answer for an ID nothing goes by.
var ErrNoPoint = errors.New("there is no such restore point")

// ErrBusy is the answer while another piece of work goes on.
var ErrBusy = errors.New("another restore point is being worked on")

// Store is the folder.
type Store struct {
	Dir string
	Now func() time.Time
	// Free returns the free and the total bytes of the store's disk.
	Free func(dir string) (free, total uint64, err error)
}

// Open is the store in dir on the real system.
func Open(dir string) *Store { return &Store{Dir: dir, Now: time.Now, Free: diskFree} }

func diskFree(dir string) (free, total uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, 0, err
	}
	size := uint64(st.Bsize) // #nosec G115 -- a block size
	return st.Bavail * size, st.Blocks * size, nil
}

func (s *Store) newID() string {
	var b [3]byte
	_, _ = rand.Read(b[:])
	return s.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b[:])
}

// Lock lets one piece of work at a time change the store. The lock ends with
// the process, so a crash leaves nothing behind.
func (s *Store) Lock() (func(), error) {
	if err := os.MkdirAll(filepath.Join(s.Dir, debsDir), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, lockFile), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- the store's own
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil { // #nosec G115 -- a descriptor
		_ = f.Close()
		return nil, ErrBusy
	}
	return func() { _ = f.Close() }, nil
}

func (s *Store) put(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(s.Dir, name), b)
}

func (s *Store) get(name string, v any) error {
	b, err := readFile(filepath.Join(s.Dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func readFile(name string) ([]byte, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW, 0) // #nosec G304 -- the store's own, by a checked ID
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var r io.Reader = f
	if strings.HasSuffix(name, ".gz") {
		z, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		r = z
	}
	b, err := io.ReadAll(io.LimitReader(r, maxMeta+1))
	if err == nil && len(b) > maxMeta {
		err = errors.New("too large")
	}
	return b, err
}

// writeFile replaces a file so that a crash leaves the old one or the new one.
func writeFile(name string, b []byte) error {
	tmp := name + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- see readFile
	if err != nil {
		return err
	}
	if strings.HasSuffix(name, ".gz") {
		z := gzip.NewWriter(f)
		_, err = z.Write(b)
		err = errors.Join(err, z.Close())
	} else {
		_, err = f.Write(b)
	}
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(tmp, name)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// Settings returns the choices, or the defaults.
func (s *Store) Settings() Settings {
	c := Settings{Keep: DefaultKeep}
	_ = s.get(settingsFile, &c)
	c.Keep = min(max(c.Keep, MinKeep), MaxKeep)
	return c
}

// Set stores the choices. The hook's flag is a file of its own, so that the
// hook can tell without reading anything.
func (s *Store) Set(c Settings) error {
	if c.Keep < MinKeep || c.Keep > MaxKeep {
		return errors.New("the number of points to keep is out of range")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	if err := s.put(settingsFile, c); err != nil {
		return err
	}
	flag := filepath.Join(s.Dir, hookFlag)
	if c.Hook {
		return writeFile(flag, nil)
	}
	if err := os.Remove(flag); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// List returns every point, the newest first. One that cannot be read is
// left out.
func (s *Store) List() ([]Point, error) {
	dirs, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Point{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Point{}
	for _, d := range dirs {
		if !d.IsDir() || !idRe.MatchString(d.Name()) {
			continue
		}
		if p, err := s.Point(d.Name()); err == nil {
			out = append(out, *p)
		}
	}
	slices.SortFunc(out, func(a, b Point) int {
		return cmp.Or(cmp.Compare(b.Time, a.Time), cmp.Compare(b.ID, a.ID))
	})
	return out, nil
}

// Point reads one point.
func (s *Store) Point(id string) (*Point, error) {
	if !idRe.MatchString(id) {
		return nil, ErrNoPoint
	}
	var p Point
	if err := s.get(filepath.Join(id, pointFile), &p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoPoint
		}
		return nil, err
	}
	if p.ID != id {
		return nil, ErrNoPoint
	}
	return &p, nil
}

// Packages reads the list of packages of a point.
func (s *Store) Packages(id string) ([]Package, error) {
	if !idRe.MatchString(id) {
		return nil, ErrNoPoint
	}
	var l []Package
	if err := s.get(filepath.Join(id, packagesFile), &l); err != nil {
		return nil, err
	}
	return l, nil
}

// add stores a new point: it shows in the list only when it is whole.
func (s *Store) add(p *Point, list []Package) error {
	tmp := filepath.Join(s.Dir, ".new")
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	err := errors.Join(s.put(".new/"+packagesFile, list), s.put(".new/"+pointFile, p))
	if err == nil {
		err = os.Rename(tmp, filepath.Join(s.Dir, p.ID))
	}
	if err != nil {
		_ = os.RemoveAll(tmp)
	}
	return err
}

func (s *Store) update(p *Point) error { return s.put(filepath.Join(p.ID, pointFile), p) }

// Pin keeps a point from being removed, or lets it go again.
func (s *Store) Pin(id string, on bool) error {
	done, err := s.Lock()
	if err != nil {
		return err
	}
	defer done()
	p, err := s.Point(id)
	if err != nil {
		return err
	}
	p.Pinned = on
	return s.update(p)
}

// ErrKept is why a point cannot be deleted.
var ErrKept = errors.New("this point is pinned, or it is the newest one after which everything worked")

// Delete removes one point and the package files only it held.
func (s *Store) Delete(id string) error {
	done, err := s.Lock()
	if err != nil {
		return err
	}
	defer done()
	list, err := s.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(list, func(p Point) bool { return p.ID == id })
	if i < 0 {
		return ErrNoPoint
	}
	if list[i].Pinned || id == Healthy(list) {
		return ErrKept
	}
	if err := os.RemoveAll(filepath.Join(s.Dir, id)); err != nil {
		return err
	}
	return s.sweep(slices.Delete(list, i, i+1))
}

// Healthy is the newest point after which everything worked, "" for none.
func Healthy(list []Point) string {
	for _, p := range list {
		if p.After != nil && p.After.Health.OK {
			return p.ID
		}
	}
	return ""
}

// prune removes the oldest points beyond the number to keep. Spare is one that
// is being rolled back to.
func (s *Store) prune(keep int, spare string) error {
	list, err := s.List()
	if err != nil {
		return err
	}
	healthy, n := Healthy(list), 0
	left := []Point{}
	for _, p := range list {
		if n++; n <= keep || p.Pinned || p.ID == healthy || p.ID == spare {
			left = append(left, p)
			continue
		}
		if err := os.RemoveAll(filepath.Join(s.Dir, p.ID)); err != nil {
			return err
		}
	}
	return s.sweep(left)
}

// sweep removes package files no point names.
func (s *Store) sweep(list []Point) error {
	used := map[string]bool{}
	for _, p := range list {
		for _, c := range p.Changes {
			if c.File != nil {
				used[c.File.SHA+".deb"] = true
			}
		}
	}
	files, err := os.ReadDir(filepath.Join(s.Dir, debsDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, f := range files {
		if !used[f.Name()] {
			if err := os.RemoveAll(filepath.Join(s.Dir, debsDir, f.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// Used is how many bytes the package files take.
func (s *Store) Used() (n int64) {
	files, _ := os.ReadDir(filepath.Join(s.Dir, debsDir))
	for _, f := range files {
		if fi, err := f.Info(); err == nil && fi.Mode().IsRegular() {
			n += fi.Size()
		}
	}
	return n
}

// room reports whether size more bytes leave the last part of the disk free.
func (s *Store) room(size int64) bool {
	free, total, err := s.Free(s.Dir)
	return err == nil && size >= 0 && free > uint64(size) && (free-uint64(size))/keepFree >= total/100
}

var shaRe = lazyre.New(`^[0-9a-f]{64}$`)

func (s *Store) deb(sha string) string { return filepath.Join(s.Dir, debsDir, sha+".deb") }

// ErrAltered is the refusal of a package file that is not what was saved.
var ErrAltered = errors.New("the saved package file was changed after it was saved")

// verify reads a package file again and compares it with its name. What is
// not the same is never installed.
func (s *Store) verify(f *File) error {
	if f == nil || !shaRe.MatchString(f.SHA) {
		return ErrAltered
	}
	got, size, err := sumFile(s.deb(f.SHA))
	if err != nil || got != f.SHA || size != f.Size {
		return ErrAltered
	}
	return nil
}

func sumFile(name string) (string, int64, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW, 0) // #nosec G304 -- the store's own, by its hash
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", 0, errors.New("not a file")
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// keep takes a package file into the store. The caller has checked what it is.
func (s *Store) keep(src, from string) (*File, error) {
	in, err := os.OpenFile(src, os.O_RDONLY|unix.O_NOFOLLOW, 0) // #nosec G304 -- found by the caller in a folder of root's
	if err != nil {
		return nil, err
	}
	defer func() { _ = in.Close() }()
	tmp := filepath.Join(s.Dir, debsDir, ".new")
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- the store's own
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	f := &File{SHA: hex.EncodeToString(h.Sum(nil)), Size: n, From: from}
	return f, os.Rename(tmp, s.deb(f.SHA))
}
