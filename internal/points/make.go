package points

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/dpkgdb"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/secret"
	"github.com/mohammed-w-mosabeh/hearth/internal/updwhy"
)

// The answers to "what if something must be fetched for this point?"
const (
	Ask = "ask" // then nothing is made, and the answer says how much it is
	Yes = "yes"
	No  = "no" // pack the installed files instead
)

// Request is what the broker leaves for the unit that makes a point.
type Request struct {
	Trigger  string   `json:"trigger"`
	Packages []string `json:"packages"` // name:arch of what is about to change
	Download string   `json:"download"`
}

// Need is what would have to be fetched.
type Need struct {
	Packages int   `json:"packages"`
	Bytes    int64 `json:"bytes"`
}

// Result is what the unit answers.
type Result struct {
	ID    string `json:"id,omitempty"`
	Need  *Need  `json:"need,omitempty"`
	Saved int    `json:"saved"`
	Not   int    `json:"not"`
	Error string `json:"error,omitempty"` // busy, space or failed
}

// Runner runs one of safeexec's commands.
type Runner func(ctx context.Context, name string, args ...string) (safeexec.Result, error)

// Maker makes points.
type Maker struct {
	Store *Store
	Root  string // "" for the real system
	Run   Runner
	State func(ctx context.Context) State
	// Snapshot is the newest one of the config history, taken just before.
	Snapshot func() string
	Fetch    string // default safeexec.PointsFetch
	Spare    string // a point that must stay whatever its age
}

const (
	// snapshotLists is about what the lists of one day of the archive weigh.
	snapshotLists = 45 << 20
	maxDays       = 3 // of the archive that are asked
)

// installed reads dpkg's list and which packages came only as dependencies.
func installed(root string) ([]Package, map[string]int64, error) {
	f, err := os.Open(filepath.Join(root, "/var/lib/dpkg/status")) // #nosec G304 -- dpkg's own list
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	list, err := dpkgdb.ParseStatus(f)
	if err != nil {
		return nil, nil, err
	}
	auto := map[string]bool{}
	if b, err := os.ReadFile(filepath.Join(root, "/var/lib/apt/extended_states")); err == nil { // #nosec G304 -- apt's own
		for st := range strings.SplitSeq(string(b), "\n\n") {
			v := map[string]string{}
			for l := range strings.SplitSeq(st, "\n") {
				k, val, _ := strings.Cut(l, ": ")
				v[k] = val
			}
			auto[v["Package"]+":"+v["Architecture"]] = v["Auto-Installed"] == "1"
		}
	}
	native := ""
	for _, p := range list {
		if p.Name == "dpkg" {
			native = p.Arch
		}
	}
	out, size := []Package{}, map[string]int64{}
	for _, p := range list {
		if p.State == "config-files" || safeexec.DebPackageArch(p.ID()) != nil || safeexec.DebVersion(p.Version) != nil || len(out) >= maxPackages {
			continue
		}
		q := Package{Name: p.Name, Arch: p.Arch, Version: p.Version, Source: cmp.Or(p.Source, p.Name), Hold: p.Hold, Auto: auto[p.ID()] || p.Arch == "all" && auto[p.Name+":"+native]}
		out = append(out, q)
		size[q.ID()] = p.InstalledKiB << 10
	}
	return out, size, nil
}

// ListPackages reads the list of installed packages of the system in root.
func ListPackages(root string) ([]Package, error) {
	list, _, err := installed(root)
	return list, err
}

// find returns the installed package a name stands for: "name" or "name:arch".
func find(list []Package, name string) int {
	return slices.IndexFunc(list, func(p Package) bool { return p.ID() == name || p.Name == name })
}

type want struct {
	Package
	change *Change
	size   int64 // when unpacked
}

func (w want) spec() string { return w.ID() + "=" + w.Version }

