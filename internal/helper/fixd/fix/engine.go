package fix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/recipes"
)

// System is what the engine starts. The real one is Units.
type System interface {
	// Start runs one of the fixed units (or a daemon-reload) and waits.
	Start(ctx context.Context, unit string) error
	// Settle waits until none of the units is at work. They outlive a
	// helper that was killed, and starting one that already runs would
	// only join it.
	Settle(ctx context.Context) error
	// Candidate reports where apt would take pkg from: the release's
	// origin and label ("Debian"), or "" when no source has it.
	Candidate(ctx context.Context, pkg string) (origin string, err error)
	// Simulate returns what apt would install and remove for args, which
	// are "install" or "remove" and one or more packages.
	Simulate(ctx context.Context, verb string, pkgs ...string) (install, remove []string, err error)
}

// Engine applies and undoes recipes.
type Engine struct {
	// Root is the system's root; another folder only in tests.
	Root string
	// State is Tabib's folder, /var/lib/hearth/tabib.
	State string
	Sys   System
	// Shipped are the recipes in the package, Local the folder of the
	// administrator's own (Root/LocalRecipes when nil).
	Shipped fs.FS
	Local   fs.FS
	// Probe runs a probe of hearth-fixd; nil in the command line tool.
	Probe func(ctx context.Context, key string) (proto.RunProbeResult, error)
	Now   func() time.Time
}

// StateDir holds the restore points and the salt of the machine hash
// (root:root 0700, tmpfiles.d).
const StateDir = "/var/lib/hearth/tabib"

// New is the engine of the running system, or of a tree in tests.
func New(root, state string) *Engine {
	return &Engine{Root: root, State: state, Sys: Units{}, Shipped: recipes.FS}
}

// LocalRecipes is the folder of the administrator's own recipes.
const LocalRecipes = "etc/hearth/tabib/recipes"

func (e *Engine) now() string {
	t := time.Now
	if e.Now != nil {
		t = e.Now
	}
	return t().UTC().Format(time.RFC3339)
}

func refused(code, detail string) error {
	return proto.Errorf(proto.CodeBadArgs, "%s", strings.TrimSpace(code+" "+detail))
}

