package safeexec

import (
	"slices"
	"testing"
)

// The questions of "Updates explained" change nothing and take nothing but
// names and versions (SECURITY S30).
func TestUpdatesCommands(t *testing.T) {
	conf := "/home/a/.local/share/hearth/updates/apt.conf"
	good := map[string][]string{
		"apt-get-plain-upgrade":    AptPlainUpgrade,
		"apt-get-try":              AptTry("aa:amd64", "1:2.0-1"),
		"apt-cache-policies":       AptPolicies([]string{"aa", "bb:i386"}),
		"apt-cache-show":           AptShow([]string{"aa=1.0"}),
		"apt-config-unattended":    AptUnattended,
		"apt-get-check":            AptCheck(conf),
		"apt-cache-check-policies": AptCheckPolicies(conf, []string{"aa"}),
	}
	for name, args := range good {
		if err := Check(name, args...); err != nil {
			t.Errorf("%s %q: %v", name, args, err)
		}
		for i := range len(args) + 1 {
			for _, extra := range []string{"-o", "--config-file=/tmp/x", "-c=/tmp/x", "-y", "/tmp/a.deb", "a/../b", "$(id)", ""} {
				if Check(name, slices.Insert(slices.Clone(args), i, extra)...) == nil {
					t.Errorf("%s takes %q at %d", name, extra, i)
				}
			}
		}
	}
	for _, c := range []string{"/tmp/apt.conf", "/hearth/../etc/apt.conf", "hearth/apt.conf", "/x/hearth/other.conf", "/x/hearth/\n/apt.conf"} {
		if Check("apt-get-check", AptCheck(c)...) == nil {
			t.Errorf("settings file %q is taken", c)
		}
	}
	for _, v := range []string{"", "a", "-1", "1 2", "1;x", "1/2"} {
		if DebVersion(v) == nil {
			t.Errorf("version %q is taken", v)
		}
	}
	if Check("apt-get-try", AptTry("a", "1.0 -y")...) == nil || Check("apt-cache-policies", AptPolicies(nil)...) == nil {
		t.Error("a bad question is taken")
	}
}
