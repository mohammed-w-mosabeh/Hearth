// Package ghost finds files that were deleted while a program still has them
// open: they take space that no folder shows (docs/specs/fusha.md F4). It
// reads links and sizes under /proc and opens no file.
package ghost

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/sys/unix"
)

// Max is how many files a list holds, the largest ones.
const Max = 100

const (
	minBytes = 1_000_000 // smaller ones explain nothing
	maxText  = 1024
)

// File is one deleted file and the first program that has it open.
type File struct {
	PID    int    `json:"pid"`
	Name   string `json:"name"`
	Cgroup string `json:"cgroup"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	Dev    uint64 `json:"dev"`
}

// List is what Find found.
type List struct {
	Files []File `json:"files"`
	// ByDev sums every such file by its file system, those not listed too.
	ByDev map[uint64]int64 `json:"by_dev"`
}

type inode struct{ dev, ino uint64 }

// inMemory are file systems that use no disk.
var inMemory = map[int64]bool{unix.TMPFS_MAGIC: true, unix.RAMFS_MAGIC: true, unix.HUGETLBFS_MAGIC: true}

// Find looks at every process it may, under proc.
func Find(proc string) (List, error) {
	out := List{Files: []File{}, ByDev: map[uint64]int64{}}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return out, err
	}
	var pids []int
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil && n > 0 {
			pids = append(pids, n)
		}
	}
	slices.Sort(pids) // a parent before its children
	seen := map[inode]bool{}
	for _, pid := range pids {
		dir := filepath.Join(proc, strconv.Itoa(pid))
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue // another user's, or gone
		}
		for _, fd := range fds {
			link := filepath.Join(dir, "fd", fd.Name())
			target, err := os.Readlink(link)
			if err != nil || !strings.HasPrefix(target, "/") || !strings.HasSuffix(target, " (deleted)") {
				continue
			}
			var st unix.Stat_t
			if unix.Stat(link, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 0 {
				continue
			}
			size := st.Blocks * 512
			k := inode{st.Dev, st.Ino}
			if size < minBytes || seen[k] {
				continue
			}
			var fs unix.Statfs_t
			if unix.Statfs(link, &fs) != nil || inMemory[int64(fs.Type)] { //nolint:unconvert // 32 bits on some machines
				continue
			}
			seen[k] = true
			out.ByDev[st.Dev] += size
			out.Files = append(out.Files, File{PID: pid, Name: text(read(dir, "comm")), Cgroup: cgroup(read(dir, "cgroup")), Path: text(strings.TrimSuffix(target, " (deleted)")), Bytes: size, Dev: st.Dev})
		}
	}
	slices.SortStableFunc(out.Files, func(a, b File) int { return cmp.Compare(b.Bytes, a.Bytes) })
	out.Files = out.Files[:min(len(out.Files), Max)]
	return out, nil
}

func read(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- under /proc
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(b), "\n")
}

func cgroup(s string) string {
	for line := range strings.Lines(s) {
		if p, ok := strings.CutPrefix(line, "0::"); ok {
			return text(strings.TrimSuffix(p, "\n"))
		}
	}
	return ""
}

// text cleans what a program chose: no control character, valid, bounded.
func text(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '\uFFFD'
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	if len(s) > maxText {
		s = strings.ToValidUTF8(s[:maxText], "") + "…"
	}
	return s
}
