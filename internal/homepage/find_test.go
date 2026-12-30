package homepage

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

const labelled = `[
 {"Names":["/homarr"],"State":"running","Image":"nginx","Labels":{"homarr.name":"Films","homarr.href":"https://films.lan/","homarr.icon":"di:jellyfin"}},
 {"Names":["/half"],"State":"running","Image":"nginx","Labels":{"homarr.name":"Half"},"Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":8101,"Type":"tcp"}]},
 {"Names":["/hp"],"State":"running","Image":"nginx","Labels":{"homepage.name":"Shelf","homepage.href":"http://10.0.0.2/","homepage.group":"Media","homepage.description":"Books","homepage.widget.key":"LABELSECRET","com.docker.compose.project":"media"}},
 {"Names":["/both"],"State":"running","Image":"nginx","Labels":{"homepage.name":"No","hearth.name":"Yes","hearth.href":"http://10.0.0.3/"}},
 {"Names":["/hid"],"State":"running","Image":"nginx","Labels":{"hearth.hide":"true"},"Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":8102,"Type":"tcp"}]},
 {"Names":["/db"],"State":"running","Image":"docker.io/library/postgres:16-alpine","Ports":[{"IP":"127.0.0.1","PrivatePort":9999,"PublicPort":8103,"Type":"tcp"}]},
 {"Names":["/gl"],"State":"running","Image":"nginx","Labels":{"glance.name":"Photos","glance.url":"http://10.0.0.4/","glance.id":"photos"}},
 {"Names":["/kid"],"State":"running","Image":"nginx","Labels":{"glance.parent":"photos","glance.url":"http://10.0.0.5/","glance.name":"Worker"}},
 {"Names":["/evil"],"State":"running","Image":"nginx","Labels":{"hearth.href":"javascript:alert(1)","hearth.name":"<img src=x onerror=alert(1)>"},"Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":8104,"Type":"tcp"}]},
 {"Names":["/plain"],"State":"running","Image":"gitea/gitea:1","Ports":[{"IP":"0.0.0.0","PrivatePort":3000,"PublicPort":8105,"Type":"tcp"},{"IP":"0.0.0.0","PrivatePort":22,"PublicPort":2222,"Type":"tcp"}],"Labels":{"org.x":"LABELSECRET"}}
]`

func TestLabels(t *testing.T) {
	s := &Suggester{Docker: dockerList(labelled), ProcRoot: t.TempDir(), Probe: func(_ context.Context, u string) (bool, string) {
		if strings.Contains(u, "8103") || strings.Contains(u, "8102") || strings.Contains(u, "10.0.0") {
			t.Errorf("asked %s", u)
		}
		return true, "A page"
	}}
	got := s.Suggest(context.Background(), haveOf(nil))
	by := map[string]Suggestion{}
	for _, x := range got {
		by[x.Container] = x
	}
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), "LABELSECRET") || len(got) != 8 {
		t.Fatalf("%d: %s", len(got), b)
	}
	if x := by["homarr"]; x.Source != "label" || x.Tool != "homarr" || x.URL != "https://films.lan/" || x.IconName != "jellyfin" {
		t.Errorf("%+v", x)
	}
	if x := by["half"]; x.Source != "container" || x.Name != "half" || x.Port != 8101 {
		t.Errorf("%+v", x)
	}
	if x := by["hp"]; x.Group != "Media" || x.Project != "media" || x.Description != "Books" {
		t.Errorf("%+v", x)
	}
	if x := by["both"]; x.Name != "Yes" || x.Tool != "hearth" {
		t.Errorf("%+v", x)
	}
	if x := by["kid"]; x.Parent != "gl" {
		t.Errorf("%+v", x)
	}
	if x := by["evil"]; x.Source != "container" || x.URL != "http://127.0.0.1:8104/" {
		t.Errorf("%+v", x)
	}
	if x := by["plain"]; x.Port != 8105 {
		t.Errorf("%+v", x)
	}

	// What a service already opens is not suggested again.
	left := s.Suggest(context.Background(), haveOf([]store.Tile{{URLs: []string{"https://films.lan"}}, {Container: "plain"}, {URLs: []string{"http://localhost:8101/x"}}}))
	for _, x := range left {
		if x.Container == "homarr" || x.Container == "plain" || x.Container == "half" {
			t.Errorf("again: %+v", x)
		}
	}
}

