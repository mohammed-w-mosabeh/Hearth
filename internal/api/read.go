package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/mohammed-w-mosabeh/hearth/internal/readonly"
	"github.com/mohammed-w-mosabeh/hearth/internal/unattended"
)

// SetMCP supplies /mcp, which answers 404 until this is called. The handler
// checks its own tokens; Host and Origin were checked before (SECURITY S36).
func (s *Server) SetMCP(h http.Handler) { s.mcp.Store(&h) }

// maxRead bounds an answer that is read inside hearthd.
const maxRead = 32 << 20

// Reader returns a function that reads hearthd's own routes from inside:
// method GET, and only the paths in allowed, which are below /api/v1/ and
// name no pattern. It is the only way of the MCP server into Hearth. What runs
// for it is marked as only reading and as nobody's at the screen, so it can
// change nothing and raise no password dialog.
func (s *Server) Reader(allowed []string) func(ctx context.Context, route string, q url.Values) ([]byte, int, error) {
	allowed = slices.Clone(allowed)
	return func(ctx context.Context, route string, q url.Values) ([]byte, int, error) {
		if !slices.Contains(allowed, route) {
			return nil, 0, errors.New("api: this route is not one to read")
		}
		r, err := http.NewRequestWithContext(unattended.With(readonly.With(ctx)), http.MethodGet, "http://127.0.0.1/api/v1/"+route+"?"+q.Encode(), http.NoBody)
		if err != nil {
			return nil, 0, err
		}
		w := &recorder{header: http.Header{}, status: http.StatusOK}
		s.API.ServeHTTP(w, r)
		if w.over {
			return nil, 0, errors.New("api: the answer is too large")
		}
		return w.body.Bytes(), w.status, ctx.Err()
	}
}

type recorder struct {
	header http.Header
	status int
	wrote  bool
	over   bool
	body   bytes.Buffer
}

func (w *recorder) Header() http.Header { return w.header }

func (w *recorder) WriteHeader(status int) {
	if !w.wrote {
		w.status, w.wrote = status, true
	}
}

func (w *recorder) Write(b []byte) (int, error) {
	w.wrote = true
	if w.over = w.over || w.body.Len()+len(b) > maxRead; w.over {
		return 0, errors.New("too large")
	}
	return w.body.Write(b)
}
