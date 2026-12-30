// Package server is the Unix socket server of the Hissa and Tabib helpers
// (docs/specs/hissa-tabib.md, sections 5.3 and 9; SECURITY S26).
//
// Each connection is checked with SO_PEERCRED: only root and members of
// group hearth are served (the socket's 0660 root:hearth mode refuses the
// rest first; this is the second check). Lines are read with a deadline and
// a 64 KiB bound; each must be a v1 request for a command in the helper's
// dispatch table, which can only hold commands of proto.Commands. Every
// line, refused or not, is audited before it is answered.
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/audit"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Peer is the calling process, as the kernel reports it.
type Peer struct {
	UID uint32
	GID uint32
	PID int32
}

// Handler runs one command whose args were already decoded strictly.
type Handler func(ctx context.Context, p Peer, args json.RawMessage) (any, error)

// Emit sends one event on a subscribed connection; false means the
// connection is gone and the stream should end.
type Emit func(event string, data any) bool

// Streamer runs after a stream command's OK reply and sends events until
// ctx ends (the caller hung up or the helper stops).
type Streamer func(ctx context.Context, p Peer, emit Emit)

// Route is one entry of a helper's dispatch table.
type Route struct {
	Cmd    string
	Handle Handler
	// Redact, if set, returns what the audit keeps of the args.
	Redact audit.Redactor
	// Timeout replaces Config.CallTimeout for this command.
	Timeout time.Duration
	// Stream is required for, and only allowed on, a command that
	// proto.Commands marks Stream.
	Stream Streamer
}

// Typed makes a Route for a command whose args decode strictly into A.
func Typed[A any, R any](cmd string, fn func(ctx context.Context, p Peer, args A) (R, error)) Route {
	return Route{Cmd: cmd, Handle: func(ctx context.Context, p Peer, raw json.RawMessage) (any, error) {
		var a A
		if err := proto.DecodeStrict(raw, &a); err != nil {
			var pe *proto.Error
			if errors.As(err, &pe) && pe.Code == proto.CodeMalformed {
				return nil, proto.Errorf(proto.CodeBadArgs, "args are not one JSON object")
			}
			return nil, err
		}
		return fn(ctx, p, a)
	}}
}

// Auditor records one entry; an error is logged, and the call is still
// answered (the record of a refusal must not depend on the disk).
type Auditor interface {
	Record(e audit.Entry) error
}

// Config configures a Server.
type Config struct {
	// Helper is proto.Netd or proto.Fixd.
	Helper string
	Routes []Route
	// Allowed decides who may call; default: root or a member of group
	// hearth (GroupMember).
	Allowed func(p Peer) bool
	Audit   Auditor
	Log     *slog.Logger
	// Idle ends Serve once no connection has been open for this long
	// (hearth-fixd: 60 s). Zero: never (hearth-netd).
	Idle time.Duration
	// MaxConns bounds concurrent connections; default 8.
	MaxConns int
	// ReadTimeout bounds the wait for each request line, so a caller
	// cannot hold a slot by writing nothing; default 30 s.
	ReadTimeout time.Duration
	// CallTimeout bounds one call; default 30 s.
	CallTimeout time.Duration
	// PeerCred reads the caller of conn; default SO_PEERCRED.
	PeerCred func(conn net.Conn) (Peer, error)
}

// Server serves one helper's socket.
type Server struct {
	cfg    Config
	routes map[string]Route

	mu     sync.Mutex
	active int
	last   time.Time
}