func TestNewContainers(t *testing.T) {
	db := openDB(t)
	mux := http.NewServeMux()
	a := &API{DB: db}
	a.Register(mux)
	list := `[{"Names":["/old"],"State":"running","Image":"nginx","Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":81,"Type":"tcp"}]}]`
	s := &Suggester{Docker: dockerFunc(func() string { return list })}
	mux.HandleFunc("GET /new", a.HandleNew(s))
	ask := func() []Suggestion {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/new", nil))
		var v struct{ Suggestions []Suggestion }
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return v.Suggestions
	}
	if got := ask(); len(got) != 0 {
		t.Fatalf("the first look is no news: %+v", got)
	}
	list = strings.Replace(list, `[{`, `[{"Names":["/fresh"],"State":"running","Image":"nginx","Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":82,"Type":"tcp"}]},
		{"Names":["/pg"],"State":"running","Image":"postgres","Ports":[{"IP":"0.0.0.0","PrivatePort":5432,"PublicPort":83,"Type":"tcp"}]},{`, 1)
	for range 2 { // it stays until answered
		if got := ask(); len(got) != 1 || got[0].Container != "fresh" {
			t.Fatalf("%+v", got)
		}
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/launcher/seen", strings.NewReader(`{"containers":["fresh"]}`)))
	if w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := ask(); len(got) != 0 {
		t.Fatalf("suggested again: %+v", got)
	}
}

type dockerFunc func() string

func (d dockerFunc) Call(_ context.Context, _ string, _, out any) error {
	return json.Unmarshal([]byte(d()), out)
}

func TestPorts(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<title>Gitea: Git with a cup of tea</title>"))
	}))
	defer web.Close()
	tlsWeb := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }))
	defer tlsWeb.Close()
	tlsWeb.Config.ErrorLog = quietLog()
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	port := func(s *httptest.Server) int { return s.Listener.Addr().(*net.TCPAddr).Port }

	d := NewDialer(0)
	asked := ""
	d.Lookup = func(_ context.Context, h string) ([]netip.Addr, error) {
		asked = h
		switch h {
		case "public.example":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		case "mixed.example":
			return []netip.Addr{netip.MustParseAddr("10.0.0.2"), netip.MustParseAddr("93.184.216.34")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	p := &Ports{Dialer: d}
	got, err := p.look(context.Background(), "nas.lan", []int{port(web), closed, port(tlsWeb)})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if got[0].App != "gitea" || got[0].URL != "http://nas.lan:"+strconv.Itoa(port(web))+"/" || !strings.HasPrefix(got[1].URL, "https://") {
		t.Errorf("%+v", got)
	}
	for _, h := range []string{"public.example", "mixed.example", "8.8.8.8", "169.254.169.254", "10.0.0.0/24", "http://10.0.0.1", "", "2001:4860:4860::8888"} {
		if got, err := p.look(context.Background(), h, []int{port(web)}); err == nil {
			t.Errorf("%q (%s) was asked: %+v", h, asked, got)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.look(ctx, "nas.lan", triedPorts); err == nil {
		t.Error("a stopped look gave an answer")
	}

	mux := http.NewServeMux()
	a := &API{DB: openDB(t), Ports: p}
	a.Register(mux)
	ask := func() int {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/launcher/ports", strings.NewReader(`{"host":"8.8.8.8"}`)))
		return w.Code
	}
	if c := ask(); c != http.StatusBadRequest {
		t.Errorf("%d", c)
	}
	if c := ask(); c != http.StatusTooManyRequests { // at once again
		t.Errorf("%d", c)
	}
	p.last = time.Time{}
	p.mu.Lock()
	if c := ask(); c != http.StatusTooManyRequests { // another is running
		t.Errorf("%d", c)
	}
	p.mu.Unlock()
}

func TestImportApply(t *testing.T) {
	db := openDB(t)
	dir := t.TempDir()
	conf := filepath.Join(dir, "conf")
	_ = os.Mkdir(conf, 0o700)
	_ = os.WriteFile(filepath.Join(conf, "services.yaml"), []byte(homepageServices), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "outside.yaml"), []byte("- A: [{B: {href: 'http://10.9.9.9'}}]"), 0o600)
	_ = os.Symlink(filepath.Join(dir, "outside.yaml"), filepath.Join(conf, "bookmarks.yaml"))
	docker := dockerList(`[{"Names":["/home"],"State":"running","Image":"ghcr.io/gethomepage/homepage:v1","Mounts":[{"Type":"bind","Source":` + strconv.Quote(conf) + `,"Destination":"/app/config"}]}]`)
	keys := &Keys{Path: filepath.Join(dir, "keys.json")}
	cards := NewCards(db, &hub{watch: make(chan struct{})}, keys, NewChecker(CheckerConfig{DB: db}), NewDialer(0), quiet())
	mux := http.NewServeMux()
	(&API{DB: db, Cards: cards, Import: &Importer{Docker: docker}}).Register(mux)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/launcher/"+path, strings.NewReader(body)))
		return w
	}
	if w := do("GET", "import", ""); !strings.Contains(w.Body.String(), `"container":"home"`) || strings.Contains(w.Body.String(), "bookmarks") || strings.Contains(w.Body.String(), dir) {
		t.Errorf("%s", w.Body)
	}
	w := do("POST", "import", `{"container":"home"}`)
	var p importPlan
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != 200 || strings.Contains(w.Body.String(), "SECRETVALUE") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if tiles, _ := db.Tiles(context.Background()); len(tiles) != 0 {
		t.Fatal("reading a file saved something")
	}
	pick := []int{}
	for i, it := range p.Items {
		if it.Name != "Hidden one" {
			pick = append(pick, i)
		}
	}
	body, _ := json.Marshal(map[string]any{"items": append(pick, 99, -1)})
	w = do("POST", "import/"+p.ID, string(body))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"added":4`) || !strings.Contains(w.Body.String(), `"failed":[]`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := do("POST", "import/"+p.ID, string(body)); w.Code != http.StatusConflict {
		t.Errorf("a plan was applied twice: %d", w.Code)
	}
	tiles, _ := db.Tiles(context.Background())
	for _, x := range tiles {
		names, origin := keys.Names(x.ID)
		switch x.Name {
		case "Jellyfin":
			if len(names) != 1 || origin != "http://nas.lan:8096" {
				t.Errorf("%v %q", names, origin)
			}
		case "Sonarr", "Unknown widget":
			if len(names) != 0 {
				t.Errorf("%s: %v", x.Name, names)
			}
		}
	}
	b, _ := json.Marshal(tiles)
	if len(tiles) != 4 || strings.Contains(string(b), "SECRETVALUE") {
		t.Errorf("%s", b)
	}
	raw, _, _ := db.Setting(context.Background(), store.LayoutKey)
	if !strings.Contains(string(raw), `"Downloads"`) || !strings.Contains(string(raw), `"parent":"Media"`) {
		t.Errorf("%s", raw)
	}
	// Read once more, all of them are known.
	w = do("POST", "import", `{"container":"home"}`)
	if n := strings.Count(w.Body.String(), `"exists":true`); n != 4 {
		t.Errorf("%d known: %s", n, w.Body)
	}
}
