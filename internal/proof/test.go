package proof

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// The tests. One that could not run says so and is never taken for one that
// passed.
const (
	Structure = "structure" // all parts are there and fit together
	Data      = "data"      // a slice of the stored data, read back
	Restore   = "sample"    // files restored and compared
	Rehearsal = "rehearsal" // everything restored
)

// Results of a test.
const (
	OK     = "ok"
	Failed = "failed"
	NotRun = "not_run"
)

// Codes of our own, beside restic's.
const (
	CodeFiles    = "files"     // some files did not come back as they were
	CodeNoSample = "no_sample" // no run has left files to compare with yet
	CodeNoRoom   = "no_room"   // too little free space here
	CodeNoPlace  = "no_place"  // the target's folder cannot be written
	CodeOther    = "failed"
)

// Coded is an error that the page has words for.
type Coded struct{ Code, Detail string }

func (c Coded) Error() string { return c.Code + ": " + c.Detail }

// Reason is an error's code, and restic's own text if there is one.
func Reason(err error) (code, detail string) {
	var r *restic.Error
	var c Coded
	switch {
	case err == nil:
		return "", ""
	case errors.As(err, &r):
		return string(r.Code), r.Detail
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return string(restic.Stopped), ""
	case errors.As(err, &c):
		return c.Code, c.Detail
	}
	return CodeOther, err.Error()
}

// Test is one test and what it found.
type Test struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
	Result  string `json:"result"` // ok, failed or not_run
	Code    string `json:"code"`
	Detail  string `json:"detail"`
	Slice   int    `json:"slice,omitempty"` // of the data
	Of      int    `json:"of,omitempty"`
	Run     int64  `json:"run,omitempty"` // the run that was restored
	Files   int64  `json:"files"`
	Bytes   int64  `json:"bytes"`
	Bad     []Bad  `json:"bad"` // the first of them
	BadN    int    `json:"bad_count"`
	Ill     []Bad  `json:"ill"`           // came back as they were, but are damaged on this machine too
	Dir     string `json:"dir,omitempty"` // of a rehearsal that was kept
	// Broken are the packs at the target, for the repair.
	Broken []string `json:"broken,omitempty"`
}

// MaxBad is how many files a test names.
const MaxBad = 20

// Add notes files that did not come back.
func (t *Test) Add(l []Bad) {
	t.BadN += len(l)
	t.Bad = append(t.Bad, l[:min(len(l), max(MaxBad-len(t.Bad), 0))]...)
}

// Skip notes that the test did not run.
func (t *Test) Skip(code, detail string, from, to time.Time) {
	t.Started, t.Ended, t.Result, t.Code, t.Detail, t.Bad, t.Ill = from.UnixMilli(), to.UnixMilli(), NotRun, code, detail, []Bad{}, []Bad{}
}

// Judge tells a backup that is broken from a test that could not look.
func (t *Test) Judge(err error) {
	if err == nil {
		if t.BadN == 0 {
			t.Result = OK
			return
		}
		t.Result, t.Code = Failed, cmp.Or(t.Code, CodeFiles)
		return
	}
	t.Code, t.Detail = Reason(err)
	switch restic.Code(t.Code) {
	case restic.Damaged, restic.Password, restic.NoRepo:
		t.Result = Failed
	default:
		t.Result = NotRun
		if t.BadN > 0 {
			t.Result, t.Code = Failed, CodeFiles
		}
	}
}

// History is the tests of a backup, newest first.
type History []Test

// Latest is the newest test of a kind that came to a result, or with any the
// newest at all.
func (h History) Latest(kind string, any bool) *Test {
	for i := range h {
		if t := &h[i]; t.Kind == kind && (any || t.Result != NotRun) {
			return t
		}
	}
	return nil
}

// Proven is when files last came back as they were.
func (h History) Proven() int64 {
	for _, t := range h {
		if (t.Kind == Restore || t.Kind == Rehearsal) && t.Result == OK {
			return t.Started
		}
	}
	return 0
}

// Broken is a failed test that no later one of its kind has refuted, the
// gravest kind first.
func (h History) Broken() *Test {
	for _, k := range []string{Restore, Rehearsal, Structure, Data} {
		if t := h.Latest(k, false); t != nil && t.Result == Failed {
			return t
		}
	}
	return nil
}

// Packs are the broken ones that the last tests named.
func (h History) Packs() []string {
	out := []string{}
	for _, k := range []string{Structure, Data} {
		if t := h.Latest(k, false); t != nil && t.Result == Failed {
			for _, p := range t.Broken {
				if !slices.Contains(out, p) {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// Round is how far the reading back of all data is.
type Round struct {
	Done int `json:"done"`
	Of   int `json:"of"`
}

// Round is the slice that was read last, of all of them.
func (h History) Round(of int) Round {
	r := Round{Of: of}
	for _, t := range h {
		if t.Kind == Data && t.Result == OK && t.Of == of {
			r.Done = t.Slice
			break
		}
	}
	return r
}

// When tests are due.
const (
	everyWeek = 7*24*time.Hour - 6*time.Hour
	everyDay  = 18 * time.Hour
	againIn   = 6 * time.Hour // after a test that could not run
	// Unproven is how long no restore may have been proven before that is a
	// trouble of its own.
	Unproven = 21 * 24 * time.Hour
)

// Slices is in how many parts all data is read back within some weeks.
func Slices(daily bool, weeks int) int {
	if daily {
		return min(weeks*7, 256)
	}
	return weeks
}

// Case is what the tests that are due depend on.
type Case struct {
	Now    time.Time
	LastOK int64 // the last run that was stored
	Mended int64 // the last run that repaired something
	Daily  bool
	Of     int  // slices of the data
	All    bool // whatever is due
}

// Due lists the tests that are due.
func (h History) Due(c Case) []Test {
	out := []Test{}
	if c.LastOK == 0 {
		return out
	}
	due := func(kind string, every time.Duration) bool {
		if c.All {
			return true
		}
		last, tried := h.Latest(kind, false), h.Latest(kind, true)
		if last != nil && last.Result == Failed && last.Started < c.Mended {
			return true // was it repaired?
		}
		if tried != nil && tried.Result == NotRun && c.Now.Sub(time.UnixMilli(tried.Ended)) < againIn {
			return false
		}
		return last == nil || c.Now.Sub(time.UnixMilli(last.Started)) >= every
	}
	if due(Structure, everyWeek) {
		out = append(out, Test{Kind: Structure})
	}
	// After a failure the next run is restored at once.
	if s := h.Latest(Restore, false); due(Restore, everyWeek) || s != nil && s.Result == Failed && c.LastOK > s.Run && due(Restore, time.Hour) {
		out = append(out, Test{Kind: Restore})
	}
	every := everyWeek
	if c.Daily {
		every = everyDay
	}
	if due(Data, every) {
		next := h.Round(c.Of).Done%c.Of + 1
		if t := h.Latest(Data, false); t != nil && t.Result == Failed && t.Of == c.Of {
			next = t.Slice // until it can be read
		}
		out = append(out, Test{Kind: Data, Slice: next, Of: c.Of})
	}
	return out
}
