package homepage

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// secretName is SECURITY S19's pattern, for what names a query parameter.
var secretName = lazyre.New(`(?i)(pass|pwd|token|secret|key|auth|cred)`)

// CleanQuery drops the pairs named like a credential. It reads the raw query:
// url.Values silently skips a pair with a semicolon, which a server may honor.
func CleanQuery(raw string) (string, bool) {
	var kept []string
	dropped := false
	for _, pair := range strings.FieldsFunc(raw, func(r rune) bool { return r == '&' || r == ';' }) {
		name, _, _ := strings.Cut(pair, "=")
		if n, err := url.QueryUnescape(name); err == nil {
			name = n
		}
		if secretName.MatchString(name) {
			dropped = true
			continue
		}
		kept = append(kept, pair)
	}
	return strings.Join(kept, "&"), dropped
}

// CleanLink takes credentials out of an address (S19): query parameters
// named like one, and a fragment that holds one.
func CleanLink(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return s
	}
	query, dropped := CleanQuery(u.RawQuery)
	if dropped {
		u.RawQuery = query
	}
	if secretName.MatchString(u.Fragment) {
		u.Fragment, u.RawFragment = "", ""
		dropped = true
	}
	if !dropped {
		return s
	}
	return u.String()
}

// ExportCard is a card as it may leave this machine: its settings, without
// what looks like a key in an address the user typed. The keys themselves
// are never part of a card.
func ExportCard(raw json.RawMessage) json.RawMessage {
	c, err := ParseCard(raw)
	if err != nil || c == nil {
		return nil
	}
	if c.URL != "" {
		c.URL = CleanLink(c.URL)
	}
	if path, query, ok := strings.Cut(c.Path, "?"); ok {
		if clean, dropped := CleanQuery(query); dropped {
			if c.Path = path; clean != "" {
				c.Path += "?" + clean
			}
		}
	}
	b, err := json.Marshal(c)
	if err != nil {
		return nil
	}
	return b
}
