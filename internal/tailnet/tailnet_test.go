package tailnet

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

// The files in testdata were made by Tailscale's own types in each version.
var versions = []string{"1.58.2", "1.82.5", "1.106.8"}

func read(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", filepath.Base(name)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVersions(t *testing.T) {
	for _, ver := range versions {
		t.Run(ver, func(t *testing.T) {
			v, ok := status(read(t, "status-"+ver+".json"), true)
			if !ok || v.State != Running || !v.Tested || v.Update != "9.9.9" || !v.Security || v.Suffix != "tail0000.ts.net" || v.Exit != "nas" || len(v.Health) != 1 {
				t.Fatalf("%+v", v)
			}
			if m := v.Me; m.Name != "box" || m.DNS != "box.tail0000.ts.net" || len(m.IPs) != 2 || m.Expires != time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC).UnixMilli() {
				t.Errorf("%+v", m)
			}
			by := map[string]Device{}
			for _, d := range v.Devices {
				by[d.Name] = d
			}
			if d := by["nas"]; d.Path != "direct" || !slices.Equal(d.Routes, []string{"192.168.7.0/24"}) || !d.Exit || !slices.Equal(d.Tags, []string{"tag:server"}) || d.User != "" || d.Nameless {
				t.Errorf("%+v", d)
			}
			if d := by["phone"]; d.On || d.Seen == 0 || !d.Mine || d.Path != "" {
				t.Errorf("%+v", d)
			}
			if d := by["lisas-laptop"]; d.Path != "relay" || d.Relay != "nyc" || d.Mine || d.User != "Lisa <img src=x>" {
				t.Errorf("%+v", d)
			}
			// Without names nothing of another person is in the answer.
			v, _ = status(read(t, "status-"+ver+".json"), false)
			b, _ := json.Marshal(v)
			if strings.Contains(strings.ToLower(string(b)), "lisa") || v.Others != 1 || len(v.Devices) != 3 {
				t.Errorf("%s", b)
			}
			l, ok := served(read(t, "serve-"+ver+".json"))
			if !ok || len(l) != 5 || !l[0].Public || !l[1].Public || l[2].Public {
				t.Fatalf("%+v", l)
			}
			if l[0].address() != "box.tail0000.ts.net:443/ (http://127.0.0.1:3000)" || l[1].What != "files" {
				t.Errorf("%+v", l[:2])
			}
			if !slices.ContainsFunc(l, func(x Served) bool { return x.Kind == "tcp" && x.Port == 9000 && x.Brief }) || !slices.ContainsFunc(l, func(x Served) bool { return x.What == "text" && x.To == "" }) {
				t.Errorf("%+v", l)
			}
		})
	}
}

func TestStrange(t *testing.T) {
	for _, bad := range []string{"", "[]", "null", "{}", "not json"} {
		if v, ok := status([]byte(bad), true); ok {
			t.Errorf("%q: %+v", bad, v)
		}
	}
	v, ok := status([]byte(`{"BackendState":"Dreaming","Version":"3.0.1","Self":7,"Peer":{"a":null,"b":{"HostName":["x"],"TailscaleIPs":["no",7,"100.64.0.9"],"PrimaryRoutes":"x","KeyExpiry":"soon"}},"Health":{"a":1},"New":{}}`), true)
	if !ok || v.State != StateOther || v.Word != "Dreaming" || v.Tested || v.Me != nil || len(v.Devices) != 2 {
		t.Fatalf("%+v", v)
	}
	for ver, want := range map[string]bool{"1.58.0": true, "1.106.8-t1": true, "1.107.0": false, "1.57.9": false, "2.60.1": false, "": false, "x.y": false, "1": false, "1.60-pre": true} {
		if tested(ver) != want {
			t.Errorf("%q", ver)
		}
	}
	if l, ok := served([]byte("null\n")); !ok || len(l) != 0 {
		t.Error(l, ok)
	}
	if l, ok := served([]byte(`{"TCP":{"443":{"HTTPS":true},"x":null},"Web":[],"AllowFunnel":{"a:443":true}}`)); !ok || len(l) != 2 || !l[0].Public {
		t.Error(l, ok)
	}
	if _, ok := served([]byte("denied")); ok {
		t.Error("no JSON was taken")
	}
}

const report = `2026/12/23 10:00:00 portmap: monitor: gateway
{"Now":"2026-12-23T10:00:00Z","UDP":true,"IPv6":false,"IPv4":true,"MappingVariesByDestIP":false,"UPnP":"","PMP":true,"PCP":false,"PreferredDERP":4,"RegionLatency":{"4":12500000,"1":90000000},"GlobalV4":"203.0.113.9:4000","CaptivePortal":""}
`

