package fusha

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/catalog"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

const (
	minCache  = 1_000_000 // smaller ones are not worth a line
	maxModels = 500
	// A cache no catalog entry names is listed from this size.
	minUnnamed = 10_000_000
)

// Findings that no catalog entry describes.
const (
	hfRevision = "ai.huggingface-revision"
	jetbrains  = "editors.jetbrains"
	workspace  = "editors.workspace"
)

// caches lists the tool caches, models and editor folders of the snapshot.
// What may not go is left out; what is in use is listed, locked.
func (s *Service) caches(ctx context.Context, snap *scan.Snapshot) ([]Finding, error) {
	units := make(map[string]scan.Unit, len(snap.Units))
	for _, u := range snap.Units {
		units[snap.Path(u.Node)] = u
	}
	var all []Finding
	add := func(f Finding) {
		if f.Bytes-f.Shared >= minCache && identify(&f) {
			f.Confidence, f.kind = cmp.Or(f.Confidence, "exact"), "path"
			all = append(all, f)
		}
	}
	paths := cachePaths(s.entries, s.cfg.Home, s.cfg.Getenv)
	for _, f := range unnamed(snap, s.cfg.Home, paths) {
		add(f)
	}
	for _, c := range paths {
		e := c.entry
		u, ok := units[c.path]
		if !ok {
			continue
		}
		if e.Clean.Kind == catalog.KindModels {
			for _, f := range models(e.ID, c.path) {
				f.Category, f.Label, f.Why, f.Hint = e.Category, string(e.Label), e.Category, e.RestoreHint
				add(f)
			}
			continue
		}
		add(Finding{Category: e.Category, Title: c.title, Path: c.path, Bytes: u.Bytes, Shared: u.Shared, Label: string(e.Label), Why: e.Category, Hint: e.RestoreHint,
			LastActivity: stamp(snap.Nodes[u.Node].Newest), Preselect: !e.NeverPreselect, catalogID: e.ID})
	}
	for _, f := range oldEditors(s.cfg.Home, s.cfg.Getenv) {
		f.Bytes = sizeOf(ctx, f.Path)
		add(f)
	}
	items := make([]clean.Item, len(all))
	for i := range all {
		items[i] = s.item(int64(i), all[i].Path, all[i].id(), all[i].known(), all[i].project, all[i].catalogID)
	}
	lines, err := s.workAll(ctx, clean.OpCheck, items)
	if err != nil {
		return nil, err
	}
	var out []Finding
	for i, f := range all {
		l, ok := lines[int64(i)]
		if !ok || l.Reason != "" && l.Reason != clean.Busy {
			continue
		}
		if l.Reason == clean.Busy {
			f.InUseBy = l.By
		}
		out = append(out, f)
	}
	return out, nil
}

// unnamed are the folders of ~/.cache that no catalog entry is about, or in,
// or around. Hearth cannot say what they are, so each is only offered, and
// always goes to the hold area.
func unnamed(snap *scan.Snapshot, home string, known []cachePath) []Finding {
	dir := filepath.Join(home, ".cache")
	var out []Finding
	for i, n := range snap.Nodes {
		if n.Bytes < minUnnamed || n.Parent < 0 || filepath.Base(dir) != snap.Nodes[n.Parent].Name {
			continue
		}
		p := snap.Path(int32(i)) // #nosec G115 -- the decoder bounds the count
		if filepath.Dir(p) != dir || n.Files < 1 || slices.ContainsFunc(known, func(c cachePath) bool {
			return c.path == p || strings.HasPrefix(c.path, p+"/") || strings.HasPrefix(p, c.path+"/")
		}) {
			continue
		}
		out = append(out, Finding{Category: "cache_other", Title: n.Name, Path: p, Bytes: n.Bytes, Label: "restorable", Confidence: "heuristic", Why: "cache_other", LastActivity: stamp(n.Newest)})
	}
	return out
}

