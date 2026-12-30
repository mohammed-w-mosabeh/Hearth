package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Bounds of the bridge.
const (
	maxLine     = 1 << 20 // from the AI client; hearthd takes less
	maxReply    = 4 << 20
	mcpAtOnce   = 8
	mcpTimeout  = 60 * time.Second
	latestProto = "2025-06-18" // said when a client named none
)

var clientIDRe = lazyre.New(`^[a-z0-9][a-z0-9-]{0,31}$`)

// bridge is `hearth mcp`: an AI client starts it and speaks the Model Context
// Protocol with it over stdin and stdout, one JSON message in each line. It
// passes each on to hearthd on 127.0.0.1 with the client's token, which it
// reads from hearthd's own 0600 file, so the token is in no other program's
// settings and in no argument. It understands no message; it only sets the
// headers that the protocol wants beside it.
type bridge struct {
	dir  string // hearthd's config folder
	id   string // of the client; "" when there is only one
	http *http.Client

	out   sync.Mutex
	w     io.Writer
	mu    sync.Mutex
	proto string // what initialize agreed on
	calls map[string]context.CancelFunc
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type params struct {
	Name      string          `json:"name"`
	URI       string          `json:"uri"`
	RequestID json.RawMessage `json:"requestId"`
	Version   string          `json:"protocolVersion"`
	Meta      struct {
		Version string `json:"io.modelcontextprotocol/protocolVersion"`
	} `json:"_meta"`
}

func runMCP(ctx context.Context, id string, getenv func(string) string, in io.Reader, w io.Writer) error {
	dir, err := configDir(getenv)
	if err != nil {
		return err
	}
	b := &bridge{dir: dir, id: id, w: w, calls: map[string]context.CancelFunc{}, http: &http.Client{
		Timeout: mcpTimeout, Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	return b.run(ctx, in)
}

func (b *bridge) run(ctx context.Context, in io.Reader) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	lines, ended := make(chan []byte), make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 0, 64<<10), maxLine)
		for sc.Scan() {
			select {
			case lines <- bytes.Clone(sc.Bytes()):
			case <-ctx.Done():
				return
			}
		}
		ended <- sc.Err()
	}()
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, mcpAtOnce)
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-ended:
			if errors.Is(err, bufio.ErrTooLong) {
				return errors.New("a message was too long")
			}
			return err
		case l := <-lines:
			if len(bytes.TrimSpace(l)) == 0 {
				continue
			}
			var m message
			if err := json.Unmarshal(l, &m); err != nil {
				b.fail(json.RawMessage("null"), -32700, "this is not one JSON message") // batches ended with version 2025-03-26
				continue
			}
			var p params
			_ = json.Unmarshal(m.Params, &p) // what does not fit is hearthd's to refuse
			if m.Method == "notifications/cancelled" {
				b.cancel(string(p.RequestID))
				continue
			}
			if m.Method == "initialize" || len(m.ID) == 0 { // what comes after counts on it
				b.pass(ctx, l, m, p)
				continue
			}
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return nil
			}
			call, done := context.WithCancel(ctx)
			key := string(m.ID)
			b.mu.Lock()
			b.calls[key] = done
			b.mu.Unlock()
			wg.Go(func() {
				defer func() { <-slots }()
				b.pass(call, l, m, p)
				b.mu.Lock()
				delete(b.calls, key)
				b.mu.Unlock()
				done()
			})
		}
	}
}

func (b *bridge) cancel(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if stop := b.calls[id]; stop != nil {
		stop()
	}
}

// pass sends one message on and writes what comes back.
func (b *bridge) pass(ctx context.Context, line []byte, m message, p params) {
	asks := len(m.ID) > 0 && string(m.ID) != "null"
	answer, err := b.post(ctx, line, m, p)
	if ctx.Err() != nil {
		return // nobody waits for it
	}
	if err != nil {
		if asks {
			b.fail(m.ID, -32000, err.Error())
		}
		return
	}
	if !asks || len(answer) == 0 {
		return
	}
	var one bytes.Buffer
	if err := json.Compact(&one, answer); err != nil {
		b.fail(m.ID, -32000, "hearthd's answer could not be read")
		return
	}
	if m.Method == "initialize" {
		var r struct {
			Result struct {
				Version string `json:"protocolVersion"`
			} `json:"result"`
		}
		if json.Unmarshal(answer, &r) == nil && headerOK(r.Result.Version) {
			b.mu.Lock()
			b.proto = r.Result.Version
			b.mu.Unlock()
		}
	}
	b.write(one.Bytes())
}

