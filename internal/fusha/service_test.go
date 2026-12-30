package fusha

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

const mb = 1_000_000

type hub struct {
	mu   sync.Mutex
	sent []Scan
}

func (h *hub) Publish(topic string, data any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if topic == Topic {
		h.sent = append(h.sent, data.(Scan))
	}
	return nil
}

type fixture struct {
	*Service
	t    *testing.T
	home string
	hub  *hub
	mux  *http.ServeMux
	run  func(ctx context.Context, j pkgs.Job) (string, error) // instead of the worker
	now  time.Time
}

func setup(t *testing.T, files map[string]int) *fixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, size := range files {
		put(t, filepath.Join(home, name), size)
	}
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "db", "hearth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	noProcs := t.TempDir() // no program of this machine counts as running
	f := &fixture{t: t, home: home, hub: &hub{}, mux: http.NewServeMux(), now: time.Now()}
	f.Service, err = New(context.Background(), Config{DB: db, Dir: filepath.Join(t.TempDir(), "fusha"), Home: home, Exe: "/usr/bin/hearthd", Pub: f.hub,
		// Not this machine's own: what it holds would be among the findings.
		Archives: "/no/such", Journal: "/no/such", Cores: "/no/such", Docker: "/no/such",
		Getenv: func(string) string { return "" }, Now: func() time.Time { return f.now },
		Mounts: func(context.Context) []Mount { return []Mount{{Path: home, Size: 1000, Used: 960, Free: 40}} },
		Run: func(ctx context.Context, j pkgs.Job) (string, error) {
			if f.run != nil {
				return f.run(ctx, j)
			}
			if !j.Background || !j.Stop || j.MaxMemory == 0 || len(j.Argv) != 3 {
				t.Errorf("job = %+v", j)
			}
			if j.Argv[1] == "fusha-work" {
				return "", clean.WorkIn(ctx, noProcs, j.Argv[2])
			}
			if j.Argv[1] != "fusha-scan" {
				t.Errorf("job = %+v", j)
			}
			return "", ScanWorker(ctx, j.Argv[2])
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	f.Register(f.mux)
	return f
}

func put(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- a test's own folder
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), size), 0o644); err != nil { // #nosec G306 -- a test's own folder
		t.Fatal(err)
	}
}

