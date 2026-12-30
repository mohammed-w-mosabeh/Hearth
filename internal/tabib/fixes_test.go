package tabib

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd/fix"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// engineFixd answers the fix commands with the real engine on a made-up
// system, and the rest as fakeFixd.
type engineFixd struct {
	*fakeFixd
	e    *fix.Engine
	hold chan struct{} // when set, an apply waits for one receive
	last proto.VerifyFixArgs
}

type quietSystem struct{}

func (quietSystem) Start(context.Context, string) error { return nil }
func (quietSystem) Settle(context.Context) error        { return nil }

func (quietSystem) Candidate(context.Context, string) (string, error) {
	return "Debian", nil
}
func (quietSystem) Simulate(_ context.Context, _ string, p ...string) (install, remove []string, err error) {
	return p, nil, nil
}

func (f *engineFixd) Call(ctx context.Context, cmd string, args, result any) error {
	f.mu.Lock()
	down := f.down
	f.mu.Unlock()
	if down != "" {
		return proto.Errorf(down, "down")
	}
	var v any
	var err error
	switch a := args.(type) {
	case proto.ListRecipesArgs:
		v, err = f.e.Recipes(ctx)
	case proto.ListFixesArgs:
		v, err = f.e.Fixes(ctx)
	case proto.DryRunRecipeArgs:
		v, err = f.e.DryRun(ctx, a.ID)
	case proto.ApplyRecipeArgs:
		if f.hold != nil {
			<-f.hold
		}
		v, err = f.e.Apply(ctx, a.ID, a.Plan)
	case proto.RevertArgs:
		v, err = f.e.Revert(ctx, a.ID)
	case proto.VerifyFixArgs:
		f.last = a
		v, err = f.e.Verify(ctx, a.ID, a.Passed)
	default:
		return f.fakeFixd.Call(ctx, cmd, args, result)
	}
	if err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, result)
}

const fixRecipe = `{"id":"%id","version":1,"title":"T","symptom":{"probe":"%probe","finding":"%finding"},"risk":"system","takes":"now","steps":[%step],"verify_probe":"%probe","sources":["x"]}`

func newFixes(t *testing.T) (*Service, *engineFixd, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "usr/share/wireplumber"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "usr/share/wireplumber/wireplumber.conf"), []byte("wireplumber.profiles = {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	shipped := fstest.MapFS{}
	for _, r := range [][4]string{
		{"fix-touchpad", "touchpad", "touchpad_other_bus", `{"modprobe_option":{"module":"psmouse","options":"a=1"}}`},
		{"fix-mic", "microphone", "mic_quiet", `{"audio_config":{"match":{"node.name":"x"},"set":{"audio.rate":"48000"}}}`},
	} {
		shipped[r[0]+".json"] = &fstest.MapFile{Data: []byte(strings.NewReplacer("%id", r[0], "%probe", r[1], "%finding", r[2], "%step", r[3]).Replace(fixRecipe))}
	}
	f := &engineFixd{fakeFixd: newFixd(t), e: &fix.Engine{Root: root, State: t.TempDir(), Sys: quietSystem{}, Shipped: shipped,
		Probe: func(context.Context, string) (proto.RunProbeResult, error) {
			return proto.RunProbeResult{Status: proto.StatusPass}, nil
		}}}
	return &Service{Fixd: f, Store: newStore(t)}, f, root
}

// send makes one request and returns the status and the error code.
func send(t *testing.T, s *Service, method, path, body string) (int, string) {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return rec.Code, e.Code
}

