package filebackup

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// stored1 sets a backup up and runs it once.
func stored1(t *testing.T) (r *rig, id, repo string) {
	t.Helper()
	hasRestic(t)
	r = newRig(t)
	p := okPlan(r.home)
	repo = filepath.Join(t.TempDir(), "repo")
	p.Target.Path, p.Same = repo, true
	_, v := r.post(t, "", Wish{Plan: p})
	id = v["id"].(string)
	r.post(t, "/plans/"+id+"/init", nil)
	if a := r.wait(t, id, DoInit); a.Code != "" {
		t.Fatalf("%+v", a)
	}
	_, kit := r.post(t, "/plans/"+id+"/kit", nil)
	r.post(t, "/plans/"+id+"/kit/saved", map[string]string{"tail": restic.Tail(kit["password"].(string)), "where": "paper"})
	r.do(t, id, DoRun)
	return r, id, repo
}

func (r *rig) get(t *testing.T, id string) *Backup {
	t.Helper()
	b, err := r.one(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (r *rig) do(t *testing.T, id, do string, more ...func(*Request)) *Answer {
	t.Helper()
	if err := r.begin(t.Context(), r.get(t, id), do, more...); err != nil {
		t.Fatal(err)
	}
	return r.wait(t, id, do)
}

// proveAll runs all tests and returns them by kind.
func (r *rig) proveAll(t *testing.T, id string, of int) map[string]Test {
	t.Helper()
	out := map[string]Test{}
	due := r.get(t, id).tests(time.Now(), true)
	for i := range due {
		if due[i].Kind == proof.Data {
			due[i].Slice, due[i].Of = 1, of
		}
	}
	for _, x := range r.do(t, id, DoTest, func(q *Request) { q.Tests = due }).Tests {
		out[x.Kind] = x
	}
	if len(out) != 3 {
		t.Fatalf("%+v", out)
	}
	return out
}

// noise does not compress.
func noise(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.NewChaCha8([32]byte{1}).Read(b)
	return b
}

func largest(t *testing.T, repo string) string {
	t.Helper()
	packs, _ := filepath.Glob(filepath.Join(repo, "data/*/*"))
	size := func(p string) int64 { fi, _ := os.Stat(p); return fi.Size() }
	slices.SortFunc(packs, func(a, b string) int { return int(size(b) - size(a)) })
	if len(packs) == 0 || os.Chmod(packs[0], 0o600) != nil {
		t.Fatal("no pack")
	}
	return packs[0]
}

func TestProof(t *testing.T) {
	r, id, repo := stored1(t)
	// So that there is a large pack with nothing but contents of files.
	write(t, filepath.Join(r.home, "Documents/large"), string(noise(6<<20)))
	r.do(t, id, DoRun)
	if v := r.get(t, id); v.Proven != 0 {
		t.Error("nothing was restored yet")
	}
	got := r.proveAll(t, id, 1)
	for k, x := range got {
		if x.Result != OK || x.BadN != 0 {
			t.Errorf("%s: %+v", k, x)
		}
	}
	if got[proof.Restore].Files < 5 {
		t.Errorf("%+v", got[proof.Restore])
	}
	var s proof.Sample
	if err := proof.ReadJSON(sampleFile(r.cfg.Dir, id), &s); err != nil || s.Files[0].Why != proof.WhyCanary || s.Snapshot == "" {
		t.Errorf("%+v %v", s, err)
	}
	b := r.get(t, id)
	if b.Proven == 0 || len(b.troubles(time.Now(), nil)) != 0 || len(r.told) != 0 {
		t.Errorf("%+v %v %q", b.Proven, b.troubles(time.Now(), nil), r.told)
	}
	if left, _ := filepath.Glob(filepath.Join(r.cfg.Dir, "tmp", "*")); len(left) > 1 {
		t.Errorf("restored files stay: %q", left)
	}

	// The three kinds of damage, each found by the right test.
	alert := func(kind, code string) {
		t.Helper()
		b := r.get(t, id)
		x := b.Tests.Broken()
		if x == nil || b.Tests.Latest(kind, false).Code != code || b.Tests.Latest(kind, false).Result != Failed {
			t.Errorf("%s: %+v", kind, x)
		}
		if tr := b.troubles(time.Now(), nil); len(tr) == 0 || tr[0].Kind != "broken" || tr[0].Severity != "crit" || tr[0].Test == nil {
			t.Errorf("%s: %+v", kind, tr)
		}
		if len(r.told) == 0 || !strings.Contains(r.told[len(r.told)-1], "did not pass") {
			t.Errorf("%s: nobody was told: %q", kind, r.told)
		}
		r.told = nil
	}
	pack := largest(t, repo)
	whole, err := os.ReadFile(pack) // #nosec G304 -- a file of this test
	if err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(whole)
	flipped[len(flipped)/3] ^= 1
	if err := os.WriteFile(pack, flipped, 0o600); err != nil { // #nosec G703 -- a file of this test
		t.Fatal(err)
	}
	got = r.proveAll(t, id, 1)
	if got[proof.Structure].Result != OK || got[proof.Data].Result != Failed || got[proof.Data].BadN == 0 || got[proof.Data].Bad[0].Run == 0 || len(got[proof.Data].Broken) != 1 {
		t.Errorf("a flipped byte: %+v", got)
	}
	alert(proof.Data, "damaged")
	if err := os.WriteFile(pack, whole, 0o600); err != nil { // #nosec G703 -- a file of this test
		t.Fatal(err)
	}
	if got = r.proveAll(t, id, 1); got[proof.Data].Result != OK || r.get(t, id).Tests.Broken() != nil {
		t.Errorf("whole again: %+v", got)
	}
	r.told = nil
	if err := os.Rename(pack, pack+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(pack+".away", filepath.Join(t.TempDir(), "x")); err != nil {
		t.Fatal(err)
	}
	got = r.proveAll(t, id, 1)
	if got[proof.Structure].Result != Failed || got[proof.Structure].BadN == 0 {
		t.Errorf("a missing pack: %+v", got[proof.Structure])
	}
	alert(proof.Structure, "damaged")

	// The repair stores it again from this machine.
	b = r.get(t, id)
	a := r.do(t, id, DoRun, func(q *Request) { q.Mend, q.Packs = true, b.Tests.Packs() })
	if a.Code != "" || !a.Run.Mended || a.Run.Result != OK {
		t.Fatalf("%+v %+v", a, a.Run)
	}
	if due := r.get(t, id).tests(time.Now(), false); !slices.ContainsFunc(due, func(x Test) bool { return x.Kind == proof.Structure }) {
		t.Errorf("after a repair the test is due: %+v", due)
	}
	for k, x := range r.proveAll(t, id, 1) {
		if x.Result != OK {
			t.Errorf("after the repair, %s: %+v", k, x)
		}
	}
	if len(r.get(t, id).troubles(time.Now(), nil)) != 0 {
		t.Error("it is still in trouble")
	}

	// Without a single list of folders left, too.
	packs, _ := filepath.Glob(filepath.Join(repo, "data/*/*"))
	for i, p := range packs {
		b, err := os.ReadFile(p) // #nosec G304 -- a file of this test
		if err != nil || len(b) > 1<<20 {
			continue
		}
		b[len(b)/3] ^= 1
		if err = os.Chmod(p, 0o600); i%2 == 0 { // some gone, some flipped
			err = os.Remove(p)
		} else if err == nil {
			err = os.WriteFile(p, b, 0o600) // #nosec G703 -- a file of this test
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	r.proveAll(t, id, 1)
	// A test knows of one only: the repair finds the others itself.
	if a = r.do(t, id, DoRun, func(q *Request) { q.Mend, q.Packs = true, r.get(t, id).Tests.Packs()[:1] }); a.Code != "" || !a.Run.Mended || a.Run.Result != OK {
		t.Fatalf("%+v %+v", a, a.Run)
	}
	for k, x := range r.proveAll(t, id, 1) {
		if x.Result != OK {
			t.Errorf("after the second repair, %s: %+v", k, x)
		}
	}

	// A wrong password, as after someone changed it elsewhere.
	r.told = nil
	e, _, _ := r.cfg.Keys.Get(id)
	right := e.Password
	e.Password = "wrong horse"
	if err := r.cfg.Keys.Put(id, &e); err != nil {
		t.Fatal(err)
	}
	for k, x := range r.proveAll(t, id, 1) {
		if x.Result != Failed || x.Code != "password" {
			t.Errorf("a wrong password, %s: %+v", k, x)
		}
	}
	alert(proof.Structure, "password")
	e.Password = right
	if err := r.cfg.Keys.Put(id, &e); err != nil {
		t.Fatal(err)
	}

	// The target is gone, as when its disk is not there: nothing is proven,
	// and nothing is called broken.
	r.proveAll(t, id, 1)
	was := r.get(t, id).Proven
	r.told = nil
	if err := os.Rename(filepath.Dir(repo), filepath.Dir(repo)+".away"); err != nil {
		t.Fatal(err)
	}
	for k, x := range r.proveAll(t, id, 1) {
		if x.Result != proof.NotRun {
			t.Errorf("no disk, %s: %+v", k, x)
		}
	}
	b = r.get(t, id)
	if b.Proven != was || b.Tests.Broken() != nil || len(r.told) != 0 {
		t.Errorf("%d %d %+v %q", b.Proven, was, b.Tests.Broken(), r.told)
	}
	if err := os.Rename(filepath.Dir(repo)+".away", filepath.Dir(repo)); err != nil {
		t.Fatal(err)
	}
}

func TestSampleAlarm(t *testing.T) {
	r, id, _ := stored1(t)
	var s proof.Sample
	if err := proof.ReadJSON(sampleFile(r.cfg.Dir, id), &s); err != nil {
		t.Fatal(err)
	}
	s.Files[1].Sum, s.Files[2].Mode = strings.Repeat("0", 64), 0o755
	s.Files = append(s.Files, proof.SampleFile{Path: filepath.Join(r.home, "never/was"), Size: 1})
	if err := proof.WriteJSON(sampleFile(r.cfg.Dir, id), s); err != nil {
		t.Fatal(err)
	}
	x := r.proveAll(t, id, 1)[proof.Restore]
	what := map[string]string{}
	for _, b := range x.Bad {
		what[b.Path] = b.What
	}
	if x.Result != Failed || x.Code != proof.CodeFiles || x.BadN != 3 || what[s.Files[1].Path] != proof.BadDiffers || what[s.Files[2].Path] != proof.BadMode || what[filepath.Join(r.home, "never/was")] != proof.BadMissing {
		t.Errorf("%+v", x)
	}
}

func TestBrowse(t *testing.T) {
	r, id, _ := stored1(t)
	doc := filepath.Join(r.home, "Documents/a.txt")
	write(t, doc, "the second version")
	write(t, filepath.Join(r.home, "Documents/pic.png"), "\x89PNG\r\n\x1a\n....")
	r.do(t, id, DoRun)
	ask := func(do string, a Ask) *Answer {
		t.Helper()
		if code, v := r.post(t, "/plans/"+id+"/"+do, a); code != 200 {
			t.Fatal(do, code, v)
		}
		return r.wait(t, id, do)
	}
	runs := ask(DoRuns, Ask{}).Runs
	if len(runs) != 2 || runs[0].Time < runs[1].Time || runs[0].Host != "host" || runs[0].Files == 0 {
		t.Fatalf("%+v", runs)
	}
	now, then := runs[0].Snapshot, runs[1].Snapshot
	l := ask(DoList, Ask{Snapshot: then, Path: filepath.Join(r.home, "Documents")}).Found
	if len(l.Nodes) != 2 || l.Nodes[0].Name != "a.txt" {
		t.Errorf("%+v", l)
	}
	if a := ask(DoList, Ask{Snapshot: then, Path: "/none"}); a.Code != codeNotThere {
		t.Errorf("%+v", a)
	}
	l = ask(DoFind, Ask{Query: "A.T"}).Found
	// The planted file has a random name, which may end the same way.
	l.Nodes = slices.DeleteFunc(l.Nodes, func(n restic.Node) bool { return strings.Contains(n.Path, "/canary/") })
	if len(l.Nodes) != 2 {
		t.Errorf("%+v", l)
	}
	if l := ask(DoFind, Ask{Query: "[name] *"}).Found; len(l.Nodes) != 1 {
		t.Errorf("%+v", l)
	}
	v := ask(DoFind, Ask{Path: doc}).Found.Nodes
	if len(v) != 2 || v[0].Snapshot != now || v[1].Snapshot != then || v[0].Size != 18 {
		t.Errorf("versions: %+v", v)
	}
	if p := ask(DoPeek, Ask{Snapshot: now, Path: doc}).Peek; p.Kind != "text" || p.Text != "the second version" || p.More {
		t.Errorf("%+v", p)
	}
	if p := ask(DoPeek, Ask{Snapshot: now, Path: filepath.Join(r.home, "Documents/pic.png")}).Peek; p.Kind != "picture" || !strings.HasPrefix(p.URL, "data:image/png;base64,") {
		t.Errorf("%+v", p)
	}

	// Into a new folder.
	reg := actions.NewRegistry(r.cfg.DB)
	r.RegisterActions(reg)
	act := func(name string, body map[string]any) (int, map[string]any) {
		t.Helper()
		j, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(j))
		req.SetPathValue("kind", "backup")
		req.SetPathValue("action", name)
		reg.Handle(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	sized := func(a Ask) (*Size, string) {
		t.Helper()
		got := ask(DoSize, a)
		j, _ := r.ended(id, DoSize)
		if got.Size == nil {
			t.Fatalf("%+v", got)
		}
		return got.Size, j.Sized
	}
	size, key := sized(Ask{Snapshot: then, Paths: []string{doc, filepath.Join(r.home, "Documents/odd [name] * $HOME.txt"), filepath.Join(r.home, "site")}, Time: runs[1].Time})
	if size.Files != 5 || // the folder counts
		len(size.There) != 0 || size.Free <= 0 {
		t.Errorf("%+v", size)
	}
	if code, v := act("restore", map[string]any{"target": id, "params": map[string]string{"ask": "b000000000000"}}); code == 200 {
		t.Error("an ask that nobody made", v)
	}
	if code, v := act("restore", map[string]any{"target": id, "params": map[string]string{"ask": key}}); code != 200 {
		t.Fatal(code, v)
	}
	a := r.wait(t, id, DoRestore)
	if a.Code != "" || len(a.Restored.Done) != 3 || filepath.Dir(a.Restored.Dir) != r.home {
		t.Fatalf("%+v %+v", a, a.Restored)
	}
	if b, _ := os.ReadFile(filepath.Join(a.Restored.Dir, "a.txt")); len(b) != mib { // #nosec G304 -- a file of this test
		t.Errorf("%d bytes", len(b))
	}
	if !exists(filepath.Join(a.Restored.Dir, "site/index.js")) || !exists(filepath.Join(a.Restored.Dir, "odd [name] * $HOME.txt")) || exists(filepath.Join(a.Restored.Dir, ".hearth-restore")) {
		t.Error("the new folder is not as it should be")
	}

	// In place: only with the word, and what was there is in the trash.
	size, key = sized(Ask{Snapshot: then, Paths: []string{doc, filepath.Join(r.home, "site")}, Place: true})
	if !slices.Equal(size.There, []string{doc, filepath.Join(r.home, "site")}) {
		t.Errorf("%+v", size)
	}
	if err := os.RemoveAll(filepath.Join(r.home, "site")); err != nil { // it went meanwhile
		t.Fatal(err)
	}
	if code, _ := act("restore", map[string]any{"target": id, "params": map[string]string{"ask": key}}); code == 200 {
		t.Error("restore must not replace")
	}
	_, v2 := act("replace", map[string]any{"target": id, "params": map[string]string{"ask": key}, "preview": true})
	if v2["token"] == nil {
		t.Fatalf("%v", v2)
	}
	if code, _ := act("replace", map[string]any{"target": id, "params": map[string]string{"ask": key}, "token": v2["token"]}); code == 200 {
		t.Error("without the word")
	}
	_, v2 = act("replace", map[string]any{"target": id, "params": map[string]string{"ask": key}, "preview": true})
	if code, v := act("replace", map[string]any{"target": id, "params": map[string]string{"ask": key}, "token": v2["token"], "confirm": "RESTORE"}); code != 200 {
		t.Fatal(code, v)
	}
	a = r.wait(t, id, DoRestore)
	if a.Code != "" || len(a.Restored.Done) != 2 || !slices.Equal(a.Restored.Trashed, []string{doc}) {
		t.Fatalf("%+v %+v", a, a.Restored)
	}
	if b, _ := os.ReadFile(doc); len(b) != mib { // #nosec G304 -- a file of this test
		t.Errorf("%d bytes", len(b))
	}
	if b, _ := os.ReadFile(filepath.Join(r.cfg.Trash, "files/a.txt")); string(b) != "the second version" { // #nosec G304 -- a file of this test
		t.Errorf("in the trash: %q", b)
	}
	if left, _ := filepath.Glob(filepath.Join(r.home, "*/.hearth-restore*")); len(left) != 0 {
		t.Errorf("%q", left)
	}

	// All of it, with the time it took.
	if code, v := act("rehearse", map[string]any{"target": id, "params": map[string]string{"to": r.home}}); code != 200 {
		t.Fatal(code, v)
	}
	x := r.wait(t, id, DoTest).Tests[0]
	if x.Kind != proof.Rehearsal || x.Result != OK || x.Files < 8 || x.Dir != "" || x.Ended < x.Started {
		t.Errorf("%+v", x)
	}
	if left, _ := filepath.Glob(filepath.Join(r.home, "Hearth rehearsal*")); len(left) != 0 {
		t.Errorf("%q", left)
	}
}

func TestMayReplace(t *testing.T) {
	w := &worker{req: Request{Home: "/home/a", Plan: Plan{Folders: []string{"/home/a", "/data/x"}}, Own: []string{"/home/a/.local/share/hearth/backups"}, Never: []string{"/home/a/.config/hearth"}, Trash: "/home/a/.local/share/Trash"}}
	for p, ok := range map[string]bool{
		"/home/a/Documents": true, "/data/x/y": true, "/home/a": false, "/home": false, "/etc/passwd": false, "/data/x": false, "/home/ab/c": false,
		"/home/a/.config": false, "/home/a/.config/hearth/keys": false, "/home/a/.config/other": true, "/home/a/.local": false, "/home/a/.local/share/Trash/files/x": false,
	} {
		if (w.mayReplace(p) == nil) != ok {
			t.Errorf("%s: want %v", p, ok)
		}
	}
}

func TestAskCheck(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, c := range []struct {
		do string
		a  Ask
		ok bool
	}{
		{DoRuns, Ask{}, true},
		{DoList, Ask{Snapshot: id, Path: "/"}, true},
		{DoList, Ask{Snapshot: "latest", Path: "/"}, false},
		{DoList, Ask{Snapshot: id, Path: "x"}, false},
		{DoList, Ask{Snapshot: id, Path: "/a/../b"}, false},
		{DoList, Ask{Snapshot: id}, false},
		{DoFind, Ask{Query: "a"}, false},
		{DoFind, Ask{Query: "--x"}, true},
		{DoFind, Ask{Query: "a\nb"}, false},
		{DoPeek, Ask{Snapshot: id, Path: "/a\nb"}, true},
		{DoPeek, Ask{Snapshot: id, Path: "/a\x00b"}, false},
		{DoSize, Ask{Snapshot: id, Paths: []string{"/a", "/b"}, To: "/home/a"}, true},
		{DoSize, Ask{Snapshot: id, Paths: []string{"/a", "/a/b"}, To: "/home/a"}, false},
		{DoSize, Ask{Snapshot: id, Paths: []string{"/"}, To: "/home/a"}, false},
		{DoSize, Ask{Snapshot: id, Paths: []string{"/a"}}, false},
		{DoSize, Ask{Snapshot: id, Paths: []string{"/a"}, To: "/x", Place: true}, false},
		{DoRestore, Ask{Snapshot: id, Paths: []string{"/a"}, To: "/x", Dir: "/y/z"}, false},
		{DoRestore, Ask{Snapshot: id, Paths: make([]string, 201), Place: true}, false},
	} {
		if (c.a.check(c.do) == nil) != c.ok {
			t.Errorf("%s %+v: want %v", c.do, c.a, c.ok)
		}
	}
}

func TestPeek(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	for in, want := range map[string]string{"héllo": "text", "": "text", "a\x00b": "other", "\xff\xfe": "other", svg: "text", "GIF89a....": "picture", "%PDF-1.4": "text"} {
		if p := peek([]byte(in), false); p.Kind != want {
			t.Errorf("%q: %+v", in, p)
		}
	}
	if p := peek([]byte("GIF89a...."), true); p.Kind != "other" || !p.More {
		t.Errorf("half a picture: %+v", p)
	}
	if p := peek([]byte(strings.Repeat("x", maxText-1)+"é"), false); p.Kind != "text" || !p.More || len(p.Text) != maxText-1 {
		t.Errorf("%s %v %d", p.Kind, p.More, len(p.Text))
	}
}

func TestBroken(t *testing.T) {
	dir := t.TempDir()
	at := func(n string) string { return filepath.Join(dir, n) }
	db, err := sql.Open("sqlite", at("a.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`CREATE TABLE t (a TEXT)`, `CREATE INDEX i ON t (a)`, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 3000) INSERT INTO t SELECT 'row ' || i FROM n`} {
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	f, _ := zw.CreateHeader(&zip.FileHeader{Name: "x", Method: zip.Store})
	_, _ = f.Write(bytes.Repeat([]byte("hello "), 100))
	_ = zw.Close()
	write(t, at("a.zip"), z.String())
	var g bytes.Buffer
	gw := gzip.NewWriter(&g)
	_, _ = gw.Write(bytes.Repeat([]byte("hello "), 1000))
	_ = gw.Close()
	write(t, at("a.gz"), g.String())
	write(t, at("a.txt"), "PK but no archive")
	for _, n := range []string{"a.db", "a.zip", "a.gz", "a.txt", "none"} {
		if broken(t.Context(), at(n)) {
			t.Errorf("%s is whole", n)
		}
	}
	for n, off := range map[string]int{"a.db": 6*4096 + 2000, "a.zip": 60, "a.gz": g.Len() - 6} {
		b, err := os.ReadFile(at(n))
		if err != nil {
			t.Fatal(err)
		}
		for i := range min(40, len(b)-off) {
			b[off+i] ^= 0xff
			if n == "a.gz" {
				break
			}
		}
		write(t, at("bad-"+n), string(b))
		if !broken(t.Context(), at("bad-"+n)) {
			t.Errorf("%s is broken", n)
		}
	}
}

func TestChoose(t *testing.T) {
	h := home(t)
	write(t, filepath.Join(h, "left/out"), "x")
	write(t, filepath.Join(h, "ctrl\nname"), "x")
	if err := os.Symlink("/etc/hostname", filepath.Join(h, "link")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * proof.Settle)
	before := time.Now()
	write(t, filepath.Join(h, "Documents/since"), "x")
	got, err := proof.Choose(t.Context(), []string{h}, []string{filepath.Join(h, "left")}, before, true, filepath.Join(h, "site/index.js"))
	if err != nil || len(got) < 8 || got[0].Why != proof.WhyCanary {
		t.Fatalf("%v %v", got, err)
	}
	for i, f := range got {
		if strings.Contains(f.Path, "since") || strings.Contains(f.Path, "left") || strings.Contains(f.Path, "link") || strings.Contains(f.Path, "ctrl") {
			t.Errorf("%s", f.Path)
		}
		if slices.ContainsFunc(got[:i], func(g proof.SampleFile) bool { return g.Path == f.Path }) {
			t.Errorf("%s twice", f.Path)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := proof.Choose(ctx, []string{h}, nil, before, true, ""); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestDueTests(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	const day = 24 * time.Hour
	b := func(tests ...Test) *Backup {
		p := okPlan("/home/a")
		return &Backup{Plan: p, ReadyAt: 1, KitAt: 1, LastOK: at(time.Hour), Tests: tests}
	}
	kinds := func(l []Test) (out []string) {
		for _, x := range l {
			out = append(out, x.Kind)
		}
		return out
	}
	is := func(name string, got []Test, want ...string) {
		t.Helper()
		if !slices.Equal(kinds(got), want) {
			t.Errorf("%s: %v, want %v", name, kinds(got), want)
		}
	}
	is("after the first run", b().tests(now, false), proof.Structure, proof.Restore, proof.Data)
	fresh := b()
	fresh.LastOK = 0
	is("before it", fresh.tests(now, true))
	ok := func(k string, ago time.Duration, slice int) Test {
		return Test{Kind: k, Started: at(ago), Ended: at(ago), Result: OK, Slice: slice, Of: 56}
	}
	is("a day later", b(ok(proof.Data, day, 4), ok(proof.Structure, day, 0), ok(proof.Restore, day, 0)).tests(now, false), proof.Data)
	is("on the same day", b(ok(proof.Data, time.Hour, 4), ok(proof.Structure, time.Hour, 0), ok(proof.Restore, time.Hour, 0)).tests(now, false))
	is("a week later", b(ok(proof.Data, time.Hour, 4), ok(proof.Structure, 7*day, 0), ok(proof.Restore, 7*day, 0)).tests(now, false), proof.Structure, proof.Restore)
	if x := b(ok(proof.Data, day, 56)).tests(now, false); x[2].Slice != 1 || x[2].Of != 56 {
		t.Errorf("a new round: %+v", x)
	}
	if x := b(Test{Kind: proof.Data, Started: at(day), Result: Failed, Slice: 9, Of: 56}, ok(proof.Data, 2*day, 8)).tests(now, false); x[2].Slice != 9 {
		t.Errorf("the failed slice again: %+v", x)
	}
	if x := b(Test{Kind: proof.Data, Started: at(day), Ended: at(day), Result: proof.NotRun, Slice: 9, Of: 56}, ok(proof.Data, 2*day, 8)); x.tests(now, false)[2].Slice != 9 || x.Round.Done != 0 || x.Tests.Round(56).Done != 8 {
		t.Errorf("%+v", x.Tests.Round(56))
	}
	not := Test{Kind: proof.Restore, Started: at(time.Hour), Ended: at(time.Hour), Result: proof.NotRun}
	is("not at once after one that did not run", b(ok(proof.Data, time.Hour, 1), ok(proof.Structure, day, 0), not).tests(now, false))
	bad := Test{Kind: proof.Restore, Started: at(2 * time.Hour), Ended: at(2 * time.Hour), Result: Failed, Run: at(3 * time.Hour)}
	is("a new run after a failure", b(ok(proof.Data, time.Hour, 1), ok(proof.Structure, day, 0), bad).tests(now, false), proof.Restore)

	// Nothing proven for weeks is a trouble of its own.
	x := b(not)
	x.Runs = []Run{{Started: at(30 * day), Result: OK}}
	if tr := x.troubles(now, nil); len(tr) != 1 || tr[0].Kind != "unproven" {
		t.Errorf("%+v", tr)
	}
}

func FuzzAsk(f *testing.F) {
	f.Add(`{"snapshot":"`+strings.Repeat("a", 64)+`","paths":["/home/a/b","/c d"],"to":"/home/a"}`, "/home/a/b\nc")
	f.Fuzz(func(t *testing.T, text, p string) {
		var a Ask
		if json.Unmarshal([]byte(text), &a) == nil && a.check(DoSize) == nil {
			for _, x := range a.Paths {
				if !filepath.IsAbs(x) || x == "/" || strings.Contains(x, "/../") || strings.HasSuffix(x, "/..") {
					t.Fatalf("%q", x)
				}
			}
		}
		if stored(p) {
			if w := proof.Wanted([]string{p}); strings.Count(w, "\n") != 1 || strings.ContainsAny(w, "\r\x00") {
				t.Fatalf("%q: %q", p, w)
			}
		}
	})
}