// item is what the worker is asked about a target, with what its catalog
// entry says of it.
func (s *Service) item(n int64, path string, id clean.ID, known bool, project, catalogID string) clean.Item {
	it := clean.Item{N: n, Path: path, ID: id, Known: known, Project: project}
	if e := s.entry(catalogID); e != nil {
		it.Repos, it.Programs = true, e.BlockedWhileRunning
		for _, p := range e.BlockedByPath {
			if full, err := catalog.Expand(p, s.cfg.Home, s.cfg.Getenv); err == nil {
				it.Unless = append(it.Unless, full)
			}
		}
	}
	return it
}

func (s *Service) entry(id string) *catalog.Entry {
	if i := slices.IndexFunc(s.entries, func(e catalog.Entry) bool { return e.ID == id }); i >= 0 {
		return &s.entries[i]
	}
	return nil
}

// way is how a finding is cleaned.
type way struct {
	method   string   // hold or command; "": Fusha has no way
	argv     []string // the command
	path     string   // its program
	readonly bool     // argv is only shown
}

// wayOf finds the way for a catalog ID and a target. The command comes from
// the catalog, and for a model from its folder's name, checked.
func (s *Service) wayOf(id, target string) way {
	command := func(argv []string, fallback string) way {
		if p := s.tool(argv[0]); p != "" {
			return way{method: "command", argv: argv, path: p}
		}
		if fallback == "hold" {
			return way{method: "hold"}
		}
		return way{argv: argv, readonly: true}
	}
	switch id {
	case hfRevision:
		return command([]string{"hf", "cache", "rm", filepath.Base(target), "--yes"}, "")
	case "ai.ollama":
		name := ollamaName(target)
		if name == "" {
			return way{readonly: true}
		}
		return command([]string{"ollama", "rm", name}, "")
	}
	e := s.entry(id)
	if e == nil {
		return way{method: "hold"}
	}
	switch e.Clean.Kind {
	case catalog.KindTool:
		return command(e.Clean.Argv, e.Fallback)
	case catalog.KindReport:
		return way{argv: append(slices.Clone(e.Clean.Argv), filepath.Base(target)), readonly: true}
	}
	return way{method: "hold"}
}

