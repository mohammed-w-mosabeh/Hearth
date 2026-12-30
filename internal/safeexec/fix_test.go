package safeexec

import (
	"strings"
	"testing"
)

func TestFixCommands(t *testing.T) {
	many := make([]string, MaxAptSimulate+1)
	for i := range many {
		many[i] = "p" + strings.Repeat("a", i+1)
	}
	apt := func(args ...string) []string { return append(append([]string{}, aptDryRunPrefix...), args...) }
	for name, c := range map[string]struct{ ok, bad [][]string }{
		"hearth-fix-unit": {
			ok: [][]string{{"daemon-reload"}, FixUnitStates(), {"start", "hearth-fix-apt.service"}, {"start", "hearth-fix-hwdb.service"}},
			bad: [][]string{{}, {"start"}, {"show", "ssh.service"}, {"stop", "hearth-fix-apt.service"}, {"start", "ssh.service"}, {"start", "hearth-fix-apt"},
				{"start", "hearth-fix-apt.service", "ssh.service"}, {"daemon-reload", "--root=/x"}, {"--no-block", "hearth-fix-apt.service"}, {"start", "/tmp/hearth-fix-apt.service"}},
		},
		"apt-cache-policy": {
			ok: [][]string{AptPolicy(""), AptPolicy("firmware-iwlwifi"), AptPolicy("g++")},
			bad: [][]string{{}, {"policy"}, {"-q", "showpkg", "x1"}, AptPolicy("-o"), AptPolicy("--config-file=/x"), AptPolicy("../x"), AptPolicy("libc6:amd64"),
				append(AptPolicy("vlc"), "gimp")},
		},
		"apt-get-dry-run": {
			ok: [][]string{AptDryRun("install", []string{"fprintd"}), AptDryRun("remove", []string{"fprintd", "libfprint-2-2"})},
			bad: [][]string{{}, {"install", "fprintd"}, AptDryRun("install", nil), AptDryRun("purge", []string{"fprintd"}), AptDryRun("autoremove", []string{"fprintd"}),
				AptDryRun("install", []string{"-y"}), AptDryRun("install", []string{"--no-simulate"}), AptDryRun("install", []string{"/tmp/x.deb"}), AptDryRun("install", []string{"fprintd-"}),
				AptDryRun("install", many), apt("-y", "install", "fprintd")},
		},
	} {
		v := allowlist[name].Validate
		for _, a := range c.ok {
			if err := v(a); err != nil {
				t.Errorf("%s %v: %v", name, a, err)
			}
		}
		for _, a := range c.bad {
			if v(a) == nil {
				t.Errorf("%s accepted %v", name, a)
			}
		}
	}
}
