package updwhy

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Source is one suite of one source of packages, as apt's files name it.
type Source struct {
	File       string   `json:"file"`
	Line       int      `json:"line"`
	Enabled    bool     `json:"enabled"`
	URI        string   `json:"uri"` // without a name or password in it
	Suite      string   `json:"suite"`
	Components []string `json:"components"`
	SignedBy   string   `json:"signed_by,omitempty"`
	Problem    *Problem `json:"problem,omitempty"`
	Updates    int      `json:"updates"`  // waiting from here
	Security   bool     `json:"security"` // the distribution's security updates

	raw  string // the address as written, only for apt itself
	arch string
	key  string // as written: a file, a fingerprint or the key itself
}

const (
	maxSourceFile = 1 << 20
	maxSources    = 500
)

var sourceFile = lazyre.New(`^[A-Za-z0-9_.-]+\.(list|sources)$`)

// readSources reads /etc/apt/sources.list and sources.list.d below root.
func readSources(root string) []Source {
	var out []Source
	add := func(name string) {
		b, err := readFile(filepath.Join(root, name), maxSourceFile)
		if err != nil {
			return
		}
		if strings.HasSuffix(name, ".sources") {
			out = append(out, parseDeb822(name, string(b))...)
		} else {
			out = append(out, parseList(name, string(b))...)
		}
	}
	add("/etc/apt/sources.list")
	files, _ := os.ReadDir(filepath.Join(root, "/etc/apt/sources.list.d"))
	for _, f := range files {
		if sourceFile.MatchString(f.Name()) {
			add("/etc/apt/sources.list.d/" + f.Name())
		}
	}
	if len(out) > maxSources {
		out = out[:maxSources]
	}
	return out
}

func readFile(name string, limit int64) ([]byte, error) {
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > limit {
		return nil, os.ErrInvalid
	}
	return os.ReadFile(name) // #nosec G304 -- a fixed system file, below a test's root
}

var userinfo = lazyre.New(`://[^/\s'"]*@`)

// display takes out the name and password that some addresses carry.
func display(text string) string { return userinfo.ReplaceAllString(text, "://") }

var listLine = lazyre.New(`^(#+\s*)?deb\s+(?:\[([^\]]*)\]\s+)?([a-z][a-z0-9+.-]*:\S+)\s+(\S+)((?:\s+[A-Za-z0-9/._-]+)*)\s*(?:#.*)?$`)

// parseList reads the one-line style. A line that is commented out is a
// source that is switched off.
func parseList(file, text string) []Source {
	var out []Source
	for i, l := range strings.Split(text, "\n") {
		m := listLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		s := Source{File: file, Line: i + 1, Enabled: m[1] == "", URI: display(m[3]), raw: m[3], Suite: m[4], Components: strings.Fields(m[5])}
		for o := range strings.FieldsSeq(m[2]) {
			k, v, _ := strings.Cut(o, "=")
			switch strings.ToLower(k) {
			case "signed-by":
				s.SignedBy, s.key = v, v
			case "arch":
				s.arch = v
			}
		}
		if (len(s.Components) == 0) != strings.HasSuffix(s.Suite, "/") {
			continue // a sentence that begins like a source
		}
		if host, _, _ := strings.Cut(strings.TrimPrefix(s.URI, "http://"), "/"); !s.Enabled && !strings.ContainsAny(host, ".:") {
			continue // the same
		}
		out = append(out, s)
	}
	return out
}

// parseDeb822 reads the .sources style: one entry for each address and suite.
func parseDeb822(file, text string) []Source {
	var out []Source
	f, line := map[string]string{}, 0
	key := ""
	flush := func() {
		defer func() { f, line, key = map[string]string{}, 0, "" }()
		if !slices.Contains(strings.Fields(f["types"]), "deb") {
			return
		}
		on := true
		switch strings.ToLower(f["enabled"]) {
		case "no", "false", "without", "off", "disable", "0":
			on = false
		}
		key := strings.TrimSpace(f["signed-by"])
		shown := key
		if strings.Contains(key, "BEGIN PGP") {
			shown = "" // the key itself is in the file
		}
		for _, uri := range strings.Fields(f["uris"]) {
			for _, suite := range strings.Fields(f["suites"]) {
				if len(out) >= maxSources {
					return
				}
				out = append(out, Source{File: file, Line: line, Enabled: on, URI: display(uri), raw: uri, Suite: suite,
					Components: strings.Fields(f["components"]), SignedBy: shown, arch: f["architectures"], key: key})
			}
		}
	}
	for i, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(l, "\r")
		switch {
		case strings.TrimSpace(l) == "":
			flush()
		case l[0] == '#':
		case l[0] == ' ' || l[0] == '\t':
			if key != "" && len(f[key]) < 64<<10 {
				f[key] += "\n" + strings.TrimSpace(l)
			}
		default:
			k, v, ok := strings.Cut(l, ":")
			if !ok {
				key = ""
				continue
			}
			if line == 0 {
				line = i + 1
			}
			key = strings.ToLower(k)
			f[key] = strings.TrimSpace(v)
		}
	}
	flush()
	return out
}

