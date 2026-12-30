// Package samba is hearthd's side of the shared folders (docs/specs/plus.md
// C6, SECURITY S35): what is shared, with whom, and what is wrong with it;
// sharing a folder of the user's own; and trying a share as a client would.
//
// The shares in smb.conf are shown and never changed. Hearth makes user
// shares only, through "net usershare" and with guests off.
package samba

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Conf is what smb.conf says, as testparm reads it.
type Conf struct {
	Host       string   `json:"host"`       // the name other devices see
	SMB1       bool     `json:"smb1"`       // the old protocol is let in
	Protocol   string   `json:"protocol"`   // the oldest one that is let in
	Interfaces []string `json:"interfaces"` // empty: all
	Guests     bool     `json:"guests"`     // unknown people are let in as guests
	MaxShares  int      `json:"max_shares"` // of user shares; 0: none can be made
}

// confShare is a section of smb.conf.
type confShare struct {
	name string
	keys map[string]string
}

const (
	maxSections = 500
	maxText     = 1024
)

func clip(s string) string {
	s = strings.ToValidUTF8(s, "\ufffd")
	if len(s) <= maxText {
		return s
	}
	i := maxText
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}

// sections reads what testparm -s -v prints. Names of settings are lower
// case there; a line that is neither a section nor a setting is left out.
func sections(out string) (global map[string]string, shares []confShare) {
	global = map[string]string{}
	var cur map[string]string
	for l := range strings.Lines(out) {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if l[0] == '[' && l[len(l)-1] == ']' {
			name := clip(l[1 : len(l)-1])
			if strings.EqualFold(name, "global") {
				cur = global
				continue
			}
			if len(shares) == maxSections {
				return global, shares
			}
			cur = map[string]string{}
			shares = append(shares, confShare{name, cur})
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if cur == nil || !ok {
			continue
		}
		cur[strings.ToLower(strings.TrimSpace(k))] = clip(strings.TrimSpace(v))
	}
	return global, shares
}

func yes(v string) bool {
	switch strings.ToLower(v) {
	case "yes", "true", "1", "on":
		return true
	}
	return false
}

// words splits a list of smb.conf, where quotes hold a name together.
func words(v string) []string {
	out := []string{}
	quoted := false
	for _, w := range strings.FieldsFunc(v, func(r rune) bool {
		if r == '"' {
			quoted = !quoted
		}
		return !quoted && (r == ',' || r == ' ' || r == '\t' || r == ';')
	}) {
		if w = strings.ReplaceAll(w, `"`, ""); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// old are the protocols before SMB2.
var old = []string{"CORE", "COREPLUS", "LANMAN1", "LANMAN2", "NT1"}

func conf(global map[string]string) Conf {
	c := Conf{Host: global["netbios name"], Protocol: strings.ToUpper(global["server min protocol"]), Interfaces: []string{}}
	c.SMB1 = slices.Contains(old, c.Protocol)
	if yes(global["bind interfaces only"]) {
		c.Interfaces = words(global["interfaces"])
	}
	g := strings.ToLower(global["map to guest"])
	c.Guests = g != "" && g != "never"
	c.MaxShares, _ = strconv.Atoi(global["usershare max shares"])
	return c
}
