package filebackup

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// Ask is what the page wants from the stored runs.
type Ask struct {
	Snapshot string   `json:"snapshot,omitempty"`
	Path     string   `json:"path,omitempty"`  // a folder to list, a file to look at
	Query    string   `json:"query,omitempty"` // part of a name
	Paths    []string `json:"paths,omitempty"` // to restore
	// Place puts them where they were. What is there goes to the trash.
	Place bool   `json:"place,omitempty"`
	To    string `json:"to,omitempty"`  // else the folder that gets a new one
	Dir   string `json:"dir,omitempty"` // the new one, named by hearthd
	Keep  bool   `json:"keep,omitempty"`
	Time  int64  `json:"time,omitempty"` // when the run was
}

const (
	maxPaths   = 200
	maxText    = 256 << 10
	maxPicture = 3 << 20
)

var snapshotRe = lazyre.New(`^[0-9a-f]{64}$`)

// stored says whether p can be the path of a stored file. Linux allows nearly
// everything in one.
func stored(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && len(p) <= 4096 && !strings.Contains(p, "\x00") && utf8.ValidString(p)
}

// check refuses what no page of ours sends.
func (a Ask) check(do string) error {
	if a.Snapshot != "" && !snapshotRe.MatchString(a.Snapshot) || a.Path != "" && !stored(a.Path) || len(a.Paths) > maxPaths || a.Time < 0 ||
		a.To != "" && !cleanDir(a.To) || a.Dir != "" && (a.To == "" || !cleanDir(a.Dir) || filepath.Dir(a.Dir) != a.To) {
		return errBad
	}
	for i, p := range a.Paths {
		if !stored(p) || p == "/" || slices.ContainsFunc(a.Paths[:i], func(o string) bool { return under(p, o) || under(o, p) }) {
			return errBad
		}
	}
	ok := false
	switch do {
	case DoRuns:
		ok = true
	case DoList, DoPeek:
		ok = a.Snapshot != "" && a.Path != ""
	case DoFind:
		ok = a.Path != "" || len(a.Query) >= 2 && len(a.Query) <= 200 && !strings.ContainsFunc(a.Query, unicode.IsControl) && utf8.ValidString(a.Query)
	case DoSize, DoRestore:
		ok = a.Snapshot != "" && len(a.Paths) > 0 && a.Place != (a.To != "")
	}
	if !ok {
		return errBad
	}
	return nil
}

// RunInfo is a run in the repository, whoever made it.
type RunInfo struct {
	Snapshot string   `json:"snapshot"`
	Time     int64    `json:"time"`
	Host     string   `json:"host"`
	Paths    []string `json:"paths"`
	Files    int64    `json:"files"`
	Bytes    int64    `json:"bytes"`
}

// Found is a list of files.
type Found struct {
	Nodes []restic.Node `json:"nodes"`
	More  bool          `json:"more"` // there are more than the list has
}

// Peek is the beginning of a stored file.
type Peek struct {
	Kind string `json:"kind"` // text, picture or other
	Text string `json:"text,omitempty"`
	URL  string `json:"url,omitempty"` // of a picture: data:
	More bool   `json:"more"`
}

// Size is what a restore would do.
type Size struct {
	Files int64    `json:"files"`
	Bytes int64    `json:"bytes"`
	Free  int64    `json:"free"`
	There []string `json:"there"` // would go to the trash
}

// Restored is what a restore did.
type Restored struct {
	Dir     string      `json:"dir"`
	Files   int64       `json:"files"`
	Bytes   int64       `json:"bytes"`
	Done    []string    `json:"done"`    // what came back, where it is now
	Trashed []string    `json:"trashed"` // was there and is in the trash
	Bad     []proof.Bad `json:"bad"`
	BadN    int         `json:"bad_count"`
}

