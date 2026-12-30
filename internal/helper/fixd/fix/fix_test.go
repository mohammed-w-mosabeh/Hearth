package fix

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/recipes"
)

// machine is a made-up system in a folder, with a System that does to it
// what the real units would.
type machine struct {
	t        *testing.T
	root     string
	state    string
	origin   string
	deps     map[string][]string // package: what apt adds with it
	needed   map[string]string   // package: a later one that needs it
	removes  []string            // what installing anything would remove
	started  []string
	fail     string // unit that fails
	crash    string // unit during which the helper dies
	running  func() // the unit that outlived the helper
	aptLines []string
}

const status = `Package: base-files
Status: install ok installed

Package: old-config
Status: deinstall ok config-files

`

func newMachine(t *testing.T) *machine {
	t.Helper()
	m := &machine{t: t, root: t.TempDir(), state: t.TempDir(), origin: "Debian", deps: map[string][]string{}, needed: map[string]string{}}
	for name, content := range map[string]string{
		"etc/os-release":                         "ID=debian\nVERSION_ID=\"13\"\n",
		"proc/sys/kernel/osrelease":              "6.12.48+deb13-amd64\n",
		"proc/sys/kernel/random/boot_id":         "boot-1\n",
		"sys/class/dmi/id/sys_vendor":            "LENOVO\n",
		"sys/class/dmi/id/product_name":          "82XX\n",
		"sys/power/mem_sleep":                    "[s2idle] deep\n",
		"sys/class/leds/kbd/brightness":          "0\n",
		"etc/modprobe.d/local.conf":              "blacklist pcspkr\n",
		"etc/libinput/local-overrides.quirks":    "[Mine]\nMatchName=x\nAttrEventCode=-BTN_RIGHT\n",
		"etc/systemd/system/x.service":           "",
		"usr/share/wireplumber/wireplumber.conf": "wireplumber.profiles = {\n}\n",
		"var/lib/dpkg/status":                    status,
	} {
		m.write(name, content)
	}
	return m
}

func (m *machine) write(name, content string) {
	m.t.Helper()
	p := filepath.Join(m.root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { // #nosec G301 -- a made-up system
		m.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil { // #nosec G306 G703 -- as above
		m.t.Fatal(err)
	}
}

func (m *machine) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(m.root, name)) // #nosec G304 -- as above
	return string(b)
}

