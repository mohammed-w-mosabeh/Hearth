package samba

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/netinfo"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/sambaroot"
)

const confText = `# Global parameters
[global]
	map to guest = Bad User
	netbios name = BOX
	server min protocol = SMB2_02
	usershare max shares = 100
	interfaces = "lo 1" eth0
	bind interfaces only = No

[homes]
	path =
	valid users = %S
	read only = Yes

[printers]
	path = /var/tmp
	printable = Yes

[media]
	path = /nowhere/media
	guest ok = Yes
	valid users = sam, "two words" @family
	read only = No
`

type fakeBroker struct {
	status broker.SambaStatus
	ufw    broker.UfwState
	err    error
	calls  []string
	params any
}

func (f *fakeBroker) Call(_ context.Context, method string, params, out any) error {
	f.calls = append(f.calls, method)
	if f.err != nil {
		return f.err
	}
	switch o := out.(type) {
	case *broker.SambaStatus:
		*o = f.status
	case *broker.UfwState:
		*o = f.ufw
	case nil:
		f.params = params
	}
	return nil
}

type rig struct {
	*Service
	b    *fakeBroker
	home string
	jobs []pkgs.Job
	in   []string
	say  func(name string) (string, error)
}

func setup(t *testing.T) *rig {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{home: home}
	r.b = &fakeBroker{ufw: broker.UfwState{Installed: true, Active: true, Incoming: "deny"}, status: broker.SambaStatus{User: "sam", Member: true, Active: true,
		Status: &sambaroot.Status{Accounts: []string{"lisa", "sam"}, Sessions: []sambaroot.Session{}, Files: []sambaroot.File{}, Missed: []string{},
			Shares: []sambaroot.Share{{Name: "old", Path: home + "/gone", UID: int64(os.Getuid()), Who: []sambaroot.Access{{Name: "sam", Mode: "full"}}}, {Name: "theirs", Path: "/", UID: 4242, Who: []sambaroot.Access{}}}}}}
	r.say = func(name string) (string, error) {
		if name == "testparm" {
			return confText, nil
		}
		return "", nil
	}
	exec := func(name string) (safeexec.Result, error) {
		out, err := r.say(name)
		return safeexec.Result{Stdout: []byte(out)}, err
	}
	r.Service = New(Config{Home: home, UID: os.Getuid(), Broker: r.b, Never: []string{"/etc", "/usr"}, Hidden: []string{}, Log: slog.New(slog.DiscardHandler),
		Active: func(context.Context, string) bool { return true },
		Exists: func(string) bool { return true },
		Run: func(_ context.Context, j pkgs.Job) (string, error) {
			r.jobs = append(r.jobs, j)
			return "", nil
		},
		Exec: func(_ context.Context, name string, args ...string) (safeexec.Result, error) {
			if err := safeexec.Check(name, args...); err != nil {
				t.Error(err)
			}
			return exec(name)
		},
		ExecInput: func(_ context.Context, in []byte, name string, args ...string) (safeexec.Result, error) {
			if err := safeexec.Check(name, args...); err != nil {
				t.Error(err)
			}
			r.in = append(r.in, string(in))
			return exec(name)
		},
		Addrs: func() netinfo.Addressing {
			return netinfo.Addressing{Interfaces: []netinfo.Interface{
				{Name: "eth0", Up: true, Kind: "ethernet", Addrs: []string{"192.168.1.5/24", "fe80::1/64"}},
				{Name: "docker0", Up: true, Kind: "bridge", Addrs: []string{"172.17.0.1/16"}},
				{Name: "wan0", Up: true, Kind: "ethernet", Addrs: []string{"203.0.113.9/24"}},
			}}
		}})
	return r
}

