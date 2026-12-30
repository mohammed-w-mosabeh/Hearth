package fix

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/mohammed-w-mosabeh/hearth/internal/grubcfg"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

const (
	running = "6.12.48+deb13-amd64"
	older   = "6.12.41+deb13-amd64"
	param   = "acpi_backlight=native"
)

func bootRecipe(p string) string {
	return `{"id":"boot-fix","version":1,"title":"T","symptom":{"probe":"touchpad","finding":"touchpad_other_bus"},"risk":"boot","takes":"reboot",` +
		`"steps":[{"kernel_param":{"param":"` + p + `"}}],"verify_probe":"touchpad","sources":["x"]}`
}

// grubMenu is what Debian's update-grub writes, shortened.
func grubMenu(options, custom string) string {
	entry := func(indent, title, id, kernel, more string) string {
		return indent + "menuentry '" + title + "' --class debian --class gnu-linux $menuentry_id_option '" + id + "' {\n" +
			indent + "\tload_video\n" + indent + "\tsavedefault\n" +
			indent + "\tif [ x$grub_platform = xxen ]; then insmod xzio; insmod lzopio; fi\n" +
			indent + "\tlinux\t/boot/vmlinuz-" + kernel + " root=UUID=u ro " + more + "\n" +
			indent + "\tinitrd\t/boot/initrd.img-" + kernel + "\n" + indent + "}\n"
	}
	return "if [ \"${next_entry}\" ] ; then\n   set default=\"${next_entry}\"\n   set next_entry=\n   save_env next_entry\n   set boot_once=true\nelse\n   set default=\"0\"\nfi\n" +
		"function load_video {\n  if [ x$feature_all_video_module = xy ]; then\n    insmod all_video\n  fi\n}\n" +
		entry("", "Debian GNU/Linux", "gnulinux-simple-u", running, options) +
		"submenu 'Advanced options for Debian' $menuentry_id_option 'gnulinux-advanced-u' {\n" +
		entry("\t", "Debian, with Linux "+running, "gnulinux-"+running+"-advanced-u", running, options) +
		entry("\t", "Debian (recovery mode)", "gnulinux-"+running+"-recovery-u", running, "single") +
		entry("\t", "Debian, with Linux "+older, "gnulinux-"+older+"-advanced-u", older, options) +
		"}\n### BEGIN /etc/grub.d/42 ###\n" + custom
}

// regenGrub does what update-grub would with the files that are there.
func (m *machine) regenGrub() {
	options := "quiet"
	files, _ := filepath.Glob(filepath.Join(m.root, "etc/default/grub.d/*.cfg"))
	for _, f := range files {
		b, _ := os.ReadFile(f) // #nosec G304 -- a tree of this test
		_, v, _ := strings.Cut(string(b), "$GRUB_CMDLINE_LINUX_DEFAULT ")
		v, _, _ = strings.Cut(v, `"`)
		options += " " + v
	}
	custom := ""
	if b, err := os.ReadFile(filepath.Join(m.root, grubScript)); err == nil {
		custom = strings.SplitN(string(b), "\n", 5)[4] // tail -n +5
	}
	m.write(grubCfg, grubMenu(options, custom))
}

func (m *machine) efivar(name, v string) {
	b := []byte{7, 0, 0, 0}
	for _, u := range append(utf16.Encode([]rune(v)), 0) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	m.write(efivars+name+loaderGUID, string(b))
}

// startBoot plays the units of boot.go.
func (m *machine) startBoot(unit string) {
	entry := ""
	if b, err := os.ReadFile(filepath.Join(m.state, "boot.args")); err == nil {
		entry = strings.TrimSpace(strings.TrimPrefix(string(b), "ENTRY="))
	}
	switch unit {
	case unitGrub:
		m.regenGrub()
	case unitGrubOnce:
		m.write(grubEnv, "# GRUB Environment Block\nnext_entry="+entry+"\n####")
	case unitGrubClear:
		m.write(grubEnv, "# GRUB Environment Block\n####")
	case unitSdbootOnce:
		m.efivar("LoaderEntryOneShot", entry)
	case unitSdboot:
		options := "root=UUID=u quiet"
		if b, err := os.ReadFile(filepath.Join(m.root, "etc/kernel/install.d/95-hearth-tabib-boot-fix.install")); err == nil {
			_, v, _ := strings.Cut(string(b), "/& ")
			v, _, _ = strings.Cut(v, "/")
			options += " " + v
		}
		m.write("boot/efi/loader/entries/id-"+running+".conf", sdEntry(running, options))
	}
}

