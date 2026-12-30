package homepage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

type apiFixture struct {
	db *store.DB
	f  *farm
	do func(method, path, body string) *httptest.ResponseRecorder
}

func newAPI(t *testing.T) apiFixture {
	t.Helper()
	db, f := openDB(t), newFarm()
	c := farmChecker(f, CheckerConfig{DB: db, Pub: &hub{}}, nil)
	mux := http.NewServeMux()
	(&API{DB: db, Checker: c, Doctor: &Doctor{Checker: c}}).Register(mux)
	return apiFixture{db, f, func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1/launcher"+path, strings.NewReader(body)))
		return rec
	}}
}

func TestServicesAPI(t *testing.T) {
	x := newAPI(t)
	for _, bad := range []string{
		`{"name":"","url":"http://x/"}`, `{"name":"x","url":"javascript:alert(1)"}`, `{"name":"x","url":"http://x/","icon":"upload:` + strings.Repeat("a", 64) + `"}`,
		`{"name":"x","url":"http://x/","icon":"http://evil/x.png"}`, `{"name":"x","url":"http://x/","container":"../x"}`,
		`{"name":"x","url":"http://x/","admin":true}`, `{"name":"a\u0000b","url":"http://x/"}`, `{"name":"x","url":"http://x/","check_port":70000}`,
		`{"name":"x","url":"http://x/","more_urls":["file:///etc/passwd"]}`, `{"name":"x","url":"http://x/","more_urls":["http://a/","http://a/","http://a/","http://a/","http://a/"]}`,
		`{"name":"x","url":"http://x/","alias":"A b"}`, `{"name":"x","url":"http://x/","alias":"../x"}`, `{"name":"x","url":"http://x/","pin":10}`,
		`{"name":"x","url":"http://x/","tags":[""]}`, `{"name":"x","url":"http://x/","check_path":"x"}`, `{"name":"x","url":"http://x/","check_method":"POST"}`,
		`{"name":"x","url":"http://x/","check_codes":"1"}`, `{"name":"x","url":"http://x/","check_timeout":31}`, `{"name":"x","url":"http://x/","parent_id":99}`,
		`{"name":"x","url":"http://169.254.169.254/"}`,
	} {
		if rec := x.do("POST", "/services", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	rec := x.do("POST", "/icons", `<svg xmlns="http://www.w3.org/2000/svg" onload="x"><circle r="1"/></svg>`)
	var up struct{ Icon, Data string }
	_ = json.Unmarshal(rec.Body.Bytes(), &up)
	if rec.Code != http.StatusCreated || !strings.HasPrefix(up.Data, "data:image/svg+xml;base64,") {
		t.Fatalf("upload %d %s", rec.Code, rec.Body.String())
	}
	if rec := x.do("POST", "/icons", `<html>no</html>`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad upload %d", rec.Code)
	}
	if rec := x.do("POST", "/services", `{"name":" NAS ","url":"http://10.0.0.1:81/","icon":"`+up.Icon+`","pin":1}`); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := x.do("POST", "/services", `{"name":"Docs","url":"https://10.0.0.1/","icon":"builtin:book"}`); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Services []store.Tile
		Icons    map[string]string
		Hosts    []store.Host
	}
	read := func() {
		list.Services, list.Hosts, list.Icons = nil, nil, nil
		if err := json.Unmarshal(x.do("GET", "", "").Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if len(list.Services) != 2 || list.Services[0].Name != "NAS" || list.Services[0].Alias != "nas" || list.Icons[list.Services[0].Icon] == "" || len(list.Hosts) != 2 {
		t.Fatalf("%+v", list)
	}
	a, b, host := itoa(list.Services[0].ID), itoa(list.Services[1].ID), itoa(list.Hosts[1].ID)

	// What GET gives, PUT takes back.
	list.Services[1].Pin = 1
	body, _ := json.Marshal(list.Services[1])
	if rec := x.do("PUT", "/services/"+b, string(body)); rec.Code != http.StatusConflict {
		t.Errorf("the same digit twice: %d", rec.Code)
	}
	list.Services[1].Pin, list.Services[1].ParentID = 0, list.Services[0].ID
	body, _ = json.Marshal(list.Services[1])
	if rec := x.do("PUT", "/services/"+b, string(body)); rec.Code != http.StatusNoContent {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := x.do("PUT", "/services/"+a, `{"name":"NAS","url":"http://10.0.0.1:81/","parent_id":`+b+`}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a helper of its own helper: %d", rec.Code)
	}

	// One address changed on the host moves both.
	for _, bad := range []string{`{"name":"NAS","addresses":[]}`, `{"name":"NAS","addresses":["localhost"]}`, `{"name":"NAS","addresses":["http://x"]}`, `{"name":"","addresses":["a"]}`, `{"name":"NAS","addresses":["a","a"]}`, `{"name":"NAS","addresses":["a"],"self":true}`} {
		if rec := x.do("PUT", "/hosts/"+host, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
	if rec := x.do("PUT", "/hosts/"+host, `{"name":"NAS","addresses":["192.168.5.5"]}`); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	read()
	if list.Services[0].URL != "http://192.168.5.5:81/" || list.Services[1].URL != "https://192.168.5.5/" {
		t.Errorf("%+v", list.Services)
	}
	if rec := x.do("DELETE", "/hosts/"+host, ""); rec.Code != http.StatusConflict {
		t.Errorf("deleted a host in use: %d", rec.Code)
	}
	if rec := x.do("POST", "/hosts", `{"name":"NAS","addresses":["a.lan"]}`); rec.Code != http.StatusConflict {
		t.Errorf("%d", rec.Code)
	}

	// Only saved services open, by their short name.
	if rec := x.do("GET", "/open?alias=nas", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"url":"http://192.168.5.5:81/"`) {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
	for alias, want := range map[string]int{"other": 404, "": 400, "http://evil/": 400, "NAS": 400} {
		if rec := x.do("GET", "/open?alias="+alias, ""); rec.Code != want {
			t.Errorf("%q: %d", alias, rec.Code)
		}
	}

	if rec := x.do("PUT", "/services/"+a+"/certificate", `{"sha256":"zz"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("%d", rec.Code)
	}
	if rec := x.do("PUT", "/services/"+a+"/certificate", `{"sha256":"`+strings.Repeat("a", 64)+`"}`); rec.Code != http.StatusNoContent {
		t.Errorf("%d", rec.Code)
	}
	if rec := x.do("PUT", "/layout", `{"services":[{"id":`+b+`}]}`); rec.Code != http.StatusNoContent {
		t.Errorf("%d", rec.Code)
	}
	if read(); list.Services[0].Name != "Docs" {
		t.Errorf("%+v", list.Services)
	}
	if rec := x.do("POST", "/services/"+a+"/why", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"reason":"host_silent"`) {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := x.do("POST", "/services/999/why", ""); rec.Code != http.StatusNotFound {
		t.Errorf("%d", rec.Code)
	}
	if rec := x.do("DELETE", "/services/"+a, ""); rec.Code != http.StatusNoContent {
		t.Errorf("%d", rec.Code)
	}
	if rec := x.do("DELETE", "/services/"+a, ""); rec.Code != http.StatusNotFound {
		t.Errorf("%d", rec.Code)
	}
}

func TestLook(t *testing.T) {
	x := newAPI(t)
	page := func(title string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<html><title>" + title + "</title>"))
		}
	}
	x.f.names["nas.lan"] = []string{"10.0.0.5"}
	x.f.serve("10.0.0.5:80", plainServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.Host, ":80") || r.URL.Path == "/login" {
			page("Sign in | Jellyfin")(w, r)
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	x.f.serve("10.0.0.5:81", plainServer(t, page("Grafana")))
	x.f.serve("10.0.0.5:82", plainServer(t, page("  <img src=x onerror=alert(1)>&lt;b&gt;\u202e\n"+strings.Repeat("long ", 100))))
	x.f.serve("10.0.0.5:83", plainServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://evil.lan/", http.StatusFound)
	}))
	x.f.serve("10.0.0.5:84", plainServer(t, func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			if _, err := w.Write([]byte(strings.Repeat("<title", 1000))); err != nil {
				return
			}
		}
	}))
	self, cert := secureServer(t, certSpec{name: "nas.lan", end: time.Now().Add(60 * 24 * time.Hour)}, ok)
	x.f.serve("10.0.0.5:8443", self)
	if _, err := x.db.CreateHost(context.Background(), store.Host{Name: "NAS", Addresses: []string{"nas.lan"}}); err != nil {
		t.Fatal(err)
	}
	create(t, x.db, store.Tile{Name: "Mine", URL: "http://nas.lan:81/"})

	look := func(addr string) Found {
		t.Helper()
		b, _ := json.Marshal(map[string]string{"address": addr})
		start := time.Now()
		rec := x.do("POST", "/look", string(b))
		var f Found
		if err := json.Unmarshal(rec.Body.Bytes(), &f); err != nil || rec.Code != http.StatusOK || time.Since(start) > 8*time.Second {
			t.Fatalf("%s: %d %s", addr, rec.Code, rec.Body.String())
		}
		return f
	}
	if f := look("nas.lan"); f.URL != "http://nas.lan" || f.Name != "Jellyfin" || f.App != "jellyfin" || f.Icon != "builtin:film" || f.HostName != "NAS" || f.HostID == 0 || f.Status.State != StateUp || f.Existing != "" {
		t.Errorf("%+v", f)
	}
	if f := look("nas.lan:81"); f.Existing != "Mine" || f.Name != "Grafana" {
		t.Errorf("%+v", f)
	}
	if f := look("nas.lan:82"); len([]rune(f.Name)) > 80 || strings.Contains(f.Name, "\n") || f.App != "" {
		t.Errorf("%+v", f)
	}
	if f := look("nas.lan:83"); f.URL != "http://nas.lan:83" || f.Status.Redirect != "evil.lan" || f.Name != "nas.lan:83" {
		t.Errorf("%+v", f)
	}
	if f := look("nas.lan:84"); f.Status.State != StateUp {
		t.Errorf("%+v", f)
	}
	if f := look("nas.lan:8443"); f.URL != "https://nas.lan:8443" || f.CertSHA != fingerprint(cert) || f.Status.Reason != failCertTrust || f.CertFor != "nas.lan" {
		t.Errorf("%+v", f)
	}
	if f := look("10.0.0.9:3000"); f.URL != "http://10.0.0.9:3000" || !Bad(f.Status.State) || f.HostID != 0 || f.HostName != "10.0.0.9" {
		t.Errorf("%+v", f)
	}
	for _, d := range x.f.dials {
		if !strings.HasPrefix(d, "10.0.0.") {
			t.Errorf("connected to %s", d)
		}
	}
	for _, bad := range []string{"", "javascript:alert(1)", "169.254.169.254", "u:p@nas.lan", "file:///etc/passwd"} {
		b, _ := json.Marshal(map[string]string{"address": bad})
		if rec := x.do("POST", "/look", string(b)); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", bad, rec.Code)
		}
	}
}

func TestNeighbours(t *testing.T) {
	tiles := []store.Tile{{ID: 1, URL: "http://nas.lan:1/"}, {ID: 2, URL: "http://NAS.lan:2/"}, {ID: 3, URL: "http://nas.lan:3/"},
		{ID: 4, URL: "http://nas.lan:4/", Paused: true}, {ID: 5, URL: "http://nas.lan:5/"}, {ID: 6, URL: "http://other.lan/"}}
	states := map[int64]Status{1: {State: StateDown}, 2: {State: StateUp}, 3: {State: StateDown}, 4: {State: StateUp}, 6: {State: StateUp}}
	if up, all := neighbours(tiles[0], tiles, states); up != 1 || all != 2 {
		t.Errorf("%d of %d", up, all)
	}
	if _, all := neighbours(tiles[5], tiles, states); all != 0 {
		t.Error(all)
	}
}

// A tile says that its app has a newer image only while that very image runs.
func TestNewerImage(t *testing.T) {
	boxes := map[string]ContainerState{"web": {ImageID: "sha256:old"}, "db": {ImageID: "sha256:other"}}
	a := &API{Newer: func(context.Context) []string { return []string{"sha256:old", ""} },
		Containers: func(context.Context) (map[string]ContainerState, error) { return boxes, nil }}
	tiles := []store.Tile{{ID: 1, Container: "web"}, {ID: 2, Container: "db"}, {ID: 3}, {ID: 4, Container: "gone"}}
	if got := a.newer(t.Context(), tiles); len(got) != 1 || got[0] != 1 {
		t.Error(got)
	}
	boxes["web"] = ContainerState{ImageID: "sha256:new"}
	if got := a.newer(t.Context(), tiles); len(got) != 0 {
		t.Error("after the update", got)
	}
}
