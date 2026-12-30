package fix

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/mohammed-w-mosabeh/hearth/internal/grubcfg"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Boot-level steps (spec 5.7 and Phase 9). A kernel parameter is first
// added to a menu entry of its own, a copy of the entry that is running,
// and the boot loader is told to start that entry once. Both loaders forget
// the choice before they start it, so whatever happens, the boot after is
// the usual one. Only when the machine came up with the parameter and the
// fix's check passed is it added for good.

// restartOnPanic: a trial whose kernel stops starts the machine again by
// itself, into the usual entry.
const restartOnPanic = " panic=30"

const (
	trialID    = "hearth-tabib-trial"
	grubDir    = "boot/grub"
	grubCfg    = grubDir + "/grub.cfg"
	grubEnv    = grubDir + "/grubenv"
	grubScript = "etc/grub.d/42_" + trialID

	unitGrub       = "hearth-fix-grub.service"        // update-grub
	unitGrubOnce   = "hearth-fix-grub-once.service"   // grub-editenv set next_entry
	unitGrubClear  = "hearth-fix-grub-clear.service"  // grub-editenv unset next_entry
	unitSdboot     = "hearth-fix-sdboot.service"      // kernel-install add, for the running kernel
	unitSdbootOnce = "hearth-fix-sdboot-once.service" // bootctl set-oneshot; "" clears it
)

// loader is a boot loader's side of the trial.
type loader interface {
	// ready is empty where one entry can be started once, and safely; else
	// a code says why not.
	ready() (code, detail string)
	// plan returns the files of the trial and of the kept fix, or a code.
	plan(param string) (trial, keep file, code, detail string)
	// regen writes the menu; trialNeeds: also for the trial entry.
	regen() string
	trialNeeds() bool
	// checkTrial: the trial entry is in the menu and the usual one is as it
	// was; checkKept: the usual one has param.
	checkTrial(before string) error
	checkKept(param string) error
	menu() string
	once() string
	// clear is the unit that takes the one-time choice back, "" when it is
	// not ours.
	clear() string
	chosen(entry string) bool
	// kernel returns the entry that starts a kernel release, "" for none.
	kernel(release string) string
}

func (s *session) loader() loader {
	if sd := s.sdboot(); sd != nil {
		return sd
	}
	if s.has(grubCfg) && s.has("usr/sbin/update-grub") {
		return &grub{s}
	}
	return nil
}

func (s *session) has(name string) bool {
	_, err := s.root.Stat(name)
	return err == nil
}

func (s *session) bootID() string { return s.text("proc/sys/kernel/random/boot_id") }

// booted reports whether the running kernel was given param.
func (s *session) booted(param string) bool {
	b, _ := readAll(s.root, "proc/cmdline")
	return slices.Contains(strings.Fields(string(b)), param)
}

// paramNeeds are parameters that do nothing unless the machine offers what
// they choose.
var paramNeeds = map[string]need{"mem_sleep_default=deep": {"sys/power/mem_sleep", "deep"}}

func (s *session) planBoot(p *plan) error {
	l := s.loader()
	if l == nil {
		p.block("boot_unsupported", "")
		return nil
	}
	if n, ok := paramNeeds[p.work.param]; ok {
		if b, _ := readAll(s.root, n.path); !strings.Contains(string(b), n.has) {
			p.block("no_effect", "/"+n.path)
			return nil
		}
	}
	if s.booted(p.work.param) {
		p.block("already_set", p.work.param)
		return nil
	}
	trial, keep, code, detail := l.plan(p.work.param)
	if code != "" {
		p.block(code, detail)
		return nil
	}
	keep = keptFile(keep, p.recipe.ID, p.work.param)
	for _, f := range []file{trial, keep} {
		en, _, err := s.entry(s.root, f.path, false)
		if err != nil {
			p.block("path_unusable", "/"+f.path)
			continue
		}
		if en.Existed {
			p.block("path_exists", "/"+f.path)
		}
		en.After, en.Mode = sum([]byte(f.content)), uint32(f.mode)
		p.entries, p.old, p.after = append(p.entries, en), append(p.old, nil), append(p.after, []byte(f.content))
	}
	p.changes = append(p.changes, proto.Change{Kind: "file", Target: "/" + trial.path, Content: clip(trial.content, 6000)})
	if l.trialNeeds() {
		p.work.regen = []string{l.regen()}
		p.changes = append(p.changes, proto.Change{Kind: "command", Target: shownAs[l.regen()]})
	}
	p.changes = append(p.changes,
		proto.Change{Kind: "command", Target: shownAs[l.once()]},
		proto.Change{Kind: "kept", Target: "/" + keep.path, Content: clip(keep.content, 6000)},
		proto.Change{Kind: "kept", Target: shownAs[l.regen()]})
	return nil
}

