package samba

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/netinfo"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/sambaroot"
)

// Port is SMB's.
const Port = 445

// Broker is the part of broker.Client the package needs.
type Broker interface {
	Call(ctx context.Context, method string, params, out any) error
}

// Config of the service. Empty fields are the real ones.
type Config struct {
	Home      string
	UID       int
	Broker    Broker
	Active    func(ctx context.Context, unit string) bool // on the system bus
	Run       func(ctx context.Context, j pkgs.Job) (string, error)
	Exec      func(ctx context.Context, name string, args ...string) (safeexec.Result, error)
	ExecInput func(ctx context.Context, input []byte, name string, args ...string) (safeexec.Result, error)
	Addrs     func() netinfo.Addressing
	Exists    func(path string) bool
	Never     []string // folders of the system
	Hidden    []string // where hearthd sees folders of its own
	Log       *slog.Logger
}

// Service is hearthd's side.
type Service struct{ c Config }

// New makes the service.
func New(c Config) *Service {
	if c.Exec == nil {
		c.Exec = safeexec.Run
	}
	if c.ExecInput == nil {
		c.ExecInput = safeexec.RunInput
	}
	if c.Addrs == nil {
		c.Addrs = func() netinfo.Addressing { return netinfo.ReadAddressing(netinfo.Paths{}) }
	}
	if c.Exists == nil {
		c.Exists = func(p string) bool { _, err := os.Stat(p); return err == nil }
	}
	if c.Never == nil {
		c.Never = never
	}
	if c.Hidden == nil {
		c.Hidden = hidden
	}
	return &Service{c: c}
}

// Where a share comes from.
const (
	FromConf = "conf"
	FromUser = "user"
)

// Share is one shared folder, printer or special share.
type Share struct {
	Name    string             `json:"name"`
	Path    string             `json:"path"`
	From    string             `json:"from"`
	Mine    bool               `json:"mine"` // I made it, so I can remove it
	Kind    string             `json:"kind"` // folder, homes or printer
	Guest   bool               `json:"guest"`
	Write   bool               `json:"write"`   // conf: somebody may write
	Who     []sambaroot.Access `json:"who"`     // user shares: by account
	Readers []string           `json:"readers"` // conf: who alone is let in; empty: every account
	Writers []string           `json:"writers"` // conf: who may write although it is read only
	Problem string             `json:"problem"` // gone, unreadable, no_folder or ""
}

// Me is the user as Samba sees them.
type Me struct {
	User     string `json:"user"`
	Member   bool   `json:"member"`
	Active   bool   `json:"active"`
	Password bool   `json:"password"`
}

// Firewall is what is known about port 445.
type Firewall struct {
	Known bool `json:"known"` // ufw answered
	On    bool `json:"on"`
	// From are the sources that are let in; "" is anywhere.
	From []string `json:"from"`
	// Open: the local network gets in.
	Open bool `json:"open"`
	// Wide: anybody who reaches this machine gets in.
	Wide bool `json:"wide"`
}

// View is the page.
type View struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Client    bool   `json:"client"` // smbclient, for the test
	Broker    string `json:"broker"` // why root's part is missing: group, away, failed or ""
	Conf      *Conf  `json:"conf"`   // nil: it could not be read
	Me        Me     `json:"me"`
	// Accounts are those with a Samba password.
	Accounts []string            `json:"accounts"`
	Shares   []Share             `json:"shares"`
	Sessions []sambaroot.Session `json:"sessions"`
	Files    []sambaroot.File    `json:"files"`
	Missed   []string            `json:"missed"`
	Firewall Firewall            `json:"firewall"`
	// Subnets are the local networks, for the firewall.
	Subnets []string `json:"subnets"`
	// Names this machine can be reached by: its name and its addresses.
	Hosts   []string `json:"hosts"`
	Folders []string `json:"folders"` // that can be offered
}

