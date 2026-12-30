package system

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
)

func TestHomes(t *testing.T) {
	dir := t.TempDir()
	homes := filepath.Join(dir, "home")
	for _, n := range []string{"me", "you", "left-over"} {
		_ = os.MkdirAll(filepath.Join(homes, n), 0o755) // #nosec G301 -- a test's own folder
	}
	passwd := filepath.Join(dir, "passwd")
	_ = os.WriteFile(passwd, []byte("root:x:0:0:root:/root:/bin/sh\nbin:x:2:2::/bin:\nme:x:1000:1000::"+homes+"/me:/bin/sh\nyou:x:1001:1001::"+homes+"/you/:\nfar:x:1002:1::/data/far:\nodd:x:1003:1::/:\nshort\nup:x:1004:1::"+homes+":\nnobody:x:65534:1::/nonexistent:\n"), 0o600)
	mine, others := Homes(passwd, homes, 1000)
	slices.Sort(others)
	want := []string{"/data/far", "/root", homes + "/left-over", homes + "/you"}
	slices.Sort(want)
	if mine != homes+"/me" || !slices.Equal(others, want) {
		t.Errorf("mine %q, others %q", mine, others)
	}
	if got := Hide("/root/x/y", mine, others); got != "/root/…" {
		t.Errorf("Hide = %q", got)
	}
	for p, want := range map[string]string{"/rooted/x": "/rooted/x", "/home/gone/a/b": "/home/gone/…", "/home/file": "/home/file", mine + "/a": mine + "/a"} {
		if got := Hide(p, mine, others); got != want {
			t.Errorf("Hide(%s) = %q", p, got)
		}
	}
}

func TestScanWritesASnapshot(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a/b"), 0o755); err != nil { // #nosec G301 -- a test's own folder
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a/b/f"), make([]byte, 2_000_000), 0o600); err != nil {
		t.Fatal(err)
	}
	ask := func(body string) error {
		_ = os.WriteFile(filepath.Join(dir, RequestFile), []byte(body), 0o600)
		return Scan(context.Background(), dir)
	}
	good, _ := json.Marshal(Request{Mount: root, Depth: 1, UID: 1})
	if err := ask(string(good)); err != nil {
		t.Fatal(err)
	}
	b, err := Read(dir, SnapshotFile, MaxSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	s, err := scan.Decode(bytes.NewReader(b))
	if err != nil || len(s.Nodes) != 2 || s.Nodes[1].Bytes < 2_000_000 {
		t.Errorf("%+v, %v", s, err)
	}
	for _, bad := range []string{``, `{"mount":"a","depth":1}`, `{"mount":"/a/","depth":1}`, `{"mount":"/","depth":7}`, `{"mount":"/","depth":0}`, `{"mount":"/","depth":1,"x":1}`} {
		if ask(bad) == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if _, err := Read(dir, SnapshotFile, 3); err == nil {
		t.Error("a file over the limit was read")
	}
}
