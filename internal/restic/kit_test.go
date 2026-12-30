package restic

import (
	"strings"
	"testing"
	"time"
)

func TestQuote(t *testing.T) {
	if got := quote("/mnt/it's mine"); got != `'/mnt/it'\''s mine'` {
		t.Error(got)
	}
}

// Root's kit restores as root, and with the keys that were read.
func TestRootKit(t *testing.T) {
	for _, target := range []Target{{Kind: Disk, UUID: "AB12-CD34", Path: "hearth-system-backup"}, {Kind: S3, URL: "https://s3.example.org", Bucket: "box"}, {Kind: Rest, URL: "http://nas:8000"}} {
		k, err := KitFor{File: "x", Name: "n", Target: target, Host: "box", Password: "abcd-efgh", Now: time.Now(), Holds: []string{"held"}, After: []string{"later"}, Root: true}.Kit()
		if err != nil {
			t.Fatal(err)
		}
		last := k.Commands[len(k.Commands)-1]
		if !strings.HasPrefix(last, "sudo ") || !strings.HasSuffix(last, "--target /home/restored") || strings.HasPrefix(last, "sudo -E") != (target.Kind != Disk) {
			t.Error(last)
		}
		for _, want := range []string{"held", "later", "abcd-efgh"} {
			if !strings.Contains(k.Text, want) {
				t.Errorf("no %q in %s", want, k.Text)
			}
		}
	}
}
