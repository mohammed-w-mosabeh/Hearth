package safeexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// The commands of backups (docs/specs/plus.md C4, SECURITY S33). restic gets
// its repository, its password and the keys of a cloud through the
// environment, never as an argument: arguments can be read by every user.

const (
	// ResticTag marks the runs Hearth made. Others in the same repository are
	// left alone.
	ResticTag = "hearth"
	restic    = "restic"
	// maxPattern is room for a long path with each sign escaped.
	maxPattern = 8 << 10
)

// resticEnv are the variables RunSecret may set.
var resticEnv = []string{
	"RESTIC_REPOSITORY", "RESTIC_PASSWORD", "RESTIC_CACHE_DIR", "TMPDIR", "GOMEMLIMIT", "GOMAXPROCS",
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION", "B2_ACCOUNT_ID", "B2_ACCOUNT_KEY",
	"RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD",
}

var (
	resticIDRe    = lazyre.New(`^[0-9a-f]{64}$`)
	resticPartRe  = lazyre.New(`^([1-9]\d{0,3})/([1-9]\d{0,3})$`)
	resticCountRe = lazyre.New(`^\d{1,3}$`)
	sshUserRe     = lazyre.New(`^[A-Za-z0-9_][A-Za-z0-9._@-]{0,63}$`)
	hostRe        = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._-]{0,252}$`)

	// sftp never asks at a terminal nobody sees, and gives up on a server
	// that does not answer.
	resticBase = []string{"--json", "-o", "sftp.args=-oBatchMode=yes -oConnectTimeout=20 -oServerAliveInterval=30", "-o", "rclone.timeout=2m"}
)

func resticArgs(args ...string) []string { return append(slices.Clone(resticBase), args...) }

// SSHProbe opens the session restic would open, and ends it. Port 0 is the
// one of the user's ssh settings.
func SSHProbe(user, host string, port int) []string {
	args := []string{"-oBatchMode=yes", "-oConnectTimeout=20", "-l", user}
	if port != 0 {
		args = append(args, "-p", strconv.Itoa(port))
	}
	return append(args, "-s", "--", host, "sftp")
}

func validProbe(args []string) error {
	port, n := 0, len(args)
	if n == 10 {
		port, _ = strconv.Atoi(args[5])
	}
	if n != 8 && (n != 10 || port < 1 || port > 65535) {
		return invalid("not a probe")
	}
	user, host := args[3], args[n-2]
	if !sshUserRe.MatchString(user) || !hostRe.MatchString(host) && net.ParseIP(host) == nil || !slices.Equal(args, SSHProbe(user, host, port)) {
		return invalid("not a probe")
	}
	return nil
}

func init() {
	allowlist["ssh-probe"] = Spec{Paths: []string{"/usr/bin/ssh"}, Validate: validProbe, Env: []string{"HOME", "SSH_AUTH_SOCK"}, Timeout: 30 * time.Second}
}

// The commands themselves.
func ResticInit() []string   { return resticArgs("init") }
func ResticUnlock() []string { return resticArgs("unlock") } // stale locks only
func ResticConfig() []string { return resticArgs("cat", "config") }
func ResticStats() []string  { return resticArgs("stats", "--mode", "raw-data") }

// ResticRuns lists Hearth's runs of a machine, or with "" those of all.
func ResticRuns(host string) []string {
	return resticArgs(append([]string{"snapshots", "--tag", ResticTag}, onHost(host)...)...)
}

func onHost(host string) []string {
	if host == "" {
		return nil
	}
	return []string{"--host", host}
}

// ResticBackup saves the paths in the file from, NUL after each, without what
// the patterns in the file exclude match.
//
// afresh reads every file again instead of comparing with the run before.
func ResticBackup(host, from, exclude string, afresh bool) []string {
	args := resticArgs("backup", "--tag", ResticTag, "--host", host, "--exclude-file", exclude, "--files-from-raw", from)
	if afresh {
		args = append(args, "--force")
	}
	return args
}

// ResticForget keeps some runs by day, week and month and deletes the rest.
func ResticForget(host string, daily, weekly, monthly int) []string {
	return resticArgs("forget", "--tag", ResticTag, "--host", host, "--group-by", "host", "--keep-daily", strconv.Itoa(daily), "--keep-weekly", strconv.Itoa(weekly), "--keep-monthly", strconv.Itoa(monthly), "--prune")
}

// ResticCheck checks the structure, and reads slice n of t of the data when t
// is not 0.
func ResticCheck(n, t int) []string {
	if t == 0 {
		return resticArgs("check")
	}
	return resticArgs("check", "--read-data-subset", strconv.Itoa(n)+"/"+strconv.Itoa(t))
}

// ResticList lists a folder of a run.
func ResticList(id, dir string) []string { return resticArgs("ls", id, "--", dir) }

// ResticFind looks for a name in Hearth's runs of a machine, or with "" of all.
func ResticFind(host, pattern string) []string {
	return resticArgs(slices.Concat([]string{"find", "--ignore-case", "--tag", ResticTag}, onHost(host), []string{"--", pattern})...)
}

// maxPacks is how many broken packs one command names.
const maxPacks = 50

// ResticPacks lists the files that need some packs.
func ResticPacks(ids ...string) []string {
	return resticArgs(append([]string{"find", "--tag", ResticTag, "--pack"}, ids...)...)
}

// ResticPackList names every pack that is there.
func ResticPackList() []string { return resticArgs("list", "packs") }

// ResticRepairIndex forgets packs that are gone. The next run then stores
// again what the machine still has of them.
func ResticRepairIndex() []string { return resticArgs("repair", "index") }

// ResticRepairPacks saves what can still be read of some packs and drops them.
func ResticRepairPacks(ids ...string) []string {
	return resticArgs(append([]string{"repair", "packs"}, ids...)...)
}

// ResticRepairRuns takes files that cannot be read any more out of the runs.
func ResticRepairRuns() []string {
	return resticArgs("repair", "snapshots", "--tag", ResticTag, "--forget")
}

// ResticDump prints a file of a run.
func ResticDump(id, file string) []string { return resticArgs("dump", id, "--", file) }

// ResticRestore writes what the patterns in the file include match into a
// folder; without the file, everything.
func ResticRestore(id, target, include string) []string {
	args := []string{"restore", id, "--target", target}
	if include != "" {
		args = append(args, "--include-file", include)
	}
	return resticArgs(args...)
}

// ResticRehearse restores a whole run and reads back what it wrote.
func ResticRehearse(id, target string) []string {
	return resticArgs("restore", id, "--target", target, "--verify")
}

// ResticMeasure is ResticRestore that writes nothing and says how much it is.
func ResticMeasure(id, target, include string) []string {
	return append(ResticRestore(id, target, include), "--dry-run")
}

func absolute(p string) error {
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return invalid("not a clean absolute path")
	}
	return nil
}

func validRestic(args []string) error {
	bad := invalid("restic must be called with one of the fixed argument lists")
	if len(args) <= len(resticBase) || !slices.Equal(args[:len(resticBase)], resticBase) {
		return bad
	}
	a := args[len(resticBase):]
	at := func(i int) string {
		if i < len(a) {
			return a[i]
		}
		return ""
	}
	id := func(s string) bool { return resticIDRe.MatchString(s) }
	host := func(s string) bool { return hostRe.MatchString(s) }
	path := func(s string) bool { return absolute(s) == nil }
	packs := func(l []string) bool {
		return len(l) > 0 && len(l) <= maxPacks && !slices.ContainsFunc(l, func(s string) bool { return !id(s) })
	}
	number := func(s string) int {
		if !resticCountRe.MatchString(s) {
			return -1
		}
		n, _ := strconv.Atoi(s)
		return n
	}
	var want []string
	switch a[0] {
	case "init":
		want = ResticInit()
	case "unlock":
		want = ResticUnlock()
	case "cat":
		want = ResticConfig()
	case "stats":
		want = ResticStats()
	case "snapshots":
		if len(a) == 3 {
			want = ResticRuns("")
		} else if host(at(4)) {
			want = ResticRuns(at(4))
		}
	case "backup":
		if host(at(4)) && path(at(6)) && path(at(8)) {
			want = ResticBackup(at(4), at(8), at(6), len(a) == 10)
		}
	case "forget":
		if d, w, m := number(at(8)), number(at(10)), number(at(12)); host(at(4)) && d >= 0 && w >= 0 && m >= 0 && d+w+m > 0 {
			want = ResticForget(at(4), d, w, m)
		}
	case "check":
		if len(a) == 1 {
			want = ResticCheck(0, 0)
		} else if m := resticPartRe.FindStringSubmatch(at(2)); m != nil {
			n, _ := strconv.Atoi(m[1])
			t, _ := strconv.Atoi(m[2])
			if n <= t {
				want = ResticCheck(n, t)
			}
		}
	case "ls":
		if id(at(1)) && path(at(3)) {
			want = ResticList(at(1), at(3))
		}
	case "find":
		p := a[len(a)-1]
		switch {
		case at(3) == "--pack":
			if packs(a[4:]) {
				want = ResticPacks(a[4:]...)
			}
		case p == "" || len(p) > maxPattern:
		case len(a) == 6:
			want = ResticFind("", p)
		case host(at(5)):
			want = ResticFind(at(5), p)
		}
	case "list":
		want = ResticPackList()
	case "repair":
		switch at(1) {
		case "index":
			want = ResticRepairIndex()
		case "snapshots":
			want = ResticRepairRuns()
		case "packs":
			if packs(a[2:]) {
				want = ResticRepairPacks(a[2:]...)
			}
		}
	case "dump":
		if id(at(1)) && path(at(3)) {
			want = ResticDump(at(1), at(3))
		}
	case "restore":
		if len(a) == 7 && id(at(1)) && path(at(3)) && path(at(5)) {
			want = ResticMeasure(at(1), at(3), at(5))
		} else if len(a) == 5 && a[4] == "--dry-run" && id(at(1)) && path(at(3)) {
			want = ResticMeasure(at(1), at(3), "")
		} else if len(a) == 5 && id(at(1)) && path(at(3)) {
			want = ResticRehearse(at(1), at(3))
		} else if id(at(1)) && path(at(3)) && (len(a) == 4 || path(at(5))) {
			want = ResticRestore(at(1), at(3), at(5))
		}
	}
	if want == nil || !slices.Equal(args, want) {
		return bad
	}
	return nil
}

var resticSpec = Spec{
	Paths:    []string{"/usr/bin/restic"},
	Validate: validRestic,
	// ssh and rclone read the user's own settings.
	Env:     []string{"HOME", "SSH_AUTH_SOCK", "XDG_CONFIG_HOME"},
	Timeout: 72 * time.Hour,
}

// RunSecret is RunTo for restic with its repository and keys in env. An error
// never holds a value of env.
func RunSecret(ctx context.Context, w io.Writer, env map[string]string, args ...string) (Result, error) {
	spec := resticSpec
	for k, v := range env {
		if !slices.Contains(resticEnv, k) || strings.ContainsAny(v, "\x00\r\n") || len(v) > 8192 {
			return Result{}, fmt.Errorf("%w: the variable %s", ErrInvalidArg, k)
		}
		spec.SetEnv = append(spec.SetEnv, k+"="+v)
	}
	if env["RESTIC_REPOSITORY"] == "" || env["RESTIC_PASSWORD"] == "" {
		return Result{}, errors.New("safeexec: restic needs a repository and a password")
	}
	slices.Sort(spec.SetEnv)
	if len(args) > len(resticBase) && args[len(resticBase)] == "repair" {
		spec.Dir = env["TMPDIR"] // it leaves copies of what it drops where it runs
	}
	spec.out = w
	return run(ctx, spec, args)
}

// RcloneRemotes lists the names of the clouds set up in rclone.
func RcloneRemotes() []string { return []string{"listremotes"} }
