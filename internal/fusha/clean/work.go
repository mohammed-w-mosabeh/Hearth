package clean

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/pathid"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// What a request asks for.
const (
	OpCheck   = "check"   // look, change nothing
	OpRun     = "run"     // hold or delete, in order, up to the first failure
	OpRestore = "restore" // put back at Path
	OpExpire  = "expire"  // delete held items for good
	OpProject = "project" // describe project folders, change nothing
	OpTrash   = "trash"   // measure the trash folders
	OpEmpty   = "empty"   // delete what is old in them
)

// Item is one target.
type Item struct {
	ID
	N    int64  `json:"n"` // the caller's number for it
	Path string `json:"path"`
	// Known: the catalog or a project marker names it exactly.
	Known bool `json:"known,omitempty"`
	// Repos: it may hold repositories, as a package manager's cache does.
	Repos bool `json:"repos,omitempty"`
	// Project is the folder of the project it was built in.
	Project string `json:"project,omitempty"`
	// Programs lock it while one of them runs, whatever they have open.
	Programs []string `json:"programs,omitempty"`
	// Unless names folders that lock it while they hold anything.
	Unless []string `json:"unless,omitempty"`
	Delete bool     `json:"delete,omitempty"` // OpRun: at once, without the hold
	Trash  string   `json:"trash,omitempty"`  // where it is held
}

// Request is what hearthd asks of the worker.
type Request struct {
	Op    string   `json:"op"`
	Home  string   `json:"home"`
	Trash string   `json:"trash"` // the home's
	Own   []string `json:"own"`   // Hearth's folders
	User  []string `json:"user"`  // the XDG user folders
	Items []Item   `json:"items"`

	// OpTrash and OpEmpty: the time, in Unix seconds, what is held in the
	// trash and so left there, and the mounts that may have one too.
	Before int64    `json:"before,omitempty"`
	Except []string `json:"except,omitempty"`
	Tops   []string `json:"tops,omitempty"`
}

// Line is one line of the answer. An item that is moved has two: started,
// which names its place in the trash, and what came of it.
type Line struct {
	N       int64  `json:"n"`
	Started bool   `json:"started,omitempty"`
	Reason  Reason `json:"reason,omitempty"` // "": all is well
	By      string `json:"by,omitempty"`     // the program that has it open
	Detail  string `json:"detail,omitempty"`
	Trash   string `json:"trash,omitempty"`
	Bytes   int64  `json:"bytes,omitempty"`

	Info    *Info    `json:"info,omitempty"`    // OpProject
	Trashed *Trashed `json:"trashed,omitempty"` // OpTrash, OpEmpty
}

// Limits of a request.
const (
	MaxItems   = 500
	MaxRequest = 4 << 20
	maxNames   = 20
)

var requestRe = lazyre.New(`^work-[a-z]{1,10}-[0-9]{1,19}\.json$`)

// Answer is the file the worker writes next to its request.
func Answer(request string) string { return strings.TrimSuffix(request, ".json") + ".out" }

