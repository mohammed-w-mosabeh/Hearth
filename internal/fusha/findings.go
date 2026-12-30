package fusha

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/docker"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
)

// Finding is a thing that could go, as the API shows it.
type Finding struct {
	ID           int64  `json:"id"`
	Category     string `json:"category"`
	Group        string `json:"group"`
	Title        string `json:"title"`
	Path         string `json:"path,omitempty"`
	ProjectID    int64  `json:"project_id,omitempty"`
	Bytes        int64  `json:"bytes"`
	Shared       int64  `json:"shared"`
	Label        string `json:"label"`
	Confidence   string `json:"confidence"`
	InUseBy      string `json:"in_use_by,omitempty"`
	LastActivity string `json:"last_activity,omitempty"`
	Why          string `json:"why"`
	Hint         string `json:"hint,omitempty"`
	Preselect    bool   `json:"preselect"`
	Command      string `json:"command,omitempty"`
	Note         string `json:"note,omitempty"`
	Upto         bool   `json:"upto,omitempty"`     // the command keeps what is in use
	Metered      bool   `json:"metered,omitempty"`  // a download to hide on this network
	Readonly     bool   `json:"readonly,omitempty"` // Fusha has no way to clean it
	Alone        bool   `json:"alone,omitempty"`    // it can only be a plan by itself
	App          string `json:"app,omitempty"`      // the Hearth app it belongs to
	Container    string `json:"container,omitempty"`
	Low          bool   `json:"low,omitempty"` // its disk is nearly full

	kind      string // target_kind
	project   string // the project's folder
	catalogID string
	dev, ino  uint64
	born      int64
	uid       uint32
}

const (
	maxFindings = 2000
	maxLarge    = 100
	// An installer in Downloads is old after this.
	oldInstaller = 30 * 24 * time.Hour
)

// groups are the page's tabs a category shows in.
var groups = map[string]string{
	"large_file": "files", "installer": "files", "artifact": "projects", "cache": "tools", "cache_other": "tools", "ai_model": "ai",
	"apt": "system", "journal": "system", "coredump": "system", "flatpak": "system", "snap": "system", "trash": "system",
	"docker_image": "docker", "docker_container": "docker", "docker_build": "docker", "docker_volume": "docker", "docker_log": "docker",
	"editor": "editors", "version_manager": "editors", "workspace": "editors", "thumbnail": "desktop", "browser_cache": "desktop",
}

// describe adds what the catalog says of a finding and what holds today.
func (s *Service) describe(f *Finding, set Settings, metered bool, now time.Time) {
	f.Group = groups[f.Category]
	if strings.HasPrefix(f.catalogID, "ai.") {
		f.Group = "ai"
	}
	if e, ok := errandOf(f.catalogID); ok {
		f.Command, f.Upto = e.command, strings.Contains(e.command, "autoclean") || e.kind == docker.SpaceBuild
		f.Alone, f.App, f.Readonly = e.named, e.app, e.fixed
		if e.kind == docker.SpaceLog {
			f.Container = e.id
		}
	} else {
		w := s.wayOf(f.catalogID, f.Path)
		f.Command, f.Readonly = strings.Join(w.argv, " "), w.readonly
		f.Upto = w.method == "command"
	}
	if e := s.entry(f.catalogID); e != nil {
		f.Note, f.Upto = e.Note, f.Upto && e.Clean.Frees == "unused"
	} else if !isJunk(f.catalogID) {
		f.Upto = false
	}
	f.Metered = metered && f.Label == "redownload" && !set.ShowMetered
	f.Preselect = !f.Readonly && tick(*f, set, metered, now)
}

// find lists what the snapshot holds that could go.
func (s *Service) find(snap *scan.Snapshot, set Settings) []Finding {
	out := s.installers(snap)
	listed := map[string]bool{}
	for _, f := range out {
		listed[f.Path] = true
	}
	for _, i := range largeFiles(snap, s.cfg.Home, set) {
		n := snap.Nodes[i]
		f := Finding{Category: "large_file", Title: n.Name, Path: snap.Path(i), Bytes: n.Bytes, Label: "restorable", Confidence: "exact",
			Why: "large_file", LastActivity: time.Unix(n.Newest, 0).UTC().Format(iso), kind: "path"}
		if !listed[f.Path] && identify(&f) {
			out = append(out, f)
		}
	}
	return out[:min(len(out), maxFindings)]
}

// installerExt are the endings of what programs are installed from.
var installerExt = []string{".deb", ".rpm", ".appimage", ".iso", ".img", ".run", ".zip", ".tar", ".tar.gz", ".tgz", ".tar.xz", ".tar.zst", ".tar.bz2", ".7z"}

