package updwhy

import (
	"regexp"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Unattended is what is known of automatic updates.
type Unattended struct {
	Installed bool     `json:"installed"`
	On        bool     `json:"on"`
	Patterns  []string `json:"patterns"`
	Blocked   []string `json:"blocked"` // the names it must leave alone
	Last      *Run     `json:"last,omitempty"`
}

// Run is the last run of unattended-upgrades, from its log.
type Run struct {
	Time     int64    `json:"time"` // unix ms
	Failed   bool     `json:"failed"`
	Lines    []string `json:"lines"` // its warnings and errors, or what it said last
	Finished bool     `json:"finished"`
}

var logLine = lazyre.New(`^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d),\d+ (DEBUG|INFO|WARNING|ERROR|CRITICAL) (.*)$`)

// ParseUnattendedLog reads the last run from the end of the log; nil when
// there is none.
func ParseUnattendedLog(text string, loc *time.Location) *Run {
	var r *Run
	last := ""
	for l := range strings.SplitSeq(text, "\n") {
		m := logLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		msg := clip(display(m[3]), 300)
		at, err := time.ParseInLocation(time.DateTime, m[1], loc)
		if err != nil {
			continue
		}
		if m[3] == "Starting unattended upgrades script" {
			r = &Run{Time: at.UnixMilli(), Lines: []string{}}
		}
		if r == nil {
			continue // the begin of this run is not in the part that was read
		}
		last = msg
		switch m[2] {
		case "ERROR", "CRITICAL":
			r.Failed = true
			fallthrough
		case "WARNING":
			if len(r.Lines) < 20 {
				r.Lines = append(r.Lines, msg)
			}
		}
		if m[3] == "All upgrades installed" || strings.HasPrefix(m[3], "No packages found that can be upgraded unattended") {
			r.Finished = true
		}
		if strings.HasPrefix(m[3], "Installing the upgrades failed") {
			r.Failed = true
		}
	}
	if r != nil && len(r.Lines) == 0 && last != "" {
		r.Lines = append(r.Lines, last)
	}
	return r
}

// parseUnattendedConf reads "apt-config dump --format '%f %v%n'" of its keys.
// An "Allowed-Origins" entry becomes the pattern it stands for.
func parseUnattendedConf(text string) (u Unattended) {
	u.Patterns, u.Blocked = []string{}, []string{}
	for l := range strings.SplitSeq(text, "\n") {
		k, v, ok := strings.Cut(l, " ")
		if !ok || v == "" || len(u.Patterns)+len(u.Blocked) > 500 {
			continue
		}
		switch k {
		case "Unattended-Upgrade::Origins-Pattern::":
			u.Patterns = append(u.Patterns, v)
		case "Unattended-Upgrade::Allowed-Origins::":
			if o, a, ok := strings.Cut(v, ":"); ok {
				u.Patterns = append(u.Patterns, "origin="+o+",archive="+a)
			}
		case "Unattended-Upgrade::Package-Blacklist::":
			u.Blocked = append(u.Blocked, v)
		}
	}
	return u
}

var patternKeys = map[string]string{"o": "o", "origin": "o", "l": "l", "label": "l", "a": "a", "suite": "a", "archive": "a",
	"c": "c", "component": "c", "n": "n", "codename": "n", "site": "site"}

// takes reports whether automatic updates are set to install from l.
func (u *Unattended) takes(l List, id, codename string) bool {
	repl := strings.NewReplacer("${distro_id}", id, "${distro_codename}", codename)
pattern:
	for _, p := range u.Patterns {
		for kv := range strings.SplitSeq(repl.Replace(p), ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
			field := patternKeys[strings.TrimSpace(k)]
			if !ok || field == "" || !glob(strings.TrimSpace(v), l.Fields[field]) {
				continue pattern
			}
		}
		return true
	}
	return false
}

// skips reports whether a name is on its list of names to leave alone.
func (u *Unattended) skips(name string) bool {
	for _, b := range u.Blocked {
		if re, err := regexp.Compile("^(?:" + b + ")"); err == nil && re.MatchString(name) {
			return true
		}
	}
	return false
}
