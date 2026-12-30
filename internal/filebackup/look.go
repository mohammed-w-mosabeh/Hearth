package filebackup

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
)

// Why something is left out.
const (
	LeftCache      = "cache"      // caches of the desktop and of tools
	LeftRebuilt    = "rebuilt"    // build output and downloaded dependencies of projects
	LeftTrash      = "trash"      //
	LeftVM         = "vm"         // disks of virtual machines
	LeftApps       = "apps"       // programs and games, installed again with a click
	LeftContainers = "containers" // containers of the user's own Docker or Podman
	LeftChosen     = "chosen"     // by the user
)

// known are folders in the home that are left out by default.
var known = []struct{ path, why string }{
	{".cache", LeftCache}, {".var/app/*/cache", LeftCache}, {"snap/*/common/.cache", LeftCache},
	{".local/share/Trash", LeftTrash},
	{".local/share/libvirt/images", LeftVM}, {".local/share/gnome-boxes/images", LeftVM}, {"VirtualBox VMs", LeftVM},
	{".local/share/flatpak", LeftApps}, {".local/share/Steam/steamapps/common", LeftApps}, {".local/share/Steam/steamapps/shadercache", LeftApps},
	{".local/share/docker", LeftContainers}, {".local/share/containers", LeftContainers},
}

// Left is what is left out for one reason.
type Left struct {
	Why      string   `json:"why"`
	Bytes    int64    `json:"bytes"`
	Count    int      `json:"count"`
	Examples []string `json:"examples"` // the largest
}

// Part is a folder right below one that is backed up.
type Part struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"` // that go into the backup
	Left  int64  `json:"left"`  // that stay out
	Off   bool   `json:"off"`   // the user left it out
}

// Look is what a backup would hold.
type Look struct {
	Time   int64    `json:"time"`
	Parts  []Part   `json:"parts"`
	Left   []Left   `json:"left"`
	Bytes  int64    `json:"bytes"`  // that go into the backup
	Saved  int64    `json:"saved"`  // that stay out
	Remote []string `json:"remote"` // network and other odd mounts inside, never followed
	Kits   []string `json:"kits"`   // recovery kits found inside
	// Unread counts folders that could not be read.
	Unread int64 `json:"unread"`

	exclude []string // paths
}

const (
	maxExamples = 5
	maxParts    = 200
)

type out struct {
	path, why string
	bytes     int64
}

