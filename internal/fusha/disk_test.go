package fusha

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/ghost"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

type fakeBroker struct {
	snap []byte
	list ghost.List
	err  error
}

func (b *fakeBroker) Call(_ context.Context, method string, params, out any) error {
	if method != "space.deleted_open_files" || params != nil {
		return errors.New("unexpected call")
	}
	*out.(*ghost.List) = b.list
	return b.err
}

func (b *fakeBroker) Stream(_ context.Context, method string, params any, fn func(json.RawMessage) error) error {
	if p, ok := params.(broker.ScanMountParams); method != "space.scan_mount" || !ok || p.Depth != 6 {
		return errors.New("unexpected call")
	}
	if b.err != nil {
		return b.err
	}
	if err := fn(json.RawMessage(`{"progress":{"files":5,"dirs":2,"bytes":9,"errors":0}}`)); err != nil {
		return err
	}
	raw, _ := json.Marshal(broker.ScanMountItem{Snapshot: b.snap})
	return fn(raw)
}

func TestWholeDisk(t *testing.T) {
	f := setup(t, map[string]int{"a/b": 3 * mb})
	snap, err := scan.Run(context.Background(), scan.Options{Root: f.home, Depth: 6})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := scan.Encode(&out, snap); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(f.home, &st); err != nil {
		t.Fatal(err)
	}
	b := &fakeBroker{snap: out.Bytes(), list: ghost.List{ByDev: map[uint64]int64{st.Dev: 7 * mb, st.Dev + 1: 99 * mb},
		Files: []ghost.File{{PID: 4, Name: "db", Path: "/x", Bytes: 7 * mb, Cgroup: "/system.slice/db.service"}, {PID: 5, Cgroup: "/system.slice/docker-0123456789abcdef.scope"}, {PID: 6, Cgroup: "/user.slice/user-1.slice/user@1.service/app.slice/x.service"}, {PID: 7, Cgroup: "/user.slice/user-1.slice/session-1.scope"}}}}
	f.cfg.Broker = b
	body, _ := json.Marshal(map[string]string{"scope": "system", "root": f.home})
	scanAll := func() (string, Scan) {
		var sc Scan
		f.call("POST", "/scans", string(body), 200, &sc)
		f.wg.Wait()
		f.hub.mu.Lock()
		defer f.hub.mu.Unlock()
		last := f.hub.sent[len(f.hub.sent)-1]
		return last.Reason, last
	}
	if why, last := scanAll(); why != "" || last.Status != "done" {
		t.Fatalf("%+v", last)
	}
	var sum Summary
	f.call("GET", "/summary", "", 200, &sum)
	m := sum.Mounts[0]
	if sum.User != nil || m.Scan == nil || m.Scan.Bytes != snap.Totals.Bytes || m.Gap == nil || m.Gap.Scanned != snap.Totals.Bytes || m.Gap.Ghost != 7*mb {
		t.Errorf("mount %+v, gap %+v", m, m.Gap)
	}
	var tr Tree
	f.call("GET", "/tree?scan="+jsonNumber(m.Scan.ID)+"&node=0&depth=2", "", 200, &tr)
	if tr.Node.Children[0].Name != "a" {
		t.Errorf("tree %+v", tr.Node)
	}
	for err, want := range map[error]string{broker.ErrNotMember: "not_member", broker.ErrUnavailable: "no_broker", broker.Errorf(broker.CodeUnauthorized, "no"): "refused", errors.New("x"): "failed"} {
		b.err = err
		if why, last := scanAll(); why != want || last.Status != "failed" {
			t.Errorf("%v: %+v", err, last)
		}
		var g struct {
			Items  []GhostRow
			Reason string
		}
		if f.call("POST", "/ghost", `{}`, 200, &g); g.Reason != want {
			t.Errorf("%v: ghost %+v", err, g)
		}
	}
	// A snapshot of another folder, or none, is a failure.
	b.err = nil
	for _, bad := range [][]byte{nil, []byte("x"), out.Bytes()[:out.Len()-20]} {
		b.snap = bad
		if why, _ := scanAll(); why != "failed" {
			t.Errorf("%q was taken", bad)
		}
	}
	rows := ghostRows(b.list)
	if rows[0].Unit != "db.service" || rows[0].UserUnit || rows[1].Container != "0123456789ab" || rows[2].Unit != "x.service" || !rows[2].UserUnit || rows[3].Unit != "" {
		t.Errorf("rows %+v", rows)
	}
}

