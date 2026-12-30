package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"sync"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/polkit"
)

// Polkit asks polkitd whether the calling process may perform an action,
// letting it show the desktop's authentication dialog.
type Polkit struct {
	Dial func(ctx context.Context) (*dbusx.Conn, error)
}

// Check implements Authority.
func (p Polkit) Check(ctx context.Context, c Caller, action string) (bool, error) {
	return p.CheckDetails(ctx, c, action, nil)
}

// CheckDetails implements DetailedAuthority: polkit shows details in its
// dialog, and since the broker runs as root it honours polkit.message.
func (p Polkit) CheckDetails(ctx context.Context, c Caller, action string, details map[string]string) (bool, error) {
	if c.PID <= 0 || c.Start == 0 {
		return false, errors.New("caller process unknown")
	}
	conn, err := p.Dial(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close() }()
	return polkit.Check(ctx, conn, polkit.Process{PID: c.PID, UID: c.UID, Start: c.Start}, action, details)
}

// GroupMember reports whether uid is a member of group (primary or
// supplementary), from the user and group databases.
func GroupMember(group string) func(uid uint32) bool {
	return func(uid uint32) bool {
		g, err := user.LookupGroup(group)
		if err != nil {
			return false
		}
		u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
		if err != nil {
			return false
		}
		ids, err := u.GroupIds()
		if err != nil {
			return false
		}
		for _, id := range ids {
			if id == g.Gid {
				return true
			}
		}
		return u.Gid == g.Gid
	}
}

// FileAudit appends audit records as JSON lines to Path (mode 0600). When
// the file passes MaxBytes it is moved to Path+".1" (replacing it).
type FileAudit struct {
	Path     string
	MaxBytes int64

	mu sync.Mutex
}

// Record implements Auditor. A record that cannot be written is reported
// on stderr (the journal), never dropped silently.
func (a *FileAudit) Record(r AuditRecord) {
	a.mu.Lock()
	defer a.mu.Unlock()
	line, err := json.Marshal(r)
	if err != nil {
		return
	}
	if fi, err := os.Stat(a.Path); err == nil && a.MaxBytes > 0 && fi.Size() >= a.MaxBytes {
		_ = os.Rename(a.Path, a.Path+".1")
	}
	f, err := os.OpenFile(a.Path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err == nil {
		_, err = f.Write(append(line, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "hearth-broker: audit write failed: %v: %s\n", err, line)
	}
}

func noParams(p json.RawMessage) error {
	if len(p) > 0 && string(p) != "null" && string(p) != "{}" {
		return Errorf(CodeBadParams, "this method takes no params")
	}
	return nil
}

// BaseMethods are the methods every broker has.
//   - broker.ping: who the broker sees, its version and methods
//   - broker.authorize: privileged and does nothing else, so hearthd can
//     check the polkit path (and the user can authorize once, with
//     auth_admin_keep) before a real privileged action
func BaseMethods(version string, names func() []string) []Method {
	return []Method{
		{Name: "broker.ping", Handle: func(_ context.Context, c Caller, p json.RawMessage) (any, error) {
			if err := noParams(p); err != nil {
				return nil, err
			}
			return PingResult{Version: version, UID: c.UID, Methods: names()}, nil
		}},
		{Name: "broker.authorize", Privileged: true, Check: func(_ context.Context, p json.RawMessage) error { return noParams(p) }, Handle: func(_ context.Context, _ Caller, p json.RawMessage) (any, error) {
			if err := noParams(p); err != nil {
				return nil, err
			}
			return map[string]bool{"authorized": true}, nil
		}},
	}
}