// open takes the lock that hearth-fixd and hearth-tabib share, opens both
// roots, and first undoes what a cut left half done.
func (e *Engine) open(ctx context.Context) (*session, error) {
	s, err := e.openNoRecover()
	if err != nil {
		return nil, err
	}
	ms, err := manifests(s.state)
	if err != nil {
		s.close()
		return nil, err
	}
	for _, m := range ms {
		if m.State != proto.FixApplying && m.State != proto.FixReverting {
			continue
		}
		was := m.State
		// This is not the caller's work, so it does not end with the call.
		uctx, cancel := detach(ctx)
		err := s.undo(uctx, &m)
		cancel()
		if err == nil && was == proto.FixApplying {
			m.State, m.Error = proto.FixFailed, "interrupted, and undone"
			if err := save(s.state, m); err != nil {
				s.close()
				return nil, err
			}
		}
	}
	if err := s.trials(ctx, ms); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

type session struct {
	*Engine
	root, state *os.Root
	lock        *os.File
}

func (e *Engine) openNoRecover() (*session, error) {
	state, err := os.OpenRoot(e.State)
	if err != nil {
		return nil, err
	}
	lock, err := state.OpenFile("lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		_ = state.Close()
		return nil, err
	}
	// Reads take a moment, an install minutes: wait only for the former.
	for range 30 {
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil { // #nosec G115 -- a file descriptor
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		_ = lock.Close()
		_ = state.Close()
		return nil, refused("busy", "")
	}
	root, err := os.OpenRoot(e.Root)
	if err != nil {
		_ = lock.Close()
		_ = state.Close()
		return nil, err
	}
	return &session{Engine: e, root: root, state: state, lock: lock}, nil
}

func (s *session) close() {
	_ = s.root.Close()
	_ = s.lock.Close() // releases the lock
	_ = s.state.Close()
}

func (s *session) text(name string) string {
	b, err := readAll(s.root, name)
	if err != nil {
		return ""
	}
	return clip(string(b), 300)
}

func (s *session) host() Host {
	h := Host{DMI: map[string]string{}, Kernel: s.text("proc/sys/kernel/osrelease")}
	for _, f := range dmiFields {
		h.DMI[f] = s.text("sys/class/dmi/id/" + f)
	}
	b, _ := readAll(s.root, "etc/os-release")
	if b == nil {
		b, _ = readAll(s.root, "usr/lib/os-release")
	}
	for l := range strings.Lines(string(b)) {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch v = strings.Trim(v, `"'`); k {
		case "ID":
			h.Distro = v
		case "VERSION_ID":
			h.DistroVer = v
		}
	}
	return h
}

func (s *session) recipes() ([]Recipe, []string, error) {
	local := s.Local
	if local == nil {
		if fi, err := s.root.Stat(LocalRecipes); err == nil && fi.IsDir() && ownedByUs(fi) && fi.Mode().Perm()&0o022 == 0 {
			local = os.DirFS(filepath.Join(s.Root, LocalRecipes))
		}
	}
	return load(s.Shipped, local)
}

// recipe finds one that fits this machine.
func (s *session) recipe(id string) (Recipe, error) {
	all, _, err := s.recipes()
	if err != nil {
		return Recipe{}, err
	}
	i := slices.IndexFunc(all, func(r Recipe) bool { return r.ID == id })
	if i < 0 {
		return Recipe{}, refused("unknown_recipe", "")
	}
	if !all[i].Fits(s.host()) {
		return Recipe{}, refused("not_this_machine", "")
	}
	return all[i], nil
}

// inPlace reports whether something of the fix is on the system: it is
// applied, or its undo did not finish.
func inPlace(m Manifest) bool {
	if m.State == proto.FixFailed {
		return !m.damaged && m.RevertedAt == ""
	}
	return m.State != proto.FixReverted
}

// Recipes lists those that fit this machine.
func (e *Engine) Recipes(ctx context.Context) (proto.ListRecipesResult, error) {
	out := proto.ListRecipesResult{Recipes: []proto.Recipe{}, Bad: []string{}}
	s, err := e.open(ctx)
	if err != nil {
		return out, err
	}
	defer s.close()
	all, bad, err := s.recipes()
	if err != nil {
		return out, err
	}
	out.Bad = bad
	ms, err := manifests(s.state)
	if err != nil {
		return out, err
	}
	h, room := s.host(), listBytes-size(bad)
	for _, r := range all {
		if r.Fits(h) {
			p := r.public()
			p.Fix = active(ms, r.ID)
			if room -= size(p); room < 0 {
				break
			}
			out.Recipes = append(out.Recipes, p)
		}
	}
	return out, nil
}

// listBytes keeps a list inside one reply line (proto.MaxLine).
const listBytes = proto.MaxLine - 4<<10

func size(v any) int {
	b, _ := json.Marshal(v)
	return len(b) + 1
}

func active(ms []Manifest, recipe string) int64 {
	for _, m := range ms {
		if m.Recipe == recipe && inPlace(m) {
			return m.ID
		}
	}
	return 0
}

// plan is a recipe's work against this machine as it is now.
type plan struct {
	recipe  Recipe
	work    work
	changes []proto.Change
	entries []Entry
	old     [][]byte // content of entries, nil when absent
	after   [][]byte
	set     []Setting
	install []string // packages apt will add, the named ones included
	hash    string
	blocked string
	detail  string
}

func (p *plan) block(code, detail string) {
	if p.blocked == "" {
		p.blocked, p.detail = code, clip(detail, 300)
	}
}

// distroOrigins are the origins of a release's own packages.
var distroOrigins = map[string]string{"debian": "Debian", "ubuntu": "Ubuntu"}

func (s *session) plan(ctx context.Context, r Recipe) (plan, error) {
	p := plan{recipe: r, work: r.work()}
	for _, n := range p.work.needs {
		if b, err := readAll(s.root, n.path); err != nil || !strings.Contains(string(b), n.has) {
			p.block("needs_newer", "/"+n.path)
		}
	}
	have := s.installed()
	h := s.host()
	for _, name := range p.work.packages {
		if have[name] == statusInstalled {
			continue // the step has nothing to do, and nothing to undo
		}
		origin, err := s.Sys.Candidate(ctx, name)
		if err != nil {
			return p, err
		}
		if origin == "" {
			p.block("package_unavailable", name)
			continue
		}
		if want := distroOrigins[h.Distro]; want == "" || origin != want {
			p.block("package_foreign", name+": "+origin)
			continue
		}
		add, remove, err := s.Sys.Simulate(ctx, "install", name)
		if err != nil {
			p.block("package_conflict", name)
			continue
		}
		if len(remove) > 0 {
			p.block("package_removes", name+": "+strings.Join(remove, " "))
			continue
		}
		for _, a := range add {
			if have[a] != statusInstalled && !slices.Contains(p.install, a) {
				p.install = append(p.install, a)
			}
		}
		if !slices.Contains(p.install, name) {
			p.block("package_unavailable", name)
		}
	}
	for _, n := range p.install {
		p.changes = append(p.changes, proto.Change{Kind: "package", Target: clip(n, 600)})
	}
	for _, f := range p.work.files {
		en, old, err := s.entry(s.root, f.path, false)
		if err != nil {
			p.block("path_unusable", "/"+f.path)
			continue
		}
		if en.Existed {
			// Not made by this engine: it would know.
			p.block("path_exists", "/"+f.path)
		}
		en.After = sum([]byte(f.content))
		p.entries, p.old, p.after = append(p.entries, en), append(p.old, old), append(p.after, []byte(f.content))
		p.changes = append(p.changes, proto.Change{Kind: "file", Target: "/" + f.path, Content: clip(f.content, 6000)})
	}
	for _, f := range p.work.sections {
		i := slices.IndexFunc(p.entries, func(x Entry) bool { return x.Path == "/"+f.path })
		if i < 0 {
			en, old, err := s.entry(s.root, f.path, true)
			if err != nil {
				p.block("path_unusable", "/"+f.path)
				continue
			}
			if len(cut(old, r.ID)) != len(old) {
				p.block("path_exists", "/"+f.path)
			}
			next := old
			if len(old) > 0 && old[len(old)-1] != '\n' {
				p.block("path_unusable", "/"+f.path) // a last line without its end cannot be put back exactly
			}
			p.entries, p.old, p.after = append(p.entries, en), append(p.old, old), append(p.after, slices.Clone(next))
			i = len(p.entries) - 1
		}
		p.after[i] = append(p.after[i], f.content...)
		p.entries[i].After = sum(p.after[i])
		p.changes = append(p.changes, proto.Change{Kind: "section", Target: "/" + f.path, Content: clip(f.content, 6000)})
	}
	for _, x := range p.work.settings {
		old, err := readAll(s.root, rel(x.Path))
		if err != nil {
			p.block("setting_missing", x.Path)
			continue
		}
		before := chosen(strings.TrimSpace(string(old)))
		if !sysfsValueRE.MatchString(before) {
			p.block("setting_missing", x.Path) // it could not be written back
			continue
		}
		p.set = append(p.set, Setting{Path: x.Path, Before: before, After: x.Value})
		p.changes = append(p.changes, proto.Change{Kind: "setting", Target: x.Path, Content: x.Value, Before: before})
	}
	if p.work.param != "" {
		if err := s.planBoot(&p); err != nil {
			return p, err
		}
	}
	for _, u := range p.work.regen {
		if p.work.param != "" {
			break // planBoot has shown it
		}
		p.changes = append(p.changes, proto.Change{Kind: "command", Target: shownAs[u]})
	}
	if p.changes == nil {
		p.changes = []proto.Change{}
		p.block("nothing_to_do", "")
	}
	b, err := json.Marshal(struct {
		Recipe  string
		Changes []proto.Change
	}{r.hash, p.changes})
	p.hash = sum(b)
	return p, err
}

// chosen is the value in force of a sysfs choice: "s2idle [deep]".
func chosen(s string) string {
	if _, v, ok := strings.Cut(s, "["); ok {
		v, _, _ = strings.Cut(v, "]")
		return v
	}
	return s
}

// DryRun shows every change of a recipe and makes none.
func (e *Engine) DryRun(ctx context.Context, id string) (proto.DryRunRecipeResult, error) {
	var out proto.DryRunRecipeResult
	s, err := e.open(ctx)
	if err != nil {
		return out, err
	}
	defer s.close()
	p, err := s.preview(ctx, id)
	if err != nil {
		return out, err
	}
	out = proto.DryRunRecipeResult{Recipe: p.recipe.public(), Changes: p.changes, Plan: p.hash, Blocked: p.blocked, Detail: p.detail}
	return out, nil
}

func (s *session) preview(ctx context.Context, id string) (plan, error) {
	r, err := s.recipe(id)
	if err != nil {
		return plan{}, err
	}
	p, err := s.plan(ctx, r)
	if err != nil {
		return p, err
	}
	ms, err := manifests(s.state)
	if err != nil {
		return p, err
	}
	if active(ms, id) != 0 {
		p.blocked, p.detail = "already_applied", ""
	}
	for _, m := range ms {
		if p.work.param != "" && m.Param != "" && m.State == proto.FixTrial {
			// Its menu entry is also why the file is there already.
			p.blocked, p.detail = "trial_pending", m.Recipe
		}
	}
	return p, nil
}

// Timeout bounds one apply or undo. It does not end with the call that
// started it: a change half made is worse than one nobody waits for.
const Timeout = 20 * time.Minute

type consentKey struct{}

// WithConsent marks a call whose caller was asked for the administrator's
// password: changes to how the machine starts need it.
func WithConsent(ctx context.Context) context.Context {
	return context.WithValue(ctx, consentKey{}, true)
}

func consented(ctx context.Context) bool { v, _ := ctx.Value(consentKey{}).(bool); return v }

// Risk is a recipe's risk, for the question before Apply; "" is unknown.
func (e *Engine) Risk(id string) string {
	s, err := e.openNoRecover()
	if err != nil {
		return ""
	}
	defer s.close()
	r, err := s.recipe(id)
	if err != nil {
		return ""
	}
	return r.Risk
}

func detach(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), Timeout)
}

