package trim

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestRanges(t *testing.T) {
	maps := `00400000-011ad000 r-xp 00000000 fe:00 123 /usr/bin/hearthd
011ad000-020d0000 r--p 00dad000 fe:00 123 /usr/bin/hearthd
020d0000-02139000 rw-p 01cd0000 fe:00 123 /usr/bin/hearthd
02139000-02150000 r--p 00000000 fe:00 124 /usr/bin/hearthd (deleted)
c000000000-c000400000 rw-p 00000000 00:00 0
7f0000000000-7f0000001000 r--p 00000000 fe:00 9 /usr/bin/other
zz-7f r--p 00000000 fe:00 123 /usr/bin/hearthd
5000-4000 r--p 00000000 fe:00 123 /usr/bin/hearthd
`
	want := [][2]uintptr{{0x400000, 0x11ad000}, {0x11ad000, 0x20d0000}, {0x2139000, 0x2150000}}
	if got := ranges(strings.NewReader(maps), "/usr/bin/hearthd"); !slices.Equal(got, want) {
		t.Fatalf("got %x", got)
	}
}

// The program runs on after its own pages were given back, and uses less.
func TestDrop(t *testing.T) {
	exe, err := os.Readlink("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe) // #nosec G304 -- this test's own program
	if err != nil {
		t.Fatal(err)
	}
	before := filePages()
	if before == 0 {
		t.Fatal("no figure from the kernel")
	}
	Drop(exe)
	if after := filePages(); after >= before {
		t.Errorf("%d kB before, %d kB after", before, after)
	}
	TestRanges(t)
	if len(b) == 0 {
		t.Error("empty")
	}
}
