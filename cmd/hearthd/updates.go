package main

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/discovery"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/hissa"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/posture"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
	"github.com/mohammed-w-mosabeh/hearth/internal/updates"
)

type updatesDeps struct {
	Paths   Paths
	Self    string
	Run     func(ctx context.Context, j pkgs.Job) (string, error)
	DB      *store.DB
	Broker  *broker.Client
	Posture *posture.Scanner
	Hissa   *hissa.Service
	Dpkg    *discovery.Dpkg
	Log     *slog.Logger
}

func newUpdates(d updatesDeps) *updates.Service {
	pk := &pkgs.Client{Dial: func(ctx context.Context) (pkgs.Bus, error) { return dbusx.SystemBus(ctx) }}
	return updates.New(updates.Config{
		Run: d.Run, Exe: d.Self, Dir: filepath.Join(d.Paths.DataDir, "updates"),
		Refresh: pk.Refresh, Broker: d.Broker, Last: d.DB.LastAction, Active: systemUnitActive,
		Restart: func(ctx context.Context) posture.Restart { return d.Posture.Restart(ctx, false) },
		Owners:  d.Dpkg.Owners,
		Metered: func(ctx context.Context) (metered, held bool) {
			st := d.Hissa.Status(ctx)
			return st.Network.Metered, st.Network.Metered && st.State == proto.StateMetering
		},
		Log: d.Log,
	})
}
