package fusha

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/catalog"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

// tools puts programs of these names where the user's shell finds them.
func (f *fixture) tools(names ...string) {
	f.t.Helper()
	dir := filepath.Join(f.home, ".tools")
	for _, n := range names {
		put(f.t, filepath.Join(dir, n), 1)
		if err := os.Chmod(filepath.Join(dir, n), 0o700); err != nil { // #nosec G302 -- a test's own program
			f.t.Fatal(err)
		}
	}
	f.cfg.Path = func() []string { return []string{dir} }
}

// commands makes the fixture record the tools' commands and have do answer
// for them; the worker runs as before.
func (f *fixture) commands(do func(j pkgs.Job) error) *[]pkgs.Job {
	var ran []pkgs.Job
	worker := f.cfg.Run
	f.cfg.Run = func(ctx context.Context, j pkgs.Job) (string, error) {
		if j.Argv[0] == "hearthd" {
			return worker(ctx, j)
		}
		ran = append(ran, j)
		return "", do(j)
	}
	return &ran
}

func TestEveryCatalogEntryIsFound(t *testing.T) {
	entries, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	// The scan's worker reads the variables of the machine it runs on.
	for _, v := range catalog.Vars() {
		t.Setenv(v, "")
	}
	f := setup(t, nil)
	want := map[string]catalog.Entry{}
	for _, e := range entries {
		if e.Clean.Kind == catalog.KindModels {
			continue
		}
		for _, p := range e.Paths {
			full, err := catalog.Expand(p, f.home, f.cfg.Getenv)
			if err != nil {
				t.Fatal(err)
			}
			full = strings.ReplaceAll(full, "*", "v1")
			put(t, filepath.Join(full, "blob"), 1_100_000)
			want[full] = e
		}
	}
	f.scan()
	got := map[string]Finding{}
	for _, x := range must(f.Findings(t.Context())) {
		got[x.Path] = x
	}
	for p, e := range want {
		x, ok := got[p]
		if !ok {
			t.Errorf("%s: %s was not found", e.ID, p)
			continue
		}
		if x.Group == "" || x.Label != string(e.Label) || !strings.HasPrefix(x.Title, e.Name) || x.Preselect && e.NeverPreselect {
			t.Errorf("%s = %+v", e.ID, x)
		}
		// None of the tools is installed here.
		readonly := e.Clean.Kind == catalog.KindReport || e.Fallback == "none"
		if x.Readonly != readonly || readonly != (x.Command != "") {
			t.Errorf("%s: read only %v, command %q", e.ID, x.Readonly, x.Command)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d findings for %d folders", len(got), len(want))
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestToolCommands(t *testing.T) {
	f := setup(t, map[string]int{".npm/_cacache/x": 3 * mb, ".cache/pip/x": 2 * mb, ".cache/uv/x": 2 * mb, ".cache/thumbnails/a.png": 2 * mb})
	f.tools("npm", "uv")
	f.scan()
	l := f.list()
	if x := l["npm cache"]; x.Command != "npm cache clean --force" || x.Upto || x.Readonly {
		t.Errorf("npm = %+v", x)
	}
	if x := l["uv cache"]; !x.Upto || x.Note == "" && x.Hint == "" {
		t.Errorf("uv = %+v", x)
	}
	if x := l["pip cache"]; x.Command != "" || x.Readonly {
		t.Errorf("pip is not installed, so it is held: %+v", x)
	}
	var fail error
	ran := f.commands(func(j pkgs.Job) error {
		if fail == nil && j.Argv[0] == "npm" {
			return os.RemoveAll(filepath.Join(f.home, ".npm/_cacache"))
		}
		return fail
	})
	p := f.plan("hold", 200, l["npm cache"].ID, l["pip cache"].ID, l["Thumbnails"].ID)
	if len(p.Steps) != 3 || p.Steps[2].Method != "command" || p.Steps[2].Command != "npm cache clean --force" || p.Now < 3*mb || p.Later < 4*mb {
		t.Fatalf("plan = %+v", p)
	}
	f.execute(p, 200)
	if exists(filepath.Join(f.home, ".cache/pip")) || exists(filepath.Join(f.home, ".cache/thumbnails")) || exists(filepath.Join(f.home, ".npm/_cacache")) {
		t.Error("something is still there")
	}
	j := (*ran)[0]
	if len(*ran) != 1 || j.Path != filepath.Join(f.home, ".tools/npm") || !slices.Contains(j.Env, "npm_config_cache="+filepath.Join(f.home, ".npm")) || !j.Background || !j.Stop {
		t.Errorf("ran %+v", *ran)
	}
	if o := f.ops(); len(o.Held) != 2 || o.Past[0].Status != "done" {
		t.Errorf("ops = %+v", o)
	}

	// One that fails is told, and stays listed.
	fail = errors.New("exit 1")
	f.execute(f.plan("hold", 200, l["uv cache"].ID), 200)
	if o := f.ops(); o.Past[0].Status != "failed" || o.Past[0].Steps[0].Error != "error" {
		t.Errorf("failed: %+v", o.Past[0])
	}
	if _, ok := f.list()["uv cache"]; !ok {
		t.Error("the failed one is gone from the list")
	}
	// A tool that is gone since the preview is not looked for elsewhere.
	p = f.plan("hold", 200, l["uv cache"].ID)
	if err := os.Remove(filepath.Join(f.home, ".tools/uv")); err != nil {
		t.Fatal(err)
	}
	f.execute(p, 200)
	if o := f.ops(); len(*ran) != 2 || o.Past[0].Status != "failed" {
		t.Errorf("without its tool: %+v", o.Past[0])
	}
	f.plan("hold", 409, l["uv cache"].ID) // and now Fusha has no way
}

// A command that ran while hearthd stopped is not taken for done.
func TestACommandCutShort(t *testing.T) {
	f := setup(t, map[string]int{".cache/uv/x": 2 * mb})
	f.tools("uv")
	f.scan()
	p := f.plan("hold", 200, f.list()["uv cache"].ID)
	if _, err := f.cfg.DB.ExecContext(t.Context(), `UPDATE fusha_plans SET status = 'running'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.cfg.DB.ExecContext(t.Context(), `UPDATE fusha_ops SET error = ?`, startedMark); err != nil {
		t.Fatal(err)
	}
	if err := f.recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if o := f.ops(); o.Past[0].ID != p.ID || o.Past[0].Status != "failed" || o.Past[0].Steps[0].Error != "interrupted" {
		t.Errorf("past = %+v", o.Past)
	}
}

func rev(c string) string { return strings.Repeat(c, 40) }

func TestModels(t *testing.T) {
	f := setup(t, map[string]int{
		".cache/huggingface/hub/models--org--one/blobs/b1":             2 * mb,
		".cache/huggingface/hub/models--org--one/blobs/b2":             3 * mb,
		".cache/huggingface/hub/models--org--one/blobs/both":           4 * mb,
		".cache/huggingface/hub/models--twin/blobs/b1":                 2 * mb,
		".cache/huggingface/hub/datasets--org--data/blobs/b1":          2 * mb,
		".ollama/models/blobs/sha256-" + rev("a")[:32] + rev("a")[:32]: 5 * mb,
		".ollama/models/blobs/sha256-" + rev("b")[:32] + rev("b")[:32]: 6 * mb,
	})
	hub := filepath.Join(f.home, ".cache/huggingface/hub")
	link := func(repo, rev string, blobs ...string) {
		dir := filepath.Join(hub, repo, "snapshots", rev)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, b := range blobs {
			if err := os.Symlink("../../blobs/"+b, filepath.Join(dir, b)); err != nil {
				t.Fatal(err)
			}
		}
	}
	link("models--org--one", rev("a"), "b1", "both")
	link("models--org--one", rev("b"), "b2", "both")
	link("models--org--one", rev("c"), "b2")
	link("models--twin", rev("c"), "b1")
	for repo, head := range map[string]string{"models--org--one": rev("a"), "models--twin": rev("c")} {
		if err := os.MkdirAll(filepath.Join(hub, repo, "refs"), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(hub, repo, "refs/main"), head)
	}
	digest := func(c string) string { return "sha256:" + rev(c)[:32] + rev(c)[:32] }
	for name, layers := range map[string][]string{"registry.ollama.ai/library/llama/8b": {"a", "b"}, "registry.ollama.ai/library/llama/latest": {"a"}, "hf.co/org/m-GGUF/Q4": {"b"}, "registry.ollama.ai/library/-rf/x": {"a"}} {
		p := filepath.Join(f.home, ".ollama/models/manifests", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		text := `{"layers":[`
		for i, l := range layers {
			if i > 0 {
				text += ","
			}
			text += `{"digest":"` + digest(l) + `"}`
		}
		write(t, p, text+`]}`)
	}
	f.scan()
	l := f.list()
	if x := l["org/one"]; x.Bytes < 9*mb || x.Preselect || x.Readonly || x.Command != "" || x.Group != "ai" || x.Label != "redownload" {
		t.Errorf("a model = %+v", x)
	}
	// Revision b holds nothing alone but its share of b2, which c has too;
	// c is also the twin's, and hf would remove the wrong one.
	for title := range l {
		if strings.Contains(title, "@") {
			t.Errorf("%s is offered", title)
		}
	}
	if _, ok := l["org/data"]; !ok {
		t.Error("the dataset is not listed")
	}
	// The layers of the first two are shared, so they free nothing alone.
	for _, title := range []string{"llama:8b", "llama:latest", "hf.co/org/m-GGUF:Q4", "-rf:x"} {
		if _, ok := l[title]; ok {
			t.Errorf("%s is offered, though it frees nothing or has a bad name", title)
		}
	}

	// Without the others, both the revision and the model stand alone.
	for _, p := range []string{filepath.Join(hub, "models--org--one/snapshots", rev("c")), filepath.Join(f.home, ".ollama/models/manifests/registry.ollama.ai/library/llama/latest"),
		filepath.Join(f.home, ".ollama/models/manifests/hf.co"), filepath.Join(f.home, ".ollama/models/manifests/registry.ollama.ai/library/-rf")} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
	f.scan()
	l = f.list()
	if x := l["org/one @ bbbbbbbb"]; !x.Readonly || x.Bytes < 3*mb || x.Bytes > 4*mb {
		t.Errorf("a revision without hf = %+v", x)
	}
	f.tools("hf", "ollama")
	l = f.list()
	old, llama := l["org/one @ bbbbbbbb"], l["llama:8b"]
	if old.Command != "hf cache rm "+rev("b")+" --yes" || llama.Command != "ollama rm llama:8b" || llama.Bytes < 11*mb || llama.Preselect {
		t.Errorf("revision = %+v\nmodel = %+v", old, llama)
	}
	ran := f.commands(func(pkgs.Job) error { return nil }) // says it is well and removes nothing
	f.execute(f.plan("hold", 200, llama.ID), 200)
	if o := f.ops(); len(*ran) != 1 || o.Past[0].Status != "failed" {
		t.Errorf("a model that is still there: %+v", o.Past[0])
	}
	// The whole model covers its revision, and is held as a folder.
	p := f.plan("hold", 200, l["org/one"].ID, old.ID)
	if len(p.Steps) != 1 || p.Steps[0].Method != "hold" {
		t.Fatalf("plan = %+v", p.Steps)
	}
	f.execute(p, 200)
	if exists(filepath.Join(hub, "models--org--one")) || !exists(filepath.Join(hub, "models--twin/blobs/b1")) {
		t.Error("the wrong model went")
	}
}

func TestOldEditors(t *testing.T) {
	f := setup(t, map[string]int{
		".cache/JetBrains/GoLand2024.3/x": 2 * mb, ".cache/JetBrains/GoLand2025.1/x": 2 * mb, ".cache/JetBrains/PyCharm2023.1/x": 2 * mb, ".cache/JetBrains/Toolbox/x": 2 * mb,
		".config/Code/User/workspaceStorage/aa/state.vscdb": 2 * mb, ".config/Code/User/workspaceStorage/bb/state.vscdb": 2 * mb,
		".config/Code/User/workspaceStorage/cc/state.vscdb": 2 * mb, ".config/Code/User/workspaceStorage/dd/state.vscdb": 2 * mb, "code/here/x": 1,
	})
	ws := filepath.Join(f.home, ".config/Code/User/workspaceStorage")
	write(t, filepath.Join(ws, "aa/workspace.json"), fmt.Sprintf(`{"folder":"file://%s/code/old%%20shop"}`, f.home))
	write(t, filepath.Join(ws, "bb/workspace.json"), fmt.Sprintf(`{"folder":"file://%s/code/here"}`, f.home))
	write(t, filepath.Join(ws, "cc/workspace.json"), `{"folder":"file:///media/usb/gone"}`) // a disk that may come back
	write(t, filepath.Join(ws, "dd/workspace.json"), `{"folder":"vscode-remote://ssh/x"}`)
	f.scan()
	var got []string
	for title, x := range f.list() {
		got = append(got, fmt.Sprint(title, " ", x.Group, " ", x.Label, " ", x.Preselect))
	}
	slices.Sort(got)
	if want := []string{"GoLand 2024.3 editors rebuild true", "old shop (Code) editors restorable false"}; !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}

func TestMeteredHidesDownloads(t *testing.T) {
	f := setup(t, map[string]int{".cache/pip/x": 2 * mb, ".cache/thumbnails/x": 2 * mb})
	metered := false
	f.cfg.Metered = func(context.Context) bool { return metered }
	f.scan()
	see := func() string {
		l := f.list()
		return fmt.Sprint(l["pip cache"].Metered, l["pip cache"].Preselect, l["Thumbnails"].Metered, l["Thumbnails"].Preselect)
	}
	if got := see(); got != "false true false true" {
		t.Errorf("unmetered: %s", got)
	}
	metered = true
	if got := see(); got != "true false false true" {
		t.Errorf("metered: %s", got)
	}
	set := defaults()
	set.ShowMetered = true
	if err := f.SaveSettings(t.Context(), set); err != nil {
		t.Fatal(err)
	}
	if got := see(); got != "false false false true" {
		t.Errorf("metered and shown: %s", got)
	}
}

func FuzzModelFiles(f *testing.F) {
	f.Add(`{"folder":"file:///home/x/gone"}`, "registry.ollama.ai/library/llama/8b")
	f.Add(`{"layers":[{"digest":"sha256:`+strings.Repeat("a", 64)+`"}],"config":{"digest":"x"}}`, "a/b/c/d")
	f.Add(`{"layers":null,"folder":7}`, "--/../x/y")
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, text, name string) {
		if n := ollamaName("/x/manifests/" + name); n != "" && (strings.HasPrefix(n, "-") || strings.ContainsAny(n, " \x00\n$;") || strings.Contains(n, "..") && !strings.Contains(name, "..")) {
			t.Fatalf("name %q", n)
		}
		p := filepath.Join(dir, "manifests/registry.ollama.ai/library/m/t")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = ollama(dir)
		if gone := goneFolder(p, "/home/x"); gone != "" && !strings.HasPrefix(gone, "/home/x/") {
			t.Fatalf("gone folder %q", gone)
		}
	})
}

// A cache that something running depends on is listed, locked, and in no plan.
func TestALockedCache(t *testing.T) {
	f := setup(t, map[string]int{".bun/install/cache/x": 3 * mb})
	f.scan()
	if x := f.list()["Bun cache"]; x.ID == 0 || x.InUseBy != "" {
		t.Fatalf("free: %+v", x)
	}
	put(t, filepath.Join(f.home, ".bun/install/cache/links/pkg"), 10)
	f.scan()
	x := f.list()["Bun cache"]
	if x.InUseBy != "links" || x.Preselect {
		t.Errorf("locked: %+v", x)
	}
	if p := f.plan("hold", 200, x.ID); len(p.Steps) != 0 || p.Token != "" || len(p.Refused) != 1 || p.Refused[0].By != "links" {
		t.Errorf("plan = %+v", p)
	}
	// Every program the catalog names reaches the worker.
	for _, e := range f.entries {
		if it := f.item(1, f.home+"/x", clean.ID{}, true, "", e.ID); !slices.Equal(it.Programs, e.BlockedWhileRunning) {
			t.Errorf("%s: %v, want %v", e.ID, it.Programs, e.BlockedWhileRunning)
		}
	}
}
