package clean

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// ID is what a path led to when it was found.
type ID struct {
	Dev  uint64 `json:"dev"`
	Ino  uint64 `json:"ino"`
	Born int64  `json:"born"`
}

const dirFlags = unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW

// openDir opens a folder below home. No part of the way may be a link or
// another file system.
func openDir(home, dir string) (int, error) {
	root, err := unix.Open(home, dirFlags|unix.O_RDONLY, 0)
	if err != nil {
		return -1, err
	}
	if dir == home {
		return root, nil
	}
	defer func() { _ = unix.Close(root) }()
	return unix.Openat2(root, strings.TrimPrefix(dir, home+"/"), &unix.OpenHow{Flags: dirFlags | unix.O_RDONLY,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV})
}

// look is what name in the open folder is now.
func look(dir int, name string) (ID, *unix.Stat_t, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return ID{}, nil, Gone
		}
		return ID{}, nil, err
	}
	id := ID{Dev: st.Dev, Ino: st.Ino}
	var sx unix.Statx_t
	if unix.Statx(dir, name, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &sx) == nil && sx.Mask&unix.STATX_BTIME != 0 {
		id.Born = sx.Btime.Sec*1e9 + int64(sx.Btime.Nsec)
	}
	return id, &st, nil
}

// same checks that name is still want: the user's own file or folder.
func same(dir int, name string, want ID) (*unix.Stat_t, error) {
	id, st, err := look(dir, name)
	if err != nil {
		return nil, err
	}
	if t := st.Mode & unix.S_IFMT; id != want || t != unix.S_IFREG && t != unix.S_IFDIR {
		return nil, Changed
	}
	if st.Uid != uint32(os.Getuid()) { // #nosec G115 -- a uid
		return nil, Foreign
	}
	return st, nil
}

// trash is an XDG trash folder.
type trash struct {
	dir string
	top string // paths in its .trashinfo files are relative to it; "" in the home's
}

