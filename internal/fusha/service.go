package fusha

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/discovery"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/catalog"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Topic is the WebSocket topic of the scan in progress.
const Topic = "fusha"

const (
	pollEvery    = 500 * time.Millisecond
	scanLimit    = 2 * time.Hour
	keepSnapshot = 2 * time.Minute // in memory, after it was last looked at
	keepScans    = 30 * 24 * time.Hour
	settingsKey  = "fusha.settings"
)

// Errors the API turns into answers of their own.
var (
	ErrBusy    = errors.New("a scan is already running")
	ErrBadRoot = errors.New("the folder must be your home or a folder in it, or for the whole disk a mount")
	ErrNoScan  = errors.New("there is no such scan")
)

// Mount is a file system and its size.
type Mount struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Used int64  `json:"used"`
	Free int64  `json:"free"`
	// FullDays is when it is full at the current pace; 0 if not known.
	FullDays int `json:"full_days,omitempty"`
}

// Config configures a Service.
type Config struct {
	DB   *store.DB
	Dir  string // the module's folder, in hearthd's data folder
	Home string
	Exe  string // hearthd itself
	// Trash is the home's trash folder; "": the usual one. Own are Hearth's
	// own folders, never touched.
	Trash string
	Own   []string
	Run   func(ctx context.Context, j pkgs.Job) (string, error)
	Pub   interface {
		Publish(topic string, data any) error
	}
	// Mounts are the real file systems, with their forecast.
	Mounts func(ctx context.Context) []Mount
	Broker Broker
	// Events are package and container changes, newest first; nil: none.
	Events func(ctx context.Context, from, to time.Time) []Event
	// Metered says whether the network counts its data; nil: never.
	Metered func(ctx context.Context) bool
	// Unused lists what Flatpak and snapd no longer need, RemoveUnused
	// removes one; Packages are for the Packages page to remove. nil: none.
	Unused       func(ctx context.Context) []discovery.Unused
	RemoveUnused func(ctx context.Context, u discovery.Unused) error
	Packages     func(ctx context.Context) []Package
	// Folders of the system; "": the usual ones.
	Archives, Journal, Cores, Docker string
	// Path is where the user's programs are; nil: none are run.
	Path   func() []string
	Getenv func(string) string
	Now    func() time.Time
	Log    *slog.Logger
}

// Service runs scans and answers the API.
type Service struct {
	cfg     Config
	entries []catalog.Entry

	mu      sync.Mutex
	running *Scan // a copy goes out
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	grants  map[string]grant // tokens given out
	builds  map[int64]string // rebuilds by project

	life    context.Context // ends with Close
	stop    context.CancelFunc
	working sync.Mutex   // held while something is moved or deleted
	atWork  atomic.Int64 // the plan being run

	snapMu sync.Mutex
	snapID int64
	snap   *tree
	drop   *time.Timer
}

// Scan is one row of fusha_scans, as the API shows it.
type Scan struct {
	ID       int64  `json:"id"`
	Scope    string `json:"scope"`
	Root     string `json:"root"`
	Status   string `json:"status"`
	Files    int64  `json:"files"`
	Dirs     int64  `json:"dirs"`
	Bytes    int64  `json:"bytes"`
	Errors   int64  `json:"errors"`
	Started  string `json:"started"`
	Finished string `json:"finished,omitempty"`
	// Reason is why it failed: not_member, no_broker, refused or failed.
	Reason string `json:"reason,omitempty"`
}

// Settings are the owner's choices.
type Settings struct {
	HoldDays    int      `json:"hold_days"`
	ProjectDays int      `json:"project_days"`
	LargeMB     int      `json:"large_mb"`
	Nightly     bool     `json:"nightly"`
	AutoHold    bool     `json:"auto_hold"`
	ShowMetered bool     `json:"show_metered"`
	AptMode     string   `json:"apt_mode"`     // clean, or autoclean for what can no longer be downloaded
	JournalMB   int      `json:"journal_mb"`   // what stays of the journal
	JournalDays int      `json:"journal_days"` // or its last days; 0: by size
	CoreDays    int      `json:"core_days"`    // core dumps older than this may go
	DockerDays  int      `json:"docker_days"`  // images, stopped containers and build cache unused for this
	TrashDays   int      `json:"trash_days"`   // and what is longer in the trash; 0: all of it
	Exclude     []string `json:"exclude"`
}

