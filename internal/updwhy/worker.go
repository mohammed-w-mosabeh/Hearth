package updwhy

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/debver"
	"github.com/mohammed-w-mosabeh/hearth/internal/dpkgdb"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// The files the workers leave in the folder they are started in, which is
// hearthd's own below its data folder.
const (
	LookFile  = "look.json"
	CheckFile = "check.json"
	maxStatus = 256 << 20
)

// Look is one full look at the updates.
type Look struct {
	Time       int64      `json:"time"`
	Updates    []Update   `json:"updates"`
	Reasons    []Reason   `json:"reasons"`
	Findings   []Finding  `json:"findings"`
	Sources    []Source   `json:"sources"`
	Refreshed  int64      `json:"refreshed"`
	Checked    int64      `json:"checked"` // when the sources were looked at over the network
	Unattended Unattended `json:"unattended"`
	Packages   int        `json:"packages"`
	// Unreadable: apt refuses to answer because of a mistake in the list of
	// sources, so nothing is known of any update.
	Unreadable bool `json:"unreadable"`
}

// Check is what a look at the sources over the network found.
type Check struct {
	Time     int64            `json:"time"`
	Problems []sourceProblem  `json:"problems"`
	Disabled map[string]Newer `json:"disabled,omitempty"`
}

// Newer is a newer version in a source that is switched off.
type Newer struct {
	Version string
	Origin  Origin
}

// Runner runs one of safeexec's commands.
type Runner func(ctx context.Context, name string, args ...string) (safeexec.Result, error)

// Worker is "hearthd updates-look" and "hearthd updates-check".
type Worker struct {
	Root string // for tests; empty for the real system
	Dir  string // where the files go
	Run  Runner
	Now  func() time.Time
}

func (w *Worker) packages() ([]dpkgdb.Package, error) {
	f, err := os.Open(filepath.Join(w.Root, "/var/lib/dpkg/status")) // #nosec G304 -- dpkg's own list
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	list, err := dpkgdb.ParseStatus(f)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(p dpkgdb.Package) bool {
		return p.State == "config-files" || safeexec.DebPackage(p.Name) != nil || safeexec.DebPackageArch(p.ID()) != nil || safeexec.DebVersion(p.Version) != nil
	}), nil
}

func (w *Worker) osRelease() (id, codename string) {
	b, _ := readFile(filepath.Join(w.Root, "/etc/os-release"), 64<<10)
	for l := range strings.SplitSeq(string(b), "\n") {
		k, v, _ := strings.Cut(l, "=")
		switch v = strings.Trim(v, `"'`); k {
		case "ID":
			id = v
		case "VERSION_CODENAME":
			codename = v
		}
	}
	return id, codename
}

func (w *Worker) names(f *facts) []string {
	out := []string{}
	for _, p := range f.Packages {
		out = append(out, f.name(p))
	}
	return out
}

// unreadableError is apt's refusal to read the list of sources.
type unreadableError []sourceProblem

func (unreadableError) Error() string { return "apt cannot read its list of sources" }

func (w *Worker) policies(ctx context.Context, cmd string, args []string) (map[string]*Policy, error) {
	res, err := w.Run(ctx, cmd, args...)
	if err != nil {
		if bad, _ := parseCheck(string(res.Stderr)); len(bad) > 0 {
			return nil, unreadableError(bad)
		}
		return nil, err
	}
	if res.Truncated {
		return nil, errAnswer
	}
	return parsePolicy(string(res.Stdout))
}

func (w *Worker) base() (*facts, error) {
	pkgs, err := w.packages()
	if err != nil {
		return nil, err
	}
	f := &facts{Packages: pkgs, Now: w.Now().UnixMilli()}
	for _, p := range pkgs {
		if p.Name == "dpkg" {
			f.Native = p.Arch
		}
	}
	f.Distro, f.Codename = w.osRelease()
	f.Sources = readSources(w.Root)
	for i := range f.Sources {
		s := &f.Sources[i]
		s.Security = strings.HasSuffix(strings.TrimRight(s.Suite, "/"), "-security") || strings.HasSuffix(s.Suite, "/updates")
	}
	return f, nil
}

