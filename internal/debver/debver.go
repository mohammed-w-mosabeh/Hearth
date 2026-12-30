// Package debver orders Debian version numbers as dpkg does
// (deb-version(7)).
package debver

import (
	"cmp"
	"strings"
)

// Compare returns -1, 0 or 1, as a is older than, the same as or newer
// than b.
func Compare(a, b string) int {
	ea, ua, ra := split(a)
	eb, ub, rb := split(b)
	return cmp.Or(number(ea, eb), part(ua, ub), part(ra, rb))
}

func split(v string) (epoch, upstream, revision string) {
	if e, rest, ok := strings.Cut(v, ":"); ok {
		epoch, v = e, rest
	}
	if i := strings.LastIndexByte(v, '-'); i >= 0 {
		return epoch, v[:i], v[i+1:]
	}
	return epoch, v, ""
}

// Upstream is the version of the program itself, without Debian's parts.
func Upstream(v string) string { _, u, _ := split(v); return u }

func digit(c byte) bool { return c >= '0' && c <= '9' }

// order sorts what is not a digit: ~ before the end, letters before signs.
func order(s string) int {
	if s == "" || digit(s[0]) {
		return 0
	}
	switch c := s[0]; {
	case c == '~':
		return -1
	case c|0x20 >= 'a' && c|0x20 <= 'z':
		return int(c)
	default:
		return int(c) + 256
	}
}

func part(a, b string) int {
	for a != "" || b != "" {
		for a != "" && !digit(a[0]) || b != "" && !digit(b[0]) {
			if c := cmp.Compare(order(a), order(b)); c != 0 {
				return c
			}
			a, b = tail(a), tail(b)
		}
		na, nb := digits(a), digits(b)
		if c := number(a[:na], b[:nb]); c != 0 {
			return c
		}
		a, b = a[na:], b[nb:]
	}
	return 0
}

func tail(s string) string {
	if s == "" {
		return s
	}
	return s[1:]
}

func digits(s string) int {
	n := 0
	for n < len(s) && digit(s[n]) {
		n++
	}
	return n
}

// number compares digits of any length.
func number(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
}