// View looks at everything.
func (s *Service) View(ctx context.Context) *View {
	v := &View{Installed: s.c.Exists(sambaroot.Program), Client: s.c.Exists("/usr/bin/smbclient"), Accounts: []string{}, Shares: []Share{},
		Sessions: []sambaroot.Session{}, Files: []sambaroot.File{}, Missed: []string{}, Folders: s.suggest()}
	v.Subnets, v.Hosts = local(s.c.Addrs())
	if !v.Installed {
		return v
	}
	v.Running = s.c.Active(ctx, "smbd.service")
	if r, err := s.c.Exec(ctx, "testparm", "-s", "-v"); err != nil {
		s.c.Log.Debug("samba: testparm", "err", err)
	} else {
		g, l := sections(string(r.Stdout))
		c := conf(g)
		v.Conf = &c
		if c.Host != "" {
			v.Hosts = append([]string{c.Host}, v.Hosts...)
		}
		for _, x := range l {
			v.Shares = append(v.Shares, s.fromConf(x))
		}
	}
	var st broker.SambaStatus
	switch err := s.c.Broker.Call(ctx, "samba.status", nil, &st); {
	case errors.Is(err, broker.ErrNotMember):
		v.Broker = "group"
	case errors.Is(err, broker.ErrUnavailable):
		v.Broker = "away"
	case err != nil || st.Status == nil:
		v.Broker = "failed"
	default:
		v.Me = Me{User: st.User, Member: st.Member, Active: st.Active, Password: slices.Contains(st.Accounts, st.User)}
		v.Accounts, v.Sessions, v.Files, v.Missed = st.Accounts, st.Sessions, st.Files, st.Missed
		for _, x := range st.Shares {
			v.Shares = append(v.Shares, Share{Name: x.Name, Path: x.Path, From: FromUser, Mine: x.UID == int64(s.c.UID), Kind: "folder", Guest: x.Guest,
				Who: x.Who, Readers: []string{}, Writers: []string{}, Problem: s.problem(x.Path, x.UID == int64(s.c.UID))})
		}
		v.Firewall = s.firewall(ctx, v.Subnets)
	}
	return v
}

func (s *Service) fromConf(x confShare) Share {
	k := x.keys
	out := Share{Name: x.name, Path: k["path"], From: FromConf, Kind: "folder", Guest: yes(k["guest ok"]), Write: !yes(k["read only"]),
		Who: []sambaroot.Access{}, Readers: words(k["valid users"]), Writers: words(k["write list"])}
	switch {
	case strings.EqualFold(x.name, "homes"):
		out.Kind = "homes"
	case yes(k["printable"]):
		out.Kind = "printer"
	case !strings.Contains(out.Path, "%"): // a place for each user is not one place
		out.Problem = s.problem(out.Path, false)
	}
	return out
}

// hidden are replaced or emptied by hearthd's unit.
var hidden = []string{"/tmp", "/var/tmp", "/dev", "/proc", "/sys", "/run/user"}

// problem says what is wrong with a shared folder. Folders hearthd sees its
// own copy of are left out.
func (s *Service) problem(p string, mine bool) string {
	if !filepath.IsAbs(p) || slices.ContainsFunc(s.c.Hidden, func(d string) bool { return under(p, d) }) {
		return ""
	}
	fi, err := os.Stat(p)
	switch {
	case errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return "gone"
	case err != nil: // another user's; root's part would be needed to tell
		return ""
	case !fi.IsDir():
		return "no_folder"
	}
	if mine {
		f, err := os.Open(p) // #nosec G304 -- a folder the user shares, only opened
		if err != nil {
			return "unreadable"
		}
		_ = f.Close()
	}
	return ""
}

func (s *Service) firewall(ctx context.Context, subnets []string) Firewall {
	out := Firewall{From: []string{}}
	var u broker.UfwState
	if s.c.Broker.Call(ctx, "ufw.state", nil, &u) != nil || !u.Installed {
		return out
	}
	out.Known, out.On = true, u.Active
	if !u.Active {
		out.Open, out.Wide = true, true
		return out
	}
	if u.Incoming == "allow" {
		out.Wide = true
	}
	for _, r := range u.Rules {
		if r.Proto != "tcp" || r.Port != Port {
			continue
		}
		if r.Action == "deny" && r.Source == "" { // the first rule that fits counts
			out.Wide = false
			break
		}
		if r.Action == "allow" && !slices.Contains(out.From, r.Source) {
			out.From = append(out.From, r.Source)
			out.Wide = out.Wide || r.Source == ""
		}
	}
	out.Open = out.Wide
	for _, n := range subnets {
		if len(out.From) > 0 && covered(n, out.From) {
			out.Open = true
		}
	}
	return out
}