// is reports whether apt's name for a list, its address and suite, is s.
func (s *Source) is(uri, suite string) bool {
	trim := func(u string) string { return strings.TrimRight(display(u), "/") }
	return trim(s.raw) == trim(uri) && strings.TrimRight(s.Suite, "/") == strings.TrimRight(suite, "/")
}

// suiteOf takes the suite out of apt's "suite/component", where a suite may
// itself hold a slash.
func suiteOf(dist string) string {
	if i := strings.LastIndexByte(dist, '/'); i > 0 {
		return dist[:i]
	}
	return dist
}

// Pin is one entry of apt's preferences.
type Pin struct {
	File     string
	Line     int
	Packages []string
	Pin      string
	Priority int
}

var pinFile = lazyre.New(`^[A-Za-z0-9_-]+(\.pref)?$`)

func readPins(root string) []Pin {
	var out []Pin
	add := func(name string) {
		if b, err := readFile(filepath.Join(root, name), maxSourceFile); err == nil && len(out) < 2000 {
			out = append(out, parsePins(name, string(b))...)
		}
	}
	files, _ := os.ReadDir(filepath.Join(root, "/etc/apt/preferences.d"))
	for _, f := range files {
		if pinFile.MatchString(f.Name()) {
			add("/etc/apt/preferences.d/" + f.Name())
		}
	}
	add("/etc/apt/preferences")
	return out
}

func parsePins(file, text string) []Pin {
	var out []Pin
	f, line := map[string]string{}, 0
	flush := func() {
		if n, err := strconv.Atoi(f["pin-priority"]); err == nil && f["package"] != "" && f["pin"] != "" {
			out = append(out, Pin{File: file, Line: line, Packages: strings.Fields(f["package"]), Pin: f["pin"], Priority: n})
		}
		f, line = map[string]string{}, 0
	}
	for i, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			flush()
			continue
		}
		if k, v, ok := strings.Cut(l, ":"); ok && l[0] != '#' {
			k = strings.ToLower(k)
			if k == "explanation" {
				continue
			}
			if line == 0 {
				line = i + 1
			}
			f[k] = strings.TrimSpace(v)
		}
	}
	flush()
	return out
}

// names reports whether the entry is for this package by name (apt's globs
// and /regular expressions/), and not for every package.
func (p *Pin) names(pkg string) bool {
	name, _, _ := strings.Cut(pkg, ":")
	for _, w := range p.Packages {
		if w == "*" {
			continue
		}
		if len(w) > 2 && w[0] == '/' && w[len(w)-1] == '/' {
			if re, err := regexp.Compile(w[1 : len(w)-1]); err == nil && re.MatchString(name) {
				return true
			}
			continue
		}
		w, _, _ = strings.Cut(w, ":")
		if ok, err := path.Match(w, name); err == nil && ok {
			return true
		}
	}
	return false
}

// covers reports whether the entry, for every package, sets the priority of
// this list.
func (p *Pin) covers(l List) bool {
	if !slices.Contains(p.Packages, "*") {
		return false
	}
	kind, rest, _ := strings.Cut(p.Pin, " ")
	rest = strings.TrimSpace(rest)
	switch kind {
	case "origin":
		return strings.Trim(rest, `"`) == l.Fields["site"]
	case "release":
		if !strings.Contains(rest, "=") { // "release trixie"
			return rest == l.Fields["a"] || rest == l.Fields["n"]
		}
		for kv := range strings.SplitSeq(rest, ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
			if !ok || !glob(strings.Trim(v, `"`), l.Fields[strings.TrimSpace(k)]) {
				return false
			}
		}
		return true
	}
	return false
}

func glob(pattern, s string) bool {
	// apt and unattended-upgrades use fnmatch, where * also takes a slash.
	ok, err := path.Match(strings.ReplaceAll(pattern, "/", "\x01"), strings.ReplaceAll(s, "/", "\x01"))
	return err == nil && ok
}
