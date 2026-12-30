package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/client"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

type memAudit struct {
	mu sync.Mutex
	e  []audit.Entry
}

func (m *memAudit) Record(e audit.Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.e = append(m.e, e)
	return nil
}

func (m *memAudit) all() []audit.Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]audit.Entry{}, m.e...)
}

func (m *memAudit) last(t *testing.T) audit.Entry {
	t.Helper()
	// The record is written before the reply, so it is there once the
	// client has its answer.
	all := m.all()
	if len(all) == 0 {
		t.Fatal("nothing audited")
	}
	return all[len(all)-1]
}

type harness struct {
	path  string
	audit *memAudit
	done  chan error
	stop  context.CancelFunc
}

func start(t *testing.T, cfg Config) *harness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "h.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{path: path, audit: &memAudit{}, done: make(chan error, 1)}
	if cfg.Helper == "" {
		cfg.Helper = proto.Netd
	}
	if cfg.Routes == nil {
		cfg.Routes = []Route{PingRoute(cfg.Helper, "test")}
	}
	if cfg.Allowed == nil {
		cfg.Allowed = func(Peer) bool { return true }
	}
	cfg.Audit = h.audit
	cfg.Log = slog.New(slog.DiscardHandler)
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.stop = cancel
	go func() { h.done <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-h.done:
			_ = err // ended; its value was checked by the test, if it cared
		case <-time.After(5 * time.Second):
			t.Error("Serve did not return")
		}
	})
	return h
}

func (h *harness) client() *client.Client {
	return &client.Client{Helper: proto.Netd, Path: h.path, Timeout: 5 * time.Second}
}

// raw sends lines and returns the reply lines.
func (h *harness) raw(t *testing.T, payload string, replies int) []proto.Response {
	t.Helper()
	c, err := net.Dial("unix", h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	go func() { _, _ = io.WriteString(c, payload) }()
	r := bufio.NewReader(c)
	var out []proto.Response
	for range replies {
		line, err := r.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read reply: %v (got %d)", err, len(out))
		}
		var resp proto.Response
		if err := json.Unmarshal(line, &resp); err != nil {
			t.Fatal(err)
		}
		out = append(out, resp)
	}
	return out
}

const reqID = "0b1c2d3e-4f50-4a6b-8c7d-8e9fa0b1c2d3"

func TestPingThroughTheClient(t *testing.T) {
	h := start(t, Config{})
	var res proto.PingResult
	if err := h.client().Call(context.Background(), "Ping", nil, &res); err != nil {
		t.Fatal(err)
	}
	if res.Helper != proto.Netd || res.Protocol != proto.Version || res.Version != "test" {
		t.Fatalf("%+v", res)
	}
	e := h.audit.last(t)
	if e.Cmd != "Ping" || !e.OK || e.Helper != proto.Netd || e.PeerPID == 0 {
		t.Fatalf("audit %+v", e)
	}
}

func TestRefusalsAreTypedAndAudited(t *testing.T) {
	h := start(t, Config{})
	for _, tc := range []struct {
		name, line, code, cmd string
	}{
		{"unknown command", `{"v":1,"id":"` + reqID + `","cmd":"RunShell","args":{"c":"id"}}`, proto.CodeUnknownCmd, "RunShell"},
		{"unknown args field", `{"v":1,"id":"` + reqID + `","cmd":"Ping","args":{"x":1}}`, proto.CodeUnknownField, "Ping"},
		{"args not an object", `{"v":1,"id":"` + reqID + `","cmd":"Ping","args":[1]}`, proto.CodeBadArgs, "Ping"},
		{"unknown envelope field", `{"v":1,"id":"` + reqID + `","cmd":"Ping","as_root":true}`, proto.CodeUnknownField, "Ping"},
		{"malformed", `{"v":1,"id":`, proto.CodeMalformed, audit.CmdMalformed},
		{"bad version", `{"v":0,"id":"` + reqID + `","cmd":"Ping"}`, proto.CodeBadVersion, "Ping"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := h.raw(t, tc.line+"\n", 1)[0]
			if resp.OK || resp.Error == nil || resp.Error.Code != tc.code || resp.V != proto.Version {
				t.Fatalf("reply %+v", resp)
			}
			e := h.audit.last(t)
			if e.OK || e.ErrorCode != tc.code || e.Cmd != tc.cmd {
				t.Fatalf("audit %+v", e)
			}
		})
	}
}

func TestConnectionSurvivesARefusal(t *testing.T) {
	h := start(t, Config{})
	got := h.raw(t, `{"v":1,"id":"`+reqID+`","cmd":"Nope"}`+"\n"+`{"v":1,"id":"`+reqID+`","cmd":"Ping"}`+"\n", 2)
	if got[0].OK || !got[1].OK || got[1].ID != reqID {
		t.Fatalf("%+v", got)
	}
}

