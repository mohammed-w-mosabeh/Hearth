package confhist

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/linediff"
)

// Limits of one answer.
const (
	pageSnaps    = 40
	rowChanges   = 300 // of one snapshot in the timeline
	pageChanges  = 1500
	listPage     = 500
	maxDiffLines = 1200
	diffContext  = 3
	maxText      = 5000 // lines of one file
	maxHits      = 100
	MaxQuery     = 200
)

// Row is a changed path in a list.
type Row struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Type  string `json:"type"`
	When  int64  `json:"when,omitempty"`
	Cause Cause  `json:"cause"`
	Why   string `json:"why,omitempty"`  // the content is not kept
	Made  bool   `json:"made,omitempty"` // a program builds it from others
}

func row(c *Change) Row {
	e := c.At()
	r := Row{ID: e.ID, Path: e.Path, Kind: c.Kind, Type: e.Type, When: c.When, Cause: c.Cause, Made: Made(e.Path)}
	if e.Type == TypeFile {
		r.Why = e.Why
		if r.Why == "" && c.Old != nil {
			r.Why = c.Old.Why
		}
	}
	return r
}

// Point is one snapshot in the timeline.
type Point struct {
	ID      string `json:"id"`
	Time    int64  `json:"time"`
	Since   int64  `json:"since"`
	Entries int    `json:"entries"`
	Total   int    `json:"total"`
	Merged  int    `json:"merged,omitempty"`
	Changes []Row  `json:"changes"`
}

// Timeline is one page, newest first.
type Timeline struct {
	Points  []Point  `json:"points"`
	Commits []Commit `json:"commits"` // etckeeper's, of the same time
	Next    string   `json:"next,omitempty"`
}

// Status says what the store holds.
type Status struct {
	Count     int    `json:"count"`
	First     string `json:"first,omitempty"`
	Last      string `json:"last,omitempty"`
	Looked    int64  `json:"looked,omitempty"` // Unix ms
	Bytes     int64  `json:"bytes"`
	MaxBytes  int64  `json:"max_bytes"`
	Etckeeper bool   `json:"etckeeper"`
}

// Status reads the store's own figures.
func (s *Store) Status() (Status, error) {
	ids, err := s.IDs()
	if err != nil {
		return Status{}, err
	}
	st := Status{Count: len(ids), Bytes: s.Size(), MaxBytes: MaxBytes, Etckeeper: len(s.commitList()) > 0}
	if len(ids) > 0 {
		st.First, st.Last = ids[0], ids[len(ids)-1]
	}
	if t, err := s.Looked(); err == nil {
		st.Looked = t.UnixMilli()
	}
	return st, nil
}

// Timeline lists the snapshots before one, or the newest.
func (s *Store) Timeline(before string) (*Timeline, error) {
	ids, err := s.IDs()
	if err != nil {
		return nil, err
	}
	if before != "" {
		i, _ := slices.BinarySearch(ids, before)
		ids = ids[:i]
	}
	out := &Timeline{Points: []Point{}, Commits: []Commit{}}
	changes := 0
	for i := len(ids) - 1; i >= 0; i-- {
		if len(out.Points) >= pageSnaps || changes >= pageChanges {
			out.Next = ids[i+1]
			break
		}
		m, err := s.Snapshot(ids[i])
		if err != nil {
			continue // a damaged one hides no other
		}
		p := Point{ID: m.ID, Time: m.Time, Since: m.Since, Entries: m.Entries, Total: len(m.Changes) + m.More, Merged: m.Merged, Changes: []Row{}}
		for k := range m.Changes[:min(len(m.Changes), rowChanges)] {
			p.Changes = append(p.Changes, row(&m.Changes[k]))
		}
		changes += len(p.Changes)
		out.Points = append(out.Points, p)
	}
	from, to := int64(0), int64(0)
	if n := len(out.Points); n > 0 && out.Next != "" {
		from = out.Points[n-1].Time
	}
	if t, err := time.Parse(idForm, before); err == nil {
		to = t.UnixMilli()
	}
	for _, c := range s.commitList() {
		if c.Time >= from && (to == 0 || c.Time < to) {
			out.Commits = append(out.Commits, Commit{Hash: c.Hash, Time: c.Time, Subject: safeText(c.Subject)})
		}
	}
	return out, nil
}

