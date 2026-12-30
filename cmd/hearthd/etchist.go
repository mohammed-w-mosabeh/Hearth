package main

import (
	"context"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
)

// systemUnitActive asks systemd whether a unit runs.
func systemUnitActive(ctx context.Context, unit string) bool {
	bus, err := dbusx.SystemBus(ctx)
	if err != nil {
		return false
	}
	defer func() { _ = bus.Close() }()
	const systemd = "org.freedesktop.systemd1"
	var path dbus.ObjectPath
	if bus.Call(ctx, systemd, "/org/freedesktop/systemd1", systemd+".Manager.GetUnit", []any{&path}, unit) != nil {
		return false // not loaded
	}
	props, err := bus.GetAll(ctx, systemd, path, systemd+".Unit")
	if err != nil {
		return false
	}
	state, _ := props["ActiveState"].Value().(string)
	return state == "active" || state == "reloading"
}
