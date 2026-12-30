package confhist

import (
	"bufio"
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Dpkg is where the package system keeps its records.
type Dpkg struct {
	Status string // /var/lib/dpkg/status
	Info   string // /var/lib/dpkg/info
	Ucf    string // /var/lib/ucf
}

// Conffile is a configuration file as its package shipped it.
type Conffile struct {
	Path    string // below /etc
	Package string
	Version string
	Arch    string
	MD5     string // "" when it is not known
}

const maxStatusLine = 4 << 20

// ReadConffiles reads the conffiles of the installed packages from dpkg's
// status file.
func ReadConffiles(r io.Reader) (map[string]Conffile, error) {
	out := map[string]Conffile{}
	var cur Conffile
	var list []Conffile
	installed, in := false, false
	flush := func() {
		for _, c := range list {
			if c.Package = cur.Package; installed {
				c.Version, c.Arch = cur.Version, cur.Arch
				out[c.Path] = c
			}
		}
		cur, list, installed, in = Conffile{}, nil, false, false
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxStatusLine)
	for sc.Scan() {
		l := sc.Text()
		if l == "" {
			flush()
			continue
		}
		if l[0] == ' ' || l[0] == '\t' {
			if !in {
				continue
			}
			f := strings.Fields(l)
			if len(f) < 2 || slices.Contains(f[2:], "obsolete") || slices.Contains(f[2:], "remove-on-upgrade") {
				continue
			}
			p, ok := strings.CutPrefix(f[0], "/etc/")
			if !ok || p == "" {
				continue
			}
			c := Conffile{Path: p}
			if len(f[1]) == 32 && strings.Trim(f[1], "0123456789abcdef") == "" {
				c.MD5 = f[1]
			}
			list = append(list, c)
			continue
		}
		k, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		in = false
		switch k {
		case "Package":
			cur.Package = v
		case "Version":
			cur.Version = v
		case "Architecture":
			cur.Arch = v
		case "Status":
			installed = strings.HasSuffix(v, " installed")
		case "Conffiles":
			in = true
		}
	}
	flush()
	return out, sc.Err()
}

// conffiles adds what ucf looks after to dpkg's list.
func (d Dpkg) conffiles() (map[string]Conffile, error) {
	f, err := os.Open(d.Status)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	out, err := ReadConffiles(f)
	if err != nil {
		return nil, err
	}
	pkgs := map[string]string{}
	pairs(filepath.Join(d.Ucf, "registry"), func(a, b string) { pkgs[b] = a })
	pairs(filepath.Join(d.Ucf, "hashfile"), func(a, b string) {
		if p, ok := strings.CutPrefix(b, "/etc/"); ok && len(a) == 32 && pkgs[b] != "" {
			if _, own := out[p]; !own {
				out[p] = Conffile{Path: p, Package: pkgs[b], MD5: a}
			}
		}
	})
	return out, nil
}

// pairs reads a file of two words a line.
func pairs(path string, f func(a, b string)) {
	h, err := os.Open(path) // #nosec G304 -- in ucf's own folder
	if err != nil {
		return
	}
	defer func() { _ = h.Close() }()
	sc := bufio.NewScanner(h)
	for sc.Scan() {
		if w := strings.Fields(sc.Text()); len(w) == 2 {
			f(w[0], w[1])
		}
	}
}

// States of a file that differs from its package.
const (
	MineChanged = "changed" // a conffile that is not as shipped
	MineDeleted = "deleted" // a conffile that is gone
	MineOwn     = "own"     // no package owns it
	MineUnread  = "unread"  // a conffile whose content is not kept
)

// MineRow is one of the user's own changes to the system.
type MineRow struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	State   string `json:"state"`
	Type    string `json:"type"`
	Package string `json:"package,omitempty"`
	Mtime   int64  `json:"mtime,omitempty"` // Unix ms
	Made    bool   `json:"made,omitempty"`
}

// MineList is every difference from what the packages shipped.
type MineList struct {
	Snapshot string    `json:"snapshot"`
	Rows     []MineRow `json:"rows"`
	More     bool      `json:"more,omitempty"`
}

const maxMine = 5000

// Mine compares the newest snapshot with the packages' records.
func (s *Store) Mine(d Dpkg) (*MineList, error) {
	id, now, err := s.latest()
	if err != nil {
		return nil, err
	}
	conf, err := d.conffiles()
	if err != nil {
		return nil, errors.New("dpkg's records could not be read")
	}
	own := Owners(d.Info, nil)
	out := &MineList{Snapshot: id, Rows: []MineRow{}}
	add := func(r MineRow) {
		r.ID, r.Made = entryID(r.Path), Made(r.Path)
		out.Rows = append(out.Rows, r)
	}
	for p, c := range conf {
		e := now[entryID(p)]
		switch {
		case e == nil:
			add(MineRow{Path: p, State: MineDeleted, Type: TypeFile, Package: c.Package})
		case e.Type != TypeFile:
			add(MineRow{Path: p, State: MineChanged, Type: e.Type, Package: c.Package, Mtime: e.Mtime / 1e6})
		case c.MD5 == "":
		case e.MD5 == "":
			add(MineRow{Path: p, State: MineUnread, Type: e.Type, Package: c.Package, Mtime: e.Mtime / 1e6})
		case e.MD5 != c.MD5:
			add(MineRow{Path: p, State: MineChanged, Type: e.Type, Package: c.Package, Mtime: e.Mtime / 1e6})
		}
	}
	for _, e := range now {
		if _, ok := conf[e.Path]; ok || e.Type == TypeDir || own[e.Path] != "" || waitingFor(e.Path) != "" {
			continue
		}
		add(MineRow{Path: e.Path, State: MineOwn, Type: e.Type, Mtime: e.Mtime / 1e6})
	}
	slices.SortFunc(out.Rows, func(a, b MineRow) int { return cmp.Compare(a.Path, b.Path) })
	if len(out.Rows) > maxMine {
		out.Rows, out.More = out.Rows[:maxMine], true
	}
	return out, nil
}