// keptFile names the permanent file after the recipe.
func keptFile(f file, id, param string) file {
	f.path = strings.ReplaceAll(f.path, "RECIPE", id)
	f.content = strings.NewReplacer("RECIPE", id, "PARAM", param).Replace(f.content)
	return f
}

// applyBoot writes the trial entry and chooses it for one boot.
func (s *session) applyBoot(ctx context.Context, p *plan, m *Manifest) error {
	l := s.loader()
	if l == nil || len(m.Entries) != 2 {
		return errors.New("the boot loader is gone")
	}
	before := l.menu()
	if err := s.write(m.Entries[0], p.after[0]); err != nil {
		return err
	}
	if err := s.regenerate(ctx, m.Regen); err != nil {
		return err
	}
	if err := l.checkTrial(before); err != nil {
		return err
	}
	return s.startOnce(ctx, l, trialID)
}

func (s *session) write(en Entry, content []byte) error {
	if _, err := makeDirs(s.root, rel(en.Path)); err != nil {
		return fmt.Errorf("writing %s failed", en.Path)
	}
	if err := writeAtomic(s.root, rel(en.Path), content, fs.FileMode(en.Mode), en.UID, en.GID); err != nil {
		return fmt.Errorf("writing %s failed", en.Path)
	}
	return nil
}

