package fullpoint

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/unix"
)

// A service's user owns a folder of the system and swaps it for a link after
// the restore has looked at it: root must write, change and delete nothing
// where the link leads.
func TestRestoreFollowsNoSwappedFolder(t *testing.T) {
	src, dst, away := t.TempDir(), t.TempDir(), t.TempDir()
	tree(t, src, map[string]string{"var/app/shadow": "attacker", "var/app/mode": "same", "var/app/deep/x": "new"})
	tree(t, dst, map[string]string{"var/app/shadow": "old", "var/app/mode": "same", "var/app/deep/x": "old", "var/app/gone": "extra"})
	tree(t, away, map[string]string{"shadow": "root's", "mode": "same", "deep/x": "root's", "gone": "root's"})
	when := unix.NsecToTimespec(1e18)
	for _, f := range []string{src, dst} {
		must(t, unix.UtimesNanoAt(unix.AT_FDCWD, filepath.Join(f, "var/app/mode"), []unix.Timespec{when, when}, 0))
	}
	must(t, os.Chmod(filepath.Join(src, "var/app/mode"), 0o777)) // #nosec G302 -- to be seen in the copy
	r := &Restorer{Skip: Skip{}, Deep: true}
	list, err := r.Diff(t.Context(), src, dst)
	if err != nil || len(list) < 4 {
		t.Fatal(list, err)
	}
	must(t, os.Rename(filepath.Join(dst, "var/app"), filepath.Join(dst, "var/moved")))
	must(t, os.Symlink(away, filepath.Join(dst, "var/app")))
	failed, err := r.Apply(t.Context(), src, dst, list)
	if err != nil || len(failed) == 0 {
		t.Error("it did not notice", failed, err)
	}
	must(t, r.Times(t.Context(), src, dst))
	for name, want := range map[string]string{"shadow": "root's", "deep/x": "root's", "gone": "root's"} {
		if b, err := os.ReadFile(filepath.Join(away, name)); err != nil || string(b) != want { // #nosec G304 -- the test's own
			t.Errorf("%s: %q %v", name, b, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(away, "mode")); err != nil || fi.Mode().Perm() == 0o777 {
		t.Error("rights changed behind the link", err)
	}
	if l, _ := os.ReadDir(away); len(l) != 4 {
		t.Error(l)
	}
	// Looked at again, the link is what it is, and the folder comes back.
	if list, err = r.Diff(t.Context(), src, dst); err != nil {
		t.Fatal(err)
	}
	if failed, err = r.Apply(t.Context(), src, dst, list); err != nil || len(failed) != 0 {
		t.Error(failed, err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "var/app/deep/x")); err != nil || string(b) != "new" { // #nosec G304 G122 -- the same
		t.Errorf("%q %v", b, err)
	}
}

// The same while a point is made: what a link leads to must not get into it
// under another file's name and rights.
func TestCopyFollowsNoSwappedFolder(t *testing.T) {
	src, away := t.TempDir(), t.TempDir()
	tree(t, src, map[string]string{"app/a": "mine", "app/key": "mine", "other": "x"})
	tree(t, away, map[string]string{"a": "root's", "key": "root's"})
	var stop atomic.Bool
	done := make(chan struct{})
	app, moved := filepath.Join(src, "app"), filepath.Join(src, "moved")
	go func() {
		defer close(done)
		for !stop.Load() {
			_ = os.Rename(app, moved)
			_ = os.Symlink(away, app)
			_ = os.Remove(app)
			_ = os.Rename(moved, app)
		}
	}()
	for i := range 300 {
		dst := filepath.Join(t.TempDir(), "copy")
		out, err := newSums(filepath.Join(t.TempDir(), "sums"))
		must(t, err)
		c := &Copier{Skip: Skip{}, Out: out}
		_ = c.Copy(context.Background(), src, dst)
		must(t, out.close())
		must(t, filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil //nolint:nilerr // a copy that was given up
			}
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "root's") { // #nosec G304 G122 -- the same
				return errors.New("run " + p + " has what the link leads to")
			}
			return nil
		}))
		if t.Failed() {
			t.Fatal(i)
		}
	}
	stop.Store(true)
	<-done
}

// Rights go to the file that was there and never through a link.
func TestSetRightsFollowsNoLink(t *testing.T) {
	d := t.TempDir()
	tree(t, d, map[string]string{"secret": "x", "a": "y"})
	must(t, os.Chmod(filepath.Join(d, "secret"), 0o600))
	must(t, os.Symlink("secret", filepath.Join(d, "link")))
	m, err := lstat(filepath.Join(d, "a"))
	must(t, err)
	m.mode = unix.S_IFREG | 0o777
	if err := setRights(filepath.Join(d, "link"), m); err == nil {
		t.Error("a link in place of a file is taken")
	}
	if fi, _ := os.Stat(filepath.Join(d, "secret")); fi.Mode().Perm() != 0o600 {
		t.Error(fi.Mode())
	}
}
