package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mohammed-w-mosabeh/hearth/internal/mcp"
)

type mcpRig struct {
	env  func(string) string
	dir  string // hearthd's config folder
	base string
	slow chan struct{} // closed: a slow read was given up
}

func newMCPRig(t *testing.T) *mcpRig {
	t.Helper()
	r := &mcpRig{slow: make(chan struct{})}
	cfg := t.TempDir()
	r.dir = filepath.Join(cfg, "hearth")
	r.env = func(k string) string { return map[string]string{"XDG_CONFIG_HOME": cfg}[k] }
	var n int64
	mux := http.NewServeMux()
	port := 0
	s, err := mcp.New(mcp.Config{
		Dir: filepath.Join(r.dir, "mcp"), Sent: t.TempDir(), Log: slog.New(slog.DiscardHandler), Now: time.Now, Port: func() int { return port },
		Get: func(ctx context.Context, route string, _ url.Values) ([]byte, int, error) {
			if route == "docker" {
				<-ctx.Done()
				close(r.slow)
				return nil, 0, ctx.Err()
			}
			return []byte(`{"mounts":[{"path":"/","size":1000,"free":10}]}`), 200, nil
		},
		Audit: func(context.Context, string, string, string) error { return nil },
		Add:   func(_ context.Context, c *mcp.Call) error { n++; c.ID = n; return nil },
		Calls: func(context.Context, int64, int) ([]mcp.Call, error) { return nil, nil },
		Names: func() ([]string, []string) { return nil, nil }, Command: "/bin/true",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.Register(mux)
	mux.Handle("/mcp", s)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	r.base = srv.URL
	u, _ := url.Parse(srv.URL)
	port, _ = strconv.Atoi(u.Port())
	if err := os.WriteFile(filepath.Join(r.dir, "config.json"), fmt.Appendf(nil, `{"port":%d}`, port), 0o600); err != nil {
		if err = os.MkdirAll(r.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(r.dir, "config.json"), fmt.Appendf(nil, `{"port":%d}`, port), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *mcpRig) ask(t *testing.T, method, path, body string) {
	t.Helper()
	req, _ := http.NewRequest(method, r.base+path, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if b, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
}

func (r *mcpRig) add(t *testing.T, id string) {
	t.Helper()
	r.ask(t, "POST", "/api/v1/mcp/clients", `{"id":"`+id+`","name":"A","kind":"other","groups":["system","containers"],"days":3}`)
}

func (r *mcpRig) dial(t *testing.T, id, version string) (*sdk.ClientSession, error) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- runMCP(context.Background(), id, r.env, inR, outW); _ = outW.Close() }()
	c := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	s, err := c.Connect(context.Background(), &sdk.IOTransport{Reader: outR, Writer: inW}, &sdk.ClientSessionOptions{ProtocolVersion: version})
	t.Cleanup(func() {
		if s != nil {
			_ = s.Close()
		}
		_ = inW.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the bridge does not end with its input")
		}
	})
	return s, err
}

// TestBridge: the official client over stdin and stdout, each version.
func TestBridge(t *testing.T) {
	r := newMCPRig(t)
	if _, err := r.dial(t, "", ""); err == nil || !strings.Contains(err.Error(), "no AI client is set up") {
		t.Errorf("nothing set up: %v", err)
	}
	r.add(t, "one")
	if _, err := r.dial(t, "one", ""); err == nil || !strings.Contains(err.Error(), "is off or paused") {
		t.Errorf("off: %v", err)
	}
	r.ask(t, "PUT", "/api/v1/mcp", `{"on":true,"paused":false}`)
	for _, v := range sdk.SupportedProtocolVersions() {
		s, err := r.dial(t, "", v)
		if err != nil {
			t.Errorf("%s: %v", v, err)
			continue
		}
		l, err := s.ListTools(context.Background(), nil)
		if err != nil || len(l.Tools) < 5 {
			t.Errorf("%s: %v", v, err)
			continue
		}
		res, err := s.CallTool(context.Background(), &sdk.CallToolParams{Name: "disks"})
		if err != nil || res.IsError || res.StructuredContent == nil {
			t.Errorf("%s: call: %v", v, err)
		}
		if _, err := s.GetPrompt(context.Background(), &sdk.GetPromptParams{Name: "why-slow"}); err != nil {
			t.Errorf("%s: prompt: %v", v, err)
		}
	}
	// A call that is given up stops in hearthd too, and does not hold up others.
	s, err := r.dial(t, "one", "2025-06-18")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		_, _ = s.CallTool(ctx, &sdk.CallToolParams{Name: "containers"})
		close(ended)
	}()
	time.Sleep(200 * time.Millisecond)
	if _, err := s.CallTool(context.Background(), &sdk.CallToolParams{Name: "disks"}); err != nil {
		t.Errorf("beside a slow one: %v", err)
	}
	stop()
	<-ended
	select {
	case <-r.slow:
	case <-time.After(5 * time.Second):
		t.Error("hearthd still works on a call that was given up")
	}
	r.add(t, "two")
	if _, err := r.dial(t, "", ""); err == nil || !strings.Contains(err.Error(), "--client") {
		t.Errorf("two and none named: %v", err)
	}
	r.ask(t, "DELETE", "/api/v1/mcp/clients/two", "")
	if _, err := r.dial(t, "two", ""); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Errorf("revoked: %v", err)
	}
}

func TestBridgeLines(t *testing.T) {
	r := newMCPRig(t)
	r.add(t, "one")
	r.ask(t, "PUT", "/api/v1/mcp", `{"on":true,"paused":false}`)
	var out bytes.Buffer
	in := "\nnot json\n[1]\n" + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + `{"jsonrpc":"2.0","id":"x","method":"no/such"}` + "\n"
	if err := runMCP(context.Background(), "", r.env, strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	l := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(l) != 3 || !strings.Contains(l[0], "-32700") || !strings.Contains(l[1], "-32700") || !strings.Contains(l[2], `"id":"x"`) {
		t.Errorf("%q", l)
	}
	for _, x := range l {
		if !json.Valid([]byte(x)) {
			t.Errorf("not JSON: %s", x)
		}
	}
	if err := runMCP(context.Background(), "", r.env, strings.NewReader(strings.Repeat("a", maxLine+1)), io.Discard); err == nil {
		t.Error("a line without end was taken")
	}
	if got := string(lastEvent([]byte("event: message\r\ndata: {\"a\":1}\r\n\r\ndata: {\ndata: \"b\":2}\n\n"))); strings.TrimSpace(got) != "{\n\"b\":2}" {
		t.Errorf("stream: %q", got)
	}
	if headerValue("journal") != "journal" || headerValue("é") != "=?base64?w6k=?=" || headerValue(" a") == " a" {
		t.Error("header values")
	}
	for _, bad := range [][]string{{"mcp", "--client"}, {"mcp", "--client", "../x"}, {"status", "--client", "a"}, {"mcp", "x"}} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}
