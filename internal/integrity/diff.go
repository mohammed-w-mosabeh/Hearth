package integrity

import (
	"strings"
	"unicode"

	"github.com/mohammed-w-mosabeh/hearth/internal/linediff"
	"github.com/mohammed-w-mosabeh/hearth/internal/secret"
)

const (
	// Hidden replaces a line that looks like it holds a secret.
	Hidden = "[hidden]"

	maxLineRunes = 400
	maxDiffLines = 400
	context3     = 3
)

// maskLine hides a line that names a secret or holds a URL with user info
// (SECURITY S19). It also reads the line as cleanLine will show it, since
// dropping a control character can join a word: "tok\x12en=abc".
func maskLine(s string) string {
	if secret.Line(s) || secret.Line(cleanLine(s)) {
		return Hidden
	}
	return s
}

// maskText masks a whole file, line by line, before it is stored or shown.
func maskText(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = maskLine(l)
	}
	return strings.Join(lines, "\n")
}

// cleanLine keeps a line printable and short. Tabs stay.
func cleanLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
	if r := []rune(s); len(r) > maxLineRunes {
		s = string(r[:maxLineRunes])
	}
	return s
}

// Line is one line of a diff. Op is "+", "-" or " "; Gap marks skipped lines.
type Line struct {
	Op   string `json:"op"`
	Text string `json:"text"`
	Gap  bool   `json:"gap,omitempty"`
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// edits lists the operations turning a into b.
func edits(a, b []string) []Line {
	steps := linediff.Edits(a, b)
	out := make([]Line, len(steps))
	for i, e := range steps {
		out[i] = Line{Op: string(e.Op)}
		if e.Op == '+' {
			out[i].Text = b[e.B]
		} else {
			out[i].Text = a[e.A]
		}
	}
	return out
}

// Diff compares two masked texts, keeping three lines around each change.
// visible is false when no changed line can be shown: only hidden lines
// differ, which the caller must say rather than show an empty diff.
func Diff(before, after string) (lines []Line, truncated, visible bool) {
	all := edits(splitLines(before), splitLines(after))
	keep := make([]bool, len(all))
	for i, l := range all {
		if l.Op == " " {
			continue
		}
		if l.Text != Hidden {
			visible = true
		}
		for k := max(0, i-context3); k <= min(len(all)-1, i+context3); k++ {
			keep[k] = true
		}
	}
	lines = []Line{}
	for i, l := range all {
		if !keep[i] {
			if i > 0 && keep[i-1] && i < len(all) {
				lines = append(lines, Line{Op: " ", Gap: true})
			}
			continue
		}
		if len(lines) >= maxDiffLines {
			return lines, true, visible
		}
		l.Text = cleanLine(l.Text)
		lines = append(lines, l)
	}
	return lines, false, visible
}