// lookAt measures the plan's folders and works out what stays out of them.
// It is made anew for each run, since projects come and go.
func lookAt(ctx context.Context, home, mountinfo string, p Plan, own []string, progress func(files int64)) (*Look, error) {
	l := &Look{Parts: []Part{}, Left: []Left{}, Remote: []string{}, Kits: []string{}}
	why := map[string]string{}
	if p.LeaveOut {
		paths, err := fusha.CachePaths(home)
		if err != nil {
			return nil, err
		}
		for _, c := range paths {
			why[c] = LeftCache
		}
		for _, k := range known {
			found, _ := filepath.Glob(filepath.Join(proof.Escape(home), k.path))
			for _, f := range found {
				why[f] = k.why
			}
		}
	}
	for _, o := range own { // Hearth's own copies and restic's cache
		why[o] = LeftCache
	}
	for _, s := range p.Skip {
		why[s] = LeftChosen
	}
	local, err := scan.LocalMounts(mountinfo)
	if err != nil {
		return nil, err
	}
	var outs []out
	done := int64(0)
	for _, top := range p.Folders {
		mounts, err := scan.Mounts(mountinfo, top)
		if err != nil {
			return nil, err
		}
		roots := []string{top}
		for _, m := range mounts {
			switch {
			case !under(m, top) || m == top:
			case slices.Contains(local, m):
				roots = append(roots, m)
			default:
				l.Remote = append(l.Remote, m)
			}
		}
		parts := map[string]int64{}
		for _, root := range roots {
			var watch []string
			for w := range why {
				if under(w, root) {
					watch = append(watch, w)
				}
			}
			snap, err := scan.Run(ctx, scan.Options{Root: root, Home: home, Mounts: mounts, Kinds: scan.Kinds(home), Watch: watch,
				Progress: func(t scan.Totals) {
					if progress != nil {
						progress(done + t.Files)
					}
				}})
			if err != nil {
				return nil, err
			}
			done += snap.Totals.Files
			l.Unread += snap.Totals.Errors
			outs = append(outs, leftIn(ctx, snap, home, why, p.LeaveOut)...)
			for i := range snap.Nodes {
				n := &snap.Nodes[i]
				path := snap.Path(int32(i)) // #nosec G115 -- an index of the snapshot
				if n.Parent == 0 && root == top {
					parts[path] += n.Bytes
				}
			}
			if root != top {
				parts[child(top, root)] += snap.Nodes[0].Bytes
			} else {
				rest := snap.Nodes[0].Bytes // files right in the folder and small folders
				for _, b := range parts {
					rest -= b
				}
				parts[top] = max(rest, 0)
			}
		}
		for path, bytes := range parts {
			l.Parts = append(l.Parts, Part{Path: path, Bytes: bytes, Off: slices.Contains(p.Skip, path)})
		}
	}
	outs = outermost(outs)
	groups := map[string]*Left{}
	for _, o := range outs {
		g := groups[o.why]
		if g == nil {
			g = &Left{Why: o.why, Examples: []string{}}
			groups[o.why] = g
		}
		g.Bytes, g.Count = g.Bytes+o.bytes, g.Count+1
		if len(g.Examples) < maxExamples { // outs are sorted by size
			g.Examples = append(g.Examples, o.path)
		}
		l.exclude = append(l.exclude, o.path)
		l.Saved += o.bytes
		if q := l.part(p.Folders, o.path); q != nil {
			q.Left += o.bytes
			q.Bytes = max(q.Bytes-o.bytes, 0)
		}
	}
	for _, g := range groups {
		l.Left = append(l.Left, *g)
	}
	slices.SortFunc(l.Left, func(a, b Left) int { return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), strings.Compare(a.Why, b.Why)) })
	slices.SortFunc(l.Parts, func(a, b Part) int {
		return cmp.Or(cmp.Compare(b.Bytes+b.Left, a.Bytes+a.Left), strings.Compare(a.Path, b.Path))
	})
	for _, q := range l.Parts {
		l.Bytes += q.Bytes
	}
	l.Parts = l.Parts[:min(len(l.Parts), maxParts)]
	return l, nil
}

// part is the one that a path was counted in.
func (l *Look) part(tops []string, path string) *Part {
	for _, top := range tops {
		if !under(path, top) {
			continue
		}
		for _, want := range []string{child(top, path), top} {
			if i := slices.IndexFunc(l.Parts, func(q Part) bool { return q.Path == want }); i >= 0 {
				return &l.Parts[i]
			}
		}
	}
	return nil
}

// child is the folder right below top on the way to path.
func child(top, path string) string {
	rel := strings.TrimPrefix(path, strings.TrimSuffix(top, "/")+"/")
	first, _, _ := strings.Cut(rel, "/")
	return filepath.Join(top, first)
}

func under(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// leftIn lists what a scan found that stays out.
func leftIn(ctx context.Context, snap *scan.Snapshot, home string, why map[string]string, rebuilt bool) (outs []out) {
	for _, u := range snap.Units {
		path := snap.Path(u.Node)
		w := why[path]
		if w == "" {
			// Build output that a repository holds is the user's own.
			if !rebuilt || u.Rule == "" || clean.Tracked(ctx, home, path) {
				continue
			}
			w = LeftRebuilt
		}
		outs = append(outs, out{path, w, u.Bytes})
	}
	if !rebuilt {
		return outs
	}
	for i := range snap.Nodes {
		n := &snap.Nodes[i]
		if n.Kind != scan.VM {
			continue
		}
		path := snap.Path(int32(i)) // #nosec G115 -- an index of the snapshot
		switch strings.ToLower(filepath.Ext(path)) {
		case ".qcow2", ".vdi", ".vmdk", ".vhdx":
			outs = append(outs, out{path, LeftVM, n.Bytes})
		}
	}
	return outs
}

// outermost drops what is inside something else that is left out, and sorts
// by size.
func outermost(outs []out) []out {
	slices.SortFunc(outs, func(a, b out) int { return strings.Compare(a.path, b.path) })
	keep := outs[:0]
	seen := map[string]bool{}
next:
	for _, o := range outs {
		for d := o.path; d != "/" && d != "."; d = filepath.Dir(d) {
			if seen[d] {
				continue next
			}
		}
		seen[o.path] = true
		keep = append(keep, o)
	}
	slices.SortStableFunc(keep, func(a, b out) int { return cmp.Compare(b.bytes, a.bytes) })
	return keep
}
