// Package client calls the Hissa and Tabib helpers (hearth-netd and
// hearth-fixd) from hearthd and hearth-helperctl (docs/specs/hissa-tabib.md,
// section 5.3; SECURITY S26).
//
// One connection per call, so a helper that restarted (or hearth-fixd,
// started again by its socket) is simply dialled again. Every reply is
// checked against the committed JSON Schema files, the envelope and the
// command's result, before it is decoded strictly into the caller's type.
package client

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Client calls one helper.
type Client struct {
	// Helper is proto.Netd or proto.Fixd.
	Helper string
	// Path is the helper's socket; default proto.SocketFor(Helper).
	Path string
	// Timeout bounds one call, dial included; default 5 s. hearth-fixd
	// may need a moment to start on its first call.
	Timeout time.Duration
}

// New returns a client for helper on its standard socket.
func New(helper string) *Client {
	return &Client{Helper: helper, Path: proto.SocketFor(helper), Timeout: 5 * time.Second}
}

// NewID returns a random lowercase UUID (version 4).
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand, Go 1.24+)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Call sends cmd with args (nil for none) and decodes the validated result
// into result (nil to discard it). A refusal or failure is a *proto.Error;
// a helper that is not there is CodeUnavailable, a socket the user may not
// open is CodeNotPermitted.
func (c *Client) Call(ctx context.Context, cmd string, args any, result any) error {
	raw, err := c.Raw(ctx, cmd, args)
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}
	return proto.DecodeStrict(raw, result)
}

// Raw is Call without the final decoding: the result as validated JSON.
func (c *Client) Raw(ctx context.Context, cmd string, args any) (json.RawMessage, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var argsRaw json.RawMessage
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return nil, err
		}
		argsRaw = b
	}
	req := proto.Request{V: proto.Version, ID: NewID(), Cmd: cmd, Args: argsRaw}
	line, err := proto.EncodeLine(req)
	if err != nil {
		return nil, err
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Path)
	if err != nil {
		return nil, dialError(c.Helper, err)
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	reply, err := exchange(ctx, conn, bufio.NewReaderSize(conn, proto.MaxLine), line)
	if err != nil {
		return nil, err
	}
	return CheckReply(cmd, req.ID, reply)
}

// exchange writes one request line and reads the reply line through r. A
// helper that refuses the caller (not_permitted, busy) answers and closes
// without reading the request, so the write can fail with that answer
// already waiting: a failed write still reads it, and is only reported
// when there is none.
func exchange(ctx context.Context, conn net.Conn, r *bufio.Reader, line []byte) ([]byte, error) {
	_, werr := conn.Write(line)
	reply, err := r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return nil, proto.Errorf(proto.CodeBadReply, "reply over %d bytes", proto.MaxLine)
	}
	if err != nil && (!errors.Is(err, io.EOF) || len(reply) == 0) {
		if werr != nil {
			err = werr
		}
		return nil, ioError(ctx, err)
	}
	return reply, nil
}

// CheckReply validates one reply line against the envelope schema and,
// when it succeeded, against cmd's result schema. A refused call (a reply
// with ok false and the request's id, or no id when the helper could not
// read the request) comes back as its *proto.Error.
func CheckReply(cmd, id string, line []byte) (json.RawMessage, error) {
	schemas, err := proto.Schemas()
	if err != nil {
		return nil, fmt.Errorf("helper schemas: %w", err)
	}
	env := schemas[proto.EnvelopeSchema]
	if err := env.ValidateDef("response", line); err != nil {
		return nil, proto.Errorf(proto.CodeBadReply, "reply breaks the envelope schema: %s", proto.Truncate(err.Error(), 200))
	}
	var resp proto.Response
	if err := proto.DecodeStrict(line, &resp); err != nil {
		return nil, proto.Errorf(proto.CodeBadReply, "reply is not a response")
	}
	if !resp.OK {
		if resp.Error == nil {
			return nil, proto.Errorf(proto.CodeBadReply, "refusal without an error")
		}
		if resp.ID != id && resp.ID != "" {
			return nil, proto.Errorf(proto.CodeBadReply, "reply to another request")
		}
		return nil, resp.Error
	}
	if resp.ID != id {
		return nil, proto.Errorf(proto.CodeBadReply, "reply to another request")
	}
	if resp.Error != nil {
		return nil, proto.Errorf(proto.CodeBadReply, "success with an error")
	}
	doc, ok := schemas[cmd+".json"]
	if !ok {
		return nil, proto.Errorf(proto.CodeBadReply, "no schema for %s", cmd)
	}
	result := resp.Result
	if len(result) == 0 {
		result = json.RawMessage("{}")
	}
	if err := doc.ValidateDef("result", result); err != nil {
		return nil, proto.Errorf(proto.CodeBadReply, "%s result breaks its schema: %s", cmd, proto.Truncate(err.Error(), 200))
	}
	return result, nil
}

func dialError(helper string, err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENOENT):
		return proto.Errorf(proto.CodeUnavailable, "hearth-%s is not running", helper)
	case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return proto.Errorf(proto.CodeNotPermitted, "not allowed to reach hearth-%s: join group %s", helper, proto.Group)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return proto.Errorf(proto.CodeTimeout, "hearth-%s did not answer in time", helper)
	}
	return proto.Errorf(proto.CodeUnavailable, "hearth-%s: %s", helper, proto.Truncate(err.Error(), 200))
}

func ioError(ctx context.Context, err error) error {
	if ctx.Err() != nil || errors.Is(err, os.ErrDeadlineExceeded) {
		return proto.Errorf(proto.CodeTimeout, "the helper did not answer in time")
	}
	return proto.Errorf(proto.CodeUnavailable, "the helper closed the connection")
}