func defaults() Settings {
	return Settings{HoldDays: 3, ProjectDays: 14, LargeMB: 500, AptMode: "clean", JournalMB: 500, CoreDays: 7, DockerDays: 30, TrashDays: 30, Exclude: []string{}}
}

func (s Settings) check() error {
	switch {
	case s.HoldDays < 1 || s.HoldDays > 30:
		return errors.New("hold_days must be 1 to 30")
	case s.ProjectDays < 1 || s.ProjectDays > 365:
		return errors.New("project_days must be 1 to 365")
	case s.LargeMB < 10 || s.LargeMB > 100_000:
		return errors.New("large_mb must be 10 to 100000")
	case (broker.AptCleanParams{Mode: s.AptMode}).Check() != nil:
		return errors.New("apt_mode must be clean or autoclean")
	case s.JournalMB < broker.MinJournalMB || s.JournalMB > broker.MaxJournalMB:
		return errors.New("journal_mb must be 100 to 4096")
	case s.DockerDays < 0 || s.DockerDays > 3650:
		return errors.New("docker_days must be 0 to 3650")
	case s.JournalDays != 0 && (s.JournalDays < broker.MinJournalDays || s.JournalDays > broker.MaxJournalDays):
		return errors.New("journal_days must be 0, or 7 to 3650")
	case s.CoreDays < broker.MinCoreDays || s.CoreDays > broker.MaxCoreDays:
		return errors.New("core_days must be 1 to 3650")
	case s.TrashDays < 0 || s.TrashDays > 3650:
		return errors.New("trash_days must be 0 to 3650")
	case len(s.Exclude) > 50:
		return errors.New("at most 50 folders can be left out")
	}
	for _, p := range s.Exclude {
		if !cleanPath(p) {
			return errors.New("folders to leave out must be clean absolute paths")
		}
	}
	return nil
}

func cleanPath(p string) bool { return clean.CleanPath(p) }

