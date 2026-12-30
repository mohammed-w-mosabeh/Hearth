package client

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// fakeHelper answers every request with reply(id).
func fakeHelper(t *testing.T, reply func(id string) string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "h.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				line, err := bufio.NewReader(c).ReadBytes('\n')
				if err != nil {
					return
				}
				var req proto.Request
				_ = json.Unmarshal(line, &req)
				_, _ = fmt.Fprintln(c, reply(req.ID))
			}()
		}
	}()
	return path
}

func TestHandleStatus(t *testing.T) {
	netd := fakeHelper(t, func(id string) string {
		return `{"v":1,"id":"` + id + `","ok":true,"result":{"helper":"netd","version":"1.9.0","protocol":1}}`
	})
	// A fixd that claims to be netd is not trusted as fixd.
	fixd := fakeHelper(t, func(id string) string {
		return `{"v":1,"id":"` + id + `","ok":true,"result":{"helper":"netd","version":"1.9.0","protocol":1}}`
	})
	h := &Handlers{Netd: &Client{Helper: proto.Netd, Path: netd}, Fixd: &Client{Helper: proto.Fixd, Path: fixd}}
	rec := httptest.NewRecorder()
	h.HandleStatus(rec, httptest.NewRequest("GET", "/api/v1/helpers/status", nil))
	var st Status
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Helpers) != 2 || !st.Helpers[0].OK || st.Helpers[0].Version != "1.9.0" || st.Helpers[1].OK || st.Helpers[1].Reason != proto.CodeBadReply {
		t.Fatalf("%+v", st)
	}

	h.Fixd.Path = filepath.Join(t.TempDir(), "missing.sock")
	rec = httptest.NewRecorder()
	h.HandleStatus(rec, httptest.NewRequest("GET", "/api/v1/helpers/status", nil))
	if !strings.Contains(rec.Body.String(), `"name":"fixd","ok":false,"reason":"unavailable"`) {
		t.Fatalf("%s", rec.Body)
	}
}

func TestHandleAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	w := &audit.Writer{Path: path, NoSync: true}
	for i := range 5 {
		if err := w.Record(audit.Entry{Helper: proto.Netd, PeerUID: 1000, PeerPID: int32(100 + i), Cmd: "Ping", OK: true}); err != nil {
			t.Fatal(err)
		}
	}
	// Garbage and a foreign line in the log are skipped, never echoed.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0) // #nosec G304 -- test file
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("<script>alert(1)</script>\n" + `{"ts":"2026-01-01T00:00:00Z","helper":"broker","peer_uid":0,"peer_pid":1,"cmd":"x","ok":true}` + "\n")
	_ = f.Close()

	h := &Handlers{AuditPath: path}
	get := func(q string) (*httptest.ResponseRecorder, AuditPage) {
		rec := httptest.NewRecorder()
		h.HandleAudit(rec, httptest.NewRequest("GET", "/api/v1/helpers/audit"+q, nil))
		var p AuditPage
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		return rec, p
	}
	rec, p := get("?limit=3")
	if rec.Code != http.StatusOK || len(p.Entries) != 3 || p.Entries[0].PeerPID != 104 || p.Entries[2].PeerPID != 102 {
		t.Fatalf("%d %+v", rec.Code, p)
	}
	if strings.Contains(rec.Body.String(), "script") || strings.Contains(rec.Body.String(), "broker") {
		t.Fatalf("foreign line shown: %s", rec.Body)
	}
	if _, p := get(""); len(p.Entries) != 5 {
		t.Fatalf("default limit: %d", len(p.Entries))
	}
	for _, q := range []string{"?limit=0", "?limit=201", "?limit=x"} {
		if rec, _ := get(q); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
	h.AuditPath = filepath.Join(t.TempDir(), "none.log")
	if _, p := get(""); p.Reason != proto.CodeUnavailable || p.Entries == nil {
		t.Fatalf("%+v", p)
	}
}

func TestReadAuditLongLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	w := &audit.Writer{Path: path, NoSync: true}
	big := json.RawMessage(`{"x":"` + strings.Repeat("a", 1900) + `"}`)
	for i := range 400 { // ~800 KiB, more than the tail read
		if err := w.Record(audit.Entry{Helper: proto.Fixd, PeerPID: int32(i), Cmd: "Ping", Args: big, OK: true}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ReadAudit(path, MaxAuditLimit)
	if err != nil || len(got) != MaxAuditLimit || got[0].PeerPID != 399 {
		t.Fatalf("%d entries, err %v", len(got), err)
	}
}
