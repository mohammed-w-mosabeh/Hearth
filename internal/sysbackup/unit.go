package sysbackup

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/diskid"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/stacks/backup"
	"github.com/mohammed-w-mosabeh/hearth/internal/udisk"
)

// Unit is the work, done by hearth-system-backup.service.
type Unit struct {
	Dir     Dir
	State   string // Hearth's folder: /var/lib/hearth
	Run     restic.RunFunc
	Disks   diskid.Reader
	Volumes interface {
		Mount(ctx context.Context, uuid string) (string, bool, error)
		Unmount(ctx context.Context, uuid string) error
	}
	Metered func(ctx context.Context) bool
	// Low reports a battery that should not carry a run that can wait.
	Low func() bool
	// Fits is proof.Fits.
	Fits func(dir string, bytes int64) bool
	Now  func() time.Time
	Log  *slog.Logger

	told time.Time
}

const (
	codeDisk    = "disk"
	codeSame    = "same"
	codeCut     = "cut"
	codeNoRun   = "not_there"
	codeMounted = "mounted"
	codeRoom    = proof.CodeNoRoom
)

func (u *Unit) backups() string { return filepath.Join(u.State, filepath.Base(backup.Dir)) }

// sources are what is there of what this backup holds, and what is left out.
func (u *Unit) sources() (folders, skip []string) {
	points := filepath.Join(u.State, "points")
	for _, d := range []string{u.backups(), filepath.Join(u.State, "confhist"), points} {
		if fi, err := os.Lstat(d); err == nil && fi.IsDir() {
			folders = append(folders, d)
		}
	}
	for _, n := range []string{"debs", "stage", "hook", "open"} { // packages come from the archive, not from here
		skip = append(skip, filepath.Join(points, n))
	}
	// Of the full points only their lists, and no archive that is not finished.
	for _, d := range list(filepath.Join(points, "fulls")) {
		if d.IsDir() {
			skip = append(skip, filepath.Join(points, "fulls", d.Name()))
		}
	}
	for _, app := range list(u.backups()) {
		for _, f := range list(filepath.Join(u.backups(), app.Name())) {
			if strings.HasPrefix(f.Name(), ".") {
				skip = append(skip, filepath.Join(u.backups(), app.Name(), f.Name()))
			}
		}
	}
	return folders, skip
}

func list(dir string) []os.DirEntry {
	l, _ := os.ReadDir(dir)
	return l
}

func (u *Unit) tell(phase string, s restic.Status) {
	if now := time.Now(); now.Sub(u.told) >= 500*time.Millisecond || s.Percent == 0 {
		u.told = now
		_ = proof.WriteJSON(u.Dir.at(progressFile), Progress{Phase: phase, Files: s.FilesDone, Percent: s.Percent * 100, Bytes: s.BytesDone, Total: s.TotalBytes, Left: s.Left})
	}
}

