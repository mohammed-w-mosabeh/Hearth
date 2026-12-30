package fusha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

// cleanable is a home with two large files, scanned.
func cleanable(t *testing.T) (*fixture, map[string]Finding) {
	t.Helper()
	f := setup(t, map[string]int{"Videos/big.mkv": 12 * mb, "Videos/other.mkv": 11 * mb, "Downloads/tool.deb": mb, "Downloads/new.deb": mb})
	old := f.now.Add(-60 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(f.home, "Downloads/tool.deb"), old, old); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(40 * 24 * time.Hour) // so it was made long ago too
	young := f.now.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(f.home, "Downloads/new.deb"), young, young); err != nil {
		t.Fatal(err)
	}
	set := defaults()
	set.LargeMB = 10
	if err := f.SaveSettings(context.Background(), set); err != nil {
		t.Fatal(err)
	}
	f.scan()
	return f, f.list()
}

func (f *fixture) list() map[string]Finding {
	f.t.Helper()
	items, err := f.Findings(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]Finding{}
	for _, x := range items {
		out[x.Title] = x
	}
	return out
}

func (f *fixture) plan(mode string, want int, ids ...int64) Plan {
	f.t.Helper()
	b, _ := json.Marshal(map[string]any{"findings": ids, "mode": mode})
	var p Plan
	if want == 200 {
		f.call("POST", "/plans", string(b), want, &p)
	} else {
		f.call("POST", "/plans", string(b), want, nil)
	}
	return p
}

func (f *fixture) execute(p Plan, want int) {
	f.t.Helper()
	b, _ := json.Marshal(map[string]string{"token": p.Token, "confirm": p.Confirm})
	f.call("POST", fmt.Sprintf("/plans/%d/execute", p.ID), string(b), want, nil)
	f.wg.Wait()
}

