package homepage

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

func TestProbeStates(t *testing.T) {
	const day = 24 * time.Hour
	now := time.Now()
	var seen sync.Map
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Method+" "+r.URL.Path, true)
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			t.Error("the check sent more than it should")
		}
	})
	mux.HandleFunc("/nohead", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/login", code(401))
	mux.HandleFunc("/forbidden", code(403))
	mux.HandleFunc("/missing", code(404))
	mux.HandleFunc("/broken", code(502))
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://evil.lan/<b>x", http.StatusFound)
	})
	mux.HandleFunc("/once", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/login", http.StatusFound) })
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	mux.HandleFunc("/meta", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
	})
	mux.HandleFunc("/drip", func(w http.ResponseWriter, r *http.Request) { // never ends
		for r.Context().Err() == nil {
			_, _ = w.Write([]byte(strings.Repeat("x", 4096)))
			w.(http.Flusher).Flush()
		}
	})
	mux.HandleFunc("/headers", func(w http.ResponseWriter, _ *http.Request) {
		for i := range 5000 {
			w.Header().Add(fmt.Sprintf("X-%d", i), strings.Repeat("y", 100))
		}
	})
	mux.HandleFunc("/slow", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(20 * time.Second):
		}
	})
	f := newFarm()
	f.names["nas.lan"] = []string{"192.168.1.20"}
	f.serve("192.168.1.20:80", plainServer(t, mux.ServeHTTP))
	near, nearCert := secureServer(t, certSpec{name: "nas.lan", end: now.Add(5 * day)}, ok)
	f.serve("192.168.1.20:443", near)
	self, selfCert := secureServer(t, certSpec{name: "nas.lan", end: now.Add(60 * day)}, ok)
	f.serve("192.168.1.20:444", self)
	c := farmChecker(f, CheckerConfig{}, trust(nearCert))

	for _, tc := range []struct {
		t             store.Tile
		state, reason string
	}{
		{store.Tile{URL: "http://nas.lan/"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/nohead"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/missing"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/login"}, StateLogin, ""},
		{store.Tile{URL: "http://nas.lan/forbidden"}, StateLogin, ""},
		{store.Tile{URL: "http://nas.lan/once"}, StateLogin, ""},
		{store.Tile{URL: "http://nas.lan/login", LoginDown: true}, StateDown, failAppError},
		{store.Tile{URL: "http://nas.lan/broken"}, StateDown, failAppError},
		{store.Tile{URL: "http://nas.lan/broken", CheckCodes: "502"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/", CheckCodes: "204"}, StateDown, failAppError},
		{store.Tile{URL: "http://nas.lan/broken", CheckPath: "/healthz", CheckMethod: "GET"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/away"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/meta"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/loop"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/drip", CheckMethod: "GET"}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/headers"}, StateDown, failBadAnswer},
		{store.Tile{URL: "http://nas.lan/slow", CheckTimeout: 1}, StateDown, failTimeout},
		{store.Tile{URL: "http://nas.lan:81/"}, StateDown, failRefused},
		{store.Tile{URL: "http://nas.lan/", CheckPort: 80}, StateUp, ""},
		{store.Tile{URL: "http://nas.lan/", CheckPort: 81}, StateDown, failRefused},
		{store.Tile{URL: "ssh://nas.lan:80"}, StateUp, ""},
		{store.Tile{URL: "http://no.lan/"}, StateDown, failName},
		{store.Tile{URL: "http://127.0.0.1:7777/"}, StateDown, failNotAllowed},
		{store.Tile{URL: "https://nas.lan/"}, StateWarn, ""},
		{store.Tile{URL: "https://nas.lan:444/"}, StateWarn, failCertTrust},
		{store.Tile{URL: "https://nas.lan:444/", CertSHA: fingerprint(selfCert)}, StateUp, ""},
		{store.Tile{URL: "https://nas.lan:444/", CertSHA: fingerprint(nearCert)}, StateWarn, failCertChanged},
	} {
		tc.t.URLs = []string{tc.t.URL}
		start := time.Now()
		st := c.check(context.Background(), tc.t, &deadHosts{n: map[string]int{}})
		if st.State != tc.state || st.Reason != tc.reason || time.Since(start) > 6*time.Second {
			t.Errorf("%+v: %+v after %v, want %s %q", tc.t, st, time.Since(start), tc.state, tc.reason)
		}
		switch tc.t.URL {
		case "http://nas.lan/away":
			if st.Redirect != "evil.lan" {
				t.Errorf("redirect %q", st.Redirect)
			}
		case "https://nas.lan/":
			if st.CertExpires == 0 {
				t.Error("the end of the certificate is missing")
			}
		}
	}
	if _, hit := seen.Load("GET /healthz"); !hit {
		t.Error("the path to check was not asked with GET")
	}
	for _, d := range f.dials {
		if !strings.HasPrefix(d, "192.168.1.20:") {
			t.Errorf("connected to %s", d)
		}
	}
}

// A TCP check connects and closes, sending nothing.
func TestConnectSendsNothing(t *testing.T) {
	got := make(chan int, 1)
	srv := httptest.NewUnstartedServer(nil)
	defer func() { _ = srv.Listener.Close() }()
	go func() {
		conn, err := srv.Listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		b, _ := io.ReadAll(conn)
		got <- len(b)
	}()
	f := newFarm()
	f.serve("10.0.0.1:5432", srv)
	if a := farmChecker(f, CheckerConfig{}, nil).prober.connect(context.Background(), "10.0.0.1", 5432, time.Second); a.Fail != "" {
		t.Fatalf("%+v", a)
	}
	select {
	case n := <-got:
		if n != 0 {
			t.Fatalf("the check sent %d bytes", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the connection stayed open")
	}
}

func create(t *testing.T, db *store.DB, x store.Tile) int64 {
	t.Helper()
	id, err := db.CreateTile(context.Background(), x)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func start(t *testing.T, c *Checker) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

// With every page closed and no alert on, not one check is sent.
func TestNoPageNoCheck(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.serve("10.0.0.1:80", plainServer(t, ok))
	on := create(t, db, store.Tile{Name: "On", URL: "http://10.0.0.1/", HealthCheck: true})
	create(t, db, store.Tile{Name: "Off", URL: "http://10.0.0.2/"})
	create(t, db, store.Tile{Name: "Paused", URL: "http://10.0.0.3/", HealthCheck: true, Paused: true, Alert: true})
	h := &hub{watch: make(chan struct{}, 1)}
	c := farmChecker(f, CheckerConfig{DB: db, Pub: h}, nil)
	c.Interval, c.Background = 5*time.Millisecond, 5*time.Millisecond
	start(t, c)
	c.Changed(context.Background()) // an edit does not check either
	time.Sleep(100 * time.Millisecond)
	if n := f.count(); n != 0 {
		t.Fatalf("%d checks without a page", n)
	}
	h.set(1)
	waitFor(t, "a status", func() bool { return h.count() > 0 && strings.Contains(h.last(), `"state":"up"`) })
	if s := c.Snapshot(); len(s) != 1 || s[on].URL != "http://10.0.0.1/" {
		t.Fatalf("%+v", s)
	}
	h.set(0)
	time.Sleep(30 * time.Millisecond)
	n := f.count()
	time.Sleep(60 * time.Millisecond)
	if f.count() != n {
		t.Fatal("still checking after the page closed")
	}
	for _, d := range f.dials {
		if d != "10.0.0.1:80" {
			t.Errorf("connected to %s", d)
		}
	}
}

// In the background only services with an alert are checked, and one is
// called down after two failures in a row.
func TestBackgroundAlerts(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.serve("10.0.0.1:80", plainServer(t, ok))
	create(t, db, store.Tile{Name: "Watched", URL: "http://10.0.0.1/", HealthCheck: true, Alert: true})
	create(t, db, store.Tile{Name: "Quiet", URL: "http://10.0.0.2/", HealthCheck: true})
	h := &hub{watch: make(chan struct{}, 1)}
	var mu sync.Mutex
	var reports []map[string]float64
	var online atomic.Bool
	online.Store(true)
	c := farmChecker(f, CheckerConfig{DB: db, Pub: h,
		Network: func() (string, bool) { return "net", online.Load() },
		Down: func(_ context.Context, _ time.Time, down map[string]float64) {
			mu.Lock()
			reports = append(reports, down)
			mu.Unlock()
		}}, nil)
	c.Background, c.Settle = 10*time.Millisecond, 5*time.Millisecond
	last := func() map[string]float64 { mu.Lock(); defer mu.Unlock(); return reports[len(reports)-1] }
	total := func() int { mu.Lock(); defer mu.Unlock(); return len(reports) }
	start(t, c)
	waitFor(t, "a background check", func() bool { return total() > 1 })
	if someDown(last()) {
		t.Fatalf("%v", last())
	}
	online.Store(false) // no network here says nothing about the service
	time.Sleep(20 * time.Millisecond)
	f.close("10.0.0.1:80")
	n := total()
	waitFor(t, "checks while offline", func() bool { return total() > n+4 })
	if someDown(last()) {
		t.Fatalf("down while this machine is offline: %v", last())
	}
	online.Store(true)
	waitFor(t, "the alert", func() bool { return last()["Watched"] == 1 })
	f.serve("10.0.0.1:80", plainServer(t, ok))
	waitFor(t, "its end", func() bool { return !someDown(last()) })
	for _, d := range f.dials {
		if d != "10.0.0.1:80" {
			t.Errorf("connected to %s", d)
		}
	}
}

func TestOneFailureIsNoAlert(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	id := create(t, db, store.Tile{Name: "W", URL: "http://10.0.0.1/", HealthCheck: true, Alert: true})
	var last map[string]float64
	c := farmChecker(f, CheckerConfig{DB: db, Pub: &hub{}, Down: func(_ context.Context, _ time.Time, d map[string]float64) { last = d }}, nil)
	ctx := context.Background()
	c.round(ctx, nil)
	if len(last) != 0 || c.suspect() != id {
		t.Fatalf("%v %v", last, c.fails)
	}
	c.round(ctx, nil)
	if last["W"] != 1 {
		t.Fatalf("%v", last)
	}
	since := c.Snapshot()[id].Since
	time.Sleep(3 * time.Millisecond)
	c.round(ctx, nil)
	if s := c.Snapshot()[id]; s.Since != since || s.Time == since {
		t.Fatalf("%+v", s)
	}
}

// After sleep or a network change nothing new is called down for a while.
func TestSettle(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.serve("10.0.0.1:80", plainServer(t, ok))
	id := create(t, db, store.Tile{Name: "W", URL: "http://10.0.0.1/", HealthCheck: true, Alert: true})
	net := "home"
	var last map[string]float64
	c := farmChecker(f, CheckerConfig{DB: db, Pub: &hub{}, Network: func() (string, bool) { return net, true },
		Down: func(_ context.Context, _ time.Time, d map[string]float64) { last = d }}, nil)
	c.lastNet, c.lastTick = "home", time.Now()
	ctx := context.Background()
	c.settle(time.Second)
	c.round(ctx, nil)
	f.close("10.0.0.1:80")
	net = "away"
	c.settle(time.Second)
	c.round(ctx, nil)
	c.round(ctx, nil)
	if s := c.Snapshot()[id]; s.State != StateUp || someDown(last) {
		t.Fatalf("called down at once: %+v %v", s, last)
	}
	c.settleUntil = time.Time{}
	c.round(ctx, nil)
	if s := c.Snapshot()[id]; !Bad(s.State) {
		t.Fatalf("%+v", s)
	}
	c.lastTick = time.Now().Add(-time.Hour) // the lid was closed
	c.settle(time.Minute)
	if !time.Now().Before(c.settleUntil) {
		t.Fatal("sleep went unnoticed")
	}
}

func TestAddressesHostsAndHelpers(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.names["nas.tail"] = []string{"100.64.0.9"}
	f.serve("100.64.0.9:81", plainServer(t, ok))
	f.alive["10.0.0.7"] = true
	ctx := context.Background()
	if _, err := db.CreateHost(ctx, store.Host{Name: "NAS", Addresses: []string{"10.0.0.5", "nas.tail"}}); err != nil {
		t.Fatal(err)
	}
	two := create(t, db, store.Tile{Name: "Two", URL: "http://10.0.0.5:81/", HealthCheck: true})
	off := create(t, db, store.Tile{Name: "Off", URL: "http://10.0.0.6/", HealthCheck: true})
	half := create(t, db, store.Tile{Name: "Half", URL: "http://10.0.0.7/", HealthCheck: true})
	box := create(t, db, store.Tile{Name: "Box", URL: "http://127.0.0.1:8080/", HealthCheck: true, Container: "web"})
	app := create(t, db, store.Tile{Name: "App", URL: "http://10.0.0.7:82/", HealthCheck: true})
	create(t, db, store.Tile{Name: "Its database", URL: "http://10.0.0.7:83/", HealthCheck: true, CheckPort: 5432, ParentID: app})
	asked := 0
	c := farmChecker(f, CheckerConfig{DB: db, Pub: &hub{}, Containers: func(context.Context) (map[string]ContainerState, error) {
		asked++
		return map[string]ContainerState{"web": {State: "exited"}}, nil
	}}, nil)
	c.round(ctx, nil)
	s := c.Snapshot()
	if s[two].State != StateUp || s[two].URL != "http://nas.tail:81/" {
		t.Errorf("the second address: %+v", s[two])
	}
	if s[off].State != StateOffline || s[half].State != StateDown || s[box].State != StateStopped {
		t.Errorf("%+v %+v %+v", s[off], s[half], s[box])
	}
	if s[app].Helper != "Its database" {
		t.Errorf("%+v", s[app])
	}
	if asked != 1 {
		t.Errorf("asked for containers %d times", asked)
	}
	// The broker is not woken when nothing with a container fails.
	f.serve("127.0.0.1:8080", plainServer(t, ok))
	c.round(ctx, nil)
	if asked != 1 {
		t.Errorf("asked for containers %d times", asked)
	}
}

// Forty services on a machine that is off do not take forty time limits.
func TestDeadHost(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.fail("10.0.0.1:80", syscall.ETIMEDOUT)
	for i := range 40 {
		create(t, db, store.Tile{Name: fmt.Sprint(i), URL: "http://10.0.0.1/" + fmt.Sprint(i), HealthCheck: true})
	}
	c := farmChecker(f, CheckerConfig{DB: db, Pub: &hub{}}, nil)
	c.round(context.Background(), nil)
	if n := f.count(); n > 2*checkWorkers {
		t.Fatalf("%d connections", n)
	}
	if s := c.Snapshot(); len(s) != 40 {
		t.Fatalf("%d", len(s))
	}
}

func TestCertificateChangeIsReported(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	end := time.Now().Add(60 * 24 * time.Hour)
	first, cert := secureServer(t, certSpec{name: "10.0.0.1", end: end}, ok)
	second, _ := secureServer(t, certSpec{name: "10.0.0.1", end: end}, ok)
	f.serve("10.0.0.1:443", first)
	id := create(t, db, store.Tile{Name: "NAS", URL: "https://10.0.0.1/", HealthCheck: true})
	ctx := context.Background()
	if err := db.SetTileCert(ctx, id, fingerprint(cert)); err != nil {
		t.Fatal(err)
	}
	var last map[string]float64
	c := farmChecker(f, CheckerConfig{DB: db, Pub: &hub{}, CertChanged: func(_ context.Context, _ time.Time, m map[string]float64) { last = m }}, nil)
	c.round(ctx, nil)
	if c.Snapshot()[id].State != StateUp || len(last) != 0 {
		t.Fatalf("%+v %v", c.Snapshot()[id], last)
	}
	f.serve("10.0.0.1:443", second)
	c.round(ctx, nil)
	if last["NAS"] != 1 {
		t.Fatalf("%+v %v", c.Snapshot()[id], last)
	}
}

// A status belongs to the service it was asked for: not to one that got a
// deleted one's ID, nor to an address that was changed since.
func TestStatusIsOfThisService(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.serve("10.0.0.1:80", plainServer(t, ok))
	id := create(t, db, store.Tile{Name: "Old", URL: "http://10.0.0.1/", HealthCheck: true})
	h := &hub{watch: make(chan struct{}, 1)}
	c := farmChecker(f, CheckerConfig{DB: db, Pub: h}, nil)
	start(t, c)
	h.set(1)
	waitFor(t, "a status", func() bool { return len(c.Snapshot()) == 1 })
	h.set(0)
	time.Sleep(20 * time.Millisecond)
	ctx := context.Background()
	x := store.Tile{ID: id, Name: "Renamed", URL: "http://10.0.0.1/", HealthCheck: true}
	if err := db.UpdateTile(ctx, x); err != nil {
		t.Fatal(err)
	}
	if c.Changed(ctx); len(c.Snapshot()) != 1 {
		t.Fatal("a new name says nothing about the state")
	}
	x.URL = "http://10.0.0.1:81/"
	if err := db.UpdateTile(ctx, x); err != nil {
		t.Fatal(err)
	}
	if c.Changed(ctx); len(c.Snapshot()) != 0 {
		t.Fatal("the old address's status stayed")
	}
}

// A page that is reloaded, or opened again, asks anew.
func TestReloadChecksAgain(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.serve("10.0.0.1:80", plainServer(t, ok))
	id := create(t, db, store.Tile{Name: "On", URL: "http://10.0.0.1/", HealthCheck: true})
	h := &hub{watch: make(chan struct{}, 1)}
	c := farmChecker(f, CheckerConfig{DB: db, Pub: h}, nil)
	c.Fresh = time.Millisecond
	start(t, c)
	h.set(1)
	waitFor(t, "a status", func() bool { return c.Snapshot()[id].State == StateUp })
	f.close("10.0.0.1:80")
	time.Sleep(5 * time.Millisecond)
	h.set(1) // left and came back between two looks
	waitFor(t, "a new status", func() bool { return c.Snapshot()[id].State == StateDown })
}

// A service added while no page is open is checked as soon as one opens.
func TestAddedBetweenPages(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.serve("10.0.0.1:80", plainServer(t, ok))
	h := &hub{watch: make(chan struct{}, 1)}
	c := farmChecker(f, CheckerConfig{DB: db, Pub: h}, nil)
	c.Fresh = time.Hour
	start(t, c)
	h.set(1)
	waitFor(t, "a round", func() bool { return h.count() > 0 })
	h.set(0)
	time.Sleep(20 * time.Millisecond)
	id := create(t, db, store.Tile{Name: "New", URL: "http://10.0.0.1/", HealthCheck: true})
	c.Changed(context.Background())
	time.Sleep(20 * time.Millisecond)
	if f.count() != 0 {
		t.Fatal("checked with no page open")
	}
	h.set(1)
	waitFor(t, "a status", func() bool { return c.Snapshot()[id].State == StateUp })
}

func someDown(m map[string]float64) bool {
	for _, v := range m {
		if v != 0 {
			return true
		}
	}
	return false
}
