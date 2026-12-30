package server

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// GroupMember allows root and members of group (primary or supplementary,
// read from /etc/group and /etc/passwd at each connection, so a removal
// takes effect without a restart).
func GroupMember(group string) func(p Peer) bool {
	return func(p Peer) bool {
		if p.UID == 0 {
			return true
		}
		g, err := user.LookupGroup(group)
		if err != nil {
			return false
		}
		u, err := user.LookupId(strconv.FormatUint(uint64(p.UID), 10))
		if err != nil {
			return false
		}
		if u.Gid == g.Gid {
			return true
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
		return false
	}
}

// ListenSocket creates the helper's own socket at path (hearth-netd):
// it removes a stale socket left by a previous run (never any other kind
// of file), binds with the process umask (the unit sets 0117, so the
// socket is 0660 from the start) and makes sure the socket has group gid.
// The unit runs the helper with Group=hearth, so a new socket already has
// it and no chown is needed (the system call filter refuses chown); one is
// tried only for a test run under another group.
func ListenSocket(path string, gid int) (*net.UnixListener, error) {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("listen: %s exists and is not a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("listen: remove stale socket: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("listen: %w", err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	ln.SetUnlinkOnClose(true)
	fi, err := os.Stat(path)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("listen: %w", err)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Gid) != gid {
		if err := os.Chown(path, -1, gid); err != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("listen: chown: %w", err)
		}
	}
	if err := os.Chmod(path, 0o660); err != nil { // #nosec G302 -- group hearth must connect (SECURITY S26)
		_ = ln.Close()
		return nil, fmt.Errorf("listen: chmod: %w", err)
	}
	return ln, nil
}

// GroupID returns the numeric id of group.
func GroupID(group string) (int, error) {
	g, err := user.LookupGroup(group)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(g.Gid)
}

// SystemdListener takes the one listening Unix socket systemd passes
// (LISTEN_FDS=1, fd 3) and clears the variables so nothing the helper
// starts inherits them.
func SystemdListener(name string) (net.Listener, error) {
	pid, err := strconv.Atoi(os.Getenv("LISTEN_PID"))
	if err != nil || pid != os.Getpid() || os.Getenv("LISTEN_FDS") != "1" {
		return nil, fmt.Errorf("no socket from systemd: start %s.socket, not the binary", name)
	}
	_ = os.Unsetenv("LISTEN_PID")
	_ = os.Unsetenv("LISTEN_FDS")
	_ = os.Unsetenv("LISTEN_FDNAMES")
	syscall.CloseOnExec(3)
	f := os.NewFile(3, name+".socket")
	ln, err := net.FileListener(f)
	_ = f.Close() // FileListener dups it
	if err != nil {
		return nil, fmt.Errorf("socket from systemd: %w", err)
	}
	if _, ok := ln.(*net.UnixListener); !ok {
		_ = ln.Close()
		return nil, errors.New("socket from systemd is not a Unix socket")
	}
	return ln, nil
}