// Look asks apt, judges, and leaves the answer in LookFile.
func (w *Worker) Look(ctx context.Context) error {
	f, err := w.base()
	if err != nil {
		return err
	}
	if f.Policy, err = w.policies(ctx, "apt-cache-policies", safeexec.AptPolicies(w.names(f))); err != nil {
		var bad unreadableError
		if errors.As(err, &bad) {
			out := Look{Time: f.Now, Updates: []Update{}, Reasons: []Reason{}, Sources: f.Sources, Packages: len(f.Packages), Unreadable: true,
				Unattended: Unattended{Patterns: []string{}, Blocked: []string{}}}
			out.Findings = slices.DeleteFunc(f.findings(bad, nil), func(x Finding) bool { return x.Kind != FindSource })
			return w.save(LookFile, out)
		}
		return fmt.Errorf("apt's version table: %w", err)
	}
	res, err := w.Run(ctx, "apt-cache-policy", safeexec.AptPolicy("")...)
	if err != nil {
		return fmt.Errorf("apt's sources: %w", err)
	}
	f.Lists = parseLists(string(res.Stdout))
	f.Pins = readPins(w.Root)
	f.Auto = w.unattended(ctx)
	f.Lookup = w.refreshed()

	res, err = w.Run(ctx, "apt-get-plain-upgrade", safeexec.AptPlainUpgrade...)
	if err != nil && !strings.Contains(string(res.Stdout), "Calculating upgrade...") {
		// Broken dependencies: apt refuses to plan at all.
		f.Plain = &Sim{}
	} else if f.Plain, err = parseSim(string(res.Stdout)); err != nil {
		return err
	}
	f.Try = func(name, version string) (*Sim, []string) {
		res, err := w.Run(ctx, "apt-get-try", safeexec.AptTry(name, version)...)
		if err != nil {
			return nil, chain(string(res.Stdout), string(res.Stderr))
		}
		s, err := parseSim(string(res.Stdout))
		if err != nil {
			return nil, nil
		}
		return s, nil
	}
	whyNot := w.hasWhyNot(ctx)
	f.WhyNot = func(name string) []string {
		if !whyNot {
			return nil
		}
		res, err := w.Run(ctx, "apt-why-not", "why-not", name)
		if err != nil {
			return nil
		}
		out := []string{}
		for l := range strings.SplitSeq(string(res.Stdout), "\n") {
			if l = strings.TrimSpace(l); l != "" && len(out) < 40 {
				out = append(out, clip(l, 300))
			}
		}
		return out
	}

	var check Check
	if b, err := readFile(filepath.Join(w.Dir, CheckFile), 16<<20); err == nil {
		_ = json.Unmarshal(b, &check)
	}
	f.Disabled = map[string]*Policy{}
	for n, v := range check.Disabled {
		f.Disabled[n] = &Policy{Name: n, Versions: []Version{{Version: v.Version, From: []Origin{v.Origin}}}}
	}
	out := Look{Time: f.Now, Refreshed: f.Lookup, Checked: check.Time, Unattended: f.Auto, Packages: len(f.Packages)}
	out.Updates, out.Reasons = f.updates(), f.explain()
	src := w.sourceVersions()
	if err := w.fill(ctx, f, out.Updates, src); err != nil {
		return err
	}
	for i := range out.Reasons {
		if r := &out.Reasons[i]; r.Newest != "" {
			r.SourceOld = cmp.Or(src[r.Name+":"+r.Arch], r.Installed)
		}
	}
	out.Findings = f.findings(append(w.current(check), w.local(f.Sources)...), out.Updates)
	out.Sources = f.Sources
	for i := range out.Sources {
		s := &out.Sources[i]
		for _, u := range out.Updates {
			if s.Enabled && u.Source == strings.TrimSpace(s.URI+" "+s.Suite) {
				s.Updates++
			}
		}
	}
	return w.save(LookFile, out)
}

