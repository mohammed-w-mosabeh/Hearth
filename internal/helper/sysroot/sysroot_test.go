package sysroot

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func tree(t *testing.T) (*Root, string) {
	t.Helper()
	top := t.TempDir()
	dir := filepath.Join(top, "root")
	for name, body := range map[string]string{
		"sys/devices/pci/backlight/intel/type":  "raw\n",
		"sys/devices/pci/backlight/acpi0/type":  "firmware\n",
		"sys/devices/pci/backlight/acpi0/other": "a\x1b[31mb\u202ec\n",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(top, "outside"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sys/class"), 0o750); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{
		"sys/class/backlight": "../devices/pci/backlight", // as sysfs links
		"sys/class/escape":    "../../../outside",
		"sys/class/absolute":  "/etc",
	} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r, dir
}

func TestReadsFollowLinksInsideTheRootOnly(t *testing.T) {
	r, _ := tree(t)
	if got := r.Text("sys/class/backlight/intel/type"); got != "raw" {
		t.Fatalf("Text = %q", got)
	}
	for _, p := range []string{"sys/class/escape", "sys/class/absolute/passwd", "../outside", "/etc/passwd"} {
		if b, err := r.Read(p, 100); err == nil {
			t.Errorf("Read(%q) left the root: %q", p, b)
		}
		if r.Exists(p) {
			t.Errorf("Exists(%q)", p)
		}
	}
}

func TestGlob(t *testing.T) {
	r, _ := tree(t)
	got := r.Glob("sys/class/backlight/*/type")
	want := []string{"sys/class/backlight/acpi0/type", "sys/class/backlight/intel/type"}
	if !slices.Equal(got, want) {
		t.Fatalf("Glob = %v", got)
	}
	if got := r.Glob("sys/class/none/*/type"); len(got) != 0 {
		t.Fatalf("Glob of nothing = %v", got)
	}
}

func TestCleanAndBounds(t *testing.T) {
	r, _ := tree(t)
	if got := r.Text("sys/class/backlight/acpi0/other"); got != "a[31mbc" {
		t.Fatalf("controls kept: %q", got)
	}
	if got := Clean(strings.Repeat("é", 200), 201); len(got) != 200 || !strings.HasSuffix(got, "é") {
		t.Fatalf("cut inside a rune: %d bytes", len(got))
	}
	if b, err := r.Read("sys/class/backlight/intel/type", 2); err != nil || string(b) != "ra" {
		t.Fatalf("Read limit: %q %v", b, err)
	}
	n := 0
	if err := r.Lines("sys/class/backlight/intel/type", 100, func(string) bool { n++; return true }); err != nil || n != 1 {
		t.Fatalf("Lines: %d %v", n, err)
	}
}