// installers are the old ones directly in Downloads.
func (s *Service) installers(snap *scan.Snapshot) []Finding {
	dir := downloads(s.cfg.Home)
	if dir != snap.Root && !strings.HasPrefix(dir, snap.Root+"/") {
		return nil
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Finding
	before := s.cfg.Now().Add(-oldInstaller)
	for _, d := range list {
		name := strings.ToLower(d.Name())
		if !d.Type().IsRegular() || strings.HasPrefix(name, ".") || !slices.ContainsFunc(installerExt, func(e string) bool { return strings.HasSuffix(name, e) }) {
			continue
		}
		fi, err := d.Info()
		if err != nil || fi.ModTime().After(before) {
			continue
		}
		f := Finding{Category: "installer", Title: d.Name(), Path: filepath.Join(dir, d.Name()), Label: "restorable", Confidence: "exact",
			Why: "installer", LastActivity: fi.ModTime().UTC().Format(iso), kind: "path"}
		// A download can keep the date it has on the server.
		if !identify(&f) || time.Unix(0, f.born).After(before) {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			f.Bytes = st.Blocks * 512
		}
		out = append(out, f)
	}
	return out
}

// identify looks the target up again and notes what it is. Only what is the
// user's own and reached through no link is offered.
func identify(f *Finding) bool {
	id, ok := clean.Identify(f.Path)
	f.dev, f.ino, f.born, f.uid = id.Dev, id.Ino, id.Born, uid()
	return ok
}

func uid() uint32 { return uint32(os.Getuid()) } // #nosec G115 -- a uid

func (f Finding) id() clean.ID { return clean.ID{Dev: f.dev, Ino: f.ino, Born: f.born} }

// known says whether a rule names the target exactly, rather than its size
// or its name.
func (f Finding) known() bool {
	return f.Confidence == "exact" && f.Category != "large_file" && f.Category != "installer"
}

// largeFiles are the largest files a person would know: none in a cache, a
// repository, build output or a hidden folder.
func largeFiles(snap *scan.Snapshot, home string, set Settings) []int32 {
	least := int64(set.LargeMB) * 1_000_000
	// A folder may count as media too (Videos). One that holds a large file
	// has a node below it; a file has none.
	parent := make([]bool, len(snap.Nodes))
	for _, n := range snap.Nodes[1:] {
		parent[n.Parent] = true
	}
	var out []int32
	for i, n := range snap.Nodes {
		switch n.Kind {
		case scan.File, scan.Media, scan.Archive, scan.VM, scan.Model:
		default:
			continue
		}
		if n.Bytes < least || n.Files != 1 || parent[i] || i == 0 {
			continue
		}
		at := int32(i) // #nosec G115 -- the decoder bounds the count
		if rel, ok := strings.CutPrefix(snap.Path(at), home+"/"); !ok || hidden(rel) || inside(snap, at) {
			continue
		}
		out = append(out, at)
	}
	sortBy(out, func(i int32) int64 { return snap.Nodes[i].Bytes })
	return out[:min(len(out), maxLarge)]
}

func hidden(rel string) bool { return strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") }

// inside says whether a folder above node i is one whose files belong to a
// program.
func inside(snap *scan.Snapshot, i int32) bool {
	for p := snap.Nodes[i].Parent; p >= 0; p = snap.Nodes[p].Parent {
		switch snap.Nodes[p].Kind {
		case scan.Folder, scan.Project, scan.Media, scan.Download, scan.VM:
		default:
			return true
		}
	}
	return false
}

func insertFinding(ctx context.Context, tx *sql.Tx, scanID int64, f Finding) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO fusha_findings (scan_id, category, catalog_id, project_id, title, target_kind, path, dev, ino, born, owner_uid, bytes, bytes_shared, label, confidence, in_use_by, last_activity, reason, restore_hint, preselect)
		VALUES (?, ?, ?, nullif(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		scanID, f.Category, f.catalogID, f.ProjectID, f.Title, f.kind, f.Path, int64(f.dev), int64(f.ino), f.born, f.uid, f.Bytes, f.Shared, f.Label, f.Confidence, f.InUseBy, f.LastActivity, f.Why, f.Hint, f.Preselect) // #nosec G115 -- kept bit for bit
	return err
}

// Findings lists what the last scan of the home found.
func (s *Service) Findings(ctx context.Context) ([]Finding, error) {
	out := []Finding{}
	sc, _, ok, err := s.lastScan(ctx)
	if err != nil || !ok {
		return out, err
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	metered, now := s.metered(ctx), s.cfg.Now()
	low := map[uint64]bool{}
	for _, m := range s.mounts(ctx) {
		var st unix.Stat_t
		if m.low() && unix.Lstat(m.Path, &st) == nil {
			low[st.Dev] = true
		}
	}
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT f.id, category, title, path, bytes, bytes_shared, label, confidence, in_use_by, max(last_activity, coalesce(p.last_running_at, '')), reason, restore_hint, preselect, dev, ino, born, target_kind, catalog_id, coalesce(p.id, 0), coalesce(p.root_path, '')
		FROM fusha_findings f LEFT JOIN fusha_projects p ON p.id = f.project_id
		WHERE f.scan_id = ? AND NOT EXISTS (SELECT 1 FROM fusha_keep k WHERE k.dev = f.dev AND k.ino = f.ino OR k.dev = p.root_dev AND k.ino = p.root_ino)
		ORDER BY bytes DESC, f.id LIMIT ?`, sc.ID, maxFindings)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var f Finding
		var dev, ino int64
		if err := rows.Scan(&f.ID, &f.Category, &f.Title, &f.Path, &f.Bytes, &f.Shared, &f.Label, &f.Confidence, &f.InUseBy, &f.LastActivity, &f.Why, &f.Hint, &f.Preselect, &dev, &ino, &f.born, &f.kind, &f.catalogID, &f.ProjectID, &f.project); err != nil {
			return nil, err
		}
		f.dev, f.ino = uint64(dev), uint64(ino) // #nosec G115 -- kept bit for bit
		s.describe(&f, set, metered, now)
		f.Low = low[f.dev]
		out = append(out, f)
	}
	return out, rows.Err()
}
