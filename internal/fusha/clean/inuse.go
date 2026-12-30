package clean

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode"
)

// Use is what the user's programs have open: the files, the folder each
// works in, its program and the libraries it loaded.
type Use struct {
	names map[string]bool   // of the programs themselves
	dirs  map[string]string // the folders programs work in, shells left out
	paths map[string]string // to the program's name
	files map[[2]uint64]string
}

const maxMaps = 8 << 20

// idle are programs that stand in a folder without using what is in it.
var idle = map[string]bool{"bash": true, "zsh": true, "fish": true, "sh": true, "dash": true, "ksh": true, "tmux: server": true, "screen": true}

// InUse reads proc. Other users' programs cannot be looked into.
func InUse(proc string) (*Use, error) {
	u := &Use{names: map[string]bool{}, dirs: map[string]string{}, paths: map[string]string{}, files: map[[2]uint64]string{}}
	dirs, err := os.ReadDir(proc)
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		p := filepath.Join(proc, d.Name())
		raw, err := os.ReadFile(filepath.Join(p, "comm")) // #nosec G304 -- in /proc
		if err != nil {
			continue
		}
		name := strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) {
				return r
			}
			return -1
		}, strings.ToValidUTF8(string(raw), ""))
		if fi, err := os.Stat(p); err == nil {
			// Another user's program uses its own caches.
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == os.Getuid() {
				u.names[name] = true
			}
		}
		for _, l := range []string{"cwd", "exe"} {
			u.link(filepath.Join(p, l), name)
		}
		if to, err := os.Readlink(filepath.Join(p, "cwd")); err == nil && !idle[strings.TrimPrefix(name, "-")] {
			u.dirs[to] = name
		}
		fds, _ := os.ReadDir(filepath.Join(p, "fd"))
		for _, fd := range fds {
			u.link(filepath.Join(p, "fd", fd.Name()), name)
		}
		u.maps(filepath.Join(p, "maps"), name)
	}
	return u, nil
}

func (u *Use) link(link, name string) {
	to, err := os.Readlink(link)
	if err != nil || !filepath.IsAbs(to) {
		return
	}
	u.paths[to] = name
	// The path is as that program sees it; the file itself is certain.
	if fi, err := os.Stat(link); err == nil && fi.Mode().IsRegular() {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			u.files[[2]uint64{st.Dev, st.Ino}] = name
		}
	}
}

func (u *Use) maps(file, name string) {
	f, err := os.Open(file) // #nosec G304 -- in /proc
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(io.LimitReader(f, maxMaps))
	for sc.Scan() {
		if _, p, ok := strings.Cut(sc.Text(), " /"); ok {
			u.paths["/"+p] = name
		}
	}
}

// By is the name of a program that has path, or something in it, open; ""
// for none.
func (u *Use) By(path string, dev, ino uint64) string {
	if n := u.files[[2]uint64{dev, ino}]; n != "" {
		return n
	}
	if n := u.paths[path]; n != "" {
		return n
	}
	for p, n := range u.paths {
		if within(p, path) {
			return n
		}
	}
	return ""
}

// Working is the name of a program that works in the folder or below it. A
// development server reads its packages once and then has none of them open,
// but it stays in the project.
func (u *Use) Working(dir string) string {
	for p, n := range u.dirs {
		if within(p, dir) {
			return n
		}
	}
	return ""
}
