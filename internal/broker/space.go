package broker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// ActionSpaceClean is the polkit action for the cleanups as root.
	ActionSpaceClean = "org.hearth.space.clean"

	// AptArchives is where apt keeps the packages it downloaded.
	AptArchives = "/var/cache/apt/archives"
	// CoreDumps is where systemd-coredump keeps them.
	CoreDumps = "/var/lib/systemd/coredump"

	// spaceAptUnit is a template: apt opens its partial/ folder, which
	// belongs to _apt and which the broker has no capability to read.
	spaceAptUnit = "hearth-space-apt@"

	// Bounds of the params.
	MinJournalMB, MaxJournalMB     = 100, 4096
	MinJournalDays, MaxJournalDays = 7, 3650
	MinCoreDays, MaxCoreDays       = 1, 3650
)

// AptCleanParams are space.apt_clean's params.
type AptCleanParams struct {
	Mode string `json:"mode"` // clean or autoclean
}

// Check refuses what apt_clean would.
func (p AptCleanParams) Check() error {
	if p.Mode != "clean" && p.Mode != "autoclean" {
		return badParam("mode must be clean or autoclean")
	}
	return nil
}

// JournalParams are space.journal_vacuum's params: exactly one of the two.
type JournalParams struct {
	MaxSizeMB  *int `json:"max_size_mb,omitempty"`
	MaxAgeDays *int `json:"max_age_days,omitempty"`
}

func (p JournalParams) arg() (string, error) {
	switch {
	case (p.MaxSizeMB == nil) == (p.MaxAgeDays == nil):
		return "", badParam("exactly one of max_size_mb and max_age_days")
	case p.MaxSizeMB != nil && (*p.MaxSizeMB < MinJournalMB || *p.MaxSizeMB > MaxJournalMB):
		return "", badParam("max_size_mb must be 100 to 4096")
	case p.MaxSizeMB != nil:
		return "--vacuum-size=" + strconv.Itoa(*p.MaxSizeMB) + "M", nil
	case *p.MaxAgeDays < MinJournalDays || *p.MaxAgeDays > MaxJournalDays:
		return "", badParam("max_age_days must be 7 to 3650")
	}
	return "--vacuum-time=" + strconv.Itoa(*p.MaxAgeDays) + "d", nil
}

// CoreDumpParams are space.coredump_clean's params.
type CoreDumpParams struct {
	OlderThanDays int `json:"older_than_days"`
}

func (p CoreDumpParams) check() error {
	if p.OlderThanDays < MinCoreDays || p.OlderThanDays > MaxCoreDays {
		return badParam("older_than_days must be 1 to 3650")
	}
	return nil
}

// CleanResult is what a cleanup freed.
type CleanResult struct {
	Removed int   `json:"removed"`
	Freed   int64 `json:"freed"`
}

// SpaceConfig configures SpaceMethods.
type SpaceConfig struct {
	Run      Runner
	Bus      func(ctx context.Context) (SystemBus, error)
	Archives string        // default AptArchives
	Dumps    string        // default CoreDumps
	Poll     time.Duration // default half a second
	Now      func() time.Time
}

