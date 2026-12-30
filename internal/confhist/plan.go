package confhist

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// What a step does.
const (
	OpWrite  = "write"
	OpLink   = "link"
	OpMkdir  = "mkdir"
	OpMeta   = "meta" // mode, owner and attributes only
	OpRemove = "remove"
)

// Step brings one path from Now to Target. Either may be missing.
type Step struct {
	Op     string `json:"op"`
	Path   string `json:"path"`
	Now    *Entry `json:"now,omitempty"`
	Target *Entry `json:"target,omitempty"`
}

// Why a path is left out of an undo.
const (
	NoProtected = "protected" // accounts and the machine's identity
	NoContent   = "content"   // it was never kept
	NoFolder    = "folder"    // the folder it was in is gone
	NoType      = "type"      // a folder is where a file was, or the reverse
	NoOther     = "other"     // not a file, a folder or a link
	NoEmpty     = "not_empty" // a folder that holds other files
	NoSame      = "same"      // it already is as it was
)

// Left is a path that an undo leaves alone.
type Left struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Why    string `json:"why,omitempty"` // with NoContent
}

// Plan is everything an undo does. Its hash is what the user confirmed: it
// covers the state of each path now and after.
type Plan struct {
	Steps []Step `json:"steps"`
	Left  []Left `json:"left"`
	Hash  string `json:"hash"`
}

// Request asks for a plan. Sides: "old" is the state before the snapshot's
// change, "new" the state as the snapshot recorded it.
type Request struct {
	Snapshot string   `json:"snapshot"`
	Entries  []string `json:"entries"`
	Side     string   `json:"side"`
}

const maxUndo = 500

// Check refuses what no request can be.
func (r Request) Check() error {
	if !ValidID(r.Snapshot) {
		return errors.New("snapshot is not a snapshot's ID")
	}
	if r.Side != "old" && r.Side != "new" {
		return errors.New("side must be old or new")
	}
	if len(r.Entries) == 0 || len(r.Entries) > maxUndo {
		return errors.New("entries must have 1 to 500 IDs")
	}
	for i, e := range r.Entries {
		if !ValidEntry(e) || slices.Contains(r.Entries[:i], e) {
			return errors.New("entries must be different entry IDs")
		}
	}
	return nil
}

var hashRe = lazyre.New(`^[0-9a-f]{64}$`)

// ValidHash reports whether s has the form of a plan's hash.
func ValidHash(s string) bool { return hashRe.MatchString(s) }

// PlanUndo works out an undo against the newest snapshot.
func (s *Store) PlanUndo(r Request) (*Plan, error) {
	if err := r.Check(); err != nil {
		return nil, err
	}
	want := map[string]*Entry{} // the target, nil for "was not there"
	path := map[string]string{}
	if r.Side == "old" {
		m, err := s.Snapshot(r.Snapshot)
		if err != nil {
			return nil, err
		}
		for i := range m.Changes {
			c := &m.Changes[i]
			want[c.At().ID], path[c.At().ID] = c.Old, c.At().Path
		}
	} else {
		all, err := s.Entries(r.Snapshot)
		if err != nil {
			return nil, err
		}
		for id, e := range all {
			want[id], path[id] = e, e.Path
		}
	}
	_, now, err := s.latest()
	if err != nil {
		return nil, err
	}
	p := &Plan{Steps: []Step{}, Left: []Left{}}
	for _, id := range r.Entries {
		if path[id] == "" {
			return nil, ErrNone
		}
		p.add(path[id], now[id], want[id])
	}
	p.finish(now)
	return p, nil
}

// PlanMerge works out the answer to a waiting file: keep "mine" or take the
// "package"'s version.
func (s *Store) PlanMerge(entry, keep string) (*Plan, error) {
	if !ValidEntry(entry) || (keep != HoldsMine && keep != HoldsPackage) {
		return nil, errors.New("not an entry, or keep is neither mine nor package")
	}
	_, now, err := s.latest()
	if err != nil {
		return nil, err
	}
	w := now[entry]
	if w == nil || w.Type != TypeFile || waitingFor(w.Path) == "" {
		return nil, ErrNone
	}
	p := &Plan{Steps: []Step{}, Left: []Left{}}
	if holds(w.Path) == keep {
		// The waiting file is the one to have: its text goes into the file in
		// place, which keeps its own mode and owner.
		t := waitingFor(w.Path)
		cur := now[entryID(t)]
		target := *w
		target.ID, target.Path = entryID(t), t
		if cur != nil {
			target.Mode, target.UID, target.GID, target.Xattr = cur.Mode, cur.UID, cur.GID, cur.Xattr
		}
		p.add(t, cur, &target)
	}
	if len(p.Left) == 0 || p.Left[0].Reason == NoSame {
		p.Left = []Left{}
		p.add(w.Path, w, nil)
	}
	p.finish(now)
	return p, nil
}

func (p *Plan) leave(path, reason, why string) {
	p.Left = append(p.Left, Left{ID: entryID(path), Path: path, Reason: reason, Why: why})
}

