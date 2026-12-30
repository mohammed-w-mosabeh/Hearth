// Package scan measures a folder tree for Fusha (docs/specs/fusha.md F3,
// SECURITY S16m). It only reads names and sizes: no file is opened, no link
// is followed, and no other file system is entered. Sizes are allocated
// blocks, and a file with several names counts once, as du counts it.
//
// It keeps a node for each folder and each large file, not for each file, so
// a million files take little memory.
package scan

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// Limits.
const (
	// MinNode is the smallest file, and the smallest folder in a finished
	// snapshot, that gets a node of its own.
	MinNode = 1_000_000
	// maxNodes bounds the folders held while scanning; what lies deeper is
	// counted in the last folder that has a node.
	maxNodes = 2_000_000
)

// Options say what to scan.
type Options struct {
	Root    string
	Exclude []string // folders left out, absolute
	// Mounts are the mount points: never entered nor asked for their size,
	// since a dead network mount would hang.
	Mounts []string
	Kinds  map[string]Kind // folders known by path
	// Watch lists folders to measure as a unit (tool caches), absolute.
	Watch []string
	// Collapse lists folders measured as one: nothing below them is named.
	Collapse []string
	// Depth, if set, names folders this far below the root only, and no
	// file at all.
	Depth int
	// Home is where a marker file at the top makes no project.
	Home    string
	Workers int // default: the CPUs, 2 to 8
	// Progress is called about 4 times a second.
	Progress func(Totals)
}

// Totals count what was seen.
type Totals struct {
	Files  int64 `json:"files"`
	Dirs   int64 `json:"dirs"`
	Bytes  int64 `json:"bytes"`
	Errors int64 `json:"errors"` // folders that could not be read
}

// Node is a folder or a large file.
type Node struct {
	Name   string
	Parent int32 // -1 for the root; always before its children
	Kind   Kind
	Bytes  int64 // with everything below
	Files  int64
	// Newest is when the newest file below changed (Unix seconds), leaving
	// out build output and Git's own files.
	Newest int64
	keep   bool
}

// Unit is a folder measured as one: an artifact or a watched cache.
type Unit struct {
	Node    int32
	Project int32  // index in Projects, or -1
	Rule    string // an artifact's rule ID; "" for a watched folder
	Bytes   int64  // each file once, also where another name was counted first
	// Shared is the part with another name outside the unit: deleting the
	// unit does not free it.
	Shared int64
}

// ProjectAt is a project's folder.
type ProjectAt struct {
	Node  int32
	Types []string
	Git   bool
}

// Snapshot is a finished scan.
type Snapshot struct {
	Root     string
	Dev      uint64
	Totals   Totals
	Nodes    []Node
	Projects []ProjectAt
	Units    []Unit
	// Kinds sums the bytes by kind, for the growth history.
	Kinds [numKinds]int64
}

type inode struct{ dev, ino uint64 }

type links struct {
	seen, want uint64
	bytes      int64
}

// unit collects the hard links of a Unit while it is walked.
type unit struct {
	Unit
	outer *unit             // the unit around it
	multi map[uint64]*links // by inode
}

// link counts one name of a file that has several.
func (u *unit) link(st unix.Stat_t) {
	l := u.multi[st.Ino]
	if l == nil {
		if u.multi == nil {
			u.multi = map[uint64]*links{}
		}
		l = &links{want: uint64(st.Nlink), bytes: st.Blocks * 512} //nolint:unconvert // 32 bits on some machines
		u.multi[st.Ino] = l
		u.Bytes += l.bytes
	}
	l.seen++
}

type task struct {
	path    string
	node    int32
	kind    Kind
	project int32
	unit    *unit
	hidden  bool // below a dot folder of the home
	depth   int
	flat    bool // counted in node, nothing below is named
}

