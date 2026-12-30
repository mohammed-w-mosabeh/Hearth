// Package trim gives back the pages of the program's own file that are no
// longer in use: what only the start needed, and the web page once a browser
// has it. The kernel keeps a page mapped until memory runs short, so they
// would count against the memory budget (CLAUDE.md) for as long as Hearth
// runs. A page that is needed again is read again.
package trim

import (
	"bufio"
	"context"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	every  = time.Minute
	enough = 20 << 10 // kB of file pages that are left alone; what runs all the time needs about 18 MB
)

// Run looks once a minute until ctx ends.
func Run(ctx context.Context) {
	exe, err := os.Readlink("/proc/self/exe")
	if err != nil {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if filePages() > enough {
				Drop(exe)
			}
		}
	}
}

// Drop gives back every page of exe that this process has mapped for reading
// or running. It never touches a writable mapping, whose changes would be
// lost. An updated package puts a new file in place, so the mapped one stays
// what it was.
func Drop(exe string) {
	f, err := os.Open("/proc/self/maps")
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	for _, r := range ranges(f, exe) {
		_, _, _ = unix.Syscall(unix.SYS_MADVISE, r[0], r[1]-r[0], unix.MADV_DONTNEED)
	}
}

// ranges reads the start and end of each private mapping of exe that cannot
// be written to. The kernel marks the file "(deleted)" once an update has
// replaced it.
func ranges(maps io.Reader, exe string) [][2]uintptr {
	var out [][2]uintptr
	for s := bufio.NewScanner(maps); s.Scan(); {
		// from-to perms offset device inode name
		f := strings.SplitN(s.Text(), " ", 6)
		if len(f) != 6 || strings.TrimSuffix(strings.TrimSpace(f[5]), " (deleted)") != exe || (f[1] != "r-xp" && f[1] != "r--p") {
			continue
		}
		a, b, _ := strings.Cut(f[0], "-")
		from, err1 := strconv.ParseUint(a, 16, 64)
		to, err2 := strconv.ParseUint(b, 16, 64)
		if err1 == nil && err2 == nil && from < to {
			out = append(out, [2]uintptr{uintptr(from), uintptr(to)})
		}
	}
	return out
}

// filePages is how much of the process's memory is pages of files, in kB; a
// program that lies in a tmpfs counts as shared memory.
func filePages() int {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	sum := 0
	for _, name := range []string{"RssFile:", "RssShmem:"} {
		_, rest, _ := strings.Cut(string(b), name)
		n, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
		kb, _ := strconv.Atoi(n)
		sum += kb
	}
	return sum
}