var entryRE = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._+:>-]{0,299}$`)

func (s *session) startOnce(ctx context.Context, l loader, entry string) error {
	if _, ok := l.(*sdboot); ok {
		entry = strings.TrimSuffix(entry, ".conf") + ".conf"
	}
	if !entryRE.MatchString(entry) {
		return errors.New("bad menu entry")
	}
	if err := writeAtomic(s.state, "boot.args", []byte("ENTRY="+entry+"\n"), 0o600, uint32(os.Geteuid()), uint32(os.Getegid())); err != nil { // #nosec G115 -- ids are not negative
		return err
	}
	defer func() { _ = s.state.Remove("boot.args") }()
	if err := s.Sys.Start(ctx, l.once()); err != nil {
		return errors.New("choosing the entry for one boot failed")
	}
	if !l.chosen(entry) {
		return errors.New("the boot loader did not take the choice")
	}
	return nil
}

// undoBoot takes the one-time choice back; the files and the menu follow
// as in every fix.
func (s *session) undoBoot(ctx context.Context) error {
	l := s.loader()
	if l == nil {
		return nil // no loader reads our files any more
	}
	if u := l.clear(); u != "" {
		if err := s.Sys.Start(ctx, u); err != nil {
			return errors.New("the one-time start could not be taken back")
		}
	}
	return nil
}

// promote keeps the parameter: the permanent file is written, the trial
// entry goes. Cut off anywhere, the fix is still a trial and this runs
// again.
func (s *session) promote(ctx context.Context, m *Manifest) error {
	l := s.loader()
	if l == nil || len(m.Entries) != 2 {
		return errors.New("the boot loader is gone")
	}
	_, keep, _, _ := l.plan(m.Param)
	keep = keptFile(keep, m.Recipe, m.Param)
	if "/"+keep.path != m.Entries[1].Path || sum([]byte(keep.content)) != m.Entries[1].After {
		return errors.New("the kept file is not the one that was shown")
	}
	// The undo needs the menu written again from here on.
	m.Regen = []string{l.regen()}
	if err := save(s.state, *m); err != nil {
		return err
	}
	if err := s.write(m.Entries[1], []byte(keep.content)); err != nil {
		return err
	}
	if err := s.root.Remove(rel(m.Entries[0].Path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := s.regenerate(ctx, m.Regen); err != nil {
		return err
	}
	return l.checkKept(m.Param)
}

// trials looks at each trial after a restart. A machine that came up
// without the parameter never started the entry, failed in it, or has been
// started again since: nothing was kept, so what is left is cleared away.
func (s *session) trials(ctx context.Context, ms []Manifest) error {
	for _, m := range ms {
		if m.State != proto.FixTrial || m.BootID == "" || m.BootID == s.bootID() || s.booted(m.Param) {
			continue
		}
		uctx, cancel := detach(ctx)
		err := s.undo(uctx, &m)
		cancel()
		if err != nil {
			continue // its outcome is in the fix
		}
		m.State, m.Error = proto.FixFailed, trialLost
		if err := save(s.state, m); err != nil {
			return err
		}
	}
	return nil
}

const trialLost = "the machine started without the new setting, so the trial was taken back"

// StartOnce chooses an installed kernel for the next boot only.
func (e *Engine) StartOnce(ctx context.Context, release string) (proto.StartKernelOnceResult, error) {
	out := proto.StartKernelOnceResult{Kernel: release}
	ctx, cancel := detach(ctx)
	defer cancel()
	s, err := e.open(ctx)
	if err != nil {
		return out, err
	}
	defer s.close()
	ms, err := manifests(s.state)
	if err != nil {
		return out, err
	}
	if !consented(ctx) {
		return out, refused("not_authorized", "")
	}
	for _, m := range ms {
		if m.State == proto.FixTrial {
			return out, refused("trial_pending", m.Recipe)
		}
	}
	l := s.loader()
	if l == nil {
		return out, refused("boot_unsupported", "")
	}
	if code, detail := l.ready(); code != "" {
		return out, refused(code, detail)
	}
	entry := l.kernel(release)
	if entry == "" {
		return out, refused("kernel_gone", "")
	}
	return out, s.startOnce(ctx, l, entry)
}

// --- GRUB ---------------------------------------------------------------------

type grub struct{ s *session }

func (g *grub) menu() string {
	b, _ := readAll(g.s.root, grubCfg)
	return string(b)
}

func (g *grub) regen() string { return unitGrub }
func (g *grub) once() string  { return unitGrubOnce }

func (g *grub) trialNeeds() bool { return true }

func (g *grub) ready() (code, detail string) {
	if !strings.Contains(g.menu(), grubcfg.Forgets) {
		return "boot_unsupported", ""
	}
	if why := g.s.cannotWriteAtBoot(); why != "" {
		return "boot_unsafe", why
	}
	return "", ""
}

func (g *grub) plan(param string) (trial, keep file, code, detail string) {
	if code, detail = g.ready(); code != "" {
		return trial, keep, code, detail
	}
	running, _ := g.usual(g.menu())
	if running == nil {
		return trial, keep, "boot_unsupported", ""
	}
	b := "#!/bin/sh\n" + fmt.Sprintf(head, "") + "exec tail -n +5 \"$0\"\n"
	b = strings.Replace(b, " for the recipe .", ", for one start.", 1)
	b += "menuentry 'Hearth trial: " + param + "' --id " + trialID + " {\n"
	for _, l := range running.Body {
		switch {
		case l == running.Options:
			l += " " + param + restartOnPanic
		case strings.TrimSpace(l) == "savedefault":
			continue // the trial never becomes the usual entry
		}
		b += l + "\n"
	}
	trial = file{path: grubScript, content: b + "}\n", mode: 0o755}
	keep = file{path: "etc/default/grub.d/hearth-tabib-RECIPE.cfg", mode: 0o644,
		content: fmt.Sprintf(head, "RECIPE") + "GRUB_CMDLINE_LINUX_DEFAULT=\"$GRUB_CMDLINE_LINUX_DEFAULT PARAM\"\n"}
	return trial, keep, "", ""
}

// usual is the entry of the running kernel: the first in the menu, as long
// as it starts this kernel.
func (g *grub) usual(cfg string) (*grubcfg.Entry, []grubcfg.Entry) {
	all := grubcfg.Entries(cfg)
	release := g.s.text("proc/sys/kernel/osrelease")
	release = strings.TrimSpace(release)
	var usual *grubcfg.Entry
	for i, e := range all {
		if e.Kernel == release && e.Kernel != "" && !e.Recovery() && e.ID != trialID && (usual == nil || e.Top && !usual.Top) {
			usual = &all[i]
		}
	}
	return usual, all
}

// cannotWriteAtBoot says why GRUB could not forget its one-time choice: it
// cannot write to a file system it reads through LVM, RAID or encryption,
// nor to Btrfs, ZFS and others, and would start the trial again each time.
func (s *session) cannotWriteAtBoot() string {
	b, err := readAll(s.root, "proc/self/mountinfo")
	if err != nil {
		return "/" + grubDir
	}
	best, dev, fsType := "", "", ""
	for l := range strings.Lines(string(b)) {
		f := strings.Fields(l)
		i := slices.Index(f, "-")
		if len(f) < 7 || i < 6 || i+1 >= len(f) {
			continue
		}
		mp := f[4]
		if ("/"+grubDir == mp || mp == "/" || strings.HasPrefix("/"+grubDir, mp+"/")) && len(mp) >= len(best) {
			best, dev, fsType = mp, f[2], f[i+1]
		}
	}
	if !slices.Contains([]string{"ext2", "ext3", "ext4", "vfat"}, fsType) {
		return clip(fsType, 40)
	}
	sys := "sys/dev/block/" + dev
	for _, layer := range []string{"dm", "md", "bcache", "../dm", "../md", "../bcache"} { // ..: of a partition's disk
		if s.has(sys + "/" + layer) {
			return path.Base(layer)
		}
	}
	if !s.has(sys) {
		return dev
	}
	return ""
}

func (g *grub) checkTrial(before string) error {
	cfg := g.menu()
	was, _ := g.usual(before)
	now, all := g.usual(cfg)
	n := 0
	for _, e := range all {
		if e.ID == trialID {
			n++
		}
	}
	if n != 1 || was == nil || now == nil || now.ID != was.ID || !slices.Equal(now.Body, was.Body) || !strings.Contains(cfg, grubcfg.Forgets) {
		return errors.New("the new boot menu is not as expected")
	}
	return nil
}

func (g *grub) checkKept(param string) error {
	now, all := g.usual(g.menu())
	if now == nil || !slices.Contains(strings.Fields(now.Options), param) || slices.ContainsFunc(all, func(e grubcfg.Entry) bool { return e.ID == trialID }) {
		return errors.New("the new boot menu is not as expected")
	}
	return nil
}

func (g *grub) next() string {
	b, _ := readAll(g.s.root, grubEnv)
	for l := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "next_entry="); ok {
			return v
		}
	}
	return ""
}

func (g *grub) chosen(entry string) bool { return g.next() == entry }

func (g *grub) clear() string {
	if g.next() != trialID {
		return ""
	}
	return unitGrubClear
}

func (g *grub) kernel(release string) string { return grubcfg.ForKernel(g.menu(), release, trialID) }

// --- systemd-boot -------------------------------------------------------------

const efivars = "sys/firmware/efi/efivars/"
const loaderGUID = "-4a67b082-0a4c-41cf-b6c7-440b29bb8c4f"

type sdboot struct {
	s        *session
	dir      string // the entries' folder, relative to the root
	selected string // the running entry's file name
}

// efivar reads one of the loader's variables: four bytes of attributes,
// then UTF-16.
func (s *session) efivar(name string) string {
	b, err := readAll(s.root, efivars+name+loaderGUID)
	if err != nil || len(b) < 6 {
		return ""
	}
	b = b[4:]
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if c := binary.LittleEndian.Uint16(b[i:]); c != 0 {
			u = append(u, c)
		}
	}
	return clip(string(utf16.Decode(u)), 300)
}

// sdboot is not nil when systemd-boot started this system.
func (s *session) sdboot() *sdboot {
	if !strings.HasPrefix(s.efivar("LoaderInfo"), "systemd-boot") {
		return nil
	}
	b := &sdboot{s: s, selected: s.efivar("LoaderEntrySelected")}
	for _, d := range []string{"efi", "boot", "boot/efi"} {
		if s.has(d + "/loader/entries") {
			b.dir = d + "/loader/entries"
			break
		}
	}
	return b
}

func (b *sdboot) regen() string { return unitSdboot }
func (b *sdboot) once() string  { return unitSdbootOnce }

func (b *sdboot) entry(name string) string {
	if b.dir == "" || !entryRE.MatchString(name) || path.Base(name) != name {
		return ""
	}
	t, _ := readAll(b.s.root, b.dir+"/"+name)
	return string(t)
}

func (b *sdboot) menu() string { return b.entry(b.selected) }

func (b *sdboot) trialNeeds() bool { return false }

func (b *sdboot) ready() (code, detail string) {
	if b.dir == "" {
		return "boot_unsupported", ""
	}
	return "", ""
}

func (b *sdboot) plan(param string) (trial, keep file, code, detail string) {
	fi, err := b.s.root.Stat(b.dir + "/" + b.selected)
	if err != nil || !strings.HasSuffix(b.selected, ".conf") || b.menu() == "" || !b.s.has("usr/bin/kernel-install") {
		return trial, keep, "boot_unsupported", "" // a unified kernel image carries its own options
	}
	// Without these, kernel-install would copy the options of the running
	// system into the usual entry, the trial's with them.
	if !b.s.has("etc/kernel/cmdline") && !b.s.has("usr/lib/kernel/cmdline") {
		return trial, keep, "boot_no_cmdline", "/etc/kernel/cmdline"
	}
	t, done := "", false
	for l := range strings.Lines(b.menu()) {
		l = strings.TrimRight(l, "\r\n")
		switch key, _, _ := strings.Cut(strings.TrimSpace(l), " "); key {
		case "title":
			l = "title Hearth trial: " + param
		case "options":
			if !done {
				l, done = l+" "+param+restartOnPanic, true
			}
		case "sort-key", "version":
			continue // so that it is never taken for the newest
		}
		t += l + "\n"
	}
	if !done {
		return trial, keep, "boot_unsupported", ""
	}
	// The EFI partition has one mode for all its files and takes no other.
	trial = file{path: b.dir + "/" + trialID + ".conf", content: t, mode: fi.Mode().Perm()}
	keep = file{path: "etc/kernel/install.d/95-hearth-tabib-RECIPE.install", mode: 0o755, content: "#!/bin/sh\n" + fmt.Sprintf(head, "RECIPE") + keepPlugin}
	return trial, keep, "", ""
}

// keepPlugin adds the parameter to each entry kernel-install writes. The
// parameter was checked: it has no character that sed or sh would read.
const keepPlugin = `[ "$1" = add ] || exit 0
for f in "$KERNEL_INSTALL_BOOT_ROOT/loader/entries/$KERNEL_INSTALL_ENTRY_TOKEN-$2.conf" "$KERNEL_INSTALL_BOOT_ROOT/loader/entries/$KERNEL_INSTALL_ENTRY_TOKEN-$2"+*.conf; do
	[ ! -f "$f" ] || sed -i 's/^options .*/& PARAM/' "$f" || exit 1
