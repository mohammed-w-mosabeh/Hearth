// Package loose reads JSON of programs whose form changes between versions:
// field by field, so that one that is missing, new or of another kind is
// empty and breaks nothing else.
package loose

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxText is the most a text keeps, in bytes.
const MaxText = 1024

// Obj is a JSON object.
type Obj map[string]json.RawMessage

// Read reads an object; anything else is an empty one, and ok is false.
func Read(b []byte) (o Obj, ok bool) {
	ok = json.Unmarshal(b, &o) == nil && o != nil
	return o, ok
}

// Text cuts s to MaxText and leaves control characters out.
func Text(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\ufffd"))
	if len(s) <= MaxText {
		return s
	}
	i := MaxText
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}

// Str is a text, "" when it is none.
func (o Obj) Str(key string) string {
	var s string
	if json.Unmarshal(o[key], &s) != nil {
		return ""
	}
	return Text(s)
}

// Bool is a yes or no, no when it is neither.
func (o Obj) Bool(key string) bool {
	var b bool
	return json.Unmarshal(o[key], &b) == nil && b
}

// Num is a number, 0 when it is none.
func (o Obj) Num(key string) float64 {
	var n float64
	if json.Unmarshal(o[key], &n) != nil {
		return 0
	}
	return n
}

// Obj is an object, empty when it is none.
func (o Obj) Obj(key string) Obj {
	x, _ := Read(o[key])
	return x
}

// List are the texts of a list, at most n; others in it are left out.
func (o Obj) List(key string, n int) []string {
	var l []json.RawMessage
	_ = json.Unmarshal(o[key], &l)
	out := []string{}
	for _, x := range l {
		var s string
		if len(out) < n && json.Unmarshal(x, &s) == nil && s != "" {
			out = append(out, Text(s))
		}
	}
	return out
}

// Time is in unix ms, 0 when there is none; Go's empty time is none.
func (o Obj) Time(key string) int64 {
	var t time.Time
	if json.Unmarshal(o[key], &t) != nil || t.Year() < 2000 || t.Year() > 9999 {
		return 0
	}
	return t.UnixMilli()
}

// Keys are sorted, so that the same answer gives the same page.
func (o Obj) Keys() []string {
	out := make([]string, 0, len(o))
	for k := range o {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Each are the objects in o, in the order of their keys.
func (o Obj) Each() []Obj {
	out := make([]Obj, 0, len(o))
	for _, k := range o.Keys() {
		out = append(out, o.Obj(k))
	}
	return out
}
