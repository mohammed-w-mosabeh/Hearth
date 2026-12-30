package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
)

// engine answers from a table of "method" or "method id".
type engine struct {
	answers map[string]string
	calls   []string
}

func (s *engine) Stream(context.Context, string, any, func(json.RawMessage) error) error {
	return errors.New("not here")
}

func (s *engine) Call(_ context.Context, method string, params, out any) error {
	b, _ := json.Marshal(params)
	s.calls = append(s.calls, method+" "+string(b))
	a, ok := s.answers[method]
	if p, is := params.(map[string]string); is && p["id"] != "" {
		a, ok = s.answers[method+" "+p["id"]]
	}
	if !ok {
		return &broker.Error{Code: broker.CodeNotFound, Message: "none"}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(a), out)
}

func TestSpace(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ago := func(days int) string { return now.AddDate(0, 0, -days).Format(time.RFC3339) }
	at := func(days int) int64 { return now.AddDate(0, 0, -days).Unix() }
	anon, kept := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	s := &engine{answers: map[string]string{
		"docker.df": fmt.Sprintf(`{
		"Images":[
			{"Id":"sha256:pulled","RepoTags":["nginx:1"],"RepoDigests":["nginx@sha256:x"],"Created":%d,"Size":100,"SharedSize":40,"Containers":0},
			{"Id":"sha256:fresh","RepoTags":["new:1"],"RepoDigests":["new@sha256:x"],"Created":%[1]d,"Size":100,"SharedSize":-1,"Containers":0},
			{"Id":"sha256:made","RepoTags":[],"Created":%[1]d,"Size":50,"SharedSize":-1,"Containers":0},
			{"Id":"sha256:compose","RepoTags":["app-web:latest"],"RepoDigests":["app-web@sha256:x"],"Labels":{"com.docker.compose.project":"app"},"Created":%[1]d,"Size":50},
			{"Id":"sha256:stopped","RepoTags":["db:1"],"RepoDigests":["db@sha256:x"],"Created":%[1]d,"Size":60,"Containers":1},
			{"Id":"sha256:runs","RepoTags":["web:1"],"Created":%[1]d,"Size":60,"Containers":1},
			{"Id":"sha256:unknown","RepoTags":["odd:1"],"Created":%[1]d,"Size":60,"Containers":1}],
		"Containers":[
			{"Id":"c-old","Names":["/db"],"ImageID":"sha256:stopped","State":"exited","Created":%[1]d,"SizeRw":7},
			{"Id":"c-new","Names":["/db2"],"ImageID":"sha256:stopped","State":"exited","Created":%[1]d,"SizeRw":7},
			{"Id":"c-never","Names":["/never"],"ImageID":"sha256:stopped","State":"created","Created":%[1]d,"Labels":{"org.hearth.stack":"notes"}},
			{"Id":"c-gone","ImageID":"sha256:stopped","State":"exited","Created":%[1]d},
			{"Id":"c-up","Names":["/web"],"ImageID":"sha256:runs","State":"running","Created":%[1]d}],
		"Volumes":[
			{"Name":%[2]q,"Labels":{"com.docker.volume.anonymous":""},"CreatedAt":%[3]q,"UsageData":{"RefCount":0,"Size":11}},
			{"Name":%[4]q,"Labels":{"mine":"yes"},"UsageData":{"RefCount":0,"Size":12}},
			{"Name":"pgdata","UsageData":{"RefCount":0,"Size":13}},
			{"Name":"notes_data","Labels":{"com.docker.compose.project":"notes"},"UsageData":{"RefCount":0,"Size":14}},
			{"Name":"used","UsageData":{"RefCount":1,"Size":15}},{"Name":"unsized","UsageData":{"RefCount":0,"Size":-1}},{"Name":"nousage"}],
		"BuildCache":[
			{"Type":"regular","Size":1000,"LastUsedAt":%[3]q},{"Type":"regular","Size":500,"CreatedAt":%[3]q},
			{"Type":"regular","Size":1,"LastUsedAt":%[5]q},{"Type":"regular","Size":2,"LastUsedAt":%[3]q,"InUse":true},
			{"Type":"regular","Size":4,"LastUsedAt":%[3]q,"Shared":true},{"Type":"frontend","Size":8,"LastUsedAt":%[3]q}]}`, at(90), anon, ago(60), kept, ago(3)),
		"stack.status":                            `[{"name":"notes"}]`,
		"docker.logs.sizes":                       `[{"id":"c-up","bytes":99,"limited":false},{"id":"c-lost","bytes":99}]`,
		"docker.containers.inspect c-old":         `{"State":{"FinishedAt":"` + ago(40) + `"}}`,
		"docker.containers.inspect c-new":         `{"State":{"FinishedAt":"` + ago(2) + `"}}`,
		"docker.images.inspect sha256:pulled":     `{"Metadata":{"LastTagTime":"` + ago(50) + `"}}`,
		"docker.images.inspect sha256:fresh":      `{"Metadata":{"LastTagTime":"` + ago(1) + `"}}`,
		"docker.images.built sha256:pulled":       `{"built":false}`,
		"docker.images.built sha256:stopped":      `{"built":true}`,
		"docker.images.inspect sha256:made":       `{"Metadata":{"LastTagTime":"0001-01-01T00:00:00Z"}}`,
		"docker.images.inspect sha256:compose":    `{}`,
		"docker.images.inspect sha256:stopped":    `{}`,
		"docker.containers.inspect c-unreachable": `{}`,
	}}
	items, err := Space(context.Background(), s, 30, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]SpaceItem{}
	for _, it := range items {
		got[it.Kind+" "+it.ID] = it
	}
	check := func(key string, ok func(SpaceItem) bool) {
		t.Helper()
		it, there := got[key]
		if !there || !ok(it) {
			t.Errorf("%s: %v %+v", key, there, it)
		}
		delete(got, key)
	}
	check("image sha256:pulled", func(i SpaceItem) bool {
		return i.Name == "nginx:1" && i.Bytes == 100 && i.Shared == 40 && !i.Built && !i.Untagged && i.UsedBy == "" && i.Last.Unix() == at(50)
	})
	check("image sha256:made", func(i SpaceItem) bool { return i.Built && i.Untagged && i.Shared == 0 })
	check("image sha256:compose", func(i SpaceItem) bool { return i.Built && !i.Untagged })
	check("image sha256:stopped", func(i SpaceItem) bool { return i.UsedBy == "db" && i.Built })
	check("container c-old", func(i SpaceItem) bool { return i.Name == "db" && i.Bytes == 7 && i.App == "" })
	check("container c-never", func(i SpaceItem) bool { return i.App == "notes" })
	check("build ", func(i SpaceItem) bool { return i.Bytes == 1512 && i.Shared == 4 })
	check("volume "+anon, func(i SpaceItem) bool { return !i.Named && i.App == "" && i.Name == anon[:12] })
	check("volume "+kept, func(i SpaceItem) bool { return i.Named })
	check("volume pgdata", func(i SpaceItem) bool { return i.Named && i.App == "" })
	check("volume notes_data", func(i SpaceItem) bool { return i.Named && i.App == "notes" })
	check("log c-up", func(i SpaceItem) bool { return i.Name == "web" && !i.Capped })
	if len(got) != 0 {
		t.Errorf("also listed: %+v", got)
	}

	// If the apps cannot be listed, every Compose project's volume is one's.
	delete(s.answers, "stack.status")
	items, _ = Space(context.Background(), s, 30, now)
	for _, it := range items {
		if it.ID == "notes_data" && it.App == "" {
			t.Error("an app's volume lost its protection")
		}
	}
}

func TestReclaim(t *testing.T) {
	s := &engine{answers: map[string]string{"docker.space.remove": `{}`, "docker.prune.preview": `{"until":77}`, "docker.prune": `{}`}}
	for _, c := range []struct {
		kind, id string
		named    bool
		want     string
	}{
		{SpaceImage, "sha256:x", false, `docker.space.remove {"kind":"image","id":"sha256:x"}`},
		{SpaceVolume, "data", true, `docker.space.remove {"kind":"volume","id":"data","named":true}`},
		{SpaceBuild, "", false, `docker.prune {"all":true,"kind":"build","until":77,"unused_days":30}`},
	} {
		if err := Reclaim(context.Background(), s, c.kind, c.id, 30, c.named); err != nil || s.calls[len(s.calls)-1] != c.want {
			t.Errorf("%s: %v %q", c.kind, err, s.calls)
		}
	}
	if Reclaim(context.Background(), s, SpaceLog, "x", 0, false) == nil {
		t.Error("a log was removed")
	}
}
