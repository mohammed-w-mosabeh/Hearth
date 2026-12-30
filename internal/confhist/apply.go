package confhist

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

const tmpPrefix = ".hearth-undo-"

// ErrChanged means that a file is no longer as the preview showed it.
var ErrChanged = errors.New("a file has changed since the preview")

// tree writes below one folder. No path is ever followed through a link.
type tree struct{ fd int }

func openTree(dir string) (*tree, error) {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return &tree{fd: fd}, nil
}

func (t *tree) close() { _ = unix.Close(t.fd) }

// parent opens the folder of p.
func (t *tree) parent(p string) (int, string, error) {
	if p == "" || path.Clean(p) != p || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") || p == ".." || p == "." {
		return -1, "", errors.New("not a path below the folder")
	}
	d, base := path.Split(p)
	fd, err := unix.Openat2(t.fd, "./"+d, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS})
	return fd, base, err
}

// verify checks that p still is what the plan was made for.
func (t *tree) verify(s Step) error {
	dir, base, err := t.parent(s.Path)
	if err != nil {
		if errors.Is(err, unix.ENOENT) && s.Now == nil {
			return nil // its folder comes first
		}
		return ErrChanged
	}
	defer func() { _ = unix.Close(dir) }()
	var st unix.Stat_t
	err = unix.Fstatat(dir, base, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		if s.Now == nil {
			return nil
		}
		return ErrChanged
	}
	if err != nil || s.Now == nil {
		return ErrChanged
	}
	e := newEntry(s.Path, &st)
	if e.Type != s.Now.Type || e.Ino != s.Now.Ino || e.Ctime != s.Now.Ctime || e.Mtime != s.Now.Mtime || e.Size != s.Now.Size {
		return ErrChanged
	}
	return nil
}

// apply carries out one step.
func (t *tree) apply(s Step, content func(sha string) ([]byte, error)) error {
	dir, base, err := t.parent(s.Path)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(dir) }()
	switch s.Op {
	case OpRemove:
		flag := 0
		if s.Now.Type == TypeDir {
			flag = unix.AT_REMOVEDIR
		}
		if err := unix.Unlinkat(dir, base, flag); err != nil {
			return err
		}
		return unix.Fsync(dir)
	case OpMkdir:
		if err := unix.Mkdirat(dir, base, 0o700); err != nil {
			return err
		}
		return t.meta(dir, base, s.Target)
	case OpMeta:
		return t.meta(dir, base, s.Target)
	}
	name := make([]byte, 8)
	if _, err := rand.Read(name); err != nil {
		return err
	}
	tmp := tmpPrefix + hex.EncodeToString(name)
	switch s.Op {
	case OpLink:
		err = unix.Symlinkat(s.Target.Link, dir, tmp)
		if err == nil {
			err = unix.Fchownat(dir, tmp, int(s.Target.UID), int(s.Target.GID), unix.AT_SYMLINK_NOFOLLOW)
		}
	case OpWrite:
		var b []byte
		if b, err = content(s.Target.SHA); err == nil {
			err = create(dir, tmp, b, s.Target)
		}
	default:
		return fmt.Errorf("unknown step %q", s.Op)
	}
	if err == nil {
		err = unix.Renameat(dir, tmp, dir, base)
	}
	if err != nil {
		_ = unix.Unlinkat(dir, tmp, 0)
		return err
	}
	return unix.Fsync(dir)
}

func create(dir int, name string, b []byte, e *Entry) error {
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name) // #nosec G115 -- a descriptor
	defer func() { _ = f.Close() }()
	if _, err := f.Write(b); err != nil {
		return err
	}
	if err := setMeta(fd, e); err != nil {
		return err
	}
	return f.Sync()
}

// meta gives an existing path its owner, attributes and mode.
func (t *tree) meta(dir int, base string, e *Entry) error {
	if e.Type == TypeLink {
		return unix.Fchownat(dir, base, int(e.UID), int(e.GID), unix.AT_SYMLINK_NOFOLLOW)
	}
	fd, err := unix.Openat(dir, base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	if err := setMeta(fd, e); err != nil {
		return err
	}
	return unix.Fsync(fd)
}

// setMeta: the owner first, since a new one clears setuid; the mode last,
// since an ACL rewrites the group's part of it.
func setMeta(fd int, e *Entry) error {
	if err := unix.Fchown(fd, int(e.UID), int(e.GID)); err != nil {
		return err
	}
	for k := range xattrs(fd) {
		if _, keep := e.Xattr[k]; !keep {
			if err := unix.Fremovexattr(fd, k); err != nil {
				return err
			}
		}
	}
	for k, v := range e.Xattr {
		if err := unix.Fsetxattr(fd, k, v, 0); err != nil {
			return err
		}
	}
	return unix.Fchmod(fd, e.Mode)
}

// Failed is a step that did not work.
type Failed struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// Outcome is what an undo did.
type Outcome struct {
	Done   []string `json:"done"` // paths below /etc
	Failed []Failed `json:"failed"`
}

// run verifies every step and then carries them out.
func (s *Store) run(etc string, p *Plan, verify bool) (*Outcome, error) {
	t, err := openTree(etc)
	if err != nil {
		return nil, err
	}
	defer t.close()
	if verify {
		for _, st := range p.Steps {
			if err := t.verify(st); err != nil {
				return nil, err
			}
		}
	}
	out := &Outcome{Done: []string{}, Failed: []Failed{}}
	for _, st := range p.Steps {
		if err := t.apply(st, s.Content); err != nil {
			out.Failed = append(out.Failed, Failed{Path: st.Path, Text: cleanLine(err.Error())})
			continue
		}
		out.Done = append(out.Done, st.Path)
	}
	return out, nil
}
