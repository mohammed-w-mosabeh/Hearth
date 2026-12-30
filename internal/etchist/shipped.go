package etchist

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

var (
	pkgName    = lazyre.New(`^[a-z0-9][a-z0-9+.-]{0,100}$`)
	pkgVersion = lazyre.New(`^[0-9][A-Za-z0-9.+~:-]{0,100}$`)
	pkgArch    = lazyre.New(`^[a-z0-9][a-z0-9-]{0,30}$`)

	errNoPackage = errors.New("the package could not be found or fetched")
)

const maxShipped = 1 << 20

// Default is a file beside what its package shipped.
type Default struct {
	Package    string         `json:"package"`
	Version    string         `json:"version"`
	Downloaded bool           `json:"downloaded"`
	Diff       *confhist.Diff `json:"diff"` // from the package's to the current
	Masked     int            `json:"masked"`
}

// Shipped compares a conffile with the one in its package: from apt's cache,
// or fetched by apt as the user, which checks its signature chain.
func (s *Service) Shipped(ctx context.Context, entry string) (*Default, error) {
	var cur confhist.Shipped
	if err := s.read(ctx, confhist.ReadParams{View: "shipped", Entry: entry}, &cur); err != nil {
		return nil, err
	}
	if !pkgName.MatchString(cur.Package) || !pkgVersion.MatchString(cur.Version) || !pkgArch.MatchString(cur.Arch) {
		return nil, errNoPackage
	}
	s.shipped.Lock()
	defer s.shipped.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	out := &Default{Package: cur.Package, Version: cur.Version, Masked: len(cur.Masked)}
	name := cur.Package + "_" + strings.ReplaceAll(cur.Version, ":", "%3a") + "_" + cur.Arch + ".deb"
	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(s.cfg.Dir, "deb-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	deb := filepath.Join(s.cfg.Archive, name)
	if fi, err := os.Lstat(deb); err != nil || !fi.Mode().IsRegular() {
		if err := s.fetch(ctx, dir, cur); err != nil {
			s.cfg.Log.Info("config history: the package was not fetched", "package", cur.Package, "err", err)
			return nil, errNoPackage
		}
		deb, out.Downloaded = filepath.Join(dir, name), true
	}
	b, err := s.member(ctx, dir, deb, "etc/"+cur.Path)
	if err != nil {
		return nil, errNoPackage
	}
	lines, _ := confhist.MaskText(cur.Path, b)
	out.Diff = confhist.CompareMasked(lines, cur.Lines)
	return out, nil
}

// fetch lets apt download the package into dir.
func (s *Service) fetch(ctx context.Context, dir string, p confhist.Shipped) error {
	_, err := s.cfg.Run(ctx, pkgs.Job{Desc: "Fetch " + p.Package + " to compare its settings", Path: "/usr/bin/apt-get",
		Argv: []string{"apt-get", "-q", "download", p.Package + ":" + p.Arch + "=" + p.Version},
		Env:  []string{"LC_ALL=C"}, Dir: dir, Background: true, MaxMemory: 300 << 20, Stop: true})
	return err
}

// memberFile is where the worker leaves the file it took out.
const memberFile = "member"

// member has one file taken out of a package, in a unit of its own: to
// unpack a large package takes more memory than hearthd may have.
func (s *Service) member(ctx context.Context, dir, deb, name string) ([]byte, error) {
	if _, err := s.cfg.Run(ctx, pkgs.Job{Desc: "Read a file from a package", Path: s.cfg.Exe, Argv: []string{"hearthd", "deb-member", deb, name}, Dir: dir,
		Background: true, MaxMemory: 200 << 20, Stop: true}); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(dir, memberFile)) // #nosec G304 -- hearthd's own folder
}

// MemberWorker is "hearthd deb-member DEB NAME". It writes into the folder it
// was started in.
func MemberWorker(ctx context.Context, deb, name string) error {
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() {
		_ = w.CloseWithError(safeexec.RunTo(ctx, w, "dpkg-deb-files", "--fsys-tarfile", deb))
		close(done)
	}()
	b, err := fromTar(r, name)
	_ = r.CloseWithError(errFound) // dpkg-deb need not unpack the rest
	<-done
	if err != nil {
		return err
	}
	return os.WriteFile(memberFile, b, 0o600)
}

var errFound = errors.New("found")

func fromTar(r io.Reader, name string) ([]byte, error) {
	t := tar.NewReader(r)
	for {
		h, err := t.Next()
		if err != nil {
			return nil, err
		}
		if strings.TrimPrefix(h.Name, "./") != name || h.Typeflag != tar.TypeReg {
			continue
		}
		if h.Size > maxShipped {
			return nil, errors.New("too large")
		}
		return io.ReadAll(t)
	}
}

// lines reads one of dpkg's lists.
func lines(file string) []string {
	b, err := os.ReadFile(file) // #nosec G304 -- a package name of dpkg's own form in dpkg's folder
	if err != nil {
		return nil
	}
	return strings.Split(string(b), "\n")
}