func sdEntry(kernel, options string) string {
	return "title      Debian\nversion    " + kernel + "\nsort-key   debian\noptions    " + options + "\nlinux      /id/" + kernel + "/linux\ninitrd     /id/" + kernel + "/initrd\n"
}

func grubMachine(t *testing.T) *machine {
	m := newMachine(t)
	m.write("usr/sbin/update-grub", "")
	m.write("etc/grub.d/00_header", "")
	m.write("etc/default/grub", "")
	m.write("proc/cmdline", "BOOT_IMAGE=/boot/vmlinuz root=UUID=u ro quiet\n")
	m.write("proc/self/mountinfo", "22 1 259:2 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p2 rw\n30 22 259:1 / /boot/efi rw - vfat /dev/nvme0n1p1 rw\n")
	m.write("sys/dev/block/259:2/partition", "2\n")
	m.write(grubEnv, "# GRUB Environment Block\n####")
	m.regenGrub()
	return m
}

func sdMachine(t *testing.T) *machine {
	m := newMachine(t)
	m.write("usr/bin/kernel-install", "")
	m.write("etc/kernel/cmdline", "root=UUID=u quiet\n")
	m.write("etc/kernel/install.d/x", "")
	m.write("proc/cmdline", "root=UUID=u quiet\n")
	m.efivar("LoaderInfo", "systemd-boot 257.8-1")
	m.efivar("LoaderEntrySelected", "id-"+running+".conf")
	m.efivar("LoaderEntryOneShot", "")
	m.write("boot/efi/loader/entries/id-"+older+".conf", sdEntry(older, "root=UUID=u quiet"))
	m.startBoot(unitSdboot)
	return m
}

// reboot starts the machine again, in the entry chosen once or the usual.
// broken: that one start never gets as far as Linux, so the one after counts.
func (m *machine) reboot(id string, broken bool) {
	next := ""
	for l := range strings.Lines(m.read(grubEnv)) {
		if v, ok := strings.CutPrefix(l, "next_entry="); ok {
			next = strings.TrimSpace(v)
		}
	}
	trial := next == trialID
	if m.has("sys/firmware/efi/efivars/LoaderInfo" + loaderGUID) {
		b := m.read(efivars + "LoaderEntryOneShot" + loaderGUID)
		trial = len(b) > 6
		m.efivar("LoaderEntryOneShot", "")
	} else {
		m.write(grubEnv, "# GRUB Environment Block\n####")
	}
	m.write("proc/sys/kernel/random/boot_id", id+"\n")
	cmd := "root=UUID=u quiet"
	if trial && !broken {
		cmd += " " + param + restartOnPanic
	}
	m.write("proc/cmdline", cmd+"\n")
}

func (m *machine) has(name string) bool {
	_, err := os.Stat(filepath.Join(m.root, name))
	return err == nil
}

func applyBootFix(t *testing.T, e *Engine) proto.Fix {
	t.Helper()
	dry, err := e.DryRun(t.Context(), "boot-fix")
	if err != nil || dry.Blocked != "" {
		t.Fatalf("dry run: %v %s %s", err, dry.Blocked, dry.Detail)
	}
	if _, err := e.Apply(t.Context(), "boot-fix", dry.Plan); err == nil || !strings.Contains(err.Error(), "not_authorized") {
		t.Fatalf("without the password: %v", err)
	}
	res, err := e.Apply(WithConsent(t.Context()), "boot-fix", dry.Plan)
	if err != nil || res.Fix.State != proto.FixTrial {
		t.Fatalf("apply: %v %+v", err, res.Fix)
	}
	return res.Fix
}

func loaders() map[string]func(*testing.T) *machine {
	return map[string]func(*testing.T) *machine{"grub": grubMachine, "sdboot": sdMachine}
}

// volatile are the files a restart changes.
func (m *machine) steady() map[string]string {
	s := m.snapshot()
	for _, n := range []string{"/proc/cmdline", "/proc/sys/kernel/random/boot_id"} {
		delete(s, n)
	}
	return s
}

