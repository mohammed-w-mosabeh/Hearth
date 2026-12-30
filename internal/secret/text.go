package secret

import (
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

var (
	// An authorization header's value is two words.
	scheme = lazyre.New(`(?i)\b(bearer|basic|digest|negotiate)(\s+)[A-Za-z0-9._~+/=-]{8,}`)
	// name=value, name: value, "name":"value" and --name value, where the
	// name holds a word of S19's list or ends as a connection string does.
	assigned = lazyre.New(`(?i)([\w.-]*(?:pass|pwd|token|secret|key|auth|cred)[\w.-]*|[\w.-]+_(?:url|uri|dsn))(["']?\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s"',;&]+)`)
	option   = lazyre.New(`(?i)(--?[\w-]*(?:pass|pwd|token|secret|key|auth|cred)[\w-]*\s+)("[^"]*"|'[^']*'|[^\s"',;&-][^\s"',;&]*)`)
	// What common services call their own keys, whatever stands before.
	known = lazyre.New(`\b(?:gh[opsur]_|github_pat_|glpat-|sk-|xox[abeoprs]-|AKIA|ASIA|AIza|ya29\.|npm_|pypi-|dop_v1_|tskey-|hearth_|eyJ)[A-Za-z0-9._=-]{10,}`)
	// A line of base64, as in a key file.
	base64Line = lazyre.New(`[A-Za-z0-9+/]{60,}={0,2}`)
	word32     = lazyre.New(`[A-Za-z0-9_-]{32,}`)
)

// mixed reports whether s has capitals, small letters and digits: made by
// chance, not by a person, and not a hash either, which has one case.
func mixed(s string) bool {
	return strings.ContainsAny(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") && strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyz") && strings.ContainsAny(s, "0123456789")
}

// Text masks what looks like a secret inside text that somebody else wrote,
// such as a log line. It would rather mask too much: "keyboard: us" loses its
// value as well.
func Text(s string) string {
	s = userinfo.ReplaceAllStringFunc(s, func(m string) string {
		return m[:strings.Index(m, "://")+3] + Mask + "@"
	})
	s = scheme.ReplaceAllString(s, "${1}${2}"+Mask)
	s = known.ReplaceAllString(s, Mask)
	s = assigned.ReplaceAllString(s, "${1}${2}"+Mask)
	s = option.ReplaceAllString(s, "${1}"+Mask)
	hide := func(m string) string {
		if mixed(m) {
			return Mask
		}
		return m
	}
	return word32.ReplaceAllStringFunc(base64Line.ReplaceAllStringFunc(s, hide), hide)
}
