package fusha

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/collect"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/ghost"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/system"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

// Broker is what the whole-disk view needs from the broker.
type Broker interface {
	Call(ctx context.Context, method string, params, out any) error
	Stream(ctx context.Context, method string, params any, fn func(json.RawMessage) error) error
}

// Event is something on the Change timeline that may have filled the disk.
type Event struct {
	At     string `json:"at"`
	Source string `json:"source"` // packages or containers
	N      int    `json:"n"`      // how many that day
	Title  string `json:"title"`  // the first one's name
}

const (
	usedCategory = "used" // df's figure, next to the kinds of the user's scan
	keepGrowth   = 400    // days
	tickEvery    = 15 * time.Minute
	nightlyHour  = 3
	leastGrowth  = 1_000_000
)

// scanMount asks the broker to measure a mount, and keeps its snapshot.
func (s *Service) scanMount(ctx context.Context, sc *Scan, req string) error {
	got := false
	err := s.cfg.Broker.Stream(ctx, "space.scan_mount", broker.ScanMountParams{Mount: sc.Root, Depth: system.MaxDepth}, func(raw json.RawMessage) error {
		var item broker.ScanMountItem
		if err := json.Unmarshal(raw, &item); err != nil {
			return err
		}
		if item.Progress != nil {
			s.advance(sc, *item.Progress)
		}
		if item.Snapshot != nil {
			got = true
			return os.WriteFile(snapFile(req), item.Snapshot, 0o600)
		}
		return nil
	})
	if err == nil && !got {
		err = errors.New("the broker sent no snapshot")
	}
	return err
}

// reason is why a scan failed, as a code the page has words for.
func reason(err error) string {
	var be *broker.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, broker.ErrNotMember):
		return "not_member"
	case errors.Is(err, broker.ErrUnavailable):
		return "no_broker"
	case errors.As(err, &be) && be.Code == broker.CodeUnauthorized:
		return "refused"
	}
	return "failed"
}

// Ghosts lists deleted files that are still open: the user's own programs,
// or with all everybody's, which asks for the password.
func (s *Service) Ghosts(ctx context.Context, all bool) (ghost.List, error) {
	var out ghost.List
	if all {
		return out, s.cfg.Broker.Call(ctx, "space.deleted_open_files", nil, &out)
	}
	// hearthd's own sandbox hides other programs' files from it.
	text, err := s.cfg.Run(ctx, pkgs.Job{Desc: "Find deleted files that are still open", Path: s.cfg.Exe, Argv: []string{"hearthd", "fusha-ghost"},
		Background: true, MaxMemory: 100 << 20, Stop: true})
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal([]byte(text), &out)
}

// GhostWorker is "hearthd fusha-ghost".
func GhostWorker() error {
	list, err := ghost.Find("/proc")
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(list)
}

// GhostRow is a deleted file as the page shows it.
type GhostRow struct {
	PID       int    `json:"pid"`
	Name      string `json:"name"`
	Unit      string `json:"unit,omitempty"`
	UserUnit  bool   `json:"user_unit,omitempty"`
	Container string `json:"container,omitempty"`
	Path      string `json:"path"`
	Bytes     int64  `json:"bytes"`
}

func ghostRows(l ghost.List) []GhostRow {
	out := make([]GhostRow, 0, len(l.Files))
	for _, f := range l.Files {
		r := GhostRow{PID: f.PID, Name: f.Name, Path: f.Path, Bytes: f.Bytes}
		switch id, kind, _, unit := collect.GroupOf(f.Cgroup, f.Name); kind {
		case collect.KindContainer:
			r.Container = strings.TrimPrefix(id, "container:")
		case collect.KindService, collect.KindUserService:
			if strings.HasSuffix(unit, ".service") {
				r.Unit, r.UserUnit = unit, kind == collect.KindUserService
			}
		}
		out = append(out, r)
	}
	return out
}

// Gap says where df's figure goes.
type Gap struct {
	Scanned   int64 `json:"scanned"`
	Reserved  int64 `json:"reserved"`
	Ghost     int64 `json:"ghost"`
	Other     int64 `json:"other"`
	Snapshots bool  `json:"snapshots"`
}

func gapOf(scanned, used, reserved, ghosts int64, snapshots bool) *Gap {
	ghosts = min(ghosts, max(0, used-scanned))
	return &Gap{Scanned: scanned, Reserved: reserved, Ghost: ghosts, Other: max(0, used-scanned-ghosts), Snapshots: snapshots}
}

