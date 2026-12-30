package debver

import "testing"

func TestCompare(t *testing.T) {
	// Each is older than the next (deb-version(7), and versions of trixie).
	list := []string{"0", "1~~", "1~~a", "1~", "1", "1.0~rc1-1", "1.0", "1.0-1~bpo13+1", "1.0-1", "1.0-1+b1", "1.0-1+deb13u1", "1.0-1+deb13u2", "1.0-1.1", "1.0-2", "1.0a-1", "1.0+dfsg-1", "1.0.1-1", "1.2-1", "1.10-1", "2:0.1-1", "10:0-1"}
	for i, a := range list {
		for j, b := range list {
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := Compare(a, b); got != want {
				t.Errorf("%s %s: %d, want %d", a, b, got, want)
			}
		}
	}
	for _, p := range [][2]string{{"1.0", "1.00"}, {"0:1", "1"}, {"1.0-0", "1.0"}, {"1.0", "1.0-"}} {
		if Compare(p[0], p[1]) != 0 {
			t.Errorf("%v differ", p)
		}
	}
	if Upstream("1:2.41-12+deb13u6") != "2.41" {
		t.Error(Upstream("1:2.41-12+deb13u6"))
	}
}

func FuzzCompare(f *testing.F) {
	f.Add("1:1.0~rc1-1", "1.0-1")
	f.Fuzz(func(t *testing.T, a, b string) {
		if len(a) > 200 || len(b) > 200 {
			return
		}
		if Compare(a, a) != 0 || Compare(a, b) != -Compare(b, a) {
			t.Fatalf("%q %q", a, b)
		}
	})
}
