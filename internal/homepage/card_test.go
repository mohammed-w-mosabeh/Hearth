package homepage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

const secret = "s3cr3t-key-value"

// recorded is what each app answers, and what its card must make of it. The
// answers follow the apps' own API descriptions or a real run (docs/plus/
// CARDS.md says which).
var recorded = map[string]struct {
	page    string            // path of the page the user saved
	inputs  map[string]string // not secret
	keys    map[string]string
	answers map[string]string // "METHOD path" -> body
	want    []float64
	header  map[string]string // what the app must have been sent
}{
	"immich": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/server/statistics": `{"photos":1200,"videos":30,"usage":5368709120,"usageByUser":[{},{}]}`},
		want: []float64{1200, 30, 5368709120, 2}, header: map[string]string{"X-Api-Key": secret}},
	"jellyfin": {page: "/web/", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /Items/Counts": `{"MovieCount":12,"SeriesCount":3,"EpisodeCount":40,"SongCount":7}`, "GET /Sessions": `[{"Id":"a","NowPlayingItem":{"Name":"x"}},{"Id":"b"}]`},
		want: []float64{12, 3, 7, 1}, header: map[string]string{"Authorization": `MediaBrowser Token="` + secret + `"`}},
	"plex": {page: "/web/index.html", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /web/index.html/status/sessions": `{}`, "GET /status/sessions": `{"MediaContainer":{"size":2}}`, "GET /library/sections": `{"MediaContainer":{"size":4,"Directory":[]}}`},
		want: []float64{2, 4}, header: map[string]string{"X-Plex-Token": secret}},
	"nextcloud": {page: "/index.php", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /ocs/v2.php/apps/serverinfo/api/v1/info?format=json": `{"ocs":{"meta":{"status":"ok"},"data":{"nextcloud":{"system":{"freespace":1000},"storage":{"num_users":2,"num_files":500},"shares":{"num_shares":6}},"activeUsers":{"last5minutes":1}}}}`},
		want: []float64{500, 1, 1000, 6}, header: map[string]string{"Nc-Token": secret}},
	"pihole": {page: "/admin", keys: map[string]string{"password": secret}, answers: map[string]string{"POST /api/auth": `{"session":{"valid":true,"sid":"SID1"}}`, "GET /api/stats/summary": `{"queries":{"total":200,"blocked":50,"percent_blocked":25.0},"gravity":{"domains_being_blocked":100000}}`},
		want: []float64{200, 50, 25, 100000}, header: map[string]string{"X-Ftl-Sid": "SID1"}},
	"adguard": {inputs: map[string]string{"user": "admin"}, keys: map[string]string{"password": secret}, answers: map[string]string{"GET /control/stats": `{"num_dns_queries":400,"num_blocked_filtering":100,"avg_processing_time":0.015}`},
		want: []float64{400, 100, 25, 0.015}, header: map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:"+secret))}},
	"portainer": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/endpoints": `[{"Id":1,"Snapshots":[{"RunningContainerCount":3,"StoppedContainerCount":1,"UnhealthyContainerCount":0,"StackCount":2}]},{"Id":2,"Snapshots":[]}]`},
		want: []float64{3, 1, 0, 2}, header: map[string]string{"X-Api-Key": secret}},
	"uptimekuma": {inputs: map[string]string{"slug": "home"}, answers: map[string]string{"GET /api/status-page/heartbeat/home": `{"heartbeatList":{"1":[{"status":0},{"status":1}],"2":[{"status":0}]},"uptimeList":{"1_24":0.9}}`}, want: []float64{1, 1}},
	"netdata":    {answers: map[string]string{"GET /api/v1/info": `{"version":"v2","alarms":{"normal":90,"warning":2,"critical":1}}`}, want: []float64{1, 2, 90}},
	"grafana": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/search?type=dash-db&limit=5000": `[{"id":1},{"id":2}]`, "GET /api/datasources": `[{"id":1}]`},
		want: []float64{2, 1}, header: map[string]string{"Authorization": "Bearer " + secret}},
	"prometheus": {page: "/graph", answers: map[string]string{"GET /api/v1/targets?state=active": `{"status":"success","data":{"activeTargets":[{"health":"up"},{"health":"up"},{"health":"down"}]}}`}, want: []float64{2, 1, 3}},
	"freshrss": {page: "/i/", inputs: map[string]string{"user": "ann"}, keys: map[string]string{"password": secret}, answers: map[string]string{"POST /api/greader.php/accounts/ClientLogin": "SID=ann/1\nLSID=null\nAuth=ann/abc\n",
		"GET /api/greader.php/reader/api/0/unread-count?output=json": `{"max":17,"unreadcounts":[]}`, "GET /api/greader.php/reader/api/0/subscription/list?output=json": `{"subscriptions":[{},{},{}]}`},
		want: []float64{17, 3}, header: map[string]string{"Authorization": "GoogleLogin auth=ann/abc"}},
	"karakeep": {page: "/dashboard/bookmarks", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v1/users/me/stats": `{"numBookmarks":9,"numFavorites":2,"numArchived":1,"numTags":5}`},
		want: []float64{9, 2, 1, 5}, header: map[string]string{"Authorization": "Bearer " + secret}},
	"linkwarden": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v1/collections": `{"response":[{"_count":{"links":4}},{"_count":{"links":6}}]}`, "GET /api/v1/tags": `{"response":[{},{}]}`},
		want: []float64{10, 2, 2}, header: map[string]string{"Authorization": "Bearer " + secret}},
	"postiz": {page: "/launches", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/public/v1/integrations": `[{"id":"a","disabled":false},{"id":"b","disabled":true}]`},
		want: []float64{2, 1}, header: map[string]string{"Authorization": secret}},
	"paperless": {page: "/dashboard", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/statistics/": `{"documents_total":300,"documents_inbox":4,"inbox_tag":1}`},
		want: []float64{300, 4}, header: map[string]string{"Authorization": "Token " + secret}},
	"gitea": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v1/repos/search?limit=1": `{"ok":true,"data":[{}]}`, "GET /api/v1/notifications/new": `{"new":3}`},
		want: []float64{42, 3}, header: map[string]string{"Authorization": "token " + secret}},
	"forgejo": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v1/repos/search?limit=1": `{"ok":true,"data":[{}]}`, "GET /api/v1/notifications/new": `{"new":3}`},
		want: []float64{42, 3}, header: map[string]string{"Authorization": "token " + secret}},
	"homeassistant": {page: "/lovelace/0", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/states": `[{"entity_id":"light.a","state":"on"},{"entity_id":"light.b","state":"off"},{"entity_id":"sensor.c","state":"unavailable"}]`},
		want: []float64{3, 1, 1}, header: map[string]string{"Authorization": "Bearer " + secret}},
	"syncthing": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /rest/db/completion": `{"completion":97.5,"needBytes":2048,"globalBytes":1}`, "GET /rest/system/connections": `{"connections":{"A":{"connected":true},"B":{"connected":false}},"total":{}}`},
		want: []float64{97.5, 2048, 1}, header: map[string]string{"X-Api-Key": secret}},
	"qbittorrent": {inputs: map[string]string{"user": "admin"}, keys: map[string]string{"password": secret}, answers: map[string]string{"POST /api/v2/auth/login": "Ok.", "GET /api/v2/transfer/info": `{"dl_info_speed":1000,"up_info_speed":10}`, "GET /api/v2/torrents/info?filter=downloading": `[{},{}]`},
		want: []float64{8000, 80, 2}, header: map[string]string{"Cookie": "SID=abc"}},
	"transmission": {page: "/transmission/web/", answers: map[string]string{"POST /transmission/rpc": `{"arguments":{"downloadSpeed":100,"uploadSpeed":5,"activeTorrentCount":1,"torrentCount":9},"result":"success"}`},
		want: []float64{800, 40, 1, 9}, header: map[string]string{"X-Transmission-Session-Id": "T1"}},
	"sonarr": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v3/queue/status": `{"totalCount":2}`, "GET /api/v3/wanted/missing?pageSize=1": `{"totalRecords":8,"records":[{}]}`, "GET /api/v3/health": `[]`},
		want: []float64{2, 8, 0}, header: map[string]string{"X-Api-Key": secret}},
	"radarr": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v3/queue/status": `{"totalCount":2}`, "GET /api/v3/wanted/missing?pageSize=1": `{"totalRecords":8,"records":[{}]}`, "GET /api/v3/health": `[{"type":"warning"}]`},
		want: []float64{2, 8, 1}, header: map[string]string{"X-Api-Key": secret}},
	"prowlarr": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v1/indexer": `[{},{},{}]`, "GET /api/v1/health": `[]`},
		want: []float64{3, 0}, header: map[string]string{"X-Api-Key": secret}},
	"seerr": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v1/request/count": `{"total":9,"pending":1,"approved":2,"processing":3,"available":4}`},
		want: []float64{1, 2, 3, 4}, header: map[string]string{"X-Api-Key": secret}},
	"ntfy": {answers: map[string]string{"GET /v1/stats": `{"messages":1234,"messages_rate":0.5}`}, want: []float64{1234, 0.5}},
	"gotify": {keys: map[string]string{"key": secret}, answers: map[string]string{"GET /application": `[{},{}]`, "GET /message?limit=200": `{"paging":{"size":1},"messages":[{}]}`},
		want: []float64{2, 1}, header: map[string]string{"X-Gotify-Key": secret}},
	"traefik": {page: "/dashboard/", answers: map[string]string{"GET /api/overview": `{"http":{"routers":{"total":5,"warnings":0,"errors":1},"services":{"total":4,"warnings":0,"errors":0}}}`}, want: []float64{5, 4, 0, 1}},
	"caddy":   {answers: map[string]string{"GET /reverse_proxy/upstreams": `[{"address":"a:1","num_requests":3,"fails":0},{"address":"b:1","num_requests":1,"fails":2}]`}, want: []float64{2, 4, 2}},
	"npm": {page: "/nginx/proxy", inputs: map[string]string{"user": "a@b.c"}, keys: map[string]string{"password": secret}, answers: map[string]string{"POST /api/tokens": `{"token":"JWT","expires":"2030-01-01T00:00:00Z"}`, "GET /api/nginx/proxy-hosts": `[{"enabled":true},{"enabled":1},{"enabled":false}]`}, // #nosec G101 -- a recorded answer
		want: []float64{3, 2, 1}, header: map[string]string{"Authorization": "Bearer JWT"}},
	"proxmox": {inputs: map[string]string{"user": "root@pam!hearth"}, keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api2/json/cluster/resources": `{"data":[{"type":"qemu","status":"running"},{"type":"lxc","status":"stopped"},{"type":"node","status":"online","mem":4,"maxmem":16}]}`},
		want: []float64{1, 1, 25, 1}, header: map[string]string{"Authorization": "PVEAPIToken=root@pam!hearth=" + secret}},
	"truenas": {page: "/ui/dashboard", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/v2.0/alert/list": `[{"dismissed":false},{"dismissed":true}]`, "GET /api/v2.0/pool": `[{"healthy":true},{"healthy":false}]`},
		want: []float64{1, 2, 1}, header: map[string]string{"Authorization": "Bearer " + secret}},
	"audiobookshelf": {page: "/audiobookshelf/", keys: map[string]string{"key": secret}, answers: map[string]string{"GET /api/libraries": `{"libraries":[{},{}]}`, "GET /api/me/listening-stats": `{"totalTime":3600,"today":60}`},
		want: []float64{2, 3600, 60}, header: map[string]string{"Authorization": "Bearer " + secret}},
	"navidrome": {page: "/app/", inputs: map[string]string{"user": "ann"}, keys: map[string]string{"password": secret}, answers: map[string]string{"POST /auth/login": `{"token":"JWT","name":"ann"}`, "GET /api/album?_end=1&_start=0": `[{}]`, "GET /api/artist?_end=1&_start=0": `[{}]`, "GET /api/song?_end=1&_start=0": `[{}]`},
		want: []float64{42, 42, 42}, header: map[string]string{"X-Nd-Authorization": "Bearer JWT"}},
}

