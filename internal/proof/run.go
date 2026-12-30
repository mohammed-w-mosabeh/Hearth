package proof

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// Prover runs tests against a repository.
type Prover struct {
	Repo   restic.Repo
	Tmp    string // a private folder for restored files
	Sample func() (Sample, bool)
	Broken func(ctx context.Context, path string) bool
	Tell   func(phase string, s restic.Status)
	Now    func() time.Time
	Fits   func(dir string, bytes int64) bool // Fits, the function
}

// All runs the tests. err is what kept the repository from being opened.
func (p *Prover) All(ctx context.Context, tests []Test, err error, rehearse func(context.Context, *Test) error) []Test {
	out := []Test{}
	for _, t := range tests {
		t.Started, t.Bad, t.Ill = p.Now().UnixMilli(), []Bad{}, []Bad{}
		if err == nil {
			e := p.one(ctx, &t, rehearse)
			t.Judge(e)
			if e != nil && restic.CodeOf(e) != restic.Damaged {
				if c := (Coded{}); !errors.As(e, &c) {
					err = e // the next would end the same way
				}
			}
		} else {
			t.Judge(err)
		}
		t.Ended = p.Now().UnixMilli()
		out = append(out, t)
	}
	return out
}

func (p *Prover) one(ctx context.Context, t *Test, rehearse func(context.Context, *Test) error) error {
	p.Tell(t.Kind, restic.Status{})
	switch t.Kind {
	case Structure, Data:
		return p.check(ctx, t)
	case Restore:
		return p.restore(ctx, t)
	case Rehearsal:
		if rehearse != nil {
			return rehearse(ctx, t)
		}
	}
	return errors.New("unknown test")
}

func (p *Prover) check(ctx context.Context, t *Test) error {
	err := p.Repo.Check(ctx, t.Slice, t.Of)
	var e *restic.Error
	if !errors.As(err, &e) || e.Code != restic.Damaged {
		return err
	}
	t.Broken = e.Packs
	lost, lerr := p.Repo.Lost(ctx, e.Packs, 1000)
	if lerr != nil {
		return err // damaged, without names
	}
	l := make([]Bad, 0, len(lost))
	for _, f := range lost {
		l = append(l, Bad{f.Path, BadUnread, f.Run.UnixMilli()})
	}
	t.Add(l)
	return err
}

func (p *Prover) restore(ctx context.Context, t *Test) error {
	s, ok := p.Sample()
	if !ok || len(s.Files) == 0 {
		return Coded{CodeNoSample, ""}
	}
	t.Run = s.Run
	dir, err := os.MkdirTemp(p.Tmp, "restore-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	paths, need := make([]string, 0, len(s.Files)), int64(0)
	for _, f := range s.Files {
		paths, need = append(paths, f.Path), need+f.Size
	}
	if free := Room(dir); free >= 0 && free < need+(512<<20) {
		return Coded{CodeNoRoom, p.Tmp}
	}
	include := filepath.Join(dir, "include")
	if err := os.WriteFile(include, []byte(Wanted(paths)), 0o600); err != nil {
		return err
	}
	at := filepath.Join(dir, "files")
	_, _, _, err = p.Repo.Restore(ctx, s.Snapshot, at, include, func(x restic.Status) { p.Tell(t.Kind, x) })
	// Files that could not be restored are missing: Compare names them. Any
	// other error says that there was no restore to judge.
	if c := restic.CodeOf(err); err != nil && (c != restic.Damaged && c != restic.Failed || !there(at)) {
		return err
	}
	bad, ill, bytes := Compare(ctx, at, s, p.Broken)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	t.Files, t.Bytes, t.Ill = int64(len(s.Files)-len(bad)), bytes, append(t.Ill, ill...)
	t.Add(bad)
	if len(bad) > 0 && err != nil {
		_, t.Detail = Reason(err)
		return nil
	}
	return err
}

// Escape makes a pattern of restic (and of filepath.Glob) that matches this
// one path.
func Escape(path string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(path)
}

// Patterns is the text of restic's exclude file. There, a dollar sign begins
// a variable and spaces at the end of a line are lost. A path with a line
// break cannot be written down, so it is backed up.
func Patterns(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		if strings.ContainsAny(p, "\n\r") {
			continue
		}
		p = strings.ReplaceAll(Escape(p), "$", "$$")
		if t := strings.TrimRight(p, " \t"); t != p {
			p = t + strings.Repeat("?", len(p)-len(t))
		}
		b.WriteString(p + "\n")
	}
	return b.String()
}

// Wanted is the text of restic's include file. A line break matches any one
// letter.
func Wanted(paths []string) string {
	l := make([]string, len(paths))
	for i, p := range paths {
		l[i] = strings.NewReplacer("\n", "\x00", "\r", "\x00").Replace(p)
	}
	return strings.ReplaceAll(Patterns(l), "\x00", "?")
}

// Room is the free space of a folder's file system, -1 if nobody says.
func Room(dir string) int64 {
	for d := dir; ; d = filepath.Dir(d) {
		var st unix.Statfs_t
		if unix.Statfs(d, &st) == nil {
			return int64(st.Bavail) * st.Bsize // #nosec G115 -- a disk's size
		}
		if d == "/" {
			return -1
		}
	}
}

// Fits reports whether so many bytes leave 1 GB and a tenth of the disk free.
func Fits(dir string, bytes int64) bool {
	for d := dir; ; d = filepath.Dir(d) {
		var st unix.Statfs_t
		if unix.Statfs(d, &st) == nil {
			return int64(st.Bavail)*st.Bsize-bytes >= max(1<<30, int64(st.Blocks)*st.Bsize/10) // #nosec G115 -- a disk's size
		}
		if d == "/" {
			return true
		}
	}
}

// fresh drops from l what is in have.
func fresh(l, have []Bad) []Bad {
	return slices.DeleteFunc(l, func(b Bad) bool { return slices.ContainsFunc(have, func(x Bad) bool { return x.Path == b.Path }) })
}

// Rehearse restores all of a run into dir, which must be new, and reads it
// back.
func (p *Prover) Rehearse(ctx context.Context, t *Test, snapshot, dir string) error {
	size, err := p.Repo.Measure(ctx, snapshot, dir, "")
	if err != nil {
		return err
	}
	if !p.Fits(dir, size.Bytes+size.Bytes/20) {
		return Coded{CodeNoRoom, dir}
	}
	begun := p.Now()
	done, lost, n, err := p.Repo.Restore(ctx, snapshot, dir, "", func(x restic.Status) {
		if x.Percent > 0.01 {
			x.Left = int64(p.Now().Sub(begun).Seconds() * (1 - x.Percent) / x.Percent)
		}
		p.Tell(t.Kind, x)
	})
	t.Files, t.Bytes = done.Files, done.Bytes
	l := make([]Bad, 0, len(lost))
	for _, f := range lost {
		l = append(l, Bad{f.Path, BadUnread, t.Run})
	}
	t.Add(l)
	t.BadN = max(t.BadN, n)
	if s, ok := p.Sample(); ok && ctx.Err() == nil && s.Snapshot == snapshot {
		bad, ill, _ := Compare(ctx, dir, s, p.Broken)
		t.Ill = append(t.Ill, ill...)
		t.Add(fresh(bad, t.Bad))
	}
	return err
}
