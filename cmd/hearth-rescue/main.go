// Command hearth-rescue goes back to a restore point from a terminal when the
// system does not start properly (docs/specs/plus.md C3, SECURITY S32). It is
// one static program: it needs no library, no network, no Hearth and no
// desktop.
//
//	hearth-rescue                 asks what to do
//	hearth-rescue list            lists the restore points
//	hearth-rescue show POINT      says what going back would do
//	hearth-rescue restore POINT   goes back
//	hearth-rescue finish          finishes a restore that was cut off
//	hearth-rescue config          undoes a change of settings files
//	hearth-rescue kernel          starts the previous kernel once
//
// POINT is a number out of the list, or an ID. GRUB's entry "Hearth rescue"
// starts it in place of the system, as the first process.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/fullpoint"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// buildVersion is set by make (scripts/version.sh).
var buildVersion string

const (
	stateDir = "/var/lib/hearth"
	deskDir  = "/run/hearth-rescue"
)

func main() {
	if os.Getpid() == 1 {
		alone()
		return
	}
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "version" {
		fmt.Println("hearth-rescue " + buildVersion)
		return
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "hearth-rescue must run as root: sudo hearth-rescue")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	r := open(os.Stdin, os.Stdout, false)
	err := r.run(ctx, args)
	stop()
	r.full.Desk.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, "hearth-rescue: "+plain(err.Error()))
		os.Exit(1)
	}
}

func open(in io.Reader, out io.Writer, alone bool) *rescue {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	full := fullpoint.System(filepath.Join(stateDir, "points"), deskDir, strings.TrimSpace(string(b)), false)
	if self, err := os.Executable(); err == nil {
		full.Store.Adopt(filepath.Dir(self))
	}
	light := points.Open(filepath.Join(stateDir, "points"))
	r := &rescue{in: bufio.NewScanner(in), out: out, alone: alone, full: full, light: light, config: &confhist.Store{Dir: filepath.Join(stateDir, "confhist")}, etc: "/etc",
		restart: func() error { unix.Sync(); return unix.Reboot(unix.LINUX_REBOOT_CMD_RESTART) }}
	r.planner = &points.Planner{Store: light, Run: safeexec.Run, Before: func(ctx context.Context, spare string, names []string) error {
		m := &points.Maker{Store: light, Run: safeexec.Run, Spare: spare, Snapshot: r.config.Newest, State: func(context.Context) points.State { return points.State{Kernel: full.Kernel()} }}
		_, err := m.Make(ctx, points.Request{Trigger: points.ByRollback, Packages: names, Download: points.No})
		return err
	}}
	showDebs(light.Dir)
	return r
}

// showDebs shows the saved package files that are kept on another disk, as
// their mount unit does in a running system.
func showDebs(dir string) {
	at := filepath.Join(dir, "debs")
	from, err := os.Readlink(filepath.Join(dir, "place"))
	if err != nil {
		return
	}
	var here, there unix.Stat_t
	if unix.Stat(at, &here) == nil && unix.Stat(from, &there) == nil && (here.Dev != there.Dev || here.Ino != there.Ino) {
		_ = unix.Mount(from, at, "", unix.MS_BIND, "")
	}
}

// alone runs as the first process: the kernel and the first file system have
// done their part, and nothing else runs.
func alone() {
	defer func() { // the first process must not end
		unix.Sync()
		time.Sleep(time.Second)
		_ = unix.Reboot(unix.LINUX_REBOOT_CMD_RESTART)
		select {}
	}()
	_ = os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
	for _, m := range [][3]string{{"proc", "/proc", "proc"}, {"sysfs", "/sys", "sysfs"}, {"udev", "/dev", "devtmpfs"}, {"tmpfs", "/run", "tmpfs"}} {
		if !mounted(m[1]) {
			_ = unix.Mount(m[0], m[1], m[2], unix.MS_NOSUID, "")
		}
	}
	console, err := os.OpenFile("/dev/console", os.O_RDWR, 0)
	if err != nil {
		return
	}
	if err := unix.Mount("", "/", "", unix.MS_REMOUNT, ""); err != nil {
		_, _ = fmt.Fprintln(console, "The system's disk cannot be written to: "+plain(err.Error()))
	}
	mountFstab("/etc/fstab")
	_ = unix.Reboot(unix.LINUX_REBOOT_CMD_CAD_ON) // Ctrl+Alt+Del restarts at once
	r := open(console, console, true)
	defer r.full.Desk.Close()
	defer func() {
		if p := recover(); p != nil {
			_, _ = fmt.Fprintf(console, "hearth-rescue stopped: %v\nThe machine restarts.\n", p)
			time.Sleep(10 * time.Second)
		}
	}()
	if err := r.menu(context.Background()); err != nil && !errors.Is(err, io.EOF) {
		r.say("%s", plain(err.Error()))
	}
	r.say("The machine restarts now.")
	_ = unix.Mount("", "/", "", unix.MS_REMOUNT|unix.MS_RDONLY, "")
}

func mounted(at string) bool {
	var a, b unix.Stat_t
	return unix.Stat(at, &a) == nil && unix.Stat("/", &b) == nil && a.Dev != b.Dev
}

// mountFstab mounts the parts of the system that are on disks of their own,
// as far as fstab can be read.
func mountFstab(name string) {
	b, err := os.ReadFile(name) // #nosec G304 -- /etc/fstab
	if err != nil {
		return
	}
	for l := range strings.Lines(string(b)) {
		f := strings.Fields(l)
		if len(f) < 4 || strings.HasPrefix(f[0], "#") || f[1] != "/var" && f[1] != "/var/lib" && f[1] != "/boot" || mounted(f[1]) {
			continue
		}
		dev := f[0]
		if id, ok := strings.CutPrefix(dev, "UUID="); ok {
			if dev, err = fullpoint.DeviceOf(strings.Trim(id, `"`)); err != nil {
				continue
			}
		}
		opts := ""
		for o := range strings.SplitSeq(f[3], ",") {
			if strings.HasPrefix(o, "subvol") {
				opts = o
			}
		}
		_ = unix.Mount(dev, f[1], f[2], unix.MS_NOATIME, opts)
	}
}
