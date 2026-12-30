package safeexec

import (
	"slices"
	"testing"
)

// The programs of the config history take one fixed list each (SECURITY S29).
func TestConfigHistoryCommands(t *testing.T) {
	good := map[string][]string{
		"etc-visudo": {"-c"}, "etc-sshd": {"-t"}, "etc-findmnt": {"--verify"}, "etc-nginx": {"-t"}, "etc-apache": {"configtest"}, "etc-testparm": {"-s"},
		"etc-units":       {"--man=no", "--recursive-errors=no", "verify", "/etc/systemd/system/a.service"},
		"dpkg-deb-files":  {"--fsys-tarfile", "/var/cache/apt/archives/a_1%3a2.0-1_amd64.deb"},
		"journalctl-root": RootArgs(1700000000),
		"git-etckeeper":   EtckeeperLog,
	}
	for name, args := range good {
		if err := allowlist[name].Validate(args); err != nil {
			t.Errorf("%s %q: %v", name, args, err)
		}
		for i := range args {
			if allowlist[name].Validate(slices.Delete(slices.Clone(args), i, i+1)) == nil {
				t.Errorf("%s without %q is taken", name, args[i])
			}
		}
		for i := range len(args) + 1 {
			for _, extra := range []string{"--config=/tmp/x", "-f", "/tmp/x"} {
				if allowlist[name].Validate(slices.Insert(slices.Clone(args), i, extra)) == nil {
					t.Errorf("%s with %q at %d is taken", name, extra, i)
				}
			}
		}
	}
	for _, p := range []string{"/tmp/a.service", "/etc/systemd/system/../../x.service", "/etc/systemd/system/-a", "a.service", "/etc/systemd/system/a.sh"} {
		if allowlist["etc-units"].Validate([]string{"--man=no", "--recursive-errors=no", "verify", p}) == nil {
			t.Errorf("unit %q is taken", p)
		}
	}
	for _, p := range []string{"a_1_all.deb", "/x/../a_1_all.deb", "/x/a.deb", "/x/-a_1_all.deb", "/x/a_1_all.deb/", "/x/a_1_all.txt", "/x\n/a_1_all.deb"} {
		if allowlist["dpkg-deb-files"].Validate([]string{"--fsys-tarfile", p}) == nil {
			t.Errorf("package %q is taken", p)
		}
	}
}
