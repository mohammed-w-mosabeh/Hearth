package linediff

import (
	"slices"
	"strings"
	"testing"
)

// apply turns a into b by the edits, or fails.
func apply(t *testing.T, a, b []string, e []Edit) {
	t.Helper()
	var was, is []string
	for _, x := range e {
		if x.Op != '+' {
			was = append(was, a[x.A])
		}
		if x.Op != '-' {
			is = append(is, b[x.B])
		}
		if x.Op == ' ' && a[x.A] != b[x.B] {
			t.Fatalf("kept line differs: %+v", x)
		}
	}
	if !slices.Equal(was, a) || !slices.Equal(is, b) {
		t.Fatalf("%q -> %q: %+v", a, b, e)
	}
}

func TestEdits(t *testing.T) {
	e := Edits([]string{"a", "b", "c", "d"}, []string{"a", "x", "c", "d", "e"})
	var ops []string
	for _, x := range e {
		ops = append(ops, string(x.Op))
	}
	if got := strings.Join(ops, ""); got != " -+  +" {
		t.Errorf("%q", got)
	}
	big := make([]string, 2000)
	for i := range big {
		big[i] = strings.Repeat("x", i%7)
	}
	other := slices.Clone(big)
	slices.Reverse(other)
	apply(t, big, other, Edits(big, other))
}

func FuzzEdits(f *testing.F) {
	f.Add("a\nb\nc", "a\nc\nd")
	f.Add("", "x")
	f.Fuzz(func(t *testing.T, a, b string) {
		x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
		if len(x) > 300 || len(y) > 300 {
			return
		}
		apply(t, x, y, Edits(x, y))
	})
}
