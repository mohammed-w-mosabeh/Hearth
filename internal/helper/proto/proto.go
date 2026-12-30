// Package proto is the protocol of Hearth's Hissa and Tabib root helpers,
// hearth-netd and hearth-fixd (docs/specs/hissa-tabib.md, section 5.3;
// SECURITY S26).
//
// One JSON object per line, UTF-8, at most MaxLine bytes. A request is
// {"v":1,"id":"<uuid>","cmd":"<Name>","args":{...}}; a response is
// {"v":1,"id":"<uuid>","ok":true,"result":{...}} or
// {"v":1,"id":"<uuid>","ok":false,"error":{"code":"<snake_case>","message":"..."}}.
// Unknown commands and unknown fields, in the envelope and in the args,
// are refused. The Go types here are the source of the JSON Schema files
// in schema/, which `go generate` writes and a test keeps in step.
//
// The package does no I/O beyond the codec, so hearthd, the helpers and
// hearth-helperctl share it.
package proto

//go:generate go run ./gen -out schema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Version is the protocol version every envelope carries in "v".
const Version = 1

// MaxLine bounds one line, newline included, in both directions.
const MaxLine = 64 << 10

// Helper names, as the audit log and hearth-helperctl spell them.
const (
	Netd = "netd"
	Fixd = "fixd"
)

// Sockets. /run/hearth is root:hearth 0750 (tmpfiles.d), each socket
// root:hearth 0660.
const (
	NetdSocket = "/run/hearth/netd.sock"
	FixdSocket = "/run/hearth/fixd.sock"
)

// AuditLog is where both helpers append one JSON line per call; root:hearth
// 0640, created by tmpfiles.d and rotated by logrotate.
const AuditLog = "/var/log/hearth/audit.log"

// Group is the group whose members may connect to the helpers.
const Group = "hearth"

// SocketFor returns the socket of helper, or "" for an unknown name.
func SocketFor(helper string) string {
	switch helper {
	case Netd:
		return NetdSocket
	case Fixd:
		return FixdSocket
	}
	return ""
}

// Request is one call.
type Request struct {
	V    int             `json:"v" schema:"const=1"`
	ID   string          `json:"id" schema:"pattern=^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	Cmd  string          `json:"cmd" schema:"pattern=^[A-Z][A-Za-z]{0,63}$"`
	Args json.RawMessage `json:"args,omitempty" schema:"type=object"`
}

// Response answers a Request with the same ID. ID is empty only when the
// request could not be read far enough to know its ID.
type Response struct {
	V      int             `json:"v" schema:"const=1"`
	ID     string          `json:"id" schema:"pattern=^$|^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty" schema:"type=object"`
	Error  *Error          `json:"error,omitempty"`
}

// Event is pushed by hearth-netd on a subscribed connection (Phase 2).
type Event struct {
	V     int             `json:"v" schema:"const=1"`
	Event string          `json:"event" schema:"pattern=^[A-Z][A-Za-z]{0,63}$"`
	Data  json.RawMessage `json:"data" schema:"type=object"`
}

// Error is a refused or failed call. Code is one of the Code* constants.
type Error struct {
	Code    string `json:"code" schema:"pattern=^[a-z][a-z0-9_]{0,63}$"`
	Message string `json:"message" schema:"maxLength=1024"`
}

func (e *Error) Error() string { return "helper: " + e.Message + " (" + e.Code + ")" }

// Is lets errors.Is match on the code.
func (e *Error) Is(target error) bool {
	var t *Error
	return errors.As(target, &t) && t.Code == e.Code
}

// Error codes. Typed, stable, snake_case: the UI and the audit log key on
// them.
const (
	CodeMalformed    = "malformed"     // not one JSON object, or not UTF-8
	CodeLineTooLong  = "line_too_long" // over MaxLine; the helper closes the connection
	CodeBadVersion   = "bad_version"   // "v" is not Version
	CodeBadID        = "bad_id"        // "id" is not a UUID
	CodeUnknownCmd   = "unknown_command"
	CodeUnknownField = "unknown_field" // in the envelope or the args
	CodeBadArgs      = "bad_args"      // args of the wrong shape or out of range
	CodeNotPermitted = "not_permitted" // the caller is not in group hearth
	CodeBusy         = "busy"          // too many connections
	CodeTimeout      = "timeout"       // the call ran out of time
	CodeInternal     = "internal"      // the helper failed; details are in its journal
	CodeUnavailable  = "unavailable"   // client side: the helper is not installed or not running
	CodeBadReply     = "bad_reply"     // client side: the reply broke the schema
)

// Errorf returns an *Error with code.
func Errorf(code, format string, a ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

var (
	uuidRe = lazyre.New(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	cmdRe  = lazyre.New(`^[A-Z][A-Za-z]{0,63}$`)
)

// ValidID reports whether id is a lowercase UUID.
func ValidID(id string) bool { return uuidRe.MatchString(id) }

// ValidCmd reports whether name has the shape of a command name.
func ValidCmd(name string) bool { return cmdRe.MatchString(name) }

// DecodeStrict decodes exactly one JSON value from b into v, refusing
// unknown fields and trailing data. An empty b decodes as {}.
func DecodeStrict(b []byte, v any) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		b = []byte("{}")
	}
	if !utf8.Valid(b) {
		return Errorf(CodeMalformed, "not UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return classify(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Errorf(CodeMalformed, "more than one JSON value")
	}
	return nil
}

// classify turns a decoding error into a typed one. The message names the
// field when the decoder does, never the value.
func classify(err error) *Error {
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syn), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return Errorf(CodeMalformed, "not one JSON object")
	case errors.As(err, &typ):
		return Errorf(CodeBadArgs, "wrong type for %q", typ.Field)
	}
	// encoding/json has no typed error for an unknown field.
	if f, ok := bytes.CutPrefix([]byte(err.Error()), []byte("json: unknown field ")); ok {
		return Errorf(CodeUnknownField, "unknown field %s", truncate(string(f), 80))
	}
	return Errorf(CodeMalformed, "not one JSON object")
}

// ParseRequest decodes and checks one request line (without its newline).
// On error the returned Request carries whatever ID could be read, so the
// reply can name it.
func ParseRequest(line []byte) (Request, *Error) {
	var req Request
	if err := DecodeStrict(line, &req); err != nil {
		var pe *Error
		errors.As(err, &pe)
		// Recover the id for the reply when the envelope is otherwise
		// readable (an unknown field, say).
		var loose struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(line, &loose) == nil && ValidID(loose.ID) {
			req.ID = loose.ID
		} else {
			req.ID = ""
		}
		return req, pe
	}
	// A reply only ever echoes a valid id, whatever else is wrong.
	idOK := ValidID(req.ID)
	if !idOK {
		req.ID = ""
	}
	switch {
	case req.V != Version:
		return req, Errorf(CodeBadVersion, "protocol version %d is not %d", req.V, Version)
	case !idOK:
		return req, Errorf(CodeBadID, "id is not a lowercase UUID")
	case !ValidCmd(req.Cmd):
		return req, Errorf(CodeUnknownCmd, "unknown command")
	}
	return req, nil
}

// EncodeLine marshals v as one line with its newline, refusing anything
// over MaxLine.
func EncodeLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b)+1 > MaxLine {
		return nil, Errorf(CodeLineTooLong, "line over %d bytes", MaxLine)
	}
	return append(b, '\n'), nil
}

// truncate cuts s to at most n bytes on a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Truncate is truncate for other packages (audit, logs).
func Truncate(s string, n int) string { return truncate(s, n) }
