package tabib

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/fixd"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "hearth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &Store{DB: db.DB}
}

// fakeFixd answers with the real probes over an example tree.
type fakeFixd struct {
	env  *fixd.Env
	gate chan struct{} // when set, each probe waits for one receive

	mu   sync.Mutex
	down string            // proto code for every call
	fail map[string]string // proto code per probe

	machine proto.GetMachineResult          // Kernel replaces the tree's
	results map[string]proto.RunProbeResult // instead of the tree's
	fixes   []proto.Fix
	args    any // of the last call the tree does not answer
}

func (f *fakeFixd) set(probe string, r proto.RunProbeResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.results == nil {
		f.results = map[string]proto.RunProbeResult{}
	}
	f.results[probe] = r
}

func (f *fakeFixd) lastArgs() any { f.mu.Lock(); defer f.mu.Unlock(); return f.args }

func newFixd(t *testing.T) *fakeFixd {
	t.Helper()
	r, err := sysroot.Open("../helper/fixd/testdata/sysroots/example-laptop-broken")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return &fakeFixd{env: &fixd.Env{Root: r, Sources: fixd.Tree{Root: r}}}
}

func (f *fakeFixd) Call(ctx context.Context, cmd string, args, result any) error {
	f.mu.Lock()
	down, fail, kernel, results := f.down, f.fail, f.machine.Kernel, maps.Clone(f.results)
	f.mu.Unlock()
	if down != "" {
		return proto.Errorf(down, "down")
	}
	switch cmd {
	case "GetMachine":
		m := fixd.Machine(f.env.Root, []byte("test"))
		if kernel != "" {
			m.Kernel = kernel
		}
		*result.(*proto.GetMachineResult) = m
		return nil
	case "ListFixes":
		f.mu.Lock()
		result.(*proto.ListFixesResult).Fixes = f.fixes
		f.mu.Unlock()
		return nil
	case "StartKernelOnce":
		f.mu.Lock()
		f.args = args
		f.mu.Unlock()
		return nil
	case "RunProbe":
		if f.gate != nil {
			select {
			case <-f.gate:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		key := args.(proto.RunProbeArgs).Probe
		if c := fail[key]; c != "" {
			return proto.Errorf(c, "failed")
		}
		if r, ok := results[key]; ok {
			*result.(*proto.RunProbeResult) = r
			return nil
		}
		res, err := fixd.RunProbe(ctx, f.env, key)
		*result.(*proto.RunProbeResult) = res
		return err
	}
	return proto.Errorf(proto.CodeUnknownCmd, "%s", cmd)
}

type hub struct {
	mu   sync.Mutex
	runs []Run
}

func (h *hub) Publish(topic string, data any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.runs = append(h.runs, data.(map[string]any)["run"].(Run))
	return nil
}

func do(t *testing.T, s *Service, method, path string, want int, v any) {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, "/api/v1/tabib"+path, nil))
	if w.Code != want {
		t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, want, w.Body)
	}
	if v != nil {
		if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
			t.Fatal(err)
		}
	}
}