func (m *machine) packages() map[string]string {
	out := map[string]string{}
	name := ""
	for l := range strings.Lines(m.read("var/lib/dpkg/status")) {
		if v, ok := strings.CutPrefix(l, "Package: "); ok {
			name = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(l, "Status: "); ok {
			out[name] = strings.TrimSpace(v)
		}
	}
	return out
}

func (m *machine) setPackages(p map[string]string) {
	s := ""
	for _, n := range slices.Sorted(maps.Keys(p)) {
		s += "Package: " + n + "\nStatus: " + p[n] + "\n\n"
	}
	m.write("var/lib/dpkg/status", s)
}

func (m *machine) Settle(context.Context) error {
	if f := m.running; f != nil {
		m.running = nil
		f()
	}
	return nil
}

func (m *machine) Start(ctx context.Context, unit string) error {
	m.started = append(m.started, unit)
	if unit == m.crash {
		// The helper dies; the unit goes on and ends some time later.
		m.crash = ""
		m.running = func() { _ = m.Start(ctx, unit) }
		panic("killed")
	}
	if m.running != nil {
		return nil // systemctl start only joins what runs
	}
	switch unit {
	case unitGrub, unitGrubOnce, unitGrubClear, unitSdboot, unitSdbootOnce:
		if unit != m.fail {
			m.startBoot(unit)
		}
	case unitSysfs:
		b, err := os.ReadFile(filepath.Join(m.state, "sysfs.conf"))
		if err != nil {
			return err
		}
		for l := range strings.Lines(string(b)) {
			w := strings.Fields(l)
			v := w[6] + "\n"
			if w[1] == "/sys/power/mem_sleep" {
				v = strings.Replace("s2idle deep\n", w[6], "["+w[6]+"]", 1)
			}
			m.write(w[1][1:], v)
		}
	case unitApt:
		b, err := os.ReadFile(filepath.Join(m.state, "apt.args"))
		if err != nil {
			return err
		}
		line := strings.TrimSpace(string(b))
		m.aptLines = append(m.aptLines, line)
		p := m.packages()
		verb := ""
		for _, w := range strings.Fields(line) {
			switch {
			case w == "install" || w == "purge" || w == "remove":
				verb = w
			case verb == "" || strings.HasPrefix(w, "-"):
			case verb == "install":
				for _, n := range append([]string{w}, m.deps[w]...) {
					p[n] = "install ok installed"
				}
			case verb == "purge":
				delete(p, w)
			case verb == "remove":
				p[w] = "deinstall ok config-files"
			}
		}
		m.setPackages(p)
	}
	if unit == m.fail {
		return errors.New("failed")
	}
	return nil
}

func (m *machine) Candidate(context.Context, string) (string, error) { return m.origin, nil }

func (m *machine) Simulate(_ context.Context, verb string, pkgs ...string) (install, remove []string, err error) {
	for _, n := range pkgs {
		if verb == "install" {
			install = append(append(install, n), m.deps[n]...)
			remove = m.removes
			continue
		}
		remove = append(remove, n)
		if by := m.needed[n]; by != "" {
			remove = append(remove, by)
		}
	}
	return install, remove, nil
}

// snapshot is every path with its mode and content's hash.
func (m *machine) snapshot() map[string]string {
	m.t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(m.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		h := ""
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p) // #nosec G304 G122 -- a tree of this test
			if err != nil {
				return err
			}
			s := sha256.Sum256(b)
			h = hex.EncodeToString(s[:])
		}
		out[strings.TrimPrefix(p, m.root)] = fi.Mode().String() + " " + h
		return nil
	})
	if err != nil {
		m.t.Fatal(err)
	}
	return out
}

func (m *machine) same(before map[string]string, what string) {
	m.t.Helper()
	after := m.snapshot()
	for p, v := range before {
		if after[p] != v {
			m.t.Errorf("%s: %s was %q, is %q", what, p, v, after[p])
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			m.t.Errorf("%s: %s is left behind", what, p)
		}
	}
}

func (m *machine) engine(files ...string) *Engine {
	shipped := fstest.MapFS{}
	for _, f := range files {
		r, err := Parse([]byte(f))
		if err != nil {
			m.t.Fatal(err)
		}
		shipped[r.ID+".json"] = &fstest.MapFile{Data: []byte(f), Mode: 0o644}
	}
	return &Engine{Root: m.root, State: m.state, Sys: m, Shipped: shipped, Local: fstest.MapFS{},
		Probe: func(context.Context, string) (proto.RunProbeResult, error) {
			return proto.RunProbeResult{Status: proto.StatusPass}, nil
		}}
}

func recipe(id, steps string) string {
	return fmt.Sprintf(`{"id":%q,"version":1,"title":"T","symptom":{"probe":"touchpad","finding":"touchpad_other_bus"},"risk":"system","takes":"now","steps":[%s],"verify_probe":"touchpad","sources":["x"]}`, id, steps)
}

// steps has one recipe per step type, and one with several.
var steps = map[string]string{
	"package":  `{"package_install":{"name":"fprintd"}}`,
	"modprobe": `{"modprobe_option":{"module":"psmouse","options":"synaptics_intertouch=1"}}`,
	"hwdb":     `{"hwdb_entry":{"match":"evdev:atkbd:dmi:bvn*:bvr*:bd*:svnLENOVO*:pn*:*","keys":{"f8":"brightnessup"}}}`,
	"udev":     `{"udev_rule":{"match":{"SUBSYSTEM":"input","ATTRS{name}":"Touch*"},"set":{"ENV{LIBINPUT_IGNORE_DEVICE}":"1"}}}`,
	"quirk":    `{"libinput_quirk":{"match":{"MatchName":"*Touchpad*"},"set":{"AttrEventCode":"-BTN_RIGHT"}}}`,
	"audio":    `{"audio_config":{"match":{"node.name":"~alsa_input.*"},"set":{"api.alsa.headroom":"1024"}}}`,
	"sysfs":    `{"sysfs_setting":{"path":"/sys/power/mem_sleep","value":"deep"}}`,
	"service":  `{"service_dropin":{"unit":"iio-sensor-proxy.service","set":{"Service.Restart":"on-failure","Unit.After":"systemd-udev-settle.service"}}}`,
}

