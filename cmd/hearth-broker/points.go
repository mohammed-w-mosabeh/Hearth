package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// Restore points (SECURITY S31). Each step but the last runs in a unit of its
// own; the last is started by apt's hook.
var pointSteps = map[string]func(context.Context) error{
	"point-make":     func(ctx context.Context) error { return pointMaker("").RunMake(ctx) },
	"point-plan":     func(ctx context.Context) error { return pointPlanner().RunPlan(ctx) },
	"point-rollback": func(ctx context.Context) error { return pointPlanner().RunRollback(ctx) },
	"point-health":   pointHealth,
	"point-hook": func(ctx context.Context) error {
		m, eyes := pointMaker(""), pointEyes()
		eyes.Resolve = nil // the hook asks nothing of the network
		m.State = eyes.See
		return m.RunHook(ctx, os.Stdin)
	},
}

func pointStore() *points.Store { return points.Open(filepath.Join(stateDir, "points")) }

func newestConfig() string { return configStore().Newest() }

func pointEyes() *points.Eyes {
	return &points.Eyes{Run: safeexec.Run, Units: systemUnits, Resolve: func(ctx context.Context, host string) error {
		_, err := net.DefaultResolver.LookupHost(ctx, host)
		return err
	}}
}

func pointMaker(spare string) *points.Maker {
	return &points.Maker{Store: pointStore(), Run: safeexec.Run, State: pointEyes().See, Snapshot: newestConfig, Spare: spare}
}

func pointPlanner() *points.Planner {
	return &points.Planner{Store: pointStore(), Run: safeexec.Run, Before: func(ctx context.Context, spare string, names []string) error {
		_, err := pointMaker(spare).Make(ctx, points.Request{Trigger: points.ByRollback, Packages: names, Download: points.No})
		return err
	}}
}

func pointHealth(ctx context.Context) error {
	eyes := pointEyes()
	w := &points.Watcher{Store: pointStore(), See: eyes.See, Compare: eyes.Compare, Snapshot: newestConfig,
		Busy: func() bool { return broker.DpkgBusy("/var/lib/dpkg") },
		Wait: func(ctx context.Context, d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		}}
	return w.Check(ctx)
}

func systemUnits(ctx context.Context) ([]points.Unit, error) {
	c, err := dbusx.SystemBus(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	var list []struct {
		Name, Description, Load, Active, Sub, Following string
		Path                                            dbus.ObjectPath
		Job                                             uint32
		JobType                                         string
		JobPath                                         dbus.ObjectPath
	}
	if err := c.Call(ctx, "org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager.ListUnits", []any{&list}); err != nil {
		return nil, err
	}
	out := make([]points.Unit, 0, len(list))
	for _, u := range list {
		out = append(out, points.Unit{Name: u.Name, Active: u.Active, Sub: u.Sub})
	}
	return out, nil
}

// pointService is the broker's side.
func pointService(log *slog.Logger, history *confhist.History) *points.Service {
	dial := func(ctx context.Context) (broker.SystemBus, error) {
		c, err := dbusx.SystemBus(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	return &points.Service{Store: pointStore(), Log: log, Record: history.Take,
		Start: func(ctx context.Context, unit string) error {
			return broker.RunOneshot(ctx, dial, 200*time.Millisecond, "restore points", unit)
		},
		Kick: func(ctx context.Context, unit string) error {
			c, err := dbusx.SystemBus(ctx)
			if err != nil {
				return errors.New("the system bus is not available")
			}
			defer func() { _ = c.Close() }()
			var job dbus.ObjectPath
			return c.Call(ctx, "org.freedesktop.systemd1", "/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager.StartUnit", []any{&job}, unit, "replace")
		}}
}
