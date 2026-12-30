// Package areas sums up what docs/specs/plus.md added: what could be brought
// back if this machine broke now (Home, the Recovery pages), a line for each
// area in the reports, and the areas in full for the command line. It reads
// Hearth's own GET routes and nothing else.
package areas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/mcp"
)

// Names are the areas, as the command line calls them.
var Names = []string{"restore", "backups", "config", "updates", "permissions", "shares", "tailscale", "launcher", "ai"}

// Routes is everything this package reads, method GET.
var Routes = append(slices.Clone(mcp.Routes), "mcp", "mcp/calls")

// Reader answers one of Routes as Hearth's page would see it.
type Reader func(ctx context.Context, route string, q url.Values) (body []byte, status int, err error)

// Service sums up.
type Service struct {
	Get Reader
	Log *slog.Logger
	Now func() time.Time
}

// into reads a route into v; false means that it could not be read.
func (s *Service) into(ctx context.Context, route string, q url.Values, v any) bool {
	b, status, err := s.Get(ctx, route, q)
	if err == nil && status != http.StatusOK {
		err = fmt.Errorf("status %d", status)
	}
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		s.Log.Debug("areas: not read", "route", route, "err", err)
	}
	return err == nil
}

type (
	point struct {
		ID   string `json:"id"`
		Time int64  `json:"time"`
	}
	pointList struct {
		Points []point `json:"points"`
	}
	backupList struct {
		Backups []struct {
			LastOK int64 `json:"last_ok"`
			Proven int64 `json:"proven"`
		} `json:"backups"`
	}
	timeline struct {
		Points []struct {
			Changes []struct {
				Path string `json:"path"`
				When int64  `json:"when"`
			} `json:"changes"`
		} `json:"points"`
		Next string `json:"next"`
	}
)

// Recovery answers: if this machine broke now, what could you get back?
// Times are Unix ms, 0 for never.
type Recovery struct {
	Light   int64 `json:"light"`   // the newest point of packages and settings
	Full    int64 `json:"full"`    // the newest point of the whole system
	Backups int   `json:"backups"` // of the user's files
	Stored  int64 `json:"stored"`  // the last good run
	Proven  int64 `json:"proven"`  // when files last came back as they were
	// Changed counts the files in /etc that changed since the newest point;
	// More says that there are more than were counted.
	Changed int  `json:"changed"`
	More    bool `json:"more"`
	// Unknown names what could not be read: restore, backups or config.
	Unknown []string `json:"unknown"`
}

// Recovery reads the three areas.
func (s *Service) Recovery(ctx context.Context) Recovery {
	out := Recovery{Unknown: []string{}}
	var light, full pointList
	var b backupList
	var okLight, okBackups bool
	var wg sync.WaitGroup
	wg.Go(func() { okLight = s.into(ctx, "restore", nil, &light) })
	wg.Go(func() { s.into(ctx, "restore/full", nil, &full) })
	wg.Go(func() { okBackups = s.into(ctx, "backups", nil, &b) })
	wg.Wait()
	for _, p := range light.Points {
		out.Light = max(out.Light, p.Time)
	}
	for _, p := range full.Points {
		out.Full = max(out.Full, p.Time)
	}
	if !okLight {
		out.Unknown = append(out.Unknown, "restore")
	}
	out.Backups = len(b.Backups)
	for _, x := range b.Backups {
		out.Stored, out.Proven = max(out.Stored, x.LastOK), max(out.Proven, x.Proven)
	}
	if !okBackups {
		out.Unknown = append(out.Unknown, "backups")
	}
	if since := max(out.Light, out.Full); since > 0 {
		var ok bool
		if out.Changed, out.More, ok = s.changed(ctx, since); !ok {
			out.Unknown = append(out.Unknown, "config")
		}
	}
	return out
}

// changed counts files in /etc that changed after since, on the newest page
// of the history.
func (s *Service) changed(ctx context.Context, since int64) (n int, more, ok bool) {
	var t timeline
	if !s.into(ctx, "config/timeline", nil, &t) {
		return 0, false, false
	}
	files := map[string]bool{}
	older := false
	for _, p := range t.Points {
		for _, c := range p.Changes {
			if c.When > since {
				files[c.Path] = true
			} else if c.When > 0 {
				older = true
			}
		}
	}
	return len(files), t.Next != "" && !older, true
}

// Line is one area in a report. What N and At mean depends on ID; the words
// are the report's.
type Line struct {
	ID string `json:"id"`
	// State is ok, look (the user should look at it), none (not set up) or
	// unknown (not read).
	State string `json:"state"`
	N     int    `json:"n"`
	At    int64  `json:"at,omitempty"` // Unix ms
}