// browse answers what the page wants to see of the runs.
func (w *worker) browse(ctx context.Context) Answer {
	a := w.req.Ask
	if err := errors.Join(a.check(w.req.Do), w.present()); err != nil {
		return failed(err)
	}
	r, err := w.repo(ctx)
	if err != nil {
		return failed(err)
	}
	w.tell(Progress{Phase: "open"})
	switch w.req.Do {
	case DoRuns:
		l, err := r.Runs(ctx, "")
		if err != nil {
			return failed(err)
		}
		out := []RunInfo{}
		for _, s := range slices.Backward(l) {
			out = append(out, RunInfo{s.ID, s.Time.UnixMilli(), s.Host, s.Paths, s.Summary.Files, s.Summary.Bytes})
		}
		return Answer{Runs: out}
	case DoList:
		l, more, found, err := r.List(ctx, a.Snapshot, a.Path)
		if err != nil {
			return failed(err)
		}
		if !found && a.Path != "/" {
			return Answer{Code: codeNotThere}
		}
		return Answer{Found: &Found{l, more}}
	case DoFind:
		pattern := "*" + proof.Escape(a.Query) + "*"
		if a.Path != "" {
			pattern = strings.NewReplacer("\n", "?", "\r", "?").Replace(proof.Escape(a.Path))
		}
		l, more, err := r.Find(ctx, "", pattern)
		if err != nil {
			return failed(err)
		}
		if a.Path != "" { // the case of letters matters here
			l = slices.DeleteFunc(l, func(n restic.Node) bool { return n.Path != a.Path })
		}
		return Answer{Found: &Found{l, more}}
	case DoPeek:
		b, cut, err := r.Dump(ctx, a.Snapshot, a.Path, maxPicture)
		if err != nil {
			return failed(err)
		}
		return Answer{Peek: peek(b, cut)}
	case DoSize:
		return w.size(ctx, r)
	}
	return Answer{Code: codeOther, Detail: "unknown job"}
}

const codeNotThere = "not_there" // no such folder or file in that run

var pictures = []string{"image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp"}

// peek decides by the content what may be shown. A picture that is a
// document, like SVG, is shown as text.
func peek(b []byte, cut bool) *Peek {
	if t := http.DetectContentType(b); slices.Contains(pictures, t) {
		if cut {
			return &Peek{Kind: "other", More: true}
		}
		return &Peek{Kind: "picture", URL: "data:" + t + ";base64," + base64.StdEncoding.EncodeToString(b)}
	}
	if len(b) > maxText {
		b, cut = b[:maxText], true
	}
	if cut { // not through the middle of a letter
		for i := 0; i < utf8.UTFMax && len(b) > 0 && !utf8.Valid(b); i++ {
			b = b[:len(b)-1]
		}
	}
	if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return &Peek{Kind: "other", More: cut}
	}
	return &Peek{Kind: "text", Text: string(b), More: cut}
}

func (w *worker) include(paths []string) (string, error) {
	f := filepath.Join(w.dir, "tmp", "include")
	return f, os.WriteFile(f, []byte(proof.Wanted(paths)), 0o600)
}

func (w *worker) size(ctx context.Context, r restic.Repo) Answer {
	a := w.req.Ask
	include, err := w.include(a.Paths)
	if err != nil {
		return failed(err)
	}
	m, err := r.Measure(ctx, a.Snapshot, filepath.Join(w.dir, "tmp", "none"), include)
	if err != nil {
		return failed(err)
	}
	if m.Files == 0 {
		return Answer{Code: codeNotThere}
	}
	s := &Size{Files: m.Files, Bytes: m.Bytes, There: []string{}}
	at := a.To
	if a.Place {
		at = filepath.Dir(a.Paths[0])
		for _, p := range a.Paths {
			if err := w.mayReplace(p); err != nil {
				return failed(err)
			}
			if _, err := os.Lstat(p); err == nil {
				s.There = append(s.There, p)
			}
		}
	}
	s.Free = proof.Room(at)
	return Answer{Size: s}
}

const (
	codeWide    = "too_wide" // restoring this in place would replace too much
	codeOutside = "outside"  // it is not in the folders of this backup
)