func wait(t *testing.T, s *Service, id int64) Run {
	t.Helper()
	for range 500 {
		r, err := s.Run(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if r.State != StateRunning {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the run did not end")
	return Run{}
}

func TestFullRun(t *testing.T) {
	f, h := newFixd(t), &hub{}
	f.fail = map[string]string{proto.ProbeBattery: proto.CodeTimeout}
	s := &Service{Fixd: f, Store: newStore(t), Pub: h}
	defer s.Close()
	var started Run
	do(t, s, "POST", "/runs", http.StatusAccepted, &started)
	if started.ID == 0 || started.Kernel != "6.1.0-40-amd64" || !slices.Equal(started.Probes, proto.Probes) {
		t.Fatalf("%+v", started)
	}
	wait(t, s, started.ID)
	var r Run
	do(t, s, "GET", "/runs/"+strconv.FormatInt(started.ID, 10), http.StatusOK, &r)
	if r.State != StateFinished || r.FinishedAt == "" || len(r.Results) != len(proto.Probes) {
		t.Fatalf("%+v", r)
	}
	for i, res := range r.Results {
		if res.Probe != proto.Probes[i] || len(res.Evidence.Findings) == 0 {
			t.Errorf("result %d: %+v", i, res)
		}
	}
	// A probe that did not run is not a pass, and says why.
	b := r.Results[slices.Index(proto.Probes, proto.ProbeBattery)]
	if b.Status != proto.StatusSkipped || b.Evidence.Findings[0] != (proto.Finding{Code: "probe_not_run", Level: "warn", Subject: "timeout"}) {
		t.Errorf("%+v", b)
	}
	s.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.runs); n != len(proto.Probes)+1 || h.runs[0].State != StateRunning || h.runs[n-1].State != StateFinished {
		t.Errorf("%d updates", n)
	}
	var list struct{ Runs []Run }
	do(t, s, "GET", "/runs", http.StatusOK, &list)
	if len(list.Runs) != 1 || list.Runs[0].Counts["fail"] != r.Counts["fail"] || list.Runs[0].Counts["fail"] == 0 || list.Runs[0].Results != nil {
		t.Errorf("%+v", list.Runs)
	}
	var refs int
	if err := s.Store.DB.QueryRowContext(context.Background(), `SELECT count(*) FROM tabib_results WHERE log_ref = 'journal:kernel'`).Scan(&refs); err != nil || refs == 0 {
		t.Errorf("log_ref: %d %v", refs, err)
	}
}

func TestOneRunAtATimeAndInterrupted(t *testing.T) {
	f := newFixd(t)
	f.gate = make(chan struct{})
	s := &Service{Fixd: f, Store: newStore(t)}
	var r Run
	do(t, s, "POST", "/runs", http.StatusAccepted, &r)
	if r.State != StateRunning {
		t.Errorf("state %s", r.State)
	}
	do(t, s, "POST", "/runs", http.StatusConflict, nil)
	f.gate <- struct{}{}
	s.Close()
	got, err := s.Run(context.Background(), r.ID)
	if err != nil || got.State != StateInterrupted || got.FinishedAt != "" {
		t.Errorf("%+v %v", got, err)
	}
	do(t, s, "POST", "/runs", http.StatusConflict, nil) // closing: no new run
}

func TestHelperAway(t *testing.T) {
	f := newFixd(t)
	s := &Service{Fixd: f, Store: newStore(t)}
	defer s.Close()
	var m MachineReply
	f.down = proto.CodeUnavailable
	do(t, s, "GET", "/machine", http.StatusOK, &m)
	if m.Available || m.Unavailable != proto.CodeUnavailable || m.Machine != nil {
		t.Errorf("%+v", m)
	}
	do(t, s, "POST", "/runs", http.StatusServiceUnavailable, nil)
	f.mu.Lock()
	f.down = ""
	f.mu.Unlock()
	do(t, s, "GET", "/machine", http.StatusOK, &m)
	if !m.Available || m.Machine == nil || m.Machine.Machine.ProductName != "EX200" {
		t.Errorf("%+v", m)
	}
	// The failed start left nothing running.
	var r Run
	do(t, s, "POST", "/runs", http.StatusAccepted, &r)
	wait(t, s, r.ID)
	f.mu.Lock()
	f.down = proto.CodeNotPermitted
	f.mu.Unlock()
	m = MachineReply{}
	do(t, s, "GET", "/machine", http.StatusOK, &m)
	if m.Available || m.Unavailable != proto.CodeNotPermitted || m.Machine == nil || m.Machine.Machine.ProductName != "EX200" {
		t.Errorf("%+v", m)
	}
	var n int
	if err := s.Store.DB.QueryRowContext(context.Background(), `SELECT count(*) FROM tabib_machines`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d machines, %v", n, err)
	}
}

func TestBadRunIDs(t *testing.T) {
	s := &Service{Fixd: newFixd(t), Store: newStore(t)}
	for path, want := range map[string]int{"/runs/9": 404, "/runs/0": 400, "/runs/x": 400, "/runs/-1": 400} {
		do(t, s, "GET", path, want, nil)
	}
}

func TestOldRunsArePruned(t *testing.T) {
	st, ctx := newStore(t), context.Background()
	m, err := st.SaveMachine(ctx, proto.GetMachineResult{MachineHash: strings.Repeat("a", 64)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var first int64
	for i := range KeepRuns + 3 {
		id, err := st.NewRun(ctx, m, "k", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = id
			if err := st.SaveResult(ctx, id, Result{Probe: "camera", Status: "pass"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	var runs, results int
	if err := st.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM tabib_runs), (SELECT count(*) FROM tabib_results)`).Scan(&runs, &results); err != nil {
		t.Fatal(err)
	}
	if runs != KeepRuns || results != 0 {
		t.Errorf("%d runs, %d results", runs, results)
	}
	if _, err := st.Run(ctx, first); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
}
