// Package system is the root side of Fusha's whole-disk view (SECURITY
// S16m): what hearth-space-scan.service and hearth-space-ghost.service run.
// Both only read, and write their answer where the broker picks it up.
package system

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/ghost"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
)

// The files, in the broker's root-only state folder.
const (
	RequestFile  = "space-scan.json"
	ProgressFile = "space-scan.progress"
	SnapshotFile = "space-scan.snap"
	GhostFile    = "space-ghost.json"
)

// Limits.
const (
	MaxDepth    = 6
	MaxSnapshot = 4 << 20
	maxRequest  = 8 << 10
)

// Request is the scan the broker asks for.
type Request struct {
	Mount string `json:"mount"`
	Depth int    `json:"depth"`
	UID   uint32 `json:"uid"` // who asked: their own home is not collapsed
}

// Check refuses what no request can be.
func (r Request) Check() error {
	if !filepath.IsAbs(r.Mount) || filepath.Clean(r.Mount) != r.Mount || len(r.Mount) > 4096 || strings.ContainsRune(r.Mount, 0) {
		return errors.New("mount must be a clean absolute path")
	}
	if r.Depth < 1 || r.Depth > MaxDepth {
		return fmt.Errorf("depth must be 1 to %d", MaxDepth)
	}
	return nil
}

// Progress is what the scan writes while it runs.
type Progress = scan.Totals

// Scan carries out the request in dir.
func Scan(ctx context.Context, dir string) error {
	b, err := read(filepath.Join(dir, RequestFile), maxRequest)
	if err != nil {
		return err
	}
	var req Request
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return err
	}
	if err := req.Check(); err != nil {
		return err
	}
	mounts, err := scan.Mounts("/proc/self/mountinfo", req.Mount)
	if err != nil {
		return err
	}
	mine, others := Homes("/etc/passwd", "/home", req.UID)
	snap, err := scan.Run(ctx, scan.Options{
		Root: req.Mount, Home: mine, Mounts: mounts, Kinds: scan.Kinds(mine), Collapse: others, Depth: req.Depth,
		Progress: func(t scan.Totals) {
			if b, err := json.Marshal(t); err == nil {
				_ = Write(filepath.Join(dir, ProgressFile), b)
			}
		},
	})
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := scan.Encode(&out, snap); err != nil {
		return err
	}
	if out.Len() > MaxSnapshot {
		return errors.New("the result is too large")
	}
	return Write(filepath.Join(dir, SnapshotFile), out.Bytes())
}

// Ghosts lists deleted files that are still open, of every user.
func Ghosts(dir string) error {
	list, err := ghost.Find("/proc")
	if err != nil {
		return err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return Write(filepath.Join(dir, GhostFile), b)
}

// Hide cuts a path in another user's home down to that home. A folder in
// /home that belongs to no account counts as one.
func Hide(path, mine string, others []string) string {
	if mine != "" && strings.HasPrefix(path, mine+"/") {
		return path
	}
	if rest, ok := strings.CutPrefix(path, "/home/"); ok {
		if name, _, deeper := strings.Cut(rest, "/"); deeper {
			return "/home/" + name + "/…"
		}
	}
	for _, h := range others {
		if strings.HasPrefix(path, h+"/") {
			return h + "/…"
		}
	}
	return path
}

// Homes returns uid's home and everybody else's: the accounts of people and
// root in passwd, and every other folder in homeDir.
func Homes(passwd, homeDir string, uid uint32) (mine string, others []string) {
	seen := map[string]bool{}
	b, _ := os.ReadFile(passwd) // #nosec G304 -- /etc/passwd, or a test's
	var rest []string
	for line := range strings.Lines(string(b)) {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) < 6 {
			continue
		}
		id, err := strconv.ParseUint(f[2], 10, 32)
		home := filepath.Clean(f[5])
		if err != nil || !filepath.IsAbs(home) || home == "/" {
			continue
		}
		switch {
		case uint32(id) == uid: // #nosec G115 -- parsed as 32 bits
			mine = home
		case id == 0 || id >= 1000 && id < 65534:
			rest = append(rest, home)
		}
	}
	entries, _ := os.ReadDir(homeDir)
	for _, e := range entries {
		rest = append(rest, filepath.Join(homeDir, e.Name()))
	}
	for _, h := range rest {
		// Nothing that holds the caller's own home is collapsed.
		if h == mine || seen[h] || strings.HasPrefix(mine, h+"/") {
			continue
		}
		seen[h] = true
		others = append(others, h)
	}
	return mine, others
}

func read(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0) // #nosec G304 -- a fixed name in a root-only folder
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(b)) > limit {
		return nil, errors.New("the file is too large")
	}
	return b, err
}

// Read returns one of the files, if it is no larger than limit.
func Read(dir, name string, limit int64) ([]byte, error) {
	return read(filepath.Join(dir, name), limit)
}

// Write replaces a file at once, readable by its owner only.
func Write(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".space-*") // mode 0600
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
