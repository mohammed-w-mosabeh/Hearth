package filebackup

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
	"github.com/mohammed-w-mosabeh/hearth/internal/udisk"
)

// Config is what the service needs.
type Config struct {
	DB   *store.DB
	Dir  string // for the workers' files and restic's cache
	Keys *Keys
	Own  []string // Hearth's folders that no backup holds
	// Canary is a folder of Hearth that is in each backup.
	Canary string
	Trash  string   // the one in the home
	Never  []string // Hearth's folders, which no restore replaces
	Home   string
	Host   string // marks new backups' runs
	Exe    string // hearthd itself, for its workers
	Run    func(ctx context.Context, j pkgs.Job) (string, error)
	// Volumes lists, mounts and unmounts disks.
	Volumes interface {
		List(ctx context.Context) ([]udisk.Volume, error)
		Mount(ctx context.Context, uuid string) (string, bool, error)
		Unmount(ctx context.Context, uuid string) error
		Watch(ctx context.Context, changed chan<- struct{}) error
	}
	// Metered reports whether the network counts its data.
	Metered func(ctx context.Context) bool
	// Battery is the charge in percent while no mains power is there.
	Battery func() (percent float64, on bool)
	// Remotes lists rclone's remotes.
	Remotes func(ctx context.Context) ([]string, error)
	Notify  func(ctx context.Context, summary, body, severity string)
	Changed func() // the page should ask again
	// Also adds what is wrong with the system's own backup, for Home.
	Also   func() []AttentionItem
	Restic string // default /usr/bin/restic
	Rclone string // default /usr/bin/rclone
	Now    func() time.Time
	Log    *slog.Logger
}

// Service keeps the backups and runs them when it is time.
type Service struct {
	cfg  Config
	kick chan struct{}

	mu   sync.Mutex
	job  *job           // the one that runs
	last map[string]Job // the last ended one per backup and kind, for the page
	asks map[string]Ask // restores that were measured, by the ID the page got
}

// job is a worker that runs.
type job struct {
	req   Request
	file  string
	since time.Time
	mine  bool // the disk was mounted for it
}

// Job is what the page sees of a worker.
type Job struct {
	Do       string    `json:"do"`
	Backup   string    `json:"backup"`
	Since    int64     `json:"since"`
	Progress *Progress `json:"progress,omitempty"` // while it runs
	Answer   *Answer   `json:"answer,omitempty"`   // when it has ended
	Ask      Ask       `json:"ask"`                // what the page wanted of it
	Sized    string    `json:"sized,omitempty"`    // DoSize: the ID to restore it with
}

// New makes the service.
func New(cfg Config) *Service {
	cfg.Restic, cfg.Rclone = cmp.Or(cfg.Restic, "/usr/bin/restic"), cmp.Or(cfg.Rclone, "/usr/bin/rclone")
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Changed == nil {
		cfg.Changed = func() {}
	}
	return &Service{cfg: cfg, kick: make(chan struct{}, 1), last: map[string]Job{}, asks: map[string]Ask{}}
}

// Backup is a plan with what hearthd knows about it.
type Backup struct {
	Plan
	Host     string `json:"host"`
	MadeAt   int64  `json:"made_at"`
	ReadyAt  int64  `json:"ready_at"`
	KitAt    int64  `json:"kit_at"`
	KitWhere string `json:"kit_where"`
	Cleared  int64  `json:"cleared_at"`

	Runs    []Run         `json:"runs"` // newest first
	LastOK  int64         `json:"last_ok"`
	Next    int64         `json:"next"`    // 0 for never by itself
	Waits   string        `json:"waits"`   // disk, battery or metered: what a run that is due waits for
	Trouble []Trouble     `json:"trouble"` // what the user should look at
	Place   string        `json:"place"`   // the target in one line
	Tests   proof.History `json:"tests"`   // newest first
	Proven  int64         `json:"proven"`  // when files last came back as they were
	Round   proof.Round   `json:"round"`   // of reading back all data
}