func many() string {
	return strings.Join([]string{steps["package"], steps["modprobe"], steps["hwdb"], steps["udev"], steps["quirk"], steps["quirk"], steps["audio"], steps["sysfs"], steps["service"]}, ",")
}

func apply(t *testing.T, e *Engine, id string) proto.FixResult {
	t.Helper()
	dry, err := e.DryRun(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Blocked != "" {
		t.Fatalf("blocked: %s %s", dry.Blocked, dry.Detail)
	}
	res, err := e.Apply(t.Context(), id, dry.Plan)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TestApplyAndRevert is the phase's acceptance check: every step type
// leaves each path byte-identical after its undo.
func TestApplyAndRevert(t *testing.T) {
	all := maps.Clone(steps)
	all["many"] = many()
	for name, s := range all {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			m.deps["fprintd"] = []string{"libfprint-2-2"}
			e := m.engine(recipe("fix-"+name, s))
			before := m.snapshot()
			if _, err := e.DryRun(t.Context(), "fix-"+name); err != nil {
				t.Fatal(err)
			}
			m.same(before, "dry run")
			if len(m.started) != 0 {
				t.Fatalf("a dry run started %v", m.started)
			}
			res := apply(t, e, "fix-"+name)
			if res.Fix.State != proto.FixVerified {
				t.Fatalf("state %s: %s", res.Fix.State, res.Fix.Error)
			}
			if maps.Equal(before, m.snapshot()) {
				t.Fatal("nothing changed")
			}
			res, err := e.Revert(t.Context(), res.Fix.ID)
			if err != nil || res.Fix.State != proto.FixReverted {
				t.Fatalf("revert: %v %+v", err, res.Fix)
			}
			m.same(before, "revert")
			if _, err := e.Revert(t.Context(), res.Fix.ID); err == nil {
				t.Error("reverted twice")
			}
		})
	}
}

func TestFilesAreWhatTheySay(t *testing.T) {
	m := newMachine(t)
	e := m.engine(recipe("fix-many", many()))
	apply(t, e, "fix-many")
	for name, want := range map[string]string{
		"etc/modprobe.d/hearth-tabib-fix-many.conf":                                "\noptions psmouse synaptics_intertouch=1\n",
		"etc/udev/hwdb.d/hearth-tabib-fix-many.hwdb":                               "\nevdev:atkbd:dmi:bvn*:bvr*:bd*:svnLENOVO*:pn*:*\n KEYBOARD_KEY_f8=brightnessup\n",
		"etc/udev/rules.d/90-hearth-tabib-fix-many.rules":                          "\nATTRS{name}==\"Touch*\", SUBSYSTEM==\"input\", ENV{LIBINPUT_IGNORE_DEVICE}=\"1\"\n",
		"etc/libinput/local-overrides.quirks":                                      "[Mine]\nMatchName=x\nAttrEventCode=-BTN_RIGHT\n# hearth-tabib begin fix-many\n[Hearth Tabib fix-many 1]\nMatchName=*Touchpad*\nAttrEventCode=-BTN_RIGHT\n",
		"etc/tmpfiles.d/hearth-tabib-fix-many.conf":                                "\nw /sys/power/mem_sleep - - - - deep\n",
		"sys/power/mem_sleep":                                                      "s2idle [deep]",
		"etc/systemd/system/iio-sensor-proxy.service.d/hearth-tabib-fix-many.conf": "\n[Service]\nRestart=on-failure\n[Unit]\nAfter=systemd-udev-settle.service\n",
	} {
		if got := m.read(name); !strings.Contains(got, want) {
			t.Errorf("%s:\n%s\nwant it to have\n%s", name, got, want)
		}
	}
	files, _ := filepath.Glob(filepath.Join(m.root, "etc/wireplumber/wireplumber.conf.d/hearth-tabib-*"))
	if len(files) != 1 {
		t.Fatalf("audio files: %v", files)
	}
	want := []string{unitApt, unitSysfs, unitInitramfs, unitHwdb, unitUdev, daemonReload}
	if !slices.Equal(m.started, want) {
		t.Errorf("started %v, want %v", m.started, want)
	}
}

