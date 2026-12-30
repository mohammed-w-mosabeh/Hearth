package clean

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// Info describes a project.
type Info struct {
	Commit int64    `json:"commit,omitempty"` // when the last one was made, Unix seconds
	Git    string   `json:"git"`              // none, clean or dirty
	By     string   `json:"by,omitempty"`     // a program that works in it
	Keep   bool     `json:"keep,omitempty"`   // .hearth-keep: all of it
	Kept   []string `json:"kept,omitempty"`   // or these folders in it
	Files  []string `json:"files,omitempty"`  // which of LockFiles it has
}

// KeepFile in a project's folder says what Fusha leaves alone there.
const KeepFile = ".hearth-keep"

// LockFiles tell which command fetches a project's packages again.
var LockFiles = []string{
	"pnpm-lock.yaml", "yarn.lock", ".yarnrc.yml", "bun.lock", "bun.lockb", "package-lock.json", "npm-shrinkwrap.json",
	"composer.lock", "uv.lock", "poetry.lock", "pdm.lock", "Pipfile.lock", "deno.lock",
	"stack.yaml", "cabal.project", "pubspec.lock", "gradlew", "mvnw",
}

const (
	maxKeep  = 64 << 10
	maxKept  = 200
	headless = 128 // git's exit code without a commit
)

// ParseKeep reads a .hearth-keep file: a folder of the project per line, and
// lines that start with # as notes. One that names nothing keeps it all, and
// so does one that cannot be understood: the owner wanted something kept.
func ParseKeep(b []byte) (all bool, names []string) {
	if len(b) > maxKeep || !utf8.Valid(b) {
		return true, nil
	}
	for line := range bytes.Lines(b) {
		n := strings.TrimSuffix(strings.TrimSpace(string(line)), "/")
		if n == "" || strings.HasPrefix(n, "#") {
			continue
		}
		n = strings.TrimPrefix(n, "./")
		if !filepath.IsLocal(n) || filepath.Clean(n) != n || n == "." || !CleanPath("/"+n) || len(names) == maxKept {
			return true, nil
		}
		names = append(names, n)
	}
	return len(names) == 0, names
}

// project describes the folder of an item.
func (w *worker) project(ctx context.Context, it Item, use *Use) (*Info, error) {
	dir, err := openDir(w.req.Home, it.Path)
	if err != nil {
		return nil, moved(err)
	}
	defer func() { _ = unix.Close(dir) }()
	out := &Info{Git: "none", By: use.Working(it.Path)}
	for _, n := range LockFiles {
		var st unix.Stat_t
		if unix.Fstatat(dir, n, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFREG {
			out.Files = append(out.Files, n)
		}
	}
	if fd, err := unix.Openat(dir, KeepFile, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0); err == nil {
		f := os.NewFile(uintptr(fd), KeepFile) // #nosec G115 -- a descriptor
		b, rerr := io.ReadAll(io.LimitReader(f, maxKeep+1))
		_ = f.Close()
		if out.Keep, out.Kept = ParseKeep(b); rerr != nil {
			out.Keep = true
		}
	} else if err != unix.ENOENT { //nolint:errorlint // a plain errno
		out.Keep = true
	}
	if repo := repository(it.Path, w.req.Home); repo != "" {
		out.Commit, out.Git = gitState(ctx, repo)
	}
	return out, nil
}

// repository is the nearest one around path, or "".
func repository(path, home string) string {
	for dir := path; within(dir, home) && dir != home; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
	}
	return ""
}

// gitState says when the last commit was made and whether there is work that
// is not committed. What cannot be read counts as such work.
func gitState(ctx context.Context, repo string) (commit int64, state string) {
	res, err := safeexec.Run(ctx, "git-commit", safeexec.GitCommit(repo, "")...)
	if err != nil || res.ExitCode != 0 && res.ExitCode != headless {
		return 0, "dirty"
	}
	at, _, _ := strings.Cut(string(res.Stdout), " ")
	commit, _ = strconv.ParseInt(at, 10, 64)
	if commit <= 0 {
		return 0, "dirty"
	}
	for _, c := range []struct {
		name string
		args []string
	}{{"git-staged", safeexec.GitStaged(repo, "")}, {"git-new", safeexec.GitNew(repo, "")}} {
		if res, err := safeexec.Run(ctx, c.name, c.args...); err != nil || res.ExitCode != 0 || len(res.Stdout) > 0 {
			return commit, "dirty"
		}
	}
	res, err = safeexec.Run(ctx, "git-index", safeexec.GitIndex(repo, "")...)
	if err != nil || res.ExitCode != 0 || res.Truncated || changed(repo, res.Stdout) {
		return commit, "dirty"
	}
	return commit, "clean"
}

// changed compares the files with what Git's index notes of them: size and
// date. Git's own comparison would run the filters a repository sets.
func changed(repo string, debug []byte) bool {
	var name string
	var mtime string
	sc := bufio.NewScanner(bytes.NewReader(debug))
	sc.Buffer(nil, 64<<10)
	for sc.Scan() {
		line := sc.Text()
		field, indented := strings.CutPrefix(line, "  ")
		if !indented {
			name = line
			if strings.HasPrefix(name, `"`) {
				var err error
				if name, err = strconv.Unquote(name); err != nil {
					return true
				}
			}
			continue
		}
		if v, ok := strings.CutPrefix(field, "mtime: "); ok {
			mtime = v
			continue
		}
		v, ok := strings.CutPrefix(field, "size: ")
		if !ok {
			continue
		}
		size, _, _ := strings.Cut(v, "\t")
		if !filepath.IsLocal(name) {
			return true
		}
		var st unix.Stat_t
		if unix.Lstat(filepath.Join(repo, name), &st) != nil {
			return true
		}
		if st.Mode&unix.S_IFMT == unix.S_IFDIR { // a submodule
			continue
		}
		sec, nsec, _ := strings.Cut(mtime, ":")
		if size != strconv.FormatInt(st.Size&0xffffffff, 10) || sec != strconv.FormatInt(st.Mtim.Sec, 10) || nsec != "0" && nsec != strconv.FormatInt(st.Mtim.Nsec, 10) {
			return true
		}
	}
	return sc.Err() != nil
}