// safeText is for texts of others, such as a commit's subject.
func safeText(s string) string {
	t, _ := maskLine("", s)
	return t
}

// List is one page of what a snapshot changed.
type List struct {
	Point
	Next int `json:"next,omitempty"`
}

// List pages through the changes of one snapshot.
func (s *Store) List(id string, page int) (*List, error) {
	m, err := s.Snapshot(id)
	if err != nil {
		return nil, err
	}
	out := &List{Point: Point{ID: m.ID, Time: m.Time, Since: m.Since, Entries: m.Entries, Total: len(m.Changes) + m.More, Merged: m.Merged, Changes: []Row{}}}
	from := min(page*listPage, len(m.Changes))
	to := min(from+listPage, len(m.Changes))
	for i := from; i < to; i++ {
		out.Changes = append(out.Changes, row(&m.Changes[i]))
	}
	if to < len(m.Changes) {
		out.Next = page + 1
	}
	return out, nil
}

// Side is one state of a path, without what is in it.
type Side struct {
	Type  string   `json:"type"`
	Mode  string   `json:"mode"`
	User  string   `json:"user"`
	Group string   `json:"group"`
	Size  int64    `json:"size"`
	Mtime int64    `json:"mtime"` // Unix ms
	Link  string   `json:"link,omitempty"`
	ACL   []string `json:"acl,omitempty"`
	Attrs []string `json:"attrs,omitempty"`
	Why   string   `json:"why,omitempty"`
}

func side(e *Entry) *Side {
	if e == nil {
		return nil
	}
	s := &Side{Type: e.Type, Mode: fmt.Sprintf("%04o", e.Mode), User: userName(e.UID), Group: groupName(e.GID), Size: e.Size, Mtime: e.Mtime / 1e6, Link: cleanLine(e.Link), Why: e.Why}
	for k, v := range e.Xattr {
		switch k {
		case "system.posix_acl_access":
			s.ACL = append(s.ACL, aclText(v, "")...)
		case "system.posix_acl_default":
			s.ACL = append(s.ACL, aclText(v, "default:")...)
		default:
			s.Attrs = append(s.Attrs, cleanLine(k))
		}
	}
	slices.Sort(s.Attrs)
	return s
}

func userName(id uint32) string {
	n := strconv.FormatUint(uint64(id), 10)
	if u, err := user.LookupId(n); err == nil {
		return cleanLine(u.Username)
	}
	return n
}

func groupName(id uint32) string {
	n := strconv.FormatUint(uint64(id), 10)
	if g, err := user.LookupGroupId(n); err == nil {
		return cleanLine(g.Name)
	}
	return n
}

// aclText reads the kernel's form of an ACL: a version, then entries of tag,
// permissions and ID.
func aclText(b []byte, prefix string) []string {
	if len(b) < 4 || binary.LittleEndian.Uint32(b) != 2 {
		return nil
	}
	var out []string
	for b = b[4:]; len(b) >= 8; b = b[8:] {
		tag, perm, id := binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint16(b[2:]), binary.LittleEndian.Uint32(b[4:])
		who := ""
		switch tag {
		case 0x02:
			who = "user:" + userName(id)
		case 0x08:
			who = "group:" + groupName(id)
		case 0x10:
			who = "mask:"
		default:
			continue // the owner, the group and the others are in the mode
		}
		p := []byte("---")
		for i, c := range "rwx" {
			if perm&(4>>i) != 0 {
				p[i] = byte(c) // #nosec G115 -- one of "rwx"
			}
		}
		out = append(out, prefix+who+":"+string(p))
	}
	return out
}

// Line is one line of a diff. A and B are its numbers on each side.
type Line struct {
	Op     string `json:"op"`
	A      int    `json:"a,omitempty"`
	B      int    `json:"b,omitempty"`
	Text   string `json:"text"`
	Masked bool   `json:"masked,omitempty"`
	Gap    bool   `json:"gap,omitempty"`
}