// usage asks a file system how full it is.
func usage(path string) (used, reserved int64) {
	var fs unix.Statfs_t
	if unix.Statfs(path, &fs) != nil {
		return 0, 0
	}
	return int64(fs.Blocks-fs.Bfree) * fs.Bsize, int64(fs.Bfree-fs.Bavail) * fs.Bsize // #nosec G115 -- a disk's size
}

// hasSnapshots says whether snapper or Timeshift keeps Btrfs snapshots there.
func hasSnapshots(mount string) bool {
	var fs unix.Statfs_t
	if unix.Statfs(mount, &fs) != nil || int64(fs.Type) != unix.BTRFS_SUPER_MAGIC { //nolint:unconvert // 32 bits on some machines
		return false
	}
	return keepsSnapshots(mount, "/etc")
}

func keepsSnapshots(mount, etc string) bool {
	for _, p := range []string{filepath.Join(mount, ".snapshots"), filepath.Join(mount, "timeshift-btrfs"), filepath.Join(etc, "timeshift/timeshift.json")} {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

// figures are what a scan of a whole disk found besides its snapshot.
type figures struct {
	used, reserved, ghost int64
	snapshots             bool
}

func (s *Service) figures(ctx context.Context, root string) figures {
	var out figures
	out.used, out.reserved = usage(root)
	out.snapshots = hasSnapshots(root)
	l, err := s.Ghosts(ctx, true) // the password given for the scan still counts
	if err != nil {
		s.cfg.Log.Warn("fusha: deleted files were not counted", "err", err)
		return out
	}
	var st unix.Stat_t
	if unix.Lstat(root, &st) == nil {
		out.ghost = l.ByDev[st.Dev]
	}
	return out
}

// systemScan is a mount's newest whole scan and its gap.
func (s *Service) systemScan(ctx context.Context, mount string) (*Scan, *Gap, error) {
	var sc Scan
	var used, reserved, held int64
	var snapshots bool
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT id, scope, root_path, status, files, dirs, bytes_alloc, errors, started_at, finished_at, df_used, df_reserved, ghost_bytes, snapshots
		FROM fusha_scans WHERE scope = 'system' AND root_path = ? AND status = 'done' ORDER BY id DESC LIMIT 1`, mount).
		Scan(&sc.ID, &sc.Scope, &sc.Root, &sc.Status, &sc.Files, &sc.Dirs, &sc.Bytes, &sc.Errors, &sc.Started, &sc.Finished, &used, &reserved, &held, &snapshots)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return &sc, gapOf(sc.Bytes, used, reserved, held, snapshots), nil
}

// mountOf is the mount a path is on.
func mountOf(mounts []Mount, path string) string {
	best := ""
	for _, m := range mounts {
		if (path == m.Path || m.Path == "/" || strings.HasPrefix(path, m.Path+"/")) && len(m.Path) > len(best) {
			best = m.Path
		}
	}
	return best
}

const putGrowth = `INSERT INTO fusha_growth (day, mount, category, bytes) VALUES (?, ?, ?, ?)
	ON CONFLICT (day, mount, category) DO UPDATE SET bytes = excluded.bytes`

func (s *Service) today() string { return s.cfg.Now().Format(time.DateOnly) }

// keepKinds adds a scan of the home to the history.
func (s *Service) keepKinds(ctx context.Context, tx *sql.Tx, snap *scan.Snapshot) error {
	mount := mountOf(s.mounts(ctx), s.cfg.Home)
	if snap.Root != s.cfg.Home || mount == "" {
		return nil
	}
	for k, n := range snap.Kinds {
		if n == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, putGrowth, s.today(), mount, scan.Kind(k).String(), n); err != nil { // #nosec G115 -- below numKinds
			return err
		}
	}
	return nil
}

func (s *Service) mounts(ctx context.Context) []Mount {
	if s.cfg.Mounts == nil {
		return nil
	}
	return s.cfg.Mounts(ctx)
}

// Run deletes held items whose time is up, notes each day how full the disks are, and scans the home once a night
// if the owner turned that on, until ctx ends. A night the machine slept
// through is caught up with.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(tickEvery)
	defer tick.Stop()
	if s.working.TryLock() {
		if err := s.recover(ctx); err != nil && ctx.Err() == nil {
			s.cfg.Log.Warn("fusha: a cleanup that was cut short was not recorded", "err", err)
		}
		s.working.Unlock()
	}
	for {
		if err := s.expire(ctx); err != nil && ctx.Err() == nil {
			s.cfg.Log.Warn("fusha: held items were not deleted", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.daily(ctx); err != nil && ctx.Err() == nil {
				s.cfg.Log.Warn("fusha: the daily figures were not stored", "err", err)
			}
		}
	}
}

func (s *Service) daily(ctx context.Context) error {
	for _, m := range s.mounts(ctx) {
		if _, err := s.cfg.DB.ExecContext(ctx, putGrowth, s.today(), m.Path, usedCategory, m.Used); err != nil {
			return err
		}
	}
	if _, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM fusha_growth WHERE day < ?`, s.cfg.Now().AddDate(0, 0, -keepGrowth).Format(time.DateOnly)); err != nil {
		return err
	}
	set, err := s.Settings(ctx)
	now := s.cfg.Now()
	if err != nil || !set.Nightly || now.Hour() < nightlyHour {
		return err
	}
	// Whatever came of it: one that fails is not tried all day.
	since := time.Date(now.Year(), now.Month(), now.Day(), nightlyHour, 0, 0, 0, now.Location()).UTC().Format(iso)
	var n int
	if err := s.cfg.DB.QueryRowContext(ctx, `SELECT count(*) FROM fusha_scans WHERE scope = 'user' AND root_path = ? AND started_at >= ?`, s.cfg.Home, since).Scan(&n); err != nil || n > 0 {
		return err
	}
	if _, err := s.StartScan(ctx, "user", ""); err != nil && !errors.Is(err, ErrBusy) {
		return err
	}
	return nil
}

// Growth is the history of one mount.
type Growth struct {
	Mount string `json:"mount"`
	Days  []Day  `json:"days"`
	// Grew is what changed in the last week, by kind, in the home.
	Grew   []Grew  `json:"grew"`
	Events []Event `json:"events"`
}

// Day is how much of the mount was used.
type Day struct {
	Day   string `json:"day"`
	Bytes int64  `json:"bytes"`
}

// Grew is a kind that takes more or less than a week before.
type Grew struct {
	Category string `json:"category"`
	Bytes    int64  `json:"bytes"`
	Now      int64  `json:"now"`
}

// Growth reads the last days of a mount ("": the home's).
func (s *Service) Growth(ctx context.Context, mount string, days int) (Growth, error) {
	mounts := s.mounts(ctx)
	if mount == "" {
		mount = mountOf(mounts, s.cfg.Home)
	}
	out := Growth{Mount: mount, Days: []Day{}, Grew: []Grew{}, Events: []Event{}}
	if mount != "" && !slices.ContainsFunc(mounts, func(m Mount) bool { return m.Path == mount }) {
		return out, badRequest("there is no such mount")
	}
	now := s.cfg.Now()
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT day, category, bytes FROM fusha_growth WHERE mount = ? AND day > ? ORDER BY day`, mount, now.AddDate(0, 0, -days).Format(time.DateOnly))
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	kinds := map[string]map[string]int64{} // by day
	for rows.Next() {
		var day, category string
		var n int64
		if err := rows.Scan(&day, &category, &n); err != nil {
			return out, err
		}
		if category == usedCategory {
			out.Days = append(out.Days, Day{day, n})
			continue
		}
		if kinds[day] == nil {
			kinds[day] = map[string]int64{}
		}
		kinds[day][category] = n
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.Grew = grew(kinds)
	if s.cfg.Events != nil {
		out.Events = s.cfg.Events(ctx, now.AddDate(0, 0, -min(days, 30)), now)
	}
	return out, nil
}

// grew compares the newest day with the oldest one of the week before it.
func grew(kinds map[string]map[string]int64) []Grew {
	out := []Grew{}
	days := make([]string, 0, len(kinds))
	for d := range kinds {
		days = append(days, d)
	}
	slices.Sort(days)
	if len(days) < 2 {
		return out
	}
	last := days[len(days)-1]
	at, err := time.Parse(time.DateOnly, last)
	if err != nil {
		return out
	}
	from := at.AddDate(0, 0, -7).Format(time.DateOnly)
	first := days[slices.IndexFunc(days, func(d string) bool { return d >= from })]
	if first == last { // more than a week between them
		first = days[len(days)-2]
	}
	names := map[string]bool{}
	for k := range kinds[first] {
		names[k] = true
	}
	for k := range kinds[last] {
		names[k] = true
	}
	for k := range names {
		if d := kinds[last][k] - kinds[first][k]; d >= leastGrowth || d <= -leastGrowth {
			out = append(out, Grew{k, d, kinds[last][k]})
		}
	}
	slices.SortFunc(out, func(a, b Grew) int { return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Category, b.Category)) })
	return out
}