func (s *Store) latest() (string, map[string]*Entry, error) {
	ids, err := s.IDs()
	if err != nil {
		return "", nil, err
	}
	if len(ids) == 0 {
		return "", nil, ErrNone
	}
	id := ids[len(ids)-1]
	e, err := s.Entries(id)
	return id, e, err
}

// Which side a waiting file holds.
const (
	HoldsPackage = "package" // the package's new version waits, the user's is in place
	HoldsMine    = "mine"    // the user's version waits, the package's is in place
)

// waitingFor says which file a waiting one belongs to, "" for any other.
func waitingFor(p string) string {
	for _, x := range []string{".dpkg-dist", ".dpkg-new", ".dpkg-old", ".ucf-dist", ".ucf-new", ".ucf-old"} {
		if t, ok := strings.CutSuffix(p, x); ok && filepath.Base(t) != "" && !strings.HasSuffix(t, "/") {
			return t
		}
	}
	return ""
}

func holds(p string) string {
	if strings.HasSuffix(p, "-old") {
		return HoldsMine
	}
	return HoldsPackage
}

// Merge is a file that an update left for the user to decide about.
type Merge struct {
	ID      string  `json:"id"` // of the waiting file
	Path    string  `json:"path"`
	Target  string  `json:"target"`
	Holds   string  `json:"holds"`
	Mtime   int64   `json:"mtime"`
	Gone    bool    `json:"gone,omitempty"` // the file it belongs to is not there
	Package string  `json:"package,omitempty"`
	Detail  *Detail `json:"detail,omitempty"` // from the user's to the package's
}

const maxMerges = 200

// Merges lists the waiting files. With an entry, only that one, compared.
func (s *Store) Merges(d Dpkg, entry string) ([]Merge, error) {
	_, now, err := s.latest()
	if err != nil {
		return nil, err
	}
	out := []Merge{}
	want := map[string]bool{}
	for _, e := range now {
		t := waitingFor(e.Path)
		if t == "" || e.Type != TypeFile || (entry != "" && e.ID != entry) {
			continue
		}
		m := Merge{ID: e.ID, Path: e.Path, Target: t, Holds: holds(e.Path), Mtime: e.Mtime / 1e6}
		target := now[entryID(t)]
		m.Gone = target == nil
		want[t] = true
		if entry != "" {
			a, b := target, e
			if m.Holds == HoldsMine {
				a, b = e, target
			}
			if m.Detail, err = s.detail(a, b); err != nil {
				return nil, err
			}
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Merge) int { return cmp.Compare(a.Path, b.Path) })
	out = out[:min(len(out), maxMerges)]
	if len(out) > 0 {
		conf, _ := d.conffiles()
		own := Owners(d.Info, want)
		for i := range out {
			out[i].Package = cmp.Or(conf[out[i].Target].Package, own[out[i].Target])
		}
	}
	if entry != "" && len(out) == 0 {
		return nil, ErrNone
	}
	return out, nil
}

// Shipped is what the package's own version of a file is compared with.
type Shipped struct {
	Path    string   `json:"path"`
	Package string   `json:"package"`
	Version string   `json:"version"`
	Arch    string   `json:"arch"`
	Lines   []string `json:"lines"` // masked
	Masked  []int    `json:"masked,omitempty"`
}

// Shipped gives the current text of a conffile, masked, and the package to
// get the original from.
func (s *Store) Shipped(d Dpkg, entry string) (*Shipped, error) {
	_, now, err := s.latest()
	if err != nil {
		return nil, err
	}
	e := now[entry]
	if e == nil || e.Type != TypeFile {
		return nil, ErrNone
	}
	conf, err := d.conffiles()
	if err != nil {
		return nil, errors.New("dpkg's records could not be read")
	}
	c, ok := conf[e.Path]
	if !ok || c.Version == "" {
		return nil, errors.New("no package ships this file")
	}
	if e.SHA == "" {
		return nil, errors.New("the content of this file is not kept")
	}
	b, err := s.Content(e.SHA)
	if err != nil {
		return nil, err
	}
	out := &Shipped{Path: e.Path, Package: c.Package, Version: c.Version, Arch: c.Arch}
	out.Lines, out.Masked = MaskText(e.Path, b)
	return out, nil
}

// MaskText masks a whole file and tells which lines it touched, from 1.
func MaskText(path string, b []byte) (lines []string, masked []int) {
	lines = []string{}
	for i, l := range splitLines(b) {
		if i >= maxText {
			break
		}
		t, m := maskLine(path, l)
		if m {
			masked = append(masked, i+1)
		}
		lines = append(lines, t)
	}
	return lines, masked
}
