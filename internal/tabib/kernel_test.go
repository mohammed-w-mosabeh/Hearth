package tabib

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

func finding(level, code string) proto.Evidence {
	return proto.Evidence{Findings: []proto.Finding{{Level: level, Code: code, Subject: "<b>x</b>"}}}
}

func TestCompare(t *testing.T) {
	before := Run{Results: []Result{
		{Probe: "camera", Status: "pass", Evidence: finding("info", "camera_found")},
		{Probe: "wireless", Status: "fail", Evidence: finding("fail", "wifi_missing")},
		{Probe: "touchpad", Status: "skipped"},
		{Probe: "battery", Status: "pass"},
	}}
	now := Run{Results: []Result{
		{Probe: "camera", Status: "fail", Evidence: finding("fail", "camera_missing")},
		{Probe: "wireless", Status: "fail", Evidence: finding("fail", "wifi_missing")}, // as before
		{Probe: "touchpad", Status: "fail", Evidence: finding("fail", "touchpad_missing")},
		{Probe: "battery", Status: "fail", Evidence: finding("fail", "battery_failing")},
		{Probe: "drivers", Status: "fail", Evidence: finding("fail", "firmware_missing")}, // new probe
	}}
	got := compare(before, now)
	if len(got) != 1 || got[0].Code != "camera_missing" || got[0].Probe != "camera" {
		t.Fatalf("%+v", got)
	}
}

// kernelRig is a service whose kernel release is a file.
func kernelRig(t *testing.T) (s *Service, f *fakeFixd, boot func(release string), told func() string) {
	root := t.TempDir()
	f = newFixd(t)
	s = &Service{Fixd: f, Store: newStore(t), Local: Local{Root: root}}
	var mu sync.Mutex
	said := []string{}
	s.Notify = func(_ context.Context, summary, _ string) { mu.Lock(); said = append(said, summary); mu.Unlock() }
	t.Cleanup(s.Close)
	put := func(name, content string) {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	boot = func(release string) {
		put("proc/sys/kernel/osrelease", release+"\n")
		put("boot/vmlinuz-"+release, "")
		f.mu.Lock()
		f.machine.Kernel = release
		f.mu.Unlock()
	}
	return s, f, boot, func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(said, "|") }
}

func soon(ctx context.Context, _ time.Duration) bool { return Sleep(ctx, time.Millisecond) }

func TestKernelWatch(t *testing.T) {
	s, f, boot, told := kernelRig(t)
	runs := func() int {
		r, err := s.Store.Runs(t.Context(), 100)
		if err != nil {
			t.Fatal(err)
		}
		return len(r)
	}
	boot("6.1")
	s.Watch(t.Context(), soon)
	if runs() != 1 || told() != "" {
		t.Fatalf("the first start: %d runs, said %q", runs(), told())
	}
	s.Watch(t.Context(), soon)
	if runs() != 1 {
		t.Fatal("the same kernel was looked at twice")
	}
	f.set("camera", proto.RunProbeResult{Probe: "camera", Status: proto.StatusFail, Evidence: finding("fail", "camera_missing")})
	boot("6.2")
	s.Watch(t.Context(), soon)
	if runs() != 2 || told() != "The new kernel has new problems" {
		t.Fatalf("%d runs, said %q", runs(), told())
	}
	k := getKernel(t, s)
	if k.Previous != "6.1" || !k.Installed || len(k.Worse) != 1 || k.Worse[0].Code != "camera_missing" {
		t.Fatalf("%+v", k)
	}
	if code, e := send(t, s, "POST", "/api/v1/tabib/kernel/previous", `{}`); code != http.StatusConflict || e != "confirm" {
		t.Fatalf("without a confirmation: %d %s", code, e)
	}
	if code, e := send(t, s, "POST", "/api/v1/tabib/kernel/previous", `{"confirm":true}`); code != http.StatusOK {
		t.Fatalf("%d %s", code, e)
	}
	if a, ok := f.lastArgs().(proto.StartKernelOnceArgs); !ok || a.Kernel != "6.1" {
		t.Fatalf("asked for %+v", f.lastArgs())
	}
	boot("6.1")
	if k := getKernel(t, s); len(k.Worse) != 0 {
		t.Fatal("the old kernel is blamed")
	}
	boot("6.2")
	if code, _ := send(t, s, "POST", "/api/v1/tabib/kernel/dismiss", `{}`); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if k := getKernel(t, s); len(k.Worse) != 0 {
		t.Fatal("dismissed, and still there")
	}
}

func getKernel(t *testing.T, s *Service) Kernel {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tabib/kernel", nil))
	var k Kernel
	if err := json.Unmarshal(rec.Body.Bytes(), &k); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return k
}

func TestTrialIsAnnounced(t *testing.T) {
	for _, c := range []struct {
		state    string
		rebooted bool
		want     string
	}{
		{proto.FixTrial, true, "A hardware fix is on trial"},
		{proto.FixTrial, false, ""}, // no restart yet
		{proto.FixFailed, true, "A hardware fix was not kept"},
	} {
		s, f, _, told := kernelRig(t)
		one := proto.Fix{ID: 1, Recipe: "x", Version: 1, Title: "T", State: proto.FixTrial}
		if err := s.Store.SaveFixes(t.Context(), []proto.Fix{one}); err != nil {
			t.Fatal(err)
		}
		one.State, one.Rebooted = c.state, c.rebooted
		f.mu.Lock()
		f.fixes = []proto.Fix{one}
		f.mu.Unlock()
		s.checkTrial(t.Context())
		if told() != c.want {
			t.Errorf("%s: said %q", c.state, told())
		}
	}
}