// mayReplace refuses to put anything in place of a whole folder of the plan,
// of the home, of Hearth's own folders or of the trash.
func (w *worker) mayReplace(p string) error {
	if w.topOf(p) == "" {
		return coded{Code: codeOutside, Detail: p}
	}
	for _, k := range append(slices.Clone(w.req.Plan.Folders), w.req.Home) {
		if under(k, p) {
			return coded{Code: codeWide, Detail: p}
		}
	}
	for _, k := range slices.Concat(w.req.Own, w.req.Never, []string{w.req.Trash}) {
		if k != "" && (under(k, p) || under(p, k)) {
			return coded{Code: codeWide, Detail: p}
		}
	}
	return nil
}

// topOf is the folder of the plan that p is in.
func (w *worker) topOf(p string) string {
	for _, f := range w.req.Plan.Folders {
		if p != f && under(p, f) {
			return f
		}
	}
	return ""
}

// restore writes files of a run into a new folder, or in place of those that
// are there now.
func (w *worker) restore(ctx context.Context) Answer {
	a := w.req.Ask
	if err := errors.Join(a.check(DoRestore), w.present()); err != nil {
		return failed(err)
	}
	r, err := w.repo(ctx)
	if err != nil {
		return failed(err)
	}
	w.tell(Progress{Phase: "restore"})
	out := &Restored{Dir: a.Dir, Done: []string{}, Trashed: []string{}, Bad: []proof.Bad{}}
	if a.Place {
		err = w.inPlace(ctx, r, out)
	} else {
		err = w.beside(ctx, r, out)
	}
	ans := Answer{Restored: out}
	if err != nil {
		f := failed(err)
		ans.Code, ans.Detail = f.Code, f.Detail
	} else if out.BadN > 0 {
		ans.Code = proof.CodeFiles
	}
	return ans
}

// stage restores paths into a new folder of its own. Paths of which something
// is missing are in bad.
func (w *worker) stage(ctx context.Context, r restic.Repo, stage string, paths []string, out *Restored) (bad map[string]bool, err error) {
	if err := os.Mkdir(stage, 0o700); err != nil {
		return nil, coded{Code: codeAnswer, Detail: filepath.Dir(stage)}
	}
	include, err := w.include(paths)
	if err != nil {
		return nil, err
	}
	m, err := r.Measure(ctx, w.req.Ask.Snapshot, stage, include)
	if err != nil {
		return nil, err
	}
	if free := proof.Room(stage); free >= 0 && free < m.Bytes+m.Bytes/20+(256<<20) {
		return nil, coded{Code: proof.CodeNoRoom, Detail: filepath.Dir(stage)}
	}
	done, lost, n, err := r.Restore(ctx, w.req.Ask.Snapshot, stage, include, func(p restic.Status) {
		w.tell(Progress{Phase: "restore", Files: p.FilesDone, Percent: max(p.Percent*100, 0.1), Bytes: p.BytesDone, Total: p.TotalBytes})
	})
	if c := restic.CodeOf(err); err != nil && (ctx.Err() != nil || n == 0 || c != restic.Damaged && c != restic.Failed) {
		return nil, err
	}
	out.Files, out.Bytes = out.Files+done.Files, out.Bytes+done.Bytes
	bad = map[string]bool{}
	for _, l := range lost {
		if len(out.Bad) < proof.MaxBad {
			out.Bad = append(out.Bad, proof.Bad{Path: l.Path, What: proof.BadUnread, Run: w.req.Ask.Time})
		}
	}
	out.BadN += n
	for _, p := range paths {
		if slices.ContainsFunc(lost, func(l restic.Unread) bool { return under(l.Path, p) }) || n > len(lost) {
			bad[p] = true
		} else if _, err := os.Lstat(filepath.Join(stage, p)); err != nil {
			bad[p] = true
			out.BadN++
			if len(out.Bad) < proof.MaxBad {
				out.Bad = append(out.Bad, proof.Bad{Path: p, What: proof.BadMissing, Run: w.req.Ask.Time})
			}
		}
	}
	return bad, nil
}