done
`

func (b *sdboot) checkTrial(before string) error {
	if b.entry(trialID+".conf") == "" || b.menu() != before {
		return errors.New("the new boot entry is not as expected")
	}
	return nil
}

func (b *sdboot) checkKept(param string) error {
	for _, n := range b.entries() {
		if b.release(n) == strings.TrimSpace(b.s.text("proc/sys/kernel/osrelease")) && n != trialID+".conf" &&
			slices.Contains(strings.Fields(b.entry(n)), param) && b.entry(trialID+".conf") == "" {
			return nil
		}
	}
	return errors.New("the new boot entry is not as expected")
}

func (b *sdboot) entries() []string {
	if b.dir == "" {
		return nil
	}
	d, err := b.s.root.Open(b.dir)
	if err != nil {
		return nil
	}
	defer func() { _ = d.Close() }()
	names, _ := d.Readdirnames(1000)
	slices.Sort(names)
	return names
}

// release is the kernel an entry starts, from its version or linux line.
func (b *sdboot) release(name string) string {
	for l := range strings.Lines(b.entry(name)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "version"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (b *sdboot) chosen(entry string) bool { return b.s.efivar("LoaderEntryOneShot") == entry }

func (b *sdboot) clear() string {
	if b.s.efivar("LoaderEntryOneShot") != trialID+".conf" {
		return ""
	}
	return unitSdbootOnce // with no ENTRY: the choice is removed
}

func (b *sdboot) kernel(release string) string {
	for _, n := range b.entries() {
		if n != trialID+".conf" && strings.HasSuffix(n, ".conf") && b.release(n) == release && entryRE.MatchString(n) {
			return n
		}
	}
	return ""
}