// call asks the API and decodes the answer into out.
func (f *fixture) call(method, path, body string, want int, out any) {
	f.t.Helper()
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/fusha"+path, strings.NewReader(body)))
	if w.Code != want {
		f.t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) scan() Scan {
	f.t.Helper()
	var sc Scan
	f.call("POST", "/scans", `{"scope":"user","root":""}`, 200, &sc)
	f.wg.Wait()
	return sc
}

func TestScanToMap(t *testing.T) {
	f := setup(t, map[string]int{
		"code/app/package.json": 5, "code/app/node_modules/x.js": 2 * mb,
		"Videos/a/b/trip.mkv": 12 * mb, ".hidden/huge.bin": 12 * mb, ".npm/_cacache/blob": 3 * mb, "Downloads/small.iso": 2 * mb,
	})
	f.call("PUT", "/settings", `{"hold_days":3,"project_days":14,"large_mb":10,"nightly":false,"auto_hold":false,"show_metered":false,"exclude":[]}`, 200, nil)
	sc := f.scan()

	var sum Summary
	f.call("GET", "/summary", "", 200, &sum)
	if sum.User == nil || sum.User.ID != sc.ID || sum.User.Status != "done" || sum.User.Files != 6 || sum.Running != nil {
		t.Fatalf("summary = %+v", sum.User)
	}
	if m := sum.Mounts[0]; !m.Low || m.Reclaim["restorable"] < 12*mb || m.Reclaim["restorable"] > 13*mb {
		t.Errorf("mount = %+v", m)
	}

	var found struct{ Items []Finding }
	f.call("GET", "/findings", "", 200, &found)
	if len(found.Items) != 3 || found.Items[1].Title != "npm cache" || found.Items[1].Group != "tools" || found.Items[2].Title != "app: node_modules" || found.Items[2].Group != "projects" || found.Items[0].Title != "trip.mkv" || found.Items[0].Group != "files" || found.Items[0].Preselect {
		t.Errorf("findings = %+v", found.Items)
	}

	// Down three levels, as the map does.
	at := Tree{}
	f.call("GET", "/tree?scan=1&node=0&depth=3", "", 200, &at)
	if at.Full != f.home || at.Node.Bytes != sum.User.Bytes {
		t.Errorf("root = %+v", at.Node)
	}
	for _, name := range []string{"Videos", "a", "b"} {
		i := slices.IndexFunc(at.Node.Children, func(n TreeNode) bool { return n.Name == name })
		if i < 0 {
			t.Fatalf("no %q in %+v", name, at.Node)
		}
		next := at.Node.Children[i].ID
		at = Tree{}
		f.call("GET", "/tree?depth=1&scan=1&node="+jsonNumber(next), "", 200, &at)
	}
	if n := at.Node.Children[0]; n.Name != "trip.mkv" || n.Kind != "media" || n.Label != "restorable" || n.Children != nil || len(at.Path) != 4 {
		t.Errorf("leaf = %+v, path %+v", n, at.Path)
	}
	labels := map[string]string{}
	at = Tree{} // a label that is left out of the answer would stay from the last one
	f.call("GET", "/tree?scan=1&node=0&depth=3", "", 200, &at)
	var walk func(TreeNode)
	walk = func(n TreeNode) {
		labels[n.Name] = n.Label
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(at.Node)
	if labels["node_modules"] != "redownload" || labels["_cacache"] != "redownload" || labels[".hidden"] != "" {
		t.Errorf("labels = %v", labels)
	}
	if left, _ := filepath.Glob(filepath.Join(f.cfg.Dir, "*")); len(left) != 1 {
		t.Errorf("files left: %v", left)
	}
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	if last := f.hub.sent[len(f.hub.sent)-1]; last.Status != "done" {
		t.Errorf("last message = %+v", last)
	}
}

func jsonNumber(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestOnlyTheNewestScanKeepsItsMap(t *testing.T) {
	f := setup(t, map[string]int{"a/x": 2 * mb})
	first := f.scan()
	f.now = f.now.Add(31 * 24 * time.Hour)
	second := f.scan()
	files, _ := filepath.Glob(filepath.Join(f.cfg.Dir, "*.snap"))
	if len(files) != 1 || files[0] != snapFile(f.request(second.ID)) {
		t.Errorf("snapshots: %v", files)
	}
	f.call("GET", "/tree?scan="+jsonNumber(first.ID)+"&node=0&depth=1", "", 404, nil)
	var n int
	if err := f.cfg.DB.QueryRow(`SELECT count(*) FROM fusha_scans`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d scans are kept (%v)", n, err)
	}
}

func TestOneScanAtATimeAndCancel(t *testing.T) {
	f := setup(t, nil)
	started := make(chan struct{})
	f.run = func(ctx context.Context, _ pkgs.Job) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}
	var sc Scan
	f.call("POST", "/scans", `{"scope":"user","root":""}`, 200, &sc)
	<-started
	f.call("POST", "/scans", `{"scope":"user","root":""}`, 409, nil)
	f.call("DELETE", "/scans/99", "", 404, nil)
	f.call("DELETE", "/scans/"+jsonNumber(sc.ID), "", 200, nil)
	f.wg.Wait()
	var status string
	if err := f.cfg.DB.QueryRow(`SELECT status FROM fusha_scans WHERE id = ?`, sc.ID).Scan(&status); err != nil || status != "cancelled" {
		t.Errorf("status %q, %v", status, err)
	}
	if f.Running() != nil {
		t.Error("still running")
	}
	f.run = func(context.Context, pkgs.Job) (string, error) { return "", errors.New("no systemd") }
	if bad := f.scan(); f.cfg.DB.QueryRow(`SELECT status FROM fusha_scans WHERE id = ?`, bad.ID).Scan(&status) != nil || status != "failed" {
		t.Errorf("status %q", status)
	}
}

func TestBadRequests(t *testing.T) {
	f := setup(t, map[string]int{"in/x": 1})
	if err := os.Symlink("/etc", filepath.Join(f.home, "link")); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"/etc", f.home + "/../x", f.home + "x", f.home + "/link", f.home + "/in/", "in", f.home + "/none"} {
		b, _ := json.Marshal(map[string]string{"scope": "user", "root": root})
		f.call("POST", "/scans", string(b), 400, nil)
	}
	for _, body := range []string{``, `{}`, `{"scope":"system"}`, `{"scope":"system","root":"/etc"}`, `{"scope":"all"}`, `{"scope":"user","path":"/"}`, `{"scope":"user"} {}`, `[]`} {
		f.call("POST", "/scans", body, 400, nil)
	}
	for _, q := range []string{"", "scan=1", "scan=1&node=-1&depth=1", "scan=1&node=0&depth=4", "scan=1&node=0&depth=0", "scan=x&node=0&depth=1"} {
		f.call("GET", "/tree?"+q, "", 400, nil)
	}
	f.call("GET", "/tree?scan=1&node=0&depth=1", "", 404, nil)
	good := `{"hold_days":3,"project_days":14,"large_mb":500,"nightly":false,"auto_hold":false,"show_metered":false,"exclude":["/a"]}`
	f.call("PUT", "/settings", good, 200, nil)
	for old, bad := range map[string]string{`"hold_days":3`: `"hold_days":0`, `"project_days":14`: `"project_days":366`, `"large_mb":500`: `"large_mb":9`, `["/a"]`: `["a"]`, `"nightly"`: `"nightlyx"`} {
		f.call("PUT", "/settings", strings.Replace(good, old, bad, 1), 400, nil)
	}
	var set Settings
	if f.call("GET", "/settings", "", 200, &set); set.HoldDays != 3 || !slices.Equal(set.Exclude, []string{"/a"}) {
		t.Errorf("settings = %+v", set)
	}
	sc := f.scan()
	f.call("GET", "/tree?scan="+jsonNumber(sc.ID)+"&node=999999&depth=1", "", 404, nil)
}

func TestWorkerRefusesOddRequests(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{"scan-1.json": `{"root":"/x","home":"/x","exclude":[],"more":1}`, "scan-2.json": `x`, "other.json": `{}`, "scan-3.json": strings.Repeat(" ", maxRequest+1)} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := ScanWorker(context.Background(), p); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := ScanWorker(context.Background(), "scan-1.json"); err == nil {
		t.Error("a relative path was accepted")
	}
}

func FuzzRequests(f *testing.F) {
	f.Add(`{"scope":"user","root":"/home/a"}`)
	f.Add(`{"hold_days":3,"project_days":14,"large_mb":500,"nightly":false,"auto_hold":false,"show_metered":false,"exclude":["/a"]}`)
	f.Add(`{"root":"/home/a","home":"/home/a","exclude":["/b"]}`)
	f.Fuzz(func(t *testing.T, body string) {
		var set Settings
		if decode(httptest.NewRequest("PUT", "/", strings.NewReader(body)), &set) == nil && set.check() == nil {
			for _, p := range set.Exclude {
				if !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ContainsAny(p, "\x00\n") {
					t.Fatalf("accepted %q", p)
				}
			}
		}
		_, _ = number(body)
	})
}
