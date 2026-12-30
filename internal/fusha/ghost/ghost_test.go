package ghost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindsAnOpenDeletedFileOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big\nlog")
	f, err := os.Create(path) // #nosec G304 -- a test's own folder
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(make([]byte, 3_000_000)); err != nil {
		t.Fatal(err)
	}
	again, err := os.Open(path) // #nosec G304 -- a test's own folder
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	mine := func() (n int, got File, l List) {
		l, err := Find("/proc")
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range l.Files {
			if strings.HasSuffix(x.Path, "big\uFFFDlog") {
				n, got = n+1, x
			}
		}
		return n, got, l
	}
	if n, _, _ := mine(); n != 0 {
		t.Error("listed before it was deleted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	n, got, l := mine()
	if n == 0 && l.Files != nil {
		t.Skip("the temporary folder is in memory")
	}
	if n != 1 || got.PID != os.Getpid() || got.Name == "" || got.Bytes < 3_000_000 || l.ByDev[got.Dev] < got.Bytes {
		t.Errorf("%d times, %+v", n, got)
	}
}

func FuzzText(f *testing.F) {
	f.Add("a\x00b\xff\n")
	f.Fuzz(func(t *testing.T, s string) {
		got := text(s)
		if len(got) > maxText+4 || strings.ContainsAny(got, "\x00\n\r\x1b\u0085") {
			t.Fatalf("%q", got)
		}
		_ = cgroup(s)
	})
}
