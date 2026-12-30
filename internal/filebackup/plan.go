// Package filebackup is backups of the user's files (docs/specs/plus.md C4,
// SECURITY S33). hearthd keeps the plans, decides when they run and answers
// the page. The work is done by restic, started by workers of low priority
// that are units of the user (work.go), so a run goes on when hearthd stops.
package filebackup

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// When a plan runs.
const (
	Daily   = "daily"
	Plugged = "plugged" // when its disk is there, once a day at most
	ByHand  = "hand"
)

// Plan is one backup: what, where, when and how long it stays.
type Plan struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Folders []string      `json:"folders"`
	Skip    []string      `json:"skip"` // folders in them that the user left out
	Target  restic.Target `json:"target"`
	When    string        `json:"when"`
	Hour    int           `json:"hour"` // Daily: not before
	// Metered allows runs over a network that counts its data.
	Metered bool `json:"metered"`
	// LeaveOut leaves out caches and what can be made or fetched again.
	LeaveOut bool        `json:"leave_out"`
	Keep     restic.Keep `json:"keep"`
	// Weeks is how long reading all stored data once takes.
	Weeks int `json:"weeks"`
	// Same is the user's yes to a target on the disk it protects.
	Same bool `json:"same"`
}

// Limits.
const (
	maxPlans   = 10
	maxFolders = 50
	maxSkip    = 200
	maxName    = 60
)

var (
	planRe  = lazyre.New(`^b[0-9a-f]{12}$`)
	errBad  = errors.New("the request is not valid")
	errGone = errors.New("there is no such backup")
)

// Defaults is a new plan for a home.
func Defaults(home string) Plan {
	return Plan{Folders: []string{home}, Skip: []string{}, When: Daily, Hour: 12, LeaveOut: true, Keep: restic.Keep{Daily: 7, Weekly: 4, Monthly: 12}, Weeks: 8}
}

func cleanDir(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && len(p) <= 1024 && !strings.ContainsFunc(p, unicode.IsControl) && strings.ToValidUTF8(p, "") == p
}

// never are folders that are no user's files.
var never = []string{"/", "/proc", "/sys", "/dev", "/run", "/tmp", "/boot", "/etc", "/usr", "/bin", "/sbin", "/lib", "/var", "/home"}

// check refuses a plan that cannot work. Whether its folders and its disk
// are there is looked at when they are needed.
func (p Plan) check() error {
	if p.ID != "" && !planRe.MatchString(p.ID) || strings.TrimSpace(p.Name) != p.Name || p.Name == "" || len(p.Name) > maxName || strings.ContainsFunc(p.Name, unicode.IsControl) {
		return errBad
	}
	if len(p.Folders) == 0 || len(p.Folders) > maxFolders || len(p.Skip) > maxSkip || !slices.Contains([]string{Daily, Plugged, ByHand}, p.When) || p.Hour < 0 || p.Hour > 23 {
		return errBad
	}
	if k := p.Keep; k.Daily < 1 || k.Daily > 365 || k.Weekly < 0 || k.Weekly > 260 || k.Monthly < 0 || k.Monthly > 240 || p.Weeks < 1 || p.Weeks > 52 {
		return errBad
	}
	if p.When == Plugged && p.Target.Kind != restic.Disk {
		return errBad
	}
	for i, f := range p.Folders {
		if !cleanDir(f) || slices.Contains(never, f) {
			return errBad
		}
		for j, g := range p.Folders {
			if i != j && under(f, g) {
				return errBad
			}
		}
		if p.Target.Kind == restic.Folder && (under(p.Target.Path, f) || under(f, p.Target.Path)) {
			return errInside
		}
	}
	for _, s := range p.Skip {
		if !cleanDir(s) || !slices.ContainsFunc(p.Folders, func(f string) bool { return s != f && under(s, f) }) {
			return errBad
		}
	}
	return p.Target.Check()
}

var errInside = errors.New("inside: the backup would lie inside what it protects")

// Run is one run of a plan.
type Run = proof.Run

// Results.
const (
	OK      = proof.OK
	Partial = proof.Partial
	Failed  = proof.Failed
)

// due says when a plan runs next, the zero time for never by itself. last is
// when it last ran well, tried when it last ran at all.
func (p Plan) due(now, last, tried time.Time, fails int) time.Time {
	if p.When == ByHand {
		return time.Time{}
	}
	at := now
	if !last.IsZero() {
		if p.When == Daily {
			next := last.AddDate(0, 0, 1)
			at = time.Date(next.Year(), next.Month(), next.Day(), p.Hour, 0, 0, 0, now.Location())
		} else {
			at = last.Add(20 * time.Hour)
		}
	} else if first := time.Date(now.Year(), now.Month(), now.Day(), p.Hour, 0, 0, 0, now.Location()); p.When == Daily && now.Before(first) && tried.IsZero() {
		at = first
	}
	// After a failure it waits longer each time, 6 hours at most.
	if fails > 0 && !tried.IsZero() {
		if again := tried.Add(min(time.Duration(fails)*30*time.Minute, 6*time.Hour)); again.After(at) {
			at = again
		}
	}
	return at
}
