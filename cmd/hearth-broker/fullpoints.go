package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/fullpoint"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
)

// Full restore points (SECURITY S32), each step in a unit of its own.
func init() {
	pointSteps["full-plan"] = func(ctx context.Context) error { return fullMaker(true).RunPlan(ctx) }
	pointSteps["full-job"] = func(ctx context.Context) error { return fullMaker(false).RunJob(ctx) }
	pointSteps["full-restore"] = func(ctx context.Context) error { return fullMaker(false).RunRestore(ctx) }
}

func fullMaker(ro bool) *fullpoint.Maker {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return fullpoint.System(filepath.Join(stateDir, "points"), "/run/hearth-full", strings.TrimSpace(string(b)), ro)
}

func fullService(log *slog.Logger, history *confhist.History, light *points.Service) *fullpoint.Service {
	return &fullpoint.Service{Store: fullpoint.Open(filepath.Join(stateDir, "points")), Log: log, Light: light.Before, Lights: light.Store.List,
		Record: func(ctx context.Context, when string) string {
			history.Take(ctx, when)
			return newestConfig()
		},
		InMenu: fullpoint.ThisMachine().InMenu,
		Start: func(ctx context.Context, unit string) error {
			return broker.RunOneshot(ctx, systemBus, 200*time.Millisecond, "restore points", unit)
		},
		Mount: func(ctx context.Context, on bool) error { return switchUnit(ctx, fullpoint.DebsUnit, on) },
	}
}

func systemBus(ctx context.Context) (broker.SystemBus, error) {
	c, err := dbusx.SystemBus(ctx)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// switchUnit starts or stops a unit and waits until it is so.
func switchUnit(ctx context.Context, unit string, on bool) error {
	c, err := dbusx.SystemBus(ctx)
	if err != nil {
		return errors.New("the system bus is not available")
	}
	defer func() { _ = c.Close() }()
	const dest, manager = "org.freedesktop.systemd1", "org.freedesktop.systemd1.Manager"
	call := manager + ".StopUnit"
	if on {
		call = manager + ".StartUnit"
	}
	var job, path dbus.ObjectPath
	if err := c.Call(ctx, dest, "/org/freedesktop/systemd1", call, []any{&job}, unit, "replace"); err != nil {
		return err
	}
	if err := c.Call(ctx, dest, "/org/freedesktop/systemd1", manager+".LoadUnit", []any{&path}, unit); err != nil {
		return err
	}
	for range 100 {
		var state dbus.Variant
		if err := c.Call(ctx, dest, path, "org.freedesktop.DBus.Properties.Get", []any{&state}, "org.freedesktop.systemd1.Unit", "ActiveState"); err != nil {
			return err
		}
		switch s, _ := state.Value().(string); {
		case s == "active" && on, s == "inactive": // also when its condition says that there is nothing to do
			return nil
		case s == "failed":
			return errors.New("the unit failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return errors.New("the unit did not follow in time")
}