func codeOf(err error) string {
	var e *Err
	if errors.As(err, &e) {
		return e.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestView(t *testing.T) {
	r := setup(t)
	v := r.View(t.Context())
	if v.Conf == nil || v.Conf.Host != "BOX" || v.Conf.SMB1 || !v.Conf.Guests || v.Conf.MaxShares != 100 || len(v.Conf.Interfaces) != 0 {
		t.Fatalf("%+v", v.Conf)
	}
	if !slices.Equal(v.Hosts, []string{"BOX", "192.168.1.5"}) || !slices.Equal(v.Subnets, []string{"192.168.1.0/24"}) {
		t.Error(v.Hosts, v.Subnets)
	}
	by := map[string]Share{}
	for _, s := range v.Shares {
		by[s.Name] = s
	}
	if by["homes"].Kind != "homes" || by["printers"].Kind != "printer" || by["printers"].Problem != "" {
		t.Errorf("%+v", by)
	}
	if m := by["media"]; m.Problem != "gone" || !m.Guest || !m.Write || !slices.Equal(m.Readers, []string{"sam", "two words", "@family"}) {
		t.Errorf("%+v", m)
	}
	if !by["old"].Mine || by["old"].Problem != "gone" || by["theirs"].Mine {
		t.Errorf("%+v", by)
	}
	if !v.Me.Password || v.Firewall.Open || v.Firewall.Wide || !v.Firewall.On {
		t.Errorf("%+v %+v", v.Me, v.Firewall)
	}
	for _, c := range []struct {
		rules      []broker.UfwRule
		open, wide bool
	}{
		{[]broker.UfwRule{{Action: "allow", Proto: "tcp", Port: 445, Source: "192.168.0.0/16"}}, true, false},
		{[]broker.UfwRule{{Action: "allow", Proto: "tcp", Port: 445, Source: "10.0.0.0/8"}}, false, false},
		{[]broker.UfwRule{{Action: "allow", Proto: "tcp", Port: 445}}, true, true},
		{[]broker.UfwRule{{Action: "allow", Proto: "udp", Port: 445}, {Action: "allow", Proto: "tcp", Port: 22}}, false, false},
	} {
		r.b.ufw.Rules = c.rules
		if f := r.View(t.Context()).Firewall; f.Open != c.open || f.Wide != c.wide {
			t.Errorf("%+v: %+v", c.rules, f)
		}
	}
	r.say = func(string) (string, error) { return strings.Replace(confText, "SMB2_02", "NT1", 1), nil }
	if v := r.View(t.Context()); !v.Conf.SMB1 {
		t.Error("the old protocol was not seen")
	}
	r.b.err = broker.ErrNotMember
	if v := r.View(t.Context()); v.Broker != "group" || v.Shares == nil {
		t.Errorf("%+v", v)
	}
}

func TestFolder(t *testing.T) {
	r := setup(t)
	mk := func(p string) string {
		p = filepath.Join(r.home, p)
		if err := os.MkdirAll(p, 0o750); err != nil {
			t.Fatal(err)
		}
		return p
	}
	put := func(p, text string) string {
		mk(filepath.Dir(p))
		p = filepath.Join(r.home, p)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	films := mk("Films/new")
	put("Films/cert.pem", "-----BEGIN CERTIFICATE-----")
	put("Films/talk.key", "PK a slide show")
	put("site/.env.example", "")
	link := func(to, name string) string {
		n := filepath.Join(r.home, name)
		if err := os.Symlink(to, n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for p, want := range map[string]string{
		films: "", filepath.Dir(films): "", filepath.Join(r.home, "site"): "",
		"":        "path",
		"Films":   "path",
		"/a/../b": "path", films + "/": "path", films + "\n": "path", "/x\xff": "path",
		"/": "system", "/etc": "system", "/etc/apt": "system", "/usr/share": "system", "/run": "system",
		r.home: "home", filepath.Dir(r.home): "home",
		filepath.Join(r.home, "none"):               "gone",
		mk(".config/app"):                           "dot",
		put("a.txt", ""):                            "no_folder",
		link(r.home, "me"):                          "home",
		link("/etc", "etc"):                         "system",
		link(mk(".hidden"), "shown"):                "dot",
		filepath.Dir(put("k1/deep/id_ed25519", "")): "keys",
		filepath.Dir(filepath.Dir(put("k2/deep/x.pem", "-----BEGIN RSA PRIVATE KEY-----"))): "keys",
		filepath.Dir(put("k3/My Vault.kdbx", "")):                                           "keys",
		filepath.Dir(put("k4/.env", "A=1")):                                                 "keys",
		filepath.Dir(mk("k5/.gnupg")):                                                       "keys",
	} {
		got, err := r.Folder(t.Context(), p)
		if codeOf(err) != want {
			t.Errorf("%q: %v, want %q", p, err, want)
		}
		if want == "" && got != p {
			t.Errorf("%q became %q", p, got)
		}
	}
	other := New(Config{Home: r.home, UID: os.Getuid() + 1, Broker: r.b, Never: []string{}})
	if _, err := other.Folder(t.Context(), films); codeOf(err) != "not_mine" {
		t.Error(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	for i := range 300 {
		put("many/"+strings.Repeat("a", i%50+1)+string(rune('a'+i/50)), "")
	}
	if _, err := r.Folder(ctx, filepath.Join(r.home, "many")); codeOf(err) != "too_big" {
		t.Error(err)
	}
	if got := r.suggest(); !slices.Contains(got, filepath.Join(r.home, "Films")) || slices.ContainsFunc(got, func(p string) bool { return strings.Contains(p, "/.") }) {
		t.Error(got)
	}
}

func TestShare(t *testing.T) {
	r := setup(t)
	films := filepath.Join(r.home, "Films")
	if err := os.Mkdir(films, 0o750); err != nil {
		t.Fatal(err)
	}
	w := Wish{Name: "films", Path: films, Comment: "Films of ours", Write: true, Others: map[string]string{"lisa": "read"}}
	if err := r.Add(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	if want := []string{"net", "usershare", "add", "films", films, "Films of ours", "sam:F,lisa:R", "guest_ok=n"}; len(r.jobs) != 1 || !slices.Equal(r.jobs[0].Argv, want) || r.jobs[0].Path != "/usr/bin/net" {
		t.Errorf("%+v", r.jobs)
	}
	for want, f := range map[string]func(){
		"exists":      func() { w.Name = "OLD" },
		"name":        func() { w.Name = "homes" },
		"comment":     func() { w.Comment = "--configfile=/x" },
		"account":     func() { w.Others = map[string]string{"eve": "read"} },
		"home":        func() { w.Path = r.home },
		"no_group":    func() { r.b.status.Active = false },
		"no_password": func() { r.b.status.User = "eve" },
		"broker":      func() { r.b.err = broker.ErrUnavailable },
		// Samba would replace a share of the same name.
		"unknown list": func() { r.b.status.Missed = []string{"shares"} },
	} {
		if want == "unknown list" {
			want = "broker"
		}
		keep, st := w, r.b.status
		f()
		if err := r.Add(t.Context(), w); codeOf(err) != want {
			t.Errorf("%s: %v", want, err)
		}
		w, r.b.status, r.b.err = keep, st, nil
		r.b.status.Missed = []string{}
	}
	if len(r.jobs) != 1 {
		t.Error("something ran that was refused")
	}
	if err := r.Remove(t.Context(), "theirs"); codeOf(err) != "no_share" {
		t.Error(err)
	}
	if err := r.Remove(t.Context(), "media"); codeOf(err) != "no_share" {
		t.Error(err)
	}
	if err := r.Remove(t.Context(), "old"); err != nil || !slices.Equal(r.jobs[1].Argv, []string{"net", "usershare", "delete", "old"}) {
		t.Error(err)
	}
}

func TestTryAndPassword(t *testing.T) {
	r := setup(t)
	r.say = func(name string) (string, error) {
		switch name {
		case "testparm":
			return confText, nil
		case "smbclient-nobody":
			return "", errors.New("refused")
		}
		return "secret-file.txt", nil
	}
	got, err := r.Try(t.Context(), "old", "correct horse")
	if err != nil || !got.OK || !got.Closed || got.Host != "192.168.1.5" || !slices.Equal(r.in, []string{"correct horse\n"}) {
		t.Errorf("%+v %v %q", got, err, r.in)
	}
	r.say = func(name string) (string, error) {
		if name == "testparm" {
			return confText, nil
		}
		return "session setup failed: NT_STATUS_LOGON_FAILURE", errors.New("1")
	}
	if got, _ := r.Try(t.Context(), "old", "wrong"); got.OK || got.Code != "password" {
		t.Errorf("%+v", got)
	}
	for share, pw := range map[string]string{"none": "x", "printers": "x", "old": "", "../x": "x"} {
		if _, err := r.Try(t.Context(), share, pw); err == nil {
			t.Errorf("%q %q was tried", share, pw)
		}
	}
	mux := http.NewServeMux()
	r.Register(mux)
	post := func(path, text string) (int, string) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(text)))
		return w.Code, w.Body.String()
	}
	if code, out := post("/api/v1/samba/password", `{"password":"correct horse"}`); code != 200 || r.b.params != (broker.SambaPasswordParams{Password: "correct horse"}) {
		t.Error(code, out)
	}
	for _, bad := range []string{`{}`, `{"password":"short"}`, `{"password":"correct horse","user":"eve"}`, `x`} {
		if code, out := post("/api/v1/samba/password", bad); code != 400 || strings.Contains(out, "horse") {
			t.Error(bad, code, out)
		}
	}
	r.b.err = broker.ErrUnauthorized
	if code, out := post("/api/v1/samba/password", `{"password":"correct horse"}`); code != 403 || !strings.Contains(out, "unauthorized") || strings.Contains(out, "horse") {
		t.Error(code, out)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/samba", nil))
	if !json.Valid(w.Body.Bytes()) || w.Code != 200 {
		t.Error(w.Code)
	}
}

func FuzzConf(f *testing.F) {
	f.Add(confText)
	f.Add("[a]\nvalid users = \"x")
	f.Fuzz(func(t *testing.T, s string) {
		g, l := sections(s)
		_ = conf(g)
		if len(l) > maxSections {
			t.Fatal("too many")
		}
		for _, x := range l {
			if len(x.name) > maxText || !utf8.ValidString(x.name) {
				t.Fatalf("%q", x.name)
			}
			for _, w := range words(x.keys["valid users"]) {
				if w == "" || strings.Contains(w, `"`) {
					t.Fatalf("%q", w)
				}
			}
		}
	})
}
