// Package polkit asks polkitd whether a process may do something, letting it
// show the desktop's authentication dialog.
package polkit

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
)

// Process is the caller to judge. Its start time goes with the pid, so a
// reused pid does not match.
type Process struct {
	PID   int32
	UID   uint32
	Start uint64 // clock ticks after boot
}

// subject is polkit's (sa{sv}) Subject.
type subject struct {
	Kind    string
	Details map[string]dbus.Variant
}

// authResult is CheckAuthorization's (bba{ss}).
type authResult struct {
	IsAuthorized bool
	IsChallenge  bool
	Details      map[string]string
}

// allowUserInteraction is CheckAuthorizationFlags.AllowUserInteraction.
const allowUserInteraction = uint32(1)

// Check asks for action. Without a start time it refuses. details are shown
// in the dialog; polkit honours them only from root.
func Check(ctx context.Context, conn *dbusx.Conn, p Process, action string, details map[string]string) (bool, error) {
	if details == nil {
		details = map[string]string{}
	}
	if p.PID <= 0 || p.Start == 0 {
		return false, errors.New("caller process unknown")
	}
	subj := subject{Kind: "unix-process", Details: map[string]dbus.Variant{
		"pid":        dbus.MakeVariant(uint32(p.PID)), // #nosec G115 -- a positive pid
		"start-time": dbus.MakeVariant(p.Start),
		"uid":        dbus.MakeVariant(int32(p.UID)), // #nosec G115 -- uids fit in int32
	}}
	var res authResult
	if err := conn.CallInteractive(ctx, "org.freedesktop.PolicyKit1", "/org/freedesktop/PolicyKit1/Authority",
		"org.freedesktop.PolicyKit1.Authority.CheckAuthorization", []any{&res},
		subj, action, details, allowUserInteraction, ""); err != nil {
		return false, err
	}
	return res.IsAuthorized, nil
}

// StartTime reads field 22 of /proc/<pid>/stat, 0 if unreadable.
func StartTime(procRoot string, pid int32) uint64 {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(int(pid)), "stat")) // #nosec G304 -- fixed /proc layout, pid from the kernel
	if err != nil {
		return 0
	}
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 {
		return 0
	}
	v, _ := strconv.ParseUint(f[19], 10, 64)
	return v
}
