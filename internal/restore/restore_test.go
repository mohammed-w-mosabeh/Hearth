package restore

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

type fake struct {
	calls  []string
	answer func(method, params string) (any, error)
}

func (f *fake) Call(_ context.Context, method string, params, out any) error {
	b, _ := json.Marshal(params)
	f.calls = append(f.calls, method+" "+string(b))
	v, err := f.answer(method, string(b))
	if err != nil || out == nil {
		return err
	}
	a, _ := json.Marshal(v)
	return json.Unmarshal(a, out)
}

func (f *fake) Audit(context.Context, store.AuditEntry) error { return nil }

const id = "20261223T100000Z-abcdef"

var hash = strings.Repeat("a", 64)

func service(t *testing.T, f *fake) (*Service, http.Handler) {
	t.Helper()
	s := New(Config{Broker: f, Log: slog.New(slog.DiscardHandler), DpkgLog: filepath.Join(t.TempDir(), "dpkg.log"), Proc: t.TempDir(),
		Metered: func(context.Context) bool { return false },
		Active:  func(_ context.Context, u string) bool { return u == "fine.service" },
		Plan: func(_ context.Context, op, target string) (actions.Plan, error) {
			return actions.Plan{Items: []actions.Item{{ID: "app:amd64"}, {ID: "not a package"}}}, nil
		}})
	mux := http.NewServeMux()
	s.Register(mux)
	reg := actions.NewRegistry(f)
	s.RegisterActions(reg)
	mux.HandleFunc("POST /act/{kind}/{action}", reg.Handle)
	return s, mux
}

func ask(h http.Handler, method, path, body string) (int, string) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w.Code, w.Body.String()
}

// An automation makes a light point without any question, and gets no other
// kind of point.
func TestMakeUnattended(t *testing.T) {
	f := &fake{answer: func(_, params string) (any, error) {
		if strings.Contains(params, `"ask"`) {
			return points.Result{Need: &points.Need{Packages: 9, Bytes: AskOver + 1}}, nil
		}
		return points.Result{ID: id, Not: 9}, nil
	}}
	s, _ := service(t, f)
	reg := actions.NewRegistry(f)
	s.RegisterActions(reg)
	res, err := reg.RunUnattended(context.Background(), "restore/make", actions.Request{Target: "light"}, "automation:1")
	if err != nil || res.Result.Done != 1 || len(f.calls) != 2 || !strings.Contains(f.calls[1], `"trigger":"manual"`) || !strings.Contains(f.calls[1], `"download":"no"`) {
		t.Errorf("%+v %v %v", res, err, f.calls)
	}
	f.calls = nil
	if _, err := reg.RunUnattended(context.Background(), "restore/make", actions.Request{Target: "full"}, "automation:1"); err == nil {
		t.Error("a full point needs the password")
	}
	if _, err := reg.RunUnattended(context.Background(), "restore/full-create", actions.Request{Target: "full"}, "automation:1"); !errors.Is(err, actions.ErrNeedsApproval) || len(f.calls) != 0 {
		t.Errorf("%v %v", err, f.calls)
	}
}

func TestCreateAsks(t *testing.T) {
	size := int64(AskOver)
	f := &fake{answer: func(_, params string) (any, error) {
		if strings.Contains(params, `"ask"`) {
			return points.Result{Need: &points.Need{Packages: 1, Bytes: size}}, nil
		}
		return points.Result{ID: id, Saved: 1}, nil
	}}
	s, _ := service(t, f)
	wish := Wish{Op: "update-all", Target: "all", Download: points.Ask}
	m, err := s.Create(context.Background(), wish)
	if err != nil || m.ID != id || len(f.calls) != 2 || !strings.Contains(f.calls[0], `"packages":["app:amd64"]`) {
		t.Errorf("%+v %v %v", m, err, f.calls)
	}
	size++
	if m, err = s.Create(context.Background(), wish); err != nil || m.ID != "" || m.Need == nil {
		t.Errorf("more than 200 MB without a question: %+v %v", m, err)
	}
	size = 1
	s.cfg.Metered = func(context.Context) bool { return true }
	if m, err = s.Create(context.Background(), wish); err != nil || m.ID != "" || !m.Metered {
		t.Errorf("a metered network without a question: %+v %v", m, err)
	}
	wish.Download = points.Yes
	if m, err = s.Create(context.Background(), wish); err != nil || m.ID != id {
		t.Errorf("%+v %v", m, err)
	}
}

