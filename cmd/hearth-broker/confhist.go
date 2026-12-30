package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/confhist"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

const etcDir = "/etc"

func configStore() *confhist.Store { return &confhist.Store{Dir: filepath.Join(stateDir, "confhist")} }

func configHistory(log *slog.Logger) *confhist.History {
	return &confhist.History{Store: configStore(), Etc: etcDir, Log: log,
		Dpkg: confhist.Dpkg{Status: "/var/lib/dpkg/status", Info: "/var/lib/dpkg/info", Ucf: "/var/lib/ucf"},
		Start: func(ctx context.Context, unit string) error {
			return broker.RunOneshot(ctx, func(ctx context.Context) (broker.SystemBus, error) {
				c, err := dbusx.SystemBus(ctx)
				if err != nil {
					return nil, err
				}
				return c, nil
			}, 50*time.Millisecond, "config history", unit)
		}}
}

func configSnapshot(ctx context.Context) error {
	if os.Geteuid() != 0 {
		return errors.New("runs as root, started by its timer")
	}
	store := configStore()
	t := &confhist.Taker{Store: store, Etc: etcDir, Sources: confhist.Sources{
		Log: "/var/log", Info: "/var/lib/dpkg/info",
		Sessions: func(ctx context.Context, since time.Time) []confhist.Session {
			res, err := safeexec.Run(ctx, "journalctl-root", safeexec.RootArgs(since.Unix())...)
			if err != nil {
				return nil // no journal: the cause stays unknown
			}
			return confhist.ParseSessions(res.Stdout, time.Now())
		},
		Windows: func(since time.Time) []confhist.Window {
			return slices.Concat(store.Windows(since), confhist.HelperWindows(proto.AuditLog, since))
		},
	}, Commits: etckeeper}
	_, err := t.Take(ctx)
	return err
}

// etckeeper lists the commits of its repository, if there is one.
func etckeeper(ctx context.Context) []confhist.Commit {
	for _, p := range []string{"/etc/.git", "/etc/.etckeeper"} {
		if _, err := os.Lstat(p); err != nil {
			return nil
		}
	}
	res, err := safeexec.Run(ctx, "git-etckeeper", safeexec.EtckeeperLog...)
	if err != nil {
		return nil
	}
	return parseCommits(string(res.Stdout))
}

func parseCommits(out string) []confhist.Commit {
	var list []confhist.Commit
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 {
			continue
		}
		at, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil || len(f[0]) != 40 && len(f[0]) != 64 {
			continue
		}
		list = append(list, confhist.Commit{Hash: f[0][:12], Time: at * 1000, Subject: f[2]})
	}
	return list
}

func configCheck(ctx context.Context) error {
	return configStore().RunCheck(ctx, func(ctx context.Context, cmd string, args []string) confhist.Ran {
		res, err := safeexec.Run(ctx, cmd, args...)
		r := confhist.Ran{OK: err == nil, Missing: errors.Is(err, safeexec.ErrBinary), Output: string(res.Stderr)}
		if cmd == "etc-findmnt" {
			r.Output += string(res.Stdout) // it speaks there; testparm would print the whole file
		}
		if err != nil && strings.TrimSpace(r.Output) == "" {
			r.Output = err.Error()
		}
		return r
	})
}

func configUndo(ctx context.Context) error { return configStore().RunUndo(ctx, etcDir) }
