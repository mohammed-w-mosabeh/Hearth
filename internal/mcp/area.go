package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"
)

// areaTools are the parts of Hearth the command line can read, each through
// the tool that already picks what may be shown and masks secrets.
var areaTools = map[string]struct{ tool, args string }{
	"restore":     {"restore_points", `{"limit":100}`},
	"backups":     {"backups", ``},
	"config":      {"config_changes", `{"limit":100}`},
	"shares":      {"file_shares", ``},
	"tailscale":   {"tailscale", ``},
	"updates":     {"updates", `{"limit":100}`},
	"permissions": {"flatpak_permissions", `{"limit":100}`},
	"launcher":    {"launcher_services", `{"limit":100}`},
}

// AreaError is a failure in words for the user.
type AreaError string

func (e AreaError) Error() string { return string(e) }

// Area answers for one of areaTools with a tool's own answer. It works with
// the server for AI clients off: nothing of it runs. Names stay as they are,
// since the answer goes to the user; secrets are masked as always.
func Area(ctx context.Context, get func(ctx context.Context, route string, q url.Values) ([]byte, int, error), log *slog.Logger, name string) (json.RawMessage, error) {
	a, ok := areaTools[name]
	if !ok {
		return nil, AreaError("no such area")
	}
	s := &Server{cfg: Config{Get: get, Now: time.Now, Log: log}}
	read := func(tool, args string) (rec, *call, error) {
		for i := range tools {
			if t := &tools[i]; t.name == tool {
				c := &call{s: s, ctx: ctx, client: Client{Groups: Groups, Real: true}}
				out, err := run(c, t, json.RawMessage(args))
				return out, c, err
			}
		}
		return nil, nil, fmt.Errorf("mcp: no tool %s", tool)
	}
	out, c, err := read(a.tool, a.args)
	if err == nil && name == "updates" {
		var more rec
		if more, _, err = read(a.tool, `{"limit":100,"show":"not_arriving"}`); err == nil {
			for _, f := range more {
				if f.Name == "not_arriving" {
					out.put(f.Name, f.Val)
				}
			}
		}
	}
	if err != nil {
		var p problem
		if errors.As(err, &p) {
			return nil, AreaError(c.hide(limit(p.Error(), 500)))
		}
		return nil, err
	}
	if len(c.missed) > 0 {
		out.put("could_not_read", c.missed)
	}
	out.each(c.hide)
	return json.Marshal(out)
}
