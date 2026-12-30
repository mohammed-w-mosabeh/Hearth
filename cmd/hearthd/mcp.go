package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/api"
	"github.com/mohammed-w-mosabeh/hearth/internal/collect"
	"github.com/mohammed-w-mosabeh/hearth/internal/mcp"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// mcpSentDir is where what AI clients got stays for an hour, in the data
// folder. Hearth's own backups leave it out.
const mcpSentDir = "mcp-sent"

// startMCP adds /mcp and its page (docs/specs/plus.md C7, SECURITY S36). It
// hands the server a reader of its closed list of GET routes and nothing
// else: no broker, no actions, no preview tokens. What that reader starts is
// marked readonly, which the broker client and the actions check.
func startMCP(srv *api.Server, db *store.DB, paths Paths, log *slog.Logger, appName func(string) (string, bool)) (*mcp.Server, error) {
	srv.API.HandleFunc("GET /api/v1/processes", handleProcesses(appName))
	s, err := mcp.New(mcp.Config{
		Dir: filepath.Join(paths.ConfigDir, "mcp"), Sent: filepath.Join(paths.DataDir, mcpSentDir), Log: log, Now: time.Now, Port: srv.Port,
		Get: srv.Reader(mcp.Routes),
		Audit: func(ctx context.Context, action, target, result string) error {
			return db.Audit(ctx, store.AuditEntry{Origin: store.OriginLocal, UID: os.Getuid(), Action: action, Target: target, Result: result})
		},
		Add: func(ctx context.Context, c *mcp.Call) (err error) {
			c.ID, err = db.AddMCPCall(ctx, os.Getuid(), store.MCPCall{Time: c.Time, Client: c.Client, Tool: c.Tool, Args: c.Args, Bytes: c.Bytes, Millis: c.Millis, Result: c.Result})
			return err
		},
		Calls: func(ctx context.Context, before int64, limit int) ([]mcp.Call, error) {
			l, err := db.MCPCalls(ctx, before, limit)
			out := make([]mcp.Call, 0, len(l))
			for _, c := range l {
				out = append(out, mcp.Call{ID: c.ID, Time: c.Time, Client: c.Client, Tool: c.Tool, Args: c.Args, Bytes: c.Bytes, Millis: c.Millis, Result: c.Result})
			}
			return out, err
		},
		Names:   func() (users, hosts []string) { return namesIn("/etc") },
		Command: "/usr/bin/hearth",
	})
	if err != nil {
		return nil, err
	}
	s.Register(srv.API)
	srv.SetMCP(s)
	return s, nil
}

// handleProcesses serves GET /api/v1/processes: what runs, measured over one
// second with a sampler of its own, so nothing stays in memory.
func handleProcesses(appName func(string) (string, bool)) func(http.ResponseWriter, *http.Request) {
	busy := make(chan struct{}, 1)
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case busy <- struct{}{}:
			defer func() { <-busy }()
		case <-r.Context().Done():
			return
		}
		p := collect.NewProcSampler(collect.ProcConfig{AppName: appName})
		_, err := p.Scan()
		if err == nil {
			select {
			case <-time.After(time.Second):
			case <-r.Context().Done():
				return
			}
		}
		var snap collect.ProcSnapshot
		if err == nil {
			snap, err = p.Scan()
		}
		if err != nil {
			http.Error(w, "the processes could not be read", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(snap)
	}
}

// namesIn reads the people and computers that etc names: accounts of people
// with the names they were given, this computer, and /etc/hosts.
func namesIn(etc string) (users, hosts []string) {
	each := func(name string, do func(line string)) {
		f, err := os.Open(filepath.Join(etc, name)) // #nosec G304 -- fixed names in /etc
		if err != nil {
			return
		}
		defer func() { _ = f.Close() }()
		for sc := bufio.NewScanner(f); sc.Scan(); {
			do(sc.Text())
		}
	}
	each("passwd", func(l string) {
		f := strings.Split(l, ":")
		if len(f) < 7 {
			return
		}
		if uid, err := strconv.Atoi(f[2]); err != nil || uid < 1000 || uid >= 60000 {
			return
		}
		full, _, _ := strings.Cut(f[4], ",")
		users = append(append(users, f[0], full), strings.Fields(full)...)
	})
	each("hostname", func(l string) { hosts = append(hosts, l) })
	each("hosts", func(l string) {
		l, _, _ = strings.Cut(l, "#")
		if f := strings.Fields(l); len(f) > 1 {
			hosts = append(hosts, f[1:]...)
		}
	})
	return users, hosts
}
