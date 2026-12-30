package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/netinfo"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/sysbackup"
	"github.com/mohammed-w-mosabeh/hearth/internal/udisk"
)

// The backup of root's part (SECURITY S33), in a unit of its own.
func init() {
	pointSteps["system-backup"] = func(ctx context.Context) error {
		u := &sysbackup.Unit{Dir: sysbackup.Dir(filepath.Join(stateDir, "sysbackup")), State: stateDir, Run: safeexec.RunSecret, Now: time.Now, Log: slog.Default(),
			Fits:    proof.Fits,
			Low:     func() bool { return sysbackup.LowBattery("/sys") },
			Volumes: udisk.Volumes{Dial: func(ctx context.Context) (dbusx.Bus, error) { return dbusx.SystemBus(ctx) }},
			Metered: func(ctx context.Context) bool {
				bus, err := dbusx.SystemBus(ctx)
				if err != nil {
					return false
				}
				defer func() { _ = bus.Close() }()
				return netinfo.Metered(ctx, bus)
			}}
		return u.Main(ctx)
	}
}

func systemBackup() *sysbackup.Service {
	host, _ := os.Hostname()
	return &sysbackup.Service{Dir: sysbackup.Dir(filepath.Join(stateDir, "sysbackup")), Host: restic.HostName(host), Now: time.Now,
		Start: func(ctx context.Context, unit string) error {
			return broker.RunOneshot(ctx, systemBus, 200*time.Millisecond, "the system's backup", unit)
		},
		Kick: func(ctx context.Context, unit string) error {
			c, err := dbusx.SystemBus(ctx)
			if err != nil {
				return broker.Errorf(broker.CodeFailed, "the system bus is not available")
			}
			defer func() { _ = c.Close() }()
			var job dbus.ObjectPath
			return c.Call(ctx, "org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager.StartUnit", []any{&job}, unit, "replace")
		}}
}
