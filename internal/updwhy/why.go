package updwhy

import (
	"cmp"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/debver"
	"github.com/mohammed-w-mosabeh/hearth/internal/dpkgdb"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Why a package stays behind. Each has one.
const (
	WhyHeld     = "held"
	WhyPinned   = "pinned"
	WhyChanges  = "changes" // it needs packages added or removed
	WhyBlocked  = "blocked"
	WhyOther    = "other_source"    // only in a source apt does not choose from by itself
	WhyDisabled = "disabled_source" // only in a source that is switched off
	WhyNoSource = "no_source"       // no source knows it: no update will ever come
	WhyPhased   = "phased"
	WhyRestart  = "restart" // it is new, but the old one still runs
)

// Findings about the system as a whole.
const (
	FindSource      = "source" // one source is in trouble
	FindOffline     = "offline"
	FindOldLists    = "old_lists"
	FindSecurity    = "no_security"
	FindMixed       = "mixed"
	FindAutoOff     = "auto_off"
	FindAutoSkips   = "auto_skips"
	FindAutoFailed  = "auto_failed"
	FindInterrupted = "interrupted"
	FindMetered     = "metered"
	FindRestart     = "restart"
	FindReboot      = "reboot"
)

// Update is a waiting update that a plain upgrade installs.
type Update struct {
	Name      string `json:"name"`
	Arch      string `json:"arch"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Source    string `json:"source"` // address and suite
	Size      int64  `json:"size"`   // to fetch, bytes; -1 unknown
	Disk      int64  `json:"disk"`   // change on disk, bytes
	Security  bool   `json:"security"`
	Major     bool   `json:"major"`
	Reboot    bool   `json:"reboot"`
	Automatic bool   `json:"automatic"` // unattended-upgrades will install it
	Homepage  string `json:"homepage,omitempty"`
	// Services it ships; the page's side keeps the running ones.
	Services []string `json:"services"`

	SourceOld string `json:"source_old,omitempty"` // the installed version of its source package
}

// Reason is why one package stays as it is.
type Reason struct {
	Name      string   `json:"name"`
	Arch      string   `json:"arch"`
	Installed string   `json:"installed"`
	Newest    string   `json:"newest,omitempty"`
	Kind      string   `json:"kind"`
	Security  bool     `json:"security,omitempty"` // the newer version is a security update
	Source    string   `json:"source,omitempty"`   // where the newer version is
	File      string   `json:"file,omitempty"`
	Line      int      `json:"line,omitempty"`
	Priority  int      `json:"priority,omitempty"`
	Percent   int      `json:"percent,omitempty"`
	Since     int64    `json:"since,omitempty"`
	Add       []Step   `json:"add,omitempty"`
	Remove    []Step   `json:"remove,omitempty"`
	Chain     []string `json:"chain,omitempty"`
	Detail    []string `json:"detail,omitempty"` // apt's own "why-not"
	Services  []string `json:"services,omitempty"`

	SourceOld string `json:"source_old,omitempty"` // as in Update
}

// Finding is something about the system as a whole.
type Finding struct {
	Kind     string              `json:"kind"`
	Severity string              `json:"severity"` // crit, warn, info
	File     string              `json:"file,omitempty"`
	Line     int                 `json:"line,omitempty"`
	Source   string              `json:"source,omitempty"`
	Problem  *Problem            `json:"problem,omitempty"`
	Time     int64               `json:"time,omitempty"`
	Count    int                 `json:"count,omitempty"`
	Items    []string            `json:"items,omitempty"`
	Groups   map[string][]string `json:"groups,omitempty"` // release -> packages
}

// facts is everything the engine judges by.
type facts struct {
	Packages []dpkgdb.Package
	Native   string // the machine's architecture
	Policy   map[string]*Policy
	Lists    []List
	Plain    *Sim // apt-get upgrade
	Pins     []Pin
	Sources  []Source
	Auto     Unattended
	Distro   string // os-release's ID
	Codename string
	Now      int64 // unix ms
	Lookup   int64 // when the lists were last refreshed, unix ms; 0 unknown
	// Disabled is the version table with the switched-off sources in it.
	Disabled map[string]*Policy
	// Try simulates one package at one version.
	Try func(name, version string) (*Sim, []string)
	// WhyNot asks apt, where it can answer.
	WhyNot func(name string) []string
}

// name is how apt calls a package.
func (f *facts) name(p dpkgdb.Package) string {
	if p.Arch == f.Native || p.Arch == "all" {
		return p.Name
	}
	return p.Name + ":" + p.Arch
}

const (
	maxTries   = 40
	maxReasons = 1000
	oldLists   = 7 * 24 * 3600 * 1000
)

func label(o Origin) string {
	return strings.TrimSpace(display(o.URI) + " " + suiteOf(o.Dist))
}

func (f *facts) list(o Origin) List {
	for _, l := range f.Lists {
		if l.URI == o.URI && l.Dist == o.Dist {
			return l
		}
	}
	return List{Origin: o, Fields: map[string]string{}}
}

func security(l List) bool {
	return l.Fields["l"] == "Debian-Security" || strings.HasSuffix(l.Fields["a"], "-security") || strings.HasSuffix(l.Fields["n"], "-security") || strings.HasSuffix(suiteOf(l.Dist), "-security")
}

func (v *Version) sources() []Origin {
	return slices.DeleteFunc(slices.Clone(v.From), func(o Origin) bool { return o.Dist == "" && strings.HasPrefix(o.URI, "/") })
}

// newest is the newest version any source has, or nil.
func newest(p *Policy) *Version {
	var best *Version
	for i := range p.Versions {
		v := &p.Versions[i]
		if len(v.sources()) > 0 && (best == nil || debver.Compare(v.Version, best.Version) > 0) {
			best = v
		}
	}
	return best
}

func (p *Policy) version(v string) *Version {
	for i := range p.Versions {
		if p.Versions[i].Version == v {
			return &p.Versions[i]
		}
	}
	return nil
}

// explain gives every installed package that stays behind its one reason.
func (f *facts) explain() []Reason {
	out := []Reason{}
	comes := map[string]bool{}
	for _, s := range f.Plain.Inst {
		comes[s.Name] = true
	}
	tries := 0
	for _, pkg := range f.Packages {
		if pkg.State != "installed" || len(out) >= maxReasons {
			continue
		}
		name := f.name(pkg)
		p := f.Policy[name]
		if p == nil || comes[name] {
			continue
		}
		r := Reason{Name: pkg.Name, Arch: pkg.Arch, Installed: pkg.Version}
		top := newest(p)
		if top == nil {
			r.Kind = WhyNoSource
			out = append(out, r)
			continue
		}
		if debver.Compare(top.Version, pkg.Version) <= 0 {
			if d := f.Disabled[name]; d != nil {
				if v := newest(d); v != nil && debver.Compare(v.Version, pkg.Version) > 0 {
					o := v.sources()[0]
					r.Kind, r.Newest, r.Source = WhyDisabled, v.Version, label(o)
					r.File, r.Line = f.where(o, false)
					out = append(out, r)
				}
			}
			continue
		}
		from := top.sources()[0]
		r.Newest, r.Source = top.Version, label(from)
		r.Security = slices.ContainsFunc(top.sources(), func(o Origin) bool { return security(f.list(o)) })
		if pkg.Hold {
			r.Kind = WhyHeld
			out = append(out, r)
			continue
		}
		cand := p.version(p.Candidate)
		if cand == nil || debver.Compare(cand.Version, pkg.Version) <= 0 {
			// apt does not even choose it: its priority is too low.
			f.notChosen(&r, name, p, top)
			out = append(out, r)
			continue
		}
		if cand.Version != top.Version {
			r.Newest = cand.Version
			r.Source = ""
			if s := cand.sources(); len(s) > 0 {
				r.Source = label(s[0])
			}
		}
		if slices.Contains(f.Plain.Phased, name) {
			r.Kind, r.Percent = WhyPhased, max(cand.Phased, 0)
			out = append(out, r)
			continue
		}
		r.Kind = WhyBlocked
		if tries++; tries <= maxTries {
			sim, why := f.Try(name, cand.Version)
			if sim != nil && slices.ContainsFunc(sim.Inst, func(s Step) bool { return s.Name == name }) {
				r.Kind = WhyChanges
				for _, s := range sim.Inst {
					if s.Name != name && s.Old == "" {
						r.Add = append(r.Add, s)
					}
				}
				r.Remove = sim.Remv
			} else {
				r.Chain = why
				r.Detail = f.WhyNot(name)
			}
		}
		out = append(out, r)
	}
	order := map[string]int{WhyHeld: 1, WhyBlocked: 2, WhyChanges: 3, WhyPinned: 4, WhyPhased: 5, WhyDisabled: 6, WhyOther: 7, WhyNoSource: 8}
	slices.SortStableFunc(out, func(a, b Reason) int {
		sec := func(r Reason) int {
			if r.Security {
				return 0
			}
			return 1
		}
		return cmp.Or(cmp.Compare(sec(a), sec(b)), cmp.Compare(order[a.Kind], order[b.Kind]), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Arch, b.Arch))
	})
	return out
}

// notChosen tells a pin from a source that apt never chooses from by itself.
func (f *facts) notChosen(r *Reason, name string, p *Policy, top *Version) {
	for _, pin := range f.Pins {
		if pin.names(name) {
			r.Kind, r.File, r.Line, r.Priority = WhyPinned, pin.File, pin.Line, pin.Priority
			return
		}
	}
	for _, o := range append(top.sources(), f.installedFrom(p)...) {
		l := f.list(o)
		for _, pin := range f.Pins {
			if pin.covers(l) {
				r.Kind, r.File, r.Line, r.Priority = WhyPinned, pin.File, pin.Line, pin.Priority
				return
			}
		}
	}
	r.Kind, r.Priority = WhyOther, top.Priority
	r.File, r.Line = f.where(top.sources()[0], true)
}

func (f *facts) installedFrom(p *Policy) []Origin {
	if v := p.version(p.Installed); v != nil {
		return v.sources()
	}
	return nil
}

// where names the file and line of a source.
func (f *facts) where(o Origin, enabled bool) (string, int) {
	for _, s := range f.Sources {
		if s.Enabled == enabled && s.is(o.URI, suiteOf(o.Dist)) {
			return s.File, s.Line
		}
	}
	return "", 0
}

var (
	rebootRe = lazyre.New(`^(linux-image-.*|(intel|amd64)-microcode|dbus|dbus-daemon|libc6)$`)
	majorRe  = lazyre.New(`^(?:\d{8}|\d+)`)
)

// major reports whether the program's first number changed. A date or a
// leading zero says nothing.
func major(a, b string) bool {
	x, y := majorRe.FindString(debver.Upstream(a)), majorRe.FindString(debver.Upstream(b))
	if len(x) >= 4 && len(y) >= 4 { // 2026c, 20260101
		return false
	}
	return x != "" && y != "" && x != y
}

// updates lists what a plain upgrade installs.
func (f *facts) updates() []Update {
	out := []Update{}
	by := map[string]dpkgdb.Package{}
	for _, p := range f.Packages {
		by[f.name(p)] = p
	}
	for _, s := range f.Plain.Inst {
		p, ok := by[s.Name]
		if !ok || s.Old == "" {
			continue
		}
		u := Update{Name: p.Name, Arch: p.Arch, Old: s.Old, New: s.New, Size: -1, Major: major(s.Old, s.New), Reboot: rebootRe.MatchString(p.Name), Services: []string{}}
		if pol := f.Policy[s.Name]; pol != nil {
			if v := pol.version(s.New); v != nil {
				for _, o := range v.sources() {
					l := f.list(o)
					u.Source = cmp.Or(u.Source, label(o))
					u.Security = u.Security || security(l)
					u.Automatic = u.Automatic || f.Auto.On && f.Auto.takes(l, f.distroID(), f.Codename) && !f.Auto.skips(p.Name)
				}
			}
		}
		out = append(out, u)
	}
	slices.SortStableFunc(out, func(a, b Update) int {
		if a.Security != b.Security {
			if a.Security {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Arch, b.Arch))
	})
	return out
}

// distroID is lsb_release's name, which unattended-upgrades uses.
func (f *facts) distroID() string {
	if f.Distro == "" {
		return ""
	}
	return strings.ToUpper(f.Distro[:1]) + f.Distro[1:]
}

// release is the Debian release a list belongs to, without what follows it.
func release(l List) string {
	n := l.Fields["n"]
	for _, end := range []string{"-updates", "-security", "-backports", "-backports-sloppy", "-proposed-updates", "/updates"} {
		n = strings.TrimSuffix(n, end)
	}
	return n
}

// findings judges the system as a whole. Sources get their problem here.
func (f *facts) findings(problems []sourceProblem, updates []Update) []Finding {
	out := []Finding{}
	active, bad, down := 0, 0, 0
	for i := range f.Sources {
		s := &f.Sources[i]
		if !s.Enabled {
			continue
		}
		active++
		entry := 0
		for j := range f.Sources[:i+1] {
			if f.Sources[j].File == s.File && (j == 0 || f.Sources[j-1].File != s.File || f.Sources[j-1].Line != f.Sources[j].Line) {
				entry++
			}
		}
		for _, p := range problems {
			if p.File == "" && s.is(p.URI, p.Suite) || p.File == s.File && p.Entry == entry {
				pr := p.Problem
				s.Problem = &pr
			}
		}
		if s.Problem != nil {
			bad++
			if s.Problem.Kind == SourceUnreachable {
				down++
			}
		}
	}
	if active > 1 && down == active {
		out = append(out, Finding{Kind: FindOffline, Severity: "warn", Count: down})
	} else {
		for _, s := range f.Sources {
			if s.Enabled && s.Problem != nil {
				sev := "warn"
				if s.Security && s.Problem.Kind != SourceUnreachable {
					sev = "crit"
				}
				out = append(out, Finding{Kind: FindSource, Severity: sev, File: s.File, Line: s.Line, Source: s.URI + " " + s.Suite, Problem: s.Problem})
			}
		}
	}
	for _, p := range problems { // of an entry that cannot be read at all
		if p.File != "" && !slices.ContainsFunc(f.Sources, func(s Source) bool { return s.Problem != nil && *s.Problem == p.Problem }) {
			pr := p.Problem
			out = append(out, Finding{Kind: FindSource, Severity: "crit", File: p.File, Line: p.Entry, Problem: &pr})
		}
	}
	if f.Lookup == 0 || f.Now-f.Lookup > oldLists {
		out = append(out, Finding{Kind: FindOldLists, Severity: "warn", Time: f.Lookup})
	}
	if f.Distro == "debian" && f.Codename != "" && f.Codename != "sid" {
		on, off := false, Finding{Kind: FindSecurity, Severity: "crit"}
		for _, s := range f.Sources {
			if !s.Security {
				continue
			}
			on = on || s.Enabled
			if !s.Enabled && off.File == "" {
				off.File, off.Line, off.Source = s.File, s.Line, s.URI+" "+s.Suite
			}
		}
		if !on {
			out = append(out, off)
		}
	}
	if m := f.mixed(); m != nil {
		out = append(out, *m)
	}
	half := []string{}
	for _, p := range f.Packages {
		switch p.State {
		case "half-installed", "unpacked", "half-configured", "triggers-awaited", "triggers-pending":
			half = append(half, p.Name+": "+p.State)
		}
	}
	if len(half) > 0 {
		out = append(out, Finding{Kind: FindInterrupted, Severity: "crit", Items: half[:min(len(half), 50)], Count: len(half)})
	}
	out = append(out, f.automatic(updates)...)
	return out
}

func (f *facts) automatic(updates []Update) []Finding {
	if !f.Auto.Installed || !f.Auto.On {
		return []Finding{{Kind: FindAutoOff, Severity: "info", Count: len(updates)}}
	}
	skipped := map[string]int{}
	for _, u := range updates {
		if !u.Automatic {
			skipped[u.Source]++
		}
	}
	out := []Finding{}
	for src, n := range skipped {
		out = append(out, Finding{Kind: FindAutoSkips, Severity: "info", Source: src, Count: n})
	}
	slices.SortFunc(out, func(a, b Finding) int { return cmp.Compare(a.Source, b.Source) })
	return out
}

// mixed finds sources of more than one Debian release.
func (f *facts) mixed() *Finding {
	rel := map[string]bool{}
	for _, l := range f.Lists {
		if l.Fields["o"] == "Debian" && release(l) != "" {
			rel[release(l)] = true
		}
	}
	if len(rel) < 2 {
		return nil
	}
	out := &Finding{Kind: FindMixed, Severity: "warn", Groups: map[string][]string{}}
	for r := range rel {
		out.Items = append(out.Items, r)
		if r != f.Codename {
			out.Groups[r] = []string{}
		}
	}
	slices.Sort(out.Items)
	for _, p := range f.Packages {
		pol := f.Policy[f.name(p)]
		if p.State != "installed" || pol == nil {
			continue
		}
		in := map[string]bool{}
		for _, o := range f.installedFrom(pol) {
			if l := f.list(o); l.Fields["o"] == "Debian" {
				in[release(l)] = true
			}
		}
		if in[f.Codename] {
			continue
		}
		for r := range in {
			if g, ok := out.Groups[r]; ok && len(g) < 300 {
				out.Groups[r] = append(g, p.Name)
			}
		}
	}
	return out
}