// Trouble is something the user should know.
type Trouble struct {
	Kind     string `json:"kind"`     // failed, unusual, overdue, kit_missing, kit_inside, broken, unproven, ill
	Severity string `json:"severity"` // warn or crit
	Code     string `json:"code,omitempty"`
	Since    int64  `json:"since,omitempty"`
	Test     *Test  `json:"test,omitempty"` // broken and ill: which one found it
}

const (
	shownRuns  = 60
	shownTests = 20 // of each kind
)

func (s *Service) all(ctx context.Context) ([]Backup, error) {
	rows, err := s.cfg.DB.FileBackups(ctx)
	if err != nil {
		return nil, err
	}
	out := []Backup{}
	for _, r := range rows {
		b := Backup{Host: r.Host, MadeAt: r.MadeAt, ReadyAt: r.ReadyAt, KitAt: r.KitAt, KitWhere: r.KitWhere, Cleared: r.ClearedAt, Runs: []Run{}, Trouble: []Trouble{}, Tests: proof.History{}}
		if err := json.Unmarshal([]byte(r.Spec), &b.Plan); err != nil {
			return nil, fmt.Errorf("filebackup: a stored backup cannot be read: %w", err)
		}
		b.ID, b.Place = r.ID, b.Target.Describe()
		runs, err := s.cfg.DB.FileBackupRuns(ctx, r.ID, shownRuns)
		if err != nil {
			return nil, err
		}
		for _, x := range runs {
			var one Run
			if json.Unmarshal([]byte(x.Data), &one) != nil {
				continue
			}
			one.ID, one.Plan = x.ID, r.ID
			b.Runs = append(b.Runs, one)
			if one.Result != Failed {
				b.LastOK = max(b.LastOK, one.Started)
			}
		}
		tests, err := s.cfg.DB.FileBackupTests(ctx, r.ID, shownTests)
		if err != nil {
			return nil, err
		}
		for _, x := range tests {
			var one Test
			if json.Unmarshal([]byte(x.Data), &one) == nil {
				one.ID = x.ID
				b.Tests = append(b.Tests, one)
			}
		}
		b.Proven, b.Round = b.Tests.Proven(), b.Tests.Round(b.slices())
		out = append(out, b)
	}
	return out, nil
}

func (s *Service) one(ctx context.Context, id string) (*Backup, error) {
	l, err := s.all(ctx)
	if err != nil {
		return nil, err
	}
	for i := range l {
		if l[i].ID == id {
			return &l[i], nil
		}
	}
	return nil, errGone
}

func (s *Service) put(ctx context.Context, b *Backup) error {
	spec, err := json.Marshal(b.Plan)
	if err != nil {
		return err
	}
	return s.cfg.DB.PutFileBackup(ctx, store.FileBackup{ID: b.ID, Spec: string(spec), Host: b.Host, MadeAt: b.MadeAt, ReadyAt: b.ReadyAt, KitAt: b.KitAt, KitWhere: b.KitWhere, ClearedAt: b.Cleared})
}

// fails counts the failed runs since the last good one.
func (b *Backup) fails() (n int, last time.Time) {
	for _, r := range b.Runs {
		if r.Result != Failed {
			break
		}
		n++
	}
	if len(b.Runs) > 0 {
		last = time.UnixMilli(b.Runs[0].Started)
	}
	return n, last
}

