package restic

import (
	"cmp"
	"strings"
)

// HostName keeps a machine's name to what restic takes as an argument.
func HostName(h string) string {
	h = strings.Trim(strings.Map(func(r rune) rune {
		if r < 128 && (r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return r
		}
		return '-'
	}, h), "-.")
	return cmp.Or(h[:min(len(h), 60)], "machine")
}
