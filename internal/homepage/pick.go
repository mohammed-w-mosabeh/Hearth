package homepage

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A path picks values out of a JSON answer. It is a small, closed language:
//
//	a.b            the member b of the member a
//	["a.b"]        a member whose name has dots
//	[2], [-1]      an element, from the end when negative
//	[*]            every element of a list, or every member of an object
//	[?a.b=x]       every element whose a.b is x; also !=, [?a] for "there and
//	               not empty, zero or false", and [?!a] for the opposite
//
// It has no way to call, compute or loop, so a path from a file or a form
// costs no more than the answer's size times its number of steps.

type step struct {
	key    string // a member
	index  int    // an element, when kind is '#'
	kind   byte   // '.', '#', '*', '?'
	filter []step // for '?'
	op     string // "", "=", "!=", "!"
	value  string
}

const (
	maxPath  = 200
	maxSteps = 12
)

var errPath = errors.New("not a path")

func parsePath(s string) ([]step, error) {
	if len(s) > maxPath || !textOK(s, 0, maxPath) {
		return nil, errPath
	}
	return parseSteps(s, true)
}

func parseSteps(s string, filters bool) ([]step, error) {
	var out []step
	for first := true; s != ""; first = false {
		if len(out) >= maxSteps {
			return nil, errPath
		}
		if s[0] == '[' {
			st, rest, err := parseBracket(s, filters)
			if err != nil {
				return nil, err
			}
			out, s = append(out, st), rest
			continue
		}
		if !first {
			if s[0] != '.' {
				return nil, errPath
			}
			s = s[1:]
		}
		end := strings.IndexAny(s, ".[]")
		if end < 0 {
			end = len(s)
		}
		if end == 0 || strings.ContainsAny(s[:end], `"?*=`) {
			return nil, errPath
		}
		out, s = append(out, step{kind: '.', key: s[:end]}), s[end:]
	}
	return out, nil
}

func parseBracket(s string, filters bool) (step, string, error) {
	if strings.HasPrefix(s, `["`) {
		end := strings.Index(s[2:], `"]`)
		if end < 1 {
			return step{}, "", errPath
		}
		return step{kind: '.', key: s[2 : 2+end]}, s[4+end:], nil
	}
	if strings.HasPrefix(s, "[?") {
		end := strings.IndexByte(s, ']')
		if end < 0 || !filters {
			return step{}, "", errPath
		}
		in, st := s[2:end], step{kind: '?'}
		if i := strings.IndexByte(in, '='); i > 0 {
			st.op, st.value = "=", in[i+1:]
			if in = in[:i]; strings.HasSuffix(in, "!") {
				st.op, in = "!=", in[:len(in)-1]
			}
		} else if strings.HasPrefix(in, "!") {
			st.op, in = "!", in[1:]
		}
		var err error
		if st.filter, err = parseSteps(in, false); err != nil || len(st.filter) == 0 {
			return step{}, "", errPath
		}
		return st, s[end+1:], nil
	}
	end := strings.IndexByte(s, ']')
	if end < 2 {
		return step{}, "", errPath
	}
	if s[1:end] == "*" {
		return step{kind: '*'}, s[end+1:], nil
	}
	n, err := strconv.Atoi(s[1:end])
	if err != nil || n < -10000 || n > 10000 {
		return step{}, "", errPath
	}
	return step{kind: '#', index: n}, s[end+1:], nil
}

// walk returns what the steps reach. many tells that a step went over
// several values, so that "nothing" is a count of zero and not a mistake.
func walk(v any, steps []step) (out []any, many bool) {
	out = []any{v}
	for _, st := range steps {
		var next []any
		for _, x := range out {
			switch st.kind {
			case '.':
				if m, ok := x.(map[string]any); ok {
					if y, ok := m[st.key]; ok {
						next = append(next, y)
					}
				}
			case '#':
				if l, ok := x.([]any); ok {
					i := st.index
					if i < 0 {
						i += len(l)
					}
					if i >= 0 && i < len(l) {
						next = append(next, l[i])
					}
				}
			default:
				many = true
				for _, y := range members(x) {
					if st.kind == '*' || st.keeps(y) {
						next = append(next, y)
					}
				}
			}
		}
		out = next
	}
	return out, many
}

func members(x any) []any {
	switch x := x.(type) {
	case []any:
		return x
	case map[string]any:
		out := make([]any, 0, len(x))
		for _, y := range x {
			out = append(out, y)
		}
		return out
	}
	return nil
}

func (st step) keeps(x any) bool {
	got, _ := walk(x, st.filter)
	switch st.op {
	case "=":
		return len(got) > 0 && scalar(got[0]) == st.value
	case "!=":
		return len(got) == 0 || scalar(got[0]) != st.value
	case "!":
		return len(got) == 0 || empty(got[0])
	}
	return len(got) > 0 && !empty(got[0])
}

func scalar(x any) string {
	switch x := x.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func empty(x any) bool {
	switch x := x.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case json.Number:
		f, err := x.Float64()
		return err == nil && f == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// number reads one value as a number: a number, a number in a string, a
// yes or no as 1 or 0, or a date as Unix seconds.
func number(x any) (float64, bool) {
	var f float64
	var err error
	switch x := x.(type) {
	case json.Number:
		f, err = x.Float64()
	case string:
		s := strings.TrimSuffix(strings.TrimSpace(x), "%")
		if f, err = strconv.ParseFloat(s, 64); err != nil {
			var t time.Time
			if t, err = time.Parse(time.RFC3339, x); err == nil {
				f = float64(t.Unix())
			}
		}
	case bool:
		if x {
			f = 1
		}
	default:
		return 0, false
	}
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// Ways to make one number of what a path reaches.
const (
	opValue = ""      // the first
	opCount = "count" // how many; of a single list or object, its size
	opSum   = "sum"
)

// pick makes one number out of an answer.
func pick(v any, path, op, is string) (float64, bool) {
	steps, err := parsePath(path)
	if err != nil {
		return 0, false
	}
	got, many := walk(v, steps)
	if is != "" {
		got = slices.DeleteFunc(got, func(x any) bool { return scalar(x) != is })
	}
	switch op {
	case opCount:
		if !many {
			if len(got) == 0 {
				return 0, false
			}
			switch x := got[0].(type) {
			case []any:
				return float64(len(x)), true
			case map[string]any:
				return float64(len(x)), true
			case nil: // an empty list, as Go programs write it
				return 0, true
			}
			return 0, false
		}
		return float64(len(got)), true
	case opSum:
		sum := 0.0
		for _, x := range got {
			f, ok := number(x)
			if !ok {
				return 0, false
			}
			sum += f
		}
		return sum, many || len(got) > 0
	}
	if len(got) == 0 {
		return 0, false
	}
	return number(got[0])
}