// Make makes a light point, or says what it would have to fetch for one.
func (m *Maker) Make(ctx context.Context, r Request) (*Result, error) {
	done, err := m.Store.Lock()
	if err != nil {
		return nil, err
	}
	defer done()
	list, sizes, err := installed(m.Root)
	if err != nil {
		return nil, err
	}
	p := &Point{ID: m.Store.newID(), Time: m.Store.Now().UnixMilli(), Level: Light, Trigger: r.Trigger, Count: len(list), Changes: []Change{}}
	for _, n := range r.Packages {
		if i := find(list, n); i >= 0 && !slices.ContainsFunc(p.Changes, func(c Change) bool { return c.ID() == list[i].ID() }) {
			p.Changes = append(p.Changes, Change{Name: list[i].Name, Arch: list[i].Arch, Old: list[i].Version})
		}
	}
	rest := []want{}
	for i := range p.Changes {
		c := &p.Changes[i]
		q := list[find(list, c.ID())]
		rest = append(rest, want{Package: q, change: c, size: sizes[q.ID()]})
	}
	rest = m.earlier(rest)
	rest = m.cached(ctx, rest)
	need := &Need{Packages: len(rest)}
	var here []want  // a source still has it
	var older []want // only the archive may
	if len(rest) > 0 && r.Download != No {
		if here, older, need.Bytes, err = m.offered(ctx, rest); err != nil {
			here, older = nil, rest
		}
		days := m.days(older)
		need.Bytes += int64(len(days)) * snapshotLists
		if r.Download == Ask && need.Bytes > 0 {
			return &Result{Need: need}, nil
		}
		if r.Download == Yes {
			rest = m.fetch(ctx, "", here, older)
			for _, d := range days {
				if len(rest) == 0 {
					break
				}
				if m.lists(ctx, d.at) == nil {
					rest = m.fetch(ctx, d.at, rest, nil)
				}
			}
		}
	}
	m.pack(ctx, rest)
	return m.finish(ctx, p, list)
}

func (m *Maker) finish(ctx context.Context, p *Point, list []Package) (*Result, error) {
	p.State = m.State(ctx)
	if m.Snapshot != nil {
		p.Snapshot = m.Snapshot()
	}
	if err := m.Store.add(p, list); err != nil {
		return nil, err
	}
	res := &Result{ID: p.ID}
	for _, c := range p.Changes {
		if c.File != nil {
			res.Saved++
		} else {
			res.Not++
		}
	}
	if err := writeFile(filepath.Join(m.Store.Dir, openFile), []byte(p.ID)); err != nil {
		return nil, err
	}
	return res, m.Store.prune(m.Store.Settings().Keep, m.Spare)
}

// earlier takes what an earlier point has saved already.
func (m *Maker) earlier(in []want) []want {
	points, err := m.Store.List()
	if err != nil {
		return in
	}
	have := map[string]*File{}
	for _, p := range points {
		for _, c := range p.Changes {
			if c.File != nil {
				have[c.ID()+"="+c.Old] = c.File
			}
		}
	}
	return slices.DeleteFunc(in, func(w want) bool {
		f := have[w.spec()]
		if f == nil || m.Store.verify(f) != nil {
			return false
		}
		w.change.File = &File{SHA: f.SHA, Size: f.Size, From: FromEarlier}
		return true
	})
}

func debName(p Package) string {
	return p.Name + "_" + strings.ReplaceAll(p.Version, ":", "%3a") + "_" + p.Arch + ".deb"
}

// ours reports whether only root can have written the file.
func ours(name string) bool {
	fi, err := os.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o022 != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

// take saves a package file after a look at what it says it is.
func (m *Maker) take(ctx context.Context, w want, name, from string) bool {
	res, err := m.Run(ctx, "points-deb", "-f", name, "Package", "Version", "Architecture")
	if err != nil {
		return false
	}
	for _, l := range []string{"Package: " + w.Name, "Version: " + w.Version, "Architecture: " + w.Arch} {
		if !slices.Contains(strings.Split(string(res.Stdout), "\n"), l) {
			return false
		}
	}
	fi, err := os.Stat(name)
	if err != nil {
		return false
	}
	if !m.Store.room(fi.Size()) {
		w.change.Not = NotSpace
		return false
	}
	f, err := m.Store.keep(name, from)
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			w.change.Not = NotSpace
		}
		return false
	}
	w.change.File, w.change.Not = f, ""
	return true
}

func (m *Maker) cached(ctx context.Context, in []want) []want {
	return slices.DeleteFunc(in, func(w want) bool {
		name := filepath.Join(m.Root, "/var/cache/apt/archives", debName(w.Package))
		return ours(name) && m.take(ctx, w, name, FromCache)
	})
}