// commandEnv is what a tool is told: where the user's programs are, and the
// cache that was previewed, whatever its settings file says.
func (s *Service) commandEnv(id string) []string {
	env := []string{"PATH=" + strings.Join(s.cfg.Path(), ":"), "NO_COLOR=1", "COREPACK_ENABLE_NETWORK=0", "HF_HUB_OFFLINE=1"}
	if id == hfRevision {
		id = "ai.huggingface"
	}
	if e := s.entry(id); e != nil {
		if name, value := catalog.Var(e.Paths[0], s.cfg.Home, s.cfg.Getenv); name != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// models lists what a models folder holds.
func models(id, dir string) []Finding {
	switch id {
	case "ai.huggingface":
		return huggingFace(dir)
	case "ai.ollama":
		return ollama(dir)
	}
	return nil
}

var (
	hfRepoRe   = lazyre.New(`^(models|datasets|spaces)--[A-Za-z0-9][A-Za-z0-9._-]{0,200}$`)
	revisionRe = lazyre.New(`^[0-9a-f]{40}$`)
	blobRe     = lazyre.New(`^sha256[:-]([0-9a-f]{64})$`)
	ollamaRe   = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._-]{0,120}$`)
)

// huggingFace lists the repositories of a hub folder, and the revisions that
// no branch or tag points at where a repository has others. A repository
// goes to the hold area as a folder: "hf cache rm" removes another one when
// two hold the same commit (huggingface_hub 2.8.0). For the same reason a
// revision that two repositories hold is not offered.
func huggingFace(hub string) []Finding {
	repos, err := os.ReadDir(hub)
	if err != nil {
		return nil
	}
	var out []Finding
	holders := map[string]int{}
	for _, d := range repos {
		if !d.IsDir() || !hfRepoRe.MatchString(d.Name()) || len(out) > maxModels {
			continue
		}
		dir := filepath.Join(hub, d.Name())
		_, name, _ := strings.Cut(d.Name(), "--")
		name = strings.ReplaceAll(name, "--", "/")
		f := Finding{Title: name, Path: dir, catalogID: "ai.huggingface"}
		blobs, _ := os.ReadDir(filepath.Join(dir, "blobs"))
		var newest time.Time
		for _, b := range blobs {
			if fi, err := b.Info(); err == nil && fi.Mode().IsRegular() {
				f.Bytes += disk(fi)
				if fi.ModTime().After(newest) {
					newest = fi.ModTime()
				}
			}
		}
		if !newest.IsZero() {
			f.LastActivity = newest.UTC().Format(iso)
		}
		out = append(out, f)
		out = append(out, revisions(dir, name, holders)...)
	}
	return slices.DeleteFunc(out, func(f Finding) bool { return f.catalogID == hfRevision && holders[filepath.Base(f.Path)] > 1 })
}

// revisions lists those of one repository that nothing points at, and counts
// every one in holders.
func revisions(dir, name string, holders map[string]int) []Finding {
	named := map[string]bool{}
	_ = filepath.WalkDir(filepath.Join(dir, "refs"), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			named[strings.TrimSpace(string(small(p)))] = true
		}
		return nil
	})
	uses := map[string]int{} // of a blob, by revisions
	blobs := map[string][]string{}
	list, _ := os.ReadDir(filepath.Join(dir, "snapshots"))
	for _, r := range list {
		if !r.IsDir() || !revisionRe.MatchString(r.Name()) {
			continue
		}
		holders[r.Name()]++
		mine := map[string]bool{}
		_ = filepath.WalkDir(filepath.Join(dir, "snapshots", r.Name()), func(p string, d os.DirEntry, err error) error {
			if err == nil && d.Type()&os.ModeSymlink != 0 {
				if to, err := filepath.EvalSymlinks(p); err == nil && filepath.Dir(to) == filepath.Join(dir, "blobs") && !mine[to] {
					mine[to] = true
					uses[to]++
					blobs[r.Name()] = append(blobs[r.Name()], to)
				}
			}
			return nil
		})
	}
	if len(list) < 2 {
		return nil
	}
	var out []Finding
	for _, r := range list {
		if !revisionRe.MatchString(r.Name()) || named[r.Name()] {
			continue
		}
		f := Finding{Title: name + " @ " + r.Name()[:8], Path: filepath.Join(dir, "snapshots", r.Name()), catalogID: hfRevision}
		for _, b := range blobs[r.Name()] {
			if fi, err := os.Lstat(b); err == nil && uses[b] == 1 {
				f.Bytes += disk(fi)
			}
		}
		out = append(out, f)
	}
	return out
}

// ollama lists the models of Ollama's folder. A layer that several models
// use is shared: removing one of them does not free it.
func ollama(dir string) []Finding {
	root := filepath.Join(dir, "manifests")
	type model struct {
		f      Finding
		layers []string
	}
	var all []model
	uses := map[string]int{}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || len(all) == maxModels {
			return nil //nolint:nilerr // what cannot be read is not listed
		}
		name := ollamaName(p)
		var m struct {
			Config struct{ Digest string }
			Layers []struct{ Digest string }
		}
		if name == "" || json.Unmarshal(small(p), &m) != nil {
			return nil
		}
		x := model{f: Finding{Title: name, Path: p, catalogID: "ai.ollama"}}
		if fi, err := d.Info(); err == nil {
			x.f.LastActivity = fi.ModTime().UTC().Format(iso)
		}
		for _, l := range append(m.Layers, m.Config) {
			if b := blobRe.FindStringSubmatch(l.Digest); b != nil && !slices.Contains(x.layers, b[1]) {
				x.layers = append(x.layers, b[1])
				uses[b[1]]++
			}
		}
		all = append(all, x)
		return nil
	})
	out := make([]Finding, 0, len(all))
	for _, x := range all {
		for _, l := range x.layers {
			if fi, err := os.Lstat(filepath.Join(dir, "blobs", "sha256-"+l)); err == nil && fi.Mode().IsRegular() {
				x.f.Bytes += disk(fi)
				if uses[l] > 1 {
					x.f.Shared += disk(fi)
				}
			}
		}
		out = append(out, x.f)
	}
	return out
}

// ollamaName is the model a manifest is for, as the ollama command writes
// it, or "".
func ollamaName(manifest string) string {
	parts := strings.Split(manifest, "/")
	at := len(parts) - 5 // manifests/<host>/<owner>/<model>/<tag>
	if at < 0 || parts[at] != "manifests" {
		return ""
	}
	parts = parts[at+1:]
	for _, p := range parts {
		if !ollamaRe.MatchString(p) {
			return ""
		}
	}
	name := parts[2] + ":" + parts[3]
	if parts[1] != "library" || parts[0] != "registry.ollama.ai" {
		name = parts[1] + "/" + name
	}
	if parts[0] != "registry.ollama.ai" {
		name = parts[0] + "/" + name
	}
	return name
}

var jetbrainsRe = lazyre.New(`^([A-Za-z]{2,40})(20[0-9]{2}\.[1-9])$`)

// oldEditors are the caches of JetBrains versions with a newer one beside
// them, and what VS Code and its kin keep about folders that are gone.
func oldEditors(home string, getenv func(string) string) []Finding {
	var out []Finding
	base, err := catalog.Expand("$XDG_CACHE_HOME/JetBrains", home, getenv)
	if err != nil {
		return nil
	}
	list, _ := os.ReadDir(base)
	newest := map[string]string{}
	for _, d := range list {
		if m := jetbrainsRe.FindStringSubmatch(d.Name()); m != nil && d.IsDir() {
			newest[m[1]] = max(newest[m[1]], m[2])
		}
	}
	for _, d := range list {
		if m := jetbrainsRe.FindStringSubmatch(d.Name()); m != nil && d.IsDir() && m[2] != newest[m[1]] {
			out = append(out, Finding{Category: "editor", Title: m[1] + " " + m[2], Path: filepath.Join(base, d.Name()), Label: "rebuild", Why: "old_editor", Preselect: true, catalogID: jetbrains})
		}
	}
	for _, editor := range []string{"Code", "Cursor", "VSCodium", "Code - Insiders"} {
		dir, err := catalog.Expand("$XDG_CONFIG_HOME/"+editor+"/User/workspaceStorage", home, getenv)
		if err != nil {
			continue
		}
		list, _ := os.ReadDir(dir)
		for _, d := range list {
			gone := goneFolder(filepath.Join(dir, d.Name(), "workspace.json"), home)
			if !d.IsDir() || gone == "" {
				continue
			}
			f := Finding{Category: "workspace", Title: filepath.Base(gone) + " (" + editor + ")", Path: filepath.Join(dir, d.Name()), Label: "restorable", Why: "workspace", Hint: gone, catalogID: workspace}
			if fi, err := d.Info(); err == nil {
				f.LastActivity = fi.ModTime().UTC().Format(iso)
			}
			out = append(out, f)
		}
	}
	return out
}

// goneFolder is the folder a workspace.json names, if it was in the home and
// is not there any more. One elsewhere may be on a disk that is not mounted.
func goneFolder(file, home string) string {
	var w struct {
		Folder string `json:"folder"`
	}
	if json.Unmarshal(small(file), &w) != nil {
		return ""
	}
	u, err := url.Parse(w.Folder)
	if err != nil || u.Scheme != "file" || u.Host != "" || !cleanPath(u.Path) || !strings.HasPrefix(u.Path, home+"/") {
		return ""
	}
	if _, err := os.Lstat(u.Path); !os.IsNotExist(err) {
		return ""
	}
	return u.Path
}

// small reads a file of a program's own, up to 1 MB.
func small(p string) []byte {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(p) // #nosec G304 -- found by its folder, a plain file
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	return b
}

func disk(fi os.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512
	}
	return 0
}

// sizeOf adds up a folder that the scan did not measure on its own.
func sizeOf(ctx context.Context, dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil {
			if fi, err := d.Info(); err == nil {
				n += disk(fi)
			}
		}
		return ctx.Err()
	})
	return n
}
