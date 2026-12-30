package homepage

import (
	"testing"
)

func TestPick(t *testing.T) {
	doc, err := parseAnswer([]byte(`{"a":{"b":3,"c.d":"7.5"},"l":[{"n":1,"on":true,"s":"x"},{"n":2,"on":false,"s":"y"},{"n":4,"s":"x"}],
		"o":{"p":{"v":1},"q":{"v":2}},"e":[],"z":null,"t":"2026-01-02T03:04:05Z","pc":"12 %","b":true,"big":12345678901234,"h":{"1":[{"st":0},{"st":1}],"2":[{"st":1}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, op, is string
		want         float64
		ok           bool
	}{
		{"a.b", "", "", 3, true},
		{`a["c.d"]`, "", "", 7.5, true},
		{"l", "count", "", 3, true},
		{"o", "count", "", 2, true},
		{"e", "count", "", 0, true},
		{"z", "count", "", 0, true},
		{"l[*].n", "sum", "", 7, true},
		{"l[-1].n", "", "", 4, true},
		{"l[?on]", "count", "", 1, true},
		{"l[?!on]", "count", "", 2, true},
		{"l[?s=x].n", "sum", "", 5, true},
		{"l[?s!=x].n", "", "", 2, true},
		{"l[?s=nothing]", "count", "", 0, true},
		{"l[?s=nothing].n", "sum", "", 0, true},
		{"o[*].v", "sum", "", 3, true},
		{"h[*][-1].st", "count", "1", 2, true},
		{"h[*][0].st", "count", "1", 1, true},
		{"t", "", "", 1767323045, true},
		{"b", "", "", 1, true},
		{"big", "", "", 12345678901234, true},
		{"a", "", "", 0, false},
		{"a.x", "", "", 0, false},
		{"a.x", "count", "", 0, false},
		{"l[9].n", "", "", 0, false},
		{"l.n", "", "", 0, false},
		{"a.b", "count", "", 0, false},
		{"l[*].s", "sum", "", 0, false},
	} {
		if got, ok := pick(doc, c.path, c.op, c.is); got != c.want || ok != c.ok {
			t.Errorf("%s %s: %v %v, want %v %v", c.path, c.op, got, ok, c.want, c.ok)
		}
	}
	for _, bad := range []string{"a..b", ".a", "a.", "a[", "a[]", "a[x]", "a[?]", "a[?=1]", "a[?b[?c]]", "a]b", "a[99999999]", "a\nb", `["`, "a=b"} {
		if _, err := parsePath(bad); err == nil {
			t.Errorf("%q is taken for a path", bad)
		}
	}
	for s, want := range map[string]float64{"12%": 12, " 3.5 ": 3.5} {
		if f, ok := number(s); !ok || f != want {
			t.Error(s, f, ok)
		}
	}
	for _, s := range []string{"NaN", "Inf", "", "x"} {
		if _, ok := number(s); ok {
			t.Errorf("%q is a number", s)
		}
	}
}

func FuzzPick(f *testing.F) {
	for _, s := range [][2]string{{"a[?b.c!=x][*].d", `{"a":[{"b":{"c":"y"},"d":1}]}`}, {`["x.y"][-1]`, `{"x.y":[1,2]}`}, {"[?!a]", `[{"a":0}]`}, {"", "[]"}} {
		f.Add(s[0], []byte(s[1]))
	}
	f.Fuzz(func(t *testing.T, path string, b []byte) {
		steps, err := parsePath(path)
		if err != nil {
			return
		}
		if len(steps) > maxSteps {
			t.Fatal("too many steps")
		}
		v, err := parseAnswer(b)
		if err != nil {
			return
		}
		for _, op := range []string{opValue, opCount, opSum} {
			if n, _ := pick(v, path, op, ""); n != n {
				t.Fatalf("%q of %q is not a number", path, b)
			}
		}
	})
}
