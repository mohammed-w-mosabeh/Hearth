// Package dpkgdb reads dpkg's and apt's own lists of packages. It stands alone
// so that the root programs need nothing else for them.
package dpkgdb

import (
	"bufio"
	"io"
	"strconv"
	"strings"
)

// Package is one package dpkg knows, installed or with config files left.
type Package struct {
	Name         string `json:"name"`
	Arch         string `json:"arch"`
	Version      string `json:"version"`
	State        string `json:"state"` // installed, config-files, half-installed, unpacked, ...
	Hold         bool   `json:"hold,omitempty"`
	Auto         bool   `json:"auto,omitempty"` // installed as a dependency (apt-mark auto)
	Essential    bool   `json:"essential,omitempty"`
	Protected    bool   `json:"protected,omitempty"`
	Priority     string `json:"priority,omitempty"`
	Section      string `json:"section,omitempty"`
	InstalledKiB int64  `json:"installed_kib,omitempty"`
	Source       string `json:"source,omitempty"`
	Maintainer   string `json:"maintainer,omitempty"`
	Summary      string `json:"summary,omitempty"`
	Depends      string `json:"depends,omitempty"`
	Provides     string `json:"provides,omitempty"`
}

// ID is "name:arch", as dpkg and apt name a package.
func (p Package) ID() string { return p.Name + ":" + p.Arch }

// Undeletable reports why removing p must be refused (SECURITY S16), or "".
func (p Package) Undeletable() string {
	switch {
	case p.Name == "hearth":
		return "hearth"
	case p.Essential:
		return "essential"
	case p.Protected:
		return "protected"
	case p.Priority == "required":
		return "required"
	}
	return ""
}

// maxField bounds a kept field; Depends lines can be long, but not this.
const maxField = 4096

// ParseStatus reads dpkg's status file. Packages that are not installed
// (state "not-installed", left from a purge) are skipped.
func ParseStatus(r io.Reader) ([]Package, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var out []Package
	var p Package
	var key string
	flush := func() {
		if p.Name != "" && p.State != "" && p.State != "not-installed" {
			out = append(out, p)
		}
		p, key = Package{}, ""
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			flush()
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			if key == "Depends" && len(p.Depends) < maxField {
				p.Depends += " " + strings.TrimSpace(line)
			}
			continue // other continuations (descriptions, conffiles) are not kept
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, v = k, strings.TrimSpace(v)
		switch k {
		case "Package":
			p.Name = v
		case "Architecture":
			p.Arch = v
		case "Version":
			p.Version = v
		case "Status": // want flag state, e.g. "hold ok installed"
			if f := strings.Fields(v); len(f) == 3 {
				p.Hold, p.State = f[0] == "hold", f[2]
			}
		case "Essential":
			p.Essential = v == "yes"
		case "Protected":
			p.Protected = v == "yes"
		case "Priority":
			p.Priority = v
		case "Section":
			p.Section = v
		case "Installed-Size":
			p.InstalledKiB, _ = strconv.ParseInt(v, 10, 64)
		case "Source":
			p.Source, _, _ = strings.Cut(v, " ") // "src (version)"
		case "Maintainer":
			p.Maintainer = clip(v)
		case "Description":
			p.Summary = clip(v)
		case "Provides":
			p.Provides = clip(v)
		case "Depends", "Pre-Depends":
			if p.Depends != "" {
				p.Depends += ", "
			}
			p.Depends = clip(p.Depends + v)
			key = "Depends"
		}
	}
	flush()
	return out, sc.Err()
}

func clip(s string) string {
	if len(s) > maxField {
		return s[:maxField]
	}
	return s
}

// ParseExtendedStates reads apt's extended_states: the "name:arch" of
// every package marked Auto-Installed.
func ParseExtendedStates(r io.Reader) (map[string]bool, error) {
	auto := map[string]bool{}
	sc := bufio.NewScanner(r)
	var name, arch string
	var on bool
	flush := func() {
		if name != "" && on {
			auto[name+":"+arch] = true
		}
		name, arch, on = "", "", false
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			flush()
			continue
		}
		k, v, _ := strings.Cut(line, ":")
		switch v = strings.TrimSpace(v); k {
		case "Package":
			name = v
		case "Architecture":
			arch = v
		case "Auto-Installed":
			on = v == "1"
		}
	}
	flush()
	return auto, sc.Err()
}
