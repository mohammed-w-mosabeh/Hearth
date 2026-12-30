package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/filebackup"
	"github.com/mohammed-w-mosabeh/hearth/internal/hissa"
	"github.com/mohammed-w-mosabeh/hearth/internal/netinfo"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/power"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
	"github.com/mohammed-w-mosabeh/hearth/internal/sysbackup"
	"github.com/mohammed-w-mosabeh/hearth/internal/udisk"
)

type backupDeps struct {
	Paths  Paths
	Home   string
	Self   string
	Run    func(ctx context.Context, j pkgs.Job) (string, error)
	DB     *store.DB
	Hissa  *hissa.Service
	Power  *power.Watcher
	Notify func(ctx context.Context, summary, body, severity string) error
	Hub    interface {
		Publish(topic string, data any) error
	}
	System *sysbackup.Page
	Log    *slog.Logger
}

// newBackups makes the backups of the user's files (docs/specs/plus.md C4,
// SECURITY S33).
func newBackups(d backupDeps) *filebackup.Service {
	dir := filepath.Join(d.Paths.DataDir, "backups")
	host, _ := os.Hostname()
	return filebackup.New(filebackup.Config{
		DB: d.DB, Dir: dir, Keys: &filebackup.Keys{Path: filepath.Join(d.Paths.ConfigDir, "backup-keys.json")}, Own: []string{dir, filepath.Join(d.Paths.DataDir, mcpSentDir)}, Never: []string{d.Paths.DataDir, d.Paths.ConfigDir},
		Canary: filepath.Join(d.Paths.DataDir, "backup-canary"), Trash: filepath.Join(d.Home, ".local/share/Trash"),
		Home: d.Home, Host: restic.HostName(host), Exe: d.Self, Run: d.Run, Log: d.Log,
		Volumes: udisk.Volumes{Dial: func(ctx context.Context) (dbusx.Bus, error) { return dbusx.SystemBus(ctx) }},
		Metered: func(ctx context.Context) bool { return metered(ctx, d.Hissa) },
		Battery: func() (float64, bool) {
			st := d.Power.Snapshot()
			if len(st.Batteries) == 0 || st.OnAC == nil || *st.OnAC {
				return 0, false
			}
			have, full := 0.0, 0.0
			for _, b := range st.Batteries {
				have, full = have+b.EnergyWh, full+b.FullWh
			}
			if full <= 0 {
				return st.Batteries[0].Pct, true
			}
			return have / full * 100, true
		},
		Remotes: func(ctx context.Context) ([]string, error) {
			res, err := safeexec.Run(ctx, "rclone-remotes", safeexec.RcloneRemotes()...)
			if err != nil {
				return nil, err
			}
			out := []string{}
			for _, l := range strings.Fields(string(res.Stdout)) {
				out = append(out, strings.TrimSuffix(l, ":"))
			}
			return out, nil
		},
		Notify: func(ctx context.Context, summary, body, severity string) {
			if err := d.Notify(ctx, summary, body, severity); err != nil {
				d.Log.Debug("backups: notification", "err", err)
			}
		},
		Also: func() []filebackup.AttentionItem {
			out := []filebackup.AttentionItem{}
			for _, t := range d.System.Trouble() {
				out = append(out, filebackup.AttentionItem{Backup: "system", Name: "System", Trouble: filebackup.Trouble{Kind: t.Kind, Severity: t.Severity, Code: t.Code, Since: t.Since}})
			}
			return out[:min(len(out), 1)]
		},
		Changed: func() { _ = d.Hub.Publish("backups", map[string]bool{"changed": true}) },
	})
}

// metered asks Hissa first, then NetworkManager.
func metered(ctx context.Context, h *hissa.Service) bool {
	if h.Status(ctx).Network.Metered {
		return true
	}
	bus, err := dbusx.SystemBus(ctx)
	if err != nil {
		return false
	}
	defer func() { _ = bus.Close() }()
	return netinfo.Metered(ctx, bus)
}
