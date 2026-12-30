package fusha

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
)

// Project is a row of the projects table.
type Project struct {
	ID           int64    `json:"id"`
	Path         string   `json:"path"`
	Types        []string `json:"types"`
	Source       int64    `json:"source"`
	Artifacts    int64    `json:"artifacts"`
	LastActivity string   `json:"last_activity,omitempty"`
	Git          string   `json:"git"`
	Running      bool     `json:"running"`
	Keep         bool     `json:"keep"`
	// KeepFile: its .hearth-keep file keeps it, which the page cannot undo.
	KeepFile bool   `json:"keep_file,omitempty"`
	Rebuild  string `json:"rebuild,omitempty"`
	// Build is running, done or failed, since Hearth started.
	Build string `json:"build,omitempty"`

	id     clean.ID
	files  []string
	commit int64
	newest int64
	by     string
}

const (
	maxProjects = 1000
	// A package folder above this is never ticked for the user: getting it
	// back takes long.
	maxDownload = 2_000_000_000
)

// projects asks a worker about each project of the snapshot and what its
// tools made, and returns both. What may not go is left out; what is in use
// is listed, locked.
func (s *Service) projects(ctx context.Context, snap *scan.Snapshot) ([]Project, []Finding, error) {
	type made struct {
		unit scan.Unit
		path string
		rule scan.Rule
	}
	var all []Project
	at := map[int32]int{} // index in snap.Projects to index in all
	var items []clean.Item
	for i, p := range snap.Projects {
		if len(all) == maxProjects {
			break
		}
		path := snap.Path(p.Node)
		id, ok := clean.Identify(path)
		if !ok {
			continue
		}
		n := snap.Nodes[p.Node]
		at[int32(i)] = len(all) // #nosec G115 -- the decoder bounds the count
		items = append(items, clean.Item{N: int64(len(all)), Path: path, ID: id})
		all = append(all, Project{Path: path, Types: p.Types, Source: n.Bytes, Git: "none", id: id, newest: n.Newest})
	}
	infos, err := s.workAll(ctx, clean.OpProject, items)
	if err != nil {
		return nil, nil, err
	}
	kept := make([][]string, len(all))
	for i := range all {
		p := &all[i]
		if l := infos[int64(i)]; l.Info != nil {
			p.Git, p.commit, p.by, p.KeepFile, p.files, kept[i] = l.Info.Git, l.Info.Commit, l.Info.By, l.Info.Keep, l.Info.Files, l.Info.Kept
		} else {
			p.KeepFile = true // it cannot be looked at, so it stays
		}
	}
	items = nil
	var makes []made
	for _, u := range snap.Units {
		rule, ok := scan.FindRule(u.Rule)
		if !ok {
			continue
		}
		path := snap.Path(u.Node)
		owner, inside := at[u.Project]
		project := ""
		if inside {
			p := &all[owner]
			p.Artifacts += u.Bytes
			p.Source = max(0, p.Source-u.Bytes)
			project = p.Path
			rel, _ := filepath.Rel(project, path)
			if p.KeepFile || slices.ContainsFunc(kept[owner], func(k string) bool { return rel == k || strings.HasPrefix(rel, k+"/") || filepath.Base(rel) == k }) {
				continue
			}
		} else if u.Project >= 0 {
			continue // of a project that is not listed
		}
		id, ok := clean.Identify(path)
		if !ok {
			continue
		}
		items = append(items, clean.Item{N: int64(len(makes)), Path: path, ID: id, Known: true, Project: project})
		makes = append(makes, made{u, path, rule})
	}
	lines, err := s.workAll(ctx, clean.OpCheck, items)
	if err != nil {
		return nil, nil, err
	}
	var found []Finding
	for i, m := range makes {
		l, ok := lines[int64(i)]
		if !ok || l.Reason != "" && l.Reason != clean.Busy {
			continue
		}
		it := items[i]
		f := Finding{Category: "artifact", Path: m.path, Bytes: m.unit.Bytes, Shared: m.unit.Shared, Label: m.rule.Label, Confidence: "exact", Why: "artifact",
			InUseBy: l.By, Preselect: true, kind: "path", catalogID: m.rule.ID, dev: it.Dev, ino: it.Ino, born: it.Born, uid: uid()}
		if l.Reason == clean.Busy && f.InUseBy == "" {
			f.InUseBy = "?"
		}
		f.Title = filepath.Base(m.path)
		if owner, inside := at[m.unit.Project]; inside {
			p := all[owner]
			rel, _ := filepath.Rel(p.Path, m.path)
			f.Title = filepath.Base(p.Path) + ": " + rel
			f.LastActivity = p.active()
			f.project = p.Path
			f.Hint = hint(m.rule, p.files)
		} else {
			f.Title = filepath.Base(filepath.Dir(m.path)) + ": " + f.Title
		}
		found = append(found, f)
	}
	return all, found, nil
}

