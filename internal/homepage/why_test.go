package homepage

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

func hangUp(w http.ResponseWriter, _ *http.Request) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

// TestWhy is the farm of deliberately broken services: every reason once,
// each with its evidence and its fix.
func TestWhy(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Now()
	good := certSpec{name: "nas.lan", end: now.Add(60 * day)}
	plain := plainServer(t, ok)
	sick := plainServer(t, code(http.StatusInternalServerError))
	hang := plainServer(t, hangUp)
	tlsGood, goodCert := secureServer(t, good, ok)
	tlsSelf, selfCert := secureServer(t, good, ok)
	tlsOld, oldCert := secureServer(t, certSpec{name: "nas.lan", end: now.Add(-day)}, ok)
	tlsOther, otherCert := secureServer(t, certSpec{name: "other.lan", end: now.Add(60 * day)}, ok)

	const nas, lan = "192.168.1.20", "192.168.1.5" // another machine, and this one's own address
	run := ContainerState{ID: "c1", State: "running", Status: "Up 2 hours", Ports: []ContainerPort{{Private: 80, Public: 8080}}}
	with := func(f func(*ContainerState)) map[string]ContainerState {
		c := run
		f(&c)
		return map[string]ContainerState{"web": c}
	}

	for _, tc := range []struct {
		name    string
		tile    store.Tile
		set     func(f *farm)
		offline bool
		boxes   map[string]ContainerState
		listen  []Listening
		helpers []store.Tile
		want    string
		fact    Fact
		fix     Fix
	}{
		{name: "works", tile: store.Tile{URL: "http://nas.lan/"}, set: func(f *farm) { f.serve(nas+":80", plain) }, want: WhyWorks},
		{name: "no network", tile: store.Tile{URL: "http://nas.lan/"}, offline: true, want: WhyNoNetwork, fix: Fix{Kind: "network"}},
		{name: "no network does not matter for this machine", tile: store.Tile{URL: "http://localhost:81/"}, offline: true, want: WhyPortClosed, fix: Fix{Kind: "address"}},
		{name: "no such name", tile: store.Tile{URL: "http://nsa.lan/"}, want: WhyNoName, fact: Fact{"name", "nsa.lan"}, fix: Fix{Kind: "address"}},
		{name: "host off", tile: store.Tile{URL: "http://nas.lan/"}, want: WhyHostSilent, fact: Fact{"resolves", nas}, fix: Fix{Kind: "address"}},
		{name: "stopped", tile: store.Tile{URL: "http://127.0.0.1:8080/", Container: "web"},
			boxes: with(func(c *ContainerState) { c.State, c.Status, c.Ports = "exited", "Exited (137) 2 hours ago", nil }),
			want:  WhyStopped, fact: Fact{"container_status", "Exited (137) 2 hours ago"}, fix: Fix{"start", "c1"}},
		{name: "restarting", tile: store.Tile{URL: "http://127.0.0.1:8080/", Container: "web"},
			boxes: with(func(c *ContainerState) { c.State = "restarting" }), want: WhyRestarting, fact: Fact{"container", "web"}, fix: Fix{"logs", "c1"}},
		{name: "unhealthy", tile: store.Tile{URL: "http://127.0.0.1:8080/", Container: "web"}, set: func(f *farm) { f.serve("127.0.0.1:8080", sick) },
			boxes: with(func(c *ContainerState) { c.Health = "unhealthy" }), want: WhyUnhealthy, fix: Fix{"restart", "c1"}},
		{name: "found by its port, unhealthy and refusing", tile: store.Tile{URL: "http://127.0.0.1:8080/"},
			boxes: with(func(c *ContainerState) { c.Health = "unhealthy" }), want: WhyUnhealthy, fact: Fact{"container", "web"}, fix: Fix{"restart", "c1"}},
		{name: "listens on loopback only", tile: store.Tile{URL: "http://" + lan + ":3000/x"}, set: func(f *farm) { f.alive[lan] = true },
			listen: []Listening{{netip.MustParseAddr("127.0.0.1"), 3000, "grafana"}},
			want:   WhyLocalOnly, fact: Fact{"program", "grafana"}, fix: Fix{"address", "http://127.0.0.1:3000/x"}},
		{name: "port changed", tile: store.Tile{URL: "http://127.0.0.1:8000/ui", Container: "web"}, boxes: with(func(*ContainerState) {}),
			want: WhyPortChanged, fact: Fact{"published", "8080"}, fix: Fix{"address", "http://127.0.0.1:8080/ui"}},
		{name: "port not published", tile: store.Tile{URL: "http://127.0.0.1:8080/", Container: "web"},
			boxes: with(func(c *ContainerState) { c.Ports = []ContainerPort{{Private: 80}} }),
			want:  WhyPortHidden, fact: Fact{"inside", "80"}, fix: Fix{"logs", "c1"}},
		{name: "nothing listens", tile: store.Tile{URL: "http://nas.lan:9999/"}, set: func(f *farm) { f.alive[nas] = true }, want: WhyPortClosed, fix: Fix{Kind: "address"}},
		{name: "their firewall", tile: store.Tile{URL: "http://nas.lan:9999/"}, set: func(f *farm) { f.alive[nas] = true; f.fail(nas+":9999", syscall.ETIMEDOUT) },
			want: WhyFirewall, fact: Fact{"where", "there"}, fix: Fix{Kind: "firewall"}},
		{name: "our firewall", tile: store.Tile{URL: "http://nas.lan/"}, set: func(f *farm) { f.fail(nas+":80", syscall.EPERM) },
			want: WhyFirewall, fact: Fact{"where", "here"}, fix: Fix{Kind: "firewall"}},
		{name: "http on an https port", tile: store.Tile{URL: "http://nas.lan:8443/"}, set: func(f *farm) { f.serve(nas+":8443", tlsGood) },
			want: WhyIsTLS, fix: Fix{"address", "https://nas.lan:8443/"}},
		{name: "https on an http port", tile: store.Tile{URL: "https://nas.lan:8080/"}, set: func(f *farm) { f.serve(nas+":8080", plain) },
			want: WhyNotTLS, fix: Fix{"address", "http://nas.lan:8080/"}},
		{name: "expired", tile: store.Tile{URL: "https://nas.lan/"}, set: func(f *farm) { f.serve(nas+":443", tlsOld) },
			want: WhyExpired, fact: Fact{"cert_ends", now.Add(-day).UTC().Format("2006-01-02")}, fix: Fix{"certificate", fingerprint(oldCert)}},
		{name: "self-signed", tile: store.Tile{URL: "https://nas.lan/"}, set: func(f *farm) { f.serve(nas+":443", tlsSelf) },
			want: WhyUntrusted, fact: Fact{"fingerprint", fingerprint(selfCert)}, fix: Fix{"certificate", fingerprint(selfCert)}},
		{name: "self-signed, accepted", tile: store.Tile{URL: "https://nas.lan/", CertSHA: fingerprint(selfCert)}, set: func(f *farm) { f.serve(nas+":443", tlsSelf) }, want: WhyWorks},
		{name: "for another name", tile: store.Tile{URL: "https://nas.lan/"}, set: func(f *farm) { f.serve(nas+":443", tlsOther) },
			want: WhyCertName, fact: Fact{"cert_for", "other.lan"}, fix: Fix{"certificate", fingerprint(otherCert)}},
		{name: "certificate changed", tile: store.Tile{URL: "https://nas.lan/", CertSHA: fingerprint(oldCert)}, set: func(f *farm) { f.serve(nas+":443", tlsSelf) },
			want: WhyCertChanged, fact: Fact{"fingerprint_before", fingerprint(oldCert)}, fix: Fix{"certificate", fingerprint(selfCert)}},
		{name: "helper down", tile: store.Tile{URL: "http://nas.lan/"}, set: func(f *farm) { f.serve(nas+":80", sick) },
			helpers: []store.Tile{{Name: "Cache", URLs: []string{"http://nas.lan/"}, CheckPort: 80}, {Name: "Database", URLs: []string{"http://nas.lan/"}, CheckPort: 5432}},
			want:    WhyHelper, fact: Fact{"helper", "Database"}},
		{name: "the app's own error", tile: store.Tile{URL: "http://nas.lan/"}, set: func(f *farm) { f.serve(nas+":80", sick) }, want: WhyAppError, fact: Fact{"code", "500"}},
		{name: "hangs up", tile: store.Tile{URL: "http://nas.lan/"}, set: func(f *farm) { f.serve(nas+":80", hang) }, want: WhyBadAnswer},
		{name: "metadata address", tile: store.Tile{URL: "http://169.254.169.254/"}, want: WhyNotAllowed},
		{name: "a name for it", tile: store.Tile{URL: "http://meta.lan/"}, set: func(f *farm) { f.names["meta.lan"] = []string{"169.254.169.254"} }, want: WhyNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFarm()
			f.names["nas.lan"] = []string{nas}
			if tc.set != nil {
				tc.set(f)
			}
			cfg := CheckerConfig{
				Network:    func() (string, bool) { return "", !tc.offline },
				Containers: func(context.Context) (map[string]ContainerState, error) { return tc.boxes, nil },
			}
			d := &Doctor{
				Checker:   farmChecker(f, cfg, trust(goodCert, oldCert, otherCert)),
				Own:       func() []netip.Addr { return []netip.Addr{netip.MustParseAddr(lan)} },
				Listeners: func() []Listening { return tc.listen },
			}
			got := d.Diagnose(context.Background(), tc.tile, tc.helpers)
			if got.Reason != tc.want {
				t.Fatalf("%+v, want %s", got, tc.want)
			}
			if tc.fact != (Fact{}) && !slices.Contains(got.Facts, tc.fact) {
				t.Errorf("facts %+v lack %+v", got.Facts, tc.fact)
			}
			if tc.fix == (Fix{}) && tc.want != WhyAppError && len(got.Fixes) != 0 || tc.fix != (Fix{}) && (len(got.Fixes) == 0 || got.Fixes[0] != tc.fix) {
				t.Errorf("fixes %+v, want %+v first", got.Fixes, tc.fix)
			}
		})
	}
}