// fakeApp serves answers and keeps what it was asked.
type fakeApp struct {
	*httptest.Server
	mu   sync.Mutex
	seen []*http.Request
	body []string
}

func serveApp(t *testing.T, answers map[string]string) *fakeApp {
	f := &fakeApp{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.seen, f.body = append(f.seen, r), append(f.body, string(b))
		f.mu.Unlock()
		a, ok := answers[r.Method+" "+r.URL.RequestURI()]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/transmission/rpc") && r.Header.Get("X-Transmission-Session-Id") == "" {
			w.Header().Set("X-Transmission-Session-Id", "T1")
			w.WriteHeader(http.StatusConflict)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/auth/login") && r.Header.Get("Content-Type") != "application/json" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "abc", Path: "/", HttpOnly: true}) // #nosec G124 -- a stand-in for the app
		}
		w.Header().Set("X-Total-Count", "42")
		_, _ = io.WriteString(w, a)
	}))
	t.Cleanup(f.Close)
	return f
}

func runCard(t *testing.T, card Card, raw string, keys map[string]string) ([]CardValue, CardState, error) {
	t.Helper()
	b, _ := json.Marshal(card)
	c, err := ParseCard(b)
	if err != nil {
		t.Fatal(err)
	}
	app, err := c.app()
	if err != nil {
		t.Fatal(err)
	}
	run, st, err := newCardRun(newProber(NewDialer(0), nil), app, c, raw, "", keys)
	if err != nil {
		return nil, st, err
	}
	v, err := run.read(context.Background())
	return v, st, err
}

