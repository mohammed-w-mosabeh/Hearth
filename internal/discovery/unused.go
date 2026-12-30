package discovery

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Unused is a part of a package manager that nothing needs any more: a
// Flatpak runtime or an old revision of a snap (Fusha, docs/specs/fusha.md
// 4.2).
type Unused struct {
	Manager  string // flatpak or snap
	ID       string // flatpak: as ExtraPackage.ID; snap: its name
	Revision string // snap
	Name     string
	Bytes    int64
}

// FlatpakUnused lists the runtimes no app needs, as "flatpak uninstall
// --unused" would, but rather one too few: what an app, its SDK or one of
// their extension points names stays, and so does what is pinned.
func FlatpakUnused(ctx context.Context, c ExtraConfig) []Unused {
	l := Flatpak(c)
	dirs := map[string][]string{"user": {filepath.Join(c.dataHome(), "flatpak")}, "system": flatpakRoots(c)}
	deploy := func(p ExtraPackage) string {
		f := strings.SplitN(p.ID, "/", 5)
		for _, d := range dirs[f[0]] {
			if at := filepath.Join(d, filepath.Join(f[1:]...), "active"); exists(at) {
				return at
			}
		}
		return ""
	}
	// Names in use. An extension carries its runtime's name and one of its
	// own; an extension point may have any name.
	used := map[string]bool{}
	for _, p := range l.Packages {
		if p.Kind == "runtime" && p.Removable {
			continue
		}
		meta := filepath.Join(deploy(p), "metadata")
		used[p.Name] = true
		for _, key := range []string{"runtime", "sdk"} {
			for _, group := range []string{"Application", "Runtime"} {
				name, _, _ := strings.Cut(keyfileValue(meta, group, key), "/")
				used[name] = true
			}
		}
		for _, point := range extensionPoints(meta) {
			used[point] = true
		}
	}
	delete(used, "")
	var pins []string
	for _, ds := range dirs {
		for _, d := range ds {
			pins = append(pins, strings.Split(keyfileValue(filepath.Join(d, "repo", "config"), "core", "xa.pinned"), ";")...)
		}
	}
	var out []Unused
	for _, p := range l.Packages {
		if p.Kind != "runtime" || !p.Removable {
			continue
		}
		f := strings.SplitN(p.ID, "/", 5)
		needed := false
		for name := range used {
			needed = needed || p.Name == name || strings.HasPrefix(p.Name, name+".")
		}
		ref := strings.Join(f[1:], "/")
		pinned := slices.ContainsFunc(pins, func(pin string) bool { ok, err := filepath.Match(pin, ref); return pin != "" && (ok || err != nil) })
		if needed || pinned {
			continue
		}
		dir, err := filepath.EvalSymlinks(deploy(p))
		if err != nil {
			continue
		}
		out = append(out, Unused{Manager: "flatpak", ID: p.ID, Name: p.Name + " " + f[4], Bytes: allocatedUnder(ctx, dir)})
	}
	return out
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// extensionPoints are the names in a metadata file's "[Extension <name>]".
func extensionPoints(meta string) []string {
	b, err := readLimited(meta, 64<<10)
	if err != nil {
		return nil
	}
	var out []string
	for line := range strings.Lines(string(b)) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "[Extension "); ok {
			name, _, _ = strings.Cut(strings.TrimSuffix(name, "]"), "@")
			out = append(out, name)
		}
	}
	return out
}

func allocatedUnder(ctx context.Context, dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // what cannot be read counts as nothing
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if fi, err := d.Info(); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				total += st.Blocks * 512
			}
		}
		return nil
	})
	return total
}

// SnapUnused lists the revisions snapd keeps for going back to and does not
// run.
func SnapUnused(ctx context.Context, c ExtraConfig) []Unused {
	var r struct {
		Result []struct {
			Name          string `json:"name"`
			Version       string `json:"version"`
			Revision      string `json:"revision"`
			Status        string `json:"status"`
			InstalledSize int64  `json:"installed-size"`
		} `json:"result"`
	}
	if err := SnapdJSON(ctx, c.SnapSocket, http.MethodGet, "/v2/snaps?select=all", nil, &r); err != nil {
		return nil
	}
	active := map[string]bool{}
	for _, s := range r.Result {
		active[s.Name] = active[s.Name] || s.Status == "active"
	}
	var out []Unused
	for _, s := range r.Result {
		// A snap that is switched off altogether is the user's choice.
		if s.Status != "installed" || !active[s.Name] || !SnapNameRe.MatchString(s.Name) || !SnapRevision(s.Revision) || len(out) >= maxEntries {
			continue
		}
		out = append(out, Unused{Manager: "snap", ID: s.Name, Revision: s.Revision, Name: s.Name + " " + clipText(s.Version, 60) + " (" + s.Revision + ")", Bytes: s.InstalledSize})
	}
	return out
}

// SnapRevision says whether s is a revision: a number, or x and a number for
// one installed from a file.
func SnapRevision(s string) bool {
	n, err := strconv.Atoi(strings.TrimPrefix(s, "x"))
	return err == nil && n > 0 && len(s) < 12
}