// Decode reads a request strictly.
func Decode(r io.Reader) (Request, error) {
	var q Request
	dec := json.NewDecoder(io.LimitReader(r, MaxRequest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&q); err != nil {
		return q, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return q, errors.New("clean: more than one request")
	}
	return q, q.check()
}

func (q Request) check() error {
	switch q.Op {
	case OpCheck, OpRun, OpRestore, OpExpire, OpProject:
		if q.Before != 0 || len(q.Except)+len(q.Tops) > 0 {
			return errors.New("clean: not a valid request")
		}
	case OpTrash, OpEmpty:
		if q.Before <= 0 || len(q.Items) > 0 {
			return errors.New("clean: not a valid request")
		}
	default:
		return errors.New("clean: unknown request")
	}
	if !CleanPath(q.Home) || q.Home == "/" || !CleanPath(q.Trash) || len(q.Items) > MaxItems {
		return errors.New("clean: not a valid request")
	}
	for _, d := range append(append([]string{}, q.Own...), q.User...) {
		if !CleanPath(d) {
			return errors.New("clean: not a valid folder")
		}
	}
	if slices.ContainsFunc(q.Tops, func(p string) bool { return !CleanPath(p) }) ||
		slices.ContainsFunc(q.Except, func(p string) bool { _, _, ok := inTrash(p); return !ok }) {
		return errors.New("clean: not a valid place in the trash")
	}
	seen := map[int64]bool{}
	for _, it := range q.Items {
		if !CleanPath(it.Path) || !strings.HasPrefix(it.Path, q.Home+"/") || seen[it.N] || it.Ino == 0 {
			return errors.New("clean: not a valid item")
		}
		seen[it.N] = true
		if it.Project != "" && (!CleanPath(it.Project) || !strings.HasPrefix(it.Path, it.Project+"/")) {
			return errors.New("clean: not a valid project")
		}
		if len(it.Programs) > maxNames || len(it.Unless) > maxNames || slices.ContainsFunc(it.Unless, func(p string) bool { return !CleanPath(p) || !within(p, q.Home) }) {
			return errors.New("clean: not a valid condition")
		}
		if held := q.Op == OpRestore || q.Op == OpExpire; held != (it.Trash != "") {
			return errors.New("clean: not a valid item")
		}
		if _, _, ok := inTrash(it.Trash); it.Trash != "" && !ok {
			return errors.New("clean: not a valid place in the trash")
		}
	}
	return nil
}

type worker struct {
	req   Request
	guard Guard
	proc  string
	say   func(Line) error
}

// Work carries out the request in the file.
func Work(ctx context.Context, request string) error { return WorkIn(ctx, "/proc", request) }

// WorkIn is Work with the folder where the running programs are read, so
// that a test does not depend on what runs on the machine.
func WorkIn(ctx context.Context, proc, request string) (err error) {
	if !filepath.IsAbs(request) || !requestRe.MatchString(filepath.Base(request)) {
		return errors.New("clean: not a request")
	}
	f, err := os.OpenFile(request, os.O_RDONLY|unix.O_NOFOLLOW, 0) // #nosec G304 -- hearthd's own file, its name checked above
	if err != nil {
		return err
	}
	q, err := Decode(f)
	_ = f.Close()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(Answer(request), os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	// Held until the process ends: hearthd, started again, waits for it.
	if err := unix.Flock(int(out.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil { // #nosec G115 -- a descriptor
		return err
	}
	w := &worker{req: q, guard: NewGuard(q.Home, q.Own, q.User), proc: proc, say: func(l Line) error {
		b, err := json.Marshal(l)
		if err != nil {
			return err
		}
		if _, err := out.Write(append(b, '\n')); err != nil {
			return err
		}
		if q.Op == OpCheck || q.Op == OpProject || q.Op == OpTrash {
			return nil
		}
		return out.Sync()
	}}
	return w.run(ctx)
}

func (w *worker) run(ctx context.Context) error {
	if w.req.Op == OpTrash || w.req.Op == OpEmpty {
		return w.trash(ctx)
	}
	var use *Use
	for _, it := range w.req.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		l := Line{N: it.N}
		var err error
		switch w.req.Op {
		case OpCheck, OpProject:
			if use == nil {
				if use, err = InUse(w.proc); err != nil {
					return err
				}
			}
			if w.req.Op == OpProject {
				l.Info, err = w.project(ctx, it, use)
			} else {
				l.Bytes, l.By, err = w.check(ctx, it, use)
			}
		case OpRun:
			// Anew each time: a program may have been started meanwhile.
			if use, err = InUse(w.proc); err != nil {
				return err
			}
			if l.Bytes, l.By, err = w.check(ctx, it, use); err != nil {
				break
			}
			if it.Delete {
				if err = w.say(Line{N: it.N, Started: true}); err == nil {
					err = w.delete(it)
				}
				break
			}
			l.Trash, err = w.hold(it, func(to string) error { return w.say(Line{N: it.N, Started: true, Trash: to}) })
		case OpRestore:
			err = w.restore(it)
		case OpExpire:
			err = w.expire(it)
		}
		if err != nil && !errors.As(err, &l.Reason) {
			l.Reason, l.Detail = Failed, err.Error()
		}
		if err := w.say(l); err != nil {
			return err
		}
		if err != nil && w.req.Op == OpRun {
			return nil // nothing goes on past a failure
		}
	}
	return nil
}

// check looks at an item without changing anything, and measures it.
func (w *worker) check(ctx context.Context, it Item, use *Use) (bytes int64, by string, err error) {
	if !w.guard.Path(it.Path, it.Known) {
		return 0, "", Protected
	}
	dir, err := openDir(w.req.Home, filepath.Dir(it.Path))
	if err != nil {
		return 0, "", moved(err)
	}
	_, err = same(dir, filepath.Base(it.Path), it.ID)
	_ = unix.Close(dir)
	if err != nil {
		return 0, "", err
	}
	if by := use.By(it.Path, it.Dev, it.Ino); by != "" {
		return 0, by, Busy
	}
	for _, p := range it.Programs {
		if use.names[p] {
			return 0, p, Busy
		}
	}
	for _, p := range it.Unless {
		if list, err := os.ReadDir(p); len(list) > 0 || err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, filepath.Base(p), Busy
		}
	}
	if it.Project != "" {
		if by := use.Working(it.Project); by != "" {
			return 0, by, Busy
		}
	}
	if bytes, err = measure(ctx, it); err != nil {
		return 0, "", err
	}
	return bytes, "", w.tracked(ctx, it.Path)
}

// measure adds up what an item takes, and refuses one that holds what is not
// the user's, is on another disk, or looks like a key. What a tool made
// itself is full of test certificates, so there only names directly in the
// folder count.
func measure(ctx context.Context, it Item) (int64, error) {
	var total int64
	links := map[uint64]bool{}
	uid := uint32(os.Getuid()) // #nosec G115 -- a uid
	err := filepath.WalkDir(it.Path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return Foreign
			}
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fi, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) && p != it.Path {
			return nil
		}
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != uid || st.Dev != it.Dev {
			return Foreign
		}
		if p != it.Path {
			name := d.Name()
			if name == ".git" && !it.Repos {
				return Git
			}
			if (!it.Known || filepath.Dir(p) == it.Path) && !d.IsDir() && secretName(name) {
				return Secret
			}
		}
		if st.Nlink > 1 && !d.IsDir() {
			if links[st.Ino] {
				return nil
			}
			links[st.Ino] = true
		}
		total += st.Blocks * 512
		return nil
	})
	return total, err
}

