package fusha

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/scan"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec/gittest"
)

// fixtures has a project per kind: the files that make it one, and a file in
// each folder that its tools make.
var fixtures = map[string]struct {
	files []string
	made  map[string]string // folder to a file in it
	hint  string            // the command that brings it back
}{
	"node-pnpm":   {[]string{"package.json", "pnpm-lock.yaml"}, map[string]string{"node_modules": "a/i.js", ".next": "c", ".nuxt": "c", ".turbo": "c", ".parcel-cache": "c", ".svelte-kit": "c", ".angular": "c"}, "pnpm install --frozen-lockfile"},
	"node-npm":    {[]string{"package.json", "package-lock.json"}, map[string]string{"node_modules": "a/i.js"}, "npm ci"},
	"node-yarn":   {[]string{"package.json", "yarn.lock"}, map[string]string{"node_modules": "a/i.js"}, "yarn install --frozen-lockfile"},
	"node-berry":  {[]string{"package.json", "yarn.lock", ".yarnrc.yml"}, map[string]string{"node_modules": "a/i.js"}, "yarn install --immutable"},
	"node-bun":    {[]string{"package.json", "bun.lock"}, map[string]string{"node_modules": "a/i.js"}, "bun install --frozen-lockfile"},
	"php":         {[]string{"composer.json", "composer.lock"}, map[string]string{"vendor": "composer/installed.json"}, "composer install"},
	"python-uv":   {[]string{"pyproject.toml", "uv.lock"}, map[string]string{".venv": "pyvenv.cfg", "src/__pycache__": "a.pyc", ".pytest_cache": "v", ".mypy_cache": "v", ".ruff_cache": "v", ".tox": "v"}, "uv sync"},
	"python-po":   {[]string{"pyproject.toml", "poetry.lock"}, map[string]string{".venv": "pyvenv.cfg"}, "poetry install"},
	"python-pdm":  {[]string{"pyproject.toml", "pdm.lock"}, map[string]string{".venv": "pyvenv.cfg"}, "pdm install"},
	"python-pip":  {[]string{"requirements.txt"}, map[string]string{"venv": "pyvenv.cfg"}, ""},
	"rust":        {[]string{"Cargo.toml"}, map[string]string{"target": "debug/x"}, "cargo build"},
	"maven":       {[]string{"pom.xml"}, map[string]string{"target": "x.jar"}, "mvn compile"},
	"gradle":      {[]string{"build.gradle.kts"}, map[string]string{"build": "x", ".gradle": "x"}, "gradle assemble"},
	"dotnet":      {[]string{"App.csproj"}, map[string]string{"bin": "x", "obj": "x"}, "dotnet build"},
	"flutter":     {[]string{"pubspec.yaml"}, map[string]string{".dart_tool": "x", "build": "x"}, "dart pub get"},
	"elixir":      {[]string{"mix.exs"}, map[string]string{"_build": "x", "deps": "x"}, "mix deps.get"},
	"zig":         {[]string{"build.zig"}, map[string]string{".zig-cache": "x", "zig-out": "x"}, "zig build"},
	"cmake":       {[]string{"CMakeLists.txt"}, map[string]string{"build": "CMakeCache.txt"}, ""},
	"swift":       {[]string{"Package.swift"}, map[string]string{".build": "x"}, "swift build"},
	"terraform":   {[]string{"main.tf"}, map[string]string{".terraform": "x"}, "terraform init"},
	"unity":       {[]string{"Assets/a", "ProjectSettings/b"}, map[string]string{"Library": "x"}, ""},
	"godot":       {[]string{"project.godot"}, map[string]string{".godot": "x"}, ""},
	"unreal":      {[]string{"Game.uproject"}, map[string]string{"Intermediate": "x"}, ""},
	"turborepo":   {[]string{"package.json", "turbo.json", "package-lock.json", "apps/web/package.json"}, map[string]string{"apps/web/.next": "c", ".turbo": "c"}, "npm ci"},
	"haskell":     {[]string{"stack.yaml"}, map[string]string{".stack-work": "x"}, "stack build"},
	"go":          {[]string{"go.mod", "vendor/a.go", "build/x"}, nil, ""}, // nothing a tool alone made
	"no-composer": {[]string{"composer.json", "vendor/mine.php"}, nil, ""},
	"no-cmake":    {[]string{"CMakeLists.txt", "build/mine.c"}, nil, ""},
}