// TestFailureUndoesAll lets each unit fail in turn, and the helper die in
// each in turn.
func TestFailureUndoesAll(t *testing.T) {
	for _, u := range []string{unitApt, unitSysfs, unitInitramfs, unitHwdb, unitUdev, daemonReload} {
		t.Run("fail "+u, func(t *testing.T) {
			m := newMachine(t)
			e := m.engine(recipe("fix-many", many()))
			before := m.snapshot()
			dry, err := e.DryRun(t.Context(), "fix-many")
			if err != nil {
				t.Fatal(err)
			}
			m.fail = u
			res, err := e.Apply(t.Context(), "fix-many", dry.Plan)
			if err != nil || res.Fix.State != proto.FixFailed || res.Fix.Error == "" {
				t.Fatalf("%v %+v", err, res.Fix)
			}
			m.fail = ""
			// The unit failed in the undo too, so that is still open.
			if res.Fix.RevertedAt == "" {
				if res, err = e.Revert(t.Context(), res.Fix.ID); err != nil || res.Fix.State != proto.FixReverted {
					t.Fatalf("%v %+v", err, res.Fix)
				}
			}
			m.same(before, "after the failure")
		})
		t.Run("killed in "+u, func(t *testing.T) {
			m := newMachine(t)
			e := m.engine(recipe("fix-many", many()))
			before := m.snapshot()
			dry, err := e.DryRun(t.Context(), "fix-many")
			if err != nil {
				t.Fatal(err)
			}
			m.crash = u
			func() {
				defer func() {
					if recover() == nil {
						t.Fatal("did not die")
					}
				}()
				_, _ = e.Apply(t.Context(), "fix-many", dry.Plan)
			}()
			list, err := e.Fixes(t.Context()) // the next start of the helper
			if err != nil || len(list.Fixes) != 1 || list.Fixes[0].State != proto.FixFailed || !strings.Contains(list.Fixes[0].Error, "interrupted") {
				t.Fatalf("%v %+v", err, list)
			}
			m.same(before, "after the restart")
			if dry, err = e.DryRun(t.Context(), "fix-many"); err != nil || dry.Blocked != "" {
				t.Errorf("cannot be tried again: %v %s", err, dry.Blocked)
			}
		})
	}
}

func TestBlocked(t *testing.T) {
	pkg, quirk := recipe("fix-pkg", steps["package"]), recipe("fix-quirk", steps["quirk"])
	for _, c := range []struct {
		name, recipe, want string
		prepare            func(m *machine)
	}{
		{"foreign", pkg, "package_foreign", func(m *machine) { m.origin = "Someone" }},
		{"absent", pkg, "package_unavailable", func(m *machine) { m.origin = "" }},
		{"removes", pkg, "package_removes", func(m *machine) { m.removes = []string{"gnome"} }},
		{"installed", pkg, "nothing_to_do", func(m *machine) { m.setPackages(map[string]string{"fprintd": "install ok installed"}) }},
		{"taken path", recipe("fix-mod", steps["modprobe"]), "path_exists", func(m *machine) { m.write("etc/modprobe.d/hearth-tabib-fix-mod.conf", "mine\n") }},
		{"symlink", quirk, "path_unusable", func(m *machine) {
			p := filepath.Join(m.root, "etc/libinput/local-overrides.quirks")
			_ = os.Remove(p)
			if err := os.Symlink("../os-release", p); err != nil {
				t.Fatal(err)
			}
		}},
		{"no setting", recipe("fix-sys", `{"sysfs_setting":{"path":"/sys/class/leds/none/brightness","value":"1"}}`), "setting_missing", func(*machine) {}},
		{"old wireplumber", recipe("fix-audio", steps["audio"]), "needs_newer", func(m *machine) { m.write("usr/share/wireplumber/wireplumber.conf", "context.modules = [ ]\n") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newMachine(t)
			c.prepare(m)
			e := m.engine(c.recipe)
			before := m.snapshot()
			r, _ := Parse([]byte(c.recipe))
			dry, err := e.DryRun(t.Context(), r.ID)
			if err != nil || dry.Blocked != c.want {
				t.Fatalf("%v, blocked %q, want %q", err, dry.Blocked, c.want)
			}
			if _, err := e.Apply(t.Context(), r.ID, dry.Plan); err == nil {
				t.Error("applied though blocked")
			}
			m.same(before, "blocked")
		})
	}
}

