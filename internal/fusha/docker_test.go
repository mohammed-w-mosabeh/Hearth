package fusha

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
)

// docked is a scanned home beside a Docker with one of everything, unused
// for long.
func docked(t *testing.T) (*fixture, *helper) {
	t.Helper()
	f := setup(t, map[string]int{"Videos/a.txt": 10})
	h := &helper{f: f}
	f.cfg.Broker = h
	f.cfg.Archives, f.cfg.Journal, f.cfg.Cores = "/no/such", "/no/such", "/no/such"
	day := f.now.AddDate(0, 0, -60)
	anon := strings.Repeat("ab", 32)
	removed := map[string]bool{}
	h.engine = func(h *helper, method, params string, out any) error {
		answer := `{}`
		switch method {
		case "stack.status":
			answer = `[{"name":"notes"}]`
		case "docker.logs.sizes":
			answer = `[{"id":"web","bytes":90000000}]`
		case "docker.prune.preview":
			answer = `{"until":5}`
		case "docker.df":
			vol := fmt.Sprintf(`{"Name":%q,"UsageData":{"RefCount":0,"Size":3000000}},`, anon)
			if removed[anon] {
				vol = ""
			}
			answer = fmt.Sprintf(`{"Images":[{"Id":"sha256:lost","Created":%d,"Size":2000000,"SharedSize":500000},{"Id":"sha256:db","RepoTags":["db:1"],"RepoDigests":["db@x"],"Created":%[1]d,"Size":9000000,"Containers":1}],
				"Containers":[{"Id":"old","Names":["/old"],"ImageID":"sha256:db","State":"exited","Created":%[1]d,"SizeRw":1000},{"Id":"web","Names":["/web"],"ImageID":"sha256:web","State":"running"}],
				"Volumes":[%s{"Name":"pgdata","UsageData":{"RefCount":0,"Size":4000000}},{"Name":"notes_db","Labels":{"com.docker.compose.project":"notes"},"UsageData":{"RefCount":0,"Size":1}}],
				"BuildCache":[{"Type":"regular","Size":7000000,"LastUsedAt":%q}]}`, day.Unix(), vol, day.UTC().Format("2006-01-02T15:04:05Z"))
		case "docker.space.remove", "docker.prune":
			h.calls = append(h.calls, method+" "+params)
			if h.err != nil {
				return h.err
			}
			if strings.Contains(params, anon) {
				removed[anon] = true
			}
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal([]byte(answer), out)
	}
	f.scan()
	return f, h
}

func (f *fixture) dockerOf() map[string]Finding {
	f.t.Helper()
	items, err := f.Findings(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]Finding{}
	for _, x := range items {
		if x.Group == "docker" {
			out[strings.TrimPrefix(x.Category, "docker_")+" "+x.Title] = x
		}
	}
	return out
}

func TestDockerFindings(t *testing.T) {
	f, h := docked(t)
	got := f.dockerOf()
	for key, ok := range map[string]func(Finding) bool{
		"image lost":          func(x Finding) bool { return x.Label == "rebuild" && x.Preselect && x.Shared == 500000 },
		"image db:1":          func(x Finding) bool { return x.Label == "redownload" && x.InUseBy == "old" && !x.Preselect },
		"container old":       func(x Finding) bool { return x.Label == "permanent" && !x.Preselect },
		"build BuildKit":      func(x Finding) bool { return x.Label == "rebuild" && x.Preselect && x.Upto },
		"volume abababababab": func(x Finding) bool { return x.Label == "permanent" && !x.Preselect && !x.Alone },
		"volume pgdata":       func(x Finding) bool { return x.Alone && !x.Preselect && !x.Readonly && x.Why == "docker_named" },
		"volume notes_db":     func(x Finding) bool { return x.App == "notes" && x.Readonly && !x.Preselect },
		"log web":             func(x Finding) bool { return x.Readonly && x.Container == "web" },
	} {
		if x, there := got[key]; !there || !ok(x) {
			t.Errorf("%s: %+v", key, x)
		}
		delete(got, key)
	}
	if len(got) != 0 {
		t.Errorf("also: %+v", got)
	}

	// A named volume is never one of several, and its name is typed.
	all := f.dockerOf()
	named, anon := all["volume pgdata"], all["volume abababababab"]
	f.plan("hold", 400, named.ID, anon.ID)
	f.plan("hold", 409, all["volume notes_db"].ID)
	f.plan("hold", 409, all["log web"].ID)
	if p := f.plan("hold", 200, all["image db:1"].ID); len(p.Steps) != 0 || len(p.Refused) != 1 || p.Refused[0].By != "old" {
		t.Errorf("%+v", p)
	}
	p := f.plan("hold", 200, named.ID)
	if p.Confirm != "pgdata" {
		t.Fatalf("%+v", p)
	}
	f.call("POST", fmt.Sprintf("/plans/%d/execute", p.ID), `{"token":"`+p.Token+`","confirm":"delete"}`, 400, nil)
	f.execute(p, 200)
	if want := []string{`docker.space.remove {"kind":"volume","id":"pgdata","named":true}`}; !slices.Equal(h.calls, want) {
		t.Errorf("%q", h.calls)
	}
}

func TestDockerPlan(t *testing.T) {
	f, h := docked(t)
	all := f.dockerOf()
	p := f.plan("hold", 200, all["image lost"].ID, all["build BuildKit"].ID, all["volume abababababab"].ID, all["container old"].ID)
	if len(p.Steps) != 4 || p.Confirm != "delete" || p.Now != 7000000+1500000+3000000+1000 {
		t.Fatalf("%+v", p)
	}
	f.execute(p, 200)
	if o := f.ops().Past[0]; o.Status != "done" || len(h.calls) != 4 || h.calls[0] != `docker.prune {"all":true,"kind":"build","until":5,"unused_days":30}` {
		t.Fatalf("%+v %q", o, h.calls)
	}
	if _, there := f.dockerOf()["volume abababababab"]; there {
		t.Error("the volume is still listed")
	}
	// Somebody started to use it since.
	h.err, h.calls = &broker.Error{Code: broker.CodeConflict, Message: "in use"}, nil
	all = f.dockerOf()
	f.execute(f.plan("hold", 200, all["container old"].ID, all["image lost"].ID), 200)
	if o := f.ops().Past[0]; o.Status != "failed" || o.Steps[0].Error != "in_use" || o.Steps[1].Status != "skipped" || len(h.calls) != 1 {
		t.Errorf("%+v %q", o, h.calls)
	}
}

func TestUnnamedCaches(t *testing.T) {
	f := setup(t, map[string]int{".cache/odd-tool/blob": 11 * mb, ".cache/small/blob": mb, ".cache/pip/http/blob": 12 * mb})
	f.scan()
	items, err := f.Findings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var odd []Finding
	for _, x := range items {
		if x.Category == "cache_other" {
			odd = append(odd, x)
		}
	}
	if len(odd) != 1 || odd[0].Title != "odd-tool" || odd[0].Label != "restorable" || odd[0].Preselect || odd[0].Confidence != "heuristic" || odd[0].known() {
		t.Fatalf("%+v", odd)
	}
	p := f.plan("emergency", 200, odd[0].ID)
	if len(p.Steps) != 1 || p.Steps[0].Method != "hold" {
		t.Errorf("%+v", p)
	}
}