func TestEveryEcosystem(t *testing.T) {
	files := map[string]int{}
	want := map[string]string{} // path to hint
	for name, p := range fixtures {
		for _, f := range p.files {
			files["code/"+name+"/"+f] = 10
		}
		for dir, f := range p.made {
			files["code/"+name+"/"+dir+"/"+f] = 10
			files["code/"+name+"/"+dir+"/blob"] = 2 * mb
			want["code/"+name+"/"+dir] = ""
			// Installing packages brings back no build output.
			if installed := []string{"node_modules", "vendor", ".venv", "deps", ".terraform", ".dart_tool"}; slices.Contains(installed, dir) || !slices.Contains([]string{"npm ci", "uv sync", "mix deps.get", "dart pub get", "pnpm install --frozen-lockfile"}, p.hint) {
				want["code/"+name+"/"+dir] = p.hint
			}
		}
	}
	f := setup(t, files)
	f.now = f.now.Add(20 * 24 * time.Hour)
	f.scan()
	got := map[string]Finding{}
	for _, x := range f.list() {
		if x.Category == "artifact" {
			rel, _ := filepath.Rel(f.home, x.Path)
			got[rel] = x
		}
	}
	for p, hint := range want {
		x, ok := got[p]
		if !ok {
			t.Errorf("%s was not found", p)
			continue
		}
		if x.Bytes < 2*mb || x.Bytes > 2*mb+100_000 || x.Hint != hint || x.ProjectID == 0 || !x.Preselect || x.Why != "artifact" {
			t.Errorf("%s = %+v, want hint %q", p, x, hint)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s was taken for build output", p)
		}
	}
	all, err := f.Projects(t.Context())
	if err != nil || len(all) != len(fixtures) {
		t.Errorf("%d projects, want %d: %v", len(all), len(fixtures), err)
	}
	// Every rule has a command or is known to have none.
	for _, r := range scan.Rules {
		if r.Type != "" && rebuildArgv(r.Type, []string{"uv.lock"}) == nil && !slices.Contains([]string{"cmake", "unity", "godot", "unreal", "elm"}, r.Type) {
			t.Errorf("no command brings back %s", r.ID)
		}
	}
}

// oneProject is a home with one app in it.
func oneProject(t *testing.T, more map[string]int) *fixture {
	files := map[string]int{"code/app/package.json": 5, "code/app/package-lock.json": 5, "code/app/node_modules/x.js": 2 * mb, "code/app/.next/y": 2 * mb}
	for k, v := range more {
		files[k] = v
	}
	f := setup(t, files)
	f.now = f.now.Add(20 * 24 * time.Hour)
	return f
}

func (f *fixture) projects() []Project {
	f.t.Helper()
	var o struct{ Items []Project }
	f.call("GET", "/projects", "", 200, &o)
	return o.Items
}

