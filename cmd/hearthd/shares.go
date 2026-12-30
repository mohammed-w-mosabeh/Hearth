package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/netinfo"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/samba"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
	"github.com/mohammed-w-mosabeh/hearth/internal/tailnet"
)

type runJob = func(ctx context.Context, j pkgs.Job) (string, error)

// newSamba makes the shared folders (docs/specs/plus.md C6, SECURITY S35).
func newSamba(home string, b samba.Broker, run runJob, log *slog.Logger) *samba.Service {
	return samba.New(samba.Config{Home: home, UID: os.Getuid(), Broker: b, Run: run, Log: log,
		Active: func(ctx context.Context, unit string) (on bool) {
			withSystemBus(ctx, func(bus dbusx.Bus) { on = netinfo.UnitActive(ctx, bus, unit) })
			return on
		}})
}

// newTailnet makes the state of Tailscale (docs/specs/plus.md C6).
func newTailnet(run runJob, db *store.DB, notify func(ctx context.Context, summary, body, severity string) error, log *slog.Logger) *tailnet.Service {
	return tailnet.New(tailnet.Config{Settings: db, Run: run, Log: log,
		Notify: func(ctx context.Context, summary, body, severity string) {
			if err := notify(ctx, summary, body, severity); err != nil {
				log.Debug("tailnet: notification", "err", err)
			}
		}})
}

// withSystemBus calls f with the system bus, or with nil without one.
func withSystemBus(ctx context.Context, f func(dbusx.Bus)) {
	bus, err := dbusx.SystemBus(ctx)
	if err != nil {
		f(nil)
		return
	}
	defer func() { _ = bus.Close() }()
	f(bus)
}