// offered parts the packages into those whose version an enabled source still
// has, and the rest, and returns how much the first are to download.
func (m *Maker) offered(ctx context.Context, in []want) (here, older []want, size int64, err error) {
	ask, specs := []string{}, []string{}
	for _, w := range in {
		ask = append(ask, w.ID())
	}
	res, err := m.Run(ctx, "apt-cache-policies", safeexec.AptPolicies(ask)...)
	if err != nil {
		return nil, nil, 0, err
	}
	table, err := updwhy.ParsePolicy(string(res.Stdout))
	if err != nil {
		return nil, nil, 0, err
	}
	for _, w := range in {
		t := table[w.ID()]
		if t == nil {
			t = table[w.Name]
		}
		if t != nil && slices.ContainsFunc(t.Versions, func(v updwhy.Version) bool {
			return v.Version == w.Version && slices.ContainsFunc(v.From, func(o updwhy.Origin) bool { return o.Dist != "" })
		}) {
			here, specs = append(here, w), append(specs, w.spec())
		} else {
			older = append(older, w)
		}
	}
	if len(here) == 0 {
		return here, older, 0, nil
	}
	res, err = m.Run(ctx, "apt-cache-show", safeexec.AptShow(specs)...)
	if err != nil && len(res.Stdout) == 0 {
		return nil, nil, 0, err
	}
	seen := map[string]bool{}
	for st := range strings.SplitSeq(string(res.Stdout), "\n\n") {
		v := map[string]string{}
		for l := range strings.SplitSeq(st, "\n") {
			if k, val, ok := strings.Cut(l, ": "); ok && l[0] != ' ' {
				v[k] = val
			}
		}
		k := v["Package"] + ":" + v["Architecture"] + "=" + v["Version"]
		if n, err := strconv.ParseInt(v["Size"], 10, 64); err == nil && n > 0 && !seen[k] && slices.Contains(specs, k) {
			seen[k] = true
			size += n
		}
	}
	return here, older, size, nil
}

func lastLine(b []byte) string {
	l := strings.Split(strings.TrimSpace(string(b)), "\n")
	last := l[len(l)-1]
	if secret.Line(last) || secret.Value(last) {
		return secret.Mask
	}
	return last
}

type day struct {
	at string // YYYYMMDDTHHMMSSZ
	n  int
}

// days picks times at which the archive had these versions: a version was
// there when it was installed. Few days, those with the most packages.
func (m *Maker) days(in []want) []day {
	k := packer{m.Root}
	by := map[string]*day{}
	for _, w := range in {
		fi, err := os.Stat(cmp.Or(k.info(w.Package, "list"), "/nonexistent"))
		if err != nil {
			continue
		}
		at := fi.ModTime().UTC()
		d := by[at.Format("20060102")]
		if d == nil {
			d = &day{at: at.Format("20060102T150405Z")}
			by[at.Format("20060102")] = d
		}
		d.at, d.n = min(d.at, at.Format("20060102T150405Z")), d.n+1
	}
	out := []day{}
	for _, d := range by {
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b day) int { return cmp.Or(cmp.Compare(b.n, a.n), cmp.Compare(b.at, a.at)) })
	return out[:min(len(out), maxDays)]
}

func (m *Maker) dir() string { return cmp.Or(m.Fetch, safeexec.PointsFetch) }

// prepare makes the folder apt downloads into, for apt's own user.
func (m *Maker) prepare(parts ...string) error {
	uid, gid := -1, -1
	if u, err := user.Lookup("_apt"); err == nil {
		uid, _ = strconv.Atoi(u.Uid)
		gid, _ = strconv.Atoi(u.Gid)
	}
	for _, d := range append([]string{""}, parts...) {
		d = filepath.Join(m.dir(), d)
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
		if os.Geteuid() == 0 && uid >= 0 {
			if err := os.Chown(d, uid, gid); err != nil {
				return err
			}
		}
	}
	return nil
}

// lists fetches the lists of the archive as it was, into the unit's folder.
func (m *Maker) lists(ctx context.Context, at string) error {
	if err := os.RemoveAll(filepath.Join(m.dir(), "lists")); err != nil {
		return err
	}
	if err := m.prepare("lists/partial", "archives/partial"); err != nil {
		return err
	}
	// apt learns from the present release files which archive goes with a
	// source, so they have to be there. It checks their signatures again.
	present, _ := filepath.Glob(filepath.Join(m.Root, "/var/lib/apt/lists/*Release"))
	for _, f := range present {
		b, err := readFile(f)
		if err != nil {
			continue
		}
		if err := os.WriteFile(filepath.Join(m.dir(), "lists", filepath.Base(f)), b, 0o644); err != nil { // #nosec G306 -- as in apt's own folder
			return err
		}
	}
	conf := updwhy.AptConf(m.dir())                                                                     // lists and cache in that folder, no hooks
	if err := os.WriteFile(filepath.Join(m.dir(), safeexec.AptConf), []byte(conf), 0o644); err != nil { // #nosec G306 -- apt's own user reads it; it holds no secret
		return err
	}
	res, err := m.Run(ctx, "points-update", safeexec.PointsUpdate(at)...)
	if err != nil {
		slog.Warn("restore points: the archive could not be read", "day", at, "err", lastLine(res.Stderr))
	}
	return err
}

