// Package fullpoint makes and restores full restore points (docs/specs/plus.md
// C3 level 2, SECURITY S32): a copy of the whole system without the user's own
// files. Copying and comparing is done here and not by rsync, because the same
// code has to finish a restore from hearth-rescue on a machine whose libraries
// or programs may be broken.
package fullpoint

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// tempPrefix marks a file that is being put in place. One that a cut left
// behind is not in the point, so the next pass deletes it.
const tempPrefix = ".hearth-restore."

// meta is all that is kept of a file besides its content.
type meta struct {
	mode     uint32 // with the type
	uid, gid int
	size     int64
	room     int64 // on the disk
	mtime    int64
	rdev     uint64
	dev, ino uint64
	links    uint64
	link     string // a symbolic link's target
	x        map[string]string
}

func lstat(name string) (*meta, error) {
	var st unix.Stat_t
	if err := unix.Lstat(name, &st); err != nil {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: err}
	}
	m := &meta{mode: st.Mode, uid: int(st.Uid), gid: int(st.Gid), mtime: st.Mtim.Nano(), dev: uint64(st.Dev), ino: st.Ino, links: uint64(st.Nlink)} //nolint:unconvert // differs between architectures
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		m.size, m.room = st.Size, st.Blocks*512
	case unix.S_IFLNK:
		l, err := os.Readlink(name)
		if err != nil {
			return nil, err
		}
		m.link = l
	case unix.S_IFBLK, unix.S_IFCHR:
		m.rdev = uint64(st.Rdev) //nolint:unconvert // differs between architectures
	}
	x, err := xattrs(name)
	if err != nil {
		return nil, err
	}
	m.x = x
	return m, nil
}

func (m *meta) kind() uint32  { return m.mode & unix.S_IFMT }
func (m *meta) regular() bool { return m.kind() == unix.S_IFREG }
func (m *meta) dir() bool     { return m.kind() == unix.S_IFDIR }

// looks reports whether two files have the same type, size, time and target.
func (m *meta) looks(o *meta) bool {
	return m.kind() == o.kind() && m.size == o.size && m.link == o.link && m.rdev == o.rdev && (m.mtime == o.mtime || !m.regular())
}

// rights reports whether owner, mode and extended attributes (ACLs and file
// capabilities are among them) are the same.
func (m *meta) rights(o *meta) bool {
	return m.uid == o.uid && m.gid == o.gid && (m.mode == o.mode || m.kind() == unix.S_IFLNK) && maps.Equal(m.x, o.x)
}

func xattrs(name string) (map[string]string, error) {
	return xattrsBy(name, unix.Llistxattr, unix.Lgetxattr)
}

