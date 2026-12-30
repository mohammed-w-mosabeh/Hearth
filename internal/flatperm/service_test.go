package flatperm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// fakeBus is a permission store and a documents portal in memory.
type fakeBus struct {
	perms map[string]map[string][]string // table/id, app
	docs  map[string]document
	fail  bool

	noDocs bool // the documents portal does not start
	asked  int
}

func (b *fakeBus) Close() error { return nil }

func (b *fakeBus) Call(_ context.Context, _ string, _ dbus.ObjectPath, method string, out []any, args ...any) error {
	arg := func(i int) string { s, _ := args[i].(string); return s }
	switch method[strings.LastIndexByte(method, '.')+1:] {
	case "NameHasOwner":
		*out[0].(*bool) = true
	case "Lookup":
		p, ok := b.perms[arg(0)+"/"+arg(1)]
		if !ok {
			return dbus.Error{Name: "org.freedesktop.portal.Error.NotFound"}
		}
		*out[0].(*map[string][]string) = maps.Clone(p)
	case "SetPermission":
		if b.fail {
			return errors.New("no")
		}
		at := arg(0) + "/" + arg(2)
		if b.perms[at] == nil {
			b.perms[at] = map[string][]string{}
		}
		b.perms[at][arg(3)] = args[4].([]string)
	case "DeletePermission":
		if b.fail {
			return errors.New("no")
		}
		delete(b.perms[arg(0)+"/"+arg(1)], arg(2))
	case "List":
		if b.asked++; b.noDocs {
			return dbus.Error{Name: "org.freedesktop.DBus.Error.TimedOut"}
		}
		m := map[string][]byte{}
		for id, d := range b.docs {
			if len(d.apps[arg(0)]) > 0 {
				m[id] = []byte(d.path + "\x00")
			}
		}
		*out[0].(*map[string][]byte) = m
	case "Info":
		d := b.docs[arg(0)]
		*out[0].(*[]byte), *out[1].(*map[string][]string) = []byte(d.path+"\x00"), maps.Clone(d.apps)
	case "RevokePermissions":
		delete(b.docs[arg(0)].apps, arg(1))
	case "GrantPermissions":
		b.docs[arg(0)].apps[arg(1)] = args[2].([]string)
	default:
		return errors.New("unknown " + method)
	}
	return nil
}

type rig struct {
	*Service
	t    *testing.T
	home string
	bus  *fakeBus
	told []string
}

