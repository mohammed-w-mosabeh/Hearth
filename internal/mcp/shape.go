package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// rec is one answer or a part of it: the fields in the order they were put.
// Tools fill it field by field from what hearthd says, so nothing is sent
// that a tool does not name.
type rec []field

type field struct {
	Name string
	Val  any // string, float64, bool, rec, []rec or []string
}

func (r *rec) put(name string, v any) {
	switch x := v.(type) {
	case nil:
		return
	case string:
		if x == "" {
			return
		}
	case int:
		v = float64(x)
	case []string:
		if len(x) == 0 {
			return
		}
	case []rec:
		if len(x) == 0 {
			return
		}
	case rec:
		if len(x) == 0 {
			return
		}
	}
	*r = append(*r, field{name, v})
}

// MarshalJSON keeps the order.
func (r rec) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range r {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := json.Marshal(f.Name)
		if err != nil {
			return nil, err
		}
		v, err := json.Marshal(f.Val)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// text is the same for a program that reads only text: a line for each field
// and each row.
func (r rec) text(b *strings.Builder, indent string) {
	for _, f := range r {
		b.WriteString(indent + f.Name + ":")
		switch v := f.Val.(type) {
		case rec:
			b.WriteByte('\n')
			v.text(b, indent+"  ")
		case []rec:
			b.WriteByte('\n')
			for _, row := range v {
				b.WriteString(indent + "- ")
				row.line(b)
				b.WriteByte('\n')
			}
		case []string:
			b.WriteByte('\n')
			for _, s := range v {
				b.WriteString(indent + "- " + flat(s) + "\n")
			}
		default:
			b.WriteString(" " + scalar(v) + "\n")
		}
	}
}

func (r rec) line(b *strings.Builder) {
	for i, f := range r {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(f.Name + ": ")
		switch v := f.Val.(type) {
		case rec:
			b.WriteByte('{')
			v.line(b)
			b.WriteByte('}')
		case []rec:
			for _, row := range v {
				b.WriteByte('{')
				row.line(b)
				b.WriteByte('}')
			}
		case []string:
			b.WriteString(flat(strings.Join(v, ", ")))
		default:
			b.WriteString(scalar(v))
		}
	}
}

func flat(s string) string { return strings.ReplaceAll(s, "\n", " / ") }

func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return flat(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// each changes every text in r; the names of the fields are ours.
func (r rec) each(do func(string) string) {
	for i := range r {
		switch v := r[i].Val.(type) {
		case string:
			r[i].Val = do(v)
		case []string:
			for j := range v {
				v[j] = do(v[j])
			}
		case rec:
			v.each(do)
		case []rec:
			for _, row := range v {
				row.each(do)
			}
		}
	}
}

// halve cuts the longest list in r and says so; false when none is left.
func (r *rec) halve() bool {
	at, most := -1, 1
	for i, f := range *r {
		n := 0
		switch v := f.Val.(type) {
		case []rec:
			n = len(v)
		case []string:
			n = len(v)
		}
		if n > most {
			at, most = i, n
		}
	}
	if at < 0 {
		for i, f := range *r {
			if v, ok := f.Val.(rec); ok && v.halve() {
				(*r)[i].Val = v
				return true
			}
		}
		return false
	}
	switch v := (*r)[at].Val.(type) {
	case []rec:
		(*r)[at].Val = v[:len(v)/2]
	case []string:
		(*r)[at].Val = v[:len(v)/2]
	}
	return true
}

// What hearthd answered, read without its types: this package must not
// import them, since they come with what changes things.
type node struct{ v any }

func parse(b []byte) (node, error) {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return node{}, err
	}
	return node{v}, nil
}

// at follows a path such as "network.ssid".
func (n node) at(path string) node {
	for _, k := range strings.Split(path, ".") {
		m, _ := n.v.(map[string]any)
		n = node{m[k]}
	}
	return n
}

func (n node) list(path string) []node {
	if path != "" {
		n = n.at(path)
	}
	l, _ := n.v.([]any)
	out := make([]node, len(l))
	for i, v := range l {
		out[i] = node{v}
	}
	return out
}

func (n node) texts(path string) []string {
	out := []string{}
	for _, x := range n.list(path) {
		if s, ok := x.v.(string); ok && s != "" {
			out = append(out, limit(s, 300))
		}
	}
	return out
}

func (n node) str(path string) string {
	s, _ := n.at(path).v.(string)
	return s
}

func (n node) num(path string) float64 {
	f, _ := n.at(path).v.(float64)
	return f
}

func (n node) is(path string) bool {
	b, _ := n.at(path).v.(bool)
	return b
}

func (n node) has(path string) bool { return n.at(path).v != nil }

func limit(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// pick copies fields out of n. A field is "path", "path>name", and in front
// of ">" an optional ":" with how to say it: size (bytes), time, pct, or
// yes (a truth that is only told when it is so).
func (n node) pick(fields ...string) rec {
	var out rec
	for _, f := range fields {
		path, name, ok := strings.Cut(f, ">")
		path, how, _ := strings.Cut(path, ":")
		if !ok {
			name = path[strings.LastIndexByte(path, '.')+1:]
		}
		v := n.at(path).v
		switch x := v.(type) {
		case float64:
			switch how {
			case "size":
				out.put(name, size(x))
			case "time":
				out.put(name, clock(x))
			default:
				out.put(name, math.Round(x*100)/100)
			}
		case bool:
			if how != "yes" || x {
				out.put(name, x)
			}
		case string:
			if how == "time" {
				if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
					x = t.Local().Format(time.RFC3339)
				}
			}
			out.put(name, limit(x, 1000))
		case []any:
			out.put(name, n.texts(path))
		}
	}
	return out
}

func size(b float64) string {
	for _, u := range []string{"B", "kB", "MB", "GB", "TB"} {
		if math.Abs(b) < 1000 || u == "TB" {
			return strconv.FormatFloat(math.Round(b*10)/10, 'f', -1, 64) + " " + u
		}
		b /= 1000
	}
	return ""
}

// clock says a time in Unix ms; 0 is never.
func clock(ms float64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(int64(ms)).Format(time.RFC3339)
}
