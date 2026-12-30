package pathid

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBorn(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	write := func() {
		t.Helper()
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	first := Born(p)
	if first == 0 {
		t.Skip("this file system keeps no creation time")
	}
	time.Sleep(20 * time.Millisecond) // the kernel's clock tick
	write()
	if Born(p) != first {
		t.Error("writing to a file changed when it was made")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	write()
	if Born(p) == first {
		t.Error("a new file has the old one's time")
	}
	if Born(p+"x") != 0 {
		t.Error("a missing file has a time")
	}
}
