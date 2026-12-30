package fusha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/discovery"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

// helper is a broker that notes its calls and does the work of two.
type helper struct {
	f     *fixture
	calls []string
	err   error

	engine func(h *helper, method, params string, out any) error
}

func (h *helper) Stream(context.Context, string, any, func(json.RawMessage) error) error {
	return errors.New("not here")
}

func (h *helper) Call(_ context.Context, method string, params, out any) error {
	b, _ := json.Marshal(params)
	if strings.HasPrefix(method, "docker.") || method == "stack.status" {
		if h.engine == nil {
			return &broker.Error{Code: broker.CodeNoDocker, Message: "no Docker"}
		}
		return h.engine(h, method, string(b), out)
	}
	h.calls = append(h.calls, method+" "+string(b))
	if h.err != nil {
		return h.err
	}
	if method == "space.apt_clean" {
		_ = os.Remove(filepath.Join(h.f.cfg.Archives, "a.deb")) // #nosec G703 -- a test's own folder
	}
	return nil
}

// littered is a scanned home on a system with something of everything.
func littered(t *testing.T) (*fixture, *helper) {
	t.Helper()
	f := setup(t, map[string]int{"Videos/a.txt": 10})
	h := &helper{f: f}
	sys := t.TempDir()
	f.cfg.Broker = h
	f.cfg.Archives, f.cfg.Journal, f.cfg.Cores = filepath.Join(sys, "archives"), filepath.Join(sys, "journal"), filepath.Join(sys, "cores")
	put(t, filepath.Join(f.cfg.Archives, "a.deb"), mb)
	put(t, filepath.Join(f.cfg.Archives, "lock"), mb)
	for name, days := range map[string]int{"system@1.journal": 30, "system@2.journal": 10, "system.journal": 0} {
		aged(t, filepath.Join(f.cfg.Journal, "0123", name), 80*mb, days)
	}
	aged(t, filepath.Join(f.cfg.Cores, "core.old"), mb, 9)
	aged(t, filepath.Join(f.cfg.Cores, "core.new"), mb, 5)
	trash := filepath.Join(f.home, ".local/share/Trash")
	for name, days := range map[string]int{"old.bin": 40, "new.bin": 5} {
		put(t, filepath.Join(trash, "files", name), mb)
		put(t, filepath.Join(trash, "info", name+".trashinfo"), 1)
		text := "[Trash Info]\nPath=/x\nDeletionDate=" + f.now.AddDate(0, 0, -days).Format("2006-01-02T15:04:05") + "\n"
		if err := os.WriteFile(filepath.Join(trash, "info", name+".trashinfo"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	unused := []discovery.Unused{
		{Manager: "flatpak", ID: "user/runtime/org.old.Platform/x86_64/23", Name: "org.old.Platform 23", Bytes: 5 * mb},
		{Manager: "snap", ID: "firefox", Revision: "41", Name: "firefox 130 (41)", Bytes: 4 * mb},
	}
	f.cfg.Unused = func(context.Context) []discovery.Unused { return slices.Clone(unused) }
	f.cfg.RemoveUnused = func(_ context.Context, u discovery.Unused) error {
		h.calls = append(h.calls, "remove "+u.Manager+" "+u.ID+" "+u.Revision)
		i := slices.IndexFunc(unused, func(x discovery.Unused) bool { return x.ID == u.ID && x.Revision == u.Revision })
		if i < 0 {
			return pkgs.ErrNeeded
		}
		unused = slices.Delete(unused, i, i+1)
		return nil
	}
	set := defaults()
	set.JournalMB = 100
	if err := f.SaveSettings(context.Background(), set); err != nil {
		t.Fatal(err)
	}
	f.scan()
	return f, h
}

func aged(t *testing.T, path string, size, days int) {
	t.Helper()
	put(t, path, size)
	at := time.Now().Add(-time.Duration(days)*24*time.Hour - time.Hour)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) junkOf() map[string]Finding {
	f.t.Helper()
	items, err := f.Findings(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]Finding{}
	for _, x := range items {
		if x.Group == "system" {
			out[x.Category] = x
		}
	}
	return out
}

func TestSystemFindings(t *testing.T) {
	f, _ := littered(t)
	got := f.junkOf()
	for cat, want := range map[string]struct {
		label, command string
		least, most    int64
		tick           bool
	}{
		"apt":      {"redownload", "apt-get clean", mb, mb + 8192, true},
		"journal":  {"permanent", "journalctl --vacuum-size=100M", 160 * mb, 160*mb + 8192, false}, // the open file stays
		"coredump": {"permanent", "", mb, mb + 8192, false},
		"flatpak":  {"redownload", "flatpak uninstall runtime/org.old.Platform/x86_64/23", 5 * mb, 5 * mb, false},
		"snap":     {"redownload", "snap remove firefox --revision=41", 4 * mb, 4 * mb, false},
		"trash":    {"permanent", "", mb, mb + 8192, false},
	} {
		x, ok := got[cat]
		if !ok || x.Label != want.label || x.Command != want.command || x.Bytes < want.least || x.Bytes > want.most || x.Preselect != want.tick || x.Readonly {
			t.Errorf("%s: %+v", cat, x)
		}
	}
	var sum Summary
	f.call("GET", "/summary", "", 200, &sum)
	if sum.Trash == nil || sum.Trash.Count != 2 || sum.Trash.Old != 1 || sum.Trash.Oldest == "" {
		t.Errorf("trash %+v", sum.Trash)
	}
	f.call("POST", "/keep", fmt.Sprintf(`{"finding":%d}`, got["apt"].ID), 404, nil)

	// Settings change what is offered at once.
	f.call("PUT", "/settings", `{"journal_days":20,"core_days":30,"trash_days":3650,"apt_mode":"autoclean","exclude":[]}`, 200, nil)
	got = f.junkOf()
	if j := got["journal"]; j.Command != "journalctl --vacuum-time=20d" || j.Bytes > 80*mb+8192 {
		t.Errorf("journal %+v", j)
	}
	if a := got["apt"]; a.Command != "apt-get autoclean" || !a.Upto {
		t.Errorf("apt %+v", a)
	}
	for _, cat := range []string{"coredump", "trash"} {
		if _, ok := got[cat]; ok {
			t.Errorf("%s is still offered", cat)
		}
	}
	for _, bad := range []string{`{"journal_mb":99}`, `{"journal_mb":4097}`, `{"journal_days":6}`, `{"journal_days":3651}`, `{"core_days":0}`, `{"trash_days":-1}`, `{"trash_days":3651}`, `{"apt_mode":"purge"}`} {
		f.call("PUT", "/settings", bad, 400, nil)
	}
}

func TestSystemPlan(t *testing.T) {
	f, h := littered(t)
	got := f.junkOf()
	var ids []int64
	for _, x := range got {
		ids = append(ids, x.ID)
	}
	p := f.plan("hold", 200, ids...)
	var order []string
	for _, st := range p.Steps {
		order = append(order, st.Method)
	}
	if !slices.Equal(order, []string{"trash", "package", "package", "broker", "broker", "broker"}) || p.Confirm != "delete" || p.Later != 0 || len(h.calls) != 0 {
		t.Fatalf("%v %+v %v", order, p, h.calls)
	}
	f.call("POST", fmt.Sprintf("/plans/%d/execute", p.ID), `{"token":"`+p.Token+`","confirm":""}`, 400, nil)
	f.execute(p, 200)
	if o := f.ops(); len(o.Past) != 1 || o.Past[0].Status != "done" || o.Past[0].Freed != p.Now || len(o.Held) != 0 {
		t.Fatalf("%+v", o)
	}
	for _, want := range []string{`space.apt_clean {"mode":"clean"}`, `space.journal_vacuum {"max_size_mb":100}`, `space.coredump_clean {"older_than_days":7}`, "remove flatpak user/runtime/org.old.Platform/x86_64/23 ", "remove snap firefox 41"} {
		if !slices.Contains(h.calls, want) {
			t.Errorf("%q was not called: %q", want, h.calls)
		}
	}
	files := filepath.Join(f.home, ".local/share/Trash/files")
	if exists(filepath.Join(files, "old.bin")) || !exists(filepath.Join(files, "new.bin")) {
		t.Error("the wrong items left the trash")
	}
	now := f.junkOf()
	for _, cat := range []string{"apt", "trash", "flatpak", "snap"} {
		if _, ok := now[cat]; ok {
			t.Errorf("%s is still listed", cat)
		}
	}
	if _, ok := now["journal"]; !ok { // the stand-in deleted nothing
		t.Error("what is still there is no longer listed")
	}
	var log int
	if err := f.cfg.DB.QueryRow(`SELECT count(*) FROM audit_log WHERE action LIKE 'fusha.%' AND target LIKE 'system.%' AND result = 'ok'`).Scan(&log); err != nil || log != 6 {
		t.Errorf("%d audit entries, %v", log, err)
	}
}

// What was previewed is what runs: a new setting asks for a new preview.
func TestSystemPlanAfterASettingChanged(t *testing.T) {
	f, h := littered(t)
	p := f.plan("hold", 200, f.junkOf()["journal"].ID)
	f.call("PUT", "/settings", `{"journal_mb":101}`, 200, nil)
	f.execute(p, 409)
	if len(h.calls) != 0 {
		t.Errorf("%v", h.calls)
	}
}

// A refused password stops the plan, and the page can say so.
func TestSystemPlanRefused(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&broker.Error{Code: broker.CodeUnauthorized, Message: "no"}, "denied"},
		{&broker.Error{Code: broker.CodeConflict, Message: "apt is running"}, "in_use"},
		{fmt.Errorf("x: %w", broker.ErrUnavailable), "no_broker"},
		{errors.New("other"), "error"},
	} {
		f, h := littered(t)
		h.err = c.err
		got := f.junkOf()
		p := f.plan("hold", 200, got["apt"].ID, got["coredump"].ID)
		f.execute(p, 200)
		o := f.ops().Past[0]
		if o.Status != "failed" || len(h.calls) != 1 || o.Freed != 0 || o.Steps[0].Error != c.want || o.Steps[1].Status != "skipped" {
			t.Errorf("%s: %+v %v", c.want, o, h.calls)
		}
	}
}

// What Fusha holds in the trash is not the old trash the user empties.
func TestEmptyLeavesWhatIsHeld(t *testing.T) {
	f, found := cleanable(t)
	f.execute(f.plan("hold", 200, found["big.mkv"].ID), 200)
	f.now = f.now.AddDate(0, 0, 1)
	f.call("PUT", "/settings", `{"trash_days":0,"large_mb":10}`, 200, nil)
	if x, ok := f.junkOf()["trash"]; ok {
		t.Fatalf("offered %+v", x)
	}
	other := filepath.Join(f.home, ".local/share/Trash/files/other")
	put(t, other, mb)
	if err := f.lookAgain(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := f.plan("hold", 200, f.junkOf()["trash"].ID)
	f.execute(p, 200)
	if exists(other) || len(f.ops().Held) != 1 || !exists(filepath.Join(f.home, ".local/share/Trash/files/big.mkv")) {
		t.Errorf("%+v", f.ops())
	}
}

func FuzzErrand(f *testing.F) {
	for _, s := range []string{"system.apt?mode=clean", "system.journal?max_size_mb=500", "system.journal?max_age_days=7", "system.coredump?older_than_days=7", "system.trash?before=1", "system.flatpak?id=user%2Fruntime%2Fa", "system.snap?id=a&revision=1", "system.apt?mode=%zz", "node.npm-cache"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		e, ok := errandOf(s)
		if ok && (!isJunk(s) || e.method != "broker" && e.method != "package" && e.method != "trash" || e.method == "broker" && !strings.HasPrefix(e.call, "space.")) {
			t.Fatalf("%q is %+v", s, e)
		}
	})
}
