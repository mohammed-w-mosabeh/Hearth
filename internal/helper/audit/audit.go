// Package audit appends the helpers' audit records to
// /var/log/hearth/audit.log (docs/specs/hissa-tabib.md, section 5.3;
// SECURITY S26): one JSON line per call, refused ones too, written with
// O_APPEND and fsynced before the helper answers.
//
// The file is opened for each record, never kept open, so logrotate can
// move it at any time; tmpfiles.d and logrotate create it as root:hearth
// 0640, which hearthd reads through the group. The helpers never create it
// with other modes: a missing file is created 0640 owned by the helper's
// user and group.
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Entry is one audit line. Args is the call's args after redaction, or
// absent when the line could not be read as a request.
type Entry struct {
	TS        time.Time       `json:"ts"`
	Helper    string          `json:"helper" schema:"enum=netd|fixd"`
	PeerUID   uint32          `json:"peer_uid"`
	PeerPID   int32           `json:"peer_pid"`
	Cmd       string          `json:"cmd" schema:"maxLength=64"`
	Args      json.RawMessage `json:"args,omitempty"`
	OK        bool            `json:"ok"`
	ErrorCode string          `json:"error_code,omitempty" schema:"pattern=^[a-z][a-z0-9_]{0,63}$"`
}

// Pseudo-commands for records that are not a call of a known command.
const (
	CmdConnect   = "(connect)"   // a connection refused before any request
	CmdMalformed = "(malformed)" // a line that is not a request
	CmdOversized = "(oversized)" // a line over 64 KiB
	CmdHold      = "(hold)"      // netd makes background updates wait
	CmdRelease   = "(release)"   // and lets them go again
)

// MaxArgs bounds the args kept in one record; longer args are replaced by
// a note, so one line stays well under the 4 KiB an O_APPEND write keeps
// whole on every file system Debian ships.
const MaxArgs = 2048

// Writer appends entries to Path.
type Writer struct {
	Path string
	// Sync makes each record durable before Record returns (default on;
	// tests turn it off).
	NoSync bool

	mu sync.Mutex
}

// Record appends e. The caller answers only after Record returns.
func (w *Writer) Record(e Entry) error {
	if e.TS.IsZero() {
		e.TS = time.Now()
	}
	e.TS = e.TS.UTC()
	e.Cmd = proto.Truncate(e.Cmd, 64)
	if len(e.Args) > MaxArgs {
		e.Args = json.RawMessage(`{"_redacted":"args over 2048 bytes"}`)
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	w.mu.Lock()
	defer w.mu.Unlock()
	f, err := os.OpenFile(w.Path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o640) // #nosec G302 G304 -- the fixed audit path; 0640 so group hearth reads it
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return fmt.Errorf("audit: %w", err)
	}
	if !w.NoSync {
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return fmt.Errorf("audit: %w", err)
		}
	}
	return f.Close()
}

// Redactor returns the args to record for a call. Commands whose args may
// hold secrets set one; the default keeps the args as sent.
type Redactor func(args json.RawMessage) json.RawMessage

// RedactAll replaces the args with a note naming the command's choice.
func RedactAll(json.RawMessage) json.RawMessage {
	return json.RawMessage(`{"_redacted":"all"}`)
}
