package automations

import (
	"context"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/automations/spec"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

func TestServiceTrigger(t *testing.T) {
	g := newEngineRig(t)
	then := func(target string) string {
		return `"then":[{"step":"action","action":"power/profile","target":"` + target + `"}],"options":{"cooldown_s":60,"max_per_hour":60}}`
	}
	g.add("down", `{"trigger":{"kind":"service","state":"down","target":"مكتبة"},`+then("down"))
	g.add("back", `{"trigger":{"kind":"service","state":"back"},`+then("back"))
	step := func(v map[string]float64, want string) {
		t.Helper()
		g.now = g.now.Add(2 * time.Minute)
		g.observe("service.down", v)
		if got := g.ranList(); got != want {
			t.Fatalf("ran %q, want %q", got, want)
		}
	}
	step(map[string]float64{"مكتبة": 0, "Other": 0}, "")
	step(map[string]float64{"مكتبة": 0, "Other": 1}, "")
	step(map[string]float64{"مكتبة": 1, "Other": 1}, "power/profile down")
	step(map[string]float64{"مكتبة": 1, "Other": 1}, "power/profile down")
	step(map[string]float64{"مكتبة": 0, "Other": 1}, "power/profile down,power/profile back")
	// A service that is deleted or paused did not come back.
	step(map[string]float64{"مكتبة": 0}, "power/profile down,power/profile back")
}

func TestServiceSpec(t *testing.T) {
	const rest = `"then":[{"step":"wait","seconds":1}],"options":{"cooldown_s":60,"max_per_hour":1}}`
	for raw, ok := range map[string]bool{
		`{"kind":"service","state":"down"}`:                             true,
		`{"kind":"service","state":"back","target":"My NAS – منزل"}`:    true,
		`{"kind":"service","state":"up"}`:                               false,
		`{"kind":"service"}`:                                            false,
		`{"kind":"service","state":"down","target":"a\u0007"}`:          false,
		`{"kind":"service","state":"down","url":"http://169.254.1.1/"}`: false,
		`{"kind":"service","state":"down","minutes":3}`:                 false,
	} {
		if _, err := spec.Parse([]byte(`{"trigger":` + raw + `,` + rest)); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestServiceDryRun(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	at := func(h int) int64 { return now.Add(time.Duration(h) * time.Hour).UnixMilli() }
	end := at(-3)
	e := NewEngine(Config{Store: &memStore{}, Clock: func() time.Time { return now }, History: History{Events: func(context.Context, time.Time, time.Time, int) ([]store.AlertEvent, error) {
		return []store.AlertEvent{{Metric: "service.down", Instance: "NAS", StartedAt: at(-5), EndedAt: &end}, {Metric: "service.down", Instance: "NAS", StartedAt: at(-1)},
			{Metric: "service.down", Instance: "Blog", StartedAt: at(-2)}, {Metric: "unit.failed", Instance: "NAS", StartedAt: at(-2)}}, nil
	}}})
	for state, want := range map[string]int{"down": 2, "back": 1} {
		got, c, _, err := e.replay(context.Background(), 0, spec.Trigger{Kind: "service", State: state, Target: "NAS"}, now.Add(-24*time.Hour), now)
		if err != nil || len(got) != want || c.State != CoverPartial {
			t.Errorf("%s: %+v %+v %v", state, got, c, err)
		}
	}
}
