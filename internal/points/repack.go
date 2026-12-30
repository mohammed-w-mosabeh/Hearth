package points

import (
	"archive/tar"
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// repack builds a package file from what is installed: the last way to keep a
// version that no source has any more. Settings files go in as they are now.

// controlFiles are the parts of a package dpkg keeps beside its list.
var controlFiles = []string{"preinst", "postinst", "prerm", "postrm", "config", "templates", "triggers", "shlibs", "symbols", "md5sums"}

// leftOut are fields dpkg adds, which no package file has.
var leftOut = []string{"Status", "Conffiles", "Config-Version", "Triggers-Pending", "Triggers-Awaited"}

type packer struct {
	root string // "" for the real system
}

// stanza returns the lines of a package in dpkg's list.
func (k packer) stanza(p Package) ([]string, error) {
	f, err := os.Open(filepath.Join(k.root, "/var/lib/dpkg/status")) // #nosec G304 -- dpkg's own list
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var cur []string
	for {
		more := sc.Scan()
		if l := sc.Text(); more && l != "" {
			cur = append(cur, l)
			continue
		}
		if slices.Contains(cur, "Package: "+p.Name) && slices.Contains(cur, "Architecture: "+p.Arch) && slices.Contains(cur, "Version: "+p.Version) {
			return cur, nil
		}
		if cur = cur[:0]; !more {
			return nil, errors.Join(errors.New("not in dpkg's list"), sc.Err())
		}
	}
}

// control splits a stanza into a package's control file and its conffiles.
func control(stanza []string) (text string, conffiles []string) {
	var b strings.Builder
	field := ""
	for _, l := range stanza {
		if l[0] != ' ' && l[0] != '\t' {
			field, _, _ = strings.Cut(l, ":")
		} else if field == "Conffiles" {
			// "/etc/x hash [obsolete|remove-on-upgrade]"
			if f := strings.Fields(l); len(f) >= 2 && strings.HasPrefix(f[0], "/") && !slices.Contains(f[2:], "obsolete") && !slices.Contains(f[2:], "remove-on-upgrade") && f[1] != "newconffile" {
				conffiles = append(conffiles, f[0])
			}
		}
		if !slices.Contains(leftOut, field) {
			b.WriteString(l + "\n")
		}
	}
	return b.String(), conffiles
}

func (k packer) info(p Package, kind string) string {
	dir := filepath.Join(k.root, "/var/lib/dpkg/info")
	for _, n := range []string{p.Name + ":" + p.Arch, p.Name} {
		name := filepath.Join(dir, n+"."+kind)
		if _, err := os.Lstat(name); err == nil {
			return name
		}
	}
	return ""
}

// diverted maps paths to where dpkg really put them for this package.
func (k packer) diverted(pkg string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(k.root, "/var/lib/dpkg/diversions")) // #nosec G304 -- dpkg's own
	if err != nil {
		return out
	}
	l := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	for i := 0; i+2 < len(l); i += 3 {
		if l[i+2] != pkg { // the package that diverts keeps its own place
			out[l[i]] = l[i+1]
		}
	}
	return out
}

// pack writes the package file to dst.
func (k packer) pack(ctx context.Context, p Package, dst string) error {
	st, err := k.stanza(p)
	if err != nil {
		return err
	}
	text, conffiles := control(st)
	list, err := os.ReadFile(cmp.Or(k.info(p, "list"), "/nonexistent")) // #nosec G304 -- dpkg's own
	if err != nil {
		return err
	}
	data, err := os.CreateTemp(filepath.Dir(dst), "data-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(data.Name()); _ = data.Close() }()
	present, err := k.data(ctx, data, p, strings.Split(strings.TrimRight(string(list), "\n"), "\n"))
	if err != nil {
		return err
	}
	conffiles = slices.DeleteFunc(conffiles, func(c string) bool { return !present[c] })
	ctl, err := os.CreateTemp(filepath.Dir(dst), "control-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(ctl.Name()); _ = ctl.Close() }()
	if err := k.controlTar(ctl, p, text, conffiles); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- a folder of our own
	if err != nil {
		return err
	}
	w := bufio.NewWriter(out)
	_, err = w.WriteString("!<arch>\n")
	err = errors.Join(err, member(w, "debian-binary", 4, strings.NewReader("2.0\n")))
	for _, m := range []struct {
		name string
		f    *os.File
	}{{"control.tar.gz", ctl}, {"data.tar.gz", data}} {
		if err != nil {
			break
		}
		var fi os.FileInfo
		if fi, err = m.f.Stat(); err == nil {
			if _, err = m.f.Seek(0, io.SeekStart); err == nil {
				err = member(w, m.name, fi.Size(), m.f)
			}
		}
	}
	if err = errors.Join(err, w.Flush(), out.Close()); err != nil {
		_ = os.Remove(dst)
	}
	return err
}

// member writes one part of an ar archive.
func member(w io.Writer, name string, size int64, r io.Reader) error {
	if size >= 1e10 {
		return errors.New("too large for a package file")
	}
	if _, err := fmt.Fprintf(w, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", name, 0, 0, 0, "100644", size); err != nil {
		return err
	}
	if n, err := io.Copy(w, r); err != nil || n != size {
		return errors.Join(err, errors.New("it changed while it was read"))
	}
	if size%2 == 1 {
		_, err := io.WriteString(w, "\n")
		return err
	}
	return nil
}

func (k packer) controlTar(f io.Writer, p Package, text string, conffiles []string) error {
	z, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	t := tar.NewWriter(z)
	add := func(name string, mode int64, b []byte) error {
		if err := t.WriteHeader(&tar.Header{Name: "./" + name, Typeflag: tar.TypeReg, Mode: mode, Size: int64(len(b)), Uname: "root", Gname: "root", ModTime: time.Unix(0, 0)}); err != nil {
			return err
		}
		_, err := t.Write(b)
		return err
	}
	err := errors.Join(t.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755, Uname: "root", Gname: "root", ModTime: time.Unix(0, 0)}),
		add("control", 0o644, []byte(text)))
	if len(conffiles) > 0 {
		err = errors.Join(err, add("conffiles", 0o644, []byte(strings.Join(conffiles, "\n")+"\n")))
	}
	for _, c := range controlFiles {
		name := k.info(p, c)
		if name == "" {
			continue
		}
		b, rerr := os.ReadFile(name) // #nosec G304 -- dpkg's own
		if rerr != nil {
			return rerr
		}
		mode := int64(0o644)
		if slices.Contains([]string{"preinst", "postinst", "prerm", "postrm", "config"}, c) {
			mode = 0o755
		}
		err = errors.Join(err, add(c, mode, b))
	}
	return errors.Join(err, t.Close(), z.Close())
}

