package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// HelperStatus is one helper's line of GET /api/v1/helpers/status.
type HelperStatus struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Version  string `json:"version,omitempty"`
	Protocol int    `json:"protocol,omitempty"`
	// Reason is the error code when not OK: "unavailable" (not
	// installed or not running), "not_permitted" (not in group hearth),
	// "timeout", "bad_reply" or another proto code.
	Reason string `json:"reason,omitempty"`
}

// Status is GET /api/v1/helpers/status.
type Status struct {
	Helpers []HelperStatus `json:"helpers"`
}

// Handlers serves the Helpers panel's two routes in hearthd.
type Handlers struct {
	Netd, Fixd *Client
	// AuditPath is the helpers' audit log; default proto.AuditLog.
	AuditPath string
}

// NewHandlers uses the standard sockets and audit log.
func NewHandlers() *Handlers {
	return &Handlers{Netd: New(proto.Netd), Fixd: New(proto.Fixd), AuditPath: proto.AuditLog}
}

// Mux is the part of hearthd's API mux the handlers need.
type Mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}

// Register adds GET /api/v1/helpers/status and GET /api/v1/helpers/audit.
// Both only read; the API's auth and Host checks apply as to every route.
func (h *Handlers) Register(mux Mux) {
	mux.HandleFunc("GET /api/v1/helpers/status", h.HandleStatus)
	mux.HandleFunc("GET /api/v1/helpers/audit", h.HandleAudit)
}

// HandleStatus pings both helpers at once. Each Ping is itself audited by
// its helper, which is how the panel's own visits appear in the log.
func (h *Handlers) HandleStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	out := Status{Helpers: make([]HelperStatus, 2)}
	var wg sync.WaitGroup
	for i, c := range []*Client{h.Netd, h.Fixd} {
		wg.Go(func() { out.Helpers[i] = ping(ctx, c) })
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, out)
}

func ping(ctx context.Context, c *Client) HelperStatus {
	st := HelperStatus{Name: c.Helper}
	var res proto.PingResult
	err := c.Call(ctx, "Ping", nil, &res)
	if err == nil && res.Helper != c.Helper {
		err = proto.Errorf(proto.CodeBadReply, "another helper answered")
	}
	if err != nil {
		var pe *proto.Error
		st.Reason = proto.CodeInternal
		if errors.As(err, &pe) {
			st.Reason = pe.Code
		}
		return st
	}
	st.OK, st.Version, st.Protocol = true, res.Version, res.Protocol
	return st
}

// AuditPage is GET /api/v1/helpers/audit.
type AuditPage struct {
	// Entries are the newest first.
	Entries []audit.Entry `json:"entries"`
	// Reason is set when the log cannot be read: "unavailable" (no log
	// yet: the helpers are not installed) or "not_permitted" (not in
	// group hearth).
	Reason string `json:"reason,omitempty"`
}

// MaxAuditLimit bounds ?limit=; the default is 50.
const MaxAuditLimit = 200

// auditTail is how much of the end of the log is read: enough for
// MaxAuditLimit lines of the 2 KiB-args bound with room to spare.
const auditTail = 512 << 10

// HandleAudit returns the last ?limit= entries of the helpers' audit log.
// Lines that are not well-formed entries are skipped, never shown raw.
func (h *Handlers) HandleAudit(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxAuditLimit {
			http.Error(w, "limit must be 1 to "+strconv.Itoa(MaxAuditLimit), http.StatusBadRequest)
			return
		}
		limit = n
	}
	path := h.AuditPath
	if path == "" {
		path = proto.AuditLog
	}
	entries, err := ReadAudit(path, limit)
	page := AuditPage{Entries: entries}
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist):
		page.Reason = proto.CodeUnavailable
	case errors.Is(err, os.ErrPermission):
		page.Reason = proto.CodeNotPermitted
	default:
		page.Reason = proto.CodeInternal
	}
	if page.Entries == nil {
		page.Entries = []audit.Entry{}
	}
	writeJSON(w, http.StatusOK, page)
}

// ReadAudit returns up to limit well-formed entries from the end of the
// log at path, newest first.
func ReadAudit(path string, limit int) ([]audit.Entry, error) {
	f, err := os.Open(path) // #nosec G304 -- the fixed audit log path
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	off := max(fi.Size()-auditTail, 0)
	b, err := io.ReadAll(io.NewSectionReader(f, off, fi.Size()-off))
	if err != nil {
		return nil, err
	}
	if off > 0 {
		// The first line is likely cut; start after it.
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	lines := bytes.Split(b, []byte("\n"))
	var out []audit.Entry
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		var e audit.Entry
		if proto.DecodeStrict(line, &e) != nil || (e.Helper != proto.Netd && e.Helper != proto.Fixd) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