func TestOversizedLineClosesTheConnection(t *testing.T) {
	h := start(t, Config{})
	c, err := net.Dial("unix", h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	go func() { _, _ = c.Write([]byte(strings.Repeat("x", proto.MaxLine+10) + "\n")) }()
	r := bufio.NewReader(c)
	line, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var resp proto.Response
	if err := json.Unmarshal(line, &resp); err != nil || resp.Error == nil || resp.Error.Code != proto.CodeLineTooLong {
		t.Fatalf("%s %v", line, err)
	}
	if _, err := r.ReadBytes('\n'); !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("connection still open: %v", err)
	}
	if e := h.audit.last(t); e.Cmd != audit.CmdOversized || e.ErrorCode != proto.CodeLineTooLong {
		t.Fatalf("audit %+v", e)
	}
}

func TestALineOfExactlyMaxLineIsRead(t *testing.T) {
	h := start(t, Config{})
	base := `{"v":1,"id":"` + reqID + `","cmd":"Ping","args":{}}`
	// Pad with spaces (valid JSON whitespace) to MaxLine with the newline.
	line := base + strings.Repeat(" ", proto.MaxLine-1-len(base))
	if got := h.raw(t, line+"\n", 1)[0]; !got.OK {
		t.Fatalf("%+v", got)
	}
}

func TestNotPermittedPeerIsRefusedAndAudited(t *testing.T) {
	h := start(t, Config{Allowed: func(p Peer) bool { return false }})
	err := h.client().Call(context.Background(), "Ping", nil, nil)
	if !errors.Is(err, &proto.Error{Code: proto.CodeNotPermitted}) {
		t.Fatalf("got %v", err)
	}
	if e := h.audit.last(t); e.Cmd != audit.CmdConnect || e.ErrorCode != proto.CodeNotPermitted {
		t.Fatalf("audit %+v", e)
	}
}

func TestDispatchTableIsClosed(t *testing.T) {
	a := &memAudit{}
	ping := PingRoute(proto.Netd, "x")
	for name, routes := range map[string][]Route{
		"not in proto.Commands": {{Cmd: "Exec", Handle: ping.Handle}},
		"routed twice":          {ping, ping},
		"no handler":            {{Cmd: "Ping"}},
	} {
		if _, err := New(Config{Helper: proto.Netd, Routes: routes, Audit: a}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := New(Config{Helper: "broker", Audit: a}); err == nil {
		t.Error("unknown helper accepted")
	}
	if _, err := New(Config{Helper: proto.Netd}); err == nil {
		t.Error("no audit accepted")
	}
}

func TestIdleExit(t *testing.T) {
	h := start(t, Config{Helper: proto.Fixd, Idle: 300 * time.Millisecond})
	// A call keeps it alive; the clock starts again when it ends.
	time.Sleep(200 * time.Millisecond)
	if err := h.client().Call(context.Background(), "Ping", nil, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-h.done:
		t.Fatalf("exited %v after a call", err)
	case <-time.After(200 * time.Millisecond):
	}
	select {
	case err := <-h.done:
		if err != nil {
			t.Fatal(err)
		}
		h.done <- nil // for Cleanup
	case <-time.After(3 * time.Second):
		t.Fatal("still serving after the idle period")
	}
}

func TestOpenConnectionHoldsOffIdleExit(t *testing.T) {
	h := start(t, Config{Helper: proto.Fixd, Idle: 200 * time.Millisecond, ReadTimeout: 2 * time.Second})
	c, err := net.Dial("unix", h.path)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-h.done:
		t.Fatalf("exited (%v) with a connection open", err)
	case <-time.After(600 * time.Millisecond):
	}
	_ = c.Close()
	select {
	case err := <-h.done:
		h.done <- err
	case <-time.After(3 * time.Second):
		t.Fatal("did not exit after the connection closed")
	}
}

func TestReadDeadline(t *testing.T) {
	h := start(t, Config{ReadTimeout: 100 * time.Millisecond})
	c, err := net.Dial("unix", h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("silent connection not closed: %v", err)
	}
}

func TestBusy(t *testing.T) {
	h := start(t, Config{MaxConns: 1, ReadTimeout: 2 * time.Second})
	hold, err := net.Dial("unix", h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Close() }()
	time.Sleep(50 * time.Millisecond) // let the server take the slot
	resp := h.raw(t, "", 1)[0]
	if resp.Error == nil || resp.Error.Code != proto.CodeBusy {
		t.Fatalf("%+v", resp)
	}
}

func TestHandlerErrors(t *testing.T) {
	fail := Route{Cmd: "Ping", Handle: func(context.Context, Peer, json.RawMessage) (any, error) {
		return nil, errors.New("secret detail /etc/shadow")
	}}
	h := start(t, Config{Routes: []Route{fail}})
	err := h.client().Call(context.Background(), "Ping", nil, nil)
	var pe *proto.Error
	if !errors.As(err, &pe) || pe.Code != proto.CodeInternal || strings.Contains(pe.Message, "shadow") {
		t.Fatalf("internal error leaked or untyped: %v", err)
	}
}

func TestRedactHook(t *testing.T) {
	r := PingRoute(proto.Netd, "x")
	r.Redact = audit.RedactAll
	h := start(t, Config{Routes: []Route{r}})
	h.raw(t, `{"v":1,"id":"`+reqID+`","cmd":"Ping","args":{}}`+"\n", 1)
	if e := h.audit.last(t); string(e.Args) != `{"_redacted":"all"}` {
		t.Fatalf("args %s", e.Args)
	}
}
