// Command hearth-broker is Hearth's privileged helper (SECURITY S11). It
// runs as root, only when hearth-broker.socket starts it, serves the
// static method allowlist of internal/broker to members of the hearth
// group, and exits after 60 s without connections.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/dropin"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/system"
	"github.com/mohammed-w-mosabeh/hearth/internal/pathcheck"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/sambaroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/scheduler"
	"github.com/mohammed-w-mosabeh/hearth/internal/stacks/backup"
	"github.com/mohammed-w-mosabeh/hearth/internal/stacks/spec"
	"github.com/mohammed-w-mosabeh/hearth/internal/uninstall/archive"
	"github.com/mohammed-w-mosabeh/hearth/internal/uninstall/rules"
	"github.com/mohammed-w-mosabeh/hearth/internal/updwhy"
)

// stateDir is the unit's StateDirectory= (created by systemd, mode 0700).
const stateDir = "/var/lib/hearth"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	// hearth-pathcheck@.service runs the same binary for one bind check
	// on its socket (SECURITY S12b), with only CAP_DAC_READ_SEARCH.
	if len(os.Args) == 2 && os.Args[1] == "pathcheck" {
		if err := pathcheck.Serve(pathcheck.System, os.Stdin, os.Stdout); err != nil {
			log.Error(err.Error())
			os.Exit(1)
		}
		return
	}
	// hearth-samba@.service runs it for one question on its socket (SECURITY
	// S35), without any capability.
	if len(os.Args) == 2 && os.Args[1] == "samba" {
		if err := sambaroot.Serve(os.Stdin, os.Stdout); err != nil {
			log.Error("samba: " + err.Error())
			os.Exit(1)
		}
		return
	}
	// hearth-backup@<stack> and hearth-restore@<stack> run it on the plan
	// the broker wrote (SECURITY S12d), each in its own sandbox.
	if len(os.Args) == 3 && (os.Args[1] == "backup" || os.Args[1] == "restore") {
		step := "restore"
		if os.Args[1] == "backup" {
			step = "backup"
		}
		if err := unitStep(step, os.Args[2]); err != nil {
			log.Error(step+" failed", "error", err.Error()) // JSON: each value escaped
			os.Exit(1)
		}
		return
	}
	// hearth-space-scan and hearth-space-ghost run it for the whole-disk view
	// (SECURITY S16o), each with only the capability it needs.
	if len(os.Args) == 2 && (os.Args[1] == "space-scan" || os.Args[1] == "space-ghost") {
		name, step := "space-ghost", system.Ghosts
		if os.Args[1] == "space-scan" {
			name, step = "space-scan", func(dir string) error { return system.Scan(context.Background(), dir) }
		}
		if err := step(stateDir); err != nil {
			log.Error(name+" failed", "error", err.Error())
			os.Exit(1)
		}
		return
	}
	// hearth-archive@<op> and hearth-restore-leftovers@<op> run the job the
	// broker wrote for an uninstall (SECURITY S16k, S16l);
	// hearth-removed-clean drops archives older than 7 days.
	if len(os.Args) == 3 && (os.Args[1] == "archive" || os.Args[1] == "unarchive") {
		msg := "archive failed"
		if os.Args[1] == "unarchive" {
			msg = "restore failed"
		}
		if err := leftoversStep(os.Args[1], os.Args[2]); err != nil {
			log.Error(msg, "error", err.Error())
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "clean-removed" {
		if err := archive.Clean(archive.Roots{}, time.Now()); err != nil {
			log.Error("clean-up failed", "error", err.Error())
			os.Exit(1)
		}
		return
	}
	// The config history's three units (SECURITY S29): take a snapshot of
	// /etc, check a plan, carry out a checked plan.
	if len(os.Args) == 2 && (os.Args[1] == "config-snapshot" || os.Args[1] == "config-check" || os.Args[1] == "config-undo") {
		step := map[string]func(context.Context) error{"config-snapshot": configSnapshot, "config-check": configCheck, "config-undo": configUndo}[os.Args[1]]
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		err := step(ctx)
		stop()
		if err != nil {
			log.Error("config history failed", "error", err.Error())
			os.Exit(1)
		}
		return
	}
	// Restore points (SECURITY S31).
	for name, step := range pointSteps {
		if len(os.Args) != 2 || os.Args[1] != name {
			continue
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		err := step(ctx)
		stop()
		if err != nil {
			log.Error("restore points: "+name+" failed", "error", err.Error())
			os.Exit(1)
		}
		return
	}
	// hearth-backup-scheduled@<stack>, started by the stack's timer: one
	// backup with the settings the owner saved (SECURITY S12d).
	if len(os.Args) == 3 && os.Args[1] == "scheduled-backup" {
		if err := scheduledBackup(os.Args[2]); err != nil {
			log.Error("scheduled backup failed", "error", err.Error())
			os.Exit(1)
		}
		return
	}
	if err := run(log); err != nil {
		log.Error(err.Error())
		os.Exit(1)
	}
}

// stackConfig is the stacks' configuration, the broker's and a scheduled
// backup's alike.
func stackConfig(dockerAPI *broker.Docker, audit broker.Auditor) broker.StackConfig {
	return broker.StackConfig{Paths: broker.PathChecker{}, Engine: dockerAPI, Volumes: dockerAPI, Audit: audit,
		Bus: func(ctx context.Context) (broker.SystemBus, error) {
			c, err := dbusx.SystemBus(ctx)
			if err != nil {
				return nil, err
			}
			return c, nil
		}}
}

func scheduledBackup(stack string) error {
	if os.Geteuid() != 0 {
		return errors.New("runs as root, started by its timer")
	}
	if !spec.ValidName(stack) {
		return errors.New("not a stack name")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	audit := &broker.FileAudit{Path: filepath.Join(stateDir, "audit.jsonl"), MaxBytes: 8 << 20}
	return broker.ScheduledBackup(ctx, stackConfig(broker.NewDocker(broker.DockerSocket), audit), stack)
}

// unitStep runs one backup or restore of stack with tar through safeexec.
func unitStep(step, stack string) error {
	if !spec.ValidName(stack) {
		return errors.New("not a stack name")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	tar := func(name string) backup.Tar {
		return func(ctx context.Context, args []string) (int, error) {
			res, err := safeexec.Run(ctx, name, args...)
			if len(res.Stderr) > 0 {
				_, _ = os.Stderr.Write(res.Stderr) // tar's own lines, to the journal
			}
			return res.ExitCode, err
		}
	}
	if step == "backup" {
		return backup.RunBackup(ctx, backup.Roots{}, stack, tar("tar-create"))
	}
	return backup.RunRestore(ctx, backup.Roots{}, stack, tar("tar-extract"))
}

// leftoversStep runs one archive or restore of an uninstall's operation
// op, with tar through safeexec.
func leftoversStep(step, op string) error {
	if os.Geteuid() != 0 {
		return errors.New("runs as root, started by the broker")
	}
	if !rules.ValidOp(op) {
		return errors.New("not an operation ID")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	tar := func(ctx context.Context, name string, args []string) ([]byte, bool, error) {
		res, err := safeexec.Run(ctx, name, args...)
		if len(res.Stderr) > 0 {
			_, _ = os.Stderr.Write(res.Stderr) // tar's own lines, to the journal
		}
		if err == nil && res.ExitCode != 0 {
			err = fmt.Errorf("tar exited with %d", res.ExitCode)
		}
		return res.Stdout, res.Truncated, err
	}
	if step == "archive" {
		return archive.RunArchive(ctx, archive.Roots{}, op, tar)
	}
	return archive.RunRestore(ctx, archive.Roots{}, op, tar)
}

func run(log *slog.Logger) error {
	if os.Geteuid() != 0 {
		return errors.New("hearth-broker runs as root, started by hearth-broker.socket")
	}
	ln, err := systemdListener()
	if err != nil {
		return err
	}
	var srv *broker.Server
	audit := &broker.FileAudit{Path: filepath.Join(stateDir, "audit.jsonl"), MaxBytes: 8 << 20}
	methods, err := allMethods(log, audit, func() []string { return srv.Names() })
	if err != nil {
		return err
	}
	srv, err = broker.NewServer(broker.Config{
		Methods:   methods,
		InGroup:   broker.GroupMember(broker.Group),
		Authority: broker.Polkit{Dial: dbusx.SystemBus},
		Audit:     audit,
		Log:       log,
	})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("hearth-broker started", "version", version(), "methods", srv.Names())
	return srv.Serve(ctx, ln)
}

// allMethods is everything the broker answers.
func allMethods(log *slog.Logger, audit *broker.FileAudit, names func() []string) ([]broker.Method, error) {
	methods := broker.BaseMethods(version(), names)
	dockerAPI := broker.NewDocker(broker.DockerSocket)
	methods = append(methods, broker.DockerMethods(dockerAPI)...)
	methods = append(methods, broker.ComposeMethods(broker.ComposeConfig{Services: dockerAPI.ComposeServices,
		Bus: func(ctx context.Context) (broker.SystemBus, error) {
			c, err := dbusx.SystemBus(ctx)
			if err != nil {
				return nil, err
			}
			return c, nil
		}})...)
	methods = append(methods, broker.StackMethods()...)
	methods = append(methods, broker.StackLifeMethods(stackConfig(dockerAPI, audit))...)
	methods = append(methods, broker.PackageMethods(safeexec.Run)...)
	methods = append(methods, broker.SpaceMethods(broker.SpaceConfig{Run: safeexec.Run,
		Bus: func(ctx context.Context) (broker.SystemBus, error) {
			c, err := dbusx.SystemBus(ctx)
			if err != nil {
				return nil, err
			}
			return c, nil
		}})...)
	methods = append(methods, broker.SmartMethods(safeexec.Run, broker.SysRoot)...)
	methods = append(methods, broker.BatteryMethods(broker.SysRoot)...)
	methods = append(methods, broker.DiskSpaceMethods(broker.DiskSpaceConfig{Dir: stateDir,
		// The system's mounts, not the broker's own: ProtectHome hides /home, and
		// every disk mounted there, from it. The scan runs in a unit that sees them.
		Mounts: func() ([]string, error) { return scan.LocalMounts("/proc/1/mountinfo") },
		Bus: func(ctx context.Context) (broker.SystemBus, error) {
			c, err := dbusx.SystemBus(ctx)
			if err != nil {
				return nil, err
			}
			return c, nil
		}})...)
	methods = append(methods, broker.NeedrestartMethods(broker.NeedrestartConfig{Bus: func(ctx context.Context) (broker.SystemBus, error) {
		c, err := dbusx.SystemBus(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	}})...)
	methods = append(methods, broker.UninstallMethods(broker.UninstallConfig{Bus: func(ctx context.Context) (broker.SystemBus, error) {
		c, err := dbusx.SystemBus(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	}})...)
	methods = append(methods, broker.UfwMethods(broker.UfwConfig{Bus: func(ctx context.Context) (broker.SystemBus, error) {
		c, err := dbusx.SystemBus(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	}})...)
	methods = append(methods, broker.LynisMethods(broker.LynisConfig{Bus: func(ctx context.Context) (broker.SystemBus, error) {
		c, err := dbusx.SystemBus(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	}})...)
	methods = append(methods, scheduler.BrokerMethods(scheduler.BrokerConfig{
		UnitDir: scheduler.SystemUnitDir, JobsDir: scheduler.SystemJobsDir, Run: safeexec.Run,
		Bus: func(ctx context.Context) (scheduler.Bus, error) {
			c, err := dbusx.SystemBus(ctx)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
	})...)
	methods = append(methods, dropin.BrokerMethods(dropin.SystemDir, func(ctx context.Context) (dropin.Reloader, error) {
		c, err := dbusx.SystemBus(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	})...)
	methods = append(methods, broker.UpdatesMethods(broker.UpdatesConfig{
		Bus: func(ctx context.Context) (broker.SystemBus, error) {
			c, err := dbusx.SystemBus(ctx)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		Output:  filepath.Join(stateDir, "updates-repair.log"),
		LastRun: func(text string) any { return updwhy.ParseUnattendedLog(text, time.Local) },
	})...)
	methods = append(methods, broker.SambaMethods(broker.SambaConfig{Bus: func(ctx context.Context) (broker.SystemBus, error) {
		c, err := dbusx.SystemBus(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	}})...)
	history := configHistory(log)
	light := pointService(log, history)
	methods = append(methods, light.Methods()...)
	methods = append(methods, fullService(log, history, light).Methods()...)
	methods = append(methods, systemBackup().Methods()...)
	methods, err := history.Watch(methods)
	if err != nil {
		return nil, err
	}
	return append(methods, history.Methods()...), nil
}

// systemdListener takes the listening socket systemd passes (LISTEN_FDS,
// fd 3). The broker never opens a socket of its own: without its socket
// unit it does not run.
func systemdListener() (net.Listener, error) {
	pid, err := strconv.Atoi(os.Getenv("LISTEN_PID"))
	if err != nil || pid != os.Getpid() || os.Getenv("LISTEN_FDS") != "1" {
		return nil, errors.New("no socket from systemd: start hearth-broker.socket, not the binary")
	}
	_ = os.Unsetenv("LISTEN_PID")
	_ = os.Unsetenv("LISTEN_FDS")
	_ = os.Unsetenv("LISTEN_FDNAMES")
	f := os.NewFile(3, "hearth-broker.socket")
	ln, err := net.FileListener(f)
	_ = f.Close() // FileListener dups it
	if err != nil {
		return nil, fmt.Errorf("socket from systemd: %w", err)
	}
	if _, ok := ln.(*net.UnixListener); !ok {
		_ = ln.Close()
		return nil, errors.New("socket from systemd is not a Unix socket")
	}
	return ln, nil
}

// buildVersion is set by make (scripts/version.sh); a plain go build has none.
var buildVersion string

func version() string {
	if buildVersion != "" {
		return buildVersion
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		v := bi.Main.Version
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 12 {
				v += " (" + s.Value[:12] + ")"
			}
		}
		return v
	}
	return "unknown"
}