func xattrsBy(name string, list func(string, []byte) (int, error), get func(string, string, []byte) (int, error)) (map[string]string, error) {
	n, err := list(name, nil)
	if n <= 0 || errors.Is(err, unix.ENOTSUP) {
		return nil, nil
	}
	if err != nil {
		return nil, &fs.PathError{Op: "listxattr", Path: name, Err: err}
	}
	buf := make([]byte, n+1024)
	if n, err = list(name, buf); err != nil {
		return nil, &fs.PathError{Op: "listxattr", Path: name, Err: err}
	}
	out := map[string]string{}
	for k := range strings.SplitSeq(strings.TrimRight(string(buf[:n]), "\x00"), "\x00") {
		if k == "" || strings.HasPrefix(k, "btrfs.") || k == "system.nfs4_acl" {
			continue
		}
		v := make([]byte, 64<<10)
		got, err := get(name, k, v)
		if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP) {
			continue
		}
		if err != nil {
			return nil, &fs.PathError{Op: "getxattr", Path: name, Err: err}
		}
		out[k] = string(v[:got])
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// setRights gives name the owner, mode, attributes and time of m. All of it
// goes to the one file that name was at the start, and never through a link.
func setRights(name string, m *meta) error {
	fd, err := unix.Open(name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return &fs.PathError{Op: "open", Path: name, Err: err}
	}
	defer func() { _ = unix.Close(fd) }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	if st.Mode&unix.S_IFMT != m.kind() {
		return &fs.PathError{Op: "stat", Path: name, Err: errors.New("it was replaced meanwhile")}
	}
	if err := unix.Fchownat(fd, "", m.uid, m.gid, unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return &fs.PathError{Op: "chown", Path: name, Err: err}
	}
	link := m.kind() == unix.S_IFLNK
	self, remove, set := fdPath(fd), unix.Removexattr, unix.Setxattr
	list, get := unix.Listxattr, unix.Getxattr
	if link { // the kernel does not take a link's descriptor here; a link's attributes lead nowhere
		self, remove, set, list, get = name, unix.Lremovexattr, unix.Lsetxattr, unix.Llistxattr, unix.Lgetxattr
	}
	have, err := xattrsBy(self, list, get)
	if err != nil {
		return err
	}
	for k := range have {
		if _, ok := m.x[k]; !ok {
			if err := remove(self, k); err != nil && !errors.Is(err, unix.ENODATA) {
				return &fs.PathError{Op: "removexattr", Path: name, Err: err}
			}
		}
	}
	for k, v := range m.x {
		if have[k] != v {
			if err := set(self, k, []byte(v), 0); err != nil {
				return &fs.PathError{Op: "setxattr", Path: name, Err: err}
			}
		}
	}
	ts := []unix.Timespec{unix.NsecToTimespec(m.mtime), unix.NsecToTimespec(m.mtime)}
	if link {
		if err := unix.UtimesNanoAt(unix.AT_FDCWD, name, ts, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return &fs.PathError{Op: "utimes", Path: name, Err: err}
		}
		return nil
	}
	if err := unix.Chmod(self, m.mode&0o7777); err != nil { // after chown, which clears setuid
		return &fs.PathError{Op: "chmod", Path: name, Err: err}
	}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, self, ts, 0); err != nil {
		return &fs.PathError{Op: "utimes", Path: name, Err: err}
	}
	return nil
}

// walk calls f for everything below root, a folder before what is in it, in a
// fixed order. A path is relative, without a leading slash; the root is "".
// f returns false for a folder not to go into. Other file systems are never
// entered.
func walk(ctx context.Context, root string, f func(rel string, m *meta) (bool, error)) error {
	at, err := openPlace(root)
	if err != nil {
		return err
	}
	defer at.close()
	return at.walk(ctx, f)
}

