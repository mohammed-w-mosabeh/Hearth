package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path) // #nosec G304 -- test file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

func TestAppendOnlyOneLinePerRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := os.WriteFile(path, []byte(`{"earlier":"line"}`+"\n"), 0o640); err != nil { // #nosec G306 -- test file
		t.Fatal(err)
	}
	w := &Writer{Path: path}
	for i, e := range []Entry{
		{Helper: "netd", PeerUID: 1000, PeerPID: 42, Cmd: "Ping", OK: true},
		{Helper: "fixd", PeerUID: 1000, PeerPID: 43, Cmd: "Nope", ErrorCode: "unknown_command"},
		{Helper: "netd", PeerUID: 1001, PeerPID: 44, Cmd: "Ping", Args: json.RawMessage(`{"a":"line\nbreak"}`), OK: true},
	} {
		if err := w.Record(e); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}
	got := lines(t, path)
	if len(got) != 4 || got[0] != `{"earlier":"line"}` {
		t.Fatalf("earlier content not kept, or not one line each: %q", got)
	}
	var e Entry
	if err := json.Unmarshal([]byte(got[2]), &e); err != nil {
		t.Fatal(err)
	}
	if e.Helper != "fixd" || e.PeerUID != 1000 || e.PeerPID != 43 || e.Cmd != "Nope" || e.OK || e.ErrorCode != "unknown_command" || e.TS.IsZero() {
		t.Fatalf("fields: %+v", e)
	}
	if !strings.Contains(got[1], `"peer_uid":1000`) || !strings.Contains(got[1], `"peer_pid":42`) {
		t.Fatalf("spec field names: %s", got[1])
	}
}

func TestCreatedMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := (&Writer{Path: path, NoSync: true}).Record(Entry{Helper: "netd", Cmd: "Ping", OK: true}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&^0o640 != 0 {
		t.Fatalf("mode %v is wider than 0640", fi.Mode().Perm())
	}
}

func TestRotatedFileIsReopened(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	w := &Writer{Path: path, NoSync: true}
	if err := w.Record(Entry{Helper: "netd", Cmd: "Ping", OK: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".1"); err != nil { // what logrotate does
		t.Fatal(err)
	}
	if err := w.Record(Entry{Helper: "netd", Cmd: "Ping", OK: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(lines(t, path)); n != 1 {
		t.Fatalf("new file has %d lines", n)
	}
	if n := len(lines(t, path+".1")); n != 1 {
		t.Fatalf("rotated file has %d lines", n)
	}
}

func TestLongArgsAndCmdAreBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	w := &Writer{Path: path, NoSync: true}
	big := json.RawMessage(`{"x":"` + strings.Repeat("a", 3000) + `"}`)
	if err := w.Record(Entry{Helper: "netd", Cmd: strings.Repeat("C", 200), Args: big}); err != nil {
		t.Fatal(err)
	}
	got := lines(t, path)[0]
	if len(got) > 512 || !strings.Contains(got, `"_redacted"`) {
		t.Fatalf("not bounded: %d bytes", len(got))
	}
}

func TestRedactAll(t *testing.T) {
	if got := string(RedactAll(json.RawMessage(`{"password":"hunter2"}`))); strings.Contains(got, "hunter2") {
		t.Fatal(got)
	}
}
