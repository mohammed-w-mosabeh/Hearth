// Package sysbackup is the backup of what only root can read: the archives of
// the apps, the config history and the package lists of the restore points
// (docs/specs/plus.md C4, SECURITY S33). The broker takes the user's wishes
// and starts one unit, which alone opens the repository. Its password is
// root's and leaves root's folder only when the user asks for it, after
// polkit.
package sysbackup

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/stacks/backup"
	"github.com/mohammed-w-mosabeh/hearth/internal/stacks/spec"
)

// When it runs.
const (
	Daily  = "daily"
	Weekly = "weekly"
	ByHand = "hand"
)

// Folder is where the repository is on a disk and in a bucket. The page
// cannot choose it: root makes no folder that a request names.
const Folder = "hearth-system-backup"

// Setup is what the user decides.
type Setup struct {
	Target restic.Target `json:"target"` // disk, s3 or rest; without a path
	When   string        `json:"when"`
	// Metered allows runs over a network that counts its data.
	Metered bool `json:"metered"`
	// Same is the user's yes to a target on the disk it protects.
	Same bool `json:"same"`
	// Keys are asked for by S3 and some REST servers.
	Keys restic.Keys `json:"keys"`
	// Password opens a backup that another system made there.
	Password string `json:"password"`
}

func validKey(s string) bool {
	return len(s) <= 1024 && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f }) && strings.ToValidUTF8(s, "") == s
}

var errBad = errors.New("the request is not valid")

// plan checks a setup and gives it Hearth's own folder.
func (s Setup) plan() (Plan, error) {
	t := s.Target
	if !slices.Contains([]string{restic.Disk, restic.S3, restic.Rest}, t.Kind) || t.Path != "" || !slices.Contains([]string{Daily, Weekly, ByHand}, s.When) {
		return Plan{}, errBad
	}
	if t.Kind != restic.Rest { // there the address names the place
		t.Path = Folder
	}
	if err := t.Check(); err != nil {
		return Plan{}, err
	}
	if !validKey(s.Keys.ID) || !validKey(s.Keys.Secret) || !validKey(s.Password) || s.Keys != (restic.Keys{}) && t.Kind == restic.Disk || t.NeedsKeys() && (s.Keys.ID == "" || s.Keys.Secret == "") {
		return Plan{}, errBad
	}
	return Plan{Target: t, When: s.When, Metered: s.Metered, Same: s.Same}, nil
}

// Plan is the backup, without its secrets.
type Plan struct {
	Target  restic.Target `json:"target"`
	When    string        `json:"when"`
	Metered bool          `json:"metered"`
	Same    bool          `json:"same"`
	Host    string        `json:"host"`
	ReadyAt int64         `json:"ready_at"` // the repository is there
	KitAt   int64         `json:"kit_at"`   // the user has its password
}

// keep and weeks are not asked: the archives themselves rotate already.
var keep = restic.Keep{Daily: 7, Weekly: 4, Monthly: 6}

const weeks = 8

func (p Plan) ready() bool { return p.ReadyAt > 0 && p.KitAt > 0 }

type secret struct {
	Password string      `json:"password"`
	Keys     restic.Keys `json:"keys"`
}

// Archive is an app's archive in a run.
type Archive struct {
	App  string `json:"app"`
	File string `json:"file"`
	Size int64  `json:"size"`
}

// Stored is a run that is at the target.
type Stored struct {
	Snapshot string    `json:"snapshot"`
	Time     int64     `json:"time"`
	Host     string    `json:"host"`
	Archives []Archive `json:"archives"`
}

// State is what the unit has done.
type State struct {
	Runs   []proof.Run   `json:"runs"`  // newest first
	Tests  proof.History `json:"tests"` // newest first
	Stored []Stored      `json:"stored"`
	Last   int64         `json:"last"` // the last number given to a run or a test
	// Cleared is when the user last looked at an unusual run.
	Cleared int64 `json:"cleared"`
}

const (
	maxRuns   = 40
	maxTests  = 100
	maxStored = 40
)

func (s *State) lastOK() int64 {
	for _, r := range s.Runs {
		if r.Result != proof.Failed {
			return r.Started
		}
	}
	return 0
}

func (s *State) fails() (n int, last time.Time) {
	for _, r := range s.Runs {
		if r.Result != proof.Failed {
			break
		}
		if n++; n == 1 {
			last = time.UnixMilli(r.Ended)
		}
	}
	return n, last
}