func stamp(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// ready says whether a backup may run: its repository is there and its
// password is safe with the user.
func (b *Backup) ready() bool { return b.ReadyAt > 0 && b.KitAt > 0 }

func (b *Backup) next(now time.Time) time.Time {
	if !b.ready() {
		return time.Time{}
	}
	n, tried := b.fails()
	return b.due(now, stamp(b.LastOK), tried, n)
}

const (
	lowBattery = 30
	lateDaily  = 3 * 24 * time.Hour
	latePlug   = 14 * 24 * time.Hour
)

// soft are failures that pass by themselves. They become trouble only when
// they last.
func soft(code string) bool {
	return slices.Contains([]string{string(restic.Offline), string(restic.Locked), string(restic.Stopped), codeDisk, codeCut, "busy"}, code)
}

func (b *Backup) troubles(now time.Time, kits []string) []Trouble {
	out := []Trouble{}
	if b.ReadyAt == 0 {
		return out
	}
	if b.KitAt == 0 {
		return append(out, Trouble{Kind: "kit_missing", Severity: "warn"})
	}
	if b.KitWhere == "here" && len(kits) > 0 {
		out = append(out, Trouble{Kind: "kit_inside", Severity: "warn"})
	}
	for _, r := range b.Runs {
		if r.Unusual && r.Started > b.Cleared {
			out = append(out, Trouble{Kind: "unusual", Severity: "crit", Since: r.Started})
			break
		}
	}
	if t := b.Tests.Broken(); t != nil {
		out = append(out, Trouble{Kind: "broken", Severity: "crit", Code: t.Code, Since: t.Started, Test: t})
	} else if b.LastOK > 0 && now.Sub(stamp(max(b.Proven, b.first(), b.KitAt))) > proof.Unproven {
		out = append(out, Trouble{Kind: "unproven", Severity: "warn", Since: b.Proven})
	}
	if t := b.Tests.Latest(proof.Restore, false); t != nil && len(t.Ill) > 0 && t.Started > b.Cleared {
		out = append(out, Trouble{Kind: "ill", Severity: "warn", Since: t.Started, Test: t})
	}
	since := stamp(max(b.LastOK, b.KitAt))
	late := map[string]time.Duration{Daily: lateDaily, Plugged: latePlug}[b.When]
	overdue := late > 0 && now.Sub(since) > late
	if len(b.Runs) > 0 && b.Runs[0].Result == Failed && (overdue || !soft(b.Runs[0].Code)) {
		sev := "warn"
		if overdue {
			sev = "crit"
		}
		return append(out, Trouble{Kind: "failed", Severity: sev, Code: b.Runs[0].Code, Since: since.UnixMilli()})
	}
	if overdue {
		out = append(out, Trouble{Kind: "overdue", Severity: "warn", Since: since.UnixMilli()})
	}
	return out
}

// first is the oldest known run that worked.
func (b *Backup) first() int64 {
	for _, r := range slices.Backward(b.Runs) {
		if r.Result != Failed {
			return r.Started
		}
	}
	return 0
}

// waits says what a run waits for, "" for nothing.
func (s *Service) waits(ctx context.Context, b *Backup, disks []udisk.Volume) string {
	if b.Target.Kind == restic.Disk && !slices.ContainsFunc(disks, func(v udisk.Volume) bool { return v.UUID == b.Target.UUID }) {
		return codeDisk
	}
	if p, on := s.cfg.Battery(); on && p < lowBattery {
		return "battery"
	}
	if !b.Target.Local() && !b.Metered && s.cfg.Metered(ctx) {
		return "metered"
	}
	return ""
}

// View is what the page shows.
type View struct {
	Backups  []Backup `json:"backups"`
	Job      *Job     `json:"job,omitempty"`
	Defaults Plan     `json:"defaults"`
	Home     string   `json:"home"`
	Restic   bool     `json:"restic"` // installed
	Rclone   bool     `json:"rclone"`
}

func (s *Service) disks(ctx context.Context) []udisk.Volume {
	l, err := s.cfg.Volumes.List(ctx)
	if err != nil {
		s.cfg.Log.Debug("backups: disks", "err", err)
		return []udisk.Volume{}
	}
	return l
}

// View returns every backup with its state.
func (s *Service) View(ctx context.Context) (*View, error) {
	l, err := s.all(ctx)
	if err != nil {
		return nil, err
	}
	v := &View{Backups: l, Defaults: Defaults(s.cfg.Home), Home: s.cfg.Home, Restic: exists(s.cfg.Restic), Rclone: exists(s.cfg.Rclone), Job: s.running()}
	var disks []udisk.Volume
	if slices.ContainsFunc(l, func(b Backup) bool { return b.Target.Kind == restic.Disk }) {
		disks = s.disks(ctx)
	}
	now := s.cfg.Now()
	for i := range l {
		b := &l[i]
		if t := b.next(now); !t.IsZero() {
			b.Next = t.UnixMilli()
		}
		b.Waits = s.waits(ctx, b, disks)
		b.Trouble = b.troubles(now, s.kitsOf(b.ID))
	}
	return v, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// kitsOf are the kits that the last look found inside a backup.
func (s *Service) kitsOf(id string) []string {
	var l Look
	if proof.ReadJSON(s.lookFile(id), &l) != nil {
		return nil
	}
	return l.Kits
}

func (s *Service) lookFile(id string) string { return filepath.Join(s.cfg.Dir, "look-"+id+".json") }

func (s *Service) running() *Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.job
	if j == nil {
		return nil
	}
	out := &Job{Do: j.req.Do, Backup: j.req.Plan.ID, Since: j.since.UnixMilli(), Ask: j.req.Ask}
	var p Progress
	if proof.ReadJSON(progressFile(j.file), &p) == nil {
		out.Progress = &p
	}
	return out
}

// ended is the last answer of a kind for a backup.
func (s *Service) ended(id, do string) (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.last[id+" "+do]
	return j, ok
}

// newID makes a backup's ID.
func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "b" + hex.EncodeToString(b[:])
}

