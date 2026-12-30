package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/hissa"
	"github.com/mohammed-w-mosabeh/hearth/internal/restore"
)

func newRestore(reg *actions.Registry, client *broker.Client, net *hissa.Service, notify func(ctx context.Context, summary, body, severity string) error, log *slog.Logger) *restore.Service {
	return restore.New(restore.Config{Broker: client, Active: systemUnitActive, Log: log,
		Plan: func(ctx context.Context, op, target string) (actions.Plan, error) {
			a, ok := reg.Lookup("package/" + op)
			if !ok {
				return actions.Plan{}, errors.New("no such package action")
			}
			req := actions.Request{Target: target, Params: map[string]string{}}
			if err := a.Validate(req); err != nil {
				return actions.Plan{}, err
			}
			return a.Plan(ctx, req)
		},
		Metered: func(ctx context.Context) bool { return net.Status(ctx).Network.Metered },
		Notify: func(ctx context.Context, summary, body string) {
			if err := notify(ctx, summary, body, "warning"); err != nil {
				log.Debug("restore points: notification", "err", err)
			}
		}})
}