func (p *place) walk(ctx context.Context, f func(rel string, m *meta) (bool, error)) error {
	top, err := lstat(p.root)
	if err != nil {
		return err
	}
	var in func(rel string) error
	in = func(rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		list, err := p.names(rel)
		if away(err) {
			return nil // it went away meanwhile
		}
		if err != nil {
			return err
		}
		for _, n := range list {
			q := path.Join(rel, n)
			m, err := p.lstat(q)
			if away(err) {
				continue
			}
			if err != nil {
				return err
			}
			deeper, err := f(q, m)
			if err != nil {
				return err
			}
			if deeper && m.dir() && m.dev == top.dev {
				if err := in(q); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if deeper, err := f("", top); err != nil || !deeper {
		return err
	}
	return in("")
}

// ctxReader ends a copy when the work is called off.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

func hashFile(ctx context.Context, name string) (string, error) {
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0) // #nosec G304 -- found by walk
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, ctxReader{ctx, f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyFile writes src to a new file dst and returns the content's SHA-256.
// Long runs of zeros become holes.
func copyFile(ctx context.Context, src, dst string) (string, error) {
	in, err := os.OpenFile(src, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0) // #nosec G304 -- found by walk
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- below a folder of ours
	if err != nil {
		return "", err
	}
	h, buf, zero := sha256.New(), make([]byte, 256<<10), make([]byte, 256<<10)
	var size int64
	r := ctxReader{ctx, in}
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
			if n == len(buf) && bytes.Equal(buf, zero) {
				_, err2 := out.Seek(int64(n), io.SeekCurrent)
				err = cmp.Or(err2, err)
			} else if _, err2 := out.Write(buf[:n]); err2 != nil {
				err = err2
			}
			size += int64(n)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF { //nolint:errorlint // ReadFull returns these as they are
			break
		}
		if err != nil {
			return "", errors.Join(err, out.Close(), os.Remove(dst))
		}
	}
	if err := errors.Join(out.Truncate(size), out.Close()); err != nil {
		return "", errors.Join(err, os.Remove(dst))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// make creates what is not a regular file.
func (m *meta) create(name string) error {
	var err error
	switch m.kind() {
	case unix.S_IFDIR:
		err = unix.Mkdir(name, 0o700)
	case unix.S_IFLNK:
		err = unix.Symlink(m.link, name)
	case unix.S_IFIFO, unix.S_IFSOCK, unix.S_IFBLK, unix.S_IFCHR:
		err = unix.Mknod(name, m.kind()|0o600, int(m.rdev)) // #nosec G115 -- a device number
	default:
		return fmt.Errorf("%s: a kind of file that is not known", name)
	}
	if err != nil {
		return &fs.PathError{Op: "create", Path: name, Err: err}
	}
	return nil
}

// Counts are how far a copy or a restore is.
type Counts struct {
	Files   int   `json:"files"`
	Bytes   int64 `json:"bytes"`
	Copied  int   `json:"copied"`
	Written int64 `json:"written"` // bytes that took new room
}

// sums keeps the SHA-256 of every regular file, as lines "sha path", packed.
type sums struct {
	f *os.File
	z *gzip.Writer
	b *bufio.Writer
}

func newSums(name string) (*sums, error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|unix.O_NOFOLLOW, 0o600) // #nosec G304 -- the point's own
	if err != nil {
		return nil, err
	}
	z := gzip.NewWriter(f)
	return &sums{f: f, z: z, b: bufio.NewWriter(z)}, nil
}

func (s *sums) add(rel, sha string) error {
	b, err := json.Marshal([2]string{sha, rel})
	if err != nil {
		return err
	}
	_, err = s.b.Write(append(b, '\n'))
	return err
}

func (s *sums) close() error {
	return errors.Join(s.b.Flush(), s.z.Close(), s.f.Sync(), s.f.Close())
}

const maxSums = 1 << 30

// readSums returns path -> SHA-256. The names of invalid UTF-8 are not in it
// as they are, so such a file is copied and compared without one.
func readSums(name string) (map[string]string, error) {
	f, err := os.Open(name) // #nosec G304 -- the point's own
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(z, maxSums))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		var l [2]string
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil || len(l[0]) != 64 {
			return nil, errors.New("the list of the point's files is damaged")
		}
		out[l[1]] = l[0]
	}
	return out, sc.Err()
}

// Copier copies a system into a new folder.
type Copier struct {
	Skip Skip
	// Prev is the same part of an earlier point, whose unchanged files are
	// taken over as hard links; Sums are its.
	Prev  string
	Sums  map[string]string
	Out   *sums
	Base  string // put before a path in Out
	Tick  func(Counts)
	Count Counts
}

// Copy copies src to the folder dst, which must not exist.
func (c *Copier) Copy(ctx context.Context, src, dst string) error {
	hard := map[uint64]string{}
	type done struct {
		rel string
		m   *meta
	}
	dirs := []done{}
	source, err := openPlace(src)
	if err != nil {
		return err
	}
	defer source.close()
	err = source.walk(ctx, func(rel string, m *meta) (bool, error) {
		what := c.Skip.of(rel)
		if what == skipAll || m.kind() == unix.S_IFSOCK {
			return false, nil
		}
		to := filepath.Join(dst, rel)
		if m.dir() {
			if err := m.create(to); err != nil {
				return false, err
			}
			dirs = append(dirs, done{rel, m}) // its time changes until all is in it
			return what != skipInside, nil
		}
		c.Count.Files++
		if !m.regular() {
			if err := m.create(to); err != nil {
				return false, err
			}
			return false, setRights(to, m)
		}
		if m.links > 1 {
			if first, ok := hard[m.ino]; ok {
				return false, os.Link(filepath.Join(dst, first), to)
			}
			hard[m.ino] = rel
		}
		c.Count.Bytes += m.size
		if c.Tick != nil {
			c.Tick(c.Count)
		}
		from, err := source.at(rel)
		if away(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return false, source.named(c.file(ctx, from, to, rel, m), rel)
	})
	if err != nil {
		return err
	}
	for _, d := range slices.Backward(dirs) {
		if err := setRights(filepath.Join(dst, d.rel), d.m); err != nil {
			return err
		}
	}
	return nil
}

func (c *Copier) file(ctx context.Context, from, to, rel string, m *meta) error {
	key := path.Join(c.Base, rel)
	if sha := c.Sums[key]; c.Prev != "" && sha != "" {
		old := filepath.Join(c.Prev, rel)
		if o, err := lstat(old); err == nil && o.looks(m) && o.rights(m) && os.Link(old, to) == nil {
			return c.Out.add(key, sha)
		}
	}
	for range 3 {
		sha, err := copyFile(ctx, from, to)
		if errors.Is(err, fs.ErrNotExist) {
			return nil // gone since it was seen
		}
		if err != nil {
			return err
		}
		now, err := lstat(from)
		if err == nil && !now.looks(m) { // written to while it was read
			if err := os.Remove(to); err != nil {
				return err
			}
			m = now
			continue
		}
		c.Count.Copied++
		c.Count.Written += m.size
		if err := setRights(to, m); err != nil {
			return err
		}
		return c.Out.add(key, sha)
	}
	// It never rests, such as a log. The last state read is good enough.
	sha, err := copyFile(ctx, from, to)
	if err != nil {
		return err
	}
	c.Count.Copied++
	return errors.Join(setRights(to, m), c.Out.add(key, sha))
}

// Difference is one path a restore would change.
type Difference struct {
	Path string `json:"path"`
	Do   string `json:"do"` // write, rights, delete
	size int64
	now  int64
}

// What a restore does with a path.
const (
	Write  = "write"
	Rights = "rights"
	Delete = "delete"
)

// Restorer makes a running system equal to a point, one file after the other.
// A file is either the old or the new one at any time, and running it again
// goes on where it was cut off.
type Restorer struct {
	Skip Skip
	Sums map[string]string
	Base string
	// Deep compares contents even where size and time are the same.
	Deep bool
	Tick func(bytes int64)
}

// group is one file of a point with several names.
type group struct {
	names []string
	ino   uint64
	apart bool // the names are not one file now
	size  int64
}

func (g *group) add(name string, now *meta) {
	ino := uint64(0)
	if now != nil {
		ino = now.ino
	}
	g.apart = g.apart || now == nil || len(g.names) > 0 && ino != g.ino
	g.names, g.ino = append(g.names, name), ino
}

// Diff lists what differs, without changing anything.
func (r *Restorer) Diff(ctx context.Context, src, dst string) ([]Difference, error) {
	out := []Difference{}
	in := map[string]bool{}
	groups := map[uint64]*group{}
	there, err := openPlace(dst)
	if err != nil {
		return nil, err
	}
	defer there.close()
	top, err := lstat(dst)
	if err != nil {
		return nil, err
	}
	err = walk(ctx, src, func(rel string, m *meta) (bool, error) {
		what := r.Skip.of(rel)
		if what == skipAll {
			return false, nil
		}
		in[rel] = true
		now, err := there.lstat(rel)
		if m.regular() && m.links > 1 {
			g := groups[m.ino]
			if g == nil {
				g = &group{size: m.size}
				groups[m.ino] = g
			}
			g.add(rel, now)
		}
		switch {
		case away(err):
			out = append(out, Difference{Path: rel, Do: Write, size: m.size})
		case err != nil:
			return false, err
		case now.dev != top.dev: // a subvolume of its own
			return false, nil
		case what == skipInside && m.dir() && now.dir():
			return false, nil // what is in it is not ours, and so are its rights
		case !now.looks(m), r.Deep && m.regular() && !r.equal(ctx, rel, src, there):
			out = append(out, Difference{Path: rel, Do: Write, size: m.size, now: now.size})
		case !now.rights(m):
			out = append(out, Difference{Path: rel, Do: Rights})
		}
		return what != skipInside, nil
	})
	if err != nil {
		return nil, err
	}
	// Names of one file are made anew together, or they would come apart.
	listed := map[string]bool{}
	for _, d := range out {
		if d.Do == Write {
			listed[d.Path] = true
		}
	}
	for _, g := range groups {
		for _, n := range g.names {
			if g.apart && len(g.names) > 1 && !listed[n] {
				out = append(out, Difference{Path: n, Do: Write, size: g.size, now: g.size})
			}
		}
	}
	gone := []Difference{}
	err = there.walk(ctx, func(rel string, m *meta) (bool, error) {
		what := r.Skip.of(rel)
		if what == skipAll || m.kind() == unix.S_IFSOCK {
			return false, nil
		}
		if in[rel] {
			return what != skipInside, nil
		}
		if m.dir() && r.Skip.below(rel) {
			return true, nil // something in it stays, so the folder does
		}
		if m.dev != top.dev {
			return false, nil
		}
		gone = append(gone, Difference{Path: rel, Do: Delete, now: m.size})
		return m.dir(), nil
	})
	return append(out, gone...), err
}

// equal compares a file with what the point says of it.
func (r *Restorer) equal(ctx context.Context, rel, src string, there *place) bool {
	want := r.Sums[path.Join(r.Base, rel)]
	if want == "" {
		var err error
		if want, err = hashFile(ctx, filepath.Join(src, rel)); err != nil {
			return false
		}
	}
	to, err := there.at(rel)
	if err != nil {
		return false
	}
	got, err := hashFile(ctx, to)
	return err == nil && got == want
}

// Check reads what a restore would write and returns the paths whose content
// in the point is not what was saved.
func (r *Restorer) Check(ctx context.Context, src string, list []Difference) ([]string, error) {
	bad := []string{}
	for _, d := range list {
		want := r.Sums[path.Join(r.Base, d.Path)]
		if d.Do != Write || want == "" {
			continue
		}
		got, err := hashFile(ctx, filepath.Join(src, d.Path))
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil || got != want {
			bad = append(bad, d.Path)
		}
	}
	return bad, nil
}

// Apply writes and deletes what a list of Diff says. It goes on after a file
// it cannot change and returns those.
func (r *Restorer) Apply(ctx context.Context, src, dst string, list []Difference) (failed []string, err error) {
	hard := map[uint64]string{}
	there, err := openPlace(dst)
	if err != nil {
		return nil, err
	}
	defer there.close()
	for _, d := range list {
		if err := ctx.Err(); err != nil {
			return failed, err
		}
		var err error
		switch d.Do {
		case Write:
			err = r.write(ctx, src, there, d.Path, hard)
		case Rights:
			var m *meta
			if m, err = lstat(filepath.Join(src, d.Path)); err == nil {
				err = there.setRights(d.Path, m)
			}
		case Delete:
			continue
		}
		if err != nil {
			failed = append(failed, d.Path+": "+reason(err))
		}
		if r.Tick != nil {
			r.Tick(d.size)
		}
	}
	for _, d := range slices.Backward(list) { // what is in a folder goes before it
		if d.Do != Delete {
			continue
		}
		if err := there.remove(d.Path); err != nil && !away(err) && !errors.Is(err, unix.ENOTEMPTY) {
			failed = append(failed, d.Path+": "+reason(err))
		}
	}
	return failed, nil
}

// Times gives the folders their times back, which writing into them changed.
func (r *Restorer) Times(ctx context.Context, src, dst string) error {
	there, err := openPlace(dst)
	if err != nil {
		return err
	}
	defer there.close()
	top, err := lstat(dst)
	if err != nil {
		return err
	}
	return walk(ctx, src, func(rel string, m *meta) (bool, error) {
		if !m.dir() || r.Skip.of(rel) != skipNone {
			return false, nil
		}
		now, err := there.lstat(rel)
		if err != nil || !now.dir() || now.dev != top.dev {
			return false, nil
		}
		if now.mtime != m.mtime || !now.rights(m) {
			_ = there.setRights(rel, m)
		}
		return true, nil
	})
}

func reason(err error) string {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err.Error()
	}
	return err.Error()
}

func (r *Restorer) write(ctx context.Context, src string, there *place, rel string, hard map[uint64]string) error {
	from := filepath.Join(src, rel)
	m, err := lstat(from)
	if err != nil {
		return err
	}
	to, err := there.at(rel)
	if err != nil {
		return err
	}
	now, err := lstat(to)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if now != nil && now.dir() != m.dir() {
		if err := there.removeAll(now.dev, r.Skip, rel); err != nil {
			return err
		}
	}
	if to, err = there.at(rel); err != nil {
		return err
	}
	if m.dir() {
		if now == nil || !now.dir() {
			if err := m.create(to); err != nil {
				return err
			}
		}
		return setRights(to, m)
	}
	tmp := filepath.Join(filepath.Dir(to), tempPrefix+shortHash(rel))
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if first, ok := hard[m.ino]; ok && m.regular() && m.links > 1 {
		if other, err := there.at(first); err == nil && os.Link(other, tmp) == nil {
			return os.Rename(tmp, to)
		}
	}
	if m.regular() {
		sha, err := copyFile(ctx, from, tmp)
		if err != nil {
			return err
		}
		if want := r.Sums[path.Join(r.Base, rel)]; want != "" && sha != want {
			return errors.Join(errors.New("damaged in the point"), os.Remove(tmp))
		}
	} else if err := m.create(tmp); err != nil {
		return err
	}
	if err := setRights(tmp, m); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	if err := os.Rename(tmp, to); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	if m.regular() && m.links > 1 {
		hard[m.ino] = rel
	}
	return nil
}

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

func (p *place) setRights(rel string, m *meta) error {
	name, err := p.at(rel)
	if err != nil {
		return err
	}
	return setRights(name, m)
}

func (p *place) remove(rel string) error {
	name, err := p.at(rel)
	if err != nil {
		return err
	}
	err = os.Remove(name)
	p.forget()
	return err
}

// removeAll deletes what stands where something of another kind belongs. It
// goes into no other file system and leaves alone what is not ours.
func (p *place) removeAll(dev uint64, skip Skip, rel string) error {
	m, err := p.lstat(rel)
	if err != nil {
		return err
	}
	if m.dir() {
		if m.dev != dev || skip.of(rel) != skipNone || skip.below(rel) {
			return errors.New("something in it is not part of a restore point")
		}
		list, err := p.names(rel)
		if err != nil {
			return err
		}
		for _, n := range list {
			if err := p.removeAll(dev, skip, path.Join(rel, n)); err != nil {
				return err
			}
		}
	}
	return p.remove(rel)
}

// every calls f at most once in a while.
func every(d time.Duration, f func(Counts)) func(Counts) {
	var last time.Time
	return func(c Counts) {
		if now := time.Now(); now.Sub(last) >= d {
			last = now
			f(c)
		}
	}
}
