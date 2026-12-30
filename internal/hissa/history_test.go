package hissa

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

func TestCycleAt(t *testing.T) {
	for _, c := range []struct {
		now      string
		start    int64
		back     int
		from, to string
	}{
		{"2026-12-25", 1, 0, "2026-12-01", "2026-12-31"},
		{"2026-12-25", 26, 0, "2026-11-26", "2026-12-25"},
		{"2027-03-05", 31, 0, "2027-02-28", "2027-03-30"},
		{"2027-03-05", 31, 1, "2027-01-31", "2027-02-27"},
		{"2027-01-10", 15, 2, "2026-10-15", "2026-11-14"},
	} {
		now, _ := time.ParseInLocation(time.DateOnly, c.now, time.Local)
		from, to := cycleAt(now, c.start, c.back)
		if f, l := from.Format(time.DateOnly), to.Format(time.DateOnly); f != c.from || l != c.to {
			t.Errorf("%+v: %s to %s", c, f, l)
		}
	}
	// Cycles follow each other without a gap, whatever the start day.
	now := time.Date(2028, 3, 31, 12, 0, 0, 0, time.Local)
	for start := int64(1); start <= 31; start++ {
		for back := range maxCyclesBack {
			from, _ := cycleAt(now, start, back)
			if _, to := cycleAt(now, start, back+1); !to.AddDate(0, 0, 1).Equal(from) {
				t.Fatalf("start %d, back %d: %s then %s", start, back, to, from)
			}
		}
	}
}

func TestHistory(t *testing.T) {
	s, _ := newService(t, &fakeNetd{})
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return now }
	id, err := s.Store.SaveNetwork(t.Context(), proto.Network{NMUUID: uuid, Name: "Phone", Kind: "wifi"}, now)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.Store.SaveNetwork(t.Context(), proto.Network{NMUUID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", Kind: "wifi"}, now)
	if err := s.Store.SetPlan(t.Context(), id, 500, 10); err != nil {
		t.Fatal(err)
	}
	flush := func(uuid, day string, apps ...FlushApp) {
		t.Helper()
		if _, err := s.Store.ApplyFlush(t.Context(), uuid, day+"T08:00:00Z", day+"T09:00:00Z", true, apps, day, now); err != nil {
			t.Fatal(err)
		}
	}
	many := make([]FlushApp, 12)
	for i := range many {
		many[i] = FlushApp{Key: fmt.Sprintf("unit:u%02d.service", i), Kind: "unit", Name: "u", In: int64(i + 1)}
	}
	flush(uuid, "2026-12-09", FlushApp{Key: "cmd:wget", Kind: "cmd", Name: "wget", In: 7, Out: 1})
	flush(uuid, "2026-12-10", FlushApp{Key: "desktop:firefox", Kind: "desktop", Name: "Firefox", In: 1000, Out: 100})
	flush(uuid, "2026-12-20", many...)
	flush("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "2026-12-20", FlushApp{Key: "cmd:curl", Kind: "cmd", In: 9999})

	mux := http.NewServeMux()
	s.Register(mux)
	get := func(path string, want int) (h History) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/hissa/networks/"+path, nil))
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if want == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &h); err != nil {
				t.Fatal(err)
			}
		}
		return h
	}
	h := get(fmt.Sprintf("%d/history", id), 200)
	if h.From != "2026-12-10" || h.To != "2027-01-09" || h.CapMB != 500 || !h.Earlier || h.Total != (Usage{In: 1078, Out: 100}) {
		t.Errorf("%+v", h)
	}
	if len(h.Days) != 2 || h.Days[0].Day != "2026-12-10" || h.Days[1].In != 78 {
		t.Errorf("days %+v", h.Days)
	}
	if len(h.Apps) != historyApps || h.Apps[0].Name != "Firefox" || h.Apps[1].Key != "unit:u11.service" {
		t.Errorf("apps %+v", h.Apps)
	}
	h = get(fmt.Sprintf("%d/history?back=1", id), 200)
	if h.From != "2026-11-10" || h.To != "2026-12-09" || h.Total.In != 7 || h.Earlier {
		t.Errorf("%+v", h)
	}
	if h = get(fmt.Sprintf("%d/history?back=1", other), 200); h.Days == nil || h.Apps == nil || len(h.Days) != 0 || h.Earlier {
		t.Errorf("an empty cycle: %+v", h)
	}
	for _, bad := range []string{"-1", "25", "x"} {
		get(fmt.Sprintf("%d/history?back=%s", id, bad), 400)
	}
	get("999/history", 404)
}