func (s *State) add(r proof.Run) {
	s.Last++
	r.ID = s.Last
	s.Runs = slices.Insert(s.Runs, 0, r)
	s.Runs = s.Runs[:min(len(s.Runs), maxRuns)]
}

func (s *State) test(l []proof.Test) {
	for _, t := range l {
		s.Last++
		t.ID = s.Last
		s.Tests = slices.Insert(s.Tests, 0, t)
	}
	s.Tests = s.Tests[:min(len(s.Tests), maxTests)]
}

// unseen reports an unusual run that nobody has looked at yet.
func (s *State) unseen() bool {
	return slices.ContainsFunc(s.Runs, func(r proof.Run) bool { return r.Unusual && r.Started > s.Cleared })
}

// due says whether a run is.
func (p Plan) due(now time.Time, s *State) bool {
	if !p.ready() || p.When == ByHand {
		return false
	}
	every := 20 * time.Hour
	if p.When == Weekly {
		every = 7*24*time.Hour - 4*time.Hour
	}
	if ok := s.lastOK(); ok > 0 && now.Sub(time.UnixMilli(ok)) < every {
		return false
	}
	// After a failure it waits longer each time, 6 hours at most.
	n, last := s.fails()
	return n == 0 || now.Sub(last) >= min(time.Duration(n)*time.Hour, 6*time.Hour)-10*time.Minute
}

// What the unit is asked to do. Without a request it does what is due.
const (
	doMake    = "make"
	doRun     = "run"
	doTest    = "test"
	doMend    = "mend"
	doRestore = "restore"
)

type request struct {
	Do       string `json:"do"`
	Full     bool   `json:"full,omitempty"`     // test: restore everything
	Snapshot string `json:"snapshot,omitempty"` // restore
}

// Answer is how a request ended.
type Answer struct {
	Do     string    `json:"do"`
	At     int64     `json:"at"`
	Code   string    `json:"code"`
	Detail string    `json:"detail"`
	Put    []Archive `json:"put,omitempty"`  // restore: put back
	Kept   []Archive `json:"kept,omitempty"` // restore: was there already
}

// Progress is where the unit is.
type Progress struct {
	Phase   string  `json:"phase"`
	Files   int64   `json:"files"`
	Percent float64 `json:"percent"`
	Bytes   int64   `json:"bytes"`
	Total   int64   `json:"total"`
	Left    int64   `json:"left"`
}

// Files in Hearth's folder for this backup.
const (
	planFile     = "plan.json"
	secretFile   = "secret.json" // #nosec G101 -- a file's name
	stateFile    = "state.json"
	requestFile  = "request.json"
	answerFile   = "answer.json"
	progressFile = "progress.json"
	sampleFile   = "sample.json"
	lockFile     = "lock"
)

// Dir is that folder.
type Dir string

func (d Dir) at(name string) string { return filepath.Join(string(d), name) }

func (d Dir) make() error { return os.MkdirAll(string(d), 0o700) }

func (d Dir) plan() (Plan, bool) {
	var p Plan
	err := proof.ReadJSON(d.at(planFile), &p)
	return p, err == nil && p.Target.Check() == nil
}

func (d Dir) state() *State {
	s := &State{}
	_ = proof.ReadJSON(d.at(stateFile), s)
	if s.Runs == nil {
		s.Runs = []proof.Run{}
	}
	if s.Tests == nil {
		s.Tests = proof.History{}
	}
	if s.Stored == nil {
		s.Stored = []Stored{}
	}
	return s
}

func (d Dir) secret() (secret, error) {
	var s secret
	err := proof.ReadJSON(d.at(secretFile), &s)
	return s, err
}

var snapshotRe = lazyre.New(`^[0-9a-f]{64}$`)

// archiveAt reads an archive's or its manifest's path below the backups.
func archiveAt(top, path string) (app, file string, ok bool) {
	rest, ok := strings.CutPrefix(path, top+"/")
	if !ok {
		return "", "", false
	}
	app, file, ok = strings.Cut(rest, "/")
	if !ok || !spec.ValidName(app) {
		return "", "", false
	}
	stamp, isManifest := strings.CutSuffix(file, ".json")
	return app, file, backup.ValidArchive(file) || isManifest && backup.ValidArchive(backup.ArchiveName(stamp))
}
