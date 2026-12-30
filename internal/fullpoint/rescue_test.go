package fullpoint

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
)

func TestMenu(t *testing.T) {
	b := machine(t)
	if e, err := b.Machine.MenuEntry(b.Store); err != nil || e != "" {
		t.Errorf("an entry while they are off: %q %v", e, err)
	}
	setup(t, b)
	e, err := b.Machine.MenuEntry(b.Store)
	must(t, err)
	for _, want := range []string{"--id hearth-rescue {", "search --no-floppy --fs-uuid --set=root a", "/boot/vmlinuz-6.12.9 root=UUID=a ro " + RescueInit + " panic=30\n", "/boot/initrd.img-6.12.9"} {
		if !strings.Contains(e, want) {
			t.Errorf("%q is not in\n%s", want, e)
		}
	}
	if strings.Contains(e, "quiet") || strings.Contains(e, "splash") {
		t.Errorf("the start would be silent:\n%s", e)
	}
	cfg := filepath.Join(b.root, "boot/grub/grub.cfg")
	if b.Machine.InMenu() {
		t.Error("in the menu before it was written")
	}
	must(t, os.WriteFile(cfg, []byte(grubMenu+e), 0o600))
	if !b.Machine.InMenu() {
		t.Error("not in the menu")
	}
	// GRUB must forget the choice, or the machine would start it for ever.
	if r, _ := b.Machine.PreviousKernel(); r != "" {
		t.Errorf("%s could never be left again", r)
	}
	must(t, os.WriteFile(cfg, []byte("set next_entry=\n"+grubMenu+e), 0o600))
	r, entry := b.Machine.PreviousKernel()
	if b.Machine.Restartable() && (r != "6.12.6" || entry != "gnulinux-advanced-a>gnulinux-6.12.6-advanced-a") {
		t.Errorf("%s %s", r, entry)
	}
}

