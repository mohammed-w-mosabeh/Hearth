package fullpoint

import (
	"cmp"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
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
)

// Providers.
const (
	ByCopy    = "copy"    // Hearth's own copy on a Linux file system
	BySnapper = "snapper" // a Btrfs snapshot that snapper makes
)

// Settings are the user's choices for full points.
type Settings struct {
	On    bool            `json:"on"`
	Auto  bool            `json:"auto"`  // before large or deep updates
	Place string          `json:"place"` // a Place's ID, "" with snapper
	Keep  int             `json:"keep"`
	Binds map[string]bool `json:"binds,omitempty"`
	// Where is what Place was when it was chosen.
	Where    Where  `json:"where"`
	Provider string `json:"provider"`
	Size     int64  `json:"size"` // of the first point, about
}

// Limits.
const (
	DefaultKeep = 5
	MinKeep     = 1
	MaxKeep     = 20
	keepFree    = 15      // percent of the disk that is never used
	leastFree   = 1 << 30 // and never less than this
	keepOld     = 7 * 24  // hours the replaced root is kept
	maxAdopted  = 30      // of snapper's own snapshots in the list
	bigUpdate   = 50      // packages
	perDay      = 24 * time.Hour
)

// Point is a full point.
type Point struct {
	ID       string        `json:"id"`
	Time     int64         `json:"time"`
	Trigger  string        `json:"trigger"`
	Provider string        `json:"provider"`
	Place    Where         `json:"place"`
	Number   int           `json:"number,omitempty"` // snapper's
	Adopted  bool          `json:"adopted,omitempty"`
	Note     string        `json:"note,omitempty"` // snapper's description
	Packages int           `json:"packages"`
	Kernel   string        `json:"kernel"`
	Parts    []Part        `json:"parts"`
	Skip     []string      `json:"skip"`
	Files    int           `json:"files"`
	Bytes    int64         `json:"bytes"`
	Written  int64         `json:"written"`
	Light    string        `json:"light,omitempty"` // the light point made with it
	Snapshot string        `json:"snapshot,omitempty"`
	Pinned   bool          `json:"pinned"`
	Kept     bool          `json:"kept"`
	After    *points.After `json:"after,omitempty"`
}

