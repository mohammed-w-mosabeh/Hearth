// Command hearth-netd is Hissa's network helper (docs/specs/hissa-tabib.md;
// SECURITY S26). It runs as root from hearth-netd.service with only
// CAP_NET_ADMIN and CAP_BPF in its bounding set, creates
// /run/hearth/netd.sock (root:hearth 0660) and answers typed commands from
// members of group hearth.
//
// While the network is not metered it holds no table, no cgroup watch and
// no timer: it waits for NetworkManager's signals. On a metered network it
// installs table inet hissa (counting, and the network's profile), follows
// cgroups with inotify, reads its counters every 5 s and sends a
// CountersFlush every minute (netd package).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/netd"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/server"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/version"
)

// buildVersion is set by make (scripts/version.sh).
var buildVersion string

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log, os.Args[1:]); err != nil {
		log.Error("hearth-netd failed", "err", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("hearth-netd", flag.ContinueOnError)
	socket := fs.String("socket", proto.NetdSocket, "socket to create (only for development and the resource check)")
	auditPath := fs.String("audit", proto.AuditLog, "audit log to append to")
	group := fs.String("group", proto.Group, "group that may connect")
	stateDir := fs.String("state-dir", stateDirDefault, "network memory and the metered session's state")
	cgroupRoot := fs.String("cgroup-root", "", "cgroup2 mount (default: found in /proc/self/mountinfo)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	// The standard paths are root's; an unprivileged run (the resource
	// check) must name its own.
	if os.Geteuid() != 0 && (*socket == proto.NetdSocket || *auditPath == proto.AuditLog || *stateDir == stateDirDefault) {
		return errors.New("hearth-netd runs as root from hearth-netd.service; for a test run pass -socket, -audit and -state-dir")
	}
	if *cgroupRoot == "" {
		root, err := netd.CgroupRoot()
		if err != nil {
			return err
		}
		*cgroupRoot = root
	}
	gid, err := server.GroupID(*group)
	if err != nil {
		return fmt.Errorf("group %s: %w", *group, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	d := &netd.Daemon{
		Engine: &netd.NFT{},
		// The bus connection lives as long as the process, whichever call
		// happens to dial it.
		NM: &netd.NM{ARP: "/proc/self/net/arp", Dial: func(context.Context) (dbusx.Bus, error) {
			return dbusx.SystemBus(ctx)
		}},
		Policies:   &netd.Policies{Path: filepath.Join(*stateDir, "networks.json")},
		Controls:   &netd.Controls{Path: filepath.Join(*stateDir, "control.json")},
		StatePath:  filepath.Join(*stateDir, "state.json"),
		CgroupRoot: *cgroupRoot,
		Holder: &netd.Holder{Path: filepath.Join(*stateDir, "hold.json"), Log: log, Host: &netd.SystemHost{
			Snapd: "/run/snapd.socket",
			// Not ctx: the timers are started again after it has ended.
			Dial: func(context.Context) (dbusx.Bus, error) { return dbusx.SystemBus(context.Background()) },
		}},
		Log: log,
	}
	auditLog := &audit.Writer{Path: *auditPath}
	d.Holder.Audit = func(cmd string, args map[string]string, ok bool) error {
		b, err := json.Marshal(args)
		if err != nil {
			return err
		}
		return auditLog.Record(audit.Entry{Helper: proto.Netd, PeerPID: int32(os.Getpid()), Cmd: cmd, Args: b, OK: ok}) // #nosec G115 -- a pid fits
	}
	srv, err := server.New(server.Config{
		Helper:  proto.Netd,
		Routes:  append([]server.Route{server.PingRoute(proto.Netd, version.Of(buildVersion))}, d.Routes()...),
		Allowed: server.GroupMember(*group),
		Audit:   auditLog,
		Log:     log,
	})
	if err != nil {
		return err
	}
	ln, err := server.ListenSocket(*socket, gid)
	if err != nil {
		return err
	}
	log.Info("hearth-netd started", "version", version.Of(buildVersion), "socket", *socket)
	// The daemon ends with ctx: last flush, state file, table removed.
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	err = srv.Serve(ctx, ln)
	stop()
	if derr := <-done; err == nil {
		err = derr
	}
	return err
}

const stateDirDefault = "/var/lib/hearth/netd"
