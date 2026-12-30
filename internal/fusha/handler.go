package fusha

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
)

// Mux is the subset of api.Mux the routes need.
type Mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}

const (
	maxBody  = 64 << 10
	maxDepth = 3
	// Children shown of the folder itself, and of the ones below it.
	maxKids, maxInner = 200, 24
)

// lowPct is when a mount is short of space (spec 4.1, emergency mode).
const lowPct = 5

func (m Mount) low() bool { return m.Size > 0 && m.Free*100 < m.Size*lowPct }

// Register adds the routes. The browser names findings, scans and nodes by
// number; no path to remove ever comes from it.
func (s *Service) Register(mux Mux) {
	mux.HandleFunc("GET /api/v1/fusha/summary", s.reply(func(r *http.Request) (any, error) { return s.Summary(r.Context()) }))
	mux.HandleFunc("POST /api/v1/fusha/scans", s.reply(func(r *http.Request) (any, error) {
		var body struct {
			Scope string `json:"scope"`
			Root  string `json:"root"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		if body.Scope != "user" && body.Scope != "system" {
			return nil, badRequest("scope must be user or system")
		}
		return s.StartScan(r.Context(), body.Scope, body.Root)
	}))
	mux.HandleFunc("DELETE /api/v1/fusha/scans/{id}", s.reply(func(r *http.Request) (any, error) {
		id, err := number(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return struct{}{}, s.CancelScan(id)
	}))
	mux.HandleFunc("GET /api/v1/fusha/tree", s.reply(func(r *http.Request) (any, error) {
		q := r.URL.Query()
		id, err := number(q.Get("scan"))
		if err != nil {
			return nil, err
		}
		node, err := number(q.Get("node"))
		if err != nil {
			return nil, err
		}
		depth, err := number(q.Get("depth"))
		if err != nil || depth < 1 || depth > maxDepth {
			return nil, badRequest("depth must be 1 to 3")
		}
		return s.Tree(r.Context(), id, node, int(depth))
	}))
	mux.HandleFunc("GET /api/v1/fusha/findings", s.reply(func(r *http.Request) (any, error) {
		items, err := s.Findings(r.Context())
		return map[string]any{"items": items}, err
	}))
	mux.HandleFunc("GET /api/v1/fusha/packages", s.reply(func(r *http.Request) (any, error) {
		items := []Package{}
		if s.cfg.Packages != nil {
			items = append(items, s.cfg.Packages(r.Context())...)
		}
		return map[string]any{"items": items}, nil
	}))
	mux.HandleFunc("GET /api/v1/fusha/projects", s.reply(func(r *http.Request) (any, error) {
		items, err := s.Projects(r.Context())
		return map[string]any{"items": items}, err
	}))
	mux.HandleFunc("GET /api/v1/fusha/projects/{id}/rebuild", s.reply(func(r *http.Request) (any, error) {
		id, err := number(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return s.PreviewRebuild(r.Context(), id)
	}))
	mux.HandleFunc("POST /api/v1/fusha/projects/{id}/rebuild", s.reply(func(r *http.Request) (any, error) {
		id, err := number(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		var body struct {
			Token string `json:"token"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		return struct{}{}, s.Rebuild(r.Context(), id, body.Token)
	}))
	mux.HandleFunc("GET /api/v1/fusha/keep", s.reply(func(r *http.Request) (any, error) {
		items, err := s.Kepts(r.Context())
		return map[string]any{"items": items}, err
	}))
	for method, on := range map[string]bool{"POST": true, "DELETE": false} {
		mux.HandleFunc(method+" /api/v1/fusha/keep", s.reply(func(r *http.Request) (any, error) {
			var body keepBody
			if err := decode(r, &body); err != nil {
				return nil, err
			}
			return struct{}{}, s.Keep(r.Context(), body, on)
		}))
	}
	mux.HandleFunc("POST /api/v1/fusha/plans", s.reply(func(r *http.Request) (any, error) {
		var body struct {
			Findings []int64 `json:"findings"`
			Mode     string  `json:"mode"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		return s.NewPlan(r.Context(), body.Findings, body.Mode, "ui")
	}))
	mux.HandleFunc("POST /api/v1/fusha/plans/{id}/execute", s.reply(func(r *http.Request) (any, error) {
		id, err := number(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		var body struct {
			Token   string `json:"token"`
			Confirm string `json:"confirm"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		return struct{}{}, s.Execute(r.Context(), id, body.Token, body.Confirm)
	}))
	mux.HandleFunc("GET /api/v1/fusha/ops", s.reply(func(r *http.Request) (any, error) { return s.Ops(r.Context()) }))
	mux.HandleFunc("GET /api/v1/fusha/ops/{id}/restore", s.reply(func(r *http.Request) (any, error) {
		id, err := number(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return s.PreviewRestore(r.Context(), id)
	}))
	mux.HandleFunc("POST /api/v1/fusha/ops/{id}/restore", s.reply(func(r *http.Request) (any, error) {
		id, err := number(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		var body struct {
			Token string `json:"token"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		return struct{}{}, s.Restore(r.Context(), id, body.Token)
	}))
	mux.HandleFunc("GET /api/v1/fusha/ghost", s.reply(func(r *http.Request) (any, error) {
		l, err := s.Ghosts(r.Context(), false)
		return map[string]any{"items": ghostRows(l)}, err
	}))
	// A POST: it asks for the password.
	mux.HandleFunc("POST /api/v1/fusha/ghost", s.reply(func(r *http.Request) (any, error) {
		if err := decode(r, &struct{}{}); err != nil {
			return nil, err
		}
		if s.cfg.Broker == nil {
			return map[string]any{"items": []GhostRow{}, "reason": "no_broker"}, nil
		}
		l, err := s.Ghosts(r.Context(), true)
		if err != nil {
			s.cfg.Log.Warn("fusha: deleted files of the system", "err", err)
		}
		return map[string]any{"items": ghostRows(l), "reason": reason(err)}, nil
	}))
	mux.HandleFunc("GET /api/v1/fusha/growth", s.reply(func(r *http.Request) (any, error) {
		days, err := number(r.URL.Query().Get("days"))
		if err != nil || days < 1 || days > keepGrowth {
			return nil, badRequest("days must be 1 to 400")
		}
		return s.Growth(r.Context(), r.URL.Query().Get("mount"), int(days))
	}))
	mux.HandleFunc("GET /api/v1/fusha/settings", s.reply(func(r *http.Request) (any, error) { return s.Settings(r.Context()) }))
	mux.HandleFunc("PUT /api/v1/fusha/settings", s.reply(func(r *http.Request) (any, error) {
		v := defaults()
		if err := decode(r, &v); err != nil {
			return nil, err
		}
		if v.Exclude == nil {
			v.Exclude = []string{}
		}
		if err := v.check(); err != nil {
			return nil, badRequest(err.Error())
		}
		return v, s.SaveSettings(r.Context(), v)
	}))
}

type badRequest string

func (b badRequest) Error() string { return string(b) }

func (s *Service) reply(do func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := do(r)
		status := http.StatusOK
		if err != nil {
			var bad badRequest
			switch {
			case errors.As(err, &bad), errors.Is(err, ErrBadRoot), errors.Is(err, ErrConfirm):
				status = http.StatusBadRequest
			case errors.Is(err, ErrNoScan), errors.Is(err, ErrNotHeld), errors.Is(err, ErrNoProject), errors.Is(err, ErrGone):
				status = http.StatusNotFound
			case errors.Is(err, ErrBusy), errors.Is(err, ErrToken), errors.Is(err, ErrWorking), errors.Is(err, ErrStale):
				status = http.StatusConflict
			default:
				s.cfg.Log.Warn("fusha: request failed", "path", r.URL.Path, "err", err)
				status, err = http.StatusInternalServerError, errors.New("that did not work; see Hearth's log")
			}
			v = map[string]string{"error": err.Error()}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest("the request is not valid")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return badRequest("the request is not valid")
	}
	return nil
}

func number(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, badRequest("a number is missing or not valid")
	}
	return n, nil
}

// MountCard is a mount on the Overview.
type MountCard struct {
	Mount
	Low     bool             `json:"low"`
	Reclaim map[string]int64 `json:"reclaim"`
	// Scan is the newest scan of the whole mount, and Gap what it explains.
	Scan *Scan `json:"scan,omitempty"`
	Gap  *Gap  `json:"gap,omitempty"`
}

// Summary is what the page shows first.
type Summary struct {
	Mounts  []MountCard `json:"mounts"`
	User    *Scan       `json:"user,omitempty"`
	Running *Scan       `json:"running,omitempty"`
	Metered bool        `json:"metered"`
	Held    struct {
		Count int64 `json:"count"`
		Bytes int64 `json:"bytes"`
	} `json:"held"`
	Trash *clean.Trashed `json:"trash,omitempty"`
}

// Summary adds up the mounts and the last scan.
func (s *Service) Summary(ctx context.Context) (Summary, error) {
	out := Summary{Mounts: []MountCard{}, Running: s.Running()}
	sc, _, ok, err := s.lastScan(ctx)
	if err != nil {
		return out, err
	}
	if ok {
		out.User = &sc
	}
	found, err := s.Findings(ctx)
	if err != nil {
		return out, err
	}
	if out.Held.Count, out.Held.Bytes, err = s.heldSum(ctx); err != nil {
		return out, err
	}
	out.Metered, out.Trash = s.metered(ctx), s.Trash(ctx)
	for _, m := range s.mounts(ctx) {
		c := MountCard{Mount: m, Low: m.low(), Reclaim: s.reclaim(found, m.Path)}
		if c.Scan, c.Gap, err = s.systemScan(ctx, m.Path); err != nil {
			return out, err
		}
		out.Mounts = append(out.Mounts, c)
	}
	return out, nil
}

// reclaim sums by label what of found is on a mount.
func (*Service) reclaim(found []Finding, mount string) map[string]int64 {
	out := map[string]int64{}
	var st unix.Stat_t
	if unix.Lstat(mount, &st) != nil {
		return out
	}
	for _, f := range found {
		if f.dev == st.Dev && f.dev != 0 && f.offered() {
			out[f.Label] += max(0, f.Bytes-f.Shared)
		}
	}
	return out
}

// TreeNode is a folder on the map.
type TreeNode struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Bytes    int64      `json:"bytes"`
	Files    int64      `json:"files"`
	Kind     string     `json:"kind"`
	Label    string     `json:"label,omitempty"`
	Newest   int64      `json:"newest,omitempty"` // Unix seconds
	Children []TreeNode `json:"children,omitzero"`
	More     *More      `json:"more,omitempty"`
}

// More sums what is not listed.
type More struct {
	N     int64 `json:"n"`
	Bytes int64 `json:"bytes"`
}

// Tree is a folder with what is in it.
type Tree struct {
	Scan int64      `json:"scan"`
	Path []TreeStep `json:"path"`
	Full string     `json:"full"`
	Node TreeNode   `json:"node"`
}

// TreeStep is a folder on the way to the one shown.
type TreeStep struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Tree returns node of a scan with depth levels below it.
func (s *Service) Tree(ctx context.Context, id, node int64, depth int) (Tree, error) {
	t, err := s.open(ctx, id)
	if err != nil {
		return Tree{}, err
	}
	if node >= int64(len(t.Nodes)) {
		return Tree{}, ErrNoScan
	}
	at := int32(node) // #nosec G115 -- below the node count
	out := Tree{Scan: id, Full: valid(t.Path(at)), Node: t.node(at, depth, maxKids)}
	for i := at; i >= 0; i = t.Nodes[i].Parent {
		out.Path = append(out.Path, TreeStep{ID: int64(i), Name: valid(t.Nodes[i].Name)})
	}
	slices.Reverse(out.Path)
	return out, nil
}

func valid(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }

func (t *tree) node(i int32, depth, most int) TreeNode {
	n := t.Nodes[i]
	out := TreeNode{ID: int64(i), Name: valid(n.Name), Bytes: n.Bytes, Files: n.Files, Kind: n.Kind.String(), Label: t.labels[i], Newest: n.Newest}
	kids := t.kids[i]
	if depth == 0 || len(kids) == 0 {
		// Children the map did not get to, so that it can be opened.
		if len(kids) > 0 {
			out.Children = []TreeNode{}
		}
		return out
	}
	rest := More{N: n.Files, Bytes: n.Bytes}
	for _, k := range kids[:min(len(kids), most)] {
		c := t.node(k, depth-1, maxInner)
		rest.N -= c.Files
		rest.Bytes -= c.Bytes
		out.Children = append(out.Children, c)
	}
	if rest.N > 0 && rest.Bytes > 0 {
		out.More = &rest
	}
	return out
}

// sortBy sorts nodes by size, largest first.
func sortBy(list []int32, size func(int32) int64) {
	slices.SortStableFunc(list, func(a, b int32) int { return int(max(-1, min(1, size(b)-size(a)))) })
}