// Apply makes the changes DryRun showed. hash is that preview's: when
// anything it depends on has changed since, nothing is done.
func (e *Engine) Apply(ctx context.Context, id, hash string) (proto.FixResult, error) {
	var out proto.FixResult
	ctx, cancel := detach(ctx)
	defer cancel()
	s, err := e.open(ctx)
	if err != nil {
		return out, err
	}
	defer s.close()
	if err := s.Sys.Settle(ctx); err != nil {
		return out, refused("busy", "")
	}
	p, err := s.preview(ctx, id)
	if err != nil {
		return out, err
	}
	if p.blocked != "" {
		return out, refused(p.blocked, p.detail)
	}
	if p.work.param != "" && !consented(ctx) {
		return out, refused("not_authorized", "")
	}
	if p.hash != hash {
		return out, refused("plan_changed", "")
	}
	ms, err := manifests(s.state)
	if err != nil {
		return out, err
	}
	have := s.installed()
	m := Manifest{RecipeHash: p.recipe.hash, BootID: s.text("proc/sys/kernel/random/boot_id"), Entries: p.entries, Settings: p.set,
		Regen: p.work.regen, Param: p.work.param, Symptom: proto.Symptom(p.recipe.Symptom),
		Fix: proto.Fix{ID: 1, Recipe: p.recipe.ID, Version: p.recipe.Version, Title: p.recipe.Title, Risk: p.recipe.Risk, Takes: p.recipe.Takes,
			Verify: p.recipe.Verify, State: proto.FixApplying, CreatedAt: e.now(), Paths: []string{}, Packages: p.install, UserAudio: p.work.audio}}
	if len(ms) > 0 {
		m.ID = ms[len(ms)-1].ID + 1
	}
	if m.Packages == nil {
		m.Packages = []string{}
	}
	for _, n := range p.install {
		if have[n] == statusConfig {
			m.WasConfig = append(m.WasConfig, n)
		}
	}
	for i, en := range p.entries {
		m.Paths = append(m.Paths, en.Path)
		if en.Existed {
			if err := backup(s.state, p.old[i]); err != nil {
				return out, err
			}
		}
	}
	// The restore point is on the disk before anything changes.
	if err := save(s.state, m); err != nil {
		return out, err
	}
	if err := s.do(ctx, &p, &m); err != nil {
		why := clip(err.Error(), 200)
		if uerr := s.undo(ctx, &m); uerr != nil {
			return proto.FixResult{Fix: m.Fix, Found: []string{}}, nil //nolint:nilerr // the fix itself says what failed
		}
		m.State, m.Error = proto.FixFailed, why
		if err := save(s.state, m); err != nil {
			return out, err
		}
		return proto.FixResult{Fix: m.Fix, Found: []string{}}, nil
	}
	m.State = proto.FixApplied
	if m.Param != "" {
		m.State = proto.FixTrial
	}
	if err := save(s.state, m); err != nil {
		return out, err
	}
	out = proto.FixResult{Fix: m.Fix, Found: []string{}}
	if m.Takes == proto.TakesNow && slices.Contains(proto.Probes, m.Verify) && e.Probe != nil {
		return s.verify(ctx, m)
	}
	return out, nil
}

