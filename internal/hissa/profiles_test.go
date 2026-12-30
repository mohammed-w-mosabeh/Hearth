package hissa

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

func profileByName(t *testing.T, s *Store, name string) Profile {
	t.Helper()
	ps, err := s.Profiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no profile %q in %+v", name, ps)
	return Profile{}
}

func TestProfilesAPI(t *testing.T) {
	nd := &fakeNetd{}
	s, _ := newService(t, nd)
	ctx := context.Background()
	net, err := s.Store.SaveNetwork(ctx, proto.Network{Connected: true, NMUUID: uuid, Name: "Phone", Kind: "wifi"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	do := func(want int, method, path, body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1/hissa"+path, strings.NewReader(body)))
		if rec.Code != want {
			t.Fatalf("%s %s %s: %d %s", method, path, body, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}

	strict := profileByName(t, s.Store, "Hotspot strict")
	if strict.DefaultAction != proto.ActionBlock || strict.FailMode != proto.FailOpen || strict.Rules == nil {
		t.Fatalf("seeded profile %+v", strict)
	}
	if n, _ := s.Store.Network(ctx, net); n.ProfileID != 0 {
		t.Fatal("a network has a profile nobody chose")
	}
	sp := "/profiles/" + itoa(strict.ID)

	// A rule in a profile no network uses reaches nobody.
	do(200, "PUT", sp+"/rules", `{"key":"desktop:firefox","action":"allow"}`)
	do(200, "PUT", sp+"/rules", `{"key":"docker:pihole","action":"allow"}`)
	do(200, "PUT", sp+"/rules", `{"key":"docker:forwarded","action":"block"}`)
	if _, n := nd.lastProfile(); n != 0 {
		t.Fatalf("%d profiles sent for an unused profile", n)
	}

	// Chosen for a network: sent, with the container by id.
	if b := do(200, "PUT", "/networks/"+itoa(net), `{"profile_id":`+itoa(strict.ID)+`}`); !strings.Contains(b, `"applied":true`) || !strings.Contains(b, `"profile_id":`+itoa(strict.ID)) {
		t.Fatalf("network: %s", b)
	}
	got, _ := nd.lastProfile()
	if got.NMUUID != uuid || got.Profile.Name != "Hotspot strict" || got.Profile.DefaultAction != "block" || len(got.Profile.Rules) != 3 ||
		!slices.Contains(got.Profile.Rules, proto.Rule{Key: "docker:0123456789ab", Action: "allow"}) ||
		!slices.Contains(got.Profile.Rules, proto.Rule{Key: "docker:forwarded", Action: "block"}) {
		t.Fatalf("sent %+v", got)
	}

	do(200, "PUT", sp+"/rules", `{"key":"desktop:firefox","action":"default"}`)
	if got, _ := nd.lastProfile(); len(got.Profile.Rules) != 2 {
		t.Fatalf("after removing a rule: %+v", got)
	}
	do(200, "PUT", sp, `{"name":"Strict","default_action":"block","fail_mode":"closed"}`)
	if got, _ := nd.lastProfile(); got.Profile.Name != "Strict" || got.Profile.FailMode != proto.FailClosed || len(got.Profile.Rules) != 2 {
		t.Fatalf("after an edit: %+v", got)
	}

	for _, bad := range []string{
		`{}`, `{"name":"","default_action":"allow","fail_mode":"open"}`, `{"name":"a\nb","default_action":"allow","fail_mode":"open"}`,
		`{"name":"x","default_action":"drop","fail_mode":"open"}`, `{"name":"x","default_action":"allow","fail_mode":"maybe"}`,
		`{"name":"x","default_action":"allow","fail_mode":"open","rules":[]}`,
	} {
		do(400, "POST", "/profiles", bad)
	}
	for _, bad := range []string{`{"key":"desktop:a b","action":"allow"}`, `{"key":"desktop:a","action":"throttle"}`, `{"key":"desktop:a"}`} {
		do(400, "PUT", sp+"/rules", bad)
	}
	do(409, "POST", "/profiles", `{"name":"Travel","default_action":"allow","fail_mode":"open"}`)
	do(404, "PUT", "/profiles/999", `{"name":"x","default_action":"allow","fail_mode":"open"}`)
	do(404, "PUT", "/profiles/999/rules", `{"key":"desktop:a","action":"allow"}`)
	do(404, "DELETE", "/profiles/999", "")
	do(404, "PUT", "/networks/"+itoa(net), `{"profile_id":999}`)
	do(400, "PUT", "/networks/"+itoa(net), `{}`)
	do(201, "POST", "/profiles", `{"name":"  Café ","default_action":"allow","fail_mode":"open"}`)
	profileByName(t, s.Store, "Café")

	// netd down: saved, and the answer says it is not in force.
	nd.mu.Lock()
	nd.down = true
	nd.mu.Unlock()
	if b := do(200, "PUT", sp+"/rules", `{"key":"desktop:telegram","action":"allow"}`); !strings.Contains(b, `"applied":false`) {
		t.Fatalf("netd down: %s", b)
	}
	do(503, "POST", "/pause", "")
	nd.mu.Lock()
	nd.down = false
	nd.mu.Unlock()
	if b := do(200, "POST", "/pause", ""); !strings.Contains(b, `"paused":true`) {
		t.Fatalf("pause: %s", b)
	}
	if b := do(200, "POST", "/resume", ""); !strings.Contains(b, `"paused":false`) {
		t.Fatalf("resume: %s", b)
	}

	// Deleted: its network is left without one, and netd is told.
	do(200, "DELETE", sp, "")
	if got, _ := nd.lastProfile(); got.NMUUID != uuid || got.Profile.Name != "" || got.Profile.DefaultAction != "allow" {
		t.Fatalf("after delete: %+v", got)
	}
	if n, _ := s.Store.Network(ctx, net); n.ProfileID != 0 {
		t.Fatalf("network keeps a deleted profile: %+v", n)
	}
}

func TestRuleLimit(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	p := profileByName(t, s, "Travel")
	for i := range proto.MaxRules {
		if err := s.SetRule(ctx, p.ID, RuleUpdate{Key: "cmd:c" + itoa(int64(i)), Action: proto.ActionBlock}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetRule(ctx, p.ID, RuleUpdate{Key: "cmd:c0", Action: proto.ActionAllow}); err != nil {
		t.Fatalf("changing a rule of a full profile: %v", err)
	}
	if err := s.SetRule(ctx, p.ID, RuleUpdate{Key: "cmd:more", Action: proto.ActionBlock}); err == nil {
		t.Fatal("a rule over the limit accepted")
	}
}

// The profile is sent when its network becomes current, once per
// connection, and again when a container that a rule names starts.
func TestServiceSyncsProfile(t *testing.T) {
	nc, _ := json.Marshal(proto.NetworkChanged{Network: proto.Network{Connected: true, NMUUID: uuid, Name: "Phone", Kind: "wifi", Metered: true},
		State: proto.StateMetering, Profile: "Travel"})
	seen, _ := json.Marshal(proto.UnitSeen{Key: "docker:0123456789ab", Kind: "docker", Name: "x"})
	s, _ := newService(t, nil)
	nd := &fakeNetd{}
	s.Netd = nd
	ctx := context.Background()
	id, err := s.Store.SaveNetwork(ctx, proto.Network{Connected: true, NMUUID: uuid, Name: "Phone", Kind: "wifi"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := profileByName(t, s.Store, "Travel")
	if err := s.Store.SetNetworkProfile(ctx, id, p.ID); err != nil {
		t.Fatal(err)
	}
	s.handle("NetworkChanged", nc)
	s.handle("NetworkChanged", nc)
	if got, n := nd.lastProfile(); n != 1 || got.Profile.Name != "Travel" {
		t.Fatalf("%d sent, last %+v", n, got)
	}
	if ns, _ := s.Store.Network(ctx, id); ns.ProfileID != p.ID {
		t.Fatal("an event took the network's profile away")
	}
	s.handle("UnitSeen", seen)
	if _, n := nd.lastProfile(); n != 1 {
		t.Fatal("sent for a container without a rule")
	}
	if err := s.Store.SetRule(ctx, p.ID, RuleUpdate{Key: "docker:pihole", Action: proto.ActionBlock}); err != nil {
		t.Fatal(err)
	}
	s.handle("UnitSeen", seen)
	if got, n := nd.lastProfile(); n != 2 || got.Profile.Rules[0].Key != "docker:0123456789ab" {
		t.Fatalf("%d sent, last %+v", n, got)
	}
}