// New checks the dispatch table against proto.Commands and returns a
// Server.
func New(cfg Config) (*Server, error) {
	if cfg.Helper != proto.Netd && cfg.Helper != proto.Fixd {
		return nil, fmt.Errorf("server: unknown helper %q", cfg.Helper)
	}
	if cfg.Audit == nil {
		return nil, errors.New("server: Config.Audit is required")
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Allowed == nil {
		cfg.Allowed = GroupMember(proto.Group)
	}
	if cfg.MaxConns <= 0 {
		cfg.MaxConns = 8
	}
	if cfg.ReadTimeout <= 0 {
		cfg.ReadTimeout = 30 * time.Second
	}
	if cfg.CallTimeout <= 0 {
		cfg.CallTimeout = 30 * time.Second
	}
	if cfg.PeerCred == nil {
		cfg.PeerCred = PeerCred
	}
	s := &Server{cfg: cfg, routes: map[string]Route{}, last: time.Now()}
	for _, r := range cfg.Routes {
		c, ok := proto.Lookup(cfg.Helper, r.Cmd)
		if !ok {
			return nil, fmt.Errorf("server: %s is not a %s command in proto.Commands", r.Cmd, cfg.Helper)
		}
		if c.Stream != (r.Stream != nil) {
			return nil, fmt.Errorf("server: %s: a Streamer goes with exactly the commands marked Stream", r.Cmd)
		}
		if _, dup := s.routes[r.Cmd]; dup {
			return nil, fmt.Errorf("server: %s routed twice", r.Cmd)
		}
		if r.Handle == nil {
			return nil, fmt.Errorf("server: %s has no handler", r.Cmd)
		}
		s.routes[r.Cmd] = r
	}
	return s, nil
}

// Serve accepts connections until ctx ends, ln is closed, or (with Idle
// set) no connection has been open for Idle. It waits for open
// connections to finish.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	idle := make(chan struct{})
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	if s.cfg.Idle > 0 {
		// A timer, not a poll: it fires once per idle period and is
		// re-armed only while connections come and go.
		go func() {
			t := time.NewTimer(s.cfg.Idle)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					s.mu.Lock()
					left := s.cfg.Idle - time.Since(s.last)
					busy := s.active > 0
					s.mu.Unlock()
					switch {
					case busy:
						t.Reset(s.cfg.Idle)
					case left > 0:
						t.Reset(left)
					default:
						close(idle)
						_ = ln.Close()
						return
					}
				}
			}
		}()
	}
	slots := make(chan struct{}, s.cfg.MaxConns)
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-idle:
				s.cfg.Log.Info("helper: idle, exiting", "helper", s.cfg.Helper)
				return nil
			default:
			}
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("server: accept: %w", err)
		}
		select {
		case slots <- struct{}{}:
		default:
			s.refuseBusy(conn)
			continue
		}
		s.mu.Lock()
		s.active++
		s.mu.Unlock()
		wg.Go(func() {
			defer func() {
				<-slots
				s.mu.Lock()
				s.active--
				s.last = time.Now()
				s.mu.Unlock()
			}()
			s.serveConn(ctx, conn)
		})
	}
}

func (s *Server) refuseBusy(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	if b, err := proto.EncodeLine(proto.Response{V: proto.Version, Error: proto.Errorf(proto.CodeBusy, "too many connections")}); err == nil {
		_, _ = conn.Write(b)
	}
}

func (s *Server) record(p Peer, cmd string, args json.RawMessage, perr *proto.Error) {
	e := audit.Entry{Helper: s.cfg.Helper, PeerUID: p.UID, PeerPID: p.PID, Cmd: cmd, Args: args, OK: perr == nil}
	if perr != nil {
		e.ErrorCode = perr.Code
	}
	if err := s.cfg.Audit.Record(e); err != nil {
		s.cfg.Log.Error("helper: audit failed", "err", err.Error())
	}
	s.cfg.Log.Info("helper: call", "helper", s.cfg.Helper, "uid", p.UID, "pid", p.PID, "cmd", e.Cmd, "ok", e.OK, "error_code", e.ErrorCode)
}

func (s *Server) serveConn(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	ctx = context.WithValue(ctx, connKey{}, conn)
	p, err := s.cfg.PeerCred(conn)
	if err != nil {
		s.cfg.Log.Warn("helper: peer credentials", "err", err.Error())
		return
	}
	send := func(r proto.Response) bool {
		r.V = proto.Version
		b, err := proto.EncodeLine(r)
		if err != nil {
			s.cfg.Log.Error("helper: reply", "err", err.Error())
			b, _ = proto.EncodeLine(proto.Response{V: proto.Version, ID: r.ID, Error: proto.Errorf(proto.CodeInternal, "reply too large")})
		}
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err = conn.Write(b)
		return err == nil
	}
	if !s.cfg.Allowed(p) {
		perr := proto.Errorf(proto.CodeNotPermitted, "uid %d may not use hearth-%s", p.UID, s.cfg.Helper)
		s.record(p, audit.CmdConnect, nil, perr)
		send(proto.Response{Error: perr})
		return
	}
	// One byte more than MaxLine (which counts the newline) holds a full
	// line; ReadSlice fails with ErrBufferFull beyond it.
	r := bufio.NewReaderSize(conn, proto.MaxLine)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(s.cfg.ReadTimeout))
		line, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			perr := proto.Errorf(proto.CodeLineTooLong, "line over %d bytes", proto.MaxLine)
			s.record(p, audit.CmdOversized, nil, perr)
			send(proto.Response{Error: perr})
			return // the rest of the line cannot be told from a new one
		}
		if err != nil {
			if len(line) > 0 && errors.Is(err, io.EOF) {
				// A last line without its newline is still a line.
				if !s.handle(ctx, p, line, send) {
					return
				}
			}
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrDeadlineExceeded) && !errors.Is(err, net.ErrClosed) {
				s.cfg.Log.Warn("helper: read", "err", err.Error())
			}
			return
		}
		if !s.handle(ctx, p, line[:len(line)-1], send) {
			return
		}
	}
}