// begin starts a worker. It returns once the worker is on its way.
func (s *Service) begin(ctx context.Context, b *Backup, do string, more ...func(*Request)) error {
	if do != DoLook && !exists(s.cfg.Restic) {
		return &restic.Error{Code: restic.Missing}
	}
	s.mu.Lock()
	if s.job != nil {
		s.mu.Unlock()
		return errBusy
	}
	now := s.cfg.Now()
	j := &job{since: now, req: Request{Do: do, Plan: b.Plan, Home: s.cfg.Home, Host: b.Host, Keys: s.cfg.Keys.Path, Own: s.cfg.Own, Prune: b.Tests.Broken() == nil,
		Canary: s.cfg.Canary, Trash: s.cfg.Trash, Never: s.cfg.Never}}
	for _, m := range more {
		m(&j.req)
	}
	s.job = j
	s.mu.Unlock()
	give := func(err error) error {
		s.mu.Lock()
		s.job = nil
		s.mu.Unlock()
		return err
	}
	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return give(err)
	}
	sweep(s.cfg.Dir, now)
	if err := os.MkdirAll(filepath.Join(s.cfg.Dir, "tmp"), 0o700); err != nil {
		return give(err)
	}
	for _, r := range b.Runs[:min(len(b.Runs), 30)] {
		r.Unread = nil
		j.req.Before = append(j.req.Before, r)
		if r.Unusual && r.Started > b.Cleared {
			j.req.Prune = false // until the user has looked at it
		}
	}
	if b.Target.Kind == restic.Disk && do != DoLook {
		at, mine, err := s.cfg.Volumes.Mount(ctx, b.Target.UUID)
		if err != nil {
			code := codeShut // it stays so until somebody looks after the disk
			if errors.Is(err, udisk.ErrNoDisk) {
				code = codeDisk
			}
			return give(coded{Code: code, Detail: err.Error()})
		}
		j.req.At, j.mine, j.req.Mounted = at, mine, mine
	}
	file := filepath.Join(s.cfg.Dir, "work-"+strconv.FormatInt(now.UnixMilli(), 10)+".json")
	s.mu.Lock()
	j.file = file
	s.mu.Unlock()
	if err := proof.WriteJSON(file, j.req); err != nil {
		s.unmount(ctx, j)
		return give(err)
	}
	go func() {
		// Not ended with hearthd: adopt finds it again.
		_, err := s.cfg.Run(context.WithoutCancel(ctx), pkgs.Job{Desc: "Back up files", Path: s.cfg.Exe, Argv: []string{"hearthd", "backup-work", j.file}, Dir: s.cfg.Dir, Background: true, MaxMemory: workMemory, Stop: true, Wait: maxRun})
		s.finish(context.WithoutCancel(ctx), j, err)
	}()
	s.cfg.Changed()
	return nil
}