type walker struct {
	opt     Options
	exclude map[string]bool
	mounts  map[string]bool
	watch   map[string]bool
	shut    map[string]bool

	mu    sync.Mutex
	cond  *sync.Cond
	queue []task
	busy  int
	stop  bool

	snap  Snapshot
	seen  map[inode]struct{}
	units []*unit

	files, dirs, bytes, errs atomic.Int64
}

// Run scans until done or ctx ends.
func Run(ctx context.Context, opt Options) (*Snapshot, error) {
	if !filepath.IsAbs(opt.Root) || filepath.Clean(opt.Root) != opt.Root {
		return nil, errors.New("scan: the root must be a clean absolute path")
	}
	var st unix.Stat_t
	if err := unix.Lstat(opt.Root, &st); err != nil {
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return nil, errors.New("scan: the root is not a folder")
	}
	if opt.Workers <= 0 {
		opt.Workers = min(max(runtime.NumCPU(), 2), 8)
	}
	w := &walker{opt: opt, exclude: set(opt.Exclude), mounts: set(opt.Mounts), watch: set(opt.Watch), shut: set(opt.Collapse), seen: map[inode]struct{}{}}
	w.cond = sync.NewCond(&w.mu)
	w.snap = Snapshot{Root: opt.Root, Dev: st.Dev}
	kind := opt.Kinds[opt.Root]
	w.snap.Nodes = []Node{{Name: opt.Root, Parent: -1, Kind: kind, Bytes: st.Blocks * 512, keep: true}}
	w.dirs.Store(1)
	w.bytes.Store(st.Blocks * 512)
	w.queue = []task{{path: opt.Root, kind: kind, project: -1}}

	done := make(chan struct{})
	var side sync.WaitGroup
	side.Go(func() {
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				w.mu.Lock()
				w.stop = true
				w.cond.Broadcast()
				w.mu.Unlock()
				return
			case <-done:
				return
			case <-tick.C:
				if opt.Progress != nil {
					opt.Progress(w.totals())
				}
			}
		}
	})
	var workers sync.WaitGroup
	for range opt.Workers {
		workers.Go(w.work)
	}
	workers.Wait()
	close(done)
	side.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w.finish()
	return &w.snap, nil
}

func set(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, p := range list {
		m[filepath.Clean(p)] = true
	}
	return m
}

func (w *walker) totals() Totals {
	return Totals{Files: w.files.Load(), Dirs: w.dirs.Load(), Bytes: w.bytes.Load(), Errors: w.errs.Load()}
}

func (w *walker) work() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for {
		for len(w.queue) == 0 && w.busy > 0 && !w.stop {
			w.cond.Wait()
		}
		if w.stop || len(w.queue) == 0 {
			w.cond.Broadcast()
			return
		}
		t := w.queue[len(w.queue)-1] // the last one: the queue stays short
		w.queue = w.queue[:len(w.queue)-1]
		w.busy++
		w.mu.Unlock()
		w.folder(t)
		w.mu.Lock()
		w.busy--
		w.cond.Broadcast()
	}
}

type entry struct {
	name string
	st   unix.Stat_t
	rule *Rule
}

