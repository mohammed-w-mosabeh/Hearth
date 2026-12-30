package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Subscribe sends Subscribe and calls fn with each event until ctx ends,
// the helper closes the connection, or an event breaks its schema (the
// connection is then dropped: a helper that breaks the contract is not
// trusted for the rest of the stream). Every event is checked against
// the envelope and its own committed schema before fn sees it. The
// return value is never nil: ctx's error, or why the stream ended.
func (c *Client) Subscribe(ctx context.Context, fn func(name string, data json.RawMessage)) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	req := proto.Request{V: proto.Version, ID: NewID(), Cmd: "Subscribe"}
	line, err := proto.EncodeLine(req)
	if err != nil {
		return err
	}
	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(dctx, "unix", c.Path)
	if err != nil {
		return dialError(c.Helper, err)
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	_ = conn.SetDeadline(time.Now().Add(timeout))
	r := bufio.NewReaderSize(conn, proto.MaxLine)
	reply, err := exchange(ctx, conn, r, line)
	if err != nil {
		return err
	}
	if _, err := CheckReply("Subscribe", req.ID, reply); err != nil {
		return err
	}
	// Events may be minutes apart while unmetered: no read deadline,
	// ctx alone ends the wait.
	_ = conn.SetDeadline(time.Time{})
	for {
		line, err := r.ReadSlice('\n')
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				return proto.Errorf(proto.CodeBadReply, "event over %d bytes", proto.MaxLine)
			}
			if errors.Is(err, io.EOF) {
				return proto.Errorf(proto.CodeUnavailable, "hearth-%s ended the subscription", c.Helper)
			}
			return ioError(ctx, err)
		}
		name, data, err := CheckEvent(c.Helper, line)
		if err != nil {
			return err
		}
		fn(name, data)
	}
}

// CheckEvent validates one event line: the envelope, that helper may send
// it, and its data against the event's committed schema.
func CheckEvent(helper string, line []byte) (string, json.RawMessage, error) {
	schemas, err := proto.Schemas()
	if err != nil {
		return "", nil, err
	}
	if err := schemas[proto.EnvelopeSchema].ValidateDef("event", line); err != nil {
		return "", nil, proto.Errorf(proto.CodeBadReply, "event breaks the envelope schema: %s", proto.Truncate(err.Error(), 200))
	}
	var ev proto.Event
	if err := proto.DecodeStrict(line, &ev); err != nil {
		return "", nil, proto.Errorf(proto.CodeBadReply, "not an event")
	}
	if _, ok := proto.LookupEvent(helper, ev.Event); !ok {
		return "", nil, proto.Errorf(proto.CodeBadReply, "hearth-%s may not send %s", helper, ev.Event)
	}
	doc, ok := schemas[proto.EventSchemaFile(ev.Event)]
	if !ok {
		return "", nil, proto.Errorf(proto.CodeBadReply, "no schema for event %s", ev.Event)
	}
	if err := doc.ValidateDef("data", ev.Data); err != nil {
		return "", nil, proto.Errorf(proto.CodeBadReply, "%s breaks its schema: %s", ev.Event, proto.Truncate(err.Error(), 200))
	}
	return ev.Event, ev.Data, nil
}
