package clean

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Trashed is what the user's trash folders hold. What Fusha holds there
// itself does not count.
type Trashed struct {
	Count    int    `json:"count"`
	Bytes    int64  `json:"bytes"`
	Oldest   string `json:"oldest,omitempty"`
	Old      int    `json:"old"` // deleted before the request's time
	OldBytes int64  `json:"old_bytes"`
}

const (
	maxTrashed = 200_000
	maxInfo    = 64 << 10
	infoTime   = "2006-01-02T15:04:05" // local, as the Trash specification has it
)

// trash measures the user's trash folders, or with OpEmpty deletes for good
// what was put there before the request's time. One item that cannot be
// deleted does not keep the others.
func (w *worker) trash(ctx context.Context) error {
	var out Trashed
	var failed error
	before := time.Unix(w.req.Before, 0)
	uid := strconv.Itoa(os.Getuid())
	dirs := []string{w.req.Trash}
	for _, top := range w.req.Tops {
		dirs = append(dirs, filepath.Join(top, ".Trash", uid), filepath.Join(top, ".Trash-"+uid))
	}
	if w.req.Op == OpEmpty {
		if err := w.say(Line{Started: true}); err != nil {
			return err
		}
	}
	left := maxTrashed
	for _, dir := range dirs {
		var st unix.Stat_t
		t := trash{dir: dir}
		if unix.Lstat(dir, &st) != nil || !t.ready(st.Dev, false) {
			continue
		}
		if err := w.each(ctx, t, st.Dev, &left, func(files int, name string, id ID, when time.Time) {
			size := weigh(ctx, filepath.Join(t.dir, "files", name), id.Dev)
			old := when.Before(before)
			if old && w.req.Op == OpEmpty {
				if err := discard(files, name, id); err != nil {
					failed = err
					return
				}
				_ = os.Remove(t.info(name))
			}
			out.Count++
			out.Bytes += size
			if old {
				out.Old++
				out.OldBytes += size
			}
			if at := when.UTC().Format(time.RFC3339); out.Oldest == "" || at < out.Oldest {
				out.Oldest = at
			}
		}); err != nil {
			return err
		}
	}
	l := Line{Trashed: &out, Bytes: out.OldBytes}
	if failed != nil {
		if !errors.As(failed, &l.Reason) {
			l.Reason = Failed
		}
		l.Detail = failed.Error()
	}
	return w.say(l)
}

// discard removes what is in the trash, a link or a socket too.
func discard(files int, name string, id ID) error {
	now, st, err := look(files, name)
	if err != nil {
		return err
	}
	if now != id {
		return Changed
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return unix.Unlinkat(files, name, 0)
	}
	return remove(files, name, id)
}

// each calls do for what lies in a trash folder and is not held there.
func (w *worker) each(ctx context.Context, t trash, dev uint64, left *int, do func(files int, name string, id ID, when time.Time)) error {
	if *left <= 0 {
		return nil // Readdirnames would take that for no limit
	}
	files, err := unix.Open(filepath.Join(t.dir, "files"), dirFlags|unix.O_RDONLY, 0)
	if err != nil {
		return nil //nolint:nilerr // it went meanwhile
	}
	f := os.NewFile(uintptr(files), "files") // #nosec G115 -- a descriptor
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(*left)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		*left--
		if slices.Contains(w.req.Except, filepath.Join(t.dir, "files", name)) {
			continue
		}
		id, st, err := look(files, name)
		if err != nil || st.Dev != dev {
			continue
		}
		do(files, name, id, trashedAt(t.info(name), st))
	}
	return nil
}

// trashedAt is when an item was put in the trash: what its info file says,
// or else when its inode last changed, which moving it there did.
func trashedAt(info string, st *unix.Stat_t) time.Time {
	moved := time.Unix(st.Ctim.Unix())
	f, err := os.OpenFile(info, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0) // #nosec G304 -- in the user's own trash
	if err != nil {
		return moved
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxInfo))
	if err != nil {
		return moved
	}
	return DeletionDate(string(b), moved)
}

// DeletionDate reads the date of a .trashinfo file; without one, or with one
// that makes no sense, it is or.
func DeletionDate(info string, or time.Time) time.Time {
	in := false
	for line := range strings.Lines(info) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			in = line == "[Trash Info]"
			continue
		}
		v, ok := strings.CutPrefix(line, "DeletionDate=")
		if !in || !ok {
			continue
		}
		at, err := time.ParseInLocation(infoTime, v, time.Local)
		// Parse is lenient ("T0:00:00"); only the standard's own form counts.
		if err != nil || at.Year() < 1990 || at.Format(infoTime) != v {
			return or
		}
		return at
	}
	return or
}

// weigh is what a thing takes on the disk; what cannot be read counts as
// nothing.
func weigh(ctx context.Context, path string, dev uint64) int64 {
	var total int64
	links := map[uint64]bool{}
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // go on with the rest
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		var st unix.Stat_t
		if unix.Lstat(p, &st) != nil {
			return nil
		}
		if st.Dev != dev {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if st.Nlink > 1 && !d.IsDir() {
			if links[st.Ino] {
				return nil
			}
			links[st.Ino] = true
		}
		total += st.Blocks * 512
		return nil
	})
	return total
}
