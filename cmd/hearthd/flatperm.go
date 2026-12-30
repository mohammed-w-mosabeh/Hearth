package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/flatperm"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// newFlatperm makes the permissions of Flatpak apps (docs/specs/plus.md C5,
// SECURITY S34).
func newFlatperm(p Paths, home, self string, run func(ctx context.Context, j pkgs.Job) (string, error), db *store.DB, notify func(ctx context.Context, summary, body, severity string) error, log *slog.Logger) *flatperm.Service {
	return flatperm.New(flatperm.Config{
		Reader: flatperm.Reader{Home: home, Data: filepath.Dir(p.DataDir), Run: os.Getenv("XDG_RUNTIME_DIR")},
		DB:     db, Exe: self, Dir: filepath.Join(p.DataDir, "flatperm"), Run: run, Log: log,
		Bus: func(ctx context.Context) (flatperm.Bus, error) { return dbusx.SessionBus(ctx) },
		Notify: func(ctx context.Context, summary, body, severity string) {
			if err := notify(ctx, summary, body, severity); err != nil {
				log.Debug("flatpak rights: notification", "err", err)
			}
		},
	})
}