func TestPlanMustBeTheOneShown(t *testing.T) {
	m := newMachine(t)
	e := m.engine(recipe("fix-sys", steps["sysfs"]))
	dry, err := e.DryRun(t.Context(), "fix-sys")
	if err != nil {
		t.Fatal(err)
	}
	m.write("sys/power/mem_sleep", "s2idle [shallow] deep\n")
	if _, err := e.Apply(t.Context(), "fix-sys", dry.Plan); err == nil || !strings.Contains(err.Error(), "plan_changed") {
		t.Fatalf("got %v", err)
	}
}

// TestUndoRespectsLaterEdits: what someone changed since is kept, in place
// for a shared file, else in the backups.
func TestUndoRespectsLaterEdits(t *testing.T) {
	m := newMachine(t)
	e := m.engine(recipe("fix-two", steps["quirk"]+","+steps["modprobe"]))
	id := apply(t, e, "fix-two").Fix.ID
	quirks := "etc/libinput/local-overrides.quirks"
	m.write(quirks, m.read(quirks)+"[Later]\nMatchName=y\n")
	m.write("etc/modprobe.d/hearth-tabib-fix-two.conf", "edited\n")
	if res, err := e.Revert(t.Context(), id); err != nil || res.Fix.State != proto.FixReverted {
		t.Fatalf("%v %+v", err, res.Fix)
	}
	if got, want := m.read(quirks), "[Mine]\nMatchName=x\nAttrEventCode=-BTN_RIGHT\n[Later]\nMatchName=y\n"; got != want {
		t.Errorf("quirks are %q", got)
	}
	if _, err := os.Stat(filepath.Join(m.root, "etc/modprobe.d/hearth-tabib-fix-two.conf")); err == nil {
		t.Error("the edited drop-in is still there")
	}
	if b, err := os.ReadFile(filepath.Join(m.state, "backups", sum([]byte("edited\n")))); err != nil || string(b) != "edited\n" {
		t.Errorf("the edit was not kept: %v", err)
	}
}

func TestTwoFixesInOneFile(t *testing.T) {
	for _, first := range []int{0, 1} {
		m := newMachine(t)
		e := m.engine(recipe("fix-aaa", steps["quirk"]), recipe("fix-bbb", steps["quirk"]))
		before := m.snapshot()
		ids := []int64{apply(t, e, "fix-aaa").Fix.ID, apply(t, e, "fix-bbb").Fix.ID}
		for _, i := range []int{first, 1 - first} {
			if res, err := e.Revert(t.Context(), ids[i]); err != nil || res.Fix.State != proto.FixReverted {
				t.Fatalf("%v %+v", err, res.Fix)
			}
		}
		m.same(before, fmt.Sprintf("undone from %d", first))
	}
}

func TestPackagesInUseStay(t *testing.T) {
	m := newMachine(t)
	m.deps["fprintd"] = []string{"old-config"}
	e := m.engine(recipe("fix-pkg", steps["package"]))
	before := m.snapshot()
	id := apply(t, e, "fix-pkg").Fix.ID
	m.needed["fprintd"] = "libpam-fprintd"
	res, err := e.Revert(t.Context(), id)
	if err != nil || res.Fix.State != proto.FixFailed || !strings.Contains(res.Fix.Error, "libpam-fprintd") {
		t.Fatalf("%v %+v", err, res.Fix)
	}
	if m.packages()["fprintd"] != "install ok installed" {
		t.Error("removed though needed")
	}
	delete(m.needed, "fprintd")
	if res, err = e.Revert(t.Context(), id); err != nil || res.Fix.State != proto.FixReverted {
		t.Fatalf("second try: %v %+v", err, res.Fix)
	}
	m.same(before, "revert") // old-config is back to its left configuration
}