// do makes the changes of a plan whose manifest is saved.
func (s *session) do(ctx context.Context, p *plan, m *Manifest) error {
	for _, n := range p.work.packages {
		if slices.Contains(p.install, n) {
			if err := s.apt(ctx, "install --yes --no-remove --no-install-recommends", n); err != nil {
				return fmt.Errorf("installing %s failed", n)
			}
			if s.installed()[n] != statusInstalled {
				return fmt.Errorf("%s is not installed after apt ended", n)
			}
		}
	}
	if m.Param != "" {
		return s.applyBoot(ctx, p, m)
	}
	for i, en := range p.entries {
		if err := s.write(en, p.after[i]); err != nil {
			return err
		}
	}
	if err := s.sysfs(ctx, m.Settings, func(x Setting) string { return x.After }); err != nil {
		return err
	}
	return s.regenerate(ctx, m.Regen)
}

func (s *session) regenerate(ctx context.Context, units []string) error {
	for _, u := range units {
		if err := s.Sys.Start(ctx, u); err != nil {
			return fmt.Errorf("%s failed", shownAs[u])
		}
	}
	return nil
}

// apt runs hearth-fix-apt.service, which reads its arguments from a file.
// Every word is ours or a checked package name.
func (s *session) apt(ctx context.Context, verb string, pkgs ...string) error {
	for _, n := range pkgs {
		if !packageRE.MatchString(n) {
			return errors.New("bad package name")
		}
	}
	line := "APT_ARGS=-q -o DPkg::Lock::Timeout=300 -o Dpkg::Options::=--force-confold " + verb + " " + strings.Join(pkgs, " ") + "\n"
	if err := writeAtomic(s.state, "apt.args", []byte(line), 0o600, uint32(os.Geteuid()), uint32(os.Getegid())); err != nil { // #nosec G115 -- ids are not negative
		return err
	}
	defer func() { _ = s.state.Remove("apt.args") }()
	return s.Sys.Start(ctx, unitApt)
}

