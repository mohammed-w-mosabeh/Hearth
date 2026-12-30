package filebackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/diskid"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// What a worker does.
const (
	DoLook  = "look"  // measure what a plan would hold
	DoPlace = "place" // look at the target: which disk, how much room, a repository or not
	DoInit  = "init"  // make the repository, or open the one that is there
	DoRun   = "run"
	DoTest  = "test" // prove what is stored
	// Look into the stored runs, and get files out of them.
	DoRuns    = "runs"
	DoList    = "list"
	DoFind    = "find"
	DoPeek    = "peek"
	DoSize    = "size" // what a restore would do
	DoRestore = "restore"
)

// Request is what hearthd asks of a worker, in a file of its own folder. It
// holds no secret: the worker reads those itself.
type Request struct {
	Do      string   `json:"do"`
	Plan    Plan     `json:"plan"`
	Home    string   `json:"home"`
	Host    string   `json:"host"`
	Keys    string   `json:"keys"`    // the key file
	At      string   `json:"at"`      // where the plan's disk is mounted
	Own     []string `json:"own"`     // folders of Hearth that are never backed up
	Mounted bool     `json:"mounted"` // by hearthd, for this job
	Prune   bool     `json:"prune"`
	// Before are the counts of the runs before, newest first.
	Before []Run `json:"before"`
	// Canary is the folder of the file that Hearth writes for each run.
	Canary string   `json:"canary"`
	Trash  string   `json:"trash"` // the one in the home
	Never  []string `json:"never"` // folders of Hearth that no restore replaces
	Tests  []Test   `json:"tests,omitempty"`
	Ask    Ask      `json:"ask"`
	// Mend drops what is broken at the target before the run and stores it
	// again from this machine. Packs are the broken ones that are known.
	Mend  bool     `json:"mend,omitempty"`
	Packs []string `json:"packs,omitempty"`
}

// Progress is how far a worker is.
type Progress struct {
	Phase   string  `json:"phase"` // look, open, mend, save, hash, tidy, restore, or the kind of a test
	Files   int64   `json:"files"`
	Percent float64 `json:"percent"`
	Bytes   int64   `json:"bytes"`
	Total   int64   `json:"total"`
	Left    int64   `json:"left"` // seconds, about
}

// Place is what is known about a target.
type Place struct {
	Exists   bool     `json:"exists"`     // a repository is there
	Same     []string `json:"same"`       // disks it shares with what it protects
	Unknown  bool     `json:"unknown"`    // whether it shares one could not be found out
	Inside   bool     `json:"inside"`     // it lies in what it protects
	Network  bool     `json:"network"`    // it is on another machine
	Free     int64    `json:"free"`       // bytes, -1 where nobody says
	FS       string   `json:"fs"`         //
	Writable bool     `json:"writable"`   //
	HostKey  string   `json:"host_login"` // what to type once so that ssh knows the server
}

// Answer is what a worker found or did. Code is empty when all went well.
type Answer struct {
	Code   string `json:"code"`
	Detail string `json:"detail"`
	Look   *Look  `json:"look,omitempty"`
	Place  *Place `json:"place,omitempty"`
	Run    *Run   `json:"run,omitempty"`

	Tests    []Test    `json:"tests,omitempty"`
	Runs     []RunInfo `json:"runs,omitempty"`
	Found    *Found    `json:"found,omitempty"`
	Peek     *Peek     `json:"peek,omitempty"`
	Size     *Size     `json:"size,omitempty"`
	Restored *Restored `json:"restored,omitempty"`
}

// Codes of our own, beside restic's.
const (
	codeInside = "inside"
	codeSource = "source"          // a folder to back up is not there
	codeDisk   = "disk"            // the disk is not there
	codeShut   = "unopened"        // the disk is there and cannot be mounted
	codeCut    = "cut"             // the machine or the worker stopped in the middle
	codeOther  = "failed"          //
	codeSame   = "same"            // the target is on the disk it protects, without a yes
	codeAnswer = proof.CodeNoPlace // the target's folder cannot be written
)

const (
	workMemory = 1200 << 20
	lockFile   = "work.lock"
	requestTTL = 24 * time.Hour
)

var requestRe = lazyre.New(`^work-[0-9]{1,18}\.json$`)

func progressFile(req string) string { return strings.TrimSuffix(req, ".json") + ".progress" }
func answerFile(req string) string   { return strings.TrimSuffix(req, ".json") + ".answer" }
func stopFile(req string) string     { return strings.TrimSuffix(req, ".json") + ".stop" }