func (w *Worker) save(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := filepath.Join(w.Dir, name+".new")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(w.Dir, name))
}

// current drops what an earlier check said of files that were changed since.
func (w *Worker) current(c Check) []sourceProblem {
	var newest int64
	names := []string{"/etc/apt/sources.list"}
	files, _ := os.ReadDir(filepath.Join(w.Root, "/etc/apt/sources.list.d"))
	for _, f := range files {
		names = append(names, "/etc/apt/sources.list.d/"+f.Name())
	}
	for _, n := range names {
		if fi, err := os.Stat(filepath.Join(w.Root, n)); err == nil {
			newest = max(newest, fi.ModTime().UnixMilli())
		}
	}
	if newest > c.Time {
		return nil
	}
	return c.Problems
}

// local finds what is wrong with a source without asking it.
func (w *Worker) local(list []Source) []sourceProblem {
	out := []sourceProblem{}
	for _, s := range list {
		if !s.Enabled || !strings.HasPrefix(s.SignedBy, "/") || strings.ContainsAny(s.SignedBy, ", \n") {
			continue
		}
		if _, err := os.Stat(filepath.Join(w.Root, s.SignedBy)); errors.Is(err, os.ErrNotExist) {
			out = append(out, sourceProblem{URI: s.URI, Suite: s.Suite, Problem: Problem{Kind: SourceKey, Value: s.SignedBy, Detail: "No such file: " + s.SignedBy}})
		}
	}
	return out
}

// refreshed is when apt last looked for updates.
func (w *Worker) refreshed() int64 {
	var at int64
	for _, n := range []string{"/var/lib/apt/periodic/update-success-stamp", "/var/lib/apt/lists/partial"} {
		if fi, err := os.Stat(filepath.Join(w.Root, n)); err == nil {
			at = max(at, fi.ModTime().UnixMilli())
		}
	}
	return at
}

func (w *Worker) unattended(ctx context.Context) Unattended {
	u := Unattended{Patterns: []string{}, Blocked: []string{}}
	if _, err := os.Stat(filepath.Join(w.Root, "/usr/bin/unattended-upgrade")); err != nil {
		return u
	}
	if res, err := w.Run(ctx, "apt-config-unattended", safeexec.AptUnattended...); err == nil {
		u = parseUnattendedConf(string(res.Stdout))
	}
	u.Installed = true
	res, err := w.Run(ctx, "apt-config-periodic", "shell", "U", "APT::Periodic::Unattended-Upgrade", "L", "APT::Periodic::Update-Package-Lists")
	if err == nil {
		for l := range strings.SplitSeq(string(res.Stdout), "\n") {
			if v, ok := strings.CutPrefix(l, "U="); ok {
				v = strings.Trim(v, `'"`)
				u.On = v != "" && v != "0"
			}
		}
	}
	return u
}

var aptVersion = lazyre.New(`^apt (\S+) `)

// hasWhyNot reports whether this apt has "why-not" (from 3.1).
func (w *Worker) hasWhyNot(ctx context.Context) bool {
	res, err := w.Run(ctx, "apt-get-version", "--version")
	if err != nil {
		return false
	}
	m := aptVersion.FindStringSubmatch(string(res.Stdout))
	return m != nil && debver.Compare(m[1], "3.1") >= 0
}

var unitFile = lazyre.New(`^/(?:usr/)?lib/systemd/system/([A-Za-z0-9:_.-]+\.service)$`)