const (
	maxRun = 7 * 24 * time.Hour // the first run to a slow cloud
	poll   = 2 * time.Second
)

// adopt finds the worker that hearthd left behind when it ended, waits for it
// and takes its answer.
func (s *Service) adopt(ctx context.Context) {
	names, _ := filepath.Glob(filepath.Join(s.cfg.Dir, "work-*.json"))
	slices.Sort(names)
	for i, file := range names {
		if !requestRe.MatchString(filepath.Base(file)) {
			continue
		}
		var req Request
		if proof.ReadJSON(file, &req) != nil {
			_ = os.Remove(file)
			continue
		}
		fi, err := os.Stat(file)
		if err != nil {
			continue
		}
		j := &job{req: req, file: file, since: fi.ModTime(), mine: req.Mounted}
		if i == len(names)-1 && !exists(answerFile(file)) && s.locked() {
			s.mu.Lock()
			s.job = j
			s.mu.Unlock()
			s.cfg.Changed()
			for s.locked() {
				select {
				case <-ctx.Done():
					return // it goes on without us again
				case <-time.After(poll):
				}
			}
		}
		s.finish(ctx, j, errCut)
	}
}

var errCut = coded{Code: codeCut, Detail: ""}

// locked reports whether a worker runs.
func (s *Service) locked() bool {
	f, err := os.OpenFile(filepath.Join(s.cfg.Dir, lockFile), os.O_RDWR|unix.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	return errors.Is(unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB), unix.EWOULDBLOCK) // #nosec G115 -- a descriptor
}

func (s *Service) unmount(ctx context.Context, j *job) {
	if !j.mine {
		return
	}
	if err := s.cfg.Volumes.Unmount(ctx, j.req.Plan.Target.UUID); err != nil {
		s.cfg.Log.Warn("backups: the disk stays mounted", "err", err)
	}
}

// finish takes a worker's answer. err is how its unit ended.
func (s *Service) finish(ctx context.Context, j *job, err error) {
	var a Answer
	if rerr := proof.ReadJSON(answerFile(j.file), &a); rerr != nil {
		switch {
		case errors.Is(err, context.Canceled):
			a = Answer{Code: string(restic.Stopped)}
		case err != nil && !errors.Is(err, errCut):
			a = Answer{Code: codeOther, Detail: err.Error()}
		default:
			a = Answer{Code: codeCut}
		}
	}
	s.unmount(ctx, j)
	for _, f := range []string{j.file, progressFile(j.file), answerFile(j.file), stopFile(j.file)} {
		if rerr := os.Remove(f); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			s.cfg.Log.Warn("backups: a job's file stays", "err", rerr)
		}
	}
	id, now := j.req.Plan.ID, s.cfg.Now()
	if a.Look != nil && id != "" {
		if werr := proof.WriteJSON(s.lookFile(id), a.Look); werr != nil {
			s.cfg.Log.Warn("backups: a look could not be kept", "err", werr)
		}
	}
	if err := s.record(ctx, j, &a, now); err != nil && !errors.Is(err, errGone) {
		s.cfg.Log.Error("backups: a result could not be stored", "err", err)
	}
	s.mu.Lock()
	if s.job == j {
		s.job = nil
	}
	last := Job{Do: j.req.Do, Backup: id, Since: j.since.UnixMilli(), Answer: &a, Ask: j.req.Ask}
	if j.req.Do == DoSize && a.Code == "" {
		last.Sized = newID()
		clear(s.asks) // the page restores the last one it asked about
		s.asks[last.Sized] = j.req.Ask
	}
	delete(s.last, id+" "+DoPeek) // it may be a large picture
	s.last[id+" "+j.req.Do] = last
	s.mu.Unlock()
	s.cfg.Changed()
	s.poke()
}