// folder reads one folder and queues the ones in it.
func (w *walker) folder(t task) {
	fd, err := unix.Open(t.path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		w.errs.Add(1)
		return
	}
	f := os.NewFile(uintptr(fd), t.path) // #nosec G115 -- a file descriptor
	defer func() { _ = f.Close() }()
	// What was a folder of this file system may be another one by now.
	var self unix.Stat_t
	if err := unix.Fstat(fd, &self); err != nil || self.Dev != w.snap.Dev {
		w.errs.Add(1)
		return
	}

	var (
		dirs, large []entry
		names       []string // only where a project may be
		own         Node     // the small files
		single      int64    // bytes of the files with one name
		multi       []unix.Stat_t
	)
	open := !t.kind.closed() && !t.hidden && !t.flat
	for {
		batch, err := f.Readdirnames(1024)
		for _, name := range batch {
			full := filepath.Join(t.path, name)
			if w.exclude[full] {
				continue
			}
			if w.mounts[full] {
				dirs = append(dirs, entry{name: name})
				continue
			}
			var st unix.Stat_t
			if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
				continue // gone since it was listed
			}
			if open {
				names = append(names, name)
			}
			if st.Mode&unix.S_IFMT == unix.S_IFDIR {
				dirs = append(dirs, entry{name: name, st: st})
				continue
			}
			w.files.Add(1)
			size := st.Blocks * 512
			if st.Nlink > 1 {
				multi = append(multi, st)
				if !w.first(st) {
					size = 0
				}
			} else {
				single += size
			}
			w.bytes.Add(size)
			if size >= MinNode {
				large = append(large, entry{name: name, st: st})
				continue
			}
			own.Bytes += size
			own.Files++
			if st.Mode&unix.S_IFMT == unix.S_IFREG {
				own.Newest = max(own.Newest, st.Mtim.Sec)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				w.errs.Add(1)
			}
			break
		}
	}

	atHome := t.path == w.opt.Home || t.path == w.opt.Root && w.opt.Home == ""
	var types []string
	if open && !atHome {
		types = projectTypes(names)
	}
	for i := range dirs {
		if open && !atHome {
			d := &dirs[i]
			d.rule = artifact(types, d.name, func(rel string) bool {
				var st unix.Stat_t
				return unix.Fstatat(fd, d.name+"/"+rel, &st, unix.AT_SYMLINK_NOFOLLOW) == nil
			})
		}
	}
	w.add(t, atHome, types, slices.Contains(names, ".git"), own, single, multi, large, dirs)
}

// first says whether a file with several names is seen for the first time.
func (w *walker) first(st unix.Stat_t) bool {
	k := inode{st.Dev, st.Ino}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.seen[k]; ok {
		return false
	}
	w.seen[k] = struct{}{}
	return true
}

// add records a folder that was read.
func (w *walker) add(t task, atHome bool, types []string, git bool, own Node, single int64, multi []unix.Stat_t, large, dirs []entry) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := &w.snap
	n := &s.Nodes[t.node]
	n.Bytes += own.Bytes
	n.Files += own.Files
	n.Newest = max(n.Newest, own.Newest)
	s.Kinds[t.kind] += own.Bytes

	// A folder in a project is a part of it, unless it is a repository of
	// its own.
	if (len(types) > 0 || git) && !atHome && (t.project < 0 || git) {
		if len(types) == 0 {
			types = []string{"git"}
		}
		if n.Kind == Folder {
			n.Kind = Project
		}
		n.keep = true
		t.project = int32(len(s.Projects)) // #nosec G115 -- bounded by maxNodes
		s.Projects = append(s.Projects, ProjectAt{Node: t.node, Types: types, Git: git})
	}
	for u := t.unit; u != nil; u = u.outer {
		u.Bytes += single
		for _, st := range multi {
			u.link(st)
		}
	}
	for _, e := range large {
		k := fileKind(t.kind, e.name)
		size := e.st.Blocks * 512
		s.Kinds[k] += size
		if len(s.Nodes) >= maxNodes || w.opt.Depth > 0 || t.flat {
			n := &s.Nodes[t.node]
			n.Bytes += size
			n.Files++
			continue
		}
		s.Nodes = append(s.Nodes, Node{Name: e.name, Parent: t.node, Kind: k, Bytes: size, Files: 1, Newest: e.st.Mtim.Sec, keep: true})
	}
	for _, e := range dirs {
		w.child(t, atHome, e)
	}
	w.cond.Broadcast()
}