func TestVerify(t *testing.T) {
	m := newMachine(t)
	e := m.engine(strings.Replace(recipe("fix-mod", steps["modprobe"]), `"takes":"now"`, `"takes":"reboot"`, 1))
	found := []proto.Finding{{Code: "touchpad_other_bus", Level: proto.LevelInfo}}
	e.Probe = func(context.Context, string) (proto.RunProbeResult, error) {
		return proto.RunProbeResult{Status: proto.StatusPass, Evidence: proto.Evidence{Findings: found}}, nil
	}
	fix := apply(t, e, "fix-mod").Fix
	if fix.State != proto.FixApplied {
		t.Fatalf("state %s", fix.State)
	}
	if _, err := e.Verify(t.Context(), fix.ID, nil); err == nil || !strings.Contains(err.Error(), "needs_reboot") {
		t.Fatalf("got %v", err)
	}
	m.write("proc/sys/kernel/random/boot_id", "boot-2\n")
	if list, err := e.Fixes(t.Context()); err != nil || !list.Fixes[0].Rebooted {
		t.Errorf("%v %+v", err, list)
	}
	yes := true
	if _, err := e.Verify(t.Context(), fix.ID, &yes); err == nil {
		t.Error("hearthd could claim the outcome of the helper's own probe")
	}
	if res, err := e.Verify(t.Context(), fix.ID, nil); err != nil || res.Fix.State != proto.FixApplied {
		t.Fatalf("the symptom is still there: %v %+v", err, res.Fix)
	}
	found = nil
	if res, err := e.Verify(t.Context(), fix.ID, nil); err != nil || res.Fix.State != proto.FixVerified {
		t.Fatalf("%v %+v", err, res.Fix)
	}
}