// yield gives this process and its children the lowest priority and keeps
// their memory below the unit's limit.
func yield() {
	debug.SetMemoryLimit(200 << 20)
	_ = unix.Setpriority(unix.PRIO_PROCESS, 0, 19)
	const process, idleClass = 1, 3 << 13 // IOPRIO_WHO_PROCESS, IOPRIO_CLASS_IDLE
	_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, process, 0, idleClass)
}

// lock takes the one lock of all workers. It is free again when its holder is
// gone, however that ended.
func lock(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, lockFile), os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- hearthd's own folder
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil { // #nosec G115 -- a descriptor
		_ = f.Close()
		return nil, errBusy
	}
	return func() { _ = f.Close() }, nil
}

var errBusy = errors.New("busy: another backup job is running")

// worker is one job.
type worker struct {
	req   Request
	dir   string // for its files
	file  string
	run   restic.RunFunc
	disks diskid.Reader
	info  string // mountinfo
	last  time.Time
	now   func() time.Time
	fits  func(dir string, bytes int64) bool
}

// Work is "hearthd backup-work FILE", started by hearthd as a unit of the
// user.
func Work(ctx context.Context, file string) error {
	yield()
	return work(ctx, file, safeexec.RunSecret, diskid.Reader{}, proof.Fits)
}

func work(ctx context.Context, file string, run restic.RunFunc, disks diskid.Reader, fits func(string, int64) bool) error {
	if !filepath.IsAbs(file) || !requestRe.MatchString(filepath.Base(file)) {
		return errors.New("filebackup: not a request")
	}
	w := &worker{dir: filepath.Dir(file), file: file, run: run, disks: disks, info: "/proc/self/mountinfo", now: time.Now, fits: fits}
	if err := proof.ReadJSON(file, &w.req); err != nil {
		return err
	}
	done, err := lock(w.dir)
	if err != nil {
		return proof.WriteJSON(answerFile(file), Answer{Code: "busy"})
	}
	defer done()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Lstat(stopFile(file)); err == nil {
				stop()
			}
			time.Sleep(time.Second)
		}
	}()
	a := w.do(ctx)
	return proof.WriteJSON(answerFile(file), a)
}

func (w *worker) do(ctx context.Context) Answer {
	if err := w.req.Plan.check(); err != nil {
		return failed(err)
	}
	switch w.req.Do {
	case DoLook:
		l, err := w.look(ctx)
		if err != nil {
			return failed(err)
		}
		return Answer{Look: l}
	case DoPlace:
		return w.place(ctx)
	case DoInit:
		return w.init(ctx)
	case DoRun:
		return w.save(ctx)
	case DoTest:
		return w.prove(ctx)
	case DoRestore:
		return w.restore(ctx)
	}
	return w.browse(ctx)
}

// failed words an error for the page: a code, and restic's own text if there
// is one.
func failed(err error) Answer {
	if errors.Is(err, errInside) {
		return Answer{Code: codeInside}
	}
	code, detail := proof.Reason(err)
	return Answer{Code: code, Detail: detail}
}

type coded = proof.Coded

// tell writes the progress, twice a second at most.
func (w *worker) tell(p Progress) {
	if now := time.Now(); now.Sub(w.last) >= 500*time.Millisecond || p.Percent == 0 {
		w.last = now
		_ = proof.WriteJSON(progressFile(w.file), p)
	}
}

func (w *worker) look(ctx context.Context) (*Look, error) {
	w.tell(Progress{Phase: "look"})
	for _, f := range w.req.Plan.Folders {
		if fi, err := os.Stat(f); err != nil || !fi.IsDir() {
			return nil, coded{Code: codeSource, Detail: f}
		}
	}
	l, err := lookAt(ctx, w.req.Home, w.info, w.req.Plan, w.req.Own, func(n int64) { w.tell(Progress{Phase: "look", Files: n}) })
	if err != nil {
		return nil, err
	}
	l.Time = w.now().UnixMilli()
	l.Kits = kits(w.req.Plan, l.exclude)
	return l, nil
}

// kits finds recovery kits where people save files, inside what is backed up.
func kits(p Plan, exclude []string) (found []string) {
	found = []string{}
	for _, f := range p.Folders {
		for _, pattern := range []string{kitName(p.ID), "*/" + kitName(p.ID), "*/*/" + kitName(p.ID)} {
			l, _ := filepath.Glob(filepath.Join(proof.Escape(f), pattern))
			for _, k := range l {
				if len(found) < 5 && !slices.ContainsFunc(exclude, func(e string) bool { return under(k, e) }) {
					found = append(found, k)
				}
			}
		}
	}
	return found
}

