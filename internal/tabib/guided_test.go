package tabib

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// fakeBus plays logind and fprintd.
type fakeBus struct {
	calls   []string
	errs    map[string]string // method -> D-Bus error name
	fingers []string
	touches []string // results the reader reports once started
	set     func(name string, v uint32)
	sigs    chan *dbus.Signal
}

func (b *fakeBus) GetAll(context.Context, string, dbus.ObjectPath, string) (map[string]dbus.Variant, error) {
	return map[string]dbus.Variant{"Display": dbus.MakeVariant([]any{"2", dbus.ObjectPath("/org/freedesktop/login1/session/_32")})}, nil
}
func (b *fakeBus) Set(context.Context, string, dbus.ObjectPath, string, string, any) error {
	return nil
}
func (b *fakeBus) Watch(context.Context, ...dbus.MatchOption) (<-chan *dbus.Signal, error) {
	b.sigs = make(chan *dbus.Signal, 8)
	return b.sigs, nil
}
func (b *fakeBus) Call(_ context.Context, _ string, _ dbus.ObjectPath, method string, out []any, args ...any) error {
	m := method[strings.LastIndex(method, ".")+1:]
	b.calls = append(b.calls, m)
	if n := b.errs[m]; n != "" {
		return dbus.Error{Name: n}
	}
	switch m {
	case "SetBrightness":
		b.set(args[1].(string), args[2].(uint32))
	case "GetDefaultDevice":
		*out[0].(*dbus.ObjectPath) = "/net/reactivated/Fprint/Device/0"
	case "ListEnrolledFingers":
		*out[0].(*[]string) = b.fingers
	case "VerifyStart", "EnrollStart":
		sig := map[string]string{"VerifyStart": "VerifyStatus", "EnrollStart": "EnrollStatus"}[m]
		for _, r := range b.touches {
			b.sigs <- &dbus.Signal{Name: fprintIface + "." + sig, Body: []any{r, true}}
		}
		if b.touches == nil {
			close(b.sigs)
		}
	}
	return nil
}

func (b *fakeBus) open(context.Context) (dbusx.Bus, func(), error) { return b, func() {}, nil }

func outcome(status string, ev *proto.Evidence) string {
	out := status + ":"
	for _, f := range ev.Findings {
		out += " " + f.Code
	}
	return out
}

func TestFingerprintTouch(t *testing.T) {
	const e = fprint + ".Error."
	for _, c := range []struct {
		name, want, calls string
		bus               fakeBus
	}{
		{"match", "pass: fingerprint_match", "VerifyStart VerifyStop Release", fakeBus{fingers: []string{"left-thumb"}, touches: []string{"verify-retry-scan", "verify-match"}}},
		{"another finger", "pass: fingerprint_read", "VerifyStart VerifyStop Release", fakeBus{fingers: []string{"left-thumb"}, touches: []string{"verify-no-match"}}},
		{"nothing enrolled", "pass: fingerprint_read", "EnrollStart EnrollStop Release",
			fakeBus{errs: map[string]string{"ListEnrolledFingers": e + "NoEnrolledPrints"}, touches: []string{"enroll-stage-passed"}}},
		{"one stage", "pass: fingerprint_read", "EnrollStart EnrollStop DeleteEnrolledFinger EnrollStop Release", fakeBus{touches: []string{"enroll-completed"}}},
		{"no touch", "fail: fingerprint_no_touch", "VerifyStart VerifyStop Release", fakeBus{fingers: []string{"x"}}},
		{"broken", "fail: fingerprint_error", "VerifyStart VerifyStop Release", fakeBus{fingers: []string{"x"}, touches: []string{"verify-disconnected"}}},
		{"password refused", "skipped: fingerprint_not_allowed", "EnrollStart Release", fakeBus{errs: map[string]string{"EnrollStart": e + "PermissionDenied"}}},
		{"in use", "skipped: fingerprint_busy", "", fakeBus{errs: map[string]string{"Claim": e + "AlreadyInUse"}}},
		{"no reader", "skipped: fprintd_no_reader", "", fakeBus{errs: map[string]string{"GetDefaultDevice": e + "NoSuchDevice"}}},
		{"no service", "skipped: fprintd_missing", "", fakeBus{errs: map[string]string{"GetDefaultDevice": "org.freedesktop.DBus.Error.ServiceUnknown"}}},
	} {
		ev := newEvidence()
		Local{System: c.bus.open}.fingerprint(context.Background(), ev)
		if got := outcome(ev.status(), &ev.Evidence); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		_, after, _ := strings.Cut(strings.Join(c.bus.calls, " "), "Claim")
		if strings.TrimSpace(after) != c.calls {
			t.Errorf("%s: called %q, want %q", c.name, after, c.calls)
		}
	}
}