func TestWhatIsTicked(t *testing.T) {
	f := oneProject(t, map[string]int{"code/app/lib/__pycache__/m.pyc": 2 * mb})
	f.scan()
	ticked := func() string {
		var out []string
		for title, x := range f.list() {
			if x.Preselect {
				out = append(out, strings.TrimPrefix(title, "app: "))
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	const all = ".next lib/__pycache__ node_modules"
	if got := ticked(); got != all {
		t.Errorf("at rest for 20 days: %q", got)
	}
	metered := true
	f.cfg.Metered = func(context.Context) bool { return metered }
	if got := ticked(); got != ".next lib/__pycache__" {
		t.Errorf("on a metered network: %q", got)
	}
	metered = false
	f.now = f.now.Add(-10 * 24 * time.Hour)
	if got := ticked(); got != "" {
		t.Errorf("changed 10 days ago: %q", got)
	}
	f.now = f.now.Add(10 * 24 * time.Hour)
	// Seen running lately, though no file changed.
	if _, err := f.cfg.DB.ExecContext(t.Context(), `UPDATE fusha_projects SET last_running_at = ?`, f.now.Add(-time.Hour).UTC().Format(iso)); err != nil {
		t.Fatal(err)
	}
	if got := ticked(); got != "" {
		t.Errorf("ran an hour ago: %q", got)
	}
}

func TestWhatStays(t *testing.T) {
	f := oneProject(t, map[string]int{
		"code/keys/package.json": 5, "code/keys/node_modules/.env": 5, "code/keys/node_modules/x": 2 * mb,
		"code/nested/package.json": 5, "code/nested/node_modules/dep/x": 2 * mb,
		"code/tracked/package.json": 5, "code/tracked/node_modules/x": 2 * mb,
		"code/kept/Cargo.toml": 5, "code/kept/target/x": 2 * mb,
		"code/part/package.json": 5, "code/part/node_modules/x": 2 * mb, "code/part/.next/x": 2 * mb,
	})
	gittest.Init(t, filepath.Join(f.home, "code/nested/node_modules/dep"))
	gittest.Init(t, filepath.Join(f.home, "code/tracked"))
	gittest.Commit(t, filepath.Join(f.home, "code/tracked"))
	write(t, filepath.Join(f.home, "code/kept/.hearth-keep"), "")
	write(t, filepath.Join(f.home, "code/part/.hearth-keep"), "node_modules\n")
	f.scan()
	var got []string
	for title := range f.list() {
		got = append(got, title)
	}
	slices.Sort(got)
	if want := []string{"app: .next", "app: node_modules", "part: .next"}; !slices.Equal(got, want) {
		t.Errorf("offered %q, want %q", got, want)
	}
	for _, p := range f.projects() {
		if keep := filepath.Base(p.Path) == "kept"; p.Keep != keep || p.KeepFile != keep {
			t.Errorf("%s: keep = %v", p.Path, p.Keep)
		}
	}
}

// Forty projects (the acceptance of F6): only those at rest are ticked, and
// packages that were committed are not even offered.
func TestFortyProjects(t *testing.T) {
	files := map[string]int{}
	name := func(i int) string { return fmt.Sprintf("code/p%02d", i) }
	for i := range 40 {
		switch p := name(i); i % 4 {
		case 0, 1: // at rest, or changed lately
			files[p+"/package.json"], files[p+"/node_modules/x"] = 5, 2*mb
		case 2: // a Go module with its packages
			files[p+"/go.mod"], files[p+"/vendor/modules.txt"], files[p+"/vendor/x.go"] = 5, 5, 2*mb
		case 3: // a WordPress plugin with its packages
			files[p+"/composer.json"], files[p+"/vendor/composer/installed.json"], files[p+"/vendor/x.php"] = 5, 5, 2*mb
		}
	}
	f := setup(t, files)
	f.now = f.now.Add(20 * 24 * time.Hour)
	for i := range 40 {
		dir := filepath.Join(f.home, name(i))
		if i%4 == 1 {
			lately := f.now.Add(-13 * 24 * time.Hour)
			if err := os.Chtimes(filepath.Join(dir, "package.json"), lately, lately); err != nil {
				t.Fatal(err)
			}
		}
		if i%4 > 1 {
			gittest.Init(t, dir)
			gittest.Commit(t, dir)
		}
	}
	f.scan()
	list := f.list()
	if len(list) != 20 || len(f.projects()) != 40 {
		t.Errorf("%d findings, %d projects", len(list), len(f.projects()))
	}
	for i := range 40 {
		x, ok := list[filepath.Base(name(i))+": node_modules"]
		if ok != (i%4 < 2) || x.Preselect != (i%4 == 0) {
			t.Errorf("%s: offered %v, ticked %v", name(i), ok, x.Preselect)
		}
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestKeepPins(t *testing.T) {
	f := oneProject(t, map[string]int{"code/tool/Cargo.toml": 5, "code/tool/target/x": 2 * mb})
	f.scan()
	id := map[string]int64{}
	for _, p := range f.projects() {
		id[filepath.Base(p.Path)] = p.ID
	}
	target := f.list()["tool: target"].ID
	f.call("POST", "/keep", fmt.Sprintf(`{"project":%d}`, id["app"]), 200, nil)
	f.call("POST", "/keep", fmt.Sprintf(`{"finding":%d}`, target), 200, nil)
	if l := f.list(); len(l) != 0 {
		t.Errorf("pinned and still offered: %+v", l)
	}
	f.plan("hold", 409, target)
	// It holds over a new scan and a new name.
	if err := os.Rename(filepath.Join(f.home, "code/app"), filepath.Join(f.home, "code/app2")); err != nil {
		t.Fatal(err)
	}
	f.scan()
	if l := f.list(); len(l) != 0 {
		t.Errorf("after a new scan: %+v", l)
	}
	var kept struct{ Items []Kept }
	f.call("GET", "/keep", "", 200, &kept)
	if len(kept.Items) != 2 {
		t.Fatalf("pins = %+v", kept)
	}
	f.call("DELETE", "/keep", fmt.Sprintf(`{"kept":%d}`, kept.Items[1].ID), 200, nil)
	for _, p := range f.projects() {
		if p.Keep {
			f.call("DELETE", "/keep", fmt.Sprintf(`{"project":%d}`, p.ID), 200, nil)
		}
	}
	if l := f.list(); len(l) != 3 {
		t.Errorf("let go: %+v", l)
	}
	for _, bad := range []string{`{}`, `{"project":1,"finding":1}`, `{"kept":1}`, `{"project":-1}`, `{"path":"/etc"}`} {
		f.call("POST", "/keep", bad, 400, nil)
	}
	f.call("POST", "/keep", `{"project":9999}`, 404, nil)
}

func TestRebuild(t *testing.T) {
	f := oneProject(t, map[string]int{"tools/npm": 10})
	f.scan()
	p := f.projects()[0]
	path := fmt.Sprintf("/projects/%d/rebuild", p.ID)
	if p.Rebuild != "" {
		t.Errorf("npm is not installed: %q", p.Rebuild)
	}
	f.call("GET", path, "", 404, nil)
	npm := filepath.Join(f.home, "tools/npm")
	if err := os.Chmod(npm, 0o700); err != nil { // #nosec G302 -- a test's own program
		t.Fatal(err)
	}
	f.cfg.Path = func() []string { return []string{"/nonexistent", filepath.Dir(npm)} }
	if p = f.projects()[0]; p.Rebuild != "npm ci" {
		t.Fatalf("project = %+v", p)
	}
	var ran []pkgs.Job
	f.run = func(_ context.Context, j pkgs.Job) (string, error) { ran = append(ran, j); return "", nil }
	var pre RebuildPreview
	f.call("GET", path, "", 200, &pre)
	if pre.Command != "npm ci" || pre.Token == "" {
		t.Errorf("preview = %+v", pre)
	}
	f.call("POST", path, `{"token":"x"}`, 409, nil)
	body, _ := json.Marshal(map[string]string{"token": pre.Token})
	f.call("POST", path, string(body), 200, nil)
	f.wg.Wait()
	f.call("POST", path, string(body), 409, nil) // once
	if len(ran) != 1 || ran[0].Path != npm || !slices.Equal(ran[0].Argv, []string{"npm", "ci"}) || ran[0].Dir != p.Path || ran[0].Background || !ran[0].Stop {
		t.Errorf("ran %+v", ran)
	}
	if p = f.projects()[0]; p.Build != "done" {
		t.Errorf("build = %q", p.Build)
	}
	// A preview is for that folder: a link in its place is refused.
	f.call("GET", path, "", 200, &pre)
	if err := os.Rename(p.Path, p.Path+"2"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p.Path+"2", p.Path); err != nil {
		t.Fatal(err)
	}
	body, _ = json.Marshal(map[string]string{"token": pre.Token})
	f.call("POST", path, string(body), 404, nil)
}