func (s *Service) record(ctx context.Context, j *job, a *Answer, now time.Time) error {
	b, err := s.one(ctx, j.req.Plan.ID)
	if err != nil {
		return err
	}
	switch j.req.Do {
	case DoInit:
		if a.Code != "" {
			return nil
		}
		b.ReadyAt = now.UnixMilli()
		return s.put(ctx, b)
	case DoRun:
	case DoTest:
		return s.recordTests(ctx, b, j, a, now)
	default:
		return nil
	}
	r := a.Run
	if r == nil {
		r = &Run{Plan: b.ID, Started: j.since.UnixMilli(), Ended: now.UnixMilli(), Result: Failed, Code: a.Code, Detail: a.Detail, Unread: []restic.Unread{}}
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := s.cfg.DB.AddFileBackupRun(ctx, store.FileBackupRun{Backup: b.ID, Started: r.Started, Result: r.Result, Data: string(data)}); err != nil {
		return err
	}
	s.tell(ctx, b, r)
	return nil
}

// tell notifies about a run that needs the user.
func (s *Service) tell(ctx context.Context, b *Backup, r *Run) {
	switch {
	case r.Unusual:
		s.cfg.Notify(ctx, "Far more files changed than usual", fmt.Sprintf("The backup %q found %d changed and %d deleted files. It keeps all older runs until you have looked at it in Hearth, Backups.", b.Name, r.Changed, r.Gone), "critical")
	case r.Result == Failed && !soft(r.Code) && (len(b.Runs) == 0 || b.Runs[0].Result != Failed || b.Runs[0].Code != r.Code):
		s.cfg.Notify(ctx, "A backup did not work", fmt.Sprintf("The backup %q was not made. Open Hearth, Backups, to see why.", b.Name), "warning")
	}
}

// recordTests stores what a round of tests found. Those that it did not come
// to did not run.
func (s *Service) recordTests(ctx context.Context, b *Backup, j *job, a *Answer, now time.Time) error {
	if a.Tests == nil {
		for _, t := range j.req.Tests {
			t.Skip(a.Code, a.Detail, j.since, now)
			if t.Kind == proof.Rehearsal && exists(j.req.Ask.Dir) {
				t.Dir = j.req.Ask.Dir // cut off: what it wrote is still there
			}
			a.Tests = append(a.Tests, t)
		}
	}
	for _, t := range a.Tests {
		data, err := json.Marshal(t)
		if err != nil {
			return err
		}
		if err := s.cfg.DB.AddFileBackupTest(ctx, store.FileBackupTest{Backup: b.ID, Kind: t.Kind, Started: t.Started, Result: t.Result, Data: string(data)}); err != nil {
			return err
		}
		if before := b.Tests.Latest(t.Kind, false); t.Result == Failed && (before == nil || before.Result != Failed || before.Code != t.Code) {
			s.cfg.Notify(ctx, "A backup did not pass its test", testText(b, t), "critical")
		}
	}
	return nil
}

// testText says which file, from which run, and what to do.
func testText(b *Backup, t Test) string {
	switch {
	case t.Code == string(restic.Password):
		return fmt.Sprintf("The password that Hearth keeps does not open the backup %q. Look at your recovery kit, then set the backup up again in Hearth, Backups.", b.Name)
	case t.Code == string(restic.NoRepo):
		return fmt.Sprintf("The backup %q is not at its place any more. Look for it, or start a new one in Hearth, Backups.", b.Name)
	}
	what := "Some of what it stored cannot be read any more."
	if len(t.Bad) > 0 {
		what = fmt.Sprintf("%q from the run of %s did not come back as it was", t.Bad[0].Path, stamp(t.Bad[0].Run).Format("2006-01-02 15:04"))
		if t.BadN > 1 {
			what += fmt.Sprintf(", nor did %d others", t.BadN-1)
		}
		what += "."
	}
	return fmt.Sprintf("The backup %q is damaged. %s Open Hearth, Backups, and repair it while your files are still on this machine.", b.Name, what)
}

func (s *Service) poke() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Stop asks the running job to end. What a run has stored so far is used
// again by the next one.
func (s *Service) Stop() error {
	s.mu.Lock()
	j := s.job
	s.mu.Unlock()
	if j == nil || j.file == "" {
		return errNoJob
	}
	return proof.WriteJSON(stopFile(j.file), true)
}

var errNoJob = errors.New("nothing is running")

const lookEvery = time.Minute

// Watch runs backups when it is time, until ctx ends.
func (s *Service) Watch(ctx context.Context) {
	s.adopt(ctx)
	go s.plugged(ctx)
	tick := time.NewTicker(lookEvery)
	defer tick.Stop()
	late := map[string]bool{}
	for {
		s.round(ctx, late)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.kick:
		}
	}
}

