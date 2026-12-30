package fullpoint

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// place reaches files below a folder while programs on the same machine go on
// working. Some folders of a system belong to a service's own user, who could
// put a link in the place of one at any moment; root would then write or read
// somewhere else. So each parent folder is opened without following a link,
// and the file is named through that open folder.
type place struct {
	root string
	top  int
	held []heldDir // the last few, newest at the end; a step needs three at most
}

type heldDir struct {
	dir string
	fd  int
}

const maxHeld = 4

func openPlace(root string) (*place, error) {
	fd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: root, Err: err}
	}
	return &place{root: root, top: fd}, nil
}

func (p *place) close() {
	p.forget()
	_ = unix.Close(p.top)
}

// forget lets go of the folders. It is called after one was made or removed.
func (p *place) forget() {
	for _, h := range p.held {
		_ = unix.Close(h.fd)
	}
	p.held = nil
}

// open opens a folder below the top, one part of its path after the other, so
// that no part may be a link. Not openat2: a unit with RestrictSUIDSGID= has
// none, because its filter cannot see what openat2 is asked for.
func (p *place) open(dir string, flags int) (int, error) {
	const each = unix.O_NOFOLLOW | unix.O_DIRECTORY | unix.O_CLOEXEC
	fail := func(err error) (int, error) { return -1, &fs.PathError{Op: "open", Path: "/" + dir, Err: err} }
	parts := []string{"."}
	if dir != "." {
		if !fs.ValidPath(dir) {
			return fail(unix.EINVAL)
		}
		parts = strings.Split(dir, "/")
	}
	at := p.top
	for i, part := range parts {
		f := unix.O_PATH
		if i == len(parts)-1 {
			f = flags
		}
		fd, err := unix.Openat(at, part, f|each, 0)
		if at != p.top {
			_ = unix.Close(at)
		}
		if err != nil {
			return fail(err)
		}
		at = fd
	}
	return at, nil
}

// at is a name for rel that stays right until a few others were asked for.
// The last part may still be a link: who uses it must not follow one.
func (p *place) at(rel string) (string, error) {
	if rel == "" {
		return p.root, nil
	}
	dir, base := path.Split(rel)
	if dir = strings.TrimSuffix(dir, "/"); dir == "" {
		return fdPath(p.top) + "/" + base, nil
	}
	i := slices.IndexFunc(p.held, func(h heldDir) bool { return h.dir == dir })
	if i < 0 {
		fd, err := p.open(dir, unix.O_PATH)
		if err != nil {
			return "", err
		}
		if len(p.held) == maxHeld {
			_ = unix.Close(p.held[0].fd)
			p.held = slices.Delete(p.held, 0, 1)
		}
		p.held = append(p.held, heldDir{dir, fd})
	} else {
		h := p.held[i]
		p.held = append(slices.Delete(p.held, i, i+1), h)
	}
	return fdPath(p.held[len(p.held)-1].fd) + "/" + base, nil
}

func fdPath(fd int) string { return "/proc/self/fd/" + strconv.Itoa(fd) }

// names lists a folder in order.
func (p *place) names(dir string) ([]string, error) {
	if dir == "" {
		dir = "."
	}
	fd, err := p.open(dir, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), dir) // #nosec G115 -- a descriptor
	defer func() { _ = f.Close() }()
	l, err := f.Readdirnames(-1)
	slices.Sort(l)
	return l, err
}

func (p *place) lstat(rel string) (*meta, error) {
	name, err := p.at(rel)
	if err != nil {
		return nil, err
	}
	m, err := lstat(name)
	return m, p.named(err, rel)
}

// named puts the file's own name into an error in place of the one it was
// reached by.
func (p *place) named(err error, rel string) error {
	var e *fs.PathError
	if errors.As(err, &e) && strings.HasPrefix(e.Path, "/proc/self/fd/") {
		return &fs.PathError{Op: e.Op, Path: filepath.Join(p.root, rel), Err: e.Err}
	}
	return err
}

// away tells that a path is not there, or that something on the way to it is
// no folder any more.
func away(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP)
}
