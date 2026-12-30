// Package flatperm shows and changes what Flatpak apps may reach
// (docs/specs/plus.md C5, SECURITY S34). It reads an app's own metadata, the
// overrides at every level and the portal's permission store, puts them
// together the way Flatpak does, and says in fixed rules what that means.
// Changes go into the user's own overrides or the permission store; the old
// state is kept first, so each can be undone.
package flatperm

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// maxFile bounds a metadata or override file.
const maxFile = 256 << 10

// The groups Hearth understands.
const (
	groupContext = "Context"
	groupSession = "Session Bus Policy"
	groupSystem  = "System Bus Policy"
	groupUSB     = "USB Devices"
)

var errNotKeyfile = errors.New("flatperm: not a key file")

// keyfile is a GLib key file as lines, so that a change leaves everything
// else in it as it is.
type keyfile struct{ lines []string }

func parseKeyfile(b []byte) (*keyfile, error) {
	if len(b) > maxFile || bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return nil, errNotKeyfile
	}
	s := string(b)
	if s == "" {
		return &keyfile{}, nil
	}
	return &keyfile{lines: strings.Split(strings.TrimSuffix(s, "\n"), "\n")}, nil
}

// readKeyfile reads a file; one that is not there is empty.
func readKeyfile(path string) (*keyfile, []byte, error) {
	f, err := os.Open(path) // #nosec G304 -- a Flatpak installation's own file
	if errors.Is(err, os.ErrNotExist) {
		return &keyfile{}, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, nil, errNotKeyfile
	}
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, nil, err
	}
	if b == nil {
		b = []byte{}
	}
	k, err := parseKeyfile(b)
	return k, b, err
}

func (k *keyfile) bytes() []byte {
	if len(k.lines) == 0 {
		return nil
	}
	return []byte(strings.Join(k.lines, "\n") + "\n")
}

func groupOf(line string) (string, bool) {
	line = strings.TrimSpace(line)
	if len(line) > 2 && line[0] == '[' && line[len(line)-1] == ']' {
		return line[1 : len(line)-1], true
	}
	return "", false
}

func pairOf(line string) (key, value string, ok bool) {
	t := strings.TrimLeft(line, " \t")
	if t == "" || t[0] == '#' || t[0] == '[' {
		return "", "", false
	}
	key, value, ok = strings.Cut(t, "=")
	return strings.TrimRight(key, " \t"), strings.TrimLeft(value, " \t"), ok && strings.TrimSpace(key) != ""
}

type pair struct{ group, key, value string }

// pairs are all entries in order. In a key file the last of two same keys
// counts.
func (k *keyfile) pairs() []pair {
	at := map[[2]string]int{}
	var out []pair
	group := ""
	for _, l := range k.lines {
		if g, ok := groupOf(l); ok {
			group = g
			continue
		}
		key, v, ok := pairOf(l)
		if !ok || group == "" {
			continue
		}
		id := [2]string{group, key}
		if i, ok := at[id]; ok {
			out[i].value = v
			continue
		}
		at[id] = len(out)
		out = append(out, pair{group, key, v})
	}
	return out
}

func (k *keyfile) get(group, key string) (string, bool) {
	for _, p := range k.pairs() {
		if p.group == group && p.key == key {
			return p.value, true
		}
	}
	return "", false
}

// set writes one entry, or with drop takes it out, and with it a group that
// has nothing else.
func (k *keyfile) set(group, key, value string, drop bool) {
	var out []string
	in, wrote := false, false
	last := -1 // where the group ends in out
	for _, l := range k.lines {
		if g, ok := groupOf(l); ok {
			in = g == group
		} else if name, _, ok := pairOf(l); ok && in && name == key {
			if drop || wrote {
				continue
			}
			l, wrote = key+"="+value, true
		}
		out = append(out, l)
		if in && strings.TrimSpace(l) != "" {
			last = len(out)
		}
	}
	switch {
	case drop:
		out = withoutEmpty(out, group)
	case !wrote && last >= 0:
		out = append(out[:last], append([]string{key + "=" + value}, out[last:]...)...)
	case !wrote:
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, "["+group+"]", key+"="+value)
	}
	k.lines = out
}

// withoutEmpty drops the group's headings with nothing under them.
func withoutEmpty(lines []string, group string) []string {
	var out []string
	for i := 0; i < len(lines); i++ {
		if g, ok := groupOf(lines[i]); ok && g == group {
			end := i + 1
			for end < len(lines) && strings.TrimSpace(lines[end]) == "" {
				end++
			}
			next := end == len(lines)
			if !next {
				_, next = groupOf(lines[end])
			}
			if next {
				i = end - 1
				continue
			}
		}
		out = append(out, lines[i])
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return out
}

// splitList takes a list value apart. The items stay as they are written.
func splitList(v string) []string {
	var out []string
	start := 0
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '\\':
			i++
		case ';':
			out = append(out, v[start:i])
			start = i + 1
		}
	}
	if start < len(v) {
		out = append(out, v[start:])
	}
	return out
}

func joinList(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return strings.Join(items, ";") + ";"
}

// unescape is a value as the program reads it.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 's':
			b.WriteByte(' ')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		default: // \\ and \;
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func escape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, ";", `\;`, "\n", `\n`, "\t", `\t`, "\r", `\r`)
	s = r.Replace(s)
	if strings.HasPrefix(s, " ") {
		s = `\s` + s[1:]
	}
	return s
}