// handle answers one line; false ends the connection.
func (s *Server) handle(ctx context.Context, p Peer, line []byte, send func(proto.Response) bool) bool {
	req, perr := proto.ParseRequest(line)
	if perr != nil {
		cmd := audit.CmdMalformed
		if req.Cmd != "" && proto.ValidCmd(req.Cmd) {
			cmd = req.Cmd
		}
		s.record(p, cmd, nil, perr)
		return send(proto.Response{ID: req.ID, Error: perr})
	}
	rt, ok := s.routes[req.Cmd]
	if !ok {
		perr := proto.Errorf(proto.CodeUnknownCmd, "unknown command")
		s.record(p, req.Cmd, nil, perr)
		return send(proto.Response{ID: req.ID, Error: perr})
	}
	args := req.Args
	if rt.Redact != nil {
		args = rt.Redact(req.Args)
	}
	limit := s.cfg.CallTimeout
	if rt.Timeout > 0 {
		limit = rt.Timeout
	}
	cctx, cancel := context.WithTimeout(ctx, limit)
	res, err := rt.Handle(cctx, p, req.Args)
	cancel()
	if err != nil {
		var pe *proto.Error
		if !errors.As(err, &pe) {
			s.cfg.Log.Error("helper: command failed", "cmd", req.Cmd, "err", err.Error())
			pe = proto.Errorf(proto.CodeInternal, "the helper failed; see its journal")
		}
		if errors.Is(cctx.Err(), context.DeadlineExceeded) && pe.Code == proto.CodeInternal {
			pe = proto.Errorf(proto.CodeTimeout, "the call ran out of time")
		}
		s.record(p, req.Cmd, args, pe)
		return send(proto.Response{ID: req.ID, Error: pe})
	}
	b, err := json.Marshal(res)
	if err != nil {
		perr := proto.Errorf(proto.CodeInternal, "the helper failed; see its journal")
		s.cfg.Log.Error("helper: result", "cmd", req.Cmd, "err", err.Error())
		s.record(p, req.Cmd, args, perr)
		return send(proto.Response{ID: req.ID, Error: perr})
	}
	s.record(p, req.Cmd, args, nil)
	if !send(proto.Response{ID: req.ID, OK: true, Result: b}) {
		return false
	}
	if rt.Stream != nil {
		s.stream(ctx, p, rt.Stream)
		return false // a subscribed connection ends with its stream
	}
	return true
}

// stream hands the connection to a Streamer. From here on the caller may
// only listen: any byte it sends, or its hang-up, ends the stream.
func (s *Server) stream(ctx context.Context, p Peer, st Streamer) {
	conn := s.connOf(ctx)
	if conn == nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_ = conn.SetReadDeadline(time.Time{})
	go func() {
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()
	emit := func(name string, data any) bool {
		if ctx.Err() != nil {
			return false
		}
		if _, ok := proto.LookupEvent(s.cfg.Helper, name); !ok {
			s.cfg.Log.Error("helper: event not in proto.Events", "event", name)
			return false
		}
		raw, err := json.Marshal(data)
		if err != nil {
			s.cfg.Log.Error("helper: event", "event", name, "err", err.Error())
			return false
		}
		line, err := proto.EncodeLine(proto.Event{V: proto.Version, Event: name, Data: raw})
		if err != nil {
			s.cfg.Log.Error("helper: event", "event", name, "err", err.Error())
			return false
		}
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := conn.Write(line); err != nil {
			cancel()
			return false
		}
		return true
	}
	st(ctx, p, emit)
}

type connKey struct{}

func (s *Server) connOf(ctx context.Context) net.Conn {
	c, _ := ctx.Value(connKey{}).(net.Conn)
	return c
}

// PeerCred reads SO_PEERCRED of a Unix socket connection.
func PeerCred(conn net.Conn) (Peer, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return Peer{}, errors.New("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return Peer{}, err
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED) // #nosec G115 -- a socket fd fits in int
	}); err != nil {
		return Peer{}, err
	}
	if cerr != nil {
		return Peer{}, cerr
	}
	return Peer{UID: cred.Uid, GID: cred.Gid, PID: cred.Pid}, nil
}