// Work is what goes on now.
type Work struct {
	Kind  string `json:"kind"` // make, restore
	Point string `json:"point,omitempty"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	Time  int64  `json:"time"`
}

// Restoring is a restore that has begun. While the file is there, the system
// is a mixture, and the restore can be finished by running it again.
type Restoring struct {
	Point string `json:"point"`
	Began int64  `json:"began"`
	Boot  string `json:"boot"` // the start of the machine it ran in
}

// Restored is the outcome of the last restore.
type Restored struct {
	Point  string   `json:"point"`
	Time   int64    `json:"time"`
	Boot   string   `json:"boot"` // a restart is needed while this is the running one
	Files  int      `json:"files"`
	Failed []string `json:"failed"`
}

// Card is what the page to print says about this machine.
type Card struct {
	System     string `json:"system"`
	Model      string `json:"model"`
	UEFI       bool   `json:"uefi"`
	Hidden     bool   `json:"hidden"`      // the boot menu shows only when a key is held
	Seconds    int    `json:"seconds"`     // that the menu waits
	RootLocked bool   `json:"root_locked"` // recovery mode asks for root's password, and there is none
	Beside     string `json:"beside"`      // the program's second copy
}

const (
	cardFile      = "full-card.json"
	settingsFile  = "full.json"
	pointsDir     = "fulls"
	workFile      = "full-work.json"
	restoringFile = "full-restoring.json"
	restoredFile  = "full-restored.json"
	lockFile      = "full-lock"
	treeDir       = "tree"
	sumsFile      = "sums.gz"
	partSuffix    = ".part"
	rescueName    = "hearth-rescue"
)

var idRe = lazyre.New(`^\d{8}T\d{6}Z-[0-9a-f]{6}$`)

// ErrNoPoint is the answer for an ID nothing goes by.
var ErrNoPoint = errors.New("there is no such full restore point")

// Store is root's folder with what is known of full points. What they hold is
// elsewhere, with a second copy of this beside it.
type Store struct {
	Dir  string
	Now  func() time.Time
	Snap string // snapper's folder, /.snapshots
}

// Open is the store in dir on the real system.
func Open(dir string) *Store { return &Store{Dir: dir, Now: time.Now, Snap: "/.snapshots"} }

// lock is held by whoever works. Someone who only looks whether work is going
// on holds it for a moment, which is waited for.
func (s *Store) lock() (func(), error) {
	for range 20 {
		free, err := s.hold(unix.LOCK_EX)
		if !errors.Is(err, points.ErrBusy) {
			return free, err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, points.ErrBusy
}

func (s *Store) hold(how int) (func(), error) {
	if err := os.MkdirAll(filepath.Join(s.Dir, pointsDir), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, lockFile), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- the store's own
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), how|unix.LOCK_NB); err != nil { // #nosec G115 -- a descriptor
		_ = f.Close()
		return nil, points.ErrBusy
	}
	return func() { _ = f.Close() }, nil
}

// Put and Get keep small answers between the broker and its units.
func (s *Store) Put(name string, v any) error { return putJSON(filepath.Join(s.Dir, name), v) }

// Get reads one.
func (s *Store) Get(name string, v any) error { return getJSON(filepath.Join(s.Dir, name), v) }

// Drop takes one away.
func (s *Store) Drop(name string) error {
	if err := os.Remove(filepath.Join(s.Dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func putJSON(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := name + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- the store's own
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

func getJSON(name string, v any) error {
	fi, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 8<<20 {
		return errors.New("not a file of Hearth's")
	}
	b, err := os.ReadFile(name) // #nosec G304 -- the store's own
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Settings returns the choices, off when none were made.
func (s *Store) Settings() Settings {
	c := Settings{Keep: DefaultKeep}
	if err := s.Get(settingsFile, &c); err != nil {
		return Settings{Keep: DefaultKeep}
	}
	c.Keep = min(max(c.Keep, MinKeep), MaxKeep)
	return c
}

func (s *Store) save(p *Point) error {
	if !idRe.MatchString(p.ID) {
		return ErrNoPoint
	}
	return s.Put(filepath.Join(pointsDir, p.ID+".json"), p)
}

// List returns every full point, the newest first, with those snapper made by
// itself.
func (s *Store) List() ([]Point, error) {
	names, err := os.ReadDir(filepath.Join(s.Dir, pointsDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	out := []Point{}
	for _, n := range names {
		id, ok := strings.CutSuffix(n.Name(), ".json")
		var p Point
		if ok && idRe.MatchString(id) && s.Get(filepath.Join(pointsDir, n.Name()), &p) == nil && p.ID == id {
			out = append(out, p)
		}
	}
	snaps := s.snapper()
	where := s.Settings()
	for i := range snaps {
		if where.Provider == BySnapper {
			snaps[i].Place = where.Where
		}
	}
	for _, a := range snaps {
		if !slices.ContainsFunc(out, func(p Point) bool { return p.Provider == BySnapper && p.Number == a.Number }) {
			out = append(out, a)
		}
	}
	// A snapshot that snapper has deleted is no point any more.
	out = slices.DeleteFunc(out, func(p Point) bool {
		return p.Provider == BySnapper && p.Number > 0 && !slices.ContainsFunc(snaps, func(a Point) bool { return a.Number == p.Number })
	})
	slices.SortFunc(out, func(a, b Point) int { return cmp.Or(cmp.Compare(b.Time, a.Time), cmp.Compare(b.ID, a.ID)) })
	for i := range out {
		if out[i].After != nil && out[i].After.Health.OK {
			out[i].Kept = true
			break
		}
	}
	return out, nil
}

// Point finds one.
func (s *Store) Point(id string) (*Point, error) {
	list, err := s.List()
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		if p.ID == id {
			return &p, nil
		}
	}
	return nil, ErrNoPoint
}

type snapInfo struct {
	Type    string `xml:"type"`
	Num     int    `xml:"num"`
	Date    string `xml:"date"` // UTC
	Note    string `xml:"description"`
	Cleanup string `xml:"cleanup"`
}

// snapper reads what snapper keeps beside its snapshots.
func (s *Store) snapper() []Point {
	names, err := os.ReadDir(s.Snap)
	if err != nil {
		return nil
	}
	out := []Point{}
	for _, n := range names {
		num, err := strconv.Atoi(n.Name())
		if err != nil || num <= 0 {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.Snap, n.Name(), "info.xml")) // #nosec G304 -- numbers in snapper's folder
		var v snapInfo
		if err != nil || len(b) > 64<<10 || xml.Unmarshal(b, &v) != nil || v.Num != num || v.Type == "post" || v.Cleanup == "timeline" {
			continue
		}
		at, err := time.Parse("2006-01-02 15:04:05", v.Date)
		if err != nil {
			continue
		}
		trigger := points.ByHand
		if v.Type == "pre" {
			trigger = points.ByHook
		}
		note := strings.Map(func(r rune) rune {
			if r < ' ' || r == 0x7f {
				return ' '
			}
			return r
		}, v.Note)
		out = append(out, Point{ID: fmt.Sprintf("%s-%06x", at.UTC().Format("20060102T150405Z"), num&0xffffff), Time: at.UnixMilli(), Trigger: trigger, Provider: BySnapper,
			Number: num, Adopted: true, Note: note[:min(len(note), 200)], Parts: []Part{}, Skip: []string{}})
	}
	slices.SortFunc(out, func(a, b Point) int { return cmp.Compare(b.Number, a.Number) })
	return out[:min(len(out), maxAdopted)]
}

// Pin keeps a point for good, one at a time.
func (s *Store) Pin(id string, on bool) error {
	free, err := s.lock()
	if err != nil {
		return err
	}
	defer free()
	list, err := s.List()
	if err != nil {
		return err
	}
	found := false
	for i := range list {
		p := &list[i]
		want := p.Pinned
		if p.ID == id {
			found, want = true, on
		} else if on {
			want = false
		}
		if want != p.Pinned {
			p.Pinned = want
			if err := s.save(p); err != nil {
				return err
			}
		}
	}
	if !found {
		return ErrNoPoint
	}
	return nil
}

// Learn takes over how the system was after the update of the light point
// that was made together with a full one.
func (s *Store) Learn(light []points.Point) {
	list, err := s.List()
	if err != nil {
		return
	}
	for i := range list {
		p := &list[i]
		if p.After != nil || p.Light == "" {
			continue
		}
		for _, l := range light {
			if l.ID == p.Light && l.After != nil {
				p.After = l.After
				_ = s.save(p)
			}
		}
	}
}

// Work, Restoring and Restored return nil when there is none.
func (s *Store) Work() *Work {
	var w Work
	if s.Get(workFile, &w) != nil {
		return nil
	}
	if done, err := s.hold(unix.LOCK_SH); err == nil { // nobody works: a cut left it behind
		done()
		return nil
	}
	return &w
}

// Restoring is a restore that was begun and is not finished.
func (s *Store) Restoring() *Restoring {
	var r Restoring
	if s.Get(restoringFile, &r) != nil || !idRe.MatchString(r.Point) {
		return nil
	}
	return &r
}

// Restored is the last one that was finished.
func (s *Store) Restored() *Restored {
	var r Restored
	if s.Get(restoredFile, &r) != nil {
		return nil
	}
	return &r
}

func bootID() string {
	b, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b))
}

// NeedsRestart reports whether the running system is still the one from
// before the last restore.
func (r *Restored) NeedsRestart() bool { return r != nil && r.Boot != "" && r.Boot == bootID() }