func TestNetcheck(t *testing.T) {
	n, ok := netcheck(report)
	if !ok || !n.UDP || n.IPv6 || n.Varies != "no" || !slices.Equal(n.Mapping, []string{"NAT-PMP"}) || n.Relay != 4 || n.RelayMS != 12.5 || n.RelaysUp != 2 || n.Captive {
		t.Errorf("%+v %v", n, ok)
	}
	if b, _ := json.Marshal(n); strings.Contains(string(b), "203.0") {
		t.Errorf("%s", b)
	}
	for _, bad := range []string{"", "}{", "{}", "failed"} {
		if _, ok := netcheck(bad); ok {
			t.Errorf("%q was taken", bad)
		}
	}
}

type memory map[string]json.RawMessage

func (m memory) Setting(_ context.Context, k string) (json.RawMessage, bool, error) {
	v, ok := m[k]
	return v, ok, nil
}

func (m memory) SetSetting(_ context.Context, k string, v json.RawMessage) error {
	m[k] = v
	return nil
}

func TestService(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "tailscale")
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	var told []string
	var ran pkgs.Job
	s := New(Config{Program: prog, Socket: filepath.Join(dir, "s"), Settings: memory{}, Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return now },
		Run:    func(_ context.Context, j pkgs.Job) (string, error) { ran = j; return report, nil },
		Notify: func(_ context.Context, _, body, _ string) { told = append(told, body) }})
	if v := s.View(t.Context(), false); v.Installed || v.State != NoDaemon {
		t.Errorf("%+v", v)
	}
	if _, on, err := s.Published(t.Context()); on || err != nil {
		t.Error(on, err)
	}
	if err := os.WriteFile(prog, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if v := s.View(t.Context(), false); !v.Installed || v.State != NoDaemon || v.Devices == nil {
		t.Errorf("%+v", v)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	serve := http.StatusOK
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Host != "local-tailscaled.sock" {
			t.Errorf("%s %s", r.Method, r.Host)
		}
		switch r.URL.Path {
		case "/localapi/v0/status":
			_, _ = w.Write(read(t, "status-1.106.8.json"))
		case "/localapi/v0/serve-config":
			w.WriteHeader(serve)
			_, _ = w.Write(read(t, "serve-1.106.8.json"))
		default:
			t.Errorf("asked for %s", r.URL)
		}
	})}
	go func() { _ = srv.Serve(l) }()
	defer func() { _ = srv.Close() }()
	mux := http.NewServeMux()
	s.Register(mux)
	call := func(method, path string) string {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Body.String()
	}
	if out := call("GET", "/api/v1/tailnet"); strings.Contains(strings.ToLower(out), "lisa") || !strings.Contains(out, `"state":"running"`) {
		t.Error(out)
	}
	if out := call("GET", "/api/v1/tailnet?names=1"); !strings.Contains(out, "lisas-laptop") {
		t.Error(out)
	}
	if out := call("GET", "/api/v1/tailnet/attention"); !strings.Contains(out, `{"kind":"public","n":2}`) || !strings.Contains(out, `"expires"`) {
		t.Error(out)
	}
	if out := call("POST", "/api/v1/tailnet/netcheck"); !strings.Contains(out, `"relay":4`) || !slices.Equal(ran.Argv, []string{"tailscale", "netcheck", "--format=json"}) {
		t.Error(out, ran)
	}
	if p, on, err := s.Published(t.Context()); !on || err != nil || len(p) != 2 {
		t.Error(p, on, err)
	}
	s.look(t.Context())
	s.look(t.Context())
	if len(told) != 1 || !strings.Contains(told[0], "27 December 2026") {
		t.Error(told)
	}
	now = now.Add(6 * 24 * time.Hour)
	s.look(t.Context())
	s.look(t.Context())
	if len(told) != 2 || !strings.Contains(told[1], "has ended") {
		t.Error(told)
	}
	serve = http.StatusForbidden
	if _, on, err := s.Published(t.Context()); !on || err == nil {
		t.Error("unknown was taken for nothing published")
	}
}

func FuzzAnswers(f *testing.F) {
	for _, v := range versions {
		f.Add(read(f, "status-"+v+".json"))
		f.Add(read(f, "serve-"+v+".json"))
	}
	f.Add([]byte(report))
	f.Fuzz(func(t *testing.T, b []byte) {
		if v, ok := status(b, false); ok {
			for _, d := range v.Devices {
				if d.Nameless && (d.Name != "" || d.User != "" || d.DNS != "") || d.IPs == nil || !utf8.ValidString(d.Name) {
					t.Fatalf("%+v", d)
				}
			}
		}
		if l, _ := served(b); len(l) > maxServed {
			t.Fatal("too many")
		}
		_, _ = netcheck(string(b))
	})
}