func (m *machine) sameBut(before map[string]string, what string) {
	m.t.Helper()
	after := m.steady()
	for p, v := range before {
		if after[p] != v {
			m.t.Errorf("%s: %s changed", what, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			m.t.Errorf("%s: %s is left behind", what, p)
		}
	}
}

func TestTrialThatWorksIsKept(t *testing.T) {
	for name, machine := range loaders() {
		t.Run(name, func(t *testing.T) {
			m := machine(t)
			e := m.engine(bootRecipe(param))
			before := m.steady()
			f := applyBootFix(t, e)
			for _, p := range f.Paths[1:] {
				if m.has(p) {
					t.Fatalf("%s is there before the trial", p)
				}
			}
			if _, err := e.Verify(t.Context(), f.ID, nil); err == nil || !strings.Contains(err.Error(), "needs_reboot") {
				t.Fatalf("verify before the restart: %v", err)
			}
			if d, err := e.DryRun(t.Context(), "boot-fix"); err != nil || d.Blocked != "trial_pending" {
				t.Fatalf("again: %v %s", err, d.Blocked)
			}
			m.reboot("boot-2", false)
			res, err := e.Verify(t.Context(), f.ID, nil)
			if err != nil || res.Fix.State != proto.FixVerified {
				t.Fatalf("verify: %v %+v", err, res.Fix)
			}
			if m.has(f.Paths[0]) || !m.has(f.Paths[1]) {
				t.Error("the trial entry should be gone and the drop-in there")
			}
			m.reboot("boot-3", false)
			if fs, err := e.Fixes(t.Context()); err != nil || fs.Fixes[0].State != proto.FixVerified {
				t.Fatalf("later: %v %+v", err, fs)
			}
			if res, err := e.Revert(t.Context(), f.ID); err != nil || res.Fix.State != proto.FixReverted {
				t.Fatalf("revert: %v %+v", err, res.Fix)
			}
			m.sameBut(before, "revert")
		})
	}
}

func TestTrialThatFailsLeavesNothing(t *testing.T) {
	for name, machine := range loaders() {
		t.Run(name, func(t *testing.T) {
			m := machine(t)
			e := m.engine(bootRecipe(param))
			before := m.steady()
			applyBootFix(t, e)
			m.reboot("boot-2", true)
			fs, err := e.Fixes(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			// Fixes reads the list after the trial was taken back.
			if f := fs.Fixes[0]; f.State != proto.FixFailed || f.RevertedAt == "" || f.Error != trialLost {
				t.Fatalf("%+v", f)
			}
			m.sameBut(before, "a failed trial")
		})
	}
}

func TestTrialUndoneBeforeTheRestart(t *testing.T) {
	for name, machine := range loaders() {
		t.Run(name, func(t *testing.T) {
			m := machine(t)
			e := m.engine(bootRecipe(param))
			before := m.steady()
			f := applyBootFix(t, e)
			if res, err := e.Revert(t.Context(), f.ID); err != nil || res.Fix.State != proto.FixReverted {
				t.Fatalf("revert: %v %+v", err, res.Fix)
			}
			m.sameBut(before, "revert")
		})
	}
}

func TestTrialThatDoesNotHelpIsNotKept(t *testing.T) {
	m := grubMachine(t)
	e := m.engine(bootRecipe(param))
	f := applyBootFix(t, e)
	m.reboot("boot-2", false)
	e.Probe = func(context.Context, string) (proto.RunProbeResult, error) {
		return proto.RunProbeResult{Status: proto.StatusFail, Evidence: proto.Evidence{Findings: []proto.Finding{{Level: proto.LevelFail, Code: "touchpad_other_bus"}}}}, nil
	}
	res, err := e.Verify(t.Context(), f.ID, nil)
	if err != nil || res.Fix.State != proto.FixTrial || m.has(f.Paths[1]) {
		t.Fatalf("%v %+v", err, res.Fix)
	}
	// Neither when the symptom is gone but something else broke.
	e.Probe = func(context.Context, string) (proto.RunProbeResult, error) {
		return proto.RunProbeResult{Status: proto.StatusFail, Evidence: proto.Evidence{Findings: []proto.Finding{{Level: proto.LevelFail, Code: "touchpad_missing"}}}}, nil
	}
	if res, err = e.Verify(t.Context(), f.ID, nil); err != nil || res.Fix.State != proto.FixTrial {
		t.Fatalf("another failure: %v %+v", err, res.Fix)
	}
}

// A menu that does not keep what it had is put back at once.
func TestUnexpectedMenu(t *testing.T) {
	m := grubMachine(t)
	e := m.engine(bootRecipe(param))
	f := applyBootFix(t, e)
	m.reboot("boot-2", false)
	before := m.read(grubCfg)
	m.fail = unitGrub
	res, err := e.Verify(t.Context(), f.ID, nil)
	if err != nil || res.Fix.State != proto.FixFailed || m.read(grubCfg) != before || m.has(f.Paths[1]) {
		t.Fatalf("%v %+v", err, res.Fix)
	}
}

func TestBootBlocked(t *testing.T) {
	for _, c := range []struct {
		name, param, want string
		change            func(m *machine)
	}{
		{"already", param, "already_set " + param, func(m *machine) { m.write("proc/cmdline", "quiet "+param+"\n") }},
		{"lvm", param, "boot_unsafe dm", func(m *machine) { m.write("sys/dev/block/259:2/dm/name", "x") }},
		{"raid partition", param, "boot_unsafe md", func(m *machine) { m.write("sys/dev/block/md/x", "x") }},
		{"btrfs", param, "boot_unsafe btrfs", func(m *machine) { m.write("proc/self/mountinfo", "22 1 0:22 /@ / rw - btrfs /dev/sda1 rw\n") }},
		{"no loader", param, "boot_unsupported", func(m *machine) { _ = os.Remove(filepath.Join(m.root, grubCfg)) }},
		{"old menu", param, "boot_unsupported", func(m *machine) { m.write(grubCfg, strings.Replace(m.read(grubCfg), grubcfg.Forgets, "", 1)) }},
		{"another kernel", param, "boot_unsupported", func(m *machine) { m.write("proc/sys/kernel/osrelease", "7.0-own\n") }},
		{"no deep", "mem_sleep_default=deep", "no_effect /sys/power/mem_sleep", func(m *machine) { m.write("sys/power/mem_sleep", "[s2idle]\n") }},
		{"file there", param, "path_exists /" + grubScript, func(m *machine) { m.write(grubScript, "x") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := grubMachine(t)
			c.change(m)
			d, err := m.engine(bootRecipe(c.param)).DryRun(t.Context(), "boot-fix")
			if err != nil || strings.TrimSpace(d.Blocked+" "+d.Detail) != c.want {
				t.Fatalf("%v: %q %q", err, d.Blocked, d.Detail)
			}
		})
	}
	m := sdMachine(t)
	_ = os.Remove(filepath.Join(m.root, "etc/kernel/cmdline"))
	if d, err := m.engine(bootRecipe(param)).DryRun(t.Context(), "boot-fix"); err != nil || d.Blocked != "boot_no_cmdline" {
		t.Fatalf("%v %q", err, d.Blocked)
	}
}

func TestStartKernelOnce(t *testing.T) {
	m := grubMachine(t)
	e := m.engine(bootRecipe(param))
	ok := WithConsent(t.Context())
	if _, err := e.StartOnce(t.Context(), older); err == nil {
		t.Fatal("without the password")
	}
	if _, err := e.StartOnce(ok, "5.0-gone"); err == nil || !strings.Contains(err.Error(), "kernel_gone") {
		t.Fatalf("a kernel that is gone: %v", err)
	}
	if _, err := e.StartOnce(ok, older); err != nil {
		t.Fatal(err)
	}
	if want := "next_entry=gnulinux-advanced-u>gnulinux-" + older + "-advanced-u\n"; !strings.Contains(m.read(grubEnv), want) {
		t.Fatalf("grubenv: %s", m.read(grubEnv))
	}
	applyBootFix(t, e)
	other := m.engine(bootRecipe(param), strings.Replace(bootRecipe("mem_sleep_default=deep"), "boot-fix", "boot-two", 1))
	if d, err := other.DryRun(t.Context(), "boot-two"); err != nil || d.Blocked != "trial_pending" {
		t.Fatalf("a second trial: %v %q", err, d.Blocked)
	}
	if _, err := e.StartOnce(ok, older); err == nil || !strings.Contains(err.Error(), "trial_pending") {
		t.Fatalf("during a trial: %v", err)
	}
	m = sdMachine(t)
	e = m.engine(bootRecipe(param))
	if _, err := e.StartOnce(ok, older); err != nil {
		t.Fatal(err)
	}
	s, err := e.openNoRecover()
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if got := s.efivar("LoaderEntryOneShot"); got != "id-"+older+".conf" {
		t.Fatalf("one shot: %q", got)
	}
}

func FuzzMenu(f *testing.F) {
	f.Add(grubMenu("quiet", ""))
	f.Fuzz(func(t *testing.T, s string) {
		for _, e := range grubcfg.Entries(s) {
			_ = e.Recovery()
		}
	})
}