// fill adds sizes, the home page, the source's version and the services.
func (w *Worker) fill(ctx context.Context, f *facts, list []Update, src map[string]string) error {
	if len(list) == 0 {
		return nil
	}
	ask := []string{}
	for _, u := range list {
		n := u.Name
		if u.Arch != f.Native && u.Arch != "all" {
			n += ":" + u.Arch
		}
		if v := n + "=" + u.New; safeexec.DebVersion(u.New) == nil {
			ask = append(ask, v)
		}
	}
	res, err := w.Run(ctx, "apt-cache-show", safeexec.AptShow(ask)...)
	if err != nil && len(res.Stdout) == 0 {
		return fmt.Errorf("apt's records: %w", err)
	}
	type record struct{ size, disk, home string }
	records := map[string]record{}
	for stanza := range strings.SplitSeq(string(res.Stdout), "\n\n") {
		v := map[string]string{}
		for l := range strings.SplitSeq(stanza, "\n") {
			if k, val, ok := strings.Cut(l, ": "); ok && l[0] != ' ' {
				v[k] = val
			}
		}
		records[v["Package"]+" "+v["Version"]] = record{v["Size"], v["Installed-Size"], v["Homepage"]}
	}
	old := map[string]dpkgdb.Package{}
	for _, p := range f.Packages {
		old[p.ID()] = p
	}
	for i := range list {
		u := &list[i]
		if r, ok := records[u.Name+" "+u.New]; ok {
			if n, err := strconv.ParseInt(r.size, 10, 64); err == nil {
				u.Size = n
			}
			if n, err := strconv.ParseInt(r.disk, 10, 64); err == nil {
				u.Disk = (n - old[u.Name+":"+u.Arch].InstalledKiB) << 10
			}
			u.Homepage = clip(r.home, 300)
		}
		u.SourceOld = cmp.Or(src[u.Name+":"+u.Arch], u.Old)
		for _, n := range []string{u.Name + ":" + u.Arch, u.Name} {
			b, err := readFile(filepath.Join(w.Root, "/var/lib/dpkg/info", n+".list"), 16<<20)
			if err != nil {
				continue
			}
			for l := range strings.SplitSeq(string(b), "\n") {
				if m := unitFile.FindStringSubmatch(l); m != nil && !strings.Contains(m[1], "@.") && len(u.Services) < 20 {
					u.Services = append(u.Services, m[1])
				}
			}
			break
		}
	}
	return nil
}

var sourceVersion = lazyre.New(`^Source: \S+ \(([^()\s]+)\)$`)

// sourceVersions maps packages to the version of the source they were built
// from, where it is another one: changelogs count by the source.
func (w *Worker) sourceVersions() map[string]string {
	out := map[string]string{}
	f, err := os.Open(filepath.Join(w.Root, "/var/lib/dpkg/status")) // #nosec G304 -- dpkg's own list
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	name, arch, ver := "", "", ""
	flush := func() {
		if ver != "" {
			out[name+":"+arch] = ver
		}
		name, arch, ver = "", "", ""
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if l == "" {
			flush()
		} else if v, ok := strings.CutPrefix(l, "Package: "); ok {
			name = v
		} else if v, ok := strings.CutPrefix(l, "Architecture: "); ok {
			arch = v
		} else if m := sourceVersion.FindStringSubmatch(l); m != nil {
			ver = m[1]
		}
	}
	flush()
	return out
}

// here is a worker on the real system that writes into the folder it was
// started in.
func here() (*Worker, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return &Worker{Dir: dir, Run: safeexec.Run, Now: time.Now}, nil
}

// LookWorker is "hearthd updates-look".
func LookWorker(ctx context.Context) error {
	w, err := here()
	if err != nil {
		return err
	}
	return w.Look(ctx)
}

// CheckWorker is "hearthd updates-check sources|all".
func CheckWorker(ctx context.Context, which string) error {
	if which != "sources" && which != "all" {
		return errors.New("what to check must be sources or all")
	}
	w, err := here()
	if err != nil {
		return err
	}
	return w.Check(ctx, which == "all")
}
