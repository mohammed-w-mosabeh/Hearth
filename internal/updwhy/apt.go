// Package updwhy explains updates: why one did not arrive, and what a
// waiting one brings (docs/specs/plus.md C2, SECURITY S30). It only reads.
// Everything apt says is asked for in the C locale with a fixed argv, by a
// process of its own (worker.go), and treated as text of a stranger.
package updwhy

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// maxLines bounds how much of an answer is read.
const maxLines = 200_000

var errAnswer = errors.New("apt gave an answer Hearth does not understand")

// Step is one package of a simulation.
type Step struct {
	Name string `json:"name"` // with :arch when it is not the machine's own
	Old  string `json:"old,omitempty"`
	New  string `json:"new,omitempty"`
	From string `json:"from,omitempty"` // the sources' names, as apt prints them
}

// Sim is what "apt-get -s" would do.
type Sim struct {
	Inst   []Step
	Remv   []Step
	Kept   []string
	Phased []string
	// Unfinished counts packages that dpkg left half done.
	Unfinished int
}

var (
	instRe       = lazyre.New(`^Inst (\S+) (?:\[([^\]\s]+)\] )?\((\S+) ?(.*?) ?\[[a-z0-9-]+\]\)`)
	remvRe       = lazyre.New(`^(?:Remv|Purg) (\S+) \[([^\]\s]+)\]`)
	unfinishedRe = lazyre.New(`^(\d+) not fully installed or removed\.$`)
	simName      = lazyre.New(`^[a-z0-9][a-z0-9+.-]+(:[a-z0-9-]+)?$`)
)

// parseSim reads the output of a simulation in the C locale.
func parseSim(out string) (*Sim, error) {
	s := &Sim{}
	var list *[]string
	known := false
	for i, l := range strings.Split(out, "\n") {
		if i > maxLines {
			return nil, errAnswer
		}
		if strings.HasPrefix(l, "  ") {
			if list != nil {
				for _, n := range strings.Fields(l) {
					if simName.MatchString(n) {
						*list = append(*list, n)
					}
				}
			}
			continue
		}
		list = nil
		switch {
		case l == "The following packages have been kept back:":
			list = &s.Kept
		case l == "The following upgrades have been deferred due to phasing:":
			list = &s.Phased
		case strings.HasPrefix(l, "Reading package lists..."):
			known = true
		default:
			if m := instRe.FindStringSubmatch(l); m != nil {
				s.Inst = append(s.Inst, Step{Name: m[1], Old: m[2], New: m[3], From: m[4]})
			} else if m := remvRe.FindStringSubmatch(l); m != nil {
				s.Remv = append(s.Remv, Step{Name: m[1], Old: m[2]})
			} else if m := unfinishedRe.FindStringSubmatch(l); m != nil {
				s.Unfinished, _ = strconv.Atoi(m[1])
			}
		}
	}
	if !known {
		return nil, errAnswer
	}
	return s, nil
}

// chain reads why an installation is impossible: apt's unmet dependencies
// and, from apt 3, its solver's steps. One step a line.
func chain(stdout, stderr string) []string {
	out := []string{}
	add := func(l string) {
		l = strings.Join(strings.Fields(l), " ")
		if l != "" && len(out) < 40 && !slices.Contains(out, l) {
			out = append(out, clip(l, 300))
		}
	}
	unmet := false
	for l := range strings.SplitSeq(stdout, "\n") {
		if l == "The following packages have unmet dependencies:" {
			unmet = true
			continue
		}
		if unmet && strings.HasPrefix(l, " ") {
			add(l)
		} else {
			unmet = false
		}
	}
	solver := false
	for l := range strings.SplitSeq(stderr, "\n") {
		switch {
		case strings.HasPrefix(l, "E: The following information from --solver 3.0"), // apt 3.0
			strings.HasPrefix(l, "E: Unable to satisfy dependencies."): // later ones
			solver = true
		case solver && strings.HasPrefix(l, "   "):
			if !strings.Contains(l, "Unable to satisfy dependencies.") {
				add(l)
			}
		default:
			solver = false
		}
	}
	return out
}

