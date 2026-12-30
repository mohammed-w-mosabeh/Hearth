package hissa_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/hissa"
	"github.com/mohammed-w-mosabeh/hearth/internal/modes"
	"github.com/mohammed-w-mosabeh/hearth/internal/profiles"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// netd takes profiles and, once let go, reports one metered network.
type netd struct {
	mu   sync.Mutex
	sent []proto.SetProfileArgs
	up   chan func(string, json.RawMessage)
}

func (n *netd) Subscribe(ctx context.Context, fn func(string, json.RawMessage)) error {
	fn("Subscribed", nil)
	n.up <- fn
	<-ctx.Done()
	return ctx.Err()
}

func (n *netd) Call(_ context.Context, cmd string, args, _ any) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if cmd == "SetProfile" {
		n.sent = append(n.sent, args.(proto.SetProfileArgs))
	}
	return nil
}

func (n *netd) last() proto.SetProfileArgs {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.sent) == 0 {
		return proto.SetProfileArgs{}
	}
	return n.sent[len(n.sent)-1]
}

type muxer struct{ *http.ServeMux }

func (m muxer) HandleFunc(p string, h func(http.ResponseWriter, *http.Request)) {
	m.ServeMux.HandleFunc(p, h)
}

// Gate 10 (docs/specs/hissa-tabib.md): a travel mode applies the strict
// profile, holds updates and pauses heavy containers in one switch, and
// switching it off puts all of it back.
func TestGate10TravelMode(t *testing.T) {
	const home, phone = "3f6d1c2a-8b4e-4f1a-9c3d-2e5f7a8b9c0d", "4f6d1c2a-8b4e-4f1a-9c3d-2e5f7a8b9c0d"
	ctx, cancel := context.WithCancel(context.Background())
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "hearth.db"))
	if err != nil {
		t.Fatal(err)
	}
	nd := &netd{up: make(chan func(string, json.RawMessage), 1)}
	svc := &hissa.Service{Netd: nd, Store: &hissa.Store{DB: db.DB}}
	done := make(chan struct{})
	go func() { defer close(done); svc.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done; _ = db.Close() })
	event := <-nd.up
	join := func(uuid string) {
		b, _ := json.Marshal(proto.NetworkChanged{Network: proto.Network{Connected: true, NMUUID: uuid, Name: "N", Kind: "wifi",
			Policy: proto.PolicyAlways, Metered: true}, State: proto.StateMetering})
		event("NetworkChanged", b)
	}
	join(home)
	ps, err := svc.Store.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids, strict := map[string]int64{}, ""
	for _, p := range ps {
		ids[p.Name] = p.ID
		if p.DefaultAction == proto.ActionBlock {
			strict = p.Name
		}
	}
	nets, _ := svc.Store.Networks(ctx)
	if err := svc.Store.SetNetworkProfile(ctx, nets[0].ID, ids["Home"]); err != nil {
		t.Fatal(err)
	}

	running := map[string]bool{"jellyfin": true}
	reg := actions.NewRegistry(db)
	svc.RegisterActions(reg)
	for _, do := range []string{"start", "stop"} {
		reg.Register(actions.Action{Kind: "container", Name: do, Risk: actions.Safe,
			Validate: func(actions.Request) error { return nil },
			Plan: func(_ context.Context, r actions.Request) (actions.Plan, error) {
				return actions.Plan{Items: []actions.Item{{ID: r.Target, Name: r.Target}}, Blocked: []actions.Blocked{}}, nil
			},
			Run: func(_ context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
				running[r.Target] = do == "start"
				return actions.Result{Done: 1, Failed: []actions.Blocked{}}, nil
			}})
	}
	m := profiles.New(profiles.Config{Store: db, Actions: reg,
		Active:   func(_ context.Context, it profiles.Item) (bool, error) { return running[it.Target], nil },
		Settings: modes.SessionSettings{Hissa: svc.ModeProfileName}})
	m.Register(reg)
	mux := http.NewServeMux()
	m.HandleRegister(muxer{mux})
	mux.HandleFunc("POST /api/v1/actions/{kind}/{action}", reg.Handle)
	post := func(path, body string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/"+path, strings.NewReader(body)))
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); w.Code != http.StatusOK || err != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return out
	}
	mode, err := modes.Parse("travel", []byte("name = \"Travel\"\n[session]\nhissa_profile = \""+strict+"\"\n"+
		"[[item]]\nkind = \"container\"\ntarget = \"jellyfin\"\ndo = \"stop\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"name": mode.Name, "items": mode.ActionItems(), "auto_game": false})
	id := post("profiles", string(b))["id"].(float64)
	target := `{"target":"` + strconv.FormatInt(int64(id), 10) + `"`
	token, _ := post("actions/profile/activate", target+`,"preview":true}`)["token"].(string)
	post("actions/profile/activate", target+`,"token":"`+token+`"}`)

	if a := nd.last(); a.NMUUID != home || a.Profile.Name != strict || a.Profile.DefaultAction != proto.ActionBlock || !a.Profile.DeferUpdates {
		t.Fatalf("netd has %+v", a)
	}
	if running["jellyfin"] {
		t.Fatal("the container still runs")
	}
	// A network joined meanwhile gets it too, and its own afterwards.
	join(phone)
	if a := nd.last(); a.NMUUID != phone || a.Profile.Name != strict {
		t.Fatalf("netd has %+v", a)
	}
	// A watched network is not metered, so the mode leaves its profile alone.
	b, _ = json.Marshal(proto.NetworkChanged{Network: proto.Network{Connected: true, NMUUID: home, Name: "N", Kind: "wifi",
		Policy: proto.PolicyWatch, Active: true}, State: proto.StateMetering})
	join(phone)
	event("NetworkChanged", b)
	if a := nd.last(); a.NMUUID != home || a.Profile.Name != "Home" {
		t.Fatalf("a watched network has %+v", a)
	}
	if st := svc.Status(ctx); st.ModeProfile != "" {
		t.Fatalf("status names the mode's profile: %+v", st)
	}
	join(home)
	join(phone)
	nd.mu.Lock()
	nd.sent = nil
	nd.mu.Unlock()

	post("actions/profile/deactivate", target+"}")
	got := map[string]string{}
	nd.mu.Lock()
	for _, a := range nd.sent {
		got[a.NMUUID] = a.Profile.Name
	}
	nd.mu.Unlock()
	if len(got) != 2 || got[home] != "Home" || got[phone] != "" {
		t.Fatalf("sent back: %v", got)
	}
	if !running["jellyfin"] {
		t.Fatal("the container was not started again")
	}
	if name, err := svc.ModeProfileName(ctx); name != "" || err != nil {
		t.Fatalf("still set: %q %v", name, err)
	}
}
