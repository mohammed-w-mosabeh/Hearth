package loose

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFields(t *testing.T) {
	o, ok := Read([]byte(`{"s":"a\u0007b","n":3.5,"b":true,"t":"2026-12-23T10:00:00Z","none":"0001-01-01T00:00:00Z","l":["x",3,null,"","y","z"],"o":{"b":{},"a":[]},"z":null}`))
	if !ok || o.Str("s") != "ab" || o.Num("n") != 3.5 || !o.Bool("b") || o.Time("t") != 1798020000000 || o.Time("none") != 0 {
		t.Fatalf("%v", o)
	}
	if !slices.Equal(o.List("l", 2), []string{"x", "y"}) || len(o.Obj("o").Each()) != 2 || !slices.Equal(o.Obj("o").Keys(), []string{"a", "b"}) {
		t.Errorf("%v", o)
	}
	// Each reader on a field of another kind, and on none.
	for _, k := range []string{"s", "n", "b", "o", "l", "z", "gone"} {
		_, _, _, _, _ = o.Str(k), o.Num(k), o.Bool(k), o.Time(k), o.Obj(k).Each()
		if o.List(k, 1) == nil {
			t.Errorf("%s: a list is never null", k)
		}
	}
	if o.Str("n") != "" || o.Num("s") != 0 || o.Bool("s") {
		t.Error("a field of another kind is not empty")
	}
	for _, bad := range []string{"", "null", "[]", "3", "{"} {
		if _, ok := Read([]byte(bad)); ok {
			t.Errorf("%q", bad)
		}
	}
	if s := Text(strings.Repeat("ض", MaxText)); len(s) > MaxText || !utf8.ValidString(s) {
		t.Error("cut inside a letter")
	}
}