func TestEveryCard(t *testing.T) {
	apps, err := CardApps()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range apps {
		if a.Status != "" {
			continue
		}
		t.Run(a.ID, func(t *testing.T) {
			c, ok := recorded[a.ID]
			if !ok {
				t.Fatal("no recorded answer")
			}
			if a.ID == "plex" {
				c.page = "/web/"
			}
			f := serveApp(t, c.answers)
			got, _, err := runCard(t, Card{App: a.ID, Inputs: c.inputs}, f.URL+c.page, c.keys)
			if err != nil {
				for i, r := range f.seen {
					t.Log(r.Method, r.URL, f.body[i])
				}
				t.Fatal(err)
			}
			var nums []float64
			for _, v := range got {
				if v.None {
					t.Errorf("a number is missing: %+v", got)
				}
				nums = append(nums, v.N)
			}
			if !slices.Equal(nums, c.want) {
				t.Errorf("%v, want %v", nums, c.want)
			}
			last := f.seen[len(f.seen)-1]
			for k, v := range c.header {
				if last.Header.Get(k) != v {
					t.Errorf("%s: %q, want %q", k, last.Header.Get(k), v)
				}
			}
			for _, r := range f.seen {
				if strings.Contains(r.URL.String(), secret) {
					t.Error("the key is in the address", r.URL)
				}
				if r.Method != http.MethodGet && a.Login == nil && a.ID != "transmission" {
					t.Error("a card without a login sent a", r.Method)
				}
			}
		})
	}
	for id := range recorded {
		if !slices.ContainsFunc(apps, func(a *CardApp) bool { return a.ID == id }) {
			t.Error("no card for", id)
		}
	}
}