// covered reports whether one of the sources holds all of a network.
func covered(network string, from []string) bool {
	n, err := netip.ParsePrefix(network)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(from, func(f string) bool {
		p, err := netip.ParsePrefix(f)
		return err == nil && p.Bits() <= n.Bits() && p.Contains(n.Addr())
	})
}

// local returns the private networks this machine is in through its own
// cards, and its addresses there. Containers and tunnels are no local network.
func local(a netinfo.Addressing) (subnets, hosts []string) {
	subnets, hosts = []string{}, []string{}
	for _, i := range a.Interfaces {
		if !i.Up || i.Kind != "ethernet" && i.Kind != "wifi" {
			continue
		}
		for _, x := range i.Addrs {
			p, err := netip.ParsePrefix(x)
			if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p.Bits() < 8 {
				continue
			}
			if n := p.Masked().String(); !slices.Contains(subnets, n) {
				subnets = append(subnets, n)
			}
			hosts = append(hosts, p.Addr().String())
		}
	}
	return subnets, hosts
}

// Wish is a share to make.
type Wish struct {
	Name    string
	Path    string
	Comment string
	Write   bool              // for me
	Others  map[string]string // more accounts: read or full
}

var reserved = []string{"global", "homes", "printers", "ipc$", "print$"}

// check refuses what cannot be shared, and returns the folder's real place
// and the list for net.
func (s *Service) check(ctx context.Context, w Wish) (dir, acl string, err error) {
	if safeexec.ShareName(w.Name) != nil || slices.Contains(reserved, strings.ToLower(w.Name)) {
		return "", "", &Err{Status: http.StatusBadRequest, Code: "name"}
	}
	if len(w.Comment) > 200 || !utf8.ValidString(w.Comment) || strings.HasPrefix(w.Comment, "-") || strings.IndexFunc(w.Comment, unicode.IsControl) >= 0 {
		return "", "", &Err{Status: http.StatusBadRequest, Code: "comment"}
	}
	if dir, err = s.Folder(ctx, w.Path); err != nil {
		return "", "", err
	}
	v := s.View(ctx)
	switch {
	case !v.Installed:
		return "", "", no("not_installed", "")
	case v.Broker != "":
		return "", "", no("broker", "")
	case slices.Contains(v.Missed, "shares"):
		// Samba would replace one of the same name without a word.
		return "", "", no("broker", "")
	case !v.Running:
		return "", "", no("not_running", "")
	case v.Conf != nil && v.Conf.MaxShares == 0:
		return "", "", no("off", "")
	case !v.Me.Active:
		return "", "", no("no_group", "")
	case !v.Me.Password:
		return "", "", no("no_password", "")
	}
	for _, x := range v.Shares {
		if strings.EqualFold(x.Name, w.Name) {
			return "", "", no("exists", "")
		}
	}
	mode := map[string]string{"read": "R", "full": "F"}
	mine := "read"
	if w.Write {
		mine = "full"
	}
	list := []string{v.Me.User + ":" + mode[mine]}
	names := make([]string, 0, len(w.Others))
	for n := range w.Others {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		m := mode[w.Others[n]]
		if m == "" || n == v.Me.User || !slices.Contains(v.Accounts, n) {
			return "", "", &Err{Status: http.StatusBadRequest, Code: "account", Detail: n}
		}
		list = append(list, n+":"+m)
	}
	return dir, strings.Join(list, ","), nil
}