func (w *worker) repo(ctx context.Context) (restic.Repo, error) {
	k := &Keys{Path: w.req.Keys}
	e, ok, err := k.Get(w.req.Plan.ID)
	if err != nil {
		return restic.Repo{}, err
	}
	if !ok || e.Password == "" {
		return restic.Repo{}, coded{Code: string(restic.Password), Detail: "no password is kept for this backup"}
	}
	keys := e.Target
	if e.For != w.req.Plan.Target.Whose() {
		keys = restic.Keys{} // they belong to another server
	}
	env, err := w.req.Plan.Target.Env(w.req.At, e.Password, keys)
	if err != nil {
		return restic.Repo{}, coded{Code: codeDisk, Detail: err.Error()}
	}
	if err := w.req.Plan.Target.Reach(ctx); err != nil {
		return restic.Repo{}, err
	}
	env["RESTIC_CACHE_DIR"] = filepath.Join(w.dir, "cache")
	env["TMPDIR"] = filepath.Join(w.dir, "tmp")
	env["GOMEMLIMIT"] = "700MiB"
	env["GOMAXPROCS"] = "2"
	if err := errors.Join(os.MkdirAll(env["RESTIC_CACHE_DIR"], 0o700), os.MkdirAll(env["TMPDIR"], 0o700)); err != nil {
		return restic.Repo{}, err
	}
	r := restic.Repo{Env: env, Run: w.run}
	if t := w.req.Plan.Target; t.Kind == restic.SFTP {
		r.SSH = t.AskSSH
	}
	return r, nil
}

// folder is the repository's folder of a local target, "" for others.
func (w *worker) folder() (string, error) {
	if !w.req.Plan.Target.Local() {
		return "", nil
	}
	dir, err := w.req.Plan.Target.Repository(w.req.At)
	if err != nil {
		return "", coded{Code: codeDisk, Detail: err.Error()}
	}
	return dir, nil
}

// near is the deepest folder on the way to dir that is there.
func near(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() || d == "/" {
			return d
		}
	}
}

// where looks at a local target: its disk and what it shares.
func (w *worker) where(p *Place) error {
	dir, err := w.folder()
	if err != nil || dir == "" {
		p.Network, p.Free, p.Writable = true, -1, true
		return err
	}
	at := near(dir)
	real, err := filepath.EvalSymlinks(at)
	if err != nil {
		return err
	}
	rest, err := filepath.Rel(at, dir)
	if err != nil {
		return err
	}
	full := filepath.Join(real, rest)
	there, err := w.disks.Of(real)
	p.FS = there.FS
	if err == nil && there.Remote {
		p.Network = true
	}
	p.Unknown = err != nil
	for _, f := range w.req.Plan.Folders {
		src, err := filepath.EvalSymlinks(f)
		if err != nil {
			return coded{Code: codeSource, Detail: f}
		}
		p.Inside = p.Inside || under(full, src) || w.sameFolder(src, full) || w.mountedIn(src, full)
		here, err := w.disks.Of(src)
		if err != nil {
			p.Unknown = true
			continue
		}
		for _, d := range diskid.Shared(here, there) {
			if !slices.Contains(p.Same, d) {
				p.Same = append(p.Same, d)
			}
		}
	}
	var st unix.Statfs_t
	if unix.Statfs(real, &st) == nil {
		p.Free = int64(st.Bavail) * st.Bsize // #nosec G115 -- a disk's size
	}
	p.Writable = unix.Access(real, unix.W_OK) == nil
	_, err = os.Stat(filepath.Join(full, "config"))
	p.Exists = err == nil
	return nil
}

// sameFolder finds a target below the source by another way than its name: a
// bind mount shows the same folder elsewhere.
func (w *worker) sameFolder(src, full string) bool {
	s, err := os.Stat(src)
	if err != nil {
		return false
	}
	for d := full; ; d = filepath.Dir(d) {
		if fi, err := os.Stat(d); err == nil && os.SameFile(s, fi) {
			return true
		}
		if d == "/" {
			return false
		}
	}
}

// mountedIn finds a target that a mount somewhere below the source shows. A
// run goes into such a mount, so it would store itself again and again.
func (w *worker) mountedIn(src, full string) bool {
	mounts, err := scan.Mounts(w.info, src)
	return err != nil || slices.ContainsFunc(mounts, func(m string) bool { return m != src && under(m, src) && w.sameFolder(m, full) })
}

