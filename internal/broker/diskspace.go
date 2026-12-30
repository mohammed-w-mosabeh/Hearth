package broker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/ghost"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/system"
)

const (
	// ActionSpaceRead is the polkit action for looking at the whole disk:
	// folder names and deleted files of every user (SECURITY S16m).
	ActionSpaceRead = "org.hearth.space.read"

	// Units of their own, since both need a capability the broker lacks.
	SpaceScanUnit  = "hearth-space-scan.service"
	SpaceGhostUnit = "hearth-space-ghost.service"

	maxGhosts = 1 << 20
)

// ScanMountParams are space.scan_mount's params.
type ScanMountParams struct {
	Mount string `json:"mount"`
	Depth int    `json:"depth"`
}

// ScanMountItem is one item of its stream: how far it is, or the snapshot,
// which comes last.
type ScanMountItem struct {
	Progress *system.Progress `json:"progress,omitempty"`
	Snapshot []byte           `json:"snapshot,omitempty"`
}

// DiskSpaceConfig configures DiskSpaceMethods.
type DiskSpaceConfig struct {
	Bus func(ctx context.Context) (SystemBus, error)
	Dir string // the root-only state folder
	// Mounts lists the mount points of local file systems.
	Mounts func() ([]string, error)
	Passwd string        // default /etc/passwd
	Poll   time.Duration // default half a second
}

// DiskSpaceMethods are the read-only looks at the whole disk. Neither reads
// what a file holds, and other users' homes are one figure each.
func DiskSpaceMethods(c DiskSpaceConfig) []Method {
	if c.Passwd == "" {
		c.Passwd = "/etc/passwd"
	}
	if c.Poll == 0 {
		c.Poll = 500 * time.Millisecond
	}
	check := func(p json.RawMessage) (ScanMountParams, error) {
		var v ScanMountParams
		if err := decodeParams(p, &v); err != nil {
			return v, err
		}
		if err := (system.Request{Mount: v.Mount, Depth: v.Depth}).Check(); err != nil {
			return v, badParam("%v", err)
		}
		mounts, err := c.Mounts()
		if err != nil {
			return v, Errorf(CodeFailed, "the mounts could not be read")
		}
		if !slices.Contains(mounts, v.Mount) {
			return v, badParam("mount is not a mount point of a local file system")
		}
		return v, nil
	}
	var scanning, looking sync.Mutex
	return []Method{{
		Name: "space.scan_mount", Privileged: true, Action: ActionSpaceRead,
		Check: func(_ context.Context, p json.RawMessage) error { _, err := check(p); return err },
		Stream: func(ctx context.Context, who Caller, p json.RawMessage, send func(any) error) error {
			v, err := check(p)
			if err != nil {
				return err
			}
			if !scanning.TryLock() {
				return Errorf(CodeConflict, "a scan is already running")
			}
			defer scanning.Unlock()
			return c.scan(ctx, system.Request{Mount: v.Mount, Depth: v.Depth, UID: who.UID}, send)
		},
	}, {
		Name: "space.deleted_open_files", Privileged: true, Action: ActionSpaceRead, Timeout: 3 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error { return noParams(p) },
		Handle: func(ctx context.Context, who Caller, p json.RawMessage) (any, error) {
			if err := noParams(p); err != nil {
				return nil, err
			}
			looking.Lock()
			defer looking.Unlock()
			return c.ghosts(ctx, who.UID)
		},
	}}
}

func (c DiskSpaceConfig) scan(ctx context.Context, req system.Request, send func(any) error) error {
	clear := func() {
		for _, n := range []string{system.RequestFile, system.ProgressFile, system.SnapshotFile} {
			_ = os.Remove(filepath.Join(c.Dir, n))
		}
	}
	clear()
	defer clear()
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if err := system.Write(filepath.Join(c.Dir, system.RequestFile), b); err != nil {
		return Errorf(CodeFailed, "the scan could not be prepared")
	}
	done := make(chan error, 1)
	go func() { done <- RunOneshot(ctx, c.Bus, c.Poll, "disk scan", SpaceScanUnit) }()
	tick := time.NewTicker(c.Poll)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			if ctx.Err() != nil {
				stopUnit(ctx, c.Bus, SpaceScanUnit)
				return ctx.Err()
			}
			if err != nil {
				return err
			}
			snap, err := system.Read(c.Dir, system.SnapshotFile, system.MaxSnapshot)
			if err != nil {
				return Errorf(CodeFailed, "the scan left no result")
			}
			return send(ScanMountItem{Snapshot: snap})
		case <-tick.C:
			b, err := system.Read(c.Dir, system.ProgressFile, 4<<10)
			if err != nil {
				continue // not yet
			}
			var p system.Progress
			if json.Unmarshal(b, &p) == nil {
				_ = send(ScanMountItem{Progress: &p}) // a failure ends ctx
			}
		}
	}
}

func (c DiskSpaceConfig) ghosts(ctx context.Context, uid uint32) (ghost.List, error) {
	var out ghost.List
	_ = os.Remove(filepath.Join(c.Dir, system.GhostFile))
	if err := RunOneshot(ctx, c.Bus, c.Poll, "deleted files", SpaceGhostUnit); err != nil {
		return out, err
	}
	b, err := system.Read(c.Dir, system.GhostFile, maxGhosts)
	if err != nil || json.Unmarshal(b, &out) != nil {
		return out, Errorf(CodeFailed, "the look at open files left no result")
	}
	mine, others := system.Homes(c.Passwd, "/home", uid)
	for i := range out.Files {
		out.Files[i].Path = system.Hide(out.Files[i].Path, mine, others)
	}
	return out, nil
}
