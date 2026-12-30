//go:build realdocker

package homepage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
)

// room is the broker's own Docker code on a real Docker, without the socket
// and polkit in between. test/docker/inside.sh made what it finds.
type room map[string]broker.Method

func (r room) Call(ctx context.Context, method string, params, out any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	got, err := r[method].Handle(ctx, broker.Caller{}, b)
	if err != nil {
		return err
	}
	if b, err = json.Marshal(got); err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func TestRealDocker(t *testing.T) {
	ctx := context.Background()
	docker := room{}
	for _, m := range broker.DockerMethods(broker.NewDocker(broker.DockerSocket)) {
		docker[m.Name] = m
	}
	db := openDB(t)
	keys := &Keys{Path: filepath.Join(t.TempDir(), "keys.json")}
	cards := NewCards(db, &hub{watch: make(chan struct{})}, keys, NewChecker(CheckerConfig{DB: db}), NewDialer(0), quiet())
	a := &API{DB: db, Cards: cards, Import: &Importer{Docker: docker}}
	s := &Suggester{Docker: docker, Probe: HTTPProbe(nil)}
	mux := http.NewServeMux()
	a.Register(mux)
	mux.HandleFunc("GET /api/v1/launcher/new", a.HandleNew(s))
	mux.HandleFunc("GET /api/v1/launcher/suggestions", a.HandleSuggestions(s))
	var all strings.Builder // everything the API ever answered
	do := func(method, path, body string, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/launcher/"+path, strings.NewReader(body)))
		all.WriteString(w.Body.String())
		if w.Code >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}

	var v struct{ Suggestions []Suggestion }
	do("GET", "suggestions", "", &v)
	by := map[string]Suggestion{}
	for _, x := range v.Suggestions {
		t.Logf("%-10s %-10s %-24s %s", x.Source, x.Container, x.URL, x.Name)
		if x.Container != "" {
			by[x.Container] = x
		}
	}
	if x := by["shows"]; x.Source != "label" || x.Tool != "homepage" || x.Name != "My shows" || x.Group != "Media" || x.URL != "http://shows.lan:8989/" || x.Project != "tv" {
		t.Errorf("labelled: %+v", x)
	}
	if x := by["plain"]; x.Source != "container" || !strings.HasSuffix(x.URL, ":8088/") || x.Title != "A plain page" {
		t.Errorf("unlabelled: %+v", x)
	}
	for _, n := range []string{"db", "hidden", "loud"} {
		if x, ok := by[n]; ok {
			t.Errorf("%s should not be offered: %+v", n, x)
		}
	}

	// The dashboard's own folder.
	var found struct{ Found []foundDashboard }
	do("GET", "import", "", &found)
	if !strings.Contains(all.String(), `"container":"dash"`) {
		t.Fatalf("the dashboard was not found: %s", all.String())
	}
	var p importPlan
	do("POST", "import", `{"container":"dash"}`, &p)
	if len(p.Items) != 1 || p.Items[0].Name != "Films" || len(p.Items[0].KeyNames) != 1 {
		t.Errorf("%+v", p)
	}

	// Nothing so far saved a service.
	if tiles, err := db.Tiles(ctx); err != nil || len(tiles) != 0 {
		t.Fatalf("%v %+v", err, tiles)
	}
	do("POST", "import/"+p.ID, `{"items":[0]}`, nil)
	tiles, _ := db.Tiles(ctx)
	if len(tiles) != 1 || tiles[0].Card == nil {
		t.Fatalf("%+v", tiles)
	}

	// A container that comes later is one line, once.
	do("GET", "new", "", &v)
	if len(v.Suggestions) != 0 {
		t.Errorf("the first look is no news: %+v", v.Suggestions)
	}
	if err := os.WriteFile("/tmp/go-on", nil, 0o600); err != nil { //nolint:gosec // inside a throwaway container
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		do("GET", "new", "", &v)
		if len(v.Suggestions) > 0 {
			break
		}
		if i == 100 {
			t.Fatal("the new container never came")
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(v.Suggestions) != 1 || v.Suggestions[0].Container != "later" {
		t.Errorf("%+v", v.Suggestions)
	}
	do("POST", "seen", `{"containers":["later"]}`, nil)
	if do("GET", "new", "", &v); len(v.Suggestions) != 0 {
		t.Errorf("suggested again: %+v", v.Suggestions)
	}
	do("GET", "cards", "", nil)

	// The keys, one in a label and one in the file, are in no answer.
	b, _ := json.Marshal(tiles)
	if strings.Contains(all.String()+string(b), "SECRETVALUE") {
		t.Error("a key came out")
	}
	if n, _ := keys.Names(tiles[0].ID); len(n) != 1 {
		t.Error("the key of " + strconv.FormatInt(tiles[0].ID, 10) + " was not kept")
	}
}
