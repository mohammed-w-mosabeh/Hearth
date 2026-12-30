package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/api"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/mcp"
)

// fakeBroker answers every method with an empty object and notes its name.
func fakeBroker(t *testing.T) (socket string, asked func() []string) {
	t.Helper()
	socket = filepath.Join(t.TempDir(), "b.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var mu sync.Mutex
	var names []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				var r broker.Request
				l, err := bufio.NewReader(c).ReadBytes('\n')
				if err != nil || json.Unmarshal(l, &r) != nil {
					return
				}
				mu.Lock()
				names = append(names, r.Method)
				mu.Unlock()
				_ = json.NewEncoder(c).Encode(map[string]any{"id": r.ID, "result": map[string]any{}})
			}()
		}
	}()
	return socket, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(names)
	}
}

// TestMCPOnlyReads runs the real wiring with a broker that notes what it is
// asked, calls every tool over /mcp, and finds nothing changed: no method
// but the reading ones, no line in the audit log but the calls themselves,
// no file but Hearth's records of them (SECURITY S36).
func TestMCPOnlyReads(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+t.TempDir()+"/no-bus")
	p := testPaths(t)
	socket, asked := fakeBroker(t)
	p.Broker = socket
	port := pickPort(context.Background())
	if err := writeConfig(p, Config{Port: port}); err != nil {
		t.Fatal(err)
	}
	got := make(chan *api.Server, 1)
	serverHook = func(s *api.Server) { got <- s }
	t.Cleanup(func() { serverHook = nil })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, p, slog.New(slog.DiscardHandler), func(context.Context, string) error { return nil })
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run: %v", err)
		}
	}()
	srv := <-got
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	for deadline := time.Now().Add(5 * time.Second); checkHealth(context.Background(), port) != nil; {
		if time.Now().After(deadline) {
			t.Fatal("not healthy")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Each route the tools read is a GET route of hearthd.
	for _, r := range mcp.Routes {
		if !slices.Contains(srv.API.Patterns(), "GET /api/v1/"+r) && !strings.HasPrefix(r, "config/") { // config/{view}
			t.Errorf("GET /api/v1/%s is no route", r)
		}
	}

	do := func(method, path, bearer, body string, header map[string]string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequestWithContext(context.Background(), method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		for k, v := range header {
			if k == "Host" {
				req.Host = v
			} else {
				req.Header.Set(k, v)
			}
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	if code, _ := do("POST", "/mcp", "", list, nil); code != 404 {
		t.Errorf("off: %d", code)
	}
	tok, err := os.ReadFile(p.TokenFile())
	if err != nil {
		t.Fatal(err)
	}
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(base + "/auth?t=" + strings.TrimSpace(string(tok)))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	key := strings.TrimPrefix(resp.Header.Get("Location"), "/#k=")
	own := map[string]string{"Origin": base}
	if code, b := do("PUT", "/api/v1/mcp", key, `{"on":true,"paused":false}`, own); code != 200 {
		t.Fatalf("switch on: %d %s", code, b)
	}
	groups, _ := json.Marshal(mcp.Groups)
	if code, b := do("POST", "/api/v1/mcp/clients", key, `{"id":"test","name":"Test","kind":"other","groups":`+string(groups)+`,"days":30}`, own); code != 200 {
		t.Fatalf("add: %d %s", code, b)
	}
	code, b := do("POST", "/api/v1/mcp/clients/test/token", key, ``, own)
	var v struct{ Token string }
	if json.Unmarshal(b, &v) != nil || code != 200 || v.Token == "" {
		t.Fatalf("token: %d %s", code, b)
	}
	if code, b := do("POST", "/api/v1/mcp/clients/test/test", key, ``, own); code != 200 || !bytes.Contains(b, []byte(`"ok":true`)) {
		t.Errorf("test: %d %s", code, b)
	}

	// Who gets in, and where.
	for name, x := range map[string]struct {
		tok, path string
		header    map[string]string
		want      int
	}{
		"its token":             {v.Token, "/mcp", nil, 200},
		"no token":              {"", "/mcp", nil, 401},
		"the session's key":     {key, "/mcp", nil, 401},
		"another page":          {v.Token, "/mcp", map[string]string{"Origin": "https://evil.test"}, 403},
		"a page without origin": {v.Token, "/mcp", map[string]string{"Origin": "null"}, 403},
		"Hearth's own page":     {v.Token, "/mcp", own, 403},
		"another name":          {v.Token, "/mcp", map[string]string{"Host": "evil.test"}, 403},
		"in the address":        {"", "/mcp?token=" + v.Token, nil, 401},
		"its token, elsewhere":  {v.Token, "/api/v1/mcp/clients", own, 401},
	} {
		if code, b := do("POST", x.path, x.tok, list, x.header); code != x.want {
			t.Errorf("%s: %d, want %d: %s", name, code, x.want, b)
		}
	}
	for _, path := range []string{"/api/v1/services", "/metrics", "/api/v1/mcp"} {
		if code, _ := do("GET", path, v.Token, "", nil); code != 401 {
			t.Errorf("GET %s with an AI client's token: %d", path, code)
		}
	}

	audit := func() []string {
		code, b := do("GET", "/api/v1/changes?source=hearth&limit=200", key, "", nil)
		var a struct {
			Events []struct{ Action, Subject string } `json:"events"`
		}
		if json.Unmarshal(b, &a) != nil || code != 200 || len(a.Events) == 0 {
			t.Fatalf("audit: %d %.300s", code, b)
		}
		var out []string
		for _, e := range a.Events { // calls are not among them: they change nothing
			out = append(out, e.Action+" "+e.Subject)
		}
		return out
	}
	files := func() map[string]time.Time {
		out := map[string]time.Time{}
		for _, d := range []string{p.ConfigDir, p.DataDir} {
			_ = filepath.WalkDir(d, func(path string, e fs.DirEntry, err error) error {
				if err != nil || e.IsDir() || strings.Contains(path, "hearth.db") || strings.Contains(path, mcpSentDir) || strings.HasSuffix(path, "mcp/clients.json") {
					return nil
				}
				if fi, err := e.Info(); err == nil {
					out[path] = fi.ModTime()
				}
				return nil
			})
		}
		return out
	}
	_, body := do("POST", "/mcp", v.Token, list, nil)
	var l struct {
		Result struct {
			Tools []struct{ Name string }
		}
	}
	if err := json.Unmarshal(body, &l); err != nil || len(l.Result.Tools) < 20 {
		t.Fatalf("%v: %.200s", err, body)
	}
	before, was, first := audit(), files(), len(asked())
	args := map[string]string{"service": `{"unit":"ssh"}`, "container_logs": `{"container":"web"}`, "config_diff": `{"snapshot":"20261224T000000Z-abcdef","entry":"abc"}`}
	var wg sync.WaitGroup
	for _, x := range l.Result.Tools {
		a := args[x.Name]
		if a == "" {
			a = "{}"
		}
		wg.Go(func() {
			code, b := do("POST", "/mcp", v.Token, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+x.Name+`","arguments":`+a+`}}`, nil)
			if code != 200 || !bytes.Contains(b, []byte(`"content"`)) {
				t.Errorf("%s: %d %.300s", x.Name, code, b)
			}
		})
	}
	wg.Wait()
	for _, m := range asked()[first:] {
		if !broker.OnlyReads[m] {
			t.Errorf("the broker was asked for %s", m)
		}
	}
	if len(asked()) == first {
		t.Error("the broker was never asked: this test sees nothing")
	}
	if after := audit(); !slices.Equal(before, after) {
		t.Errorf("done meanwhile: %v", after[:len(after)-len(before)])
	}
	for path, at := range files() {
		if old, ok := was[path]; !ok || !old.Equal(at) {
			t.Errorf("%s was written", path)
		}
	}
	_, b = do("GET", "/api/v1/mcp/calls", key, "", nil)
	if n := bytes.Count(b, []byte(`"tool":`)); n != len(l.Result.Tools) {
		t.Errorf("%d calls listed, %d made", n, len(l.Result.Tools))
	}
	if code, _ := do("PUT", "/api/v1/mcp", key, `{"on":true,"paused":true}`, own); code != 200 {
		t.Error("pause")
	}
	if code, _ := do("POST", "/mcp", v.Token, list, nil); code != 404 {
		t.Errorf("paused: %d", code)
	}
}
