package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// areas are the commands that read one part of Hearth, each with its route.
var areas = []string{"restore", "backups", "config", "updates", "permissions", "shares", "tailscale", "launcher", "ai"}

func init() {
	for _, name := range areas {
		commands[name] = func(ctx context.Context, c *client, asJSON bool, w io.Writer) error {
			body, err := c.get(ctx, "/api/v1/areas/"+name)
			if err != nil {
				return err
			}
			if asJSON {
				return raw(w, body)
			}
			return show(w, body)
		}
	}
}

// field keeps the order in which hearthd named things.
type field struct {
	name  string
	value any // string, []any or []field
}

// ordered reads one JSON value.
func ordered(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('{'):
		out := []field{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return nil, err
			}
			v, err := ordered(d)
			if err != nil {
				return nil, err
			}
			name, _ := k.(string)
			out = append(out, field{name, v})
		}
		_, err = d.Token()
		return out, err
	case json.Delim('['):
		out := []any{}
		for d.More() {
			v, err := ordered(d)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		_, err = d.Token()
		return out, err
	}
	switch v := t.(type) {
	case nil:
		return "", nil
	case bool:
		if v {
			return "yes", nil
		}
		return "no", nil
	}
	return fmt.Sprint(t), nil
}

// show prints an answer: what stands alone first, then a table for each list.
func show(w io.Writer, body []byte) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	v, err := ordered(d)
	top, ok := v.([]field)
	if err != nil || !ok {
		return errors.New("unexpected answer")
	}
	var lists []field
	for _, f := range top {
		if l, ok := f.value.([]any); ok {
			lists = append(lists, field{f.name, l})
			continue
		}
		if sub, ok := f.value.([]field); ok {
			lists = append(lists, field{f.name, []any{sub}})
			continue
		}
		if _, err := fmt.Fprintf(w, "%s: %s\n", words(f.name), clean(flat(f.value))); err != nil {
			return err
		}
	}
	for _, f := range lists {
		l, _ := f.value.([]any)
		if _, err := fmt.Fprintf(w, "\n%s\n", words(f.name)); err != nil {
			return err
		}
		if err := rows(w, l); err != nil {
			return err
		}
	}
	return nil
}

func rows(w io.Writer, l []any) error {
	if len(l) == 0 {
		_, err := fmt.Fprintln(w, "none")
		return err
	}
	var head []string
	for _, x := range l {
		fs, ok := x.([]field)
		if !ok { // plain texts
			for _, x := range l {
				if _, err := fmt.Fprintln(w, clean(flat(x))); err != nil {
					return err
				}
			}
			return nil
		}
		for _, f := range fs {
			if !slices.Contains(head, f.name) {
				head = append(head, f.name)
			}
		}
	}
	cells := make([][]string, 0, len(l))
	for _, x := range l {
		row := make([]string, len(head))
		fs, _ := x.([]field)
		for _, f := range fs {
			row[slices.Index(head, f.name)] = clip(flat(f.value))
		}
		cells = append(cells, row)
	}
	names := make([]string, len(head))
	for i, h := range head {
		names[i] = strings.ToUpper(words(h))
	}
	return table(w, names, cells)
}

// words turns a name of a field into words. It is Hearth's, but it is cleaned
// like the rest.
func words(s string) string { return clean(strings.ReplaceAll(s, "_", " ")) }

// flat is a value on one line.
func flat(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		l := make([]string, len(x))
		for i := range x {
			l[i] = flat(x[i])
		}
		return strings.Join(l, ", ")
	case []field:
		l := make([]string, len(x))
		for i, f := range x {
			l[i] = words(f.name) + " " + flat(f.value)
		}
		return strings.Join(l, ", ")
	}
	return ""
}

const maxCell = 70 // --json has all of it

func clip(s string) string {
	if utf8.RuneCountInString(s) <= maxCell {
		return s
	}
	return string([]rune(s)[:maxCell-1]) + "…"
}