// workAll asks in portions of what one request may hold.
func (s *Service) workAll(ctx context.Context, op string, items []clean.Item) (map[int64]clean.Line, error) {
	out := map[int64]clean.Line{}
	n := s.cfg.Now().UnixNano()
	for part := range slices.Chunk(items, clean.MaxItems) {
		lines, err := s.work(ctx, op, n, op, part)
		if err != nil {
			return nil, err
		}
		for k, l := range lines {
			out[k] = l
		}
		n++
	}
	return out, nil
}

// active is the latest of the last commit and the newest source file.
func (p Project) active() string { return stamp(max(p.commit, p.newest)) }

func stamp(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).UTC().Format(iso)
}

// keepProjects stores the projects of a scan of the home and sets the
// project of each finding.
func (s *Service) keepProjects(ctx context.Context, tx *sql.Tx, scanID int64, all []Project, found []Finding) error {
	now := s.cfg.Now().UTC().Format(iso)
	ids := make(map[string]int64, len(all))
	for _, p := range all {
		types, err := json.Marshal(p.Types)
		if err != nil {
			return err
		}
		files, err := json.Marshal(append([]string{}, p.files...))
		if err != nil {
			return err
		}
		ran := ""
		if p.by != "" {
			ran = now
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO fusha_projects (root_path, root_dev, root_ino, types, source_bytes, artifact_bytes, last_commit_at, last_source_at, last_running_at, git, scan_id, files, keep_file, running_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (root_dev, root_ino) DO UPDATE SET root_path = excluded.root_path, types = excluded.types, source_bytes = excluded.source_bytes, artifact_bytes = excluded.artifact_bytes,
				last_commit_at = excluded.last_commit_at, last_source_at = excluded.last_source_at, last_running_at = max(last_running_at, excluded.last_running_at),
				git = excluded.git, scan_id = excluded.scan_id, files = excluded.files, keep_file = excluded.keep_file, running_by = excluded.running_by
			RETURNING id`,
			p.Path, int64(p.id.Dev), int64(p.id.Ino), string(types), p.Source, p.Artifacts, stamp(p.commit), stamp(p.newest), ran, p.Git, scanID, string(files), p.KeepFile, p.by).Scan(&id); err != nil { // #nosec G115 -- kept bit for bit
			return err
		}
		ids[p.Path] = id
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fusha_projects WHERE scan_id < ?`, scanID); err != nil {
		return err
	}
	for i := range found {
		found[i].ProjectID = ids[found[i].project]
	}
	return nil
}

// Projects lists them, those with the most to free first.
func (s *Service) Projects(ctx context.Context) ([]Project, error) {
	out := []Project{}
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT id, root_path, types, source_bytes, artifact_bytes, max(last_commit_at, last_source_at, last_running_at), git, files, keep_file, running_by,
		EXISTS (SELECT 1 FROM fusha_keep k WHERE k.dev = root_dev AND k.ino = root_ino)
		FROM fusha_projects ORDER BY artifact_bytes DESC, source_bytes DESC, id LIMIT ?`, maxProjects)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	s.mu.Lock()
	builds := make(map[int64]string, len(s.builds))
	for k, v := range s.builds {
		builds[k] = v
	}
	s.mu.Unlock()
	for rows.Next() {
		var p Project
		var types, files, by string
		if err := rows.Scan(&p.ID, &p.Path, &types, &p.Source, &p.Artifacts, &p.LastActivity, &p.Git, &files, &p.KeepFile, &by, &p.Keep); err != nil {
			return nil, err
		}
		p.Types, p.Running, p.Keep, p.Build = list(types), by != "", p.Keep || p.KeepFile, builds[p.ID]
		if argv, _ := s.projectArgv(p.Types, list(files)); argv != nil {
			p.Rebuild = strings.Join(argv, " ")
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Kept is something the owner pinned.
type Kept struct {
	ID   int64  `json:"id"`
	Path string `json:"path"`
}

// Kepts lists the pins.
func (s *Service) Kepts(ctx context.Context) ([]Kept, error) {
	out := []Kept{}
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT id, path FROM fusha_keep ORDER BY path`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k Kept
		if err := rows.Scan(&k.ID, &k.Path); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// keepBody names what to pin or let go: one of the three.
type keepBody struct {
	Project int64 `json:"project"`
	Finding int64 `json:"finding"`
	Kept    int64 `json:"kept"`
}

// ErrGone is for something that is not listed any more.
var ErrGone = errors.New("this is no longer listed")

// Keep pins a project or a finding, or lets it go. A pinned one is never
// offered.
func (s *Service) Keep(ctx context.Context, b keepBody, on bool) error {
	n := 0
	for _, v := range []int64{b.Project, b.Finding, b.Kept} {
		if v < 0 {
			return badRequest("a number is not valid")
		}
		if v > 0 {
			n++
		}
	}
	if n != 1 || on && b.Kept > 0 {
		return badRequest("name one project or one finding")
	}
	if b.Kept > 0 {
		_, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM fusha_keep WHERE id = ?`, b.Kept)
		return err
	}
	query, id := `SELECT root_path, root_dev, root_ino FROM fusha_projects WHERE id = ?`, b.Project
	if b.Finding > 0 {
		query, id = `SELECT path, dev, ino FROM fusha_findings WHERE id = ? AND target_kind = 'path'`, b.Finding
	}
	var path string
	var dev, ino int64
	err := s.cfg.DB.QueryRowContext(ctx, query, id).Scan(&path, &dev, &ino)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrGone
	}
	if err != nil {
		return err
	}
	if on {
		_, err = s.cfg.DB.ExecContext(ctx, `INSERT INTO fusha_keep (path, dev, ino, created_at) VALUES (?, ?, ?, ?) ON CONFLICT (dev, ino) DO UPDATE SET path = excluded.path`, path, dev, ino, s.cfg.Now().UTC().Format(iso))
	} else {
		_, err = s.cfg.DB.ExecContext(ctx, `DELETE FROM fusha_keep WHERE dev = ? AND ino = ?`, dev, ino)
	}
	return err
}

// tick says whether the page may choose f for the user: it comes back by
// itself, nothing uses it, and its project has rested long enough.
func tick(f Finding, set Settings, metered bool, now time.Time) bool {
	if !f.Preselect || f.InUseBy != "" || f.Confidence != "exact" {
		return false
	}
	if f.Label != "rebuild" && (f.Label != "redownload" || metered || f.Bytes > maxDownload) {
		return false
	}
	if f.Category != "artifact" {
		return true
	}
	last, err := time.Parse(iso, f.LastActivity)
	return err == nil && now.Sub(last) >= time.Duration(set.ProjectDays)*24*time.Hour
}
