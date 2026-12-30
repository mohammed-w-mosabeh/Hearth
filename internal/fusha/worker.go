// Package fusha is Hearth's disk space module (docs/specs/fusha.md,
// SECURITY S16m, S16n): what fills the disk, what of it comes back, and a
// careful way to remove it.
//
// hearthd's own sandbox may neither write to the home nor use much CPU, so
// the walking and moving happen in separate processes: this file is the
// scanning one, "hearthd fusha-scan".
package fusha

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/catalog"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// scanRequest is what hearthd asks of the scanner, in a file next to where
// the answer goes.
type scanRequest struct {
	Root    string   `json:"root"`
	Home    string   `json:"home"`
	Exclude []string `json:"exclude"`
}

// progress is what the scanner writes while it works.
type progress struct {
	scan.Totals
	DFUsed int64  `json:"df_used,omitempty"`
	Error  string `json:"error,omitempty"`
}

const (
	maxRequest = 64 << 10
	scanMemory = 300 << 20
)

var requestRe = lazyre.New(`^scan-[0-9]{1,18}\.json$`)

// The files of a scan, next to its request.
func snapFile(request string) string     { return strings.TrimSuffix(request, ".json") + ".snap" }
func progressFile(request string) string { return strings.TrimSuffix(request, ".json") + ".progress" }

// Yield gives this process the lowest CPU and disk priority, as its unit
// does, and keeps its memory below the unit's limit.
func Yield() {
	debug.SetMemoryLimit(scanMemory * 6 / 10)
	_ = unix.Setpriority(unix.PRIO_PROCESS, 0, 19)
	const process, idleClass = 1, 3 << 13 // IOPRIO_WHO_PROCESS, IOPRIO_CLASS_IDLE
	_, _, _ = unix.Syscall(unix.SYS_IOPRIO_SET, process, 0, idleClass)
}

// ScanWorker carries out the request in the file: it writes the snapshot
// beside it, and its progress while it runs.
func ScanWorker(ctx context.Context, request string) error {
	if !filepath.IsAbs(request) || !requestRe.MatchString(filepath.Base(request)) {
		return errors.New("fusha: not a scan request")
	}
	var req scanRequest
	if err := readJSON(request, &req); err != nil {
		return err
	}
	snap, err := doScan(ctx, request, req)
	if err != nil {
		_ = writeJSON(progressFile(request), progress{Error: err.Error()})
		return err
	}
	return writeFile(snapFile(request), func(w io.Writer) error { return scan.Encode(w, snap) })
}

func doScan(ctx context.Context, request string, req scanRequest) (*scan.Snapshot, error) {
	mounts, err := scan.Mounts("/proc/self/mountinfo", req.Root)
	if err != nil {
		return nil, err
	}
	entries, err := catalog.Load()
	if err != nil {
		return nil, err
	}
	var watch []string
	for _, c := range cachePaths(entries, req.Home, os.Getenv) {
		watch = append(watch, c.path)
	}
	snap, err := scan.Run(ctx, scan.Options{
		Root: req.Root, Home: req.Home, Exclude: req.Exclude, Mounts: mounts, Kinds: scan.Kinds(req.Home), Watch: watch,
		Progress: func(t scan.Totals) { _ = writeJSON(progressFile(request), progress{Totals: t}) },
	})
	if err != nil {
		return nil, err
	}
	var fs unix.Statfs_t
	p := progress{Totals: snap.Totals}
	if unix.Statfs(req.Root, &fs) == nil {
		p.DFUsed = int64(fs.Blocks-fs.Bfree) * fs.Bsize // #nosec G115 -- a disk's size
	}
	return snap, writeJSON(progressFile(request), p)
}

type cachePath struct {
	path  string
	title string
	entry *catalog.Entry
}

// cacheTitle is the entry's name, with what sets this folder apart from its
// others.
func cacheTitle(e catalog.Entry, pattern, path string) string {
	if stem, _, wild := strings.Cut(pattern, "*"); wild {
		return e.Name + ": " + strings.TrimPrefix(path, stem)
	}
	if len(e.Paths) > 1 {
		return e.Name + ": " + filepath.Base(path)
	}
	return e.Name
}

// cachePaths are the folders of the catalog that exist, links left out.
func cachePaths(entries []catalog.Entry, home string, getenv func(string) string) []cachePath {
	var out []cachePath
	seen := map[string]bool{}
	for i := range entries {
		for _, p := range entries[i].Paths {
			full, err := catalog.Expand(p, home, getenv)
			if err != nil {
				continue
			}
			matches := []string{full}
			if strings.Contains(full, "*") {
				matches, _ = filepath.Glob(full)
			}
			for _, m := range matches {
				if fi, err := os.Lstat(m); err == nil && !seen[m] && (fi.IsDir() || fi.Mode().IsRegular()) {
					seen[m] = true
					out = append(out, cachePath{path: m, title: cacheTitle(entries[i], full, m), entry: &entries[i]})
				}
			}
		}
	}
	return out
}

// CachePaths are the folders in home that the catalog knows, by what they come
// back with: only those that a tool fetches or makes again by itself.
func CachePaths(home string) ([]string, error) {
	entries, err := catalog.Load()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range cachePaths(entries, home, os.Getenv) {
		if c.entry.Label == catalog.Rebuild || c.entry.Label == catalog.Redownload {
			out = append(out, c.path)
		}
	}
	return out, nil
}

// readJSON reads a small file that may hold nothing unexpected.
func readJSON(path string, v any) error {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0) // #nosec G304 -- hearthd's own file
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxRequest+1))
	if err != nil {
		return err
	}
	if len(b) > maxRequest {
		return errors.New("fusha: the file is too large")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("fusha: %w", err)
	}
	return nil
}

func writeJSON(path string, v any) error {
	return writeFile(path, func(w io.Writer) error { return json.NewEncoder(w).Encode(v) })
}

// writeFile replaces path at once, so a reader never sees half of it.
func writeFile(path string, write func(io.Writer) error) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*") // mode 0600
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if err := write(f); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

const iso = time.RFC3339
