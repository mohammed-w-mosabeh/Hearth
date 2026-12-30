package proof

import (
	"slices"

	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// Partial is a run that could not read some files. A run is OK or Failed
// otherwise, like a test.
const Partial = "partial"

// Run is one run of a plan, as history keeps it.
type Run struct {
	ID       int64           `json:"id"`
	Plan     string          `json:"plan"`
	Started  int64           `json:"started"`
	Ended    int64           `json:"ended"`
	Result   string          `json:"result"` // ok, partial, or failed
	Code     string          `json:"code"`   // why, a restic.Code or one of ours
	Detail   string          `json:"detail"`
	Snapshot string          `json:"snapshot"`
	Files    int64           `json:"files"`
	New      int64           `json:"new"`
	Changed  int64           `json:"changed"`
	Gone     int64           `json:"gone"`
	Bytes    int64           `json:"bytes"`
	Added    int64           `json:"added"` // new data at the target
	Unread   []restic.Unread `json:"unread"`
	UnreadN  int             `json:"unread_count"`
	Pruned   bool            `json:"pruned"`
	Unusual  bool            `json:"unusual"` // far more changed or went than usual
	Mended   bool            `json:"mended"`  // what was broken at the target was stored again
}

// Unusual reports a run that changed or lost far more files than the ones
// before it: a mistake, or a program that encrypts files for ransom. The
// first runs have nothing to be compared with.
func Unusual(r Run, before []Run) bool {
	touched := r.Changed + r.Gone
	total := r.Files + r.Gone
	if touched < 200 || touched*10 < total { // under a tenth is never one
		return false
	}
	var usual []int64
	for _, b := range before {
		if b.Result != Failed && b.Snapshot != "" && !b.Unusual {
			usual = append(usual, b.Changed+b.Gone)
		}
	}
	if len(usual) < 2 {
		return touched*2 > total && len(before) > 0
	}
	slices.Sort(usual)
	return touched > 5*max(usual[len(usual)/2], 50)
}