func TestGapAddsUp(t *testing.T) {
	for _, c := range []struct{ scanned, used, reserved, ghosts, ghost, other int64 }{
		{60, 100, 5, 30, 30, 10}, {60, 100, 5, 90, 40, 0}, {120, 100, 0, 3, 0, 0},
	} {
		if g := gapOf(c.scanned, c.used, c.reserved, c.ghosts, false); g.Ghost != c.ghost || g.Other != c.other || g.Reserved != c.reserved {
			t.Errorf("%+v: %+v", c, g)
		}
	}
}

func TestGhostsOfTheUser(t *testing.T) {
	f := setup(t, nil)
	f.run = func(_ context.Context, j pkgs.Job) (string, error) {
		if !slices.Equal(j.Argv, []string{"hearthd", "fusha-ghost"}) || !j.Background {
			t.Errorf("job %+v", j)
		}
		return `{"files":[{"pid":9,"name":"x","cgroup":"","path":"/a","bytes":5,"dev":1}],"by_dev":{"1":5}}`, nil
	}
	var g struct{ Items []GhostRow }
	if f.call("GET", "/ghost", "", 200, &g); len(g.Items) != 1 || g.Items[0].PID != 9 {
		t.Errorf("%+v", g)
	}
	f.call("POST", "/ghost", `{"pid":1}`, 400, nil)
}

func TestNightlyScanAndGrowth(t *testing.T) {
	f := setup(t, map[string]int{"code/x/package.json": 1, "code/x/node_modules/a": 3 * mb})
	f.now = time.Date(2026, 12, 1, 2, 0, 0, 0, time.Local)
	day := func() {
		t.Helper()
		if err := f.daily(context.Background()); err != nil {
			t.Fatal(err)
		}
		f.wg.Wait()
	}
	scans := func() (n int) {
		_ = f.cfg.DB.QueryRow(`SELECT count(*) FROM fusha_scans`).Scan(&n)
		return n
	}
	f.now = f.now.Add(2 * time.Hour)
	if day(); scans() != 0 {
		t.Error("scanned without being asked to")
	}
	set := defaults()
	set.Nightly = true
	if err := f.SaveSettings(context.Background(), set); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(-2 * time.Hour)
	if day(); scans() != 0 {
		t.Error("scanned before the hour")
	}
	f.now = f.now.Add(2 * time.Hour)
	day()
	if day(); scans() != 1 {
		t.Errorf("%d scans in one night", scans())
	}
	put(t, f.home+"/code/x/node_modules/b", 5*mb)
	f.now = f.now.AddDate(0, 0, 3)
	day()
	var g Growth
	f.call("GET", "/growth?days=30", "", 200, &g)
	if len(g.Days) != 2 || g.Days[0].Bytes != 960 || g.Mount != f.home {
		t.Errorf("days %+v", g)
	}
	if len(g.Grew) != 1 || g.Grew[0].Category != "artifact" || g.Grew[0].Bytes < 5*mb || g.Grew[0].Now < 8*mb {
		t.Errorf("grew %+v", g.Grew)
	}
	for _, q := range []string{"", "?days=0", "?days=401", "?days=5&mount=/etc"} {
		f.call("GET", "/growth"+q, "", 400, nil)
	}
}

func TestGrewPicksTheWeek(t *testing.T) {
	days := map[string]map[string]int64{}
	for i, d := range []string{"2026-11-01", "2026-11-20", "2026-11-25"} {
		days[d] = map[string]int64{"cache": int64(i) * 10 * mb}
	}
	if g := fmt.Sprint(grew(days)); g != "[{cache 10000000 20000000}]" {
		t.Error(g)
	}
	delete(days, "2026-11-20")
	if g := fmt.Sprint(grew(days)); g != "[{cache 20000000 20000000}]" {
		t.Error(g)
	}
	delete(days, "2026-11-01")
	if g := grew(days); len(g) != 0 {
		t.Error(g)
	}
}

func TestKeepsSnapshots(t *testing.T) {
	for _, name := range []string{"", "mnt/.snapshots/1", "mnt/timeshift-btrfs/x", "etc/timeshift/timeshift.json"} {
		dir := t.TempDir()
		if name != "" {
			put(t, filepath.Join(dir, name), 1)
		}
		if got := keepsSnapshots(filepath.Join(dir, "mnt"), filepath.Join(dir, "etc")); got != (name != "") {
			t.Errorf("%q: %v", name, got)
		}
	}
}