// Main does what was asked, or what is due, and what is asked meanwhile.
func (u *Unit) Main(ctx context.Context) error {
	if err := u.Dir.make(); err != nil {
		return err
	}
	unlock, ok := u.Dir.lock()
	for i := 0; !ok && i < 20; i++ { // the broker holds it for a moment to see whether it is held
		time.Sleep(100 * time.Millisecond)
		unlock, ok = u.Dir.lock()
	}
	if !ok {
		return nil // it is at work
	}
	defer unlock()
	defer func() { _, _ = os.Remove(u.Dir.at(progressFile)), os.RemoveAll(u.Dir.at("tmp")) }()
	u.cut()
	for first := true; ; first = false {
		var q request
		err := proof.ReadJSON(u.Dir.at(requestFile), &q)
		_ = os.Remove(u.Dir.at(requestFile))
		switch {
		case err == nil:
			a := u.do(ctx, q)
			a.Do, a.At = q.Do, u.Now().UnixMilli()
			if a.Code != "" {
				u.Log.Warn("system backup", "do", q.Do, "code", a.Code)
			}
			if err := proof.WriteJSON(u.Dir.at(answerFile), a); err != nil {
				return err
			}
		case first:
			u.due(ctx)
		default:
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// lock is held while the unit works.
func (d Dir) lock() (func(), bool) {
	f, err := os.OpenFile(d.at(lockFile), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- Hearth's own folder
	if err != nil {
		return nil, false
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil { // #nosec G115 -- a descriptor
		_ = f.Close()
		return nil, false
	}
	return func() { _ = f.Close() }, true
}

// cut records a run that did not come to its end: its beginning is noted and
// nothing after it.
func (u *Unit) cut() {
	var r proof.Run
	if proof.ReadJSON(u.Dir.at("running.json"), &r) != nil {
		return
	}
	_ = os.Remove(u.Dir.at("running.json"))
	r.Result, r.Code, r.Ended, r.Unread = proof.Failed, codeCut, u.Now().UnixMilli(), []restic.Unread{}
	s := u.Dir.state()
	s.add(r)
	_ = proof.WriteJSON(u.Dir.at(stateFile), s)
}

// due does what is due by the clock.
func (u *Unit) due(ctx context.Context) {
	p, ok := u.Dir.plan()
	if !ok || !p.ready() {
		return
	}
	s, now := u.Dir.state(), u.Now()
	run := p.due(now, s)
	tests := func() []proof.Test { return s.Tests.Due(u.situation(p, s)) }
	if !run && len(tests()) == 0 || u.Low() || !p.Target.Local() && !p.Metered && u.Metered(ctx) {
		return
	}
	at, release, err := u.open(ctx, p)
	defer release()
	if err != nil {
		if c := (proof.Coded{}); errors.As(err, &c) && c.Code == codeDisk {
			// A disk that is not plugged in is no failure until it is late.
			if !run || u.Now().Sub(time.UnixMilli(max(s.lastOK(), p.KitAt))) < 7*24*time.Hour {
				return
			}
		}
	}
	if run {
		u.save(ctx, p, s, at, err, false)
	}
	if l := tests(); len(l) > 0 && ctx.Err() == nil {
		u.prove(ctx, p, s, at, err, l)
	}
}

func (u *Unit) situation(p Plan, s *State) proof.Case {
	c := proof.Case{Now: u.Now(), LastOK: s.lastOK(), Daily: p.When == Daily, Of: proof.Slices(p.When == Daily, weeks)}
	if i := slices.IndexFunc(s.Runs, func(r proof.Run) bool { return r.Mended }); i >= 0 {
		c.Mended = s.Runs[i].Started
	}
	return c
}

func answer(err error) Answer {
	code, detail := proof.Reason(err)
	return Answer{Code: code, Detail: detail}
}

func (u *Unit) do(ctx context.Context, q request) Answer {
	p, ok := u.Dir.plan()
	if !ok || q.Do != doMake && q.Do != doRestore && !p.ready() || q.Do == doRestore && p.ReadyAt == 0 {
		return Answer{Code: "not_ready"}
	}
	at, release, err := u.open(ctx, p)
	defer release()
	s := u.Dir.state()
	switch q.Do {
	case doMake:
		if err == nil {
			err = u.make(ctx, &p, s, at)
		}
		return answer(err)
	case doRun, doMend:
		r := u.save(ctx, p, s, at, err, q.Do == doMend)
		if len(s.Tests) == 0 && r.Result != proof.Failed || r.Mended {
			c := u.situation(p, s)
			c.All = r.Mended
			u.prove(ctx, p, s, at, nil, s.Tests.Due(c))
		}
		if r.Result == proof.Failed {
			return Answer{Code: r.Code, Detail: r.Detail}
		}
		return Answer{}
	case doTest:
		c := u.situation(p, s)
		c.All = true
		l := s.Tests.Due(c)
		if q.Full && len(s.Runs) > 0 {
			l = []proof.Test{{Kind: proof.Rehearsal}}
		}
		u.prove(ctx, p, s, at, err, l)
		return Answer{}
	case doRestore:
		if err != nil {
			return answer(err)
		}
		return u.restore(ctx, p, s, at, q.Snapshot)
	}
	return Answer{Code: "ask"}
}

// open brings the target up and refuses one that must not be used. at is
// where a disk is mounted.
func (u *Unit) open(ctx context.Context, p Plan) (at string, release func(), err error) {
	release = func() {}
	if !p.Target.Local() {
		return "", release, nil
	}
	at, mine, err := u.Volumes.Mount(ctx, p.Target.UUID)
	if err != nil {
		if !errors.Is(err, udisk.ErrNoDisk) {
			u.Log.Warn("system backup: the disk could not be mounted", "err", err)
		}
		return "", release, proof.Coded{Code: codeDisk}
	}
	if mine {
		release = func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			if err := u.Volumes.Unmount(ctx, p.Target.UUID); err != nil {
				u.Log.Warn("system backup: the disk could not be unmounted", "err", err)
			}
		}
	}
	if !slices.ContainsFunc(Mounts, func(m string) bool { return strings.HasPrefix(at, m+"/") || at == m }) {
		return at, release, proof.Coded{Code: codeMounted, Detail: at}
	}
	// Whoever may write to the disk could have put a link there, and root
	// would follow it.
	dir := filepath.Join(at, p.Target.Path)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return at, release, proof.Coded{Code: proof.CodeNoPlace, Detail: at}
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return at, release, proof.Coded{Code: proof.CodeNoPlace, Detail: dir}
	}
	if p.Same {
		return at, release, nil
	}
	here, err := u.Disks.Of(u.State)
	there, err2 := u.Disks.Of(at)
	if err := errors.Join(err, err2); err != nil {
		return at, release, proof.Coded{Code: codeSame, Detail: ""}
	}
	if both := diskid.Shared(here, there); len(both) > 0 {
		return at, release, proof.Coded{Code: codeSame, Detail: strings.Join(both, ", ")}
	}
	return at, release, nil
}

func (u *Unit) repo(ctx context.Context, p Plan, at string) (restic.Repo, error) {
	k, err := u.Dir.secret()
	if err != nil {
		return restic.Repo{}, proof.Coded{Code: string(restic.Password), Detail: "no password is kept for this backup"}
	}
	env, err := p.Target.Env(at, k.Password, k.Keys)
	if err != nil {
		return restic.Repo{}, err
	}
	if err := p.Target.Reach(ctx); err != nil {
		return restic.Repo{}, err
	}
	env["RESTIC_CACHE_DIR"], env["TMPDIR"] = u.Dir.at("cache"), u.Dir.at("tmp")
	env["GOMEMLIMIT"], env["GOMAXPROCS"] = "700MiB", "2"
	if err := errors.Join(os.MkdirAll(env["RESTIC_CACHE_DIR"], 0o700), os.MkdirAll(env["TMPDIR"], 0o700)); err != nil {
		return restic.Repo{}, err
	}
	return restic.Repo{Env: env, Run: u.Run}, nil
}

// make makes the repository, or takes the one that is there if the password
// opens it, and lists what it holds.
func (u *Unit) make(ctx context.Context, p *Plan, s *State, at string) error {
	u.tell("open", restic.Status{})
	r, err := u.repo(ctx, *p, at)
	if err != nil {
		return err
	}
	if err := r.Init(ctx); err != nil && restic.CodeOf(err) != restic.Exists {
		return err
	}
	if err := r.Open(ctx); err != nil {
		return err
	}
	u.stored(ctx, r, s)
	p.ReadyAt = u.Now().UnixMilli()
	return errors.Join(proof.WriteJSON(u.Dir.at(stateFile), s), proof.WriteJSON(u.Dir.at(planFile), p))
}

// save is a run. err is what kept the target from being used.
func (u *Unit) save(ctx context.Context, p Plan, s *State, at string, err error, mend bool) proof.Run {
	run := proof.Run{Started: u.Now().UnixMilli(), Result: proof.Failed, Unread: []restic.Unread{}}
	_ = proof.WriteJSON(u.Dir.at("running.json"), run)
	var r restic.Repo
	if err == nil {
		r, err = u.repo(ctx, p, at)
	}
	if err == nil {
		u.tell("open", restic.Status{})
		err = r.Unlock(ctx) // stale ones only
	}
	var bird string
	if err == nil {
		bird, err = proof.Canary(u.Dir.at("canary"), "system", u.Now())
	}
	if err == nil {
		folders, skip := u.sources()
		save := proof.Save{Repo: r, Dir: string(u.Dir), Folders: folders, Skip: skip, Host: p.Host, Canary: bird, Local: p.Target.Local(), Before: s.Runs, Keep: keep,
			Prune: s.Tests.Broken() == nil && !s.unseen() && (len(s.Runs) == 0 || s.Runs[0].Result != proof.Failed), Mend: mend, Packs: s.Tests.Packs(), Sample: u.Dir.at(sampleFile), Tell: u.tell, Now: u.Now}
		var code, detail string
		code, detail, err = save.Do(ctx, &run)
		if err == nil && code != "" {
			run.Code, run.Detail = code, detail
		}
	}
	if err != nil {
		run.Result = proof.Failed
		run.Code, run.Detail = proof.Reason(err)
	} else {
		u.stored(ctx, r, s)
	}
	run.Ended = u.Now().UnixMilli()
	s.add(run)
	if err := proof.WriteJSON(u.Dir.at(stateFile), s); err != nil {
		u.Log.Error("system backup: the run could not be recorded", "err", err)
	}
	_ = os.Remove(u.Dir.at("running.json"))
	return run
}

// stored lists the runs at the target with the archives they hold. Those
// that are known already are not read again.
func (u *Unit) stored(ctx context.Context, r restic.Repo, s *State) {
	all, err := r.Runs(ctx, "")
	if err != nil {
		u.Log.Warn("system backup: the runs could not be listed", "err", err)
		return
	}
	slices.Reverse(all)
	out := []Stored{}
	for _, x := range all[:min(len(all), maxStored)] {
		if i := slices.IndexFunc(s.Stored, func(y Stored) bool { return y.Snapshot == x.ID }); i >= 0 {
			out = append(out, s.Stored[i])
			continue
		}
		one := Stored{Snapshot: x.ID, Time: x.Time.UnixMilli(), Host: x.Host, Archives: []Archive{}}
		apps, _, _, err := r.List(ctx, x.ID, u.backups())
		for _, d := range apps {
			if err != nil || d.Type != "dir" {
				continue
			}
			var files []restic.Node
			files, _, _, err = r.List(ctx, x.ID, d.Path)
			for _, f := range files {
				if app, file, ok := archiveAt(u.backups(), f.Path); ok && f.Type == "file" && backup.ValidArchive(file) {
					one.Archives = append(one.Archives, Archive{App: app, File: file, Size: f.Size})
				}
			}
		}
		if err != nil {
			u.Log.Warn("system backup: a run could not be listed", "err", err)
			continue
		}
		out = append(out, one)
	}
	s.Stored = out
}

func (u *Unit) prove(ctx context.Context, p Plan, s *State, at string, err error, l []proof.Test) {
	if len(l) == 0 {
		return
	}
	var r restic.Repo
	if err == nil {
		r, err = u.repo(ctx, p, at)
	}
	if err == nil {
		err = r.Unlock(ctx)
	}
	pr := &proof.Prover{Repo: r, Fits: u.Fits, Tmp: u.Dir.at("tmp"), Now: u.Now, Tell: u.tell, Sample: func() (x proof.Sample, ok bool) { return x, proof.ReadJSON(u.Dir.at(sampleFile), &x) == nil }}
	s.test(pr.All(ctx, l, err, func(ctx context.Context, t *proof.Test) error {
		dir := u.Dir.at("tmp/all")
		defer func() { _ = os.RemoveAll(dir) }()
		if len(s.Stored) == 0 {
			return proof.Coded{Code: codeNoRun}
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			return err
		}
		t.Run = s.Stored[0].Time
		return pr.Rehearse(ctx, t, s.Stored[0].Snapshot, dir)
	}))
	if err := proof.WriteJSON(u.Dir.at(stateFile), s); err != nil {
		u.Log.Error("system backup: the tests could not be recorded", "err", err)
	}
}

// restore puts the archives of a run back where the restore of apps finds
// them. What is there already stays as it is.
func (u *Unit) restore(ctx context.Context, p Plan, s *State, at, snapshot string) Answer {
	i := slices.IndexFunc(s.Stored, func(x Stored) bool { return x.Snapshot == snapshot })
	if i < 0 {
		return Answer{Code: codeNoRun}
	}
	r, err := u.repo(ctx, p, at)
	if err != nil {
		return answer(err)
	}
	a := Answer{Put: []Archive{}, Kept: []Archive{}}
	var want []string
	for _, x := range s.Stored[i].Archives {
		path := filepath.Join(u.backups(), x.App, x.File)
		if _, err := os.Lstat(path); err == nil {
			a.Kept = append(a.Kept, x)
			continue
		}
		a.Put = append(a.Put, x)
		want = append(want, path, backup.ManifestOf(path))
	}
	if len(want) == 0 {
		return a
	}
	// Among the backups, so that a finished file only has to be moved, also
	// when that folder is on a disk of its own.
	if err := os.Mkdir(u.backups(), 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return answer(err)
	}
	dir := filepath.Join(u.backups(), ".system-restore")
	if err := errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0o700)); err != nil {
		return answer(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	include := u.Dir.at("include")
	defer func() { _ = os.Remove(include) }()
	if err := os.WriteFile(include, []byte(proof.Wanted(want)), 0o600); err != nil {
		return answer(err)
	}
	size, err := r.Measure(ctx, snapshot, dir, include)
	if err != nil {
		return answer(err)
	}
	if !u.Fits(u.backups(), size.Bytes) {
		return Answer{Code: codeRoom, Detail: u.backups()}
	}
	if _, _, _, err = r.Restore(ctx, snapshot, dir, include, func(x restic.Status) { u.tell("restore", x) }); err != nil {
		return answer(err)
	}
	for _, path := range want {
		if err := u.put(filepath.Join(dir, path), path); err != nil {
			return answer(err)
		}
	}
	return a
}

// put moves one restored file to its place, root's and for nobody else.
func (u *Unit) put(from, to string) error {
	fi, err := os.Lstat(from)
	if err != nil || !fi.Mode().IsRegular() {
		if filepath.Ext(to) == ".json" && errors.Is(err, fs.ErrNotExist) {
			return nil // an archive without a manifest is still the user's
		}
		return errors.Join(err, errors.New("an archive did not come back"))
	}
	app := filepath.Dir(to)
	for _, d := range []string{u.backups(), app} {
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		if fi, err := os.Lstat(d); err != nil || !fi.IsDir() {
			return errors.New("the backups' folder is not a folder")
		}
	}
	if err := errors.Join(os.Chmod(from, 0o600), os.Lchown(from, os.Geteuid(), os.Getegid())); err != nil {
		return err
	}
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}

// Mounts are the folders where the unit may write to other disks
// (packaging/systemd/hearth-system-backup.service).
var Mounts = []string{"/media", "/run/media", "/mnt", "/srv", "/data", "/backup", "/backups"}

// LowBattery reports whether the machine runs on a battery with less than 30%.
func LowBattery(sys string) bool {
	low, mains := false, false
	read := func(d, n string) string {
		b, _ := os.ReadFile(filepath.Join(sys, "class/power_supply", d, n)) // #nosec G304 -- the kernel's own files
		return strings.TrimSpace(string(b))
	}
	for _, d := range list(filepath.Join(sys, "class/power_supply")) {
		switch read(d.Name(), "type") {
		case "Mains", "USB":
			mains = mains || read(d.Name(), "online") == "1"
		case "Battery":
			if n, err := strconv.Atoi(read(d.Name(), "capacity")); err == nil && n < 30 && read(d.Name(), "scope") != "Device" { // not a mouse's
				low = true
			}
		}
	}
	return low && !mains
}