func (w *worker) place(ctx context.Context) Answer {
	p := &Place{Same: []string{}, Free: -1}
	if err := w.where(p); err != nil {
		return failed(err)
	}
	a := Answer{Place: p}
	if !w.req.Plan.Target.Local() {
		r, err := w.repo(ctx)
		if err != nil {
			return failed(err)
		}
		switch err := r.Open(ctx); restic.CodeOf(err) {
		case restic.NoRepo:
		case restic.Password:
			p.Exists = true
		default:
			if err != nil {
				a.Code, a.Detail = failed(err).Code, failed(err).Detail
			} else {
				p.Exists = true
			}
		}
	}
	return a
}

// guard refuses a target that would not protect anything.
func (w *worker) guard() error {
	p := Place{}
	if err := w.where(&p); err != nil {
		return err
	}
	switch {
	case p.Inside:
		return errInside
	case len(p.Same) > 0 && !w.req.Plan.Same:
		return coded{Code: codeSame, Detail: strings.Join(p.Same, ", ")}
	case !p.Writable:
		return coded{Code: codeAnswer, Detail: ""}
	}
	return nil
}

// init makes the repository, or takes the one that is there if the password
// opens it.
func (w *worker) init(ctx context.Context) Answer {
	w.tell(Progress{Phase: "open"})
	if err := w.guard(); err != nil {
		return failed(err)
	}
	r, err := w.repo(ctx)
	if err != nil {
		return failed(err)
	}
	if err := r.Init(ctx); err != nil && restic.CodeOf(err) != restic.Exists {
		return failed(err)
	}
	if err := r.Open(ctx); err != nil {
		return failed(err)
	}
	return Answer{}
}

// save is a run: remove stale locks, look, back up, tidy.
func (w *worker) save(ctx context.Context) Answer {
	run := &Run{Plan: w.req.Plan.ID, Started: w.now().UnixMilli(), Result: Failed, Unread: []restic.Unread{}}
	fail := func(err error) Answer {
		a := failed(err)
		run.Code, run.Detail, run.Ended = a.Code, a.Detail, w.now().UnixMilli()
		a.Run = run
		return a
	}
	if err := w.guard(); err != nil {
		return fail(err)
	}
	r, err := w.repo(ctx)
	if err != nil {
		return fail(err)
	}
	w.tell(Progress{Phase: "open"})
	// A cut run leaves a lock and packs that no run names. Both are harmless,
	// and unlock takes only locks whose owner is gone.
	if err := r.Unlock(ctx); err != nil {
		return fail(err)
	}
	l, err := w.look(ctx)
	if err != nil {
		return fail(err)
	}
	folders, skip := w.req.Plan.Folders, slices.Concat(l.exclude, l.Remote)
	bird, err := proof.Canary(w.req.Canary, w.req.Plan.ID, w.now())
	if err != nil {
		return fail(err)
	}
	if slices.ContainsFunc(folders, func(f string) bool { return under(bird, f) }) && slices.ContainsFunc(skip, func(s string) bool { return under(bird, s) }) {
		bird = "" // the user left its folder out
	}
	save := proof.Save{Repo: r, Dir: w.dir, Folders: folders, Skip: skip, Host: w.req.Host, Canary: bird, Local: w.req.Plan.Target.Local(), Before: w.req.Before,
		Keep: w.req.Plan.Keep, Prune: w.req.Prune, Mend: w.req.Mend, Packs: w.req.Packs, Sample: sampleFile(w.dir, w.req.Plan.ID), Tell: w.told, Now: w.now}
	code, detail, err := save.Do(ctx, run)
	if err != nil {
		return fail(err)
	}
	run.Ended = w.now().UnixMilli()
	return Answer{Code: code, Detail: detail, Look: l, Run: run}
}

func (w *worker) told(phase string, s restic.Status) {
	w.tell(Progress{Phase: phase, Files: s.FilesDone, Percent: s.Percent * 100, Bytes: s.BytesDone, Total: s.TotalBytes, Left: s.Left})
}

// sweep removes files of jobs that are long over.
func sweep(dir string, now time.Time) {
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		if fi, err := e.Info(); err == nil && strings.HasPrefix(e.Name(), "work-") && now.Sub(fi.ModTime()) > requestTTL {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	_ = os.RemoveAll(filepath.Join(dir, "tmp"))
}
