//go:build realdocker

package fusha

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
)

// engineRoom is the broker's own Docker code on a real Docker, without the
// socket and polkit in between. test/docker/inside.sh made what it finds.
type engineRoom struct{ methods map[string]broker.Method }

func (e engineRoom) Stream(context.Context, string, any, func(json.RawMessage) error) error {
	return &broker.Error{Code: broker.CodeNotFound, Message: "not here"}
}

func (e engineRoom) Call(ctx context.Context, method string, params, out any) error {
	m, ok := e.methods[method]
	if !ok {
		return &broker.Error{Code: broker.CodeNotFound, Message: method}
	}
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	got, err := m.Handle(ctx, broker.Caller{}, b)
	if err != nil || out == nil {
		return err
	}
	if b, err = json.Marshal(got); err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func TestRealDocker(t *testing.T) {
	ctx := context.Background()
	e := engineRoom{methods: map[string]broker.Method{}}
	for _, m := range broker.DockerMethods(broker.NewDocker(broker.DockerSocket)) {
		e.methods[m.Name] = m
	}
	buildCache := func() (n int64) {
		t.Helper()
		var df struct{ BuildCache []struct{ Size int64 } }
		if err := e.Call(ctx, "docker.df", nil, &df); err != nil {
			t.Fatal(err)
		}
		for _, r := range df.BuildCache {
			n += r.Size
		}
		return n
	}

	// Two builds, 5 MB and 3 MB, with a moment between them: what is older
	// than it goes, what is newer stays.
	until, err := strconv.ParseInt(os.Getenv("BETWEEN_BUILDS"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	const mib = 1 << 20
	was := buildCache()
	if err := e.Call(ctx, "docker.prune", map[string]any{"kind": "build", "until": until, "unused_days": 0, "all": true}, nil); err != nil {
		t.Fatal(err)
	}
	if now := buildCache(); was-now < 5*mib || now < 3*mib {
		t.Errorf("build cache: %d before, %d after", was, now)
	}

	f := setup(t, map[string]int{"Videos/a.txt": 10})
	f.cfg.Broker, f.cfg.Docker = e, "/var/lib/docker"
	f.cfg.Archives, f.cfg.Journal, f.cfg.Cores = "/no/such", "/no/such", "/no/such"
	f.call("PUT", "/settings", `{"docker_days":0,"exclude":[]}`, 200, nil)
	f.scan()
	all := f.dockerOf()
	for k, x := range all {
		t.Logf("%-40s %-10s %9d shared %9d by=%s app=%s preselect=%v", k, x.Label, x.Bytes, x.Shared, x.InUseBy, x.App, x.Preselect)
	}
	anon := ""
	for k := range all {
		if id, ok := strings.CutPrefix(k, "volume "); ok && len(id) == 12 {
			anon = k
		}
	}
	for key, ok := range map[string]func(Finding) bool{
		"image needed:1": func(x Finding) bool { return x.InUseBy == "stopped" && !x.Preselect && x.Label == "rebuild" },
		"image spare:1": func(x Finding) bool {
			return x.InUseBy == "" && x.Bytes >= 3*mib && x.Shared > 0 && x.Shared < x.Bytes && !x.Preselect
		},
		"container stopped":  func(x Finding) bool { return x.Label == "permanent" && !x.Preselect },
		"build BuildKit":     func(x Finding) bool { return x.Bytes >= 3*mib && x.Preselect },
		"volume pgdata":      func(x Finding) bool { return x.Alone && x.Bytes >= 2*mib && !x.Preselect },
		"volume notes_photo": func(x Finding) bool { return x.App == "notes" && x.Readonly },
		"log loud":           func(x Finding) bool { return x.Bytes >= 50*mib && x.Readonly && x.Container != "" },
		anon:                 func(x Finding) bool { return !x.Alone && x.Bytes >= mib && !x.Preselect },
	} {
		if x, there := all[key]; !there || !ok(x) {
			t.Errorf("%q: %v %+v", key, there, x)
		}
	}
	if _, there := all["image base:1"]; there {
		t.Error("the image of a running container is listed")
	}
	if _, there := all["container loud"]; there {
		t.Error("a running container is listed")
	}
	if t.Failed() {
		return
	}

	done := func(p Plan) {
		t.Helper()
		f.execute(p, 200)
		if o := f.ops().Past[0]; o.Status != "done" {
			t.Fatalf("%+v", o)
		}
	}
	// With others a named volume is refused, by itself its name is typed.
	named := all["volume pgdata"]
	f.plan("hold", 400, named.ID, all[anon].ID)
	f.plan("hold", 409, all["volume notes_photo"].ID)
	if p := f.plan("hold", 200, all["image needed:1"].ID); len(p.Steps) != 0 || p.Refused[0].By != "stopped" {
		t.Errorf("%+v", p)
	}
	was = buildCache()
	done(f.plan("hold", 200, all["image spare:1"].ID, all["build BuildKit"].ID, all[anon].ID, all["container stopped"].ID))
	if now := buildCache(); was-now < 3*mib {
		t.Errorf("build cache: %d before the plan, %d after", was, now)
	}
	f.plan("hold", 409, named.ID) // the list was made anew
	p := f.plan("hold", 200, f.dockerOf()["volume pgdata"].ID)
	if p.Confirm != "pgdata" {
		t.Fatalf("%+v", p)
	}
	f.call("POST", fmt.Sprintf("/plans/%d/execute", p.ID), `{"token":"`+p.Token+`","confirm":"delete"}`, 400, nil)
	if _, there := f.dockerOf()["volume pgdata"]; !there {
		t.Fatal("the volume went without its name")
	}
	done(p)
	left := f.dockerOf()
	for _, k := range []string{"image spare:1", anon, "container stopped", "volume pgdata"} {
		if x, there := left[k]; there {
			t.Errorf("still there: %+v", x)
		}
	}
	// Nothing needs the image any more.
	if x := left["image needed:1"]; x.InUseBy != "" || x.ID == 0 {
		t.Errorf("%+v", x)
	}
	if _, there := left["volume notes_photo"]; !there {
		t.Error("the app's volume went")
	}
}