// Diff is a comparison, or the reason there is none.
type Diff struct {
	Lines     []Line `json:"lines"`
	Truncated bool   `json:"truncated,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
	Same      bool   `json:"same,omitempty"`
}

func splitLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// compareText finds the lines on the originals and masks what it shows, so a
// changed secret still shows as a change (S19, S29).
func compareText(path string, before, after []byte) *Diff {
	d := &Diff{Lines: []Line{}, Same: bytes.Equal(before, after)}
	if bytes.IndexByte(before, 0) >= 0 || bytes.IndexByte(after, 0) >= 0 {
		d.Binary = true
		return d
	}
	a, b := splitLines(before), splitLines(after)
	d.fill(a, b, func(s string) (string, bool) { return maskLine(path, s) })
	return d
}

// CompareMasked compares two texts that MaskText has made. Lines that are
// masked in both look alike, whatever they hold.
func CompareMasked(a, b []string) *Diff {
	d := &Diff{Lines: []Line{}, Same: slices.Equal(a, b)}
	d.fill(a, b, func(s string) (string, bool) { return s, strings.Contains(s, Masked) })
	return d
}

func (d *Diff) fill(a, b []string, show func(string) (string, bool)) {
	all := linediff.Edits(a, b)
	keep := make([]bool, len(all))
	for i, e := range all {
		if e.Op == ' ' {
			continue
		}
		for k := max(0, i-diffContext); k <= min(len(all)-1, i+diffContext); k++ {
			keep[k] = true
		}
	}
	gap := false
	for i, e := range all {
		if !keep[i] {
			gap = true
			continue
		}
		if len(d.Lines) >= maxDiffLines {
			d.Truncated = true
			break
		}
		if gap {
			d.Lines = append(d.Lines, Line{Op: " ", Gap: true})
			gap = false
		}
		l := Line{Op: string(e.Op), A: e.A + 1, B: e.B + 1}
		if e.Op == '+' {
			l.Text, l.Masked = show(b[e.B])
		} else {
			l.Text, l.Masked = show(a[e.A])
		}
		d.Lines = append(d.Lines, l)
	}
	if gap && len(d.Lines) > 0 && !d.Truncated {
		d.Lines = append(d.Lines, Line{Op: " ", Gap: true})
	}
}

// Detail is one path in two states.
type Detail struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Old   *Side  `json:"old,omitempty"`
	New   *Side  `json:"new,omitempty"`
	Diff  *Diff  `json:"diff,omitempty"` // of two contents that are both kept
	Cause *Cause `json:"cause,omitempty"`
	When  int64  `json:"when,omitempty"`
	// Refused says why an undo can never touch it.
	Refused string `json:"refused,omitempty"`
}

func (s *Store) detail(a, b *Entry) (*Detail, error) {
	e := cmp.Or(b, a)
	if e == nil {
		return nil, ErrNone
	}
	d := &Detail{ID: e.ID, Path: e.Path, Old: side(a), New: side(b)}
	if isRefused(e.Path) {
		d.Refused = "protected"
	}
	text := func(e *Entry) ([]byte, bool, error) {
		if e == nil || e.Type != TypeFile {
			return nil, true, nil
		}
		if e.SHA == "" {
			return nil, false, nil
		}
		b, err := s.Content(e.SHA)
		return b, err == nil, err
	}
	if (a == nil || a.Type != TypeFile) && (b == nil || b.Type != TypeFile) {
		return d, nil
	}
	x, ok1, err := text(a)
	if err != nil {
		return nil, err
	}
	y, ok2, err := text(b)
	if err != nil {
		return nil, err
	}
	if ok1 && ok2 {
		d.Diff = compareText(e.Path, x, y)
	}
	return d, nil
}

// Change is one path as a snapshot changed it.
func (s *Store) Change(id, entry string) (*Detail, error) {
	m, err := s.Snapshot(id)
	if err != nil {
		return nil, err
	}
	for i := range m.Changes {
		if c := &m.Changes[i]; c.At().ID == entry {
			d, err := s.detail(c.Old, c.New)
			if err == nil {
				d.Cause, d.When = &c.Cause, c.When
			}
			return d, err
		}
	}
	return nil, ErrNone
}

// Compare is one path in any two snapshots.
func (s *Store) Compare(entry, from, to string) (*Detail, error) {
	a, err := s.Entries(from)
	if err != nil {
		return nil, err
	}
	b, err := s.Entries(to)
	if err != nil {
		return nil, err
	}
	return s.detail(a[entry], b[entry])
}

// Version is a time from which a path was as it was.
type Version struct {
	Snapshot string `json:"snapshot"`
	Time     int64  `json:"time"`
	Kind     string `json:"kind"`
	Cause    Cause  `json:"cause"`
}

// Versions lists when a path changed, newest first, and the first snapshot.
func (s *Store) Versions(ctx context.Context, entry string) ([]Version, error) {
	ids, err := s.IDs()
	if err != nil {
		return nil, err
	}
	out := []Version{}
	for i, id := range ids {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		m, err := s.Snapshot(id)
		if err != nil {
			continue
		}
		if i == 0 {
			all, err := s.Entries(id)
			if err != nil {
				return nil, err
			}
			if all[entry] != nil {
				out = append(out, Version{Snapshot: id, Time: m.Time, Kind: "first"})
			}
			continue
		}
		for k := range m.Changes {
			if c := &m.Changes[k]; c.At().ID == entry {
				out = append(out, Version{Snapshot: id, Time: m.Time, Kind: c.Kind, Cause: c.Cause})
			}
		}
	}
	slices.Reverse(out)
	return out, nil
}

// Hit is a line that a search found, with the time it was there.
type Hit struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Text  string `json:"text"`
	From  string `json:"from"`            // the snapshot that first had it
	Since bool   `json:"since,omitempty"` // it was there from the start
	To    string `json:"to,omitempty"`    // the first that no longer had it
	Cause Cause  `json:"cause"`           // of its coming
}

// Hits is the answer to a search.
type Hits struct {
	Hits []Hit `json:"hits"`
	More bool  `json:"more,omitempty"` // there are others, or the time ran out
}

// CheckQuery refuses what cannot be looked for.
func CheckQuery(q string) error {
	if len(strings.TrimSpace(q)) < 2 || len(q) > MaxQuery || strings.ContainsFunc(q, isControl) {
		return errors.New("text must have 2 to 200 bytes on one line")
	}
	return nil
}

// Search finds when lines with a text appeared and went. It looks at what
// would be shown, so it cannot be used to guess a masked value.
func (s *Store) Search(ctx context.Context, q string) (*Hits, error) {
	if err := CheckQuery(q); err != nil {
		return nil, err
	}
	low := strings.ToLower(strings.TrimSpace(q))
	ids, err := s.IDs()
	if err != nil {
		return nil, err
	}
	out := &Hits{Hits: []Hit{}}
	open := map[string]map[string]int{} // entry -> line -> its hit
	seen := map[string][]string{}       // content -> lines found
	lines := func(e *Entry) []string {
		if e == nil || e.SHA == "" {
			return nil
		}
		if l, ok := seen[e.SHA]; ok {
			return l
		}
		var found []string
		if b, err := s.Content(e.SHA); err == nil && bytes.IndexByte(b, 0) < 0 {
			for _, l := range splitLines(b) {
				if !strings.Contains(strings.ToLower(l), low) {
					continue
				}
				if t, _ := maskLine(e.Path, l); strings.Contains(strings.ToLower(t), low) && !slices.Contains(found, t) {
					found = append(found, t)
				}
			}
		}
		seen[e.SHA] = found
		return found
	}
	step := func(id string, e *Entry, now []string, cause Cause, first bool) {
		had := open[e.ID]
		for l, i := range had {
			if !slices.Contains(now, l) {
				out.Hits[i].To = id
				delete(had, l)
			}
		}
		for _, l := range now {
			if _, ok := had[l]; ok {
				continue
			}
			if len(out.Hits) >= maxHits {
				out.More = true
				return
			}
			if had == nil {
				had = map[string]int{}
				open[e.ID] = had
			}
			had[l] = len(out.Hits)
			out.Hits = append(out.Hits, Hit{ID: e.ID, Path: e.Path, Text: l, From: id, Since: first, Cause: cause})
		}
	}
	for i, id := range ids {
		if i == 0 {
			m, err := s.readManifest(id)
			if err != nil {
				return nil, err
			}
			for _, e := range m.Entries {
				if ctx.Err() != nil {
					out.More = true
					break
				}
				step(id, e, lines(e), Cause{}, true)
			}
			continue
		}
		m, err := s.Snapshot(id)
		if err != nil {
			continue
		}
		for k := range m.Changes {
			if ctx.Err() != nil {
				out.More = true
				break
			}
			c := &m.Changes[k]
			step(id, c.At(), lines(c.New), c.Cause, false)
		}
	}
	slices.Reverse(out.Hits)
	return out, nil
}