// sysfs writes settings through hearth-fix-sysfs.service: hearth-fixd's own
// view of /sys is read-only.
func (s *session) sysfs(ctx context.Context, set []Setting, value func(Setting) string) error {
	if len(set) == 0 {
		return nil
	}
	b := ""
	for _, x := range set {
		if !sysfsRE.MatchString(x.Path) || !sysfsValueRE.MatchString(value(x)) {
			return errors.New("bad setting")
		}
		b += "w " + x.Path + " - - - - " + value(x) + "\n"
	}
	if err := writeAtomic(s.state, "sysfs.conf", []byte(b), 0o600, uint32(os.Geteuid()), uint32(os.Getegid())); err != nil { // #nosec G115 -- ids are not negative
		return err
	}
	defer func() { _ = s.state.Remove("sysfs.conf") }()
	if err := s.Sys.Start(ctx, unitSysfs); err != nil {
		return errors.New("writing the settings failed")
	}
	for _, x := range set {
		if got := chosen(s.text(rel(x.Path))); got != value(x) {
			return fmt.Errorf("%s did not take the value", x.Path)
		}
	}
	return nil
}

// undo puts everything back and records the outcome in m. It goes on after
// a step that fails, so as much as possible is restored.
func (s *session) undo(ctx context.Context, m *Manifest) error {
	m.State, m.Error = proto.FixReverting, ""
	if err := save(s.state, *m); err != nil {
		return err
	}
	var errs []string
	fail := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if err := s.Sys.Settle(ctx); err != nil {
		fail("an earlier change is still running")
	}
	if m.Param != "" {
		if err := s.undoBoot(ctx); err != nil {
			fail("%v", err)
		}
	}
	if err := s.sysfs(ctx, slices.DeleteFunc(slices.Clone(m.Settings), func(x Setting) bool {
		_, err := s.root.Stat(rel(x.Path)) // a device that is gone needs nothing
		return err != nil
	}), func(x Setting) string { return x.Before }); err != nil {
		fail("%v", err)
	}
	for _, en := range slices.Backward(m.Entries) {
		if err := s.putBack(en, m.Recipe); err != nil {
			fail("restoring %s failed", en.Path)
		}
	}
	if err := s.regenerate(ctx, m.Regen); err != nil {
		fail("%v", err)
	}
	if err := s.removePackages(ctx, m); err != nil {
		fail("%v", err)
	}
	m.RevertedAt = s.now()
	m.State = proto.FixReverted
	if errs != nil {
		m.State, m.Error, m.RevertedAt = proto.FixFailed, clip("not undone completely: "+strings.Join(errs, "; "), 300), ""
	}
	if err := save(s.state, *m); err != nil {
		return err
	}
	if errs != nil {
		return errors.New(m.Error)
	}
	return nil
}