// fetch downloads through apt, which checks the signatures, and returns what
// is still missing, with more.
func (m *Maker) fetch(ctx context.Context, at string, in, more []want) []want {
	if len(in) == 0 || m.prepare() != nil {
		return append(in, more...)
	}
	from := FromSource
	if at != "" {
		from = FromSnapshot
	}
	ask := func(l []want) {
		specs := []string{}
		for _, w := range l {
			specs = append(specs, w.spec())
		}
		if res, err := m.Run(ctx, "points-download", safeexec.PointsDownload(at, specs)...); err != nil {
			slog.Warn("restore points: a version could not be fetched", "day", at, "err", lastLine(res.Stderr))
		}
	}
	left := func(l []want) []want {
		return slices.DeleteFunc(slices.Clone(l), func(w want) bool {
			name := filepath.Join(m.dir(), debName(w.Package))
			ok := m.take(ctx, w, name, from)
			_ = os.Remove(name)
			return ok
		})
	}
	ask(in)
	rest := left(in)
	// One name apt does not know, and it fetches none: then one by one.
	if len(rest) == len(in) && len(in) > 1 {
		for _, w := range in {
			if ctx.Err() == nil {
				ask([]want{w})
			}
		}
		rest = left(in)
	}
	return append(rest, more...)
}

// pack builds the rest from the installed files, the small ones first.
func (m *Maker) pack(ctx context.Context, in []want) {
	slices.SortStableFunc(in, func(a, b want) int { return cmp.Compare(a.size, b.size) })
	tmp := filepath.Join(m.Store.Dir, debsDir, ".pack")
	defer func() { _ = os.RemoveAll(tmp) }()
	for _, w := range in {
		w.change.Not = NotPacked
		if ctx.Err() != nil {
			w.change.Not = NotTime
			continue
		}
		if !m.Store.room(w.size) {
			w.change.Not = NotSpace
			continue
		}
		if err := errors.Join(os.RemoveAll(tmp), os.Mkdir(tmp, 0o700)); err != nil {
			if errors.Is(err, syscall.ENOSPC) {
				w.change.Not = NotSpace
			}
			continue
		}
		name := filepath.Join(tmp, "p.deb")
		if err := (packer{m.Root}).pack(ctx, w.Package, name); err != nil {
			switch {
			case errors.Is(err, syscall.ENOSPC):
				w.change.Not = NotSpace
			case ctx.Err() != nil:
				w.change.Not = NotTime
			}
			continue
		}
		if f, err := m.Store.keep(name, FromFiles); err == nil {
			w.change.File, w.change.Not = f, ""
		} else if errors.Is(err, syscall.ENOSPC) {
			w.change.Not = NotSpace
		}
	}
}

// RunMake is hearth-point.service: it reads the request and leaves an answer.
func (m *Maker) RunMake(ctx context.Context) error {
	var r Request
	if err := m.Store.get(requestFile, &r); err != nil {
		return err
	}
	res, err := m.Make(ctx, r)
	if err != nil {
		res = &Result{Error: "failed"}
		switch {
		case errors.Is(err, ErrBusy):
			res.Error = "busy"
		case errors.Is(err, syscall.ENOSPC):
			res.Error = "space"
		}
	}
	return errors.Join(err, m.Store.put(resultFile, res))
}

const (
	requestFile = "request.json"
	resultFile  = "result.json"
)

func (r Request) validate() error {
	if !slices.Contains([]string{ByUpdate, ByHand}, r.Trigger) || !slices.Contains([]string{Ask, Yes, No}, r.Download) || len(r.Packages) > 10000 {
		return errors.New("bad request")
	}
	for _, n := range r.Packages {
		if err := safeexec.DebPackageArch(n); err != nil {
			return fmt.Errorf("package: %w", err)
		}
	}
	return nil
}

const hookTime = 15 * time.Second // of the 20 the hook has