func (r *rig) file(path, content string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// install puts an app into the user's or the system's installation.
func (r *rig) install(where, id, meta string) {
	r.t.Helper()
	dir := filepath.Join(r.c.Data, "flatpak")
	if where == "system" {
		dir = r.c.System
	}
	app := filepath.Join(dir, "app", id)
	r.file(filepath.Join(app, "x86_64/stable/c0/metadata"), "[Application]\nname="+id+"\nruntime=org.x.Platform/x86_64/1\n\n"+meta)
	_ = os.Symlink("x86_64/stable", filepath.Join(app, "current"))
	_ = os.Symlink("c0", filepath.Join(app, "x86_64/stable/active"))
	r.file(filepath.Join(dir, "exports/share/applications", id+".desktop"), "[Desktop Entry]\nName=App <b>"+id+"\n")
}

func (r *rig) mine(id string) string { return filepath.Join(r.c.Mine(), id) }

func (r *rig) view() *View {
	r.t.Helper()
	v, err := r.View(r.t.Context())
	if err != nil {
		r.t.Fatal(err)
	}
	return v
}

func (r *rig) app(id string) App {
	r.t.Helper()
	v := r.view()
	i := slices.IndexFunc(v.Apps, func(a App) bool { return a.ID == id })
	if i < 0 {
		r.t.Fatalf("no %s in %d apps", id, len(v.Apps))
	}
	return v.Apps[i]
}

func newRig(t *testing.T) *rig {
	t.Helper()
	home := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(home, "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := &rig{t: t, home: home, bus: &fakeBus{perms: map[string]map[string][]string{}, docs: map[string]document{}}}
	r.Service = New(Config{
		Reader: Reader{Home: home, Data: filepath.Join(home, ".local/share"), Run: t.TempDir(), System: filepath.Join(home, "sys"), Extra: filepath.Join(home, "etc")},
		DB:     db, Bus: func(context.Context) (Bus, error) { return r.bus, nil }, Exe: "/usr/bin/hearthd", Dir: filepath.Join(home, "work"),
		Run: func(_ context.Context, j pkgs.Job) (string, error) {
			if j.Path != "/usr/bin/hearthd" || len(j.Argv) != 3 || j.Argv[1] != "flatpak-override" {
				t.Errorf("ran %v", j.Argv)
			}
			var out bytes.Buffer
			err := Work(j.Argv[2], &out)
			return out.String(), err
		},
		Notify: func(_ context.Context, summary, body, _ string) { r.told = append(r.told, summary+"|"+body) },
		Log:    slog.New(slog.DiscardHandler), Now: func() time.Time { return time.UnixMilli(1_700_000_000_000) },
	})
	return r
}

func TestSwitchAndUndo(t *testing.T) {
	r := newRig(t)
	const id = "org.itest.Files"
	r.install("system", id, "[Context]\nfilesystems=home;\nshared=network;\n")
	// What a user made with Flatseal or by hand, with odd spacing.
	was := "# mine\n[Context]\nsockets = !x11\n\n\n[Environment]\nTOKEN=abc-secret\n"
	r.file(r.mine(id), was)
	a := r.app("system/" + id)
	if a.Verdict != VerdictNone || !a.Changed || a.Name != "App <b>"+id || a.Runtime != "org.x.Platform/x86_64/1" {
		t.Fatalf("%+v", a)
	}
	if err := r.set(t.Context(), a.ID, "filesystems:home", ModeOff); err != nil {
		t.Fatal(err)
	}
	if err := r.set(t.Context(), a.ID, "shared:network", ModeOff); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.mine(id))
	if !strings.Contains(string(b), "filesystems=!home;") || !strings.Contains(string(b), "shared=!network;") || !strings.Contains(string(b), "# mine\n") || !strings.Contains(string(b), "TOKEN=abc-secret") {
		t.Fatalf("%s", b)
	}
	if st, _ := os.Stat(r.mine(id)); st.Mode().Perm() != 0o600 {
		t.Errorf("the mode became %v", st.Mode())
	}
	if a = r.app(a.ID); a.Verdict != VerdictWell {
		t.Errorf("now %s %v", a.Verdict, a.Doors)
	}
	v := r.view()
	if b, _ := json.Marshal(v); strings.Contains(string(b), "abc-secret") {
		t.Error("a variable is in the answer")
	}
	if len(v.Changes) != 2 || !v.Changes[0].Undo || v.Changes[1].Undo {
		t.Fatalf("only the newest can be undone: %+v", v.Changes)
	}
	if err := r.undo(t.Context(), v.Changes[1].ID); !errors.Is(err, errChanged) {
		t.Errorf("the older one: %v", err)
	}
	for _, c := range v.Changes {
		if err := r.undo(t.Context(), c.ID); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(r.mine(id)); string(b) != was {
		t.Errorf("not the exact file:\n%s", b)
	}
	// A file that was not there is not there again.
	if err := os.Remove(r.mine(id)); err != nil {
		t.Fatal(err)
	}
	if err := r.set(t.Context(), a.ID, "filesystems:home", ModeRead); err != nil {
		t.Fatal(err)
	}
	if a = r.app(a.ID); a.Verdict != VerdictFiles {
		t.Errorf("read only: %s", a.Verdict)
	}
	if err := r.undo(t.Context(), r.view().Changes[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(r.mine(id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file stayed: %v", err)
	}
	// The user's change after ours is never overwritten.
	if err := r.set(t.Context(), a.ID, "filesystems:home", ModeOff); err != nil {
		t.Fatal(err)
	}
	r.file(r.mine(id), "[Context]\nshared=!network;\n")
	if c := r.view().Changes[0]; c.Undo {
		t.Error("a change by hand came after it")
	}
	if l, _ := os.ReadDir(r.c.Mine()); len(l) != 1 {
		t.Errorf("left behind: %v", l)
	}
	if l, _ := os.ReadDir(r.c.Dir); len(l) != 0 {
		t.Errorf("a request stayed: %v", l)
	}
}

func TestRefusals(t *testing.T) {
	r := newRig(t)
	const id = "org.itest.App"
	r.install("user", id, "[Context]\nshared=network;\nsockets=future;\n")
	set := func(app, right, want string) error { return r.set(t.Context(), app, right, want) }
	for _, c := range []struct {
		app, right, want string
		err              error
	}{
		{"user/org.none.App", "shared:network", ModeOff, errNoApp}, {"system/" + id, "shared:network", ModeOff, errNoApp},
		{"user/" + id, "filesystems:/etc/shadow", ModeWrite, errNoRight}, {"user/" + id, "other:sockets=future", ModeOff, errNoRight},
		{"user/" + id, "shared:network", ModeRead, errNoRight}, {"user/" + id, "shared:network", ModeOn, errSame},
	} {
		if err := set(c.app, c.right, c.want); !errors.Is(err, c.err) {
			t.Errorf("%v: %v", c, err)
		}
	}
	// A link, as dotfile managers make them, is left alone.
	real := filepath.Join(r.home, "dots")
	r.file(real, "[Context]\nshared=!network;\n")
	if err := os.MkdirAll(r.c.Mine(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, r.mine(id)); err != nil {
		t.Fatal(err)
	}
	if err := set("user/"+id, "shared:network", ModeOn); !errors.Is(err, errLink) {
		t.Errorf("a link: %v", err)
	}
	if len(r.view().Changes) != 0 {
		t.Error("a change that did not happen is listed")
	}
	_ = os.Remove(r.mine(id))
	// The worker checks again: the file changed since it was planned.
	code, err := write(request{Data: r.c.Data, App: id, Before: nil, After: ptr("[Context]\n")})
	if code != codeOK || err != nil {
		t.Fatal(code, err)
	}
	if code, _ := write(request{Data: r.c.Data, App: id, Before: ptr("other"), After: nil}); code != codeChanged {
		t.Error("a changed file:", code)
	}
	for _, bad := range []string{"../x", "global", ".hidden", "a/b.c", ""} {
		if _, err := write(request{Data: r.c.Data, App: bad, After: ptr("")}); err == nil {
			t.Errorf("wrote %q", bad)
		}
	}
	// A broken override is shown as such, and can still be reset.
	r.file(r.mine(id), "\xff\x00")
	if a := r.app("user/" + id); !a.Broken || len(a.Rights) == 0 {
		t.Errorf("%+v", a)
	}
	if err := set("user/"+id, "shared:network", ModeOff); !errors.Is(err, errFile) {
		t.Errorf("a broken file: %v", err)
	}
}

func ptr(s string) *string { return &s }

func TestDialogsAndReset(t *testing.T) {
	r := newRig(t)
	const id = "org.itest.Call"
	r.install("user", id, "[Context]\nshared=network;\n")
	r.bus.perms["devices/camera"] = map[string][]string{id: {"yes"}, "org.other.App": {"no"}}
	r.bus.perms["location/location"] = map[string][]string{id: {"EXACT", "17"}}
	r.bus.docs["abc1"] = document{id: "abc1", path: "/home/me/<i>secret.pdf", apps: map[string][]string{id: {"read", "write"}}}
	a := r.app("user/" + id)
	if a.Verdict != VerdictWell || len(a.Reach[ReachCamera]) != 1 || a.Reach[ReachCamera][0].Rule != "dialog" || len(a.Reach[ReachLocation]) != 1 || a.Reach[ReachFiles][0].Rule != "given" {
		t.Fatalf("%+v", a)
	}
	for right, want := range map[string]string{"portal:camera": ModeOff, "portal:location": ModeOff, "document:abc1": ModeOff} {
		if err := r.set(t.Context(), a.ID, right, want); err != nil {
			t.Fatal(right, err)
		}
	}
	if got := r.bus.perms["devices/camera"]; got[id][0] != "no" || got["org.other.App"][0] != "no" {
		t.Errorf("%v", got)
	}
	if got := r.bus.perms["location/location"][id]; !slices.Equal(got, []string{"NONE", "1700000000"}) {
		t.Errorf("%v", got)
	}
	if a = r.app(a.ID); len(a.Reach[ReachCamera])+len(a.Reach[ReachLocation])+len(a.Reach[ReachFiles]) != 0 {
		t.Errorf("%+v", a.Reach)
	}
	for _, c := range r.view().Changes {
		if err := r.undo(t.Context(), c.ID); err != nil {
			t.Fatal(c, err)
		}
	}
	if got := r.bus.perms["location/location"][id]; !slices.Equal(got, []string{"EXACT", "17"}) {
		t.Errorf("undone: %v", got)
	}
	if !slices.Contains(r.bus.docs["abc1"].apps[id], "write") {
		t.Error("the file was not given back")
	}
	// Back to the app's defaults takes the file and the answers, as one.
	r.file(r.mine(id), "[Context]\nshared=!network;\n")
	r.bus.fail = true
	if err := r.reset(t.Context(), a.ID); err == nil {
		t.Fatal("the store failed")
	}
	if _, err := os.Stat(r.mine(id)); err != nil {
		t.Error("half of a reset stayed", err)
	}
	r.bus.fail = false
	if err := r.reset(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.mine(id)); err == nil || len(r.bus.perms["devices/camera"][id]) != 0 {
		t.Error("something stayed")
	}
	if err := r.reset(t.Context(), a.ID); !errors.Is(err, errSame) {
		t.Error("nothing left to reset:", err)
	}
	if err := r.undo(t.Context(), r.view().Changes[0].ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(r.mine(id)); string(b) != "[Context]\nshared=!network;\n" || r.bus.perms["devices/camera"][id][0] != "yes" {
		t.Error("the reset was not undone")
	}
}

func TestAnUpdateThatAddsARight(t *testing.T) {
	r := newRig(t)
	const id = "org.itest.Grows"
	r.install("system", id, "[Context]\nshared=network;\nfilesystems=xdg-download:ro;\n")
	if a := r.app("system/" + id); len(a.Gained) != 0 || len(r.told) != 0 {
		t.Fatalf("the first look is no news: %v %v", a.Gained, r.told)
	}
	r.install("system", id, "[Context]\nshared=network;\nfilesystems=xdg-download;\ndevices=all;\n")
	a := r.app("system/" + id)
	if len(a.Gained) != 2 || len(r.told) != 1 || !strings.Contains(r.told[0], "all devices, also the camera") || len(r.Attention()) != 1 {
		t.Fatalf("%v %v", a.Gained, r.told)
	}
	if a = r.app(a.ID); len(a.Gained) != 2 || len(r.told) != 1 {
		t.Errorf("told again, or forgotten: %v %v", a.Gained, r.told)
	}
	// One of them goes again with the next update.
	r.install("system", id, "[Context]\nshared=network;\ndevices=all;\n")
	if a = r.app(a.ID); len(a.Gained) != 1 || a.Gained[0].ID != "devices:all" {
		t.Errorf("%v", a.Gained)
	}
	if err := r.seen(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if a = r.app(a.ID); len(a.Gained) != 0 || len(r.Attention()) != 0 || len(r.told) != 1 {
		t.Errorf("%v %v", a.Gained, r.told)
	}
}

func TestInstallsAndRunning(t *testing.T) {
	r := newRig(t)
	r.install("user", "org.itest.App", "")
	r.install("system", "org.itest.App", "[Context]\nshared=network;\n")
	r.file(filepath.Join(r.c.System, "overrides/global"), "[Context]\ndevices=dri;\n")
	r.file(filepath.Join(r.home, "etc/extra.conf"), "[Installation \"more\"]\nPath="+filepath.Join(r.home, "more")+"\n")
	r.file(filepath.Join(r.home, "more/app/org.itest.Third/current/active/metadata"), "[Application]\nname=org.itest.Third\n")
	r.file(filepath.Join(r.home, "sys/app/org.itest.Gone/x"), "")
	r.file(filepath.Join(r.c.Reader.Run, ".flatpak/1/info"), "[Application]\nname=org.itest.App\n")
	r.file(filepath.Join(r.c.Reader.Run, ".flatpak/1/pid"), "1")
	r.file(filepath.Join(r.c.Reader.Run, ".flatpak/2/info"), "[Application]\nname=org.itest.Third\n")
	r.file(filepath.Join(r.c.Reader.Run, ".flatpak/2/pid"), "999999999")
	v := r.view()
	var got []string
	for _, a := range v.Apps {
		got = append(got, a.ID)
	}
	if !slices.Equal(got, []string{"user/org.itest.App", "system/org.itest.App", "more/org.itest.Third"}) {
		t.Fatal(got)
	}
	// The administrator's overrides count for the administrator's apps only.
	if len(v.Apps[0].Rights) != 0 || len(v.Apps[1].Rights) != 2 || v.Apps[1].Rights[1].From != FromSystem {
		t.Errorf("%+v %+v", v.Apps[0].Rights, v.Apps[1].Rights)
	}
	if !v.Apps[0].Running || v.Apps[2].Running {
		t.Error("running is wrong")
	}
}

func TestWorkRefusesNonsense(t *testing.T) {
	f := filepath.Join(t.TempDir(), "q")
	for _, s := range []string{"", "{", `{"data":"x","app":"a.b"}`} {
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := Work(f, &out); err == nil && lastWord(out.String()) != codeFailed {
			t.Errorf("%q: %q", s, out.String())
		}
	}
	if err := Work(filepath.Join(t.TempDir(), "none"), io.Discard); err == nil {
		t.Error("no request")
	}
}

// A documents portal that cannot start is asked once and then left alone: the
// bus lets each call wait for minutes.
func TestDeadPortal(t *testing.T) {
	r := newRig(t)
	for _, id := range []string{"org.itest.A", "org.itest.B", "org.itest.C"} {
		r.install("system", id, "[Context]\nshared=network;\n")
	}
	r.bus.noDocs = true
	for range 3 {
		if v := r.view(); len(v.Apps) != 3 {
			t.Fatalf("%+v", v.Apps)
		}
	}
	if r.bus.asked != 1 {
		t.Errorf("asked %d times", r.bus.asked)
	}
}

// Of several ways out of the sandbox the worst is named.
func TestWorstReason(t *testing.T) {
	r := newRig(t)
	r.install("system", "org.itest.A", "[Context]\nshared=network;\n")
	reg := actions.NewRegistry(nil)
	r.RegisterActions(reg)
	w := httptest.NewRecorder()
	q := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"target":"system/org.itest.A","params":{"right":"filesystems:home","want":"rw"},"preview":true}`))
	q.SetPathValue("kind", "flatperm")
	q.SetPathValue("action", "set")
	reg.Handle(w, q)
	if b := w.Body.String(); !strings.Contains(b, `"detail":"files-write"`) || !strings.Contains(b, `"destructive"`) {
		t.Error(b)
	}
}