// SpaceMethods are the cleanups as root (SECURITY S16r). None takes a path.
func SpaceMethods(c SpaceConfig) []Method {
	if c.Archives == "" {
		c.Archives = AptArchives
	}
	if c.Dumps == "" {
		c.Dumps = CoreDumps
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	apt := func(p json.RawMessage) (AptCleanParams, error) {
		var v AptCleanParams
		if err := decodeParams(p, &v); err != nil {
			return v, err
		}
		return v, v.Check()
	}
	journal := func(p json.RawMessage) (string, error) {
		var v JournalParams
		if err := decodeParams(p, &v); err != nil {
			return "", err
		}
		return v.arg()
	}
	dumps := func(p json.RawMessage) (CoreDumpParams, error) {
		var v CoreDumpParams
		if err := decodeParams(p, &v); err != nil {
			return v, err
		}
		return v, v.check()
	}
	var cleaning sync.Mutex
	return []Method{{
		Name: "space.apt_clean", Privileged: true, Action: ActionSpaceClean, Timeout: 5 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error { _, err := apt(p); return err },
		Handle: func(ctx context.Context, _ Caller, p json.RawMessage) (any, error) {
			v, err := apt(p)
			if err != nil {
				return nil, err
			}
			cleaning.Lock()
			defer cleaning.Unlock()
			if aptBusy(c.Archives) {
				return nil, Errorf(CodeConflict, "apt is running")
			}
			before := archived(c.Archives)
			if err := RunOneshot(ctx, c.Bus, c.Poll, "apt-get "+v.Mode, spaceAptUnit+v.Mode+".service"); err != nil {
				return nil, err
			}
			after := archived(c.Archives)
			return CleanResult{Removed: max(0, before.Removed-after.Removed), Freed: max(0, before.Freed-after.Freed)}, nil
		},
	}, {
		Name: "space.journal_vacuum", Privileged: true, Action: ActionSpaceClean, Timeout: 2 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error { _, err := journal(p); return err },
		Handle: func(ctx context.Context, _ Caller, p json.RawMessage) (any, error) {
			arg, err := journal(p)
			if err != nil {
				return nil, err
			}
			res, err := c.Run(ctx, "journal-vacuum", arg)
			if err != nil || res.ExitCode != 0 {
				msg := strings.TrimSpace(string(res.Stderr))
				if msg == "" && err != nil {
					msg = err.Error()
				}
				return nil, Errorf(CodeFailed, "journalctl: %s", clipMsg(msg))
			}
			return map[string]bool{"done": true}, nil
		},
	}, {
		Name: "space.coredump_clean", Privileged: true, Action: ActionSpaceClean, Timeout: 2 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error { _, err := dumps(p); return err },
		Handle: func(ctx context.Context, _ Caller, p json.RawMessage) (any, error) {
			v, err := dumps(p)
			if err != nil {
				return nil, err
			}
			return cleanDumps(ctx, c.Dumps, c.Now().AddDate(0, 0, -v.OlderThanDays))
		},
	}}
}

// aptBusy says whether somebody holds apt's lock on its downloads.
func aptBusy(dir string) bool {
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_RDONLY|syscall.O_NOFOLLOW, 0) // #nosec G304 -- a fixed root-owned path
	if err != nil {
		return false
	}
	defer func() { _ = lock.Close() }()
	fl := syscall.Flock_t{Type: syscall.F_WRLCK}
	return syscall.FcntlFlock(lock.Fd(), syscall.F_GETLK, &fl) == nil && fl.Type != syscall.F_UNLCK
}

// archived counts the packages apt keeps.
func archived(dir string) CleanResult {
	var out CleanResult
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".deb") {
			continue
		}
		if fi, err := e.Info(); err == nil {
			out.Removed++
			out.Freed += onDisk(fi)
		}
	}
	return out
}

func onDisk(fi os.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512
	}
	return fi.Size()
}

// cleanDumps removes dir's own regular files last changed before then. It
// enters no folder and follows no link.
func cleanDumps(ctx context.Context, dir string, before time.Time) (CleanResult, error) {
	var out CleanResult
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return out, nil // systemd-coredump is not installed
	}
	if err != nil {
		return out, Errorf(CodeFailed, "the core dumps: %s", clipMsg(err.Error()))
	}
	f := os.NewFile(uintptr(fd), dir) // #nosec G115 -- a descriptor
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return out, Errorf(CodeFailed, "the core dumps: %s", clipMsg(err.Error()))
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var st unix.Stat_t
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG ||
			!time.Unix(st.Mtim.Unix()).Before(before) {
			continue
		}
		if err := unix.Unlinkat(fd, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return out, Errorf(CodeFailed, "the core dumps: %s", clipMsg(err.Error()))
		}
		out.Removed++
		out.Freed += st.Blocks * 512
	}
	return out, nil
}