func (b *bridge) write(line []byte) {
	b.out.Lock()
	defer b.out.Unlock()
	_, _ = b.w.Write(append(line, '\n'))
}

func (b *bridge) fail(id json.RawMessage, code int, text string) {
	l, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": "Hearth: " + clean(text)}})
	if err == nil {
		b.write(l)
	}
}

func headerOK(s string) bool {
	return s != "" && len(s) <= 512 && strings.TrimSpace(s) == s && strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e }) < 0
}

// headerValue is a name as a header can carry it.
func headerValue(s string) string {
	if headerOK(s) && !strings.HasPrefix(s, "=?") {
		return s
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(s)) + "?="
}

func (b *bridge) post(ctx context.Context, line []byte, m message, p params) ([]byte, error) {
	token, err := b.token()
	if err != nil {
		return nil, err
	}
	port, err := readPort(filepath.Join(b.dir, "config.json")) // each time: it can change while a client runs
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port)+"/mcp", bytes.NewReader(line))
	if err != nil {
		return nil, errors.New("cannot reach hearthd")
	}
	h := req.Header
	h.Set("Authorization", "Bearer "+token)
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json, text/event-stream")
	b.mu.Lock()
	proto := b.proto
	b.mu.Unlock()
	if headerOK(p.Meta.Version) {
		proto = p.Meta.Version
	}
	if proto == "" {
		proto = latestProto
	}
	if m.Method != "initialize" {
		h.Set("Mcp-Protocol-Version", proto)
	}
	if p.Meta.Version != "" { // from version 2026-07-28 on
		h.Set("Mcp-Method", headerValue(m.Method))
		switch m.Method {
		case "tools/call", "prompts/get":
			h.Set("Mcp-Name", headerValue(p.Name))
		case "resources/read":
			h.Set("Mcp-Name", headerValue(p.URI))
		}
	}
	resp, err := b.http.Do(req)
	if errors.Is(err, syscall.ECONNREFUSED) {
		return nil, errors.New("hearthd is not running: systemctl --user start hearthd")
	}
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return nil, errors.New("hearthd did not answer in time")
	}
	if err != nil {
		return nil, errors.New("cannot reach hearthd")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil || len(body) > maxReply {
		return nil, errors.New("hearthd's answer was cut off or too large")
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		body = lastEvent(body)
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return body, nil
	case http.StatusAccepted, http.StatusNoContent:
		return nil, nil
	case http.StatusNotFound:
		return nil, errors.New("the server for AI clients is off or paused; switch it on in Hearth, on the page AI clients")
	case http.StatusUnauthorized:
		return nil, errors.New("this client's access has run out or was revoked; look at Hearth's page AI clients")
	case http.StatusTooManyRequests:
		return nil, errors.New("too many calls at once; wait a few seconds")
	case http.StatusRequestEntityTooLarge:
		return nil, errors.New("the message is too large")
	}
	// The protocol's own errors come with a message to pass on.
	var e struct {
		ID    json.RawMessage `json:"id"`
		Error *struct{}       `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != nil && bytes.Equal(e.ID, m.ID) {
		return body, nil
	}
	return nil, fmt.Errorf("hearthd answered %d: %s", resp.StatusCode, strings.TrimSpace(string(body[:min(len(body), 200)])))
}

// lastEvent returns the data of the last event of a stream: the answer.
func lastEvent(body []byte) []byte {
	var data, last []byte
	for l := range bytes.Lines(append(body, '\n', '\n')) {
		l = bytes.TrimRight(l, "\r\n")
		if d, ok := bytes.CutPrefix(l, []byte("data:")); ok {
			data = append(append(data, bytes.TrimPrefix(d, []byte(" "))...), '\n')
		} else if len(l) == 0 && len(data) > 0 {
			last, data = data, nil
		}
	}
	return last
}

// token reads the client's token, each time: it can be renewed or revoked.
func (b *bridge) token() (string, error) {
	dir := filepath.Join(b.dir, "mcp")
	id := b.id
	if id == "" {
		l, err := filepath.Glob(filepath.Join(dir, "*.token"))
		if err != nil || len(l) == 0 {
			return "", errors.New("no AI client is set up; add one in Hearth, on the page AI clients")
		}
		if len(l) > 1 {
			return "", errors.New("several AI clients are set up; say which one with --client, as in the lines on Hearth's page AI clients")
		}
		id = strings.TrimSuffix(filepath.Base(l[0]), ".token")
	}
	path := filepath.Join(dir, id+".token")
	if _, err := os.Lstat(path); err != nil {
		return "", fmt.Errorf("there is no AI client %q; it may have been revoked. Look at Hearth's page AI clients", id)
	}
	return readToken(path)
}