// trashFor finds or makes the trash on the item's own file system.
func trashFor(homeTrash, item string, dev uint64) (trash, error) {
	if t := (trash{dir: homeTrash}); t.ready(dev, true) {
		return t, nil
	}
	// The top folder of the item's file system.
	top := filepath.Dir(item)
	for top != "/" {
		var st unix.Stat_t
		if unix.Lstat(filepath.Dir(top), &st) != nil || st.Dev != dev {
			break
		}
		top = filepath.Dir(top)
	}
	uid := fmt.Sprint(os.Getuid())
	var st unix.Stat_t
	if unix.Lstat(filepath.Join(top, ".Trash"), &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR && st.Mode&unix.S_ISVTX != 0 {
		if t := (trash{dir: filepath.Join(top, ".Trash", uid), top: top}); t.ready(dev, true) {
			return t, nil
		}
	}
	if t := (trash{dir: filepath.Join(top, ".Trash-"+uid), top: top}); t.ready(dev, true) {
		return t, nil
	}
	return trash{}, NoTrash
}

// ready says whether t is a trash of the user's on this file system. With
// create, what is missing is made.
func (t trash) ready(dev uint64, create bool) bool {
	for _, d := range []string{t.dir, filepath.Join(t.dir, "files"), filepath.Join(t.dir, "info")} {
		if create {
			if d == t.dir && t.top == "" {
				_ = os.MkdirAll(d, 0o700)
			} else {
				_ = os.Mkdir(d, 0o700)
			}
		}
		var st unix.Stat_t
		if unix.Lstat(d, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Dev != dev || st.Uid != uint32(os.Getuid()) { // #nosec G115 -- a uid
			return false
		}
	}
	return true
}

func (t trash) info(name string) string { return filepath.Join(t.dir, "info", name+".trashinfo") }

// inTrash is the trash a held item is in, and its name there.
func inTrash(path string) (trash, string, bool) {
	files, name := filepath.Split(path)
	files = filepath.Clean(files)
	return trash{dir: filepath.Dir(files)}, name, CleanPath(path) && filepath.Base(files) == "files" && name != "" && name != "." && name != ".."
}

// hold moves item to the trash of its file system and returns where it is.
// before is told the place first, so that a crash loses no trace of it; if
// it cannot be noted, nothing is moved.
func (w *worker) hold(it Item, before func(trash string) error) (string, error) {
	dir, name := filepath.Dir(it.Path), filepath.Base(it.Path)
	from, err := openDir(w.req.Home, dir)
	if err != nil {
		return "", moved(err)
	}
	defer func() { _ = unix.Close(from) }()
	st, err := same(from, name, it.ID)
	if err != nil {
		return "", err
	}
	t, err := trashFor(w.req.Trash, it.Path, st.Dev)
	if err != nil {
		return "", err
	}
	files, err := unix.Open(filepath.Join(t.dir, "files"), dirFlags|unix.O_RDONLY, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = unix.Close(files) }()
	short := name
	for len(short) > 230 { // room for a number and .trashinfo
		short = strings.ToValidUTF8(short[:230], "")
	}
	recorded := it.Path
	if t.top != "" {
		if recorded, err = filepath.Rel(t.top, it.Path); err != nil {
			return "", err
		}
	}
	text := "[Trash Info]\nPath=" + (&url.URL{Path: recorded}).EscapedPath() + "\nDeletionDate=" + w.now().Format("2006-01-02T15:04:05") + "\n"
	for n := 1; n < 10_000; n++ {
		as := short
		if n > 1 {
			as = fmt.Sprintf("%s.%d", short, n)
		}
		// The info file is made first: it reserves the name.
		f, err := os.OpenFile(t.info(as), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = io.WriteString(f, text)
		err = errors.Join(err, f.Close())
		if err == nil {
			to := filepath.Join(t.dir, "files", as)
			if err = before(to); err == nil {
				err = rename(from, name, files, as, st)
			}
			if err == nil {
				// Something may have been put in its place since it was
				// checked. That goes back.
				if _, err = same(files, as, it.ID); err == nil {
					return to, nil
				}
				if back := unix.Renameat2(files, as, from, name, unix.RENAME_NOREPLACE); back != nil {
					return "", errors.Join(err, back)
				}
			}
		}
		_ = os.Remove(t.info(as))
		switch {
		case errors.Is(err, unix.EEXIST):
			continue
		case errors.Is(err, unix.EXDEV):
			return "", NoTrash
		}
		return "", err
	}
	return "", NoTrash
}

// moved explains a way that could not be opened.
func moved(err error) error {
	switch {
	case errors.Is(err, unix.ENOENT):
		return Gone
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENOTDIR): // a link or a file in place of a folder
		return Changed
	case errors.Is(err, unix.EXDEV):
		return Foreign
	}
	return err
}

// rename never replaces anything. A folder that may not be written to cannot
// be moved to another folder, so it is made writable meanwhile.
func rename(from int, name string, to int, as string, st *unix.Stat_t) error {
	if st.Mode&unix.S_IFMT == unix.S_IFDIR && st.Mode&unix.S_IWUSR == 0 {
		d, err := unix.Openat(from, name, dirFlags|unix.O_RDONLY, 0)
		if err != nil {
			return err
		}
		defer func() { _ = unix.Close(d) }()
		if err := unix.Fchmod(d, st.Mode&0o7777|unix.S_IWUSR); err != nil {
			return err
		}
		defer func() { _ = unix.Fchmod(d, st.Mode&0o7777) }()
	}
	return unix.Renameat2(from, name, to, as, unix.RENAME_NOREPLACE)
}

// restore puts a held item at to, which must be free.
func (w *worker) restore(it Item) error {
	t, name, ok := inTrash(it.Trash)
	if !ok || !t.ready(it.Dev, false) {
		return Gone
	}
	files, err := unix.Open(filepath.Join(t.dir, "files"), dirFlags|unix.O_RDONLY, 0)
	if err != nil {
		return moved(err)
	}
	defer func() { _ = unix.Close(files) }()
	st, err := same(files, name, it.ID)
	if err != nil {
		return err
	}
	dir, err := makeDir(w.req.Home, filepath.Dir(it.Path))
	if err != nil {
		return moved(err)
	}
	defer func() { _ = unix.Close(dir) }()
	if err := rename(files, name, dir, filepath.Base(it.Path), st); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return Taken
		}
		return err
	}
	_ = os.Remove(t.info(name))
	return nil
}