// Origin is one place a version is known from.
type Origin struct {
	Priority int
	URI      string // or the path of dpkg's own list
	Dist     string // suite/component; empty for dpkg's own list
}

// Version is one line of apt's version table.
type Version struct {
	Version   string
	Priority  int
	Phased    int // percent, -1 without phasing
	Installed bool
	From      []Origin
}

// Policy is apt's view of one package.
type Policy struct {
	Name      string
	Installed string
	Candidate string
	Versions  []Version
}

var (
	policyName = lazyre.New(`^([a-z0-9][a-z0-9+.-]+(?::[a-z0-9-]+)?):$`)
	policyVer  = lazyre.New(`^ (?:   |\*\*\*) (\S+) (-?\d+)(?: \(phased (\d+)%\))?$`)
	policyFrom = lazyre.New(`^ *(-?\d+) (\S+)(?: (\S+) .*Packages)?$`)
)

// parsePolicy reads "apt-cache policy NAME...".
func parsePolicy(out string) (map[string]*Policy, error) {
	list := map[string]*Policy{}
	var p *Policy
	for i, l := range strings.Split(out, "\n") {
		if i > maxLines*4 {
			return nil, errAnswer
		}
		if m := policyName.FindStringSubmatch(l); m != nil {
			p = &Policy{Name: m[1]}
			list[m[1]] = p
			continue
		}
		if p == nil {
			continue
		}
		if v, ok := strings.CutPrefix(l, "  Installed: "); ok {
			p.Installed = none(v)
		} else if v, ok := strings.CutPrefix(l, "  Candidate: "); ok {
			p.Candidate = none(v)
		} else if m := policyVer.FindStringSubmatch(l); m != nil {
			v := Version{Version: m[1], Phased: -1, Installed: strings.HasPrefix(l, " ***")}
			v.Priority, _ = strconv.Atoi(m[2])
			if m[3] != "" {
				v.Phased, _ = strconv.Atoi(m[3])
			}
			p.Versions = append(p.Versions, v)
		} else if m := policyFrom.FindStringSubmatch(l); m != nil && len(p.Versions) > 0 {
			o := Origin{URI: m[2], Dist: m[3]}
			o.Priority, _ = strconv.Atoi(m[1])
			v := &p.Versions[len(p.Versions)-1]
			v.From = append(v.From, o)
		}
	}
	return list, nil
}

func none(v string) string {
	if v == "(none)" {
		return ""
	}
	return v
}

// List is one package list apt has, with what its Release file says.
type List struct {
	Origin
	Fields map[string]string // o, a, n, l, c, v, b, and site
}

// parseLists reads "apt-cache policy" without a name.
func parseLists(out string) []List {
	var list []List
	for l := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(l, "Pinned packages:") {
			break
		}
		if m := policyFrom.FindStringSubmatch(l); m != nil {
			o := Origin{URI: m[2], Dist: m[3]}
			o.Priority, _ = strconv.Atoi(m[1])
			list = append(list, List{Origin: o, Fields: map[string]string{}})
			continue
		}
		if len(list) == 0 {
			continue
		}
		f := list[len(list)-1].Fields
		if v, ok := strings.CutPrefix(l, "     release "); ok {
			for kv := range strings.SplitSeq(v, ",") {
				if k, v, ok := strings.Cut(kv, "="); ok {
					f[k] = v
				}
			}
		} else if v, ok := strings.CutPrefix(l, "     origin "); ok {
			f["site"] = v
		}
	}
	// apt's own first entry is dpkg's list.
	return slices.DeleteFunc(list, func(l List) bool { return l.Dist == "" && strings.HasPrefix(l.URI, "/") })
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") + "…"
	}
	return s
}

// ParseSim, ParsePolicy and Chain read apt's answers for restore points,
// which ask the same questions (internal/points).
func ParseSim(out string) (*Sim, error) { return parseSim(out) }

// ParsePolicy reads "apt-cache policy NAME...".
func ParsePolicy(out string) (map[string]*Policy, error) { return parsePolicy(out) }

// Chain reads why an installation is impossible.
func Chain(stdout, stderr string) []string { return chain(stdout, stderr) }
