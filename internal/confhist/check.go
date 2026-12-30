package confhist

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// check is a program that says whether files are sound.
type check struct {
	label string   // as the user knows it
	cmd   string   // its name in safeexec's list
	args  []string // validated there again
	// strict: a failure refuses the undo even if the files in place now fail
	// in the same way.
	strict bool
}

var (
	unitFile  = lazyre.New(`^systemd/system/([A-Za-z0-9:_.@-]{1,200}\.(?:service|socket|timer|mount|automount|path|target|swap|slice))$`)
	unitExtra = lazyre.New(`^systemd/system/([A-Za-z0-9:_.@-]{1,200}\.(?:service|socket|timer|mount|automount|path|target|swap|slice))\.d/[^/]+\.conf$`)
)

// checksFor lists the checks for the files that a plan changes.
func checksFor(p *Plan) []check {
	var out []check
	add := func(c check) {
		if !slices.ContainsFunc(out, func(x check) bool { return x.cmd == c.cmd && slices.Equal(x.args, c.args) }) {
			out = append(out, c)
		}
	}
	for _, s := range p.Steps {
		under := func(d string) bool { return s.Path == d || strings.HasPrefix(s.Path, d+"/") }
		switch {
		case under("sudoers"), under("sudoers.d"):
			add(check{label: "visudo -c", cmd: "etc-visudo", args: []string{"-c"}, strict: true})
		case under("ssh"):
			add(check{label: "sshd -t", cmd: "etc-sshd", args: []string{"-t"}})
		case s.Path == "fstab":
			add(check{label: "findmnt --verify", cmd: "etc-findmnt", args: []string{"--verify"}})
		case under("nginx"):
			add(check{label: "nginx -t", cmd: "etc-nginx", args: []string{"-t"}})
		case under("apache2"):
			add(check{label: "apache2ctl configtest", cmd: "etc-apache", args: []string{"configtest"}})
		case s.Path == "samba/smb.conf":
			add(check{label: "testparm -s", cmd: "etc-testparm", args: []string{"-s"}})
		case under("systemd/system"):
			name := ""
			if m := unitFile.FindStringSubmatch(s.Path); m != nil && s.Op != OpRemove {
				name = m[1]
			} else if m := unitExtra.FindStringSubmatch(s.Path); m != nil {
				name = m[1]
			}
			if name != "" {
				add(check{label: "systemd-analyze verify", cmd: "etc-units", args: []string{"--man=no", "--recursive-errors=no", "verify", name}})
			}
		}
	}
	return out
}

// CheckResult is what one check said.
type CheckResult struct {
	Name    string   `json:"name"`
	OK      bool     `json:"ok"`
	Missing bool     `json:"missing,omitempty"` // the program is not installed
	Before  bool     `json:"before,omitempty"`  // the files in place now fail in the same way
	Output  []string `json:"output,omitempty"`  // masked
}

// Checked is the verdict on a plan.
type Checked struct {
	Hash    string        `json:"hash"`
	OK      bool          `json:"ok"`
	Results []CheckResult `json:"results"`
}

// Ran is a finished check program.
type Ran struct {
	OK, Missing bool
	Output      string
}

// Runner runs a check by its name in safeexec's list.
type Runner func(ctx context.Context, cmd string, args []string) Ran

const maxCheckLines = 30

func checkOutput(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		t, _ := maskLine("", l)
		if out = append(out, t); len(out) == maxCheckLines {
			break
		}
	}
	return out
}

// unitPath finds the unit file that systemd would read.
func unitPath(name string) string {
	for _, d := range []string{"/etc/systemd/system", "/run/systemd/system", "/usr/local/lib/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system"} {
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func runChecks(ctx context.Context, list []check, run Runner) []CheckResult {
	out := []CheckResult{}
	for _, c := range list {
		args := c.args
		if c.cmd == "etc-units" {
			p := unitPath(args[len(args)-1])
			if p == "" {
				continue // the unit is not installed: nothing reads the file
			}
			args = append(slices.Clone(args[:len(args)-1]), p)
		}
		r := run(ctx, c.cmd, args)
		out = append(out, CheckResult{Name: c.label, OK: r.OK || r.Missing, Missing: r.Missing, Output: checkOutput(r.Output)})
	}
	return out
}

// overlays are the folders that a check may believe it writes to: the
// candidate goes into the first, and the others take logs and pid files.
var overlays = []string{"/etc", "/var", "/run"}

const tryDir = "/tmp/hearth-try"

// check lays the plan over /etc in this process's own view of the file
// system and lets the programs look at it. The real /etc is not touched. It
// runs in hearth-config-check.service, whose mounts nobody else sees.
func (s *Store) check(ctx context.Context, p *Plan, run Runner) (*Checked, error) {
	out := &Checked{Hash: p.Hash, OK: true, Results: []CheckResult{}}
	list := checksFor(p)
	if len(list) == 0 {
		return out, nil
	}
	if err := os.Mkdir(tryDir, 0o700); err != nil {
		return nil, err
	}
	if err := unix.Mount("tmpfs", tryDir, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "mode=0700,size=64m"); err != nil {
		return nil, err
	}
	for _, d := range overlays {
		up, work := path.Join(tryDir, d, "up"), path.Join(tryDir, d, "work")
		if err := os.MkdirAll(work, 0o755); err != nil { // #nosec G301 -- below a 0700 folder
			return nil, err
		}
		if err := os.Mkdir(up, 0o755); err != nil { // #nosec G301 -- it becomes the folder's own mode
			return nil, err
		}
		// The unit's umask must not close the folder to the programs.
		if err := os.Chmod(up, 0o755); err != nil { // #nosec G302 -- as above
			return nil, err
		}
		if err := unix.Mount("overlay", d, "overlay", unix.MS_NOSUID, "lowerdir="+d+",upperdir="+up+",workdir="+work); err != nil {
			return nil, err
		}
	}
	// The programs need no right to mount.
	if _, _, e := syscall.AllThreadsSyscall(unix.SYS_PRCTL, unix.PR_CAPBSET_DROP, unix.CAP_SYS_ADMIN, 0); e != 0 {
		return nil, e
	}
	did, err := s.run("/etc", p, false)
	if err != nil {
		return nil, err
	}
	if len(did.Failed) > 0 {
		out.OK = false
		out.Results = append(out.Results, CheckResult{Name: "write", Output: []string{did.Failed[0].Path + ": " + did.Failed[0].Text}})
		return out, nil
	}
	out.Results = runChecks(ctx, list, run)
	if ok(out.Results) {
		return out, nil
	}
	// Does it fail for a reason that was there before?
	if err := unix.Unmount("/etc", unix.MNT_DETACH); err != nil {
		return nil, err
	}
	before := runChecks(ctx, list, run)
	for i := range out.Results {
		r := &out.Results[i]
		if r.OK {
			continue
		}
		k := slices.IndexFunc(before, func(b CheckResult) bool { return b.Name == r.Name && !b.OK && slices.Equal(b.Output, r.Output) })
		strict := slices.ContainsFunc(list, func(c check) bool { return c.label == r.Name && c.strict })
		r.Before = k >= 0 && !strict
		out.OK = out.OK && r.Before
	}
	return out, nil
}

func ok(list []CheckResult) bool {
	return !slices.ContainsFunc(list, func(r CheckResult) bool { return !r.OK })
}