// putBack restores one path to what it was.
func (s *session) putBack(en Entry, recipe string) error {
	name := rel(en.Path)
	now, err := readAll(s.root, name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if !en.Existed {
			return s.dropDirs(en.Dirs)
		}
		now = nil
	case err != nil:
		return err
	}
	have := sum(now)
	if en.Existed && now != nil && have == en.Before {
		return nil // never written, or already back
	}
	if now != nil && have != en.After {
		// Someone changed it since. Keep their version in the backups;
		// in a shared file only our section goes.
		if err := backup(s.state, now); err != nil {
			return err
		}
		if en.Section {
			rest := cut(now, recipe)
			if len(rest) > 0 || en.Existed {
				return writeAtomic(s.root, name, rest, fs.FileMode(en.Mode), en.UID, en.GID)
			}
		}
	}
	if en.Existed {
		old, err := readAll(s.state, "backups/"+en.Before)
		if err != nil || sum(old) != en.Before {
			return errors.New("the backup is damaged")
		}
		return writeAtomic(s.root, name, old, fs.FileMode(en.Mode), en.UID, en.GID)
	}
	if err := s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := syncDir(s.root, path.Dir(name)); err != nil {
		return err
	}
	return s.dropDirs(en.Dirs)
}

// dropDirs removes folders the fix made, unless something else is in them.
func (s *session) dropDirs(dirs []string) error {
	for _, d := range dirs {
		if err := s.root.Remove(rel(d)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			if errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) {
				return nil
			}
			return err
		}
	}
	return nil
}