func (p *Plan) add(path string, now, target *Entry) {
	step := Step{Path: path, Now: now, Target: target}
	switch {
	case isRefused(path):
		p.leave(path, NoProtected, "")
		return
	case now == nil && target == nil, now != nil && target != nil && sameContent(now, target) && sameMeta(now, target):
		p.leave(path, NoSame, "")
		return
	case target != nil && target.Type == TypeOther, now != nil && now.Type == TypeOther:
		p.leave(path, NoOther, "")
		return
	case target == nil:
		step.Op = OpRemove
	case now != nil && now.Type != target.Type && (now.Type == TypeDir || target.Type == TypeDir):
		p.leave(path, NoType, "")
		return
	case target.Type == TypeDir && now == nil:
		step.Op = OpMkdir
	case now != nil && sameContent(now, target):
		step.Op = OpMeta
	case target.Type == TypeLink:
		if target.Link == "" {
			p.leave(path, NoContent, WhyRead)
			return
		}
		step.Op = OpLink
	case target.SHA == "":
		p.leave(path, NoContent, target.Why)
		return
	default:
		step.Op = OpWrite
	}
	p.Steps = append(p.Steps, step)
}

// finish orders the steps, drops those that cannot be done and signs it.
func (p *Plan) finish(now map[string]*Entry) {
	makes, removes := map[string]bool{}, map[string]bool{}
	for _, s := range p.Steps {
		makes[s.Path] = s.Op == OpMkdir
		removes[s.Path] = s.Op == OpRemove
	}
	// A folder that goes must be empty by then.
	full := map[string]bool{}
	for _, e := range now {
		if d := path.Dir(e.Path); d != "." && !removes[e.Path] {
			full[d] = true
		}
	}
	steps := p.Steps
	slices.SortStableFunc(steps, func(a, b Step) int { return cmp.Compare(b.Path, a.Path) }) // the deepest first
	p.Steps = []Step{}
	for _, s := range steps {
		if s.Op == OpRemove && s.Now.Type == TypeDir && full[s.Path] {
			p.leave(s.Path, NoEmpty, "")
			full[path.Dir(s.Path)] = true
			continue
		}
		p.Steps = append(p.Steps, s)
	}
	for {
		n := len(p.Steps)
		p.Steps = slices.DeleteFunc(p.Steps, func(s Step) bool {
			d := path.Dir(s.Path)
			if s.Op == OpRemove || d == "." {
				return false
			}
			if e := now[entryID(d)]; e != nil && e.Type == TypeDir && !removes[d] || makes[d] {
				return false
			}
			makes[s.Path] = false
			p.leave(s.Path, NoFolder, "")
			return true
		})
		if len(p.Steps) == n {
			break
		}
	}
	rank := func(s Step) int {
		switch {
		case s.Op == OpMkdir:
			return 0
		case s.Op == OpRemove && s.Now.Type == TypeDir:
			return 3
		case s.Op == OpRemove:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(p.Steps, func(a, b Step) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		if rank(a) == 3 {
			return cmp.Compare(b.Path, a.Path)
		}
		return cmp.Compare(a.Path, b.Path)
	})
	slices.SortFunc(p.Left, func(a, b Left) int { return cmp.Compare(a.Path, b.Path) })
	b, err := json.Marshal(p.Steps)
	if err != nil {
		return // entries always marshal; an empty hash is never accepted
	}
	sum := sha256.Sum256(b)
	p.Hash = hex.EncodeToString(sum[:])
}

// PreviewStep is a step as the user sees it before saying yes.
type PreviewStep struct {
	Op string `json:"op"`
	Detail
}

// Preview is a plan with the exact result of each step.
type Preview struct {
	Hash  string        `json:"hash"`
	Steps []PreviewStep `json:"steps"`
	Left  []Left        `json:"left"`
	// Checks are the programs that look at the result before it is live.
	Checks []string `json:"checks"`
}

const maxPreviewDiffs = 60

// Preview shows what a plan would do.
func (s *Store) Preview(p *Plan) (*Preview, error) {
	out := &Preview{Hash: p.Hash, Steps: []PreviewStep{}, Left: p.Left, Checks: []string{}}
	for i, st := range p.Steps {
		ps := PreviewStep{Op: st.Op}
		if i < maxPreviewDiffs {
			d, err := s.detail(st.Now, st.Target)
			if err != nil {
				return nil, err
			}
			ps.Detail = *d
		} else {
			ps.Detail = Detail{ID: entryID(st.Path), Path: st.Path, Old: side(st.Now), New: side(st.Target)}
		}
		out.Steps = append(out.Steps, ps)
	}
	for _, c := range checksFor(p) {
		if !slices.Contains(out.Checks, c.label) {
			out.Checks = append(out.Checks, c.label)
		}
	}
	return out, nil
}

// hidden says whether a path is a temporary file of an undo.
func hidden(p string) bool { return strings.HasPrefix(path.Base(p), tmpPrefix) }