func TestCardFailures(t *testing.T) {
	var elsewhere int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/401":
			w.WriteHeader(401)
		case "/500":
			w.WriteHeader(500)
		case "/html":
			_, _ = io.WriteString(w, "<html>")
		case "/other":
			_, _ = io.WriteString(w, `{"y":1}`)
		case "/big":
			_, _ = w.Write(bytes.Repeat([]byte("[1,"), maxCardBody/2))
		case "/away":
			http.Redirect(w, r, other.URL+"/x", http.StatusFound)
		case "/slowbody":
			w.Header().Set("Content-Length", "10")
			_, _ = io.WriteString(w, "{")
		}
	}))
	defer srv.Close()
	for path, want := range map[string]string{"/401": cardRefused, "/500": cardStatus, "/html": cardNotJSON, "/other": cardNoField, "/big": cardTooBig, "/away": cardRedirect, "/slowbody": failTimeout} {
		_, _, err := runCard(t, Card{App: cardCustom, Path: path, Headers: []string{"X-Key"}, Fields: []CardField{{Label: "x", Path: "x"}}}, srv.URL, map[string]string{"X-Key": secret})
		if got, _ := reasonOf(err); err == nil || got != want {
			t.Errorf("%s: %v, want %s", path, err, want)
		}
	}
	if elsewhere != 0 {
		t.Error("the key went to another host")
	}
	if _, _, err := runCard(t, Card{App: "immich"}, srv.URL, nil); err == nil || err.Error() != cardNoKey {
		t.Error(err)
	}
	if _, _, err := runCard(t, Card{App: "ntfy"}, "http://127.0.0.1:1/", nil); err == nil || err.Error() != failRefused {
		t.Error(err)
	}
	// Hearth's own port and a cloud's metadata are never asked.
	for _, raw := range []string{"http://169.254.169.254/", "http://127.0.0.1:7777/"} {
		app, _ := (&Card{App: "ntfy"}).app()
		run, _, err := newCardRun(newProber(newFarm().dialer(), nil), app, &Card{App: "ntfy"}, raw, "", nil)
		if err == nil {
			_, err = run.read(context.Background())
		}
		if err == nil || err.Error() != failNotAllowed && err.Error() != cardNotLinked {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestParseCard(t *testing.T) {
	for _, bad := range []string{
		`{"app":"nothing"}`, `{"app":"immich","path":"/x"}`, `{"app":"immich","inputs":{"key":"typed in the wrong place"}}`,
		`{"app":"custom"}`, `{"app":"custom","path":"x","fields":[{"label":"a","path":"a"}]}`,
		`{"app":"custom","path":"/x","fields":[]}`, `{"app":"custom","path":"/x","fields":[{"label":"","path":"a"}]}`,
		`{"app":"custom","path":"/x","fields":[{"label":"a","path":"a..b"}]}`, `{"app":"custom","path":"/x","fields":[{"label":"a","path":"a","op":"eval"}]}`,
		`{"app":"custom","path":"/x","headers":["Host"],"fields":[{"label":"a","path":"a"}]}`, `{"app":"custom","path":"/x","headers":["a b"],"fields":[{"label":"a","path":"a"}]}`,
		`{"app":"custom","path":"/x","fields":[{"label":"a","path":"a","from":1}]}`, `{"app":"custom","path":"/x","every":1,"fields":[{"label":"a","path":"a"}]}`,
		`{"app":"ntfy","url":"http://a:b@c/"}`, `{"app":"ntfy","url":"file:///etc/passwd"}`, `{"app":"ntfy","more":1}`, `[]`, `{"app":"ntfy"} {}`,
	} {
		if c, err := ParseCard([]byte(bad)); err == nil {
			t.Errorf("%s: %+v", bad, c)
		}
	}
	for _, none := range []string{"", "null", `""`} {
		if c, err := ParseCard([]byte(none)); c != nil || err != nil {
			t.Error(none, c, err)
		}
	}
	if c, err := ParseCard([]byte(`{"app":"custom","path":"/x?a=1","headers":["x-api-key"],"fields":[{"label":"أ","path":"a","op":"count"}]}`)); err != nil || c.Headers[0] != "X-Api-Key" {
		t.Error(c, err)
	}
}

func FuzzCard(f *testing.F) {
	f.Add([]byte(`{"app":"custom","path":"/x","headers":["X-A"],"fields":[{"label":"a","path":"a[*].b","op":"sum"}]}`))
	f.Add([]byte(`{"app":"pihole","url":"http://nas.lan/admin","inputs":{}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := ParseCard(b)
		if err != nil || c == nil {
			return
		}
		again, _ := json.Marshal(c)
		if c2, err := ParseCard(again); err != nil || c2 == nil {
			t.Fatalf("%s is taken, %s is not: %v", b, again, err)
		}
		if c.App != cardContainer {
			if _, err := c.app(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestKeys(t *testing.T) {
	k := &Keys{Path: filepath.Join(t.TempDir(), "launcher-keys.json")}
	if err := k.Set(1, "http://nas:80", map[string]string{"key": secret, "other": "x"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(k.Path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode(), err)
	}
	k = &Keys{Path: k.Path} // as after a restart
	if names, origin := k.Names(1); !slices.Equal(names, []string{"key", "other"}) || origin != "http://nas:80" {
		t.Fatal(names, origin)
	}
	// Another address: what was typed for the old one is not carried over.
	if err := k.Set(1, "http://evil:80", map[string]string{"other": "y"}); err != nil {
		t.Fatal(err)
	}
	if names, _ := k.Names(1); !slices.Equal(names, []string{"other"}) {
		t.Fatal(names)
	}
	if k.Move(1, "http://nas2:80") != nil || k.Move(9, "http://nas2:80") == nil {
		t.Fatal("move")
	}
	if _, origin := k.Names(1); origin != "http://nas2:80" {
		t.Fatal(origin)
	}
	for _, bad := range []string{"a\nb", strings.Repeat("x", maxKeyLen+1), "\x00"} {
		if k.Set(1, "http://nas:80", map[string]string{"key": bad}) == nil {
			t.Errorf("%.10q is taken", bad)
		}
	}
	if err := k.Keep(map[int64]bool{2: true}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(k.Path); string(b) != "{}" {
		t.Errorf("%s", b)
	}
	var log bytes.Buffer
	slog.New(slog.NewJSONHandler(&log, nil)).Info("x", "ring", keyring{Origin: "o", Values: map[string]string{"key": secret}})
	if strings.Contains(log.String(), secret) {
		t.Error(log.String())
	}
	// A link in its place is not followed.
	target := filepath.Join(t.TempDir(), "x")
	_ = os.WriteFile(target, []byte(`{"1":{"origin":"o","values":{"key":"v"}}}`), 0o600)
	link := filepath.Join(t.TempDir(), "launcher-keys.json")
	_ = os.Symlink(target, link)
	if names, _ := (&Keys{Path: link}).Names(1); names != nil {
		t.Error("a link was read")
	}
}

type cardStore struct {
	Store
	mu    sync.Mutex
	tiles []store.Tile
}

func (s *cardStore) Tiles(context.Context) ([]store.Tile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.tiles), nil
}

func (s *cardStore) set(f func(t *store.Tile)) {
	s.mu.Lock()
	f(&s.tiles[0])
	s.mu.Unlock()
}

func TestCardsRound(t *testing.T) {
	broken := false
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if broken {
			w.WriteHeader(502)
			return
		}
		if r.Header.Get("X-Api-Key") != secret {
			w.WriteHeader(401)
			return
		}
		_, _ = io.WriteString(w, `{"photos":5,"videos":1,"usage":1,"usageByUser":[]}`)
	}))
	defer srv.Close()
	db := &cardStore{tiles: []store.Tile{{ID: 1, URLs: []string{srv.URL + "/"}, Card: json.RawMessage(`{"app":"immich"}`)}, {ID: 2, URLs: []string{srv.URL}, Card: json.RawMessage(`null`)}}}
	pub := &fakePub{subs: 1}
	keys := &Keys{Path: filepath.Join(t.TempDir(), "k.json")}
	c := NewCards(db, pub, keys, nil, NewDialer(0), nil)
	ctx := context.Background()
	c.round(ctx)
	if s := c.Snapshot(); len(s) != 1 || s[1].Reason != cardNoKey || asked != 0 {
		t.Fatalf("%+v %d", s, asked)
	}
	if err := keys.Set(1, Origin(srv.URL), map[string]string{"key": secret}); err != nil {
		t.Fatal(err)
	}
	c.Forget(1)
	c.round(ctx)
	if s := c.Snapshot()[1]; s.Reason != "" || len(s.Values) != 4 || s.Values[0].N != 5 || s.At == 0 || s.Plain {
		t.Fatalf("%+v", s)
	}
	c.round(ctx)
	if asked != 1 {
		t.Error("asked again before its time")
	}
	// It fails: the last numbers stay, with the reason.
	broken = true
	c.runs[1].due = time.Time{}
	c.round(ctx)
	if s := c.Snapshot()[1]; s.Reason != cardStatus || s.Code != 502 || s.Values[0].N != 5 || s.At == 0 {
		t.Fatalf("%+v", s)
	}
	// The service moved: its key is not sent to the new address.
	broken = false
	moved := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the key's new address was asked") }))
	defer moved.Close()
	db.set(func(t *store.Tile) { t.URLs = []string{moved.URL} })
	c.round(ctx)
	if s := c.Snapshot()[1]; s.Reason != cardMoved {
		t.Fatalf("%+v", s)
	}
	db.set(func(t *store.Tile) { t.Paused = true })
	c.round(ctx)
	if len(c.Snapshot()) != 0 {
		t.Error("a paused service keeps its card")
	}
	if _, ok := netip.ParseAddr("100.101.1.1"); ok != nil || !privateIP(netip.MustParseAddr("100.101.1.1")) || privateIP(netip.MustParseAddr("8.8.8.8")) {
		t.Error("private ranges")
	}
}

func TestShownMasksKeys(t *testing.T) {
	v, _ := parseAnswer([]byte(`{"you":"` + secret + `","deep":[{"u":"x?k=` + secret + `"}],"n":1}`))
	budget := maxShown
	b, _ := json.Marshal(shown(v, []string{secret}, &budget, 0))
	if strings.Contains(string(b), secret) || !strings.Contains(string(b), "•••") {
		t.Errorf("%s", b)
	}
	long, _ := parseAnswer([]byte("[" + strings.Repeat("1,", 5000) + "1]"))
	if l := shown(long, nil, &budget, 0).([]any); len(l) != shownList {
		t.Error(len(l))
	}
}

// fakePub counts what is published.
type fakePub struct {
	mu   sync.Mutex
	subs int
	sent []any
}

func (p *fakePub) Publish(_ string, data any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, data)
	return nil
}
func (p *fakePub) Subscribers(string) int       { return p.subs }
func (p *fakePub) Watch(string) <-chan struct{} { return make(chan struct{}) }
