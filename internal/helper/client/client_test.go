package client

import (
	"bufio"
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

const id = "0b1c2d3e-4f50-4a6b-8c7d-8e9fa0b1c2d3"

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		v := NewID()
		if !proto.ValidID(v) || seen[v] || v[14] != '4' {
			t.Fatalf("bad id %q", v)
		}
		seen[v] = true
	}
}

func TestCheckReply(t *testing.T) {
	good := `{"v":1,"id":"` + id + `","ok":true,"result":{"helper":"netd","version":"1.9.0","protocol":1}}`
	if _, err := CheckReply("Ping", id, []byte(good)); err != nil {
		t.Fatalf("good: %v", err)
	}
	refused := `{"v":1,"id":"` + id + `","ok":false,"error":{"code":"unknown_command","message":"unknown command"}}`
	if _, err := CheckReply("Ping", id, []byte(refused)); !errors.Is(err, &proto.Error{Code: proto.CodeUnknownCmd}) {
		t.Fatalf("refusal: %v", err)
	}
	for name, bad := range map[string]string{
		"other id":         strings.Replace(good, id, "1b1c2d3e-4f50-4a6b-8c7d-8e9fa0b1c2d3", 1),
		"extra field":      strings.Replace(good, `"ok":true`, `"ok":true,"exec":"sh"`, 1),
		"result extra":     strings.Replace(good, `"protocol":1`, `"protocol":1,"root":true`, 1),
		"result missing":   `{"v":1,"id":"` + id + `","ok":true,"result":{"helper":"netd"}}`,
		"result wrong":     strings.Replace(good, `"netd"`, `"broker"`, 1),
		"no envelope v":    strings.Replace(good, `"v":1,`, ``, 1),
		"refusal no error": `{"v":1,"id":"` + id + `","ok":false}`,
		"ok with error":    `{"v":1,"id":"` + id + `","ok":true,"error":{"code":"x","message":""},"result":{"helper":"netd","version":"1","protocol":1}}`,
		"not JSON":         `<html>`,
		"unknown command":  good,
	} {
		cmd := "Ping"
		if name == "unknown command" {
			cmd = "NoSuchCommand"
		}
		if _, err := CheckReply(cmd, id, []byte(bad)); !errors.Is(err, &proto.Error{Code: proto.CodeBadReply}) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestUnavailable(t *testing.T) {
	c := &Client{Helper: proto.Fixd, Path: filepath.Join(t.TempDir(), "none.sock")}
	if err := c.Call(context.Background(), "Ping", nil, nil); !errors.Is(err, &proto.Error{Code: proto.CodeUnavailable}) {
		t.Fatalf("got %v", err)
	}
}

// A helper that never answers costs the caller its timeout, no more.
func TestTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "slow.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_, _ = bufio.NewReader(c).ReadBytes('\n')
			time.Sleep(2 * time.Second)
			_ = c.Close()
		}
	}()
	c := &Client{Helper: proto.Netd, Path: path, Timeout: 200 * time.Millisecond}
	start := time.Now()
	err = c.Call(context.Background(), "Ping", nil, nil)
	if !errors.Is(err, &proto.Error{Code: proto.CodeTimeout}) || time.Since(start) > time.Second {
		t.Fatalf("got %v after %s", err, time.Since(start))
	}
}

// A helper that refuses the caller answers and closes without reading the
// request. The caller must see why, even when its write comes too late.
func TestRefusalSentBeforeTheRequestIsRead(t *testing.T) {
	for name, tc := range map[string]struct {
		send string
		code string
	}{
		"refused": {`{"v":1,"id":"","ok":false,"error":{"code":"not_permitted","message":"no"}}` + "\n", proto.CodeNotPermitted},
		"silent":  {"", proto.CodeUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			conn, err := net.Dial("unix", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			peer, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := peer.Write([]byte(tc.send)); err != nil {
				t.Fatal(err)
			}
			_ = peer.Close() // before the request is written

			reply, err := exchange(context.Background(), conn, bufio.NewReader(conn), []byte("{}\n"))
			if err == nil {
				_, err = CheckReply("Ping", id, reply)
			}
			if !errors.Is(err, &proto.Error{Code: tc.code}) {
				t.Fatalf("got %v, want %s", err, tc.code)
			}
		})
	}
}