func (s *Service) net(ctx context.Context, desc string, args ...string) error {
	out, err := s.c.Run(ctx, pkgs.Job{Desc: desc, Path: "/usr/bin/net", Argv: append([]string{"net", "usershare"}, args...), Env: []string{"LC_ALL=C"}, Wait: 30 * time.Second})
	if err == nil {
		return nil
	}
	s.c.Log.Warn("samba: net usershare", "err", err, "out", clip(out))
	return &Err{Status: http.StatusBadGateway, Code: "net", Detail: clip(strings.TrimSpace(out))}
}

// Add makes a share. Guests are named as off each time: Debian's Samba would
// let a user share have them.
func (s *Service) Add(ctx context.Context, w Wish) error {
	dir, acl, err := s.check(ctx, w)
	if err != nil {
		return err
	}
	return s.net(ctx, "Hearth: share a folder", "add", w.Name, dir, w.Comment, acl, "guest_ok=n")
}

// mine finds a share the user made.
func (s *Service) mine(ctx context.Context, name string) (Share, error) {
	for _, x := range s.View(ctx).Shares {
		if x.From == FromUser && x.Mine && x.Name == name && safeexec.ShareName(name) == nil {
			return x, nil
		}
	}
	return Share{}, &Err{Status: http.StatusNotFound, Code: "no_share"}
}

// Remove stops sharing a folder. The folder stays as it is.
func (s *Service) Remove(ctx context.Context, name string) error {
	x, err := s.mine(ctx, name)
	if err != nil {
		return err
	}
	return s.net(ctx, "Hearth: stop sharing a folder", "delete", x.Name)
}

// Tried is the outcome of a test.
type Tried struct {
	OK   bool   `json:"ok"`
	Code string `json:"code"` // why not
	Host string `json:"host"` // the address it went to
	// Closed: nobody gets in without a password.
	Closed bool `json:"closed"`
}

// Try opens a share as another device would: with the password, and then
// without one, which must be refused.
func (s *Service) Try(ctx context.Context, share, password string) (Tried, error) {
	if password == "" || len(password) > 127 || !utf8.ValidString(password) || strings.IndexFunc(password, unicode.IsControl) >= 0 {
		return Tried{}, &Err{Status: http.StatusBadRequest, Code: "password"}
	}
	v := s.View(ctx)
	if !v.Client {
		return Tried{}, no("no_client", "")
	}
	i := slices.IndexFunc(v.Shares, func(x Share) bool { return x.Name == share && x.Kind == "folder" })
	if i < 0 || safeexec.ShareName(share) != nil || v.Me.User == "" {
		return Tried{}, &Err{Status: http.StatusNotFound, Code: "no_share"}
	}
	out := Tried{Host: "127.0.0.1"}
	if _, hosts := local(s.c.Addrs()); len(hosts) > 0 {
		out.Host = hosts[0]
	}
	at := "//" + out.Host + "/" + share
	r, err := s.c.ExecInput(ctx, []byte(password+"\n"), "smbclient-test", "-U", v.Me.User, "-t", "10", "-c", "ls", at)
	if out.OK = err == nil; !out.OK {
		out.Code = why(string(r.Stdout) + string(r.Stderr))
	}
	_, err = s.c.Exec(ctx, "smbclient-nobody", "-N", "-t", "10", "-c", "ls", at)
	out.Closed = err != nil
	return out, nil
}

// why words what smbclient said. Its text can hold names of files, so none of
// it is passed on.
func why(out string) string {
	for _, x := range []struct{ text, code string }{
		{"NT_STATUS_LOGON_FAILURE", "password"}, {"NT_STATUS_WRONG_PASSWORD", "password"}, {"NT_STATUS_ACCOUNT", "account"}, {"NT_STATUS_ACCESS_DENIED", "denied"},
		{"NT_STATUS_BAD_NETWORK_NAME", "no_share"}, {"NT_STATUS_OBJECT", "gone"}, {"NT_STATUS_CONNECTION_REFUSED", "refused"},
		{"NT_STATUS_HOST_UNREACHABLE", "unreachable"}, {"NT_STATUS_NETWORK_UNREACHABLE", "unreachable"}, {"NT_STATUS_IO_TIMEOUT", "unreachable"},
	} {
		if strings.Contains(out, x.text) {
			return x.code
		}
	}
	return "failed"
}