func TestRequestsRefused(t *testing.T) {
	f := &fake{answer: func(string, string) (any, error) { return nil, errors.New("reached the broker") }}
	_, h := service(t, f)
	for _, c := range [][3]string{
		{"GET", "/api/v1/restore/points/x", ""}, {"GET", "/api/v1/restore/points/..%2Fx", ""},
		{"POST", "/api/v1/restore/points", `{"op":"remove","target":"app","download":"no"}`},
		{"POST", "/api/v1/restore/points", `{"op":"update","target":"a b","download":"no"}`},
		{"POST", "/api/v1/restore/points", `{"op":"update","target":"/x.deb","download":"no"}`},
		{"POST", "/api/v1/restore/points", `{"op":"update","target":"app","download":"later"}`},
		{"POST", "/api/v1/restore/points", `{"packages":["app"],"download":"no"}`},
		{"POST", "/api/v1/restore/points/" + id + "/preview", `{"include":["-x"]}`},
		{"POST", "/api/v1/restore/points/" + id + "/preview", `{"path":"/x"}`},
		{"POST", "/act/restore/rollback", `{"target":"x","params":{"hash":"` + hash + `","include":""},"preview":true}`},
		{"POST", "/act/restore/rollback", `{"target":"` + id + `","params":{"hash":"1","include":""},"preview":true}`},
		{"POST", "/act/restore/rollback", `{"target":"` + id + `","params":{"hash":"` + hash + `","include":"a;b"},"preview":true}`},
		{"POST", "/act/restore/rollback", `{"target":"` + id + `","params":{"hash":"` + hash + `","include":""}}`},
		{"POST", "/act/restore/delete", `{"target":"../x","preview":true}`},
		{"POST", "/act/restore/pin", `{"target":""}`},
		{"POST", "/act/restore/setup", `{"target":"light","params":{"hook":"yes","keep":"5"}}`},
		{"POST", "/act/restore/setup", `{"target":"light","params":{"hook":"true","keep":"1"}}`},
	} {
		if code, body := ask(h, c[0], c[1], c[2]); code < 400 || code >= 500 {
			t.Errorf("%s %s %s: %d %s", c[0], c[1], c[2], code, body)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("%v", f.calls)
	}
}

func TestRollbackAction(t *testing.T) {
	plan := points.Plan{Point: id, Hash: hash, Back: []points.Item{{Name: "app", Arch: "amd64", Now: "2", Then: "1"}}, Stay: []points.Item{{Name: "libc6", Arch: "amd64", Why: points.StayCore}}}
	out := points.Outcome{Done: true}
	f := &fake{answer: func(method, _ string) (any, error) {
		if method == "restore.preview" {
			return plan, nil
		}
		return out, nil
	}}
	_, h := service(t, f)
	req := `{"target":"` + id + `","params":{"hash":"` + hash + `","include":""}`
	token := func() string {
		code, body := ask(h, "POST", "/act/restore/rollback", req+`,"preview":true}`)
		var p actions.Plan
		var tok struct {
			Token string `json:"token"`
		}
		if code != 200 || json.Unmarshal([]byte(body), &p) != nil || json.Unmarshal([]byte(body), &tok) != nil || len(p.Items) != 1 || len(p.Blocked) != 1 || p.Blocked[0].Reason != "stays-core" {
			t.Fatalf("%d %s", code, body)
		}
		return tok.Token
	}
	if code, body := ask(h, "POST", "/act/restore/rollback", req+`,"token":"`+token()+`"}`); code != 200 || !strings.Contains(body, `"done":1`) {
		t.Errorf("%d %s", code, body)
	}
	out = points.Outcome{Error: "failed", Left: []string{"app:amd64"}, Lines: []string{"dpkg said no"}}
	if code, body := ask(h, "POST", "/act/restore/rollback", req+`,"token":"`+token()+`"}`); code != 500 || !strings.Contains(body, "app:amd64") {
		t.Errorf("%d %s", code, body)
	}
	plan.Hash = strings.Repeat("b", 64)
	if code, body := ask(h, "POST", "/act/restore/rollback", req+`,"preview":true}`); code != 409 {
		t.Errorf("another plan: %d %s", code, body)
	}
}

func TestFailures(t *testing.T) {
	for code, err := range map[int]error{403: broker.ErrNotMember, 503: broker.ErrUnavailable, 404: broker.Errorf(broker.CodeNotFound, "x"), 409: broker.Errorf(broker.CodeConflict, "x"), 500: errors.New("x")} {
		f := &fake{answer: func(string, string) (any, error) { return nil, err }}
		_, h := service(t, f)
		if got, _ := ask(h, "GET", "/api/v1/restore", ""); got != code {
			t.Errorf("%v: %d, want %d", err, got, code)
		}
	}
}

func brief(id string, ok bool) points.Brief {
	h := points.Health{OK: ok}
	if !ok {
		h.Trouble = []points.Trouble{{Kind: "failed", Unit: "web.service"}, {Kind: "failed", Unit: "fine.service"}, {Kind: "port", Unit: "x.service", Port: 80}}
	}
	return points.Brief{ID: id, After: &points.After{Time: time.Now().UnixMilli(), Health: h}}
}

func TestWatchTellsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		list := points.List{Points: []points.Brief{brief(id, true)}}
		f := &fake{answer: func(string, string) (any, error) { return list, nil }}
		s, _ := service(t, f)
		told := []string{}
		s.cfg.Notify = func(_ context.Context, summary, _ string) { told = append(told, summary) }
		touch := func() {
			if err := os.WriteFile(s.cfg.DpkgLog, []byte(strings.Repeat("x", len(f.calls)+1)), 0o600); err != nil {
				t.Error(err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		go s.Watch(ctx)
		time.Sleep(20 * time.Minute)
		if len(f.calls) != 2 { // one for each kind of point
			t.Errorf("%d questions while nothing happened", len(f.calls))
		}
		touch()
		list.Open = true
		time.Sleep(2 * time.Minute)
		if len(told) != 0 {
			t.Error("told before the look was over")
		}
		list = points.List{Points: []points.Brief{brief("20261223T110000Z-abcdef", false), brief(id, true)}}
		time.Sleep(20 * time.Minute)
		if !slices.Equal(told, []string{"2 services stopped working after an update: web.service, x.service"}) {
			t.Errorf("%q", told)
		}
		a := s.Attention(ctx)
		if a.Point == "" || len(a.Trouble) != 2 {
			t.Errorf("what works again is still named: %+v", a)
		}
		n := len(f.calls)
		time.Sleep(time.Hour)
		if len(f.calls) != n {
			t.Errorf("%d more questions while nothing happened", len(f.calls)-n)
		}
		time.Sleep(shownFor)
		if a := s.Attention(ctx); a.Point != "" {
			t.Error("still on Home after a week")
		}
		cancel()
	})
}