func settle(t *testing.T, s *Service) FixesReply {
	t.Helper()
	for range 500 {
		var r FixesReply
		do(t, s, "GET", "/fixes", http.StatusOK, &r)
		if r.Going == nil {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still going")
	return FixesReply{}
}

func dryRun(t *testing.T, s *Service, id string) string {
	t.Helper()
	var d proto.DryRunRecipeResult
	do(t, s, "POST", "/recipes/"+id+"/dry-run", http.StatusOK, &d)
	if len(d.Changes) == 0 || d.Blocked != "" {
		t.Fatalf("%+v", d)
	}
	return d.Plan
}

func TestFixFlow(t *testing.T) {
	s, f, root := newFixes(t)
	r := settle(t, s)
	if !r.Available || len(r.Recipes) != 2 || r.Recipes[0].Needed != "unknown" || len(r.Fixes) != 0 {
		t.Fatalf("%+v", r)
	}
	plan := dryRun(t, s, "fix-touchpad")
	apply := `{"recipe":"fix-touchpad","plan":"` + plan + `"`
	if c, code := send(t, s, "POST", "/api/v1/tabib/fixes", apply+`}`); c != http.StatusConflict || code != "confirm" {
		t.Errorf("unconfirmed: %d %s", c, code)
	}
	f.hold = make(chan struct{})
	if c, _ := send(t, s, "POST", "/api/v1/tabib/fixes", apply+`,"confirm":true}`); c != http.StatusAccepted {
		t.Fatalf("apply: %d", c)
	}
	// One thing at a time, and the page still gets an answer.
	if c, code := send(t, s, "POST", "/api/v1/tabib/runs", ""); c != http.StatusConflict || code != "busy" {
		t.Errorf("a run beside a fix: %d %s", c, code)
	}
	if err := s.StartGuided(t.Context(), proto.ProbeMicrophone); !errors.Is(err, ErrBusy) {
		t.Errorf("a probe beside a fix: %v", err)
	}
	var mid FixesReply
	do(t, s, "GET", "/fixes", http.StatusOK, &mid)
	if mid.Available || mid.Going == nil || mid.Going.Op != OpApply || mid.Going.Recipe != "fix-touchpad" {
		t.Errorf("%+v", mid)
	}
	close(f.hold)
	r = settle(t, s)
	if len(r.Fixes) != 1 || r.Fixes[0].State != proto.FixVerified || r.Last == nil || r.Last.Error != "" || r.Last.Fix != 1 || r.Recipes[1].Fix != 1 {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "etc/modprobe.d/hearth-tabib-fix-touchpad.conf")); err != nil {
		t.Error(err)
	}
	// Twice is refused by the engine, and the page hears why.
	if c, _ := send(t, s, "POST", "/api/v1/tabib/fixes", apply+`,"confirm":true}`); c != http.StatusAccepted {
		t.Fatal(c)
	}
	if r = settle(t, s); r.Last.Error != "already_applied" {
		t.Errorf("%+v", r.Last)
	}
	if c, code := send(t, s, "POST", "/api/v1/tabib/fixes/1/revert", `{}`); c != http.StatusConflict || code != "confirm" {
		t.Errorf("unconfirmed undo: %d %s", c, code)
	}
	if c, _ := send(t, s, "POST", "/api/v1/tabib/fixes/1/revert", `{"confirm":true}`); c != http.StatusAccepted {
		t.Fatal(c)
	}
	if r = settle(t, s); r.Fixes[0].State != proto.FixReverted {
		t.Errorf("%+v", r.Fixes)
	}
	// The helper is away: the history is still there.
	f.mu.Lock()
	f.down = proto.CodeUnavailable
	f.mu.Unlock()
	if r = settle(t, s); r.Available || r.Unavailable != proto.CodeUnavailable || len(r.Fixes) != 1 {
		t.Errorf("%+v", r)
	}
}

func TestVerifyByTheUsersAnswer(t *testing.T) {
	s, f, _ := newFixes(t)
	restarts := 0
	s.RestartAudio = func(context.Context) error { restarts++; return nil }
	plan := dryRun(t, s, "fix-mic")
	if err := s.Apply(t.Context(), "fix-mic", plan); err != nil {
		t.Fatal(err)
	}
	r := settle(t, s)
	if r.Fixes[0].State != proto.FixApplied || restarts != 1 {
		t.Fatalf("%+v, %d restarts", r.Fixes, restarts)
	}
	path := "/api/v1/tabib/fixes/1/verify"
	if c, code := send(t, s, "POST", path, `{}`); c != http.StatusConflict || code != "check_first" {
		t.Errorf("no check yet: %d %s", c, code)
	}
	for _, c := range []struct {
		at     time.Time
		status string
		want   string // state after
	}{
		{time.Now().Add(-time.Hour), proto.StatusPass, ""}, // before the fix: proves nothing
		{time.Now().Add(time.Second), proto.StatusPartial, proto.FixApplied},
		{time.Now().Add(2 * time.Second), proto.StatusPass, proto.FixVerified},
	} {
		if err := s.Store.SaveGuided(t.Context(), Guided{Probe: proto.ProbeMicrophone, Status: c.status, At: stamp(c.at),
			Evidence: &proto.Evidence{Findings: []proto.Finding{}, Items: []proto.Item{}, Log: []string{}}}); err != nil {
			t.Fatal(err)
		}
		code, reason := send(t, s, "POST", path, `{}`)
		if c.want == "" {
			if reason != "check_first" {
				t.Errorf("an old check counted: %d %s", code, reason)
			}
			continue
		}
		if r = settle(t, s); r.Fixes[0].State != c.want {
			t.Errorf("%s: %+v", c.status, r.Fixes[0])
		}
	}
	if f.last.Passed == nil || !*f.last.Passed {
		t.Error("the answer was not passed on")
	}
}

func TestNeeded(t *testing.T) {
	ev := func(status string, f ...proto.Finding) Result {
		return Result{Status: status, Evidence: proto.Evidence{Findings: f}}
	}
	sy := proto.Symptom{Probe: "drivers", Finding: "firmware_missing", Package: "firmware-iwlwifi"}
	for _, c := range []struct {
		now  map[string]Result
		want string
	}{
		{nil, "unknown"},
		{map[string]Result{"drivers": ev(proto.StatusSkipped)}, "unknown"},
		{map[string]Result{"drivers": ev(proto.StatusPass)}, "no"},
		{map[string]Result{"drivers": ev(proto.StatusPartial, proto.Finding{Code: "firmware_missing", Package: "firmware-realtek"})}, "no"},
		{map[string]Result{"drivers": ev(proto.StatusPartial, proto.Finding{Code: "firmware_missing", Package: "firmware-iwlwifi"})}, "yes"},
	} {
		if got := needed(sy, c.now); got != c.want {
			t.Errorf("%+v: %s, want %s", c.now, got, c.want)
		}
	}
}

func TestFixRequestsAreChecked(t *testing.T) {
	s, _, _ := newFixes(t)
	plan := strings.Repeat("a", 64)
	for _, c := range []struct{ path, body string }{
		{"fixes", `{"recipe":"../x","plan":"` + plan + `","confirm":true}`},
		{"fixes", `{"recipe":"fix-mic","plan":"x","confirm":true}`},
		{"fixes", `{"recipe":"fix-mic","plan":"` + plan + `","confirm":true,"cmd":"x"}`},
		{"fixes/0/revert", `{"confirm":true}`},
		{"fixes/x/verify", `{}`},
		{"recipes/..x/dry-run", ``},
	} {
		if got, _ := send(t, s, "POST", "/api/v1/tabib/"+c.path, c.body); got != http.StatusBadRequest {
			t.Errorf("%s %s: %d", c.path, c.body, got)
		}
	}
	if got, _ := send(t, s, "POST", "/api/v1/tabib/fixes/9/verify", `{}`); got != http.StatusNotFound {
		t.Errorf("unknown fix: %d", got)
	}
	if err := s.Apply(t.Context(), "fix-mic", plan); err != nil {
		t.Fatal(err)
	}
	if r := settle(t, s); r.Last.Error != "plan_changed" || len(r.Fixes) != 0 {
		t.Errorf("%+v", r)
	}
}
