package safeexec

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestRestic(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, args := range [][]string{ResticInit(), ResticUnlock(), ResticConfig(), ResticStats(), ResticRuns("box"), ResticBackup("box", "/a/from", "/a/ex clude", false), ResticBackup("box", "/a/from", "/a/ex", true), ResticForget("box", 7, 4, 12), ResticCheck(0, 0), ResticCheck(3, 20),
		ResticList(id, "/home/me"), ResticFind("box", "--dump"), ResticDump(id, "/home/me/-x"), ResticRestore(id, "/tmp/x", ""), ResticRestore(id, "/tmp/x", "/tmp/inc"),
		ResticRuns(""), ResticFind("", "*a*"), ResticPacks(id), ResticPacks(id, id), ResticPackList(), ResticRepairIndex(), ResticRepairPacks(id), ResticRepairRuns(), ResticRehearse(id, "/tmp/x"), ResticMeasure(id, "/tmp/x", ""), ResticMeasure(id, "/tmp/x", "/tmp/inc")} {
		if err := check(resticSpec, args); err != nil {
			t.Errorf("%q: %v", args, err)
		}
		for i := range args {
			if validRestic(slices.Delete(slices.Clone(args), i, i+1)) == nil && !slices.Contains([]string{"/tmp/inc", "--dry-run", "--verify", "--force", id}, args[i]) {
				t.Errorf("%q without %q", args, args[i])
			}
			for _, extra := range []string{"--password-command=x", "--repo=/x", "-o", "extra", "--no-lock"} {
				if validRestic(slices.Insert(slices.Clone(args), i, extra)) == nil {
					t.Errorf("%q with %q", args, extra)
				}
			}
		}
		if validRestic(append(slices.Clone(args), "--insecure-tls")) == nil {
			t.Errorf("%q with an option at the end", args)
		}
	}
	for _, args := range [][]string{ResticCheck(4, 3), ResticForget("box", 0, 0, 0), ResticForget("box", -1, 1, 1), ResticRuns("-x"), ResticList("latest", "/x"), ResticList(id, "x"), ResticRestore(id, "/tmp/../etc", ""), ResticFind("box", ""), ResticFind("", ""), ResticPacks(), ResticPacks("x"), ResticPacks(id, "--no-lock"), ResticRepairPacks(), ResticRepairPacks("-x"), ResticRehearse(id, "x"), ResticMeasure(id, "/x", "y"), ResticBackup("box", "a", "/b", false)} {
		if validRestic(args) == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestRunSecret(t *testing.T) {
	for _, env := range []map[string]string{nil, {"RESTIC_REPOSITORY": "/x"}, {"RESTIC_REPOSITORY": "/x", "RESTIC_PASSWORD": "a\nb"}, {"RESTIC_REPOSITORY": "/x", "RESTIC_PASSWORD": "hunter2", "LD_PRELOAD": "/x"}, {"RESTIC_REPOSITORY": "/x", "RESTIC_PASSWORD": "hunter2", "RESTIC_PASSWORD_COMMAND": "x"}} {
		_, err := RunSecret(t.Context(), nil, env, ResticInit()...)
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%v: %v", env, err)
		}
	}
	if _, err := RunSecret(t.Context(), nil, map[string]string{"RESTIC_REPOSITORY": "/x", "RESTIC_PASSWORD": "y"}, "init"); !errors.Is(err, ErrInvalidArg) {
		t.Error(err)
	}
}

func TestSSHProbe(t *testing.T) {
	for _, a := range [][]string{SSHProbe("me", "nas.lan", 0), SSHProbe("me@corp", "10.0.0.2", 2222), SSHProbe("me", "fe80::1", 22)} {
		if err := Check("ssh-probe", a...); err != nil {
			t.Errorf("%q: %v", a, err)
		}
	}
	for _, a := range [][]string{{}, SSHProbe("-oProxyCommand=x", "nas", 0), SSHProbe("me", "-oProxyCommand=x", 0), SSHProbe("me", "nas", 70000), SSHProbe("me", "a b", 0), append(SSHProbe("me", "nas", 0), "x"), {"-oBatchMode=yes", "-oProxyCommand=x", "-l", "me", "-s", "--", "nas", "sftp"}} {
		if Check("ssh-probe", a...) == nil {
			t.Errorf("%q was taken", a)
		}
	}
}
