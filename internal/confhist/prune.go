package confhist

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Prune thins the store: every snapshot for 90 days, one a week for a year,
// then nothing; and less while it is over its size. The newest always stays.
// Changes of a dropped snapshot move into the next one that stays.
func (s *Store) Prune(now time.Time, maxBytes int64) error {
	ids, err := s.IDs()
	if err != nil || len(ids) < 2 {
		return err
	}
	drop := map[string]bool{}
	week := ""
	for i := len(ids) - 1; i >= 0; i-- { // the last of each week stays
		t, err := time.Parse(idForm, ids[i])
		if err != nil {
			continue
		}
		age := now.Sub(t)
		y, w := t.ISOWeek()
		k := strconv.Itoa(y) + "-" + strconv.Itoa(w)
		switch {
		case i == len(ids)-1 || age <= KeepAll:
		case age > KeepWeekly || k == week:
			drop[ids[i]] = true
			continue
		}
		week = k
	}
	if err := s.drop(ids, drop); err != nil {
		return err
	}
	if len(drop) > 0 {
		if err := s.sweep(); err != nil {
			return err
		}
	}
	for s.Size() > maxBytes {
		ids, err := s.IDs()
		if err != nil || len(ids) < 2 {
			return err
		}
		old := map[string]bool{}
		for _, id := range ids[:max(1, (len(ids)-1)/10)] {
			old[id] = true
		}
		if err := s.drop(ids, old); err != nil {
			return err
		}
		if err := s.sweep(); err != nil {
			return err
		}
	}
	return nil
}

// drop removes snapshots. The first one that stays after a dropped one takes
// over its changes, against the last that stays before; with none before,
// it becomes the first of the store.
func (s *Store) drop(ids []string, gone map[string]bool) error {
	before := "" // the last that stays
	var causes map[string]Change
	merged := 0
	for _, id := range ids {
		if gone[id] {
			if m, err := s.Snapshot(id); err == nil {
				if causes == nil {
					causes = map[string]Change{}
				}
				for _, c := range m.Changes {
					causes[c.At().ID] = c
				}
				merged += 1 + m.Merged
			} else {
				merged++
			}
			continue
		}
		if merged > 0 {
			if err := s.rebase(id, before, causes, merged); err != nil {
				return err
			}
			causes, merged = nil, 0
		}
		before = id
	}
	for id := range gone {
		// The small file first: without it the snapshot no longer counts.
		for _, ext := range []string{".json", ".gz"} {
			if err := os.Remove(s.snap(id + ext)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func (s *Store) rebase(id, before string, causes map[string]Change, merged int) error {
	m, err := s.Snapshot(id)
	if err != nil {
		return nil //nolint:nilerr // a damaged one stays as it is
	}
	m.Merged += merged
	if before == "" {
		m.Since, m.Changes, m.More, m.Merged = 0, []Change{}, 0, 0
		return s.saveMeta(m)
	}
	a, err := s.Entries(before)
	if err != nil {
		return err
	}
	b, err := s.Entries(id)
	if err != nil {
		return err
	}
	for _, c := range m.Changes {
		causes[c.At().ID] = c
	}
	list := compare(a, b)
	for i := range list {
		if c, ok := causes[list[i].At().ID]; ok {
			list[i].Cause, list[i].When = c.Cause, c.When
		} else {
			list[i].Cause.Kind = CauseUnknown
		}
	}
	m.setChanges(list)
	if t, err := time.Parse(idForm, before); err == nil {
		m.Since = t.UnixMilli()
	}
	return s.saveMeta(m)
}

func (m *Snapshot) setChanges(list []Change) {
	m.More = 0
	if len(list) > maxChanges {
		m.More = len(list) - maxChanges
		list = list[:maxChanges]
	}
	m.Changes = list
}

// sweep removes contents that no snapshot names, and what a cut-off run left.
func (s *Store) sweep() error {
	ids, err := s.IDs()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, id := range ids {
		m, err := s.readManifest(id)
		if err != nil {
			return err // rather keep too much
		}
		for _, e := range m.Entries {
			if e.SHA != "" {
				used[e.SHA] = true
			}
		}
	}
	dirs, err := os.ReadDir(filepath.Join(s.Dir, "blobs"))
	if err != nil {
		return err
	}
	for _, d := range dirs {
		dir := filepath.Join(s.Dir, "blobs", d.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, f := range files {
			if sha, ok := strings.CutSuffix(f.Name(), ".gz"); !ok || !used[sha] {
				if err := os.Remove(filepath.Join(dir, f.Name())); err != nil {
					return err
				}
			}
		}
	}
	snaps, err := os.ReadDir(filepath.Join(s.Dir, "snaps"))
	if err != nil {
		return err
	}
	for _, f := range snaps {
		id := strings.TrimSuffix(strings.TrimSuffix(f.Name(), ".gz"), ".json")
		if !slices.Contains(ids, id) {
			if err := os.Remove(s.snap(f.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