// beside puts them into a new folder, next to each other.
func (w *worker) beside(ctx context.Context, r restic.Repo, out *Restored) (err error) {
	dir := w.req.Ask.Dir
	if dir == "" || os.Mkdir(dir, 0o700) != nil {
		return coded{Code: codeAnswer, Detail: w.req.Ask.To}
	}
	stage := filepath.Join(dir, ".hearth-restore")
	defer func() {
		_ = os.RemoveAll(stage)
		_ = os.Remove(dir) // only if it is empty
	}()
	if _, err := w.stage(ctx, r, stage, w.req.Ask.Paths, out); err != nil {
		return err
	}
	for _, p := range w.req.Ask.Paths {
		from := filepath.Join(stage, p)
		if _, err := os.Lstat(from); err != nil {
			continue // stage has told
		}
		to, err := freeName(filepath.Join(dir, filepath.Base(p)))
		if err != nil {
			return err
		}
		if err := move(from, to); err != nil {
			return err
		}
		out.Done = append(out.Done, to)
	}
	return nil
}

func freeName(p string) (string, error) {
	ext := filepath.Ext(p)
	stem := strings.TrimSuffix(p, ext)
	if filepath.Base(p) == ext { // .bashrc
		stem, ext = p, ""
	}
	for n := 1; n < 1000; n++ {
		if n > 1 {
			p = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			return p, nil
		}
	}
	return "", coded{Code: codeAnswer, Detail: filepath.Dir(p)}
}

// move never replaces anything. A folder that may not be written to is made
// writable for the moment it moves.
func move(from, to string) error {
	fi, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if fi.IsDir() && fi.Mode().Perm()&0o200 == 0 {
		if err := os.Chmod(from, fi.Mode().Perm()|0o200); err != nil {
			return err
		}
		defer func() { _ = os.Chmod(to, fi.Mode().Perm()) }()
	}
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}

// inPlace restores beside the old ones first. Only when that has worked do
// the old ones go to the trash and the new ones into their place.
func (w *worker) inPlace(ctx context.Context, r restic.Repo, out *Restored) error {
	groups := map[uint64][]string{} // by file system, since a move cannot leave one
	for _, p := range w.req.Ask.Paths {
		if err := w.mayReplace(p); err != nil {
			return err
		}
		var st unix.Stat_t
		at := near(filepath.Dir(p))
		if err := unix.Stat(at, &st); err != nil {
			return coded{Code: codeAnswer, Detail: at}
		}
		groups[st.Dev] = append(groups[st.Dev], p)
	}
	for _, paths := range groups {
		if err := w.replace(ctx, r, paths, out); err != nil {
			return err
		}
	}
	return nil
}

func (w *worker) replace(ctx context.Context, r restic.Repo, paths []string, out *Restored) error {
	stage := filepath.Join(near(filepath.Dir(paths[0])), fmt.Sprintf(".hearth-restore-%d", w.now().UnixNano()))
	defer func() { _ = os.RemoveAll(stage) }()
	bad, err := w.stage(ctx, r, stage, paths, out)
	if err != nil {
		return err
	}
	for _, p := range paths {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if bad[p] {
			continue // what is there now is better than a part
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { // #nosec G301 -- a folder of the user's that is gone
			return coded{Code: codeAnswer, Detail: filepath.Dir(p)}
		}
		back := func() error { return nil }
		if _, err := os.Lstat(p); err == nil {
			if back, err = (clean.Trash{Top: w.topOf(p), Home: w.req.Trash}).Put(p); err != nil {
				return coded{Code: codeTrash, Detail: p}
			}
			out.Trashed = append(out.Trashed, p)
		}
		if err := move(filepath.Join(stage, p), p); err != nil {
			return errors.Join(coded{Code: codeAnswer, Detail: p}, back())
		}
		out.Done = append(out.Done, p)
	}
	return nil
}

const codeTrash = "trash" // what is there cannot go to the trash, so it stays

// newDir names the folder of a restore or a rehearsal.
func newDir(to, what string, at time.Time) (string, error) {
	return freeName(filepath.Join(to, what+" "+at.Format("2006-01-02 15.04")))
}