// Lines is every area at once, with what happened since from.
func (s *Service) Lines(ctx context.Context, from time.Time) []Line {
	out := make([]Line, 0, len(Names))
	add := func(id string, read, set, look bool, n int, at int64) {
		l := Line{ID: id, State: "ok", N: n, At: at}
		switch {
		case !read:
			l = Line{ID: id, State: "unknown"}
		case !set:
			l = Line{ID: id, State: "none"}
		case look:
			l.State = "look"
		}
		out = append(out, l)
	}
	type items struct {
		Items []struct {
			Kind string `json:"kind"`
			N    int    `json:"n"`
		} `json:"items"`
	}

	var worse struct {
		Point string `json:"point"`
		Cut   bool   `json:"cut"`
	}
	s.into(ctx, "restore/attention", nil, &worse)
	r := s.Recovery(ctx)
	last := max(r.Light, r.Full)
	add("restore", !slices.Contains(r.Unknown, "restore"), last > 0, worse.Cut || worse.Point != "", 0, last)

	var sick items
	s.into(ctx, "backups/attention", nil, &sick)
	add("backups", !slices.Contains(r.Unknown, "backups"), r.Backups > 0, len(sick.Items) > 0, len(sick.Items), r.Proven)

	n, _, ok := s.changed(ctx, from.UnixMilli())
	add("config", ok, true, false, n, 0)

	var up struct {
		Reasons []struct {
			Security bool `json:"security"`
		} `json:"reasons"`
	}
	ok = s.into(ctx, "updates", nil, &up)
	urgent := 0
	for _, x := range up.Reasons {
		if x.Security {
			urgent++
		}
	}
	add("updates", ok, true, urgent > 0, len(up.Reasons), 0)

	var rights items
	ok = s.into(ctx, "flatpak/attention", nil, &rights)
	add("permissions", ok, true, len(rights.Items) > 0, len(rights.Items), 0)

	var smb struct {
		Installed bool       `json:"installed"`
		Shares    []struct{} `json:"shares"`
	}
	ok = s.into(ctx, "samba", nil, &smb)
	add("shares", ok, smb.Installed, false, len(smb.Shares), 0)

	var net struct {
		Installed bool `json:"installed"`
		Served    []struct {
			Public bool `json:"public"`
		} `json:"served"`
	}
	ok = s.into(ctx, "tailnet", nil, &net)
	public := 0
	for _, x := range net.Served {
		if x.Public {
			public++
		}
	}
	add("tailscale", ok, net.Installed, public > 0, public, 0)

	var launcher struct {
		Services []struct {
			ID     int64 `json:"id"`
			Paused bool  `json:"paused"`
		} `json:"services"`
		Status map[string]struct {
			State string `json:"state"`
		} `json:"status"`
	}
	ok = s.into(ctx, "launcher", nil, &launcher)
	down := 0
	for _, x := range launcher.Services {
		if !x.Paused && launcher.Status[strconv.FormatInt(x.ID, 10)].State == "down" {
			down++
		}
	}
	add("launcher", ok, len(launcher.Services) > 0, down > 0, down, 0)

	on, _, ok := s.ai(ctx)
	calls := 0
	if ok && on {
		calls = s.calls(ctx, from.UnixMilli())
	}
	add("ai", ok, on, false, calls, 0)
	return out
}

type aiClient struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Groups  []string `json:"groups"`
	Goes    string   `json:"goes"`
	Expires int64    `json:"expires"`
	Expired bool     `json:"expired"`
}

func (s *Service) ai(ctx context.Context) (on bool, clients []aiClient, ok bool) {
	var v struct {
		On      bool       `json:"on"`
		Paused  bool       `json:"paused"`
		Clients []aiClient `json:"clients"`
	}
	ok = s.into(ctx, "mcp", nil, &v)
	return v.On && !v.Paused, v.Clients, ok
}

const maxPages = 20 // of calls that are counted

func (s *Service) calls(ctx context.Context, from int64) (n int) {
	before := int64(0)
	for range maxPages {
		q := url.Values{}
		if before > 0 {
			q.Set("before", strconv.FormatInt(before, 10))
		}
		var v struct {
			Calls []struct {
				ID   int64 `json:"id"`
				Time int64 `json:"time"`
			} `json:"calls"`
			More bool `json:"more"`
		}
		if !s.into(ctx, "mcp/calls", q, &v) {
			return n
		}
		for _, c := range v.Calls {
			if c.Time < from {
				return n
			}
			n, before = n+1, c.ID
		}
		if !v.More || len(v.Calls) == 0 {
			return n
		}
	}
	return n
}

// Area is one area in full, for the command line.
func (s *Service) Area(ctx context.Context, name string) (json.RawMessage, error) {
	if name != "ai" {
		return mcp.Area(ctx, s.Get, s.Log, name)
	}
	on, clients, ok := s.ai(ctx)
	if !ok {
		return nil, errors.New("areas: the AI clients could not be read")
	}
	if clients == nil {
		clients = []aiClient{}
	}
	return json.Marshal(struct {
		On      bool       `json:"on"`
		Clients []aiClient `json:"clients"`
	}{on, clients})
}

const readTime = time.Minute

// Register adds the routes. The areas are for a read-only token too, so each
// has a path of its own (SECURITY S2a).
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/recovery", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readTime)
		defer cancel()
		reply(w, http.StatusOK, s.Recovery(ctx))
	})
	for _, name := range Names {
		mux.HandleFunc("GET /api/v1/areas/"+name, func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), readTime)
			defer cancel()
			v, err := s.Area(ctx, name)
			var why mcp.AreaError
			switch {
			case err == nil:
				reply(w, http.StatusOK, v)
			case errors.As(err, &why):
				reply(w, http.StatusServiceUnavailable, map[string]string{"error": why.Error()})
			default:
				s.Log.Warn("areas: failed", "area", name, "err", err)
				reply(w, http.StatusInternalServerError, map[string]string{"error": "this could not be read"})
			}
		})
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
