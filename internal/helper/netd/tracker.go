package netd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/fsnotify/fsnotify"
)

// Scope is one cgroup Hissa counts on its own.
type Scope struct {
	// Rel is the path relative to the cgroup2 root.
	Rel string
	// ID is the cgroup id (the directory's inode on cgroup2), what
	// "socket cgroupv2" compares.
	ID uint64
	// Level is the depth below the root (root is 0), nft's "level".
	Level int
	App   App
}

// ScopeEvent is a scope that appeared (Gone false) or went away.
type ScopeEvent struct {
	Scope Scope
	Gone  bool
}

// CgroupRoot finds the cgroup2 mount: /sys/fs/cgroup on a unified system,
// /sys/fs/cgroup/unified on a hybrid one. mountinfo is read from
// /proc/self, which the unit's ProcSubset=pid still shows.
func CgroupRoot() (string, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	var found []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// id parent maj:min root mountpoint opts ... - fstype source sopts
		fields := strings.Fields(sc.Text())
		for i, x := range fields {
			if x == "-" && i+1 < len(fields) && fields[i+1] == "cgroup2" && len(fields) > 4 {
				found = append(found, fields[4])
			}
		}
	}
	for _, want := range []string{"/sys/fs/cgroup", "/sys/fs/cgroup/unified"} {
		for _, m := range found {
			if m == want {
				return m, nil
			}
		}
	}
	if len(found) > 0 {
		return found[0], nil
	}
	return "", errors.New("no cgroup2 mount")
}

// Tracker follows the cgroups under a cgroup2 root with inotify, so it
// learns of each scope the moment systemd creates it and polls nothing.
// It covers the system manager's units and every user manager's app
// scopes alike, which systemd's D-Bus UnitNew on the system bus does not
// (user scopes belong to the user managers). It runs only while the
// network is metered.
type Tracker struct {
	Root string

	mu     sync.Mutex
	w      *fsnotify.Watcher
	scopes map[string]Scope // by Rel
	ch     chan ScopeEvent
	done   chan struct{}
}

// MaxScopes bounds how many cgroups are counted on their own; the rest
// fall to the Unknown bucket (a runaway would otherwise grow the ruleset
// without end).
const MaxScopes = 2048

// Start walks the tree, watches every cgroup directory and returns the
// scopes found. Changes arrive on Events until ctx ends or Stop.
func (t *Tracker) Start(ctx context.Context) ([]Scope, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	t.w = w
	t.scopes = map[string]Scope{}
	t.ch = make(chan ScopeEvent, 256)
	t.done = make(chan struct{})
	t.mu.Unlock()
	var found []Scope
	if err := t.walk(t.Root, func(s Scope) { found = append(found, s) }); err != nil {
		_ = w.Close()
		return nil, err
	}
	go t.loop(ctx, w)
	return found, nil
}

// Events delivers scope changes after Start.
func (t *Tracker) Events() <-chan ScopeEvent { return t.ch }

// Stop ends the watch; Events is closed.
func (t *Tracker) Stop() {
	t.mu.Lock()
	w := t.w
	t.w = nil
	t.mu.Unlock()
	if w != nil {
		_ = w.Close()
	}
	if t.done != nil {
		<-t.done
	}
}

// Scopes returns the scopes known now.
func (t *Tracker) Scopes() []Scope {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Scope, 0, len(t.scopes))
	for _, s := range t.scopes {
		out = append(out, s)
	}
	return out
}

func (t *Tracker) loop(ctx context.Context, w *fsnotify.Watcher) {
	defer close(t.done)
	defer close(t.ch)
	for {
		select {
		case <-ctx.Done():
			_ = w.Close()
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			switch {
			case ev.Has(fsnotify.Create):
				// A new cgroup and anything created inside it before the
				// watch was in place.
				_ = t.walk(ev.Name, func(s Scope) { t.send(ctx, ScopeEvent{Scope: s}) })
			case ev.Has(fsnotify.Remove):
				for _, s := range t.forget(ev.Name) {
					t.send(ctx, ScopeEvent{Scope: s, Gone: true})
				}
			}
		case _, ok := <-w.Errors:
			if !ok {
				return
			}
			// An overflow loses events: the daemon resynchronises
			// (Resync) on its next network change; counting continues.
		}
	}
}

func (t *Tracker) send(ctx context.Context, ev ScopeEvent) {
	select {
	case t.ch <- ev:
	case <-ctx.Done():
	}
}

// walk watches dir and every cgroup below it, calling found for each new
// scope. A directory that vanished meanwhile is skipped.
func (t *Tracker) walk(dir string, found func(Scope)) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && path != t.Root {
				return fs.SkipDir
			}
			return err
		}
		if !d.IsDir() {
			return nil
		}
		t.mu.Lock()
		w := t.w
		t.mu.Unlock()
		if w == nil {
			return fs.SkipAll
		}
		if err := w.Add(path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return fs.SkipDir
			}
			return fmt.Errorf("watch %s: %w", path, err)
		}
		rel, err := filepath.Rel(t.Root, path)
		if err != nil || rel == "." {
			return nil
		}
		app, ok := Classify(rel)
		if !ok {
			return nil
		}
		var st syscall.Stat_t
		if err := syscall.Stat(path, &st); err != nil {
			return fs.SkipDir
		}
		s := Scope{Rel: rel, ID: st.Ino, Level: strings.Count(rel, "/") + 1, App: app}
		t.mu.Lock()
		_, known := t.scopes[rel]
		full := len(t.scopes) >= MaxScopes
		if !known && !full {
			t.scopes[rel] = s
		}
		t.mu.Unlock()
		if !known && !full {
			found(s)
		}
		return nil
	})
}

// forget drops a removed cgroup and anything under it.
func (t *Tracker) forget(path string) []Scope {
	rel, err := filepath.Rel(t.Root, path)
	if err != nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var gone []Scope
	for r, s := range t.scopes {
		if r == rel || strings.HasPrefix(r, rel+"/") {
			gone = append(gone, s)
			delete(t.scopes, r)
		}
	}
	return gone
}

// Comms returns the names of a cgroup's processes, oldest first by pid
// order as the kernel lists them (pids are handed out in rising order, so
// the last is normally the youngest). /proc/<pid>/comm is world-readable:
// netd needs no CAP_SYS_PTRACE for it.
func Comms(root, rel string) []string {
	b, err := os.ReadFile(filepath.Join(root, rel, "cgroup.procs")) // #nosec G304 -- a cgroup the tracker found under root
	if err != nil {
		return nil
	}
	var out []string
	for _, pid := range strings.Fields(string(b)) {
		if _, err := strconv.ParseUint(pid, 10, 31); err != nil {
			continue
		}
		c, err := os.ReadFile(filepath.Join("/proc", pid, "comm")) // #nosec G304 G703 -- a numeric pid under /proc
		if err != nil {
			continue
		}
		out = append(out, strings.TrimSpace(string(c)))
		if len(out) >= 64 {
			break
		}
	}
	return out
}
