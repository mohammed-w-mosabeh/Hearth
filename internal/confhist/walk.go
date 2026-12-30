package confhist

import (
	"bytes"
	"context"
	"crypto/md5" // #nosec G501 -- to compare with the sums dpkg records, not for security
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	maxContent = 1 << 20 // a larger file is recorded without its content
	maxEntries = 50000
	maxDepth   = 40
	maxXattr   = 64 << 10
)

// skip are folders and files that say nothing about how a system is set up.
// .git belongs to etckeeper, whose commits are read separately.
func skip(p string) bool {
	return p == ".git" || p == ".etckeeper" || p == "mtab" || hidden(p)
}

// Made are files that programs build from others. They are kept, and the
// page folds them.
func Made(p string) bool {
	for _, x := range []string{"ssl/certs/", "alternatives/", "rc0.d/", "rc1.d/", "rc2.d/", "rc3.d/", "rc4.d/", "rc5.d/", "rc6.d/", "rcS.d/", "ca-certificates/"} {
		if strings.HasPrefix(p, x) {
			return true
		}
	}
	switch p {
	case "ld.so.cache", "udev/hwdb.bin", "resolv.conf", "adjtime", "ca-certificates.conf", "mailcap", "environment.d", "passwd-", "group-", "shadow-", "gshadow-", "subuid-", "subgid-":
		return true
	}
	return false
}

// walker reads a tree without following a link anywhere: each folder is
// opened from its parent's descriptor.
type walker struct {
	ctx  context.Context
	dev  uint64
	prev map[string]*Entry // of the last snapshot, whose contents need no second reading
	put  func(sha string, b []byte) error
	out  map[string]*Entry
	read int // files opened
}

var errTooMany = errors.New("more files than Hearth records")

func (w *walker) root(dir string) error {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return err
	}
	w.dev = st.Dev
	w.out = map[string]*Entry{}
	return w.dir(fd, "", 0)
}

// dir reads the folder behind fd and closes it.
func (w *walker) dir(fd int, rel string, depth int) error {
	f := os.NewFile(uintptr(fd), rel) // #nosec G115 -- a descriptor
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(-1)
	if err != nil && rel == "" {
		return err
	}
	for _, name := range names {
		if w.ctx.Err() != nil {
			return w.ctx.Err()
		}
		p := name
		if rel != "" {
			p = rel + "/" + name
		}
		if skip(p) {
			continue
		}
		if len(w.out) >= maxEntries {
			return errTooMany
		}
		if err := w.entry(fd, name, p, depth); err != nil {
			return err
		}
	}
	return nil
}

func newEntry(p string, st *unix.Stat_t) *Entry {
	e := &Entry{ID: entryID(p), Path: p, Type: TypeOther, Mode: st.Mode & 0o7777, UID: st.Uid, GID: st.Gid,
		Mtime: st.Mtim.Nano(), Ctime: st.Ctim.Nano(), Ino: st.Ino}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		e.Type, e.Size = TypeFile, st.Size
	case unix.S_IFDIR:
		e.Type = TypeDir
	case unix.S_IFLNK:
		e.Type = TypeLink
	}
	return e
}

func (w *walker) entry(dir int, name, p string, depth int) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil // gone meanwhile
		}
		return err
	}
	e := newEntry(p, &st)
	w.out[e.ID] = e
	if oddPath(p) {
		e.Why = WhyName
	}
	old := w.prev[e.ID]
	if old != nil && old.Type == e.Type && old.Ctime == e.Ctime && old.Mtime == e.Mtime && old.Size == e.Size && old.Ino == e.Ino {
		// Nothing about it can have changed without a new ctime.
		e.SHA, e.MD5, e.Link, e.Xattr, e.Why = old.SHA, old.MD5, old.Link, old.Xattr, old.Why
		if e.Type != TypeDir {
			return nil
		}
	}
	switch e.Type {
	case TypeLink:
		buf := make([]byte, 4097)
		n, err := unix.Readlinkat(dir, name, buf)
		if err != nil || n > 4096 {
			e.Why = WhyRead
			return nil
		}
		e.Link = string(buf[:n])
	case TypeDir:
		if st.Dev != w.dev || depth >= maxDepth {
			return nil // another file system is mounted here
		}
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			e.Why = WhyRead
			return nil
		}
		e.Xattr = xattrs(fd)
		return w.dir(fd, p, depth+1)
	case TypeFile:
		w.file(dir, name, e)
	}
	return w.ctx.Err()
}

func (w *walker) file(dir int, name string, e *Entry) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		e.Why = WhyRead
		return
	}
	f := os.NewFile(uintptr(fd), e.Path) // #nosec G115 -- a descriptor
	defer func() { _ = f.Close() }()
	w.read++
	e.Xattr = xattrs(fd)
	if e.Why == "" {
		e.Why = withheld(e)
	}
	if e.Why != "" {
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, maxContent+1))
	var st unix.Stat_t
	if err != nil || unix.Fstat(fd, &st) != nil || int64(len(b)) != st.Size || st.Mtim.Nano() != e.Mtime || st.Ctim.Nano() != e.Ctime {
		e.Why = WhyRead // being written right now; the next snapshot gets it
		return
	}
	if holdsSecret(b) {
		e.Why = WhySecret
		return
	}
	sum, sum5 := sha256.Sum256(b), md5.Sum(b) // #nosec G401 -- see the import
	sha := hex.EncodeToString(sum[:])
	if w.put(sha, b) != nil {
		e.Why = WhyRead
		return
	}
	e.SHA, e.MD5 = sha, hex.EncodeToString(sum5[:])
}

// xattrs reads the ACLs and the user's attributes. What belongs to the
// kernel's own security modules is theirs to set.
func xattrs(fd int) map[string][]byte {
	n, err := unix.Flistxattr(fd, nil)
	if err != nil || n <= 0 || n > maxXattr {
		return nil
	}
	list := make([]byte, n)
	if n, err = unix.Flistxattr(fd, list); err != nil {
		return nil
	}
	var out map[string][]byte
	for _, name := range bytes.Split(list[:n], []byte{0}) {
		k := string(name)
		if !strings.HasPrefix(k, "system.posix_acl_") && !strings.HasPrefix(k, "user.") {
			continue
		}
		n, err := unix.Fgetxattr(fd, k, nil)
		if err != nil || n <= 0 || n > maxXattr {
			continue
		}
		v := make([]byte, n)
		if n, err = unix.Fgetxattr(fd, k, v); err != nil {
			continue
		}
		if out == nil {
			out = map[string][]byte{}
		}
		out[k] = v[:n]
	}
	return out
}
