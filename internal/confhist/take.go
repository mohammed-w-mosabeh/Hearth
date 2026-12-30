package confhist

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Commit is one commit of etckeeper, shown beside Hearth's own snapshots.
type Commit struct {
	Hash    string `json:"hash"`
	Time    int64  `json:"time"` // Unix ms
	Subject string `json:"subject"`
}

// Taker takes snapshots. It runs as root in a unit of its own.
type Taker struct {
	Store *Store
	Etc   string // the folder watched, /etc
	Sources
	// Commits lists etckeeper's commits, newest first; nil without one.
	Commits func(ctx context.Context) []Commit
	Now     func() time.Time
}

// Take records /etc if anything changed since the last snapshot, and returns
// what it stored: nil when nothing changed.
func (t *Taker) Take(ctx context.Context) (*Snapshot, error) {
	if err := t.Store.init(); err != nil {
		return nil, err
	}
	unlock, err := t.Store.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return t.take(ctx)
}

func (t *Taker) take(ctx context.Context) (*Snapshot, error) {
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	ids, err := t.Store.IDs()
	if err != nil {
		return nil, err
	}
	last, was := "", map[string]*Entry(nil)
	if len(ids) > 0 {
		last = ids[len(ids)-1]
		m, err := t.Store.readManifest(last)
		if err != nil {
			return nil, err
		}
		was = byID(m.Entries)
		if m.Rules != rules {
			// Read all again, under the new rules.
			for _, e := range m.Entries {
				e.Ino = 0
			}
		}
	}
	w := &walker{ctx: ctx, prev: was, put: t.Store.putContent}
	if err := w.root(t.Etc); err != nil {
		return nil, err
	}
	for id, e := range w.out {
		// Caught in the middle of a write: the next snapshot has it.
		if e.Why == WhyRead && was[id] != nil && was[id].Type == e.Type {
			w.out[id] = was[id]
		}
	}
	t.commits(ctx)
	_ = os.Chtimes(filepath.Join(t.Store.Dir, "lock"), time.Time{}, now()) // when it last looked
	snap := &Snapshot{Entries: len(w.out), Changes: []Change{}}
	if last != "" {
		list := compare(was, w.out)
		if len(list) == 0 {
			return nil, nil
		}
		before, err := time.Parse(idForm, last)
		if err != nil {
			return nil, err
		}
		snap.Since = before.UnixMilli()
		t.explain(ctx, list, w.out, before)
		snap.setChanges(list)
	}
	at := now().UTC()
	if snap.ID = at.Format(idForm); snap.ID <= last {
		// The clock was set back, or two in one millisecond.
		before, err := time.Parse(idForm, last)
		if err != nil {
			return nil, err
		}
		at = before.Add(time.Millisecond)
		snap.ID = at.Format(idForm)
	}
	snap.Time = at.UnixMilli()
	if err := t.Store.save(snap, w.out); err != nil {
		return nil, err
	}
	return snap, t.Store.Prune(now(), MaxBytes)
}

const commitsFile = "etckeeper.json"

// commits keeps etckeeper's list, and writes it only when it is another one.
func (t *Taker) commits(ctx context.Context) {
	if t.Commits == nil {
		return
	}
	path := filepath.Join(t.Store.Dir, commitsFile)
	list := t.Commits(ctx)
	if len(list) == 0 {
		_ = os.Remove(path)
		return
	}
	b, err := json.Marshal(list)
	if err != nil {
		return
	}
	if old, err := readBounded(path, maxMeta); err != nil || string(old) != string(b) {
		_ = write(path, b, false)
	}
}

func (s *Store) commitList() []Commit {
	var out []Commit
	if b, err := readBounded(filepath.Join(s.Dir, commitsFile), maxMeta); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// Looked is when a pass last ended.
func (s *Store) Looked() (time.Time, error) {
	fi, err := os.Stat(filepath.Join(s.Dir, "lock"))
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, ErrNone
	}
	if err != nil {
		return time.Time{}, err
	}
	return fi.ModTime(), nil
}