func TestDamagedRestorePointStopsNothing(t *testing.T) {
	m := newMachine(t)
	e := m.engine(recipe("fix-mod", steps["modprobe"]))
	before := m.snapshot()
	apply(t, e, "fix-mod")
	if err := os.WriteFile(filepath.Join(m.state, "restore", "7.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := e.Fixes(t.Context())
	if err != nil || len(list.Fixes) != 2 || list.Fixes[0].Error != "the restore point is damaged" {
		t.Fatalf("%v %+v", err, list)
	}
	done, err := e.RevertAll(t.Context())
	if err != nil || len(done) != 1 || done[0].State != proto.FixReverted {
		t.Fatalf("%v %+v", err, done)
	}
	m.same(before, "revert-all")
	if id := apply(t, e, "fix-mod").Fix.ID; id != 8 {
		t.Errorf("the next fix is %d", id)
	}
}

func TestRestorePointComesFirst(t *testing.T) {
	m := newMachine(t)
	e := m.engine(recipe("fix-mod", steps["modprobe"]))
	dry, err := e.DryRun(t.Context(), "fix-mod")
	if err != nil {
		t.Fatal(err)
	}
	// A state folder that cannot hold it: nothing may change.
	if err := os.WriteFile(filepath.Join(m.state, "restore"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	before := m.snapshot()
	if _, err := e.Apply(t.Context(), "fix-mod", dry.Plan); err == nil {
		t.Error("applied without a restore point")
	}
	m.same(before, "no restore point")
}

// --- recipes -----------------------------------------------------------------

func TestShippedRecipes(t *testing.T) {
	all, _, err := load(recipes.FS, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 10 {
		t.Fatalf("only %d recipes", len(all))
	}
}

func TestLocalRecipes(t *testing.T) {
	m := newMachine(t)
	e := m.engine(recipe("fix-mod", steps["modprobe"]))
	e.Local = nil
	m.write(LocalRecipes+"/own.json", recipe("fix-own", steps["udev"]))
	m.write(LocalRecipes+"/bad.json", recipe("fix-bad", `{"run":"rm -rf /"}`))
	m.write(LocalRecipes+"/open.json", recipe("fix-open", steps["udev"]))
	if err := os.Chmod(filepath.Join(m.root, LocalRecipes, "open.json"), 0o666); err != nil { // #nosec G302 -- the point of the test
		t.Fatal(err)
	}
	got, err := e.Recipes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Recipes) != 2 || len(got.Bad) != 2 || !got.Recipes[1].Local || got.Recipes[0].Local {
		t.Errorf("%+v", got)
	}
}

func TestRefusedSteps(t *testing.T) {
	for _, s := range []string{
		`{"run":"id"}`, `{}`,
		`{"package_install":{"name":"a b"}}`, `{"package_install":{"name":"-o"}}`, `{"package_install":{"name":"gnome-"}}`, `{"package_install":{"name":"x=1"}}`,
		`{"modprobe_option":{"module":"x","options":"a=1\ninstall x /bin/sh"}}`,
		`{"modprobe_option":{"module":"x /bin/sh","options":"a=1"}}`,
		`{"modprobe_option":{"module":"firmware_class","options":"path=/tmp"}}`,
		`{"udev_rule":{"match":{"SUBSYSTEM":"input"},"set":{"RUN+":"/bin/sh"}}}`,
		`{"udev_rule":{"match":{"SUBSYSTEM":"input"},"set":{"PROGRAM":"/bin/sh"}}}`,
		`{"udev_rule":{"match":{"SUBSYSTEM":"input\", RUN+=\"x"},"set":{"ENV{ID_INPUT}":"1"}}}`,
		`{"udev_rule":{"match":{"SUBSYSTEM":"input"},"set":{"ENV{ID_INPUT}":"$(x)"}}}`,
		`{"udev_rule":{"match":{"SUBSYSTEM":"input"},"set":{"ENV{SYSTEMD_WANTS}":"x.service"}}}`,
		`{"hwdb_entry":{"match":"evdev:atkbd:*\n X=1","keys":{"f8":"up"}}}`,
		`{"hwdb_entry":{"match":"usb:*","keys":{"f8":"up"}}}`,
		`{"libinput_quirk":{"match":{"MatchName":"x"},"set":{"AttrX":"1\n[Y]"}}}`,
		`{"audio_config":{"match":{"node.name":"x\" } ]"},"set":{"api.alsa.headroom":"1"}}}`,
		`{"audio_config":{"match":{"node.name":"x"},"set":{"libpipewire.module":"1"}}}`,
		`{"sysfs_setting":{"path":"/etc/passwd","value":"1"}}`,
		`{"sysfs_setting":{"path":"/sys/class/leds/../brightness","value":"1"}}`,
		`{"sysfs_setting":{"path":"/sys/module/../parameters/x","value":"1"}}`,
		`{"sysfs_setting":{"path":"/sys/module/kernel/parameters/x","value":"1"}}`,
		`{"sysfs_setting":{"path":"/sys/power/mem_sleep","value":"a b"}}`,
		`{"service_dropin":{"unit":"x.service","set":{"Service.ExecStart":"/bin/sh"}}}`,
		`{"service_dropin":{"unit":"x.service","set":{"Service.Environment":"A=1"}}}`,
		`{"service_dropin":{"unit":"hearthd.service","set":{"Service.Restart":"no"}}}`,
		`{"service_dropin":{"unit":"../x.service","set":{"Service.Restart":"no"}}}`,
		`{"kernel_param":{"param":"init=/bin/sh"}}`, `{"kernel_param":{"param":"a b"}}`, `{"kernel_param":{"param":"quiet"}}`,
		steps["udev"][:len(steps["udev"])-1] + `,"package_install":{"name":"abc"}}`,
	} {
		if _, err := Parse([]byte(recipe("fix-bad", s))); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	for _, r := range []string{
		strings.Replace(recipe("fix-x", steps["udev"]), `"id":"fix-x"`, `"id":"../x"`, 1),
		strings.Replace(recipe("fix-x", steps["udev"]), `"version":1`, `"version":0`, 1),
		strings.Replace(recipe("fix-x", steps["udev"]), `"sources":["x"]`, `"sources":[]`, 1),
		strings.Replace(recipe("fix-x", steps["udev"]), `"version":1`, `"version":1,"extra":1`, 1),
		recipe("fix-x", steps["udev"]) + "{}",
	} {
		if _, err := Parse([]byte(r)); err == nil {
			t.Errorf("accepted %s", r)
		}
	}
}

func TestMatch(t *testing.T) {
	h := Host{DMI: map[string]string{"sys_vendor": "LENOVO", "product_name": "82XX"}, Kernel: "6.12.48+deb13-amd64", Distro: "debian", DistroVer: "13"}
	for _, c := range []struct {
		m    Match
		want bool
	}{
		{Match{}, true},
		{Match{DMI: map[string]string{"sys_vendor": "LENOVO", "product_name": "82*"}}, true},
		{Match{DMI: map[string]string{"product_name": "83*"}}, false},
		{Match{DMI: map[string]string{"board_name": "?*"}}, false},
		{Match{Kernel: ">=6.1 <6.13"}, true},
		{Match{Kernel: ">=6.12.49"}, false},
		{Match{Kernel: "=6.12"}, true},
		{Match{Kernel: "<6.9"}, false},
		{Match{Distro: "debian>=12"}, true},
		{Match{Distro: "debian>=14"}, false},
		{Match{Distro: "ubuntu"}, false},
	} {
		if got := (&Recipe{Match: c.m}).Fits(h); got != c.want {
			t.Errorf("%+v: %v", c.m, got)
		}
	}
	h.DistroVer = "" // testing and unstable name no version
	if (&Recipe{Match: Match{Distro: "debian>=12"}}).Fits(h) {
		t.Error("a release without a number fits a range")
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(recipe("fix-many", many())))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := Parse(b)
		if err != nil {
			return
		}
		for _, x := range r.work().files {
			if !strings.HasPrefix(x.path, "etc/") || strings.Contains(x.path, "..") || !strings.Contains(x.path, "hearth-tabib-") {
				t.Fatalf("writes %q", x.path)
			}
			if strings.ContainsAny(x.content, "\x00\r") || strings.Contains(x.content, "RUN") && strings.HasSuffix(x.path, ".rules") {
				t.Fatalf("content %q", x.content)
			}
		}
	})
}

// --- apt ---------------------------------------------------------------------

const aptSources = `Package files:
 100 /var/lib/dpkg/status
     release a=now
 500 https://download.docker.com/linux/debian trixie/stable amd64 Packages
     release o=Docker,a=trixie,l=Docker CE,c=stable,b=amd64
     origin download.docker.com
 500 http://deb.debian.org/debian trixie/main amd64 Packages
     release v=13.1,o=Debian,a=stable,n=trixie,l=Debian,c=main,b=amd64
     origin deb.debian.org
Pinned packages:
`

func TestOrigin(t *testing.T) {
	policy := func(candidate, table string) string {
		return "x:\n  Installed: (none)\n  Candidate: " + candidate + "\n  Version table:\n" + table
	}
	deb, docker := "        500 http://deb.debian.org/debian trixie/main amd64 Packages\n", "        500 https://download.docker.com/linux/debian trixie/stable amd64 Packages\n"
	for _, c := range []struct{ name, policy, want string }{
		{"debian", policy("1.0", "     1.0 500\n"+deb), "Debian"},
		{"docker wins", policy("2.0", "     2.0 500\n"+docker+"     1.0 500\n"+deb), "Docker"},
		{"installed", policy("1.0", " *** 1.0 500\n"+deb+"        100 /var/lib/dpkg/status\n"), "Debian"},
		{"both have it", policy("1.0", "     1.0 500\n"+docker+deb), "several"},
		{"only installed", policy("1.0", " *** 1.0 100\n        100 /var/lib/dpkg/status\n"), "unknown"},
		{"none", policy("(none)", ""), ""},
		{"unknown name", "", ""},
	} {
		if got := origin(c.policy, aptSources); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestParseSimulation(t *testing.T) {
	in, out := parseSimulation("NOTE: x\nRemv old [1.0]\nInst libfoo:amd64 (1.0 Debian:13/stable [amd64])\nInst foo [1] (2 X [all])\nConf foo (2 X [all])\nPurg bar [2]\n")
	if !slices.Equal(in, []string{"libfoo", "foo"}) || !slices.Equal(out, []string{"old", "bar"}) {
		t.Errorf("%v %v", in, out)
	}
}
