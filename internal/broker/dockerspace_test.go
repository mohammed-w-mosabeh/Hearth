package broker

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestSpaceRemove(t *testing.T) {
	id := strings.Repeat("ab", 32)
	img := "sha256:" + id
	answers := map[string]answer{
		"GET /containers/json":           {body: `[{"ImageID":"sha256:` + strings.Repeat("cd", 32) + `"}]`},
		"GET /images/" + img + "/json":   {body: `{"RepoTags":["a:1","b/c:2"]}`},
		"DELETE /images/a:1":             {body: `[]`},
		"DELETE /images/b/c:2":           {body: `[]`},
		"DELETE /containers/" + id:       {status: 204},
		"GET /volumes/" + id:             {body: `{"Name":"` + id + `","Labels":{"com.docker.volume.anonymous":""}}`},
		"DELETE /volumes/" + id:          {status: 204},
		"GET /volumes/data":              {body: `{"Name":"data","Labels":null}`},
		"DELETE /volumes/data":           {status: 204},
		"GET /volumes/lost":              {status: 404, body: `{"message":"no such volume"}`},
		"DELETE /containers/" + id + "x": {status: 204},
	}
	h, f, _ := dockerHarness(t, true, answers)
	changes := func() []string {
		return slices.DeleteFunc(f.requests(), func(r string) bool { return strings.HasPrefix(r, "GET ") })
	}
	for _, p := range []string{
		`{"kind":"image","id":"` + img + `"}`, `{"kind":"container","id":"` + id + `"}`, `{"kind":"volume","id":"` + id + `"}`, `{"kind":"volume","id":"data","named":true}`,
	} {
		if err := call(t, h, "docker.space.remove", p, nil); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	want := []string{"DELETE /images/a:1?force=false", "DELETE /images/b/c:2?force=false", "DELETE /containers/" + id + "?force=false&v=false", "DELETE /volumes/" + id + "?force=false", "DELETE /volumes/data?force=false"}
	if got := changes(); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	// What is named, used or gone is refused, whatever the params say.
	if err := call(t, h, "docker.space.remove", `{"kind":"volume","id":"data"}`, nil); code(err) != CodeConflict {
		t.Errorf("a named volume: %v", err)
	}
	if err := call(t, h, "docker.space.remove", `{"kind":"image","id":"sha256:`+strings.Repeat("cd", 32)+`"}`, nil); code(err) != CodeConflict {
		t.Errorf("an image in use: %v", err)
	}
	if err := call(t, h, "docker.space.remove", `{"kind":"volume","id":"lost"}`, nil); code(err) != CodeNotFound {
		t.Errorf("a lost volume: %v", err)
	}
	// Bad params never reach polkit.
	h.auth.allow = false
	for _, p := range []string{``, `{}`, `{"kind":"network","id":"` + id + `"}`, `{"kind":"image","id":"nginx"}`, `{"kind":"image","id":"` + id + `"}`, `{"kind":"container","id":"web"}`,
		`{"kind":"container","id":"` + id + `","named":true}`, `{"kind":"container","id":"` + id + `","force":true}`, `{"kind":"volume","id":"../x"}`, `{"kind":"volume","id":""}`} {
		if err := call(t, h, "docker.space.remove", p, nil); code(err) != CodeBadParams {
			t.Errorf("%s: %v", p, err)
		}
	}
	if err := call(t, h, "docker.space.remove", `{"kind":"volume","id":"data","named":true}`, nil); code(err) != CodeUnauthorized {
		t.Errorf("without polkit: %v", err)
	}
	if got := changes(); !slices.Equal(got, want) {
		t.Errorf("a refused call changed something: %q", got)
	}
}

func TestBuildPruneKeepsWhatWasUsedSince(t *testing.T) {
	h, f, _ := dockerHarness(t, true, map[string]answer{"POST /build/prune": {body: `{}`}})
	if err := call(t, h, "docker.prune", `{"kind":"build","until":1799999999,"unused_days":30,"all":true}`, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.requests(); len(got) != 1 || !strings.Contains(got[0], "2592001s") || !strings.Contains(got[0], "all=true") {
		t.Errorf("%q", got)
	}
	for _, p := range []string{`{"kind":"build","until":1799999999,"unused_days":-1}`, `{"kind":"build","until":1799999999,"unused_days":3651}`, `{"kind":"images","until":1799999999,"unused_days":3}`, `{"kind":"images","until":1799999999,"all":true}`} {
		if err := call(t, h, "docker.prune", p, nil); code(err) != CodeBadParams {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestLogSizes(t *testing.T) {
	root := t.TempDir()
	id, small := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	big := func(name string, mb int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, make([]byte, mb<<20), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(root, "containers", id)
	big(filepath.Join(dir, id+"-json.log"), 40)
	big(filepath.Join(dir, id+"-json.log.1"), 20)
	big(filepath.Join(dir, "other"), 9)
	big(filepath.Join(root, "containers", small, small+"-json.log"), 1)
	if err := os.Symlink(filepath.Join(dir, "other"), filepath.Join(dir, id+"-json.log.2")); err != nil {
		t.Fatal(err)
	}
	answers := map[string]answer{
		"GET /info":                         {body: `{"DockerRootDir":"` + root + `"}`},
		"GET /containers/json":              {body: `[{"Id":"` + id + `"},{"Id":"` + small + `"},{"Id":"../../etc"}]`},
		"GET /containers/" + id + "/json":   {body: `{"HostConfig":{"LogConfig":{"Type":"json-file","Config":{}}}}`},
		"GET /containers/" + small + "json": {body: `{}`},
	}
	h, _, _ := dockerHarness(t, false, answers)
	var got []ContainerLog
	if err := call(t, h, "docker.logs.sizes", "", &got); err != nil || len(got) != 1 || got[0].ID != id || got[0].Limited || got[0].Bytes < 60<<20 || got[0].Bytes > 61<<20 {
		t.Fatalf("%+v %v", got, err)
	}
	if err := call(t, h, "docker.logs.sizes", `{"path":"/etc"}`, &got); code(err) != CodeBadParams {
		t.Errorf("%v", err)
	}
	for _, bad := range []string{"", "relative", root + "/../x"} {
		h, _, _ := dockerHarness(t, false, map[string]answer{"GET /info": {body: `{"DockerRootDir":"` + bad + `"}`}, "GET /containers/json": answers["GET /containers/json"]})
		if err := call(t, h, "docker.logs.sizes", "", &got); err != nil || len(got) != 0 {
			t.Errorf("%q: %+v %v", bad, got, err)
		}
	}
}

// Docker 29's store gives a digest to what was built here too.
func TestImageBuilt(t *testing.T) {
	img := "sha256:" + strings.Repeat("ab", 32)
	for name, c := range map[string]struct {
		image, info string
		want        bool
	}{
		"no digest":                 {`{"RepoDigests":[]}`, `{}`, true},
		"built":                     {`{"RepoDigests":["a@x"],"Identity":{"Build":[{}],"Pull":[{}]}}`, `{}`, true},
		"pulled":                    {`{"RepoDigests":["a@x"],"Identity":{"Pull":[{}]}}`, `{}`, false},
		"older store":               {`{"RepoDigests":["a@x"]}`, `{"DriverStatus":[["Backing Filesystem","extfs"]]}`, false},
		"containerd, nothing known": {`{"RepoDigests":["a@x"]}`, `{"DriverStatus":[["driver-type","io.containerd.snapshotter.v1"]]}`, true},
	} {
		h, _, _ := dockerHarness(t, false, map[string]answer{"GET /images/" + img + "/json": {body: c.image}, "GET /info": {body: c.info}})
		var got ImageBuilt
		if err := call(t, h, "docker.images.built", `{"id":"`+img+`"}`, &got); err != nil || got.Built != c.want {
			t.Errorf("%s: %v %v", name, got, err)
		}
		if err := call(t, h, "docker.images.built", `{"id":"nginx:1"}`, &got); code(err) != CodeBadParams {
			t.Errorf("a name is taken: %v", err)
		}
	}
}

// FuzzSpaceRemove: whatever the params say, Docker is asked about one object
// by its full ID or name, and never with force.
func FuzzSpaceRemove(f *testing.F) {
	id := strings.Repeat("ab", 32)
	for _, p := range []string{`{"kind":"image","id":"sha256:` + id + `"}`, `{"kind":"container","id":"` + id + `"}`, `{"kind":"volume","id":"a/../b","named":true}`, `{"kind":"volume","id":"data"}`, `{"kind":"volume","id":"..","named":true}`} {
		f.Add(p)
	}
	shape := regexp.MustCompile(`^(GET /containers/json\?all=true|(GET|DELETE) /(images/sha256:[0-9a-f]{64}(/json)?|containers/[0-9a-f]{64}|volumes/[a-zA-Z0-9][a-zA-Z0-9_.-]*)(\?force=false(&v=false)?)?)$`)
	f.Fuzz(func(t *testing.T, p string) {
		var got []string
		d := NewDocker("/no/such")
		d.hc = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			got = append(got, r.Method+" "+strings.TrimPrefix(r.URL.RequestURI(), "/"+DockerAPI))
			body := `{"Name":"data"}`
			if strings.HasPrefix(got[len(got)-1], "GET /containers/json") {
				body = `[]`
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		_, _ = d.spaceRemove(context.Background(), json.RawMessage(p))
		for _, r := range got {
			if !shape.MatchString(r) {
				t.Fatalf("%q asked %q", p, r)
			}
		}
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
