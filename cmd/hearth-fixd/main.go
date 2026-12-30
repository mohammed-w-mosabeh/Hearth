// Command hearth-fixd is Tabib's fix helper (docs/specs/hissa-tabib.md;
// SECURITY S26). systemd starts it on the first connection to
// hearth-fixd.socket (/run/hearth/fixd.sock, root:hearth 0660); it answers
// typed commands from members of group hearth and exits after 60 s
// without a connection, so it is never resident.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd/fix"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/server"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/version"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// buildVersion is set by make (scripts/version.sh).
var buildVersion string

// idleExit is how long hearth-fixd waits without a connection before it
// exits (spec section 5.1).
const idleExit = 60 * time.Second

// callTimeout bounds one call: the longest is a sleep of 30 s with the time
// it takes to fall asleep and to wake.
const callTimeout = 90 * time.Second

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log, os.Args[1:]); err != nil {
		log.Error("hearth-fixd failed", "err", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("hearth-fixd", flag.ContinueOnError)
	auditPath := fs.String("audit", proto.AuditLog, "audit log to append to")
	idle := fs.Duration("idle", idleExit, "exit after this long without a connection (1s to 60s; shorter only for tests)")
	state := fs.String("state-dir", fix.StateDir, "folder for the restore points and the machine hash's salt")
	sysDir := fs.String("sysroot", "/", "root the probes read; another one is a captured tree (only for tests)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *idle < time.Second || *idle > idleExit {
		return fmt.Errorf("-idle %s is outside 1s to %s", *idle, idleExit)
	}
	if os.Geteuid() != 0 && *auditPath == proto.AuditLog {
		return errors.New("hearth-fixd runs as root, started by hearth-fixd.socket; for a test run pass -audit")
	}
	root, err := sysroot.Open(*sysDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	env := &fixd.Env{Root: root, Sources: &fixd.Live{}, Devices: fixd.Hardware{}}
	env.Snapshot = func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if _, err := safeexec.Run(ctx, "hearth-fix-unit", safeexec.ConfigSnapshot...); err != nil {
			log.Warn("config history: no snapshot before the fix", "err", err.Error())
		}
	}
	if *sysDir != "/" {
		env.Snapshot = nil
		env.Sources, env.Devices = fixd.Tree{Root: root}, nil
	}
	ln, err := server.SystemdListener("hearth-fixd")
	if err != nil {
		return err
	}
	srv, err := server.New(server.Config{
		Helper: proto.Fixd,
		Routes: append(fixd.Routes(env, *state, fix.New(*sysDir, *state), fixd.AskPolkit), server.PingRoute(proto.Fixd, version.Of(buildVersion))),
		Audit:  &audit.Writer{Path: *auditPath},
		Log:    log,
		Idle:   *idle,
		// A guided probe waits for the user.
		CallTimeout: callTimeout,
	})
	if err != nil {
		_ = ln.Close()
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("hearth-fixd started", "version", version.Of(buildVersion))
	return srv.Serve(ctx, ln)
}
