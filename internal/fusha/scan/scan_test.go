package scan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const mb = 1_000_000

// tree makes files (path to size) below a new folder.
func tree(t testing.TB, files map[string]int) string {
	t.Helper()
	root := t.TempDir()
	for name, size := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { // #nosec G301 -- a test's own folder
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), size), 0o644); err != nil { // #nosec G306 -- a test's own folder
			t.Fatal(err)
		}
	}
	return root
}

// du adds up a tree the plain way, as du does.
func du(t testing.TB, root string) (n int64) {
	t.Helper()
	seen := map[uint64]bool{}
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // unreadable folders are left out by both
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		st := fi.Sys().(*syscall.Stat_t)
		if st.Nlink > 1 && !d.IsDir() {
			if seen[st.Ino] {
				return nil
			}
			seen[st.Ino] = true
		}
		n += st.Blocks * 512
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func run(t testing.TB, opt Options) *Snapshot {
	t.Helper()
	s, err := Run(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// find is the node at a path below the root.
func find(t testing.TB, s *Snapshot, rel string) (Node, int32) {
	t.Helper()
	for i := range s.Nodes {
		if s.Path(int32(i)) == filepath.Join(s.Root, rel) {
			return s.Nodes[i], int32(i)
		}
	}
	t.Fatalf("no node for %q", rel)
	return Node{}, 0
}

func has(s *Snapshot, rel string) bool {
	for i := range s.Nodes {
		if s.Path(int32(i)) == filepath.Join(s.Root, rel) {
			return true
		}
	}
	return false
}

var home = map[string]int{
	"code/shop/package.json":                      10,
	"code/shop/.git/objects/pack/a.pack":          2 * mb,
	"code/shop/src/index.ts":                      3000,
	"code/shop/node_modules/left/index.js":        2 * mb,
	"code/shop/node_modules/left/package.json":    10,
	"code/shop/.next/cache/x":                     3 * mb,
	"code/shop/packages/api/package.json":         10,
	"code/shop/packages/api/node_modules/b/b.js":  mb,
	"code/engine/Cargo.toml":                      10,
	"code/engine/target/debug/engine":             4 * mb,
	"code/engine/target/debug/vendored/setup.py":  10,
	"code/engine/target/debug/vendored/build/big": mb,
	"code/plain/target/keep.bin":                  2 * mb,
	"code/py/pyproject.toml":                      10,
	"code/py/venv/pyvenv.cfg":                     10,
	"code/py/venv/lib/x.so":                       2 * mb,
	"code/py2/pyproject.toml":                     10,
	"code/py2/venv/notes.bin":                     2 * mb,
	"package.json":                                10,
	"node_modules/stray.bin":                      2 * mb,
	".cache/tool/blob":                            2 * mb,
	".local/share/app/package.json":               10,
	".local/share/app/node_modules/x.js":          2 * mb,
	"Videos/trip.mkv":                             5 * mb,
	"Downloads/debian.iso":                        2 * mb,
	"notes/a.txt":                                 5,
}

func TestRun(t *testing.T) {
	root := tree(t, home)
	s := run(t, Options{Root: root, Home: root, Kinds: Kinds(root), Workers: 4, Watch: []string{filepath.Join(root, ".cache/tool")}})
	if want := du(t, root); s.Nodes[0].Bytes != want || s.Totals.Bytes != want {
		t.Errorf("root %d, totals %d, du says %d", s.Nodes[0].Bytes, s.Totals.Bytes, want)
	}
	if int(s.Totals.Files) != len(home) || int(s.Nodes[0].Files) != len(home) {
		t.Errorf("files: %d and %d, want %d", s.Totals.Files, s.Nodes[0].Files, len(home))
	}
	var byKind int64
	for _, v := range s.Kinds {
		byKind += v
	}
	if self := du(t, root) - byKind; self != s.Nodes[0].Bytes-byKind || self > 64<<10 {
		t.Errorf("the kinds add up to %d of %d", byKind, s.Nodes[0].Bytes)
	}
	for rel, want := range map[string]Kind{
		"code": Folder, "code/shop": Project, "code/shop/.git": Git, "code/shop/node_modules": Artifact, "code/shop/node_modules/left": Artifact,
		"code/shop/.next": Artifact, "code/shop/packages/api": Folder, "code/shop/packages/api/node_modules": Artifact,
		"code/engine": Project, "code/engine/target": Artifact, "code/plain/target": Folder, "code/py/venv": Artifact, "code/py2/venv": Folder,
		"node_modules": Folder, ".cache": Cache, ".cache/tool": Cache, ".local/share/app/node_modules": App,
		"Videos": Media, "Videos/trip.mkv": Media, "Downloads/debian.iso": Archive,
	} {
		if n, _ := find(t, s, rel); n.Kind != want {
			t.Errorf("%s is %v, want %v", rel, n.Kind, want)
		}
	}
	if has(s, "notes") {
		t.Error("a small folder has a node")
	}
	units := map[string]string{}
	for _, u := range s.Units {
		p := "-"
		if u.Project >= 0 {
			p = strings.Join(s.Projects[u.Project].Types, "+")
		}
		units[strings.TrimPrefix(s.Path(u.Node), root+"/")] = u.Rule + " " + p
		if n := s.Nodes[u.Node]; n.Bytes != u.Bytes || u.Shared != 0 {
			t.Errorf("unit %s: %d with %d shared, node says %d", s.Path(u.Node), u.Bytes, u.Shared, n.Bytes)
		}
	}
	want := map[string]string{
		"code/shop/node_modules": "node.node_modules node", "code/shop/.next": "node.next node", "code/shop/packages/api/node_modules": "node.node_modules node",
		"code/engine/target": "rust.target rust", "code/py/venv": "python.venv python", ".cache/tool": " -",
	}
	if !reflect.DeepEqual(units, want) {
		t.Errorf("units = %v\nwant    %v", units, want)
	}
	if len(s.Projects) != 4 {
		t.Errorf("projects = %+v", s.Projects)
	}
}

func TestHardLinksCountOnce(t *testing.T) {
	root := tree(t, map[string]int{"p/package.json": 1, "p/node_modules/a": 2 * mb, "p/node_modules/only": mb, "store/x": 1})
	link := func(from, to string) {
		if err := os.Link(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
			t.Fatal(err)
		}
	}
	link("p/node_modules/a", "store/a")
	link("p/node_modules/only", "p/node_modules/again")
	for range 20 { // whichever name comes first
		s := run(t, Options{Root: root, Workers: 4})
		if want := du(t, root); s.Nodes[0].Bytes != want {
			t.Fatalf("total %d, du says %d", s.Nodes[0].Bytes, want)
		}
		if len(s.Units) != 1 {
			t.Fatalf("units = %+v", s.Units)
		}
		u := s.Units[0]
		if u.Shared < 2*mb || u.Shared > 2*mb+8192 || u.Bytes < 3*mb || u.Bytes > 3*mb+20000 {
			t.Fatalf("unit has %d bytes, %d shared", u.Bytes, u.Shared)
		}
	}
}

func TestNewestLeavesBuildOutputOut(t *testing.T) {
	root := tree(t, map[string]int{"p/go.mod": 1, "p/Cargo.toml": 1, "p/src/main.rs": 1, "p/target/out": 2 * mb, "p/.git/index": 1})
	old := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, f := range []string{"p/go.mod", "p/Cargo.toml"} {
		_ = os.Chtimes(filepath.Join(root, f), old, old.Add(-time.Hour))
	}
	_ = os.Chtimes(filepath.Join(root, "p/src/main.rs"), old, old)
	if n, _ := find(t, run(t, Options{Root: root}), "p"); n.Newest != old.Unix() {
		t.Errorf("newest = %v, want %v", time.Unix(n.Newest, 0), old)
	}
}

func TestLoopsAndUnreadableFolders(t *testing.T) {
	root := tree(t, map[string]int{"a/f": mb, "locked/f": mb, "z/f": mb})
	if err := os.Symlink(root, filepath.Join(root, "a/loop")); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) // #nosec G302 -- a test's own folder
	s := run(t, Options{Root: root})
	if os.Getuid() != 0 && (s.Totals.Errors != 1 || s.Totals.Files != 3) {
		t.Errorf("totals = %+v", s.Totals)
	}
	find(t, s, "z/f")
}

func TestExcludedAndMounted(t *testing.T) {
	root := tree(t, map[string]int{"a/f": mb, "skip/f": mb, "net/f": mb})
	s := run(t, Options{Root: root, Exclude: []string{filepath.Join(root, "skip")}, Mounts: []string{filepath.Join(root, "net")}})
	if has(s, "skip") || s.Totals.Files != 1 {
		t.Errorf("%+v", s.Totals)
	}
	if n, _ := find(t, s, "net"); n.Kind != Mount || n.Bytes != 0 {
		t.Errorf("mount = %+v", n)
	}
}

func TestStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Run(ctx, Options{Root: t.TempDir()}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	f := filepath.Join(tree(t, map[string]int{"f": 1}), "f")
	link := filepath.Join(t.TempDir(), "link")
	_ = os.Symlink(filepath.Dir(f), link)
	for _, root := range []string{"", "rel", "/tmp/../tmp", f, link, "/nope"} {
		if _, err := Run(context.Background(), Options{Root: root}); err == nil {
			t.Errorf("%q was scanned", root)
		}
	}
}

func TestRules(t *testing.T) {
	types := map[string]bool{"git": true}
	for _, v := range markers {
		types[v] = true
	}
	for _, v := range markerExts {
		types[v] = true
	}
	types["unity"] = true
	if len(types) < 21 {
		t.Errorf("only %d project types", len(types))
	}
	for _, r := range Rules {
		if r.Type != "" && !types[r.Type] || r.Label != rebuild && r.Label != redownload {
			t.Errorf("%+v", r)
		}
	}
	if got := projectTypes([]string{"x.csproj", "Assets", "ProjectSettings", ".tf", "main.tf", "package.json", "composer.json"}); !reflect.DeepEqual(got, []string{"dotnet", "node", "php", "terraform", "unity"}) {
		t.Errorf("types = %v", got)
	}
	if projectTypes([]string{"Assets"}) != nil {
		t.Error("one of Unity's two folders is enough")
	}
	yes := func(string) bool { return true }
	no := func(string) bool { return false }
	if artifact([]string{"cmake"}, "build-debug", yes) == nil || artifact([]string{"cmake"}, "build", no) != nil || artifact(nil, "node_modules", yes) != nil || artifact(nil, "__pycache__", no) == nil {
		t.Error("artifact rules")
	}
}

func TestCodec(t *testing.T) {
	root := tree(t, home)
	s := run(t, Options{Root: root, Home: root, Kinds: Kinds(root)})
	for i := range s.Nodes {
		s.Nodes[i].keep = false
	}
	var b bytes.Buffer
	if err := Encode(&b, s); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, s) {
		t.Errorf("got  %+v\nwant %+v", got, s)
	}
	for cut := range b.Len() {
		if _, err := Decode(bytes.NewReader(b.Bytes()[:cut])); err == nil {
			t.Fatalf("read with %d of %d bytes", cut, b.Len())
		}
	}
	bad := *s
	bad.Nodes = append([]Node{}, s.Nodes...)
	for _, name := range []string{"", ".", "..", "a/b", "a\x00", strings.Repeat("x", 256)} {
		bad.Nodes[1].Name = name
		b.Reset()
		_ = Encode(&b, &bad)
		if _, err := Decode(&b); err == nil {
			t.Errorf("a node named %q was read", name)
		}
	}
}

func FuzzDecode(f *testing.F) {
	s := &Snapshot{Root: "/home/a", Dev: 7, Nodes: []Node{{Name: "/home/a", Parent: -1}, {Name: "b", Bytes: 5}, {Name: "c", Parent: 1, Kind: Artifact}},
		Projects: []ProjectAt{{Node: 1, Types: []string{"node"}, Git: true}}, Units: []Unit{{Node: 2, Rule: "node.next", Bytes: 5, Shared: 2}}}
	var b bytes.Buffer
	if err := Encode(&b, s); err != nil {
		f.Fatal(err)
	}
	f.Add(unpacked(f, b.Bytes()))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, body []byte) {
		// The fuzzer cannot make gzip checksums, so it writes what is inside.
		s, err := Decode(bytes.NewReader(packed(body)))
		if err != nil {
			return
		}
		for i := range s.Nodes {
			if p := s.Path(int32(i)); p != s.Root && s.Root != "/" && !strings.HasPrefix(p, s.Root+"/") {
				t.Fatalf("%q is outside %q", p, s.Root)
			}
		}
		for _, u := range s.Units {
			_ = s.Nodes[u.Node]
			if u.Project >= 0 {
				_ = s.Nodes[s.Projects[u.Project].Node]
			}
		}
	})
}

