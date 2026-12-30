package clean

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Another program changes a folder for a link to somewhere else, over and
// over, while the worker deletes, holds and restores below it. Whatever the
// moment, nothing outside is touched.
func TestRacesNeverLeadOutside(t *testing.T) {
	h := newHome(t)
	outside := t.TempDir()
	for _, n := range []string{"x.iso", "tree/a", "tree/b/c"} {
		p := filepath.Join(outside, n)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, []byte("precious"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	before := shape(t, outside)
	dir, link := filepath.Join(h.dir, "d"), filepath.Join(h.dir, "link")
	if err := errors.Join(os.Mkdir(dir, 0o700), os.Symlink(outside, link)); err != nil {
		t.Fatal(err)
	}
	stop, swapped := make(chan struct{}), make(chan int)
	go func() {
		n := 0
		for {
			select {
			case <-stop:
				swapped <- n
				return
			default:
				if unix.Renameat2(unix.AT_FDCWD, dir, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE) == nil {
					n++
				}
			}
		}
	}()
	w := h.worker()
	refused, did := 0, 0
	real := func() string { // where the folder is right now
		if fi, err := os.Lstat(dir); err == nil && fi.IsDir() {
			return dir
		}
		return link
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		for _, op := range []string{"file", "tree", "hold"} {
			name := map[string]string{"file": "x.iso", "tree": "tree", "hold": "x.iso"}[op]
			// Made through the open folder, so that the test itself is not led out.
			fd, err := openDir(h.dir, real())
			if err != nil {
				continue
			}
			if op == "tree" {
				_ = unix.Mkdirat(fd, name, 0o700)
				_ = unix.Mkdirat(fd, name+"/b", 0o700)
			} else if f, err := unix.Openat(fd, name, unix.O_CREAT|unix.O_WRONLY|unix.O_CLOEXEC, 0o600); err == nil {
				_ = unix.Close(f)
			}
			id, _, err := look(fd, name)
			_ = unix.Close(fd)
			if err != nil {
				continue
			}
			it := Item{Path: filepath.Join(dir, name), ID: id}
			if op != "hold" {
				err = w.delete(it)
			} else if it.Trash, err = w.hold(it, noted); err == nil {
				_ = w.restore(it)
				_ = w.expire(it)
			}
			if err != nil {
				refused++
			} else {
				did++
			}
		}
	}
	close(stop)
	n := <-swapped
	t.Logf("%d swaps, %d done, %d refused", n, did, refused)
	if n == 0 || did == 0 || refused == 0 {
		t.Error("the race was not run")
	}
	if after := shape(t, outside); after != before {
		t.Errorf("outside was\n%sand is\n%s", before, after)
	}
}