// tracked refuses what a repository around it tracks.
func (w *worker) tracked(ctx context.Context, path string) error {
	if Tracked(ctx, w.req.Home, path) {
		return Git
	}
	return nil
}

// Tracked reports whether a repository around path, inside top, holds a file
// of it. Without git nobody can say, so then all in a repository counts.
func Tracked(ctx context.Context, top, path string) bool {
	for dir := filepath.Dir(path); within(dir, top); dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
			continue
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return true
		}
		res, err := safeexec.Run(ctx, "git-tracked", safeexec.GitTracked(dir, rel)...)
		if err != nil || res.ExitCode != 0 || len(res.Stdout) > 0 {
			return true
		}
	}
	return false
}

// Identify looks at a path: ok is false unless it is the user's own file or
// folder, reached through no link.
func Identify(path string) (ID, bool) {
	if real, err := filepath.EvalSymlinks(path); err != nil || real != path || !CleanPath(path) {
		return ID{}, false
	}
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil || st.Uid != uint32(os.Getuid()) { // #nosec G115 -- a uid
		return ID{}, false
	}
	t := st.Mode & unix.S_IFMT
	return ID{Dev: st.Dev, Ino: st.Ino, Born: pathid.Born(path)}, t == unix.S_IFREG || t == unix.S_IFDIR
}