func TestBrightnessSet(t *testing.T) {
	for _, c := range []struct {
		name   string
		follow bool // actual_brightness follows
		accept bool
		errs   map[string]string
		want   string
	}{
		{"works", true, true, nil, "needs_user: brightness_changed"},
		{"the panel ignores it", false, true, nil, "fail: brightness_no_effect"},
		{"the driver ignores it", false, false, nil, "fail: brightness_ignored"},
		{"refused", false, false, map[string]string{"SetBrightness": "org.freedesktop.DBus.Error.AccessDenied"}, "fail: brightness_refused"},
	} {
		root := t.TempDir()
		dir := filepath.Join(root, "sys/class/backlight/intel_backlight")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		put := func(n, v string) {
			if err := os.WriteFile(filepath.Join(dir, n), []byte(v+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		put("max_brightness", "900")
		put("brightness", "600")
		put("actual_brightness", "600")
		var sets []uint32
		bus := &fakeBus{errs: c.errs, set: func(_ string, v uint32) {
			sets = append(sets, v)
			if c.accept {
				put("brightness", dbusNum(v))
			}
			if c.follow {
				put("actual_brightness", dbusNum(v))
			}
		}}
		ev := newEvidence()
		Local{Root: root, System: bus.open}.brightness(context.Background(), ev)
		if got := outcome(ev.status(), &ev.Evidence); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if c.errs == nil && (len(sets) != 2 || sets[0] != 300 || sets[1] != 600) {
			t.Errorf("%s: set %v; the old value must come back", c.name, sets)
		}
	}
}

func dbusNum(v uint32) string { return strings.Trim(dbus.MakeVariant(v).String(), "@u ") }

func wav(samples []int16) []byte {
	b := append([]byte("RIFF\x00\x00\x00\x00WAVEfmt "), make([]byte, 20)...)
	b = append(b, "data\x00\x00\x00\x00"...) // no length, as after a stopped recording
	for _, s := range samples {
		b = binary.LittleEndian.AppendUint16(b, uint16(s)) // #nosec G115 -- two's complement
	}
	return b
}

func TestMicrophone(t *testing.T) {
	tone := func(amp, offset float64) []int16 {
		out := make([]int16, 3*micRate)
		for i := range out {
			out[i] = int16(offset + amp*math.Sin(float64(i)/8))
		}
		return out
	}
	click := tone(0, 0)
	click[100] = 30000
	for _, c := range []struct {
		name string
		b    []byte
		err  error
		want string
	}{
		{"voice", wav(tone(8000, 0)), context.DeadlineExceeded, "pass: mic_heard"},
		{"quiet", wav(tone(60, 0)), context.DeadlineExceeded, "partial: mic_quiet"},
		{"silent", wav(tone(0, 0)), context.DeadlineExceeded, "fail: mic_silent"},
		{"off zero", wav(tone(0, 900)), context.DeadlineExceeded, "fail: mic_silent"},
		{"a click at the start", wav(click), context.DeadlineExceeded, "fail: mic_silent"},
		{"no source", wav(nil), context.DeadlineExceeded, "fail: mic_no_data"},
		{"no file", nil, context.DeadlineExceeded, "fail: mic_no_data"},
		{"no program", nil, safeexec.ErrBinary, "skipped: mic_no_recorder"},
	} {
		tmp := t.TempDir()
		l := Local{TempDir: tmp, Command: func(_ context.Context, name string, args ...string) (safeexec.Result, error) {
			if name != "pw-record" {
				t.Errorf("ran %s", name)
			}
			if c.b != nil {
				if err := os.WriteFile(args[len(args)-1], c.b, 0o600); err != nil {
					t.Error(err)
				}
			}
			return safeexec.Result{}, c.err
		}}
		ev := newEvidence()
		l.microphone(context.Background(), ev)
		if got := outcome(ev.status(), &ev.Evidence); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if left, _ := os.ReadDir(tmp); len(left) != 0 {
			t.Errorf("%s: the recording was kept", c.name)
		}
	}
}

func post(t *testing.T, s *Service, path, body string) int {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/tabib/guided/"+path, strings.NewReader(body)))
	return w.Code
}

// guidedFixd answers guided probes with a picture.
type guidedFixd struct {
	calls chan string
	hold  chan struct{}
}

func (f *guidedFixd) Call(ctx context.Context, _ string, args, result any) error {
	p := args.(proto.RunProbeArgs).Probe
	f.calls <- p
	select {
	case <-f.hold:
	case <-ctx.Done():
		return ctx.Err()
	}
	if p == proto.ProbeSleep {
		return errors.New("gone")
	}
	*result.(*proto.RunProbeResult) = proto.RunProbeResult{Probe: p, Status: proto.StatusNeedsUser, Image: "cGljdHVyZQ==",
		Evidence: proto.Evidence{Items: []proto.Item{}, Log: []string{}, Findings: []proto.Finding{{Code: "camera_picture", Level: proto.LevelInfo}}}}
	return nil
}

func TestGuidedAPI(t *testing.T) {
	fx := &guidedFixd{calls: make(chan string, 4), hold: make(chan struct{})}
	s := &Service{Fixd: fx, Store: newStore(t)}
	defer s.Close()
	get := func() (r GuidedReply) { do(t, s, http.MethodGet, "/guided", http.StatusOK, &r); return r }
	at := func(r GuidedReply, probe string) Guided {
		for _, g := range r.Probes {
			if g.Probe == probe {
				return g
			}
		}
		t.Fatalf("no %s", probe)
		return Guided{}
	}
	idle := func() GuidedReply {
		for range 200 {
			if r := get(); r.Active == "" {
				return r
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("still going")
		return GuidedReply{}
	}
	if r := get(); len(r.Probes) != len(proto.GuidedProbes) || r.Active != "" || r.Probes[0].Status != "" {
		t.Fatalf("%+v", r)
	}
	for path, want := range map[string]int{"brightness": 404, "../x": 404, "sleep": 409} {
		if got := post(t, s, path, `{}`); got != want && got != http.StatusTemporaryRedirect && got != http.StatusMovedPermanently {
			t.Errorf("%s: %d", path, got)
		}
	}
	if got := post(t, s, "camera_frame", `{"x":1}`); got != http.StatusBadRequest {
		t.Errorf("unknown field: %d", got)
	}
	if got := post(t, s, "camera_frame", `{}`); got != http.StatusAccepted {
		t.Fatal(got)
	}
	<-fx.calls
	if get().Active != "camera_frame" || post(t, s, "touchpad_use", `{}`) != http.StatusConflict {
		t.Error("a second probe started")
	}
	if _, err := s.Start(context.Background()); !errors.Is(err, ErrBusy) {
		t.Errorf("a run started: %v", err)
	}
	fx.hold <- struct{}{}
	r := idle()
	if r.Image == "" || at(r, "camera_frame").Status != proto.StatusNeedsUser {
		t.Fatalf("%+v", r)
	}
	var stored int
	if err := s.Store.DB.QueryRow(`SELECT count(*) FROM tabib_guided WHERE evidence LIKE '%cGljdHVy%'`).Scan(&stored); err != nil || stored != 0 {
		t.Errorf("the picture was stored: %d %v", stored, err)
	}
	if got := post(t, s, "camera_frame/answer", `{}`); got != http.StatusBadRequest {
		t.Error(got)
	}
	if got := post(t, s, "camera_frame/answer", `{"works":false}`); got != http.StatusNoContent {
		t.Fatal(got)
	}
	r = get()
	if g := at(r, "camera_frame"); r.Image != "" || outcome(g.Status, g.Evidence) != "fail: user_denied camera_picture" {
		t.Errorf("%+v", g)
	}
	if got := post(t, s, "camera_frame/answer", `{"works":true}`); got != http.StatusNotFound {
		t.Errorf("answered twice: %d", got)
	}

	if got := post(t, s, "sleep", `{"confirm":true}`); got != http.StatusAccepted {
		t.Fatal(got)
	}
	fx.hold <- struct{}{}
	r = idle()
	if g := at(r, "sleep"); outcome(g.Status, g.Evidence) != "skipped: probe_not_run" {
		t.Errorf("%+v", g)
	}
	// Close must not wait for a probe that waits for the user.
	if got := post(t, s, "camera_frame", `{}`); got != http.StatusAccepted {
		t.Fatal(got)
	}
	start := time.Now()
	s.Close()
	if time.Since(start) > 2*time.Second {
		t.Error("Close waited")
	}
}

// TestLiveMicrophone records with the real pw-record where PipeWire runs.
func TestLiveMicrophone(t *testing.T) {
	if _, err := os.Stat(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "pipewire-0")); err != nil || os.Getenv("XDG_RUNTIME_DIR") == "" || os.Getenv("HEARTH_LIVE") == "" { // #nosec G703 -- the developer's own runtime folder
		t.Skip("set HEARTH_LIVE=1 where PipeWire runs")
	}
	ev := newEvidence()
	Local{Command: safeexec.Run}.microphone(context.Background(), ev)
	t.Logf("live: %s %+v", outcome(ev.status(), &ev.Evidence), ev.Items)
	if ev.skip {
		t.Error("pw-record did not run")
	}
}
