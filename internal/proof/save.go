package proof

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// CodeEmpty: nothing would be backed up.
const CodeEmpty = "empty"

// Save is one run: repair if asked, store, choose what the next restore has
// to bring back, tidy.
type Save struct {
	Repo    restic.Repo
	Dir     string // a private folder for the lists
	Folders []string
	Skip    []string
	Host    string
	Canary  string // a file that is stored too, "" for none
	Local   bool   // the target is near, so the sample may be large
	Before  []Run  // earlier runs, newest first
	Keep    restic.Keep
	Prune   bool
	// Mend drops what is broken at the target first: Packs, which a test
	// found, and all that a look at every byte there finds.
	Mend   bool
	Packs  []string
	Sample string // the file for the sample
	Tell   func(phase string, s restic.Status)
	Now    func() time.Time
}

func within(path, dir string) bool { return path == dir || strings.HasPrefix(path, dir+"/") }

// Do fills run in. A code means that the run is stored, but something after
// it did not work.
func (s *Save) Do(ctx context.Context, run *Run) (code, detail string, err error) {
	if s.Mend {
		s.Tell("mend", restic.Status{})
		// All data is read, whatever is known: a test reads one slice and stops
		// there, and a target with one bad pack often has more.
		packs := slices.Clone(s.Packs)
		var e *restic.Error
		if err := s.Repo.Check(ctx, 1, 1); errors.As(err, &e) && e.Code == restic.Damaged {
			for _, p := range e.Packs {
				if !slices.Contains(packs, p) {
					packs = append(packs, p)
				}
			}
		} else if err != nil {
			return "", "", err
		}
		if err := s.Repo.Repair(ctx, packs); err != nil {
			return "", "", err
		}
	}
	folders := s.Folders
	if s.Canary != "" {
		if !slices.ContainsFunc(folders, func(f string) bool { return within(s.Canary, f) }) {
			folders = append(slices.Clone(folders), s.Canary)
		}
		time.Sleep(Settle) // so that it is at rest
	}
	from, exclude := filepath.Join(s.Dir, "from"), filepath.Join(s.Dir, "exclude")
	if err := errors.Join(os.WriteFile(from, []byte(strings.Join(folders, "\x00")+"\x00"), 0o600),
		os.WriteFile(exclude, []byte(Patterns(s.Skip)), 0o600)); err != nil {
		return "", "", err
	}
	defer func() { _, _ = os.Remove(from), os.Remove(exclude) }()
	begun := s.Now()
	sum, unread, n, err := s.Repo.Backup(ctx, s.Host, from, exclude, s.Mend, func(x restic.Status) {
		x.Percent = max(x.Percent, 0.001)
		s.Tell("save", x)
	})
	run.Snapshot, run.Files, run.New, run.Changed, run.Bytes, run.Added = sum.Snapshot, sum.Files, sum.FilesNew, sum.FilesChanged, sum.Bytes, sum.Added
	if s.Canary != "" { // Hearth's own file is no news to the user
		if run.Changed > 0 {
			run.Changed--
		} else if run.New > 0 {
			run.New--
		}
	}
	run.Unread, run.UnreadN = append(run.Unread, unread...), n
	partial := restic.CodeOf(err) == restic.Partial && sum.Snapshot != ""
	if err != nil && !partial {
		return "", "", err
	}
	if sum.Files == 0 {
		return "", "", Coded{Code: CodeEmpty}
	}
	for _, b := range s.Before {
		if b.Snapshot != "" && b.Result != Failed {
			run.Gone = max(b.Files-sum.FilesUnchanged-sum.FilesChanged, 0)
			break
		}
	}
	run.Unusual = Unusual(*run, s.Before)
	run.Result = OK
	if partial {
		run.Result, run.Code = Partial, string(restic.Partial)
	}
	// Now, while hardly anything has changed since: what the next real
	// restore has to bring back.
	s.Tell("hash", restic.Status{})
	missed := make([]string, 0, len(unread))
	for _, u := range unread {
		missed = append(missed, u.Path)
	}
	if files, err := Choose(ctx, s.Folders, slices.Concat(s.Skip, missed), begun, s.Local, s.Canary); err == nil {
		if err := WriteJSON(s.Sample, Sample{Snapshot: sum.Snapshot, Run: run.Started, Files: files}); err != nil {
			code, detail = "sample", err.Error()
		}
	}
	after := func(what string, err error) bool {
		if err != nil {
			c, d := Reason(err)
			code, detail = what, c+": "+d
		}
		return err == nil
	}
	if s.Mend {
		s.Tell("mend", restic.Status{})
		run.Mended = after("mend", s.Repo.RepairRuns(ctx))
	}
	if s.Prune && !partial && !run.Unusual {
		s.Tell("tidy", restic.Status{})
		// The run itself is stored. Without this, old runs just stay longer.
		run.Pruned = after("tidy", s.Repo.Forget(ctx, s.Host, s.Keep))
	}
	return code, detail, nil
}
