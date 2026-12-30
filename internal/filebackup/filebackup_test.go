package filebackup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/diskid"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
	"github.com/mohammed-w-mosabeh/hearth/internal/udisk"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil { // #nosec G703 -- a file of this test
		t.Fatal(err)
	}
}

func okPlan(home string) Plan {
	p := Defaults(home)
	p.Name, p.Target = "Files", restic.Target{Kind: restic.Folder, Path: "/mnt/backup"}
	return p
}

func TestPlanCheck(t *testing.T) {
	if err := okPlan("/home/a").check(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Plan){
		"no name":        func(p *Plan) { p.Name = "" },
		"control name":   func(p *Plan) { p.Name = "a\x1b[1m" },
		"no folder":      func(p *Plan) { p.Folders = nil },
		"relative":       func(p *Plan) { p.Folders = []string{"a"} },
		"dots":           func(p *Plan) { p.Folders = []string{"/home/a/../b"} },
		"all of it":      func(p *Plan) { p.Folders = []string{"/"} },
		"nested":         func(p *Plan) { p.Folders = []string{"/home/a", "/home/a/x"} },
		"skip outside":   func(p *Plan) { p.Skip = []string{"/etc"} },
		"skip all":       func(p *Plan) { p.Skip = []string{"/home/a"} },
		"target inside":  func(p *Plan) { p.Target.Path = "/home/a/backup" },
		"target is it":   func(p *Plan) { p.Target.Path = "/home/a" },
		"target above":   func(p *Plan) { p.Target.Path = "/home" },
		"keeps nothing":  func(p *Plan) { p.Keep = restic.Keep{} },
		"plug no disk":   func(p *Plan) { p.When = Plugged },
		"when":           func(p *Plan) { p.When = "often" },
		"hour":           func(p *Plan) { p.Hour = 24 },
		"id":             func(p *Plan) { p.ID = "../x" },
		"another target": func(p *Plan) { p.Target.Kind = "ftp" },
	} {
		p := okPlan("/home/a")
		change(&p)
		if p.check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestUnusual(t *testing.T) {
	usual := []Run{{Result: OK, Snapshot: "a", Changed: 20}, {Result: OK, Snapshot: "b", Changed: 60, Gone: 5}, {Result: Failed, Changed: 9999}, {Result: OK, Snapshot: "c", Changed: 5}}
	for name, c := range map[string]struct {
		run    Run
		before []Run
		want   bool
	}{
		"a quiet day":            {Run{Files: 5000, Changed: 30}, usual, false},
		"most files rewritten":   {Run{Files: 5000, Changed: 4000}, usual, true},
		"most files gone":        {Run{Files: 1000, Gone: 4000}, usual, true},
		"many, but a small part": {Run{Files: 500000, Changed: 1000}, usual, false},
		"few files":              {Run{Files: 150, Changed: 150}, usual, false},
		"the first run":          {Run{Files: 5000, New: 5000}, nil, false},
		"the second, half gone":  {Run{Files: 2000, Gone: 3000}, usual[:1], true},
		"a mover's usual week":   {Run{Files: 5000, Changed: 2000}, []Run{{Result: OK, Snapshot: "a", Changed: 1500}, {Result: OK, Snapshot: "b", Changed: 1900}}, false},
	} {
		if got := proof.Unusual(c.run, c.before); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestDue(t *testing.T) {
	at := func(s string) time.Time {
		if s == "" {
			return time.Time{}
		}
		x, err := time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, c := range []struct {
		when, now, last, tried string
		fails                  int
		want                   string
	}{
		{Daily, "2026-05-10 09:00", "", "", 0, "2026-05-10 12:00"},
		{Daily, "2026-05-10 15:00", "", "", 0, "2026-05-10 15:00"},
		{Daily, "2026-05-10 15:00", "2026-05-10 12:01", "2026-05-10 12:01", 0, "2026-05-11 12:00"},
		{Daily, "2026-05-10 15:00", "2026-05-01 12:01", "2026-05-01 12:01", 0, "2026-05-02 12:00"}, // missed: at once
		{Daily, "2026-05-10 15:00", "2026-05-01 12:01", "2026-05-10 14:50", 1, "2026-05-10 15:20"},
		{Daily, "2026-05-10 15:00", "2026-05-01 12:01", "2026-05-10 14:50", 50, "2026-05-10 20:50"},
		{Plugged, "2026-05-10 15:00", "2026-05-10 12:00", "2026-05-10 12:00", 0, "2026-05-11 08:00"},
		{ByHand, "2026-05-10 15:00", "", "", 0, ""},
	} {
		p := Plan{When: c.when, Hour: 12}
		if got := p.due(at(c.now), at(c.last), at(c.tried), c.fails); !got.Equal(at(c.want)) {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestPasswordAndKeys(t *testing.T) {
	p := restic.NewPassword()
	if len(p) != 39 || p == restic.NewPassword() || strings.Trim(p, "abcdefghijkmnpqrstuvwxyz23456789"+"-") != "" {
		t.Fatal(p)
	}
	tail := strings.ReplaceAll(strings.ToUpper(restic.Tail(p)), "-", " ")
	if !restic.SameTail(p, tail) || restic.SameTail(p, "") || restic.SameTail(p, p[:9]) || restic.SameTail("", "") {
		t.Error("the end of the password")
	}
	k := &Keys{Path: filepath.Join(t.TempDir(), "k.json")}
	if err := k.Put("a", &Entry{Password: p}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(k.Path); err != nil || fi.Mode() != 0o600 {
		t.Error(fi.Mode(), err)
	}
	if e, ok, err := k.Get("a"); err != nil || !ok || e.Password != p {
		t.Error(e.Password, ok, err)
	}
	if err := k.Put("a", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := k.Get("a"); ok {
		t.Error("still there")
	}
	var b strings.Builder
	slog.New(slog.NewTextHandler(&b, nil)).Info("x", "entry", Entry{Password: p})
	if strings.Contains(b.String(), p) {
		t.Error("a log line shows the password")
	}
}

func TestKit(t *testing.T) {
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	for _, target := range []restic.Target{
		{Kind: restic.Folder, Path: "/mnt/it's mine"}, {Kind: restic.Disk, UUID: "ABCD-1234", Path: "hearth"},
		{Kind: restic.SFTP, Host: "nas", User: "me", Port: 2222, Path: "b"}, {Kind: restic.S3, URL: "https://s3.example.org", Bucket: "bbb"},
		{Kind: restic.B2, Bucket: "bbb"}, {Kind: restic.Rest, URL: "https://r.example.org"}, {Kind: restic.Rclone, Remote: "drive", Path: "b"},
	} {
		p := okPlan("/home/a")
		p.ID, p.Target = "b0123456789ab", target
		k, err := kitOf(p, "host", "abcd-efgh", now)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range k.Commands {
			if strings.Contains(c, "abcd-efgh") {
				t.Error("the password is in a command:", c)
			}
			if !strings.Contains(k.Text, c) {
				t.Error("not in the file:", c)
			}
		}
		if !strings.Contains(k.Text, "abcd-efgh") || !strings.Contains(k.Text, "restore latest") {
			t.Error(k.Text)
		}
	}
}

const mib = 1 << 20

// home makes a home with what is left out and what only looks like it.
func home(t *testing.T) string {
	t.Helper()
	h := filepath.Join(t.TempDir(), "home")
	big := strings.Repeat("x", mib)
	for _, f := range []string{
		"Documents/a.txt", "Documents/odd [name] * $HOME.txt", ".cache/app/x", ".local/share/Trash/files/old", "vm/disk.qcow2",
		"site/package.json", "site/index.js", "site/node_modules/dep/index.js",
		"repo/package.json", "repo/.git/HEAD", "repo/node_modules/own.js", // git cannot tell here: then it stays in
		".var/app/org.x/cache/c", "VirtualBox VMs/m/m.vdi", "$odd [x]/y", "Trash/kept", "kept/.cache-not/x",
	} {
		write(t, filepath.Join(h, f), big)
	}
	return h
}

// A mount below the source that shows the target's folder: the backup would
// store itself.
func TestInsideByMount(t *testing.T) {
	src, disk := filepath.Join(t.TempDir(), "src"), t.TempDir()
	shown := filepath.Join(src, "deep")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	// A link stands in for the bind mount: both lead to the same folder.
	if err := os.Symlink(disk, shown); err != nil {
		t.Fatal(err)
	}
	info := filepath.Join(t.TempDir(), "mountinfo")
	root := "1 0 8:1 / / rw - ext4 /dev/sda1 rw\n"
	for text, want := range map[string]bool{root: false, root + "2 1 8:2 / " + shown + " rw - ext4 /dev/sdb1 rw\n": true, root + "2 1 8:2 / /elsewhere rw - ext4 /dev/sdb1 rw\n": false} {
		if err := os.WriteFile(info, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		w := &worker{info: info}
		if got := w.mountedIn(src, filepath.Join(disk, "other", "new")); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
	if w := (&worker{info: "/does/not/exist"}); !w.mountedIn(src, disk) {
		t.Error("without a list of mounts nothing is known")
	}
}

func TestLook(t *testing.T) {
	h := home(t)
	p := okPlan(h)
	p.Skip = []string{filepath.Join(h, "$odd [x]")}
	l, err := lookAt(t.Context(), h, "/proc/self/mountinfo", p, []string{filepath.Join(h, "own")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rel := []string{}
	for _, e := range l.exclude {
		r, _ := filepath.Rel(h, e)
		rel = append(rel, r)
	}
	slices.Sort(rel)
	want := []string{"$odd [x]", ".cache", ".local/share/Trash", ".var/app/org.x/cache", "VirtualBox VMs", "site/node_modules", "vm/disk.qcow2"}
	if !slices.Equal(rel, want) {
		t.Errorf("left out %q\nwant %q", rel, want)
	}
	if l.Saved < 7*mib || l.Bytes < 9*mib || l.Bytes > 10*mib {
		t.Error(l.Saved, l.Bytes)
	}
	for _, q := range l.Parts {
		if q.Path == filepath.Join(h, "site") && (q.Left < mib || q.Bytes < 2*mib) {
			t.Errorf("%+v", q)
		}
	}
	p.LeaveOut, p.Skip = false, nil
	if l, err = lookAt(t.Context(), h, "/proc/self/mountinfo", p, nil, nil); err != nil || len(l.exclude) != 0 {
		t.Error(l.exclude, err)
	}
}

func FuzzPatterns(f *testing.F) {
	f.Add("/a b/$x[1]*?\\ ")
	f.Add("/x\ny")
	f.Fuzz(func(t *testing.T, p string) {
		got := proof.Patterns([]string{p})
		if strings.Count(got, "\n") > 1 || strings.Contains(got, "\r") {
			t.Fatalf("%q", got)
		}
	})
}

func hasRestic(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/restic"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("restic is not installed")
		}
		t.Skip("restic is not installed")
	}
}

type noDisks struct{}

func (noDisks) List(context.Context) ([]udisk.Volume, error) { return []udisk.Volume{}, nil }
func (noDisks) Mount(context.Context, string) (string, bool, error) {
	return "", false, udisk.ErrNoDisk
}
func (noDisks) Unmount(context.Context, string) error { return nil }
func (noDisks) Watch(ctx context.Context, _ chan<- struct{}) error {
	<-ctx.Done()
	return ctx.Err()
}

type rig struct {
	*Service
	h    http.Handler
	told []string
	home string
	run  restic.RunFunc
}

// newRig is the service with a worker in this process and restic itself.
func newRig(t *testing.T) *rig {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := &rig{home: home(t), run: safeexec.RunSecret}
	dir := filepath.Join(t.TempDir(), "work")
	r.Service = New(Config{DB: db, Dir: dir, Keys: &Keys{Path: filepath.Join(t.TempDir(), "keys.json")}, Home: r.home, Host: "host", Canary: filepath.Join(filepath.Dir(dir), "canary"), Trash: filepath.Join(r.home, ".local/share/Trash"), Own: []string{dir}, Exe: "/x", Volumes: noDisks{},
		Metered: func(context.Context) bool { return false }, Battery: func() (float64, bool) { return 0, false },
		Notify: func(_ context.Context, s, _, _ string) { r.told = append(r.told, s) },
		Run: func(ctx context.Context, j pkgs.Job) (string, error) {
			if j.Argv[1] != "backup-work" || !j.Background || j.MaxMemory == 0 {
				t.Errorf("%+v", j)
			}
			return "", work(ctx, j.Argv[2], r.run, diskid.Reader{}, func(string, int64) bool { return true })
		}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	mux := http.NewServeMux()
	r.Register(muxer{mux})
	r.h = mux
	return r
}

type muxer struct{ *http.ServeMux }

func (m muxer) HandleFunc(p string, h func(http.ResponseWriter, *http.Request)) {
	m.ServeMux.HandleFunc(p, h)
}

func (r *rig) post(t *testing.T, path string, v any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(v)
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/backups"+path, strings.NewReader(string(b))))
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return w.Code, out
}

func (r *rig) wait(t *testing.T, id, do string) *Answer {
	t.Helper()
	for range 600 {
		if r.running() == nil {
			j, ok := r.ended(id, do)
			if !ok {
				t.Fatal("no answer")
			}
			return j.Answer
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("it does not end")
	return nil
}

// TestBackup sets a backup up as the page does and runs it with restic.
func TestBackup(t *testing.T) {
	hasRestic(t)
	r := newRig(t)
	ctx := t.Context()
	p := okPlan(r.home)
	repo := filepath.Join(t.TempDir(), "repo")
	p.Target.Path, p.Same = repo, true // all of a test's folders are on one disk
	code, v := r.post(t, "", Wish{Plan: p})
	if code != 200 {
		t.Fatal(code, v)
	}
	id := v["id"].(string)
	if code, v := r.post(t, "/plans/"+id+"/kit", nil); code != 409 || v["code"] != "not_ready" {
		t.Error(code, v)
	}
	r.post(t, "/plans/"+id+"/place", nil)
	if a := r.wait(t, id, DoPlace); a.Code != "" || a.Place.Exists || a.Place.Inside || !a.Place.Writable || a.Place.Free <= 0 || len(a.Place.Same) == 0 && !a.Place.Unknown {
		t.Fatalf("%+v %+v", a, a.Place)
	}
	r.post(t, "/plans/"+id+"/init", nil)
	if a := r.wait(t, id, DoInit); a.Code != "" {
		t.Fatalf("%+v", a)
	}
	b, _ := r.one(ctx, id)
	if b.ready() || !b.next(time.Now()).IsZero() {
		t.Error("it may run without the kit")
	}
	_, kit := r.post(t, "/plans/"+id+"/kit", nil)
	password := kit["password"].(string)
	if code, v := r.post(t, "/plans/"+id+"/kit/saved", map[string]string{"tail": "aaaa-aaaa", "where": "paper"}); code != 409 || v["code"] != "tail" {
		t.Error(code, v)
	}
	if code, v := r.post(t, "/plans/"+id+"/kit/saved", map[string]string{"tail": restic.Tail(password), "where": "paper"}); code != 200 {
		t.Fatal(code, v)
	}
	run := func() *Answer {
		b, err := r.one(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.begin(ctx, b, DoRun); err != nil {
			t.Fatal(err)
		}
		return r.wait(t, id, DoRun)
	}
	if a := run(); a.Code != "" || a.Run.Result != OK || !a.Run.Pruned || a.Run.Files < 8 {
		t.Fatalf("%+v %+v", a, a.Run)
	}
	// What is stored is what the look said.
	out := t.TempDir()
	env := map[string]string{"RESTIC_REPOSITORY": repo, "RESTIC_PASSWORD": password, "RESTIC_CACHE_DIR": t.TempDir()}
	b, _ = r.one(ctx, id)
	if _, err := safeexec.RunSecret(ctx, io.Discard, env, safeexec.ResticRestore(b.Runs[0].Snapshot, out, "")...); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]bool{"Documents/a.txt": true, "Documents/odd [name] * $HOME.txt": true, "$odd [x]/y": true, "site/index.js": true, "Trash/kept": true,
		"site/node_modules": false, ".cache": false, "vm/disk.qcow2": false, ".local/share/Trash": false} {
		if exists(filepath.Join(out, r.home, f)) != want {
			t.Errorf("%s: stored should be %v", f, want)
		}
	}
	// A run that finds nearly everything gone keeps the old runs and tells.
	for i := range 400 {
		write(t, filepath.Join(r.home, "many", string(rune('a'+i%26)), strings.Repeat("n", i/26+1)), "x")
	}
	if a := run(); a.Run.Unusual {
		t.Errorf("new files are nothing unusual: %+v", a.Run)
	}
	if err := os.RemoveAll(filepath.Join(r.home, "many")); err != nil {
		t.Fatal(err)
	}
	if a := run(); !a.Run.Unusual || a.Run.Pruned || a.Run.Gone < 400 {
		t.Errorf("%+v", a.Run)
	}
	if a := run(); a.Run.Pruned {
		t.Error("old runs were deleted before the user looked")
	}
	v2, _ := r.View(ctx)
	if tr := v2.Backups[0].Trouble; len(tr) != 1 || tr[0].Kind != "unusual" || len(r.told) != 1 {
		t.Errorf("%+v %q", tr, r.told)
	}
	// Nothing that is kept or shown holds the password.
	view, _ := json.Marshal(v2)
	if strings.Contains(string(view), password) {
		t.Error("the page gets the password")
	}
	rows, err := r.cfg.DB.QueryContext(ctx, `SELECT spec FROM file_backups UNION ALL SELECT data FROM file_backup_runs UNION ALL SELECT params_hash FROM audit`)
	if err == nil {
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			if strings.Contains(s, password) {
				t.Error("the database holds the password")
			}
		}
		_ = rows.Close()
	}
}

func TestSame(t *testing.T) {
	hasRestic(t)
	r := newRig(t)
	p := okPlan(r.home)
	p.Target.Path = filepath.Join(t.TempDir(), "repo")
	id, err := r.Save(t.Context(), Wish{Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	r.post(t, "/plans/"+id+"/place", nil)
	if a := r.wait(t, id, DoPlace); a.Place.Unknown {
		t.Skip("no disk is found under this machine's folders")
	}
	r.post(t, "/plans/"+id+"/init", nil)
	if a := r.wait(t, id, DoInit); a.Code != codeSame {
		t.Errorf("%+v", a)
	}
	// A link into the source is found out.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(r.home, "Documents"), link); err != nil {
		t.Fatal(err)
	}
	p.ID, p.Same, p.Target.Path = id, true, filepath.Join(link, "repo")
	if _, err := r.Save(t.Context(), Wish{Plan: p}); err != nil {
		t.Fatal(err)
	}
	r.post(t, "/plans/"+id+"/init", nil)
	if a := r.wait(t, id, DoInit); a.Code != codeInside {
		t.Errorf("%+v", a)
	}
}

// TestCut leaves a request without a worker, as a power cut does.
func TestCut(t *testing.T) {
	r := newRig(t)
	id, err := r.Save(t.Context(), Wish{Plan: okPlan(r.home)})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := r.one(t.Context(), id)
	if err := os.MkdirAll(r.cfg.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := proof.WriteJSON(filepath.Join(r.cfg.Dir, "work-1.json"), Request{Do: DoRun, Plan: b.Plan}); err != nil {
		t.Fatal(err)
	}
	r.adopt(t.Context())
	b, _ = r.one(t.Context(), id)
	if len(b.Runs) != 1 || b.Runs[0].Code != codeCut || b.Runs[0].Result != Failed || r.running() != nil {
		t.Errorf("%+v", b.Runs)
	}
	if l, _ := filepath.Glob(filepath.Join(r.cfg.Dir, "work-*")); len(l) != 0 {
		t.Error(l)
	}
}

func TestStop(t *testing.T) {
	r := newRig(t)
	r.cfg.Restic = "/bin/true"
	r.run = func(ctx context.Context, _ io.Writer, _ map[string]string, _ ...string) (safeexec.Result, error) {
		<-ctx.Done()
		return safeexec.Result{ExitCode: -1}, ctx.Err()
	}
	p := okPlan(r.home)
	p.Same, p.Target.Path = true, filepath.Join(t.TempDir(), "repo")
	id, err := r.Save(t.Context(), Wish{Plan: p})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := r.one(t.Context(), id)
	if err := r.begin(t.Context(), b, DoRun); err != nil {
		t.Fatal(err)
	}
	if err := r.begin(t.Context(), b, DoRun); !errors.Is(err, errBusy) {
		t.Error(err)
	}
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	if a := r.wait(t, id, DoRun); a.Code != string(restic.Stopped) {
		t.Errorf("%+v", a)
	}
}

func TestSave(t *testing.T) {
	r := newRig(t)
	ctx := t.Context()
	p := okPlan(r.home)
	p.Target = restic.Target{Kind: restic.S3, URL: "https://s3.example.org", Bucket: "bbb"}
	if _, err := r.Save(ctx, Wish{Plan: p}); !errors.Is(err, errKeys) {
		t.Error(err)
	}
	id, err := r.Save(ctx, Wish{Plan: p, Keys: restic.Keys{ID: "i", Secret: "s3cret-value"}})
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name = id, "Other"
	if _, err := r.Save(ctx, Wish{Plan: p}); err != nil {
		t.Error("the keys were not kept:", err)
	}
	p.Target.URL = "https://evil.example.org"
	if _, err := r.Save(ctx, Wish{Plan: p}); !errors.Is(err, errKeys) {
		t.Error("the keys would go to another server:", err)
	}
	p.ID = "b000000000000"
	if _, err := r.Save(ctx, Wish{Plan: p, Keys: restic.Keys{ID: "i", Secret: "x"}}); !errors.Is(err, errGone) {
		t.Error(err)
	}
	if code, v := r.post(t, "/look", map[string]any{"folders": []string{r.home}, "run": "rm"}); code != 400 {
		t.Error("unknown fields:", code, v)
	}
}

func TestTroubles(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	day := 24 * time.Hour
	base := Backup{Plan: Plan{When: Daily}, ReadyAt: ago(90 * day), KitAt: ago(90 * day), KitWhere: "here", Proven: ago(day)}
	for name, c := range map[string]struct {
		change func(*Backup)
		kits   []string
		want   string
	}{
		"fine":         {func(b *Backup) { b.LastOK = ago(day) }, nil, ""},
		"kit inside":   {func(b *Backup) { b.LastOK = ago(day) }, []string{"/h/kit"}, "kit_inside/warn"},
		"no kit":       {func(b *Backup) { b.KitAt = 0 }, nil, "kit_missing/warn"},
		"overdue":      {func(b *Backup) { b.LastOK = ago(5 * day) }, nil, "overdue/warn"},
		"offline once": {func(b *Backup) { b.LastOK = ago(day); b.Runs = []Run{{Result: Failed, Code: "offline"}} }, nil, ""},
		"offline long": {func(b *Backup) { b.LastOK = ago(9 * day); b.Runs = []Run{{Result: Failed, Code: "offline"}} }, nil, "failed/crit"},
		"full":         {func(b *Backup) { b.LastOK = ago(day); b.Runs = []Run{{Result: Failed, Code: "full"}} }, nil, "failed/warn"},
		"unusual":      {func(b *Backup) { b.LastOK = ago(day); b.Runs = []Run{{Result: OK, Unusual: true, Started: ago(day)}} }, nil, "unusual/crit"},
		"looked at": {func(b *Backup) {
			b.LastOK, b.Cleared = ago(day), ago(0)
			b.Runs = []Run{{Result: OK, Unusual: true, Started: ago(day)}}
		}, nil, ""},
		"unproven": {func(b *Backup) { b.LastOK, b.Proven = ago(day), ago(30*day) }, nil, "unproven/warn"},
		"broken": {func(b *Backup) {
			b.LastOK, b.Tests = ago(day), proof.History{{Kind: proof.Restore, Result: proof.NotRun}, {Kind: proof.Restore, Result: proof.Failed, Code: proof.CodeFiles}}
		}, nil, "broken/crit"},
		"by hand, late": {func(b *Backup) { b.When, b.LastOK = ByHand, ago(60*day) }, nil, ""},
	} {
		b := base
		c.change(&b)
		got := []string{}
		for _, x := range b.troubles(now, c.kits) {
			got = append(got, x.Kind+"/"+x.Severity)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// shutDisk is plugged in and does not mount.
type shutDisk struct{ noDisks }

func (shutDisk) Mount(context.Context, string) (string, bool, error) {
	return "", false, errors.New("wrong fs type, bad superblock")
}

// A disk that is there and does not open is trouble at once: nothing but a
// look at the disk ends it. One that is not there is waited for.
func TestDiskThatDoesNotOpen(t *testing.T) {
	r := newRig(t)
	r.cfg.Restic = os.Args[0] // it only has to be there: no run gets as far as restic
	b := &Backup{Plan: Plan{ID: "b0123456789ab", Target: restic.Target{Kind: restic.Disk, UUID: "x"}}, ReadyAt: 1, KitAt: 1}
	for _, want := range []string{codeShut, codeDisk} {
		r.cfg.Volumes = shutDisk{}
		if want == codeDisk {
			r.cfg.Volumes = noDisks{}
		}
		a := failed(r.begin(t.Context(), b, DoRun))
		if a.Code != want || r.running() != nil {
			t.Errorf("%+v, want %s", a, want)
		}
		now := time.UnixMilli(1000)
		b.Runs = []Run{{Started: 1, Result: Failed, Code: a.Code}}
		if got := len(b.troubles(now, nil)) == 1; got != (want == codeShut) {
			t.Errorf("%s: trouble %v", want, got)
		}
	}
}