// data writes the installed files, and returns which there were.
func (k packer) data(ctx context.Context, f io.Writer, p Package, list []string) (map[string]bool, error) {
	z, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	t := tar.NewWriter(z)
	diverted := k.diverted(p.Name)
	present, parents := map[string]bool{}, map[string]bool{}
	for _, n := range list {
		parents[path.Dir(n)] = true
	}
	links := map[[2]uint64]string{} // hard links between the package's own files
	for _, name := range list {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if name == "/." || !strings.HasPrefix(name, "/") || path.Clean(name) != name {
			if name == "/." {
				if err := t.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755, Uname: "root", Gname: "root"}); err != nil {
					return nil, err
				}
			}
			continue
		}
		at := filepath.Join(k.root, name)
		if to, ok := diverted[name]; ok {
			at = filepath.Join(k.root, to)
		}
		fi, err := os.Lstat(at) // #nosec G703 -- from dpkg's own list, cleaned above
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue // left out at installation, or removed since
		}
		if err != nil {
			return nil, err
		}
		link := ""
		if fi.Mode()&os.ModeSymlink != 0 && parents[name] {
			// /lib of an old package, now a link to /usr/lib: a folder still.
			if fi, err = os.Stat(at); err != nil { // #nosec G703 -- the same
				return nil, err
			}
		} else if fi.Mode()&os.ModeSymlink != 0 {
			if link, err = os.Readlink(at); err != nil {
				return nil, err
			}
		}
		h, err := tar.FileInfoHeader(fi, link)
		if err != nil {
			continue // a socket is nothing a package ships
		}
		h.Name = "." + name
		if fi.IsDir() {
			h.Name += "/"
		}
		if name == "/root" { // the unit sees an empty one
			h.Mode = 0o700
		}
		h.Format = tar.FormatGNU // dpkg reads no PAX headers
		h.AccessTime, h.ChangeTime = time.Time{}, time.Time{}
		if s, ok := fi.Sys().(*syscall.Stat_t); ok && fi.Mode().IsRegular() && s.Nlink > 1 {
			id := [2]uint64{s.Dev, s.Ino}
			if first, ok := links[id]; ok {
				h.Typeflag, h.Linkname, h.Size = tar.TypeLink, first, 0
			} else {
				links[id] = h.Name
			}
		}
		if err := t.WriteHeader(h); err != nil {
			return nil, err
		}
		present[name] = true
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if err := copyFile(t, at, fi); err != nil {
			return nil, err
		}
	}
	return present, errors.Join(t.Close(), z.Close())
}

// copyFile copies the content of the very file that fi is of: a service's user
// could swap a folder of its own for a link in between, and another file would
// be saved under this one's owner and mode.
func copyFile(w io.Writer, name string, fi os.FileInfo) error {
	in, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0) // #nosec G304 G703 -- a file of an installed package
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if now, err := in.Stat(); err != nil || !os.SameFile(now, fi) {
		return errors.Join(err, errors.New("a file was replaced while it was read"))
	}
	if n, err := io.Copy(w, io.LimitReader(in, fi.Size())); err != nil || n != fi.Size() {
		return errors.Join(err, errors.New("a file changed while it was read"))
	}
	return nil
}