func (f *fixture) ops() Ops {
	f.t.Helper()
	var o Ops
	f.call("GET", "/ops", "", 200, &o)
	return o
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestPlanHoldAndRestore(t *testing.T) {
	f, found := cleanable(t)
	if len(found) != 3 || found["tool.deb"].Category != "installer" || found["tool.deb"].Group != "files" {
		t.Fatalf("found %+v", found)
	}
	p := f.plan("hold", 200, found["tool.deb"].ID, found["big.mkv"].ID, found["big.mkv"].ID)
	if len(p.Steps) != 2 || p.Steps[0].Title != "big.mkv" || p.Now != 0 || p.Later < 13*mb || p.Confirm != "" || p.Token == "" {
		t.Fatalf("plan %+v", p)
	}
	big := filepath.Join(f.home, "Videos/big.mkv")
	if !exists(big) || len(f.ops().Past) != 0 {
		t.Fatal("the preview changed something, or is listed as a run")
	}
	f.execute(p, 200)
	if exists(big) {
		t.Fatal("it is still there")
	}
	o := f.ops()
	if len(o.Held) != 2 || len(o.Past) != 1 || o.Past[0].Status != "done" || o.Past[0].Freed != 0 {
		t.Fatalf("ops %+v", o)
	}
	var sum Summary
	if f.call("GET", "/summary", "", 200, &sum); sum.Held.Count != 2 || sum.Held.Bytes != p.Later {
		t.Errorf("held %+v", sum.Held)
	}
	if _, listed := f.list()["big.mkv"]; listed {
		t.Error("it is still listed")
	}
	f.execute(p, 409) // the token was used
	var log int
	if err := f.cfg.DB.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'fusha.hold' AND result = 'ok'`).Scan(&log); err != nil || log != 2 {
		t.Errorf("%d audit entries, %v", log, err)
	}

	// Its place is taken: it comes back beside it, under the previewed name.
	h := o.Held[0]
	if h.Title != "big.mkv" {
		h = o.Held[1]
	}
	put(t, big, 5)
	path := fmt.Sprintf("/ops/%d/restore", h.ID)
	var r RestorePreview
	f.call("GET", path, "", 200, &r)
	if want := filepath.Join(f.home, "Videos/big (restored 1).mkv"); r.To != want {
		t.Fatalf("to %q", r.To)
	}
	f.call("POST", path, `{"token":"x"}`, 409, nil)
	f.call("POST", path, `{"token":"`+r.Token+`"}`, 200, nil)
	if fi, err := os.Stat(r.To); err != nil || fi.Size() != 12*mb {
		t.Errorf("restored: %v %v", fi, err)
	}
	f.call("POST", path, `{"token":"`+r.Token+`"}`, 404, nil)

	// The other one goes when its time is up, not before.
	left := f.ops().Held
	if len(left) != 1 || left[0].Title != "tool.deb" {
		t.Fatalf("left %+v", left)
	}
	trash := filepath.Join(f.home, ".local/share/Trash/files/tool.deb")
	f.now = f.now.Add(71 * time.Hour)
	if err := f.expire(context.Background()); err != nil || !exists(trash) {
		t.Fatalf("gone too early, %v", err)
	}
	f.now = f.now.Add(2 * time.Hour)
	if err := f.expire(context.Background()); err != nil || exists(trash) {
		t.Fatalf("still there, %v", err)
	}
	if o := f.ops(); len(o.Held) != 0 || o.Past[0].Freed == 0 {
		t.Errorf("ops %+v", o)
	}
	if left, _ := filepath.Glob(filepath.Join(f.cfg.Dir, "work-*")); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}

func TestPlansThatAreRefused(t *testing.T) {
	f, found := cleanable(t)
	big, other := found["big.mkv"], found["other.mkv"]
	f.plan("hold", 400)
	f.plan("fast", 400, big.ID)
	f.plan("hold", 409, 99999)
	f.call("POST", "/plans", `{"findings":[1],"mode":"hold","path":"/etc"}`, 400, nil)

	// Too late, or changed since.
	p := f.plan("hold", 200, big.ID)
	f.now = f.now.Add(11 * time.Minute)
	f.execute(p, 409)
	p = f.plan("hold", 200, big.ID)
	if _, err := f.cfg.DB.Exec(`UPDATE fusha_ops SET path = ? WHERE plan_id = ?`, other.Path, p.ID); err != nil {
		t.Fatal(err)
	}
	f.execute(p, 409)
	// A token of another plan.
	p, q := f.plan("hold", 200, big.ID), f.plan("hold", 200, other.ID)
	p.Token = q.Token
	f.execute(p, 409)
	if !exists(big.Path) || !exists(other.Path) {
		t.Fatal("something was moved")
	}

	// Swapped after the preview: refused, and nothing after it is done.
	p = f.plan("hold", 200, big.ID, other.ID)
	victim := filepath.Join(t.TempDir(), "victim")
	put(t, victim, 5)
	if err := errors.Join(os.Remove(big.Path), os.Symlink(victim, big.Path)); err != nil {
		t.Fatal(err)
	}
	f.execute(p, 200)
	o := f.ops().Past[0]
	if o.Status != "failed" || o.Steps[0].Status != "failed" || o.Steps[0].Error != "changed" || o.Steps[1].Status != "skipped" || !exists(victim) || !exists(other.Path) {
		t.Errorf("%+v", o)
	}
	// And a preview says so too.
	if p := f.plan("hold", 200, big.ID); len(p.Steps) != 0 || p.Token != "" || p.Refused[0].Reason != "changed" {
		t.Errorf("%+v", p)
	}
	// One at a time.
	p = f.plan("hold", 200, other.ID)
	f.working.Lock()
	f.execute(p, 409)
	f.working.Unlock()
	f.execute(p, 200) // the token was not used up
}

func TestEmergencySkipsTheHoldOnlyForWhatComesBack(t *testing.T) {
	f, found := cleanable(t)
	if _, err := f.cfg.DB.Exec(`UPDATE fusha_findings SET label = 'rebuild' WHERE id = ?`, found["other.mkv"].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cfg.DB.Exec(`UPDATE fusha_findings SET label = 'permanent' WHERE id = ?`, found["tool.deb"].ID); err != nil {
		t.Fatal(err)
	}
	p := f.plan("emergency", 200, found["big.mkv"].ID, found["other.mkv"].ID, found["tool.deb"].ID)
	if p.Steps[0].Method != "delete" || p.Steps[1].Method != "hold" || p.Steps[2].Method != "delete" || p.Confirm != "delete" {
		t.Fatalf("%+v", p)
	}
	confirm := p.Confirm
	p.Confirm = "yes"
	f.execute(p, 400)
	p.Confirm = confirm
	f.execute(p, 200)
	if o := f.ops(); len(o.Held) != 1 || o.Past[0].Freed != p.Now {
		t.Errorf("%+v", o)
	}
}

// hearthd stopped in the middle: what was moved is held, not lost.
func TestACutShortRunIsRecorded(t *testing.T) {
	f, found := cleanable(t)
	p := f.plan("hold", 200, found["big.mkv"].ID, found["other.mkv"].ID)
	f.run = func(ctx context.Context, j pkgs.Job) (string, error) {
		if err := clean.WorkIn(ctx, t.TempDir(), j.Argv[2]); err != nil {
			return "", err
		}
		// Cut the answer after the second item's first line.
		answer := clean.Answer(j.Argv[2])
		b, err := os.ReadFile(answer) // #nosec G304 -- a test's own folder
		if err != nil {
			return "", err
		}
		lines := strings.SplitAfter(string(b), "\n")
		return "", errors.Join(errors.New("stopped"), os.WriteFile(answer, []byte(strings.Join(lines[:3], "")+`{"n":`), 0o600)) // #nosec G703 -- a test's own folder
	}
	f.execute(p, 200)
	if o := f.ops(); len(o.Held) != 2 || o.Past[0].Status != "done" {
		t.Errorf("%+v", o)
	}
	f.run = nil

	// The same, found at the next start.
	p = f.plan("hold", 200, found["tool.deb"].ID)
	if _, err := f.cfg.DB.Exec(`UPDATE fusha_plans SET status = 'running' WHERE id = ?`, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if o := f.ops(); o.Past[0].Status != "failed" || o.Past[0].Steps[0].Status != "skipped" || len(o.Held) != 2 {
		t.Errorf("%+v", o)
	}
}

func TestUserDirs(t *testing.T) {
	home := t.TempDir()
	if downloads(home) != home+"/Downloads" || len(userDirs(home)) != 0 {
		t.Error("defaults")
	}
	put(t, home+"/.config/user-dirs.dirs", 0)
	if err := os.WriteFile(home+"/.config/user-dirs.dirs", []byte("# x\nXDG_DOWNLOAD_DIR=\"$HOME/Laden\"\nXDG_MUSIC_DIR=\"/data/music/\"\nXDG_BAD_DIR=\"../x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := userDirs(home); downloads(home) != home+"/Laden" || fmt.Sprint(d) != fmt.Sprintf("[%s/Laden /data/music]", home) {
		t.Errorf("%v", d)
	}
}