// New returns a Service. A scan that was cut short by a restart is failed.
func New(ctx context.Context, cfg Config) (*Service, error) {
	entries, err := catalog.Load()
	if err != nil {
		return nil, err
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	for _, d := range []struct {
		to    *string
		usual string
	}{{&cfg.Archives, broker.AptArchives}, {&cfg.Journal, "/var/log/journal"}, {&cfg.Cores, broker.CoreDumps}, {&cfg.Docker, defaultDocker}} {
		if *d.to == "" {
			*d.to = d.usual
		}
	}
	if cfg.Getenv == nil {
		cfg.Getenv = os.Getenv
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if real, err := filepath.EvalSymlinks(cfg.Home); err == nil {
		cfg.Home = real
	}
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	if _, err := cfg.DB.ExecContext(ctx, `UPDATE fusha_scans SET status = 'failed', finished_at = started_at WHERE status = 'running'`); err != nil {
		return nil, err
	}
	if cfg.Trash == "" {
		cfg.Trash = filepath.Join(cfg.Home, ".local/share/Trash")
	}
	cfg.Own = append(slices.Clone(cfg.Own), cfg.Dir)
	s := &Service{cfg: cfg, entries: entries, grants: map[string]grant{}, builds: map[int64]string{}}
	s.life, s.stop = context.WithCancel(context.WithoutCancel(ctx))
	return s, nil
}

// Close stops the scan or cleanup in progress and waits for it.
func (s *Service) Close() {
	s.stop()
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// Settings reads the owner's choices.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	out := defaults()
	raw, ok, err := s.cfg.DB.Setting(ctx, settingsKey)
	if err != nil || !ok {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.check() != nil {
		return defaults(), nil //nolint:nilerr // a damaged value counts as none
	}
	if out.Exclude == nil {
		out.Exclude = []string{}
	}
	return out, nil
}

// SaveSettings checks and keeps them.
func (s *Service) SaveSettings(ctx context.Context, v Settings) error {
	if err := v.check(); err != nil {
		return err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := s.cfg.DB.SetSetting(ctx, settingsKey, raw); err != nil {
		return err
	}
	return s.lookAgain(ctx)
}

// StartScan starts a scan and returns at once. Scope user is root, a folder
// in the home ("" is the home); scope system is a whole mount, which the
// broker measures after polkit has asked for the password.
func (s *Service) StartScan(ctx context.Context, scope, root string) (Scan, error) {
	if scope == "system" {
		if s.cfg.Broker == nil || !slices.ContainsFunc(s.mounts(ctx), func(m Mount) bool { return m.Path == root }) {
			return Scan{}, ErrBadRoot
		}
	} else {
		if root == "" {
			root = s.cfg.Home
		}
		real, err := filepath.EvalSymlinks(root)
		if err != nil || real != root || !cleanPath(root) || root != s.cfg.Home && !strings.HasPrefix(root, s.cfg.Home+"/") {
			return Scan{}, ErrBadRoot
		}
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return Scan{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running != nil {
		return Scan{}, ErrBusy
	}
	sc := Scan{Scope: scope, Root: root, Status: "running", Started: s.cfg.Now().UTC().Format(iso)}
	res, err := s.cfg.DB.ExecContext(ctx, `INSERT INTO fusha_scans (scope, root_path, started_at, status) VALUES (?, ?, ?, 'running')`, sc.Scope, sc.Root, sc.Started)
	if err != nil {
		return Scan{}, err
	}
	if sc.ID, err = res.LastInsertId(); err != nil {
		return Scan{}, err
	}
	run, cancel := context.WithTimeout(context.WithoutCancel(ctx), scanLimit)
	copied := sc
	s.running, s.cancel = &copied, cancel
	s.wg.Go(func() {
		defer cancel()
		s.scan(run, sc, set)
	})
	return sc, nil
}

// CancelScan stops the scan with this ID.
func (s *Service) CancelScan(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil || s.running.ID != id {
		return ErrNoScan
	}
	s.cancel()
	return nil
}

// Running is the scan in progress, or nil.
func (s *Service) Running() *Scan {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == nil {
		return nil
	}
	c := *s.running
	return &c
}

func (s *Service) request(id int64) string {
	return filepath.Join(s.cfg.Dir, fmt.Sprintf("scan-%d.json", id))
}

// scanHome runs the worker and follows its progress.
func (s *Service) scanHome(ctx context.Context, sc *Scan, req string, set Settings) error {
	err := writeJSON(req, scanRequest{Root: sc.Root, Home: s.cfg.Home, Exclude: set.Exclude})
	if err == nil {
		done := make(chan error, 1)
		go func() {
			_, err := s.cfg.Run(ctx, pkgs.Job{Desc: "Measure disk space", Path: s.cfg.Exe, Argv: []string{"hearthd", "fusha-scan", req},
				Background: true, MaxMemory: scanMemory, Stop: true})
			done <- err
		}()
		tick := time.NewTicker(pollEvery)
	follow:
		for {
			select {
			case err = <-done:
				break follow
			case <-tick.C:
				s.follow(sc, req)
			}
		}
		tick.Stop()
	}
	return err
}

// scan measures and stores what was found.
func (s *Service) scan(ctx context.Context, sc Scan, set Settings) {
	req := s.request(sc.ID)
	var err error
	if sc.Scope == "system" {
		err = s.scanMount(ctx, &sc, req)
	} else {
		err = s.scanHome(ctx, &sc, req, set)
	}
	cancelled := errors.Is(ctx.Err(), context.Canceled)
	// The end is recorded even when the scan was stopped.
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	p := s.follow(&sc, req)
	sc.Status, sc.Finished = "done", s.cfg.Now().UTC().Format(iso)
	switch {
	case cancelled:
		sc.Status = "cancelled"
	case err != nil:
		sc.Status = "failed"
	default:
		err = s.record(ctx, end, sc, p, set)
		if err != nil {
			sc.Status = "failed"
		}
	}
	if sc.Status == "failed" {
		sc.Reason = reason(err)
	}
	if sc.Status != "done" {
		if err != nil && !cancelled {
			s.cfg.Log.Warn("fusha: the scan failed", "err", err, "worker", p.Error)
		}
		_ = os.Remove(snapFile(req))
		if _, err := s.cfg.DB.ExecContext(end, `UPDATE fusha_scans SET status = ?, finished_at = ? WHERE id = ?`, sc.Status, sc.Finished, sc.ID); err != nil {
			s.cfg.Log.Warn("fusha: the scan's end was not stored", "err", err)
		}
	}
	_ = os.Remove(req)
	_ = os.Remove(progressFile(req))
	s.mu.Lock()
	s.running, s.cancel = nil, nil
	s.mu.Unlock()
	s.publish(sc)
}

// follow reads the worker's progress into sc and passes it on.
func (s *Service) follow(sc *Scan, req string) progress {
	var p progress
	if err := readJSON(progressFile(req), &p); err != nil {
		return p
	}
	s.advance(sc, p.Totals)
	return p
}

func (s *Service) advance(sc *Scan, p scan.Totals) {
	sc.Files, sc.Dirs, sc.Bytes, sc.Errors = p.Files, p.Dirs, p.Bytes, p.Errors
	s.mu.Lock()
	if s.running != nil {
		c := *sc
		s.running = &c
	}
	s.mu.Unlock()
	s.publish(*sc)
}

func (s *Service) publish(sc Scan) {
	if s.cfg.Pub != nil {
		_ = s.cfg.Pub.Publish(Topic, sc)
	}
}

// record looks at what a scan found, while ctx lasts, and stores it with the
// scan in one transaction. It removes what the new scan replaces.
func (s *Service) record(look, ctx context.Context, sc Scan, p progress, set Settings) error { //nolint:revive // look may be cancelled, ctx not
	snap, err := s.read(sc.ID)
	if err != nil {
		return err
	}
	if snap.Root != sc.Root {
		return errors.New("the snapshot is of another folder")
	}
	sc.Files, sc.Dirs, sc.Bytes, sc.Errors = snap.Totals.Files, snap.Totals.Dirs, snap.Totals.Bytes, snap.Totals.Errors
	var found []Finding
	var projects []Project
	if sc.Scope == "user" {
		found = s.find(snap, set)
	}
	home := sc.Scope == "user" && sc.Root == s.cfg.Home
	if home {
		var made []Finding
		if projects, made, err = s.projects(look, snap); err != nil {
			return err
		}
		found = append(found, made...)
		if made, err = s.caches(look, snap); err != nil {
			return err
		}
		found = append(append(found, made...), append(s.junk(look, set), s.dockers(look, set)...)...)
	}
	disk := figures{used: p.DFUsed}
	if sc.Scope == "system" {
		disk = s.figures(look, sc.Root)
	}
	tx, err := s.cfg.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE fusha_scans SET status = 'done', finished_at = ?, files = ?, dirs = ?, bytes_alloc = ?, errors = ?, df_used = ?, df_reserved = ?, ghost_bytes = ?, snapshots = ?, root_dev = ?, snapshot_file = ? WHERE id = ?`,
		sc.Finished, sc.Files, sc.Dirs, sc.Bytes, sc.Errors, disk.used, disk.reserved, disk.ghost, disk.snapshots, int64(snap.Dev), filepath.Base(snapFile(s.request(sc.ID))), sc.ID); err != nil { // #nosec G115 -- a device number, kept bit for bit
		return err
	}
	if home {
		if err := s.keepProjects(ctx, tx, sc.ID, projects, found); err != nil {
			return err
		}
	}
	for _, f := range found {
		if err := insertFinding(ctx, tx, sc.ID, f); err != nil {
			return err
		}
	}
	if sc.Scope == "user" {
		if err := s.keepKinds(ctx, tx, snap); err != nil {
			return err
		}
	}
	gone, err := outdated(ctx, tx, s.cfg.Now().Add(-keepScans))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, id := range gone {
		_ = os.Remove(snapFile(s.request(id)))
	}
	return nil
}

// outdated deletes old scans, and returns those whose snapshot is not needed
// any more: only the newest of each folder keeps one.
func outdated(ctx context.Context, tx *sql.Tx, before time.Time) ([]int64, error) {
	const older = `EXISTS (SELECT 1 FROM fusha_scans n WHERE n.root_path = s.root_path AND n.scope = s.scope AND n.status = 'done' AND n.id > s.id)`
	rows, err := tx.QueryContext(ctx, `SELECT id FROM fusha_scans s WHERE snapshot_file != '' AND `+older) // #nosec G202 -- a constant
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE fusha_scans AS s SET snapshot_file = '' WHERE snapshot_file != '' AND `+older); err != nil { // #nosec G202 -- a constant
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM fusha_scans AS s WHERE started_at < ? AND status != 'running' AND (status != 'done' OR `+older+`)`, before.UTC().Format(iso)) // #nosec G202 -- a constant
	return out, err
}

// lastScan is the newest finished scan of the home; ok is false for none.
func (s *Service) lastScan(ctx context.Context) (sc Scan, dfUsed int64, ok bool, err error) {
	err = s.cfg.DB.QueryRowContext(ctx, `SELECT id, scope, root_path, status, files, dirs, bytes_alloc, errors, started_at, finished_at, df_used
		FROM fusha_scans WHERE scope = 'user' AND root_path = ? AND status = 'done' ORDER BY id DESC LIMIT 1`, s.cfg.Home).
		Scan(&sc.ID, &sc.Scope, &sc.Root, &sc.Status, &sc.Files, &sc.Dirs, &sc.Bytes, &sc.Errors, &sc.Started, &sc.Finished, &dfUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return sc, 0, false, nil
	}
	return sc, dfUsed, err == nil, err
}

func (s *Service) read(id int64) (*scan.Snapshot, error) {
	f, err := os.OpenFile(snapFile(s.request(id)), os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return scan.Decode(f)
}

// tree is a snapshot ready to be asked for a folder's children.
type tree struct {
	*scan.Snapshot
	kids   [][]int32 // largest first
	labels map[int32]string
}

// open reads a scan's snapshot, or takes the one in memory. It is dropped
// some time after the last look: hearthd stays small.
func (s *Service) open(ctx context.Context, id int64) (*tree, error) {
	s.snapMu.Lock()
	defer s.snapMu.Unlock()
	if s.snap == nil || s.snapID != id {
		var name string
		err := s.cfg.DB.QueryRowContext(ctx, `SELECT snapshot_file FROM fusha_scans WHERE id = ? AND status = 'done'`, id).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) || err == nil && name == "" {
			return nil, ErrNoScan
		}
		if err != nil {
			return nil, err
		}
		s.snap = nil // before the new one is read
		snap, err := s.read(id)
		if err != nil {
			return nil, err
		}
		set, err := s.Settings(ctx)
		if err != nil {
			return nil, err
		}
		s.snap, s.snapID = s.index(snap, set), id
	}
	if s.drop != nil {
		s.drop.Stop()
	}
	s.drop = time.AfterFunc(keepSnapshot, func() {
		s.snapMu.Lock()
		s.snap, s.snapID = nil, 0
		s.snapMu.Unlock()
		debug.FreeOSMemory()
	})
	return s.snap, nil
}

func (s *Service) index(snap *scan.Snapshot, set Settings) *tree {
	t := &tree{Snapshot: snap, kids: make([][]int32, len(snap.Nodes)), labels: map[int32]string{}}
	for i := 1; i < len(snap.Nodes); i++ {
		p := snap.Nodes[i].Parent
		t.kids[p] = append(t.kids[p], int32(i)) // #nosec G115 -- the decoder bounds the count
	}
	for _, k := range t.kids {
		slices.SortStableFunc(k, func(a, b int32) int { return int(max(-1, min(1, snap.Nodes[b].Bytes-snap.Nodes[a].Bytes))) })
	}
	cached := map[string]string{}
	for _, c := range cachePaths(s.entries, s.cfg.Home, s.cfg.Getenv) {
		cached[c.path] = string(c.entry.Label)
	}
	for _, u := range snap.Units {
		if r, ok := scan.FindRule(u.Rule); ok {
			t.labels[u.Node] = r.Label
		} else if l := cached[snap.Path(u.Node)]; l != "" {
			t.labels[u.Node] = l
		}
	}
	for _, i := range largeFiles(snap, s.cfg.Home, set) {
		t.labels[i] = string(catalog.Restorable)
	}
	return t
}
