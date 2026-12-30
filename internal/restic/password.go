package restic

import (
	"crypto/rand"
	"strings"
	"unicode"
)

// letters of a password: none that is easily taken for another on paper.
const letters = "abcdefghijkmnpqrstuvwxyz23456789"

// NewPassword makes a password of 32 characters (160 bits) in groups, easy to
// type from paper.
func NewPassword() string {
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	var b strings.Builder
	for i, c := range raw {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(letters[int(c)%len(letters)])
	}
	return b.String()
}

// Tail is what the user types back to show that the kit is saved.
func Tail(password string) string { return password[max(0, len(password)-9):] }

// SameTail says whether typed is the Tail of a password.
func SameTail(password, typed string) bool {
	norm := func(s string) string {
		return strings.ToLower(strings.Map(func(r rune) rune {
			if r == '-' || unicode.IsSpace(r) {
				return -1
			}
			return r
		}, s))
	}
	return password != "" && norm(typed) == norm(Tail(password))
}
