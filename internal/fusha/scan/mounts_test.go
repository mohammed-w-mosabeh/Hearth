package scan

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMounts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mountinfo")
	const info = `1 0 8:1 / / rw - ext4 /dev/a rw
2 1 0:5 / /proc rw - proc proc rw
short
3 1 8:1 /var/lib/hearth /var/lib/hearth rw - ext4 /dev/a rw
4 1 8:1 /srv/data /mnt/bind rw - ext4 /dev/a rw
5 1 8:2 / /home rw - ext4 /dev/b rw
6 5 8:2 /me/x\040y /home/me/x\040y rw - ext4 /dev/b rw
7 5 0:9 / /home/me/a\134b\9 rw - nfs4 far:/ rw
8 1 0:5 / /data rw - proc proc rw
9 8 8:1 /data /data ro - ext4 /dev/a rw
`
	if err := os.WriteFile(p, []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}
	for root, want := range map[string][]string{
		"/":        {"/proc", "/mnt/bind", "/home", "/home/me/x y", `/home/me/a\b\9`},
		"/home/me": {"/", "/proc", "/var/lib/hearth", "/mnt/bind", `/home/me/a\b\9`, "/data"},
	} {
		if got, err := Mounts(p, root); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v, want %q", root, got, err, want)
		}
	}
	if got, err := LocalMounts(p); err != nil || !slices.Equal(got, []string{"/", "/mnt/bind", "/home"}) {
		t.Errorf("local: %q, %v", got, err)
	}
	if _, err := Mounts(p+"x", "/"); err == nil {
		t.Error("no file, no error")
	}
}