func TestCard(t *testing.T) {
	b := machine(t)
	tree(t, b.root, map[string]string{"etc/os-release": "NAME=x\nPRETTY_NAME=\"Debian \x1b[31m13\"\n", "etc/shadow": "root:!*:1::::::\nme:$y$secret:1::::::\n", "sys/class/dmi/id/sys_vendor": "ACME\n", "sys/class/dmi/id/product_name": "Book 5\n"})
	c := b.Machine.Card("/home/hearth-points")
	if c.System != "Debian [31m13" || c.Model != "ACME Book 5" || !c.RootLocked || !c.Hidden || c.UEFI || c.Beside != "/home/hearth-points/hearth-rescue" {
		t.Errorf("%+v", c)
	}
	must(t, os.WriteFile(filepath.Join(b.root, "etc/shadow"), []byte("root:$y$hash:1::::::\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(b.root, "boot/grub/grub.cfg"), []byte("  set timeout=0\n  set timeout_style=menu\n  set timeout=5\n"), 0o600))
	c = b.Machine.Card("")
	if c.RootLocked || c.Hidden || c.Seconds != 5 {
		t.Errorf("%+v", c)
	}
	if out, _ := json.Marshal(c); strings.Contains(string(out), "hash") {
		t.Error("the card holds a password's hash")
	}
}

// The package files of light points follow to the large disk, and back.
func TestDebs(t *testing.T) {
	b := machine(t)
	name := strings.Repeat("a", 64) + ".deb"
	local, far := filepath.Join(b.Store.Dir, "debs"), filepath.Join(b.home, placeDir, "debs")
	tree(t, b.Store.Dir, map[string]string{"debs/" + name: "package", "debs/other": "not ours"})
	setup(t, b)
	if c, err := os.ReadFile(filepath.Join(far, name)); err != nil || string(c) != "package" { // #nosec G304 -- a file this test made
		t.Errorf("not moved: %q %v", c, err)
	}
	if _, err := os.Stat(filepath.Join(local, name)); !errors.Is(err, fs.ErrNotExist) {
		t.Error("it is there twice")
	}
	if _, err := os.Stat(filepath.Join(local, "other")); err != nil {
		t.Error("something else was moved")
	}
	if to, err := os.Readlink(filepath.Join(b.Store.Dir, "place")); err != nil || !strings.HasSuffix(to, placeDir+"/debs") {
		t.Errorf("%q %v", to, err)
	}
	// Moved to the system's own disk they come back, and the link goes.
	back := machine(t)
	tree(t, back.Store.Dir, map[string]string{"debs/" + name: "package"})
	must(t, back.Setup(t.Context(), Settings{On: true, Keep: 2, Place: rootID})) // no link was ever made
	must(t, back.Setup(t.Context(), Settings{On: true, Keep: 2, Place: homeID}))
	must(t, back.Setup(t.Context(), Settings{On: true, Keep: 2, Place: rootID}))
	if c, err := os.ReadFile(filepath.Join(back.Store.Dir, "debs", name)); err != nil || string(c) != "package" { // #nosec G304 -- a file this test made
		t.Errorf("not back: %q %v", c, err)
	}
	if _, err := os.Lstat(filepath.Join(back.Store.Dir, "place")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the link stayed")
	}
	// Adopt: the program beside the points knows them without root's list.
	p, err := b.Make(t.Context(), Request{Trigger: points.ByHand})
	must(t, err)
	other := Open(t.TempDir())
	if n := other.Adopt(filepath.Join(b.home, placeDir)); n != 1 {
		t.Errorf("%d points", n)
	}
	if l, err := other.List(); err != nil || len(l) != 1 || l[0].ID != p.ID || !other.Settings().On {
		t.Errorf("%+v %v", l, err)
	}
	if n := other.Adopt(filepath.Join(b.home, placeDir)); n != 0 {
		t.Error("adopted twice")
	}
}

// The broker's side: bad params never get as far as the password, one job at
// a time, and what the units say is passed on.
func TestBroker(t *testing.T) {
	st := Open(t.TempDir())
	started := []string{}
	due := Done{OK: true}
	s := &Service{Store: st, Log: slog.New(slog.DiscardHandler), InMenu: func() bool { return true },
		Mount:  func(context.Context, bool) error { return nil },
		Light:  func(context.Context, []string) (string, error) { return "", nil },
		Lights: func() ([]points.Point, error) { return nil, nil },
		Record: func(context.Context, string) string { return "" }}
	s.Start = func(_ context.Context, unit string) error {
		started = append(started, unit)
		return errors.Join(st.Put(map[string]string{PlanUnit: readyFile, JobUnit: doneFile, RestoreUnit: outcomeFile}[unit], due))
	}
	methods := map[string]broker.Method{}
	for _, m := range s.Methods() {
		methods[m.Name] = m
		if m.Action != "" && m.Check == nil {
			t.Errorf("%s asks for the password before it looks at the params", m.Name)
		}
	}
	id, hash := "20261223T100000Z-abcdef", strings.Repeat("a", 64)
	for _, c := range [][2]string{
		{"restore.full.setup", `{"on":true,"auto":true,"keep":0}`},
		{"restore.full.setup", `{"on":true,"auto":true,"keep":5,"place":"/dev/sda"}`},
		{"restore.full.setup", `{"on":true,"auto":true,"keep":5,"binds":{"../etc":true}}`},
		{"restore.full.setup", `{"on":true,"auto":true,"keep":5,"path":"/x"}`},
		{"restore.full.create", `{"trigger":"update"}`},
		{"restore.full.auto", `{"trigger":"manual"}`},
		{"restore.full.auto", `{"trigger":"update","packages":["a b"]}`},
		{"restore.full.rollback", `{"id":"` + id + `","hash":"x"}`},
		{"restore.full.rollback", `{"id":"../x","hash":"` + hash + `"}`},
		{"restore.full.preview", `{"id":""}`},
		{"restore.full.delete", `{"id":"/etc"}`},
		{"restore.full.pin", `{"id":"x","on":true}`},
		{"restore.full.ready", `{"place":"a/b"}`},
	} {
		m := methods[c[0]]
		var err error
		if m.Check != nil {
			err = m.Check(t.Context(), json.RawMessage(c[1]))
		} else {
			_, err = m.Handle(t.Context(), broker.Caller{}, json.RawMessage(c[1]))
		}
		var e *broker.Error
		if !errors.As(err, &e) || e.Code != broker.CodeBadParams {
			t.Errorf("%v: %v", c, err)
		}
	}
	if len(started) > 0 {
		t.Fatalf("started %q", started)
	}
	// The ID of a point that is gone raises no password dialog.
	for name, params := range map[string]string{"restore.full.rollback": `{"id":"` + id + `","hash":"` + hash + `"}`, "restore.full.delete": `{"id":"` + id + `"}`, "restore.full.pin": `{"id":"` + id + `","on":true}`} {
		m := methods[name]
		var e *broker.Error
		if err := m.Check(t.Context(), json.RawMessage(params)); !m.ConflictFirst || !errors.As(err, &e) || e.Code != broker.CodeNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := os.MkdirAll(filepath.Join(st.Dir, pointsDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := st.save(&Point{ID: id}); err != nil {
		t.Fatal(err)
	}
	if m := methods["restore.full.rollback"]; m.Action != points.ActionRollback {
		t.Errorf("a rollback asks for %s", m.Action)
	}
	call := func(name, params string) (any, error) {
		return methods[name].Handle(t.Context(), broker.Caller{}, json.RawMessage(params))
	}
	// Off: nothing is made by itself.
	if v, err := call("restore.full.auto", `{"trigger":"update","packages":["libc6:amd64"]}`); err != nil || len(started) > 0 {
		t.Errorf("%v %v %q", v, err, started)
	}
	due = Done{Error: "space"}
	if _, err := call("restore.full.create", `{"trigger":"manual"}`); err == nil || !strings.Contains(err.Error(), "full") {
		t.Errorf("%v", err)
	}
	due = Done{OK: true, Outcome: &Outcome{Error: NoModules}}
	if v, err := call("restore.full.rollback", `{"id":"`+id+`","hash":"`+hash+`"}`); err != nil || v.(*Outcome).Error != NoModules {
		t.Errorf("%+v %v", v, err)
	}
	s.mu.Lock()
	if _, err := call("restore.full.preview", `{"id":"`+id+`"}`); err == nil {
		t.Error("two at a time")
	}
	s.mu.Unlock()
	if v, err := call("restore.full.list", ""); err != nil || !v.(*List).Menu {
		t.Errorf("%+v %v", v, err)
	}
}
