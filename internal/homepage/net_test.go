package homepage

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

func TestForbidden(t *testing.T) {
	for s, want := range map[string]bool{
		"127.0.0.1": false, "192.168.1.1": false, "10.0.0.1": false, "100.64.0.1": false, "8.8.8.8": false, "::1": false, "fd00::1": false, "2001:db8::1": false,
		"0.0.0.0": true, "::": true, "169.254.169.254": true, "169.254.0.1": true, "fe80::1": true, "224.0.0.1": true, "ff02::1": true, "255.255.255.255": true,
		"fd00:ec2::254": true, "100.100.100.200": true, "192.0.0.192": true, "168.63.129.16": true,
		"::ffff:169.254.169.254": true, "::ffff:127.0.0.1": false, "64:ff9b::a9fe:a9fe": true, "64:ff9b::808:808": false,
	} {
		if got := Forbidden(netip.MustParseAddr(s)); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
	if !Forbidden(netip.Addr{}) {
		t.Error("no address at all")
	}
}

// A name that answers with a good address first and a bad one next gains
// nothing: the address that was checked is the one that is dialled.
func TestDialerPinsTheCheckedAddress(t *testing.T) {
	f := newFarm()
	f.serve("192.168.1.20:80", plainServer(t, ok))
	d := f.dialer()
	lookups := 0
	d.Lookup = func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		if lookups == 1 {
			return []netip.Addr{netip.MustParseAddr("169.254.169.254"), netip.MustParseAddr("192.168.1.20")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
	}
	conn, err := d.DialContext(context.Background(), "tcp", "tricky.lan:80")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if lookups != 1 || !slices.Equal(f.dials, []string{"192.168.1.20:80"}) {
		t.Fatalf("%d lookups, dialled %v", lookups, f.dials)
	}
	if _, err := d.DialContext(context.Background(), "tcp", "tricky.lan:80"); !errors.Is(err, errNotAllowed) || len(f.dials) != 1 {
		t.Fatalf("%v, dialled %v", err, f.dials)
	}
}

func TestDialerRefuses(t *testing.T) {
	f := newFarm()
	f.names["meta.lan"] = []string{"169.254.169.254"}
	d := f.dialer()
	for _, addr := range []string{"169.254.169.254:80", "meta.lan:80", "[fe80::1]:80", "[::ffff:169.254.169.254]:80", "0.0.0.0:80",
		"127.0.0.1:7777", "localhost:7777", "app.localhost:7777", "[::1]:7777", "127.9.9.9:7777", "127.0.0.1:73313", "127.0.0.1:0", "127.0.0.1:x", "nothing"} {
		if conn, err := d.DialContext(context.Background(), "tcp", addr); err == nil {
			_ = conn.Close()
			t.Errorf("%s: connected", addr)
		}
	}
	if len(f.dials) != 0 {
		t.Fatalf("dialled %v", f.dials)
	}
}

func TestLinks(t *testing.T) {
	for s, want := range map[string]bool{
		"http://nas.lan/": true, "https://[::1]:3000": true, "ssh://nas.lan": true, "sftp://nas.lan:2222/x": true, "smb://nas/photos": true, "vnc://10.0.0.1:5901": true, "rdp://pc": true,
		"javascript:alert(1)": false, "javascript://nas/%0aalert(1)": false, "data:text/html,x": false, "file:///etc/passwd": false, "ftp://nas/": false, "about:blank": false,
		"http://u:p@nas/": false, "ssh://root@nas": false, "ssh://-oProxyCommand=x": false, "http://-x/": false, "ssh://a%20b": false,
		"http://169.254.169.254/": false, "http://[fe80::1%25eth0]/": false, "http://nas:0/": false, "http://nas/ x": false, "": false,
	} {
		if err := ValidLink(s); (err == nil) != want {
			t.Errorf("%q: %v", s, err)
		}
	}
	for s, want := range map[string]bool{
		"nas": true, "nas.local": true, "nas.local.": true, "192.168.1.1": true, "fd00::5": true, "بيت.lan": true, "my_nas.lan": true,
		"": false, "-nas": false, "nas/": false, "nas:80": false, "http://nas": false, "nas lan": false, "169.254.1.1": false, "fe80::1%eth0": false, "0.0.0.0": false, "a..b": false,
	} {
		if err := ValidHost(s); (err == nil) != want {
			t.Errorf("host %q: %v", s, err)
		}
	}
	for s, want := range map[string]bool{"": true, "200": true, "200-299,401": true, "200-299, 401": true, "99": false, "600": false, "300-200": false, "x": false, "200,": false, strings.Repeat("200,", 11) + "200": false} {
		if _, err := parseCodes(s); (err == nil) != want {
			t.Errorf("codes %q: %v", s, err)
		}
	}
}

func TestCandidates(t *testing.T) {
	for s, want := range map[string]string{
		"nas.local":             "http://nas.local https://nas.local",
		" 192.168.1.20:3000 ":   "http://192.168.1.20:3000 https://192.168.1.20:3000",
		"192.168.1.20:8443/ui":  "https://192.168.1.20:8443/ui http://192.168.1.20:8443/ui",
		"nas.local/a:b":         "http://nas.local/a:b https://nas.local/a:b",
		"::1":                   "http://[::1] https://[::1]",
		"[::1]:80":              "http://[::1]:80 https://[::1]:80",
		"https://nas.local/x?y": "https://nas.local/x?y",
		"ssh://nas":             "ssh://nas",
		"javascript:alert(1)":   "",
		"javascript://x/%0aa":   "",
		"mailto:/a":             "",
		"u:p@nas":               "",
		"169.254.169.254":       "",
		"":                      "",
		"two words":             "",
		"http://":               "",
	} {
		got, err := Candidates(s)
		if strings.Join(got, " ") != want || (err == nil) != (want != "") {
			t.Errorf("%q: %v %v", s, got, err)
		}
	}
}

func TestAppOf(t *testing.T) {
	for title, want := range map[string]string{
		"Grafana": "grafana", "Home | Nextcloud": "nextcloud", "Nginx Proxy Manager": "npm", "Login - Immich": "immich", "Jellyseerr": "seerr",
		"nas - Proxmox Virtual Environment": "proxmox", "My plexus": "", "": "", "Pi-hole - rpi": "pihole",
	} {
		got := ""
		if a := appOf(title); a != nil {
			got = a.key
		}
		if got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
}

func FuzzValidLink(f *testing.F) {
	for _, s := range []string{"http://127.0.0.1:8080/", "ssh://nas", "smb://nas/x", "javascript:alert(1)", "http://u:p@h/", "rdp://-x", "http://[fe80::1%25eth0]/", "http://]"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if ValidLink(s) != nil {
			return
		}
		a, err := store.SplitAddress(s)
		if err != nil || a.Host == "" || a.Host[0] == '-' || portOf(a) == 0 || strings.ContainsAny(s, " \t\r\n\x00") {
			t.Fatalf("accepted %q: %+v %v", s, a, err)
		}
		if ip, err := netip.ParseAddr(a.Host); err == nil && Forbidden(ip) {
			t.Fatalf("accepted %q", s)
		}
	})
}

func FuzzCandidates(f *testing.F) {
	for _, s := range []string{"nas.local", "192.168.1.20:3000", "::1", "[::1]:80/x", "javascript:/x", "a/b:c", "https://x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		list, err := Candidates(s)
		if err != nil {
			return
		}
		for _, u := range list {
			if ValidLink(u) != nil {
				t.Fatalf("%q gave %q", s, u)
			}
		}
	})
}

func FuzzParseCodes(f *testing.F) {
	for _, s := range []string{"200-299,401", "", "1-2-3", "100-599"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		list, err := parseCodes(s)
		if err != nil {
			return
		}
		for _, r := range list {
			if r.from < 100 || r.to > 599 || r.from > r.to {
				t.Fatalf("%q gave %+v", s, r)
			}
		}
	})
}

func FuzzDialer(f *testing.F) {
	for _, s := range []string{"127.0.0.1:7777", "localhost:80", "[::ffff:a9fe:a9fe]:80", "a:65616", "[fe80::1%eth0]:80"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, addr string) {
		d := newFarm().dialer()
		d.Dial = func(_ context.Context, _, to string) (net.Conn, error) {
			ap, err := netip.ParseAddrPort(to)
			if err != nil || Forbidden(ap.Addr()) || ap.Addr().IsLoopback() && ap.Port() == 7777 {
				t.Fatalf("%q dialled %q", addr, to)
			}
			return nil, dialErr(111)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = d.DialContext(ctx, "tcp", addr)
	})
}