// plugged wakes the loop when a disk appears. It asks udisks for nothing
// while no backup needs that.
func (s *Service) plugged(ctx context.Context) {
	for ctx.Err() == nil {
		l, err := s.all(ctx)
		if err == nil && slices.ContainsFunc(l, func(b Backup) bool { return b.Target.Kind == restic.Disk }) {
			if err := s.cfg.Volumes.Watch(ctx, s.kick); err != nil && ctx.Err() == nil {
				s.cfg.Log.Debug("backups: watch for disks", "err", err)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(lookEvery):
		}
	}
}

// round starts the backup that has waited longest, and tells once when one is
// long overdue.
func (s *Service) round(ctx context.Context, late map[string]bool) {
	l, err := s.all(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.cfg.Log.Warn("backups: list", "err", err)
		}
		return
	}
	now := s.cfg.Now()
	var due []*Backup
	for i := range l {
		b := &l[i]
		bad := slices.ContainsFunc(b.troubles(now, nil), func(t Trouble) bool { return t.Kind == "overdue" || t.Kind == "failed" && t.Severity == "crit" })
		if bad && !late[b.ID] {
			s.cfg.Notify(ctx, "A backup is overdue", fmt.Sprintf("The backup %q has not worked since %s.", b.Name, stamp(max(b.LastOK, b.KitAt)).Format("2006-01-02")), "critical")
		}
		late[b.ID] = bad
		if t := b.next(now); !t.IsZero() && !t.After(now) {
			due = append(due, b)
		}
	}
	if s.running() != nil {
		return
	}
	if len(due) == 0 {
		s.proveRound(ctx, l, now)
		return
	}
	slices.SortFunc(due, func(a, b *Backup) int { return cmp.Compare(a.LastOK, b.LastOK) })
	var disks []udisk.Volume
	if slices.ContainsFunc(due, func(b *Backup) bool { return b.Target.Kind == restic.Disk }) {
		disks = s.disks(ctx)
	}
	for _, b := range due {
		if s.waits(ctx, b, disks) != "" {
			continue
		}
		if err := s.begin(ctx, b, DoRun); err == nil {
			return
		} else if !errors.Is(err, errBusy) {
			s.cfg.Log.Warn("backups: a run did not start", "err", err)
			// It counts as a try, so that it is not tried every minute.
			f := failed(err)
			_ = s.record(ctx, &job{req: Request{Do: DoRun, Plan: b.Plan}, since: now}, &f, now)
		}
	}
}

// proveRound starts the tests that are due, when no run is.
func (s *Service) proveRound(ctx context.Context, l []Backup, now time.Time) {
	for i := range l {
		b := &l[i]
		due := b.tests(now, false)
		if len(due) == 0 {
			continue
		}
		var disks []udisk.Volume
		if b.Target.Kind == restic.Disk {
			disks = s.disks(ctx)
		}
		if s.waits(ctx, b, disks) != "" {
			continue
		}
		err := s.begin(ctx, b, DoTest, func(r *Request) { r.Tests = due })
		if err == nil || errors.Is(err, errBusy) {
			return
		}
		s.cfg.Log.Warn("backups: the tests did not start", "err", err)
		f := failed(err)
		_ = s.recordTests(ctx, b, &job{req: Request{Do: DoTest, Plan: b.Plan, Tests: due}, since: now}, &f, now)
	}
}
