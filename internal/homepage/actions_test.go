package homepage

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

type noAudit struct{}

func (noAudit) Audit(context.Context, store.AuditEntry) error { return nil }

func TestCheckAction(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.serve("10.0.0.1:80", plainServer(t, ok))
	create(t, db, store.Tile{Name: "حاسوب", URL: "http://10.0.0.1/", HealthCheck: true})
	create(t, db, store.Tile{Name: "Gone", URL: "http://10.0.0.2/", HealthCheck: true})
	create(t, db, store.Tile{Name: "Quiet", URL: "http://10.0.0.1/"})
	create(t, db, store.Tile{Name: "Two", URL: "http://10.0.0.1/", HealthCheck: true})
	create(t, db, store.Tile{Name: "Two", URL: "http://10.0.0.2/", HealthCheck: true})
	reg := actions.NewRegistry(noAudit{})
	farmChecker(f, CheckerConfig{DB: db, Pub: &hub{}}, nil).RegisterActions(reg)
	for target, want := range map[string]string{"حاسوب": "", "Gone": "does not answer", "Quiet": "not checked", "Two": "several", "None": "no service", "": "name of a service", "a\nb": "name of a service"} {
		res, err := reg.RunUnattended(context.Background(), "launcher/check", actions.Request{Target: target}, "test")
		if want == "" {
			if err != nil || res.Result.Done != 1 {
				t.Errorf("%q: %+v %v", target, res, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", target, err, want)
		}
	}
}

// After a start, a service that was not looked at yet says nothing: an
// incident that is still open must not end by that.
func TestNothingIsToldBeforeAllAreKnown(t *testing.T) {
	db := openDB(t)
	f := newFarm()
	f.serve("10.0.0.1:80", plainServer(t, ok))
	up := create(t, db, store.Tile{Name: "Up", URL: "http://10.0.0.1/", HealthCheck: true, Alert: true})
	down := create(t, db, store.Tile{Name: "Down", URL: "http://10.0.0.2/", HealthCheck: true, Alert: true})
	var told []map[string]float64
	c := farmChecker(f, CheckerConfig{DB: db, Pub: &hub{}, Down: downs(&told)}, nil)
	only := func(id int64) func(store.Tile) bool { return func(t store.Tile) bool { return t.ID == id } }
	ctx := context.Background()
	c.round(ctx, only(up))
	c.round(ctx, only(down)) // one failure is not known yet
	if len(told) != 0 {
		t.Fatalf("told too early: %v", told)
	}
	c.round(ctx, only(down))
	if len(told) != 1 || told[0]["Down"] != 1 || told[0]["Up"] != 0 || len(told[0]) != 2 {
		t.Fatalf("%v", told)
	}
}

func downs(told *[]map[string]float64) func(context.Context, time.Time, map[string]float64) {
	return func(_ context.Context, _ time.Time, d map[string]float64) { *told = append(*told, d) }
}