// removePackages removes what the fix installed, and nothing else: when
// something installed later needs one of them, they stay.
func (s *session) removePackages(ctx context.Context, m *Manifest) error {
	have := s.installed()
	var gone []string
	for _, n := range m.Packages {
		if have[n] == statusInstalled || have[n] == statusBroken {
			gone = append(gone, n)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	_, remove, err := s.Sys.Simulate(ctx, "remove", gone...)
	if err != nil {
		return errors.New("apt cannot remove the packages now")
	}
	for _, n := range remove {
		if !slices.Contains(m.Packages, n) {
			return fmt.Errorf("%s needs a package of this fix, so its packages stay", n)
		}
	}
	keep, purge := []string{}, []string{}
	for _, n := range gone {
		if slices.Contains(m.WasConfig, n) {
			keep = append(keep, n)
		} else {
			purge = append(purge, n)
		}
	}
	if len(purge) > 0 && s.apt(ctx, "purge --yes", purge...) != nil || len(keep) > 0 && s.apt(ctx, "remove --yes", keep...) != nil {
		return errors.New("removing the packages failed")
	}
	have = s.installed()
	for _, n := range gone {
		if have[n] == statusInstalled || have[n] == statusBroken {
			return fmt.Errorf("%s is still there after apt ended", n)
		}
	}
	return nil
}

// find loads one restore point.
func (s *session) find(id int64) (Manifest, error) {
	ms, err := manifests(s.state)
	if err != nil {
		return Manifest{}, err
	}
	i := slices.IndexFunc(ms, func(m Manifest) bool { return m.ID == id })
	if i < 0 {
		return Manifest{}, refused("unknown_fix", "")
	}
	return ms[i], nil
}

// Revert undoes one fix.
func (e *Engine) Revert(ctx context.Context, id int64) (proto.FixResult, error) {
	var out proto.FixResult
	ctx, cancel := detach(ctx)
	defer cancel()
	s, err := e.open(ctx)
	if err != nil {
		return out, err
	}
	defer s.close()
	m, err := s.find(id)
	if err != nil {
		return out, err
	}
	if !inPlace(m) {
		return out, refused("not_applied", "")
	}
	_ = s.undo(ctx, &m) // its outcome is in the fix
	return proto.FixResult{Fix: m.Fix, Found: []string{}}, nil
}

// RevertAll undoes every fix in place, the newest first.
func (e *Engine) RevertAll(ctx context.Context) ([]proto.Fix, error) {
	ctx, cancel := detach(ctx)
	defer cancel()
	s, err := e.open(ctx)
	if err != nil {
		return nil, err
	}
	defer s.close()
	ms, err := manifests(s.state)
	if err != nil {
		return nil, err
	}
	out := []proto.Fix{}
	for _, m := range slices.Backward(ms) {
		if inPlace(m) {
			_ = s.undo(ctx, &m) // its outcome is in the fix
			out = append(out, m.Fix)
		}
	}
	return out, nil
}

// Fixes lists the newest first.
func (e *Engine) Fixes(ctx context.Context) (proto.ListFixesResult, error) {
	out := proto.ListFixesResult{Fixes: []proto.Fix{}}
	s, err := e.open(ctx)
	if err != nil {
		return out, err
	}
	defer s.close()
	ms, err := manifests(s.state)
	if err != nil {
		return out, err
	}
	boot, room := s.text("proc/sys/kernel/random/boot_id"), listBytes
	for _, m := range slices.Backward(ms) {
		m.Rebooted = m.BootID != "" && boot != "" && m.BootID != boot
		if room -= size(m.Fix); room < 0 || len(out.Fixes) == 50 {
			break
		}
		out.Fixes = append(out.Fixes, m.Fix)
	}
	return out, nil
}

// Verify runs a fix's probe and records whether the symptom is gone.
// passed is the outcome of a probe only hearthd knows (proto.Asked).
func (e *Engine) Verify(ctx context.Context, id int64, passed *bool) (proto.FixResult, error) {
	var out proto.FixResult
	s, err := e.open(ctx)
	if err != nil {
		return out, err
	}
	defer s.close()
	m, err := s.find(id)
	if err != nil {
		return out, err
	}
	if m.State != proto.FixApplied && m.State != proto.FixVerified && m.State != proto.FixTrial {
		return out, refused("not_applied", "")
	}
	if m.Takes == proto.TakesReboot && m.BootID == s.text("proc/sys/kernel/random/boot_id") {
		return out, refused("needs_reboot", "")
	}
	if proto.Asked(m.Verify) != (passed != nil) {
		return out, refused("bad_verify", "")
	}
	if passed != nil {
		return s.verified(ctx, m, *passed, []string{})
	}
	return s.verify(ctx, m)
}

func (s *session) verify(ctx context.Context, m Manifest) (proto.FixResult, error) {
	out := proto.FixResult{Fix: m.Fix, Found: []string{}}
	if s.Probe == nil {
		return out, refused("bad_verify", "")
	}
	res, err := s.Probe(ctx, m.Verify)
	if err != nil {
		return out, err
	}
	// The symptom is what counts: another finding of the same probe is
	// another matter. A probe that could not look proves nothing.
	seen, ok := []string{}, res.Status != proto.StatusSkipped && res.Status != proto.StatusNeedsUser
	for _, f := range res.Evidence.Findings {
		if f.Level != proto.LevelInfo && len(seen) < 40 {
			seen = append(seen, f.Code)
		}
		// What a trial start keeps must work, not only fail in another way.
		if m.State == proto.FixTrial && f.Level == proto.LevelFail {
			ok = false
		}
		if f.Code == m.Symptom.Finding && (m.Symptom.Package == "" || f.Package == m.Symptom.Package) {
			ok = false
		}
	}
	if m.Verify != m.Symptom.Probe && len(seen) > 0 {
		ok = false // another probe has no symptom to compare with
	}
	return s.verified(ctx, m, ok, seen)
}

func (s *session) verified(ctx context.Context, m Manifest, ok bool, seen []string) (proto.FixResult, error) {
	switch {
	case ok && m.State == proto.FixTrial:
		// Not cut short by the caller, like every change.
		pctx, cancel := detach(ctx)
		defer cancel()
		if err := s.promote(pctx, &m); err != nil {
			why := clip(err.Error(), 200)
			if s.undo(pctx, &m) == nil {
				m.State, m.Error = proto.FixFailed, why
				err = save(s.state, m)
			} else {
				err = nil // the fix itself says what is left
			}
			return proto.FixResult{Fix: m.Fix, Found: seen}, err
		}
		m.State = proto.FixVerified
	case ok:
		m.State = proto.FixVerified
	case m.State == proto.FixVerified:
		m.State = proto.FixApplied
	}
	if err := save(s.state, m); err != nil {
		return proto.FixResult{Fix: m.Fix, Found: seen}, err
	}
	return proto.FixResult{Fix: m.Fix, Found: seen}, nil
}

// --- dpkg's status ------------------------------------------------------------

const (
	statusInstalled = "installed"
	statusConfig    = "config-files"
	statusBroken    = "broken" // half installed or not configured
)

// installed is the state of every package dpkg knows.
func (s *session) installed() map[string]string {
	out := map[string]string{}
	f, err := s.root.Open("var/lib/dpkg/status")
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	name := ""
	for l := range lines(f) {
		if v, ok := strings.CutPrefix(l, "Package: "); ok {
			name = v
		} else if v, ok := strings.CutPrefix(l, "Status: "); ok && name != "" {
			w := strings.Fields(v)
			if len(w) != 3 {
				continue
			}
			switch w[2] {
			case "installed", "triggers-pending", "triggers-awaited":
				out[name] = statusInstalled
			case "config-files":
				out[name] = statusConfig
			case "not-installed":
			default:
				out[name] = statusBroken
			}
		}
	}
	return out
}
