package kernels

import (
	"slices"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/discovery"
)

func pkg(name string, kib int64) discovery.Package {
	return discovery.Package{Name: name, Arch: "amd64", State: "installed", InstalledKiB: kib}
}

func TestOld(t *testing.T) {
	const v = "+deb13-amd64"
	list := []discovery.Package{
		pkg("linux-image-6.12.9"+v, 100), pkg("linux-image-6.12.10"+v, 100), pkg("linux-image-6.12.101"+v, 100),
		pkg("linux-image-6.12.111"+v, 100), pkg("linux-image-6.12.113"+v, 100),
		pkg("linux-image-amd64", 1), pkg("linux-headers-amd64", 1),
		pkg("linux-headers-6.12.9"+v, 10), pkg("linux-headers-6.12.9+deb13-common", 10), pkg("linux-kbuild-6.12.9+deb13", 10),
		pkg("linux-headers-6.12.113"+v, 10), pkg("linux-libc-dev", 10), pkg("vim", 10),
	}
	ids := func(ks []Kernel) []string {
		out := []string{}
		for _, k := range ks {
			out = append(out, strings.TrimSuffix(k.Package, ":amd64"))
		}
		slices.Sort(out)
		return out
	}
	got := ids(Old(list, "6.12.113"+v))
	want := []string{"linux-headers-6.12.9+deb13-amd64", "linux-headers-6.12.9+deb13-common", "linux-image-6.12.10+deb13-amd64",
		"linux-image-6.12.101+deb13-amd64", "linux-image-6.12.9+deb13-amd64", "linux-kbuild-6.12.9+deb13"}
	if !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	// Booted into an old one: it stays, and so do the two newest.
	got = ids(Old(list, "6.12.9"+v))
	if slices.ContainsFunc(got, func(s string) bool {
		return strings.Contains(s, "6.12.9+") || strings.Contains(s, ".113") || strings.Contains(s, ".111")
	}) {
		t.Fatalf("%v", got)
	}
	if got := Old(list, ""); len(got) != 0 {
		t.Errorf("no running kernel known: %v", got)
	}
	if got := Old(list[3:5], "other"); len(got) != 0 {
		t.Errorf("two kernels: %v", got)
	}
}