// makeDir opens a folder below home, making what is missing on the way.
func makeDir(home, dir string) (int, error) {
	fd, err := openDir(home, dir)
	if dir == home || !errors.Is(err, unix.ENOENT) {
		return fd, err
	}
	up, err := makeDir(home, filepath.Dir(dir))
	if err != nil {
		return -1, err
	}
	err = unix.Mkdirat(up, filepath.Base(dir), 0o755)
	_ = unix.Close(up)
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return -1, err
	}
	return openDir(home, dir)
}

// expire deletes a held item whose time is up. One that is not there any
// more, or is something else now, is the owner's business.
func (w *worker) expire(it Item) error {
	t, name, ok := inTrash(it.Trash)
	if !ok || !t.ready(it.Dev, false) {
		return Gone
	}
	files, err := unix.Open(filepath.Join(t.dir, "files"), dirFlags|unix.O_RDONLY, 0)
	if err != nil {
		return moved(err)
	}
	defer func() { _ = unix.Close(files) }()
	if _, err := same(files, name, it.ID); err != nil {
		return err
	}
	if err := remove(files, name, it.ID); err != nil {
		return err
	}
	_ = os.Remove(t.info(name))
	return nil
}

// delete removes an item where it is, for good.
func (w *worker) delete(it Item) error {
	dir, err := openDir(w.req.Home, filepath.Dir(it.Path))
	if err != nil {
		return moved(err)
	}
	defer func() { _ = unix.Close(dir) }()
	name := filepath.Base(it.Path)
	if _, err := same(dir, name, it.ID); err != nil {
		return err
	}
	return remove(dir, name, it.ID)
}

// remove deletes name and all it holds. It works on open folders, so nothing
// swapped in meanwhile can lead it elsewhere; it follows no link and enters
// no other file system.
func remove(dir int, name string, want ID) error {
	fd, err := unix.Openat(dir, name, dirFlags|unix.O_RDONLY, 0)
	if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
		if _, err := same(dir, name, want); err != nil {
			return err
		}
		return unix.Unlinkat(dir, name, 0)
	}
	if errors.Is(err, unix.EACCES) { // a folder without the read bit
		if _, err := same(dir, name, want); err != nil {
			return err
		}
		if err := unix.Fchmodat(dir, name, 0o700, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		fd, err = unix.Openat(dir, name, dirFlags|unix.O_RDONLY, 0)
	}
	if err != nil {
		return moved(err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Dev != want.Dev || st.Ino != want.Ino {
		_ = unix.Close(fd)
		return Changed
	}
	if err := empty(fd, want.Dev, 0); err != nil {
		return err
	}
	return unix.Unlinkat(dir, name, unix.AT_REMOVEDIR)
}

const maxDeep = 900 // open folders

// empty deletes what is in the open folder, and closes it.
func empty(fd int, dev uint64, deep int) error {
	f := os.NewFile(uintptr(fd), "folder") // #nosec G115 -- a descriptor
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Dev != dev || deep > maxDeep {
		return Foreign
	}
	if st.Mode&0o700 != 0o700 { // Go's module cache is read-only
		if err := unix.Fchmod(fd, 0o700); err != nil {
			return err
		}
	}
	for {
		names, err := f.Readdirnames(512)
		for _, n := range names {
			err := unix.Unlinkat(fd, n, 0)
			if errors.Is(err, unix.EISDIR) || errors.Is(err, unix.EPERM) {
				sub, oerr := unix.Openat(fd, n, dirFlags|unix.O_RDONLY, 0)
				if errors.Is(oerr, unix.EACCES) {
					if oerr = unix.Fchmodat(fd, n, 0o700, unix.AT_SYMLINK_NOFOLLOW); oerr == nil {
						sub, oerr = unix.Openat(fd, n, dirFlags|unix.O_RDONLY, 0)
					}
				}
				if oerr != nil {
					return oerr
				}
				if err := empty(sub, dev, deep+1); err != nil {
					return err
				}
				err = unix.Unlinkat(fd, n, unix.AT_REMOVEDIR)
			}
			if err != nil && !errors.Is(err, unix.ENOENT) {
				return err
			}
		}
		if len(names) == 0 {
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			// Deleting while reading can skip names on some file systems.
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return err
			}
			if again, _ := f.Readdirnames(1); len(again) == 0 {
				return nil
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
	}
}

func (w *worker) now() time.Time { return time.Now() }
