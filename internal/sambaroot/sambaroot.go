// Package sambaroot is root's side of the shares (docs/specs/plus.md C6,
// SECURITY S35): who is connected, which accounts have a Samba password,
// every user share, and setting the caller's own Samba password.
//
// hearth-samba@.service runs Serve for one question on hearth-samba.socket,
// which only the broker can open. A password comes over that socket, goes to
// smbpasswd's standard input and is kept nowhere.
package sambaroot

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/loose"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// SocketPath is where the broker asks.
const SocketPath = "/run/hearth/samba.sock"

// Program tells whether Samba's server is installed.
const Program = "/usr/sbin/smbd"

// Usershares is where Debian's Samba keeps the user shares.
const Usershares = "/var/lib/samba/usershares"

// The questions.
const (
	OpStatus   = "status"
	OpPassword = "password"
)

// Request is one question.
type Request struct {
	Op       string `json:"op"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
}

// Reply is its answer. Error is a code, never what a program printed.
type Reply struct {
	Error  string  `json:"error,omitempty"`
	Status *Status `json:"status,omitempty"`
}

// Status is what only root can see.
type Status struct {
	Sessions []Session `json:"sessions"`
	Files    []File    `json:"files"`
	Accounts []string  `json:"accounts"` // with a Samba password
	Shares   []Share   `json:"shares"`   // user shares, of every user
	// Missed names what could not be read.
	Missed []string `json:"missed"`
}

// Session is one connected device.
type Session struct {
	User      string   `json:"user"`
	Machine   string   `json:"machine"`
	Dialect   string   `json:"dialect"` // SMB3_11 and so on
	Encrypted bool     `json:"encrypted"`
	Shares    []string `json:"shares"`
}

// File is one open file.
type File struct {
	Share string `json:"share"` // its folder
	Name  string `json:"name"`
	Write bool   `json:"write"`
}

// Share is a user share.
type Share struct {
	Name  string   `json:"name"`
	Path  string   `json:"path"`
	Guest bool     `json:"guest"`
	Who   []Access `json:"who"`
	UID   int64    `json:"uid"` // who made it, -1 when that is not known
}

// Access is one entry of a share's list.
type Access struct {
	Name string `json:"name"` // an account, or Everyone
	Mode string `json:"mode"` // full, read or none
}

// The most of each that is told.
const (
	maxSessions = 200
	maxFiles    = 500
	maxShares   = 500
)

// Serve answers one question.
func Serve(in io.Reader, out io.Writer) error {
	line, err := bufio.NewReader(io.LimitReader(in, 8<<10)).ReadBytes('\n')
	if err != nil {
		return errors.New("no question")
	}
	var q Request
	d := json.NewDecoder(strings.NewReader(string(line)))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil {
		return errors.New("not a question")
	}
	return json.NewEncoder(out).Encode(answer(context.Background(), q))
}

func answer(ctx context.Context, q Request) Reply {
	switch q.Op {
	case OpStatus:
		if q.User != "" || q.Password != "" {
			return Reply{Error: "bad_question"}
		}
		return Reply{Status: status(ctx)}
	case OpPassword:
		if safeexec.UnixName(q.User) != nil || q.User == "root" {
			return Reply{Error: "bad_user"}
		}
		if safeexec.SambaPassword(q.Password) != nil {
			return Reply{Error: "bad_password"}
		}
		if _, err := safeexec.RunInput(ctx, []byte(q.Password+"\n"+q.Password+"\n"), "smbpasswd-set", "-s", "-a", q.User); err != nil {
			return Reply{Error: "failed"}
		}
		return Reply{}
	}
	return Reply{Error: "bad_question"}
}

func status(ctx context.Context) *Status {
	st := &Status{Sessions: []Session{}, Files: []File{}, Accounts: []string{}, Shares: []Share{}, Missed: []string{}}
	if r, err := safeexec.Run(ctx, "smbstatus", "--json"); err != nil || parseStatus(r.Stdout, st) != nil {
		st.Missed = append(st.Missed, "sessions")
	}
	sids := map[string]string{}
	if r, err := safeexec.Run(ctx, "pdbedit-list", "-L", "-v"); err != nil {
		st.Missed = append(st.Missed, "accounts")
	} else {
		st.Accounts, sids = parseAccounts(string(r.Stdout))
	}
	var whole bool
	if st.Shares, whole = userShares(Usershares, sids); !whole {
		st.Missed = append(st.Missed, "shares")
	}
	return st
}

// parseStatus reads smbstatus --json.
func parseStatus(b []byte, st *Status) error {
	top, ok := loose.Read(b)
	if _, has := top["sessions"]; !ok || !has {
		return errors.New("no sessions")
	}
	shares := map[string][]string{}
	for _, c := range top.Obj("tcons").Each() {
		id, name := c.Str("session_id"), c.Str("service")
		if name != "" && name != "IPC$" && !slices.Contains(shares[id], name) && len(shares[id]) < 50 {
			shares[id] = append(shares[id], name)
		}
	}
	for _, s := range top.Obj("sessions").Each() {
		if len(st.Sessions) == maxSessions {
			break
		}
		x := Session{User: s.Str("username"), Machine: s.Str("remote_machine"), Dialect: s.Str("session_dialect"), Shares: shares[s.Str("session_id")]}
		if x.Shares == nil {
			x.Shares = []string{}
		}
		degree := s.Obj("encryption").Str("degree")
		x.Encrypted = degree == "full" || degree == "partial"
		st.Sessions = append(st.Sessions, x)
	}
	for _, f := range top.Obj("open_files").Each() {
		if len(st.Files) == maxFiles {
			break
		}
		x := File{Share: f.Str("service_path"), Name: f.Str("filename")}
		for _, o := range f.Obj("opens").Each() {
			x.Write = x.Write || o.Obj("access_mask").Bool("WRITE_DATA")
		}
		st.Files = append(st.Files, x)
	}
	return nil
}

// parseAccounts reads pdbedit -L -v: the accounts, and the name of each by the
// number (SID) that a share's list has.
func parseAccounts(out string) (names []string, sids map[string]string) {
	names, sids = []string{}, map[string]string{}
	name := ""
	for l := range strings.Lines(out) {
		k, v, _ := strings.Cut(l, ":")
		switch v = strings.TrimSpace(v); k {
		case "Unix username":
			if name = ""; safeexec.UnixName(v) == nil && len(names) < maxShares {
				name = v
				names = append(names, name)
			}
		case "User SID":
			if name != "" && strings.HasPrefix(v, "S-1-5-21-") {
				sids[v] = name
			}
		}
	}
	slices.Sort(names)
	return names, sids
}

// userShares reads the files in which Samba keeps the user shares, one each.
// "net usershare info" would leave out each whose folder is gone, or cannot
// be seen from here, and this process sees no home folder. whole is false
// when one could not be read.
func userShares(dir string, sids map[string]string) (shares []Share, whole bool) {
	shares, whole = []Share{}, true
	es, err := os.ReadDir(dir)
	if err != nil {
		return shares, errors.Is(err, os.ErrNotExist)
	}
	for _, e := range es {
		if strings.HasPrefix(e.Name(), ":") || strings.HasPrefix(e.Name(), ".") {
			continue // half written
		}
		b, uid, err := readFile(filepath.Join(dir, e.Name()))
		if err != nil || len(shares) == maxShares {
			whole = false
			continue
		}
		x := parseShare(string(b), sids)
		if x.UID = uid; !strings.EqualFold(x.Name, e.Name()) {
			x.Name = loose.Text(e.Name())
		}
		shares = append(shares, x)
	}
	return shares, whole
}

// maxShareFile is Samba's own limit.
const maxShareFile = 10 << 10

// readFile reads a plain file that a user made, and tells whose it is.
func readFile(p string) ([]byte, int64, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) // #nosec G304 -- a name from Samba's folder, no link followed
	if err != nil {
		return nil, -1, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, -1, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !fi.Mode().IsRegular() || fi.Size() > maxShareFile {
		return nil, -1, errors.New("not a share")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxShareFile))
	return b, int64(st.Uid), err
}

// parseShare reads one of them: lines of key=value.
func parseShare(text string, sids map[string]string) Share {
	x := Share{Who: []Access{}, UID: -1}
	for l := range strings.Lines(text) {
		k, v, _ := strings.Cut(strings.TrimRight(l, "\r\n"), "=")
		switch k {
		case "path":
			x.Path = loose.Text(v)
		case "sharename":
			x.Name = loose.Text(v)
		case "guest_ok":
			x.Guest = v == "y"
		case "usershare_acl":
			x.Who = parseACL(v, sids)
		}
	}
	return x
}

var modes = map[string]string{"F": "full", "f": "full", "R": "read", "r": "read", "D": "none", "d": "none"}

// everyone is the number of anybody at all.
const everyone = "S-1-1-0"

// parseACL reads S-1-5-21-...:F,S-1-1-0:R
func parseACL(v string, sids map[string]string) []Access {
	out := []Access{}
	for e := range strings.SplitSeq(v, ",") {
		i := strings.LastIndexByte(e, ':')
		if i <= 0 || len(out) == 100 {
			continue
		}
		name := e[:i]
		if name == everyone {
			name = "Everyone"
		} else if n, ok := sids[name]; ok {
			name = n
		}
		m, ok := modes[e[i+1:]]
		if !ok { // shown as the most it could be
			m = "full"
		}
		out = append(out, Access{Name: loose.Text(name), Mode: m})
	}
	return out
}

// Ask puts one question to hearth-samba.socket.
func Ask(ctx context.Context, path string, q Request) (Reply, error) {
	if path == "" {
		path = SocketPath
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return Reply{}, errors.New("samba: the helper does not answer")
	}
	defer func() { _ = conn.Close() }()
	if t, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(t)
	}
	var r Reply
	// #nosec G117 -- the password's one way, to a socket that only root opens
	if json.NewEncoder(conn).Encode(q) != nil || json.NewDecoder(io.LimitReader(conn, 4<<20)).Decode(&r) != nil {
		return Reply{}, errors.New("samba: the helper gave no answer") // no detail: it could hold what was sent
	}
	return r, nil
}

// Installed says whether Samba's server and its folder for user shares are
// there.
func Installed() bool {
	_, err := os.Stat(Program)
	return err == nil
}