func BenchmarkRun(b *testing.B) {
	files := map[string]int{}
	for i := range 20000 {
		files[fmt.Sprintf("d%d/e%d/f%d", i%50, i%400, i)] = 1
	}
	root := tree(b, files)
	for b.Loop() {
		run(b, Options{Root: root})
	}
}

func TestCollapseAndDepth(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"home/other/secret/plan.bin", "home/me/a/b/c/deep.bin", "var/log/big.log"} {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { // #nosec G301 -- a test's own folder
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, 2*MinNode), 0o644); err != nil { // #nosec G306 -- a test's own folder
			t.Fatal(err)
		}
	}
	whole, err := Run(context.Background(), Options{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	s, err := Run(context.Background(), Options{Root: root, Depth: 4, Collapse: []string{filepath.Join(root, "home/other")}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := range s.Nodes {
		got = append(got, strings.TrimPrefix(s.Path(int32(i)), root))
	}
	slices.Sort(got)
	want := []string{"", "/home", "/home/me", "/home/me/a", "/home/me/a/b", "/home/other", "/var", "/var/log"}
	if !slices.Equal(got, want) {
		t.Errorf("nodes %q", got)
	}
	if s.Totals != whole.Totals || s.Nodes[0].Bytes != whole.Nodes[0].Bytes || s.Nodes[0].Files != 3 {
		t.Errorf("totals %+v and %+v, root %+v", s.Totals, whole.Totals, s.Nodes[0])
	}
}

func FuzzMarkers(f *testing.F) {
	f.Add("package.json\nAssets\nProjectSettings", "node_modules")
	f.Add("a.csproj\n.tf\n.", "build-x")
	f.Fuzz(func(t *testing.T, names, dir string) {
		types := projectTypes(strings.Split(names, "\n"))
		if !slices.IsSorted(types) || len(types) != len(slices.Compact(slices.Clone(types))) {
			t.Fatalf("types = %q", types)
		}
		if r := artifact(types, dir, func(string) bool { return true }); r != nil {
			if _, ok := FindRule(r.ID); !ok || r.Type != "" && !slices.Contains(types, r.Type) {
				t.Fatalf("%q in %q: %+v", dir, types, r)
			}
		}
		if artifact(nil, dir, func(string) bool { return false }) != nil && !strings.Contains(dir, "cache") {
			t.Fatalf("%q is taken for build output anywhere", dir)
		}
	})
}