func (w *walker) child(t task, atHome bool, e entry) {
	s := &w.snap
	full := filepath.Join(t.path, e.name)
	if e.st.Dev != s.Dev { // a mount point, or a file system of its own
		if len(s.Nodes) < maxNodes && !t.flat {
			s.Nodes = append(s.Nodes, Node{Name: e.name, Parent: t.node, Kind: Mount, keep: true})
		}
		return
	}
	next := task{path: full, node: t.node, kind: t.kind, project: t.project, unit: t.unit, hidden: t.hidden || atHome && strings.HasPrefix(e.name, "."),
		depth: t.depth + 1, flat: t.flat || w.shut[full] || w.opt.Depth > 0 && t.depth+1 >= w.opt.Depth}
	watched := w.watch[full]
	known, isKnown := w.opt.Kinds[full]
	switch {
	case isKnown:
		next.kind = known
	case e.rule != nil:
		next.kind = Artifact
	case watched:
		next.kind = Cache
	case e.name == ".git" && !t.kind.closed():
		next.kind = Git
	case !t.kind.inherits():
		next.kind = Folder
	}
	size := e.st.Blocks * 512
	w.dirs.Add(1)
	w.bytes.Add(size)
	s.Kinds[next.kind] += size
	if len(s.Nodes) < maxNodes && !t.flat {
		next.node = int32(len(s.Nodes)) // #nosec G115 -- bounded by maxNodes
		s.Nodes = append(s.Nodes, Node{Name: e.name, Parent: t.node, Kind: next.kind, Bytes: size, keep: e.rule != nil || watched})
		if e.rule != nil || watched {
			next.unit = &unit{Unit: Unit{Node: next.node, Project: -1}, outer: t.unit}
			if e.rule != nil {
				next.unit.Rule, next.unit.Project = e.rule.ID, t.project
			}
			w.units = append(w.units, next.unit)
		}
	} else {
		s.Nodes[t.node].Bytes += size
	}
	for u := next.unit; u != nil; u = u.outer {
		u.Bytes += size
	}
	w.queue = append(w.queue, next)
}

// finish adds the sizes up the tree and drops the small folders.
func (w *walker) finish() {
	s := &w.snap
	s.Totals = w.totals()
	for _, u := range w.units {
		for _, l := range u.multi {
			if l.seen < l.want {
				u.Shared += l.bytes
			}
		}
		if u.Rule != "" && u.Bytes < MinNode {
			s.Nodes[u.Node].keep = false
		}
	}
	for i := len(s.Nodes) - 1; i > 0; i-- {
		n := &s.Nodes[i]
		p := &s.Nodes[n.Parent]
		p.Bytes += n.Bytes
		p.Files += n.Files
		if n.Kind != Artifact && n.Kind != Git {
			p.Newest = max(p.Newest, n.Newest)
		}
		n.keep = n.keep || n.Bytes >= MinNode
		p.keep = p.keep || n.keep
	}
	moved := make([]int32, len(s.Nodes))
	kept := s.Nodes[:0]
	for i, n := range s.Nodes {
		moved[i] = -1
		if !n.keep {
			continue
		}
		if n.Parent >= 0 {
			n.Parent = moved[n.Parent]
		}
		moved[i] = int32(len(kept)) // #nosec G115 -- bounded by maxNodes
		kept = append(kept, n)
	}
	s.Nodes = slices.Clip(kept)
	for i := range s.Projects {
		s.Projects[i].Node = moved[s.Projects[i].Node]
	}
	for _, u := range w.units {
		if u.Node = moved[u.Node]; u.Node >= 0 && (u.Rule == "" || u.Bytes >= MinNode) {
			s.Units = append(s.Units, u.Unit)
		}
	}
	slices.SortFunc(s.Units, func(a, b Unit) int { return cmp.Compare(a.Node, b.Node) })
}

// Path is the node's full path.
func (s *Snapshot) Path(i int32) string {
	var parts []string
	for ; i > 0; i = s.Nodes[i].Parent {
		parts = append(parts, s.Nodes[i].Name)
	}
	parts = append(parts, s.Root)
	slices.Reverse(parts)
	return filepath.Join(parts...)
}
