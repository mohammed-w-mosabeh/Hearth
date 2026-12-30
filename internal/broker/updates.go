package broker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

const (
	// ActionUpdatesRepair is the polkit action for finishing what dpkg left
	// half done (SECURITY S30).
	ActionUpdatesRepair = "org.hearth.updates.repair"
	// UpdatesRepairUnit runs dpkg --configure -a. It has a unit of its own,
	// because maintainer scripts need rights the broker does not have.
	UpdatesRepairUnit = "hearth-updates-repair.service"

	maxUnattendedLog = 256 << 10
	maxRepairLog     = 64 << 10
	repairLines      = 30
)

// UpdatesConfig configures UpdatesMethods. Empty paths are the real ones.
type UpdatesConfig struct {
	Bus    func(ctx context.Context) (SystemBus, error)
	Poll   time.Duration
	Dpkg   string // default /var/lib/dpkg
	Log    string // of unattended-upgrades
	Output string // what the repair printed, in the root-only state folder
	// LastRun reads the last run out of the end of the log.
	LastRun func(text string) any
	// Repair runs the unit; for tests.
	Repair func(ctx context.Context) error
}

// RepairResult is what updates.repair did.
type RepairResult struct {
	Done  bool     `json:"done"`
	Left  []string `json:"left"`  // packages that are still not finished
	Lines []string `json:"lines"` // the end of what dpkg said, when it failed
}

// UpdatesMethods are the two methods of "Updates explained": one reads a log
// that is closed to the user, one repairs. Neither takes a parameter.
func UpdatesMethods(c UpdatesConfig) []Method {
	if c.Dpkg == "" {
		c.Dpkg = "/var/lib/dpkg"
	}
	if c.Log == "" {
		c.Log = "/var/log/unattended-upgrades/unattended-upgrades.log"
	}
	if c.Poll == 0 {
		c.Poll = 200 * time.Millisecond
	}
	if c.Repair == nil {
		c.Repair = func(ctx context.Context) error {
			return RunOneshot(ctx, c.Bus, c.Poll, "dpkg", UpdatesRepairUnit)
		}
	}
	none := func(p json.RawMessage) error {
		if len(p) > 0 && string(p) != "null" && string(p) != "{}" {
			return Errorf(CodeBadParams, "this method takes no params")
		}
		return nil
	}
	return []Method{{
		Name: "updates.unattended", Timeout: 10 * time.Second,
		Handle: func(_ context.Context, _ Caller, p json.RawMessage) (any, error) {
			if err := none(p); err != nil {
				return nil, err
			}
			text, err := tail(c.Log, maxUnattendedLog)
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			if err != nil {
				return nil, Errorf(CodeFailed, "the log could not be read")
			}
			return c.LastRun(text), nil
		},
	}, {
		Name: "updates.repair", Privileged: true, ConflictFirst: true, Action: ActionUpdatesRepair, Timeout: 32 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error {
			if err := none(p); err != nil {
				return err
			}
			return repairable(c.Dpkg)
		},
		Handle: func(ctx context.Context, _ Caller, _ json.RawMessage) (any, error) {
			// Looked at again: the dialog may have been open for a while.
			if err := repairable(c.Dpkg); err != nil {
				return nil, err
			}
			err := c.Repair(ctx)
			left, lerr := unfinished(c.Dpkg)
			if lerr != nil {
				return nil, Errorf(CodeFailed, "dpkg's list could not be read")
			}
			out := RepairResult{Done: err == nil && len(left) == 0, Left: left, Lines: []string{}}
			if !out.Done {
				text, _ := tail(c.Output, maxRepairLog)
				lines := strings.Split(strings.TrimSpace(text), "\n")
				for _, l := range lines[max(0, len(lines)-repairLines):] {
					if l = strings.TrimSpace(l); l != "" {
						out.Lines = append(out.Lines, strings.ToValidUTF8(l[:min(len(l), 300)], ""))
					}
				}
			}
			return out, nil
		},
	}}
}

// repairable refuses a repair that is not needed, or not possible now.
func repairable(dir string) error {
	left, err := unfinished(dir)
	if err != nil {
		return Errorf(CodeFailed, "dpkg's list could not be read")
	}
	if len(left) == 0 && !journal(dir) {
		return Errorf(CodeConflict, "nothing is half done, so there is nothing to repair")
	}
	if DpkgBusy(dir) {
		return Errorf(CodeConflict, "another program is changing packages now")
	}
	return nil
}

// tail reads the end of a regular file, from the start of a line.
func tail(name string, limit int64) (string, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0) // #nosec G304 -- one of two fixed files
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("not a file")
	}
	cut := fi.Size() > limit
	if cut {
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return "", err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return "", err
	}
	text := string(b)
	if cut {
		_, text, _ = strings.Cut(text, "\n")
	}
	return text, nil
}

var packageField = lazyre.New(`^Package: ([a-z0-9][a-z0-9+.-]*)$`)

// unfinished lists the packages dpkg has left between two states.
func unfinished(dir string) ([]string, error) {
	f, err := os.Open(filepath.Join(dir, "status")) // #nosec G304 -- dpkg's own list
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	out, name := []string{}, ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if m := packageField.FindStringSubmatch(l); m != nil {
			name = m[1]
		} else if v, ok := strings.CutPrefix(l, "Status: "); ok && name != "" {
			f := strings.Fields(v)
			switch f[len(f)-1] {
			case "half-installed", "unpacked", "half-configured", "triggers-awaited", "triggers-pending":
				if len(out) < 100 {
					out = append(out, name)
				}
			}
		}
	}
	return out, sc.Err()
}

// journal reports whether dpkg died before it wrote its list anew.
func journal(dir string) bool {
	files, _ := os.ReadDir(filepath.Join(dir, "updates"))
	for _, f := range files {
		if strings.Trim(f.Name(), "0123456789") == "" {
			return true
		}
	}
	return false
}

// DpkgBusy reports whether a program is changing packages now.
func DpkgBusy(dir string) bool {
	return locked(filepath.Join(dir, "lock-frontend")) || locked(filepath.Join(dir, "lock"))
}

// locked reports whether another process holds the lock.
func locked(name string) bool {
	f, err := os.Open(name) // #nosec G304 -- dpkg's lock files
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	l := unix.Flock_t{Type: unix.F_WRLCK}
	return unix.FcntlFlock(f.Fd(), unix.F_GETLK, &l) == nil && l.Type != unix.F_UNLCK
}
