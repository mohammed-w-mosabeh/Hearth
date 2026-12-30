package scan

import (
	"slices"
	"strings"
)

// Rule is a folder that a build tool makes inside a project.
type Rule struct {
	ID   string // "node.node_modules"
	Type string // the project type it belongs to; "" for any folder
	Dir  string // the folder's name; a trailing "*" matches the rest
	// Has is a file it must hold: "build" is a common name, and only one
	// with a CMakeCache.txt was made by CMake.
	Has string
	// Label is how it comes back: "rebuild" or "redownload".
	Label string
}

const (
	rebuild    = "rebuild"
	redownload = "redownload"
)

// Rules lists every artifact folder. A folder counts only in a project of
// its type, except Python's caches, which stand beside any module.
var Rules = []Rule{
	{ID: "node.node_modules", Type: "node", Dir: "node_modules", Label: redownload},
	{ID: "node.next", Type: "node", Dir: ".next", Label: rebuild},
	{ID: "node.nuxt", Type: "node", Dir: ".nuxt", Label: rebuild},
	{ID: "node.svelte-kit", Type: "node", Dir: ".svelte-kit", Label: rebuild},
	{ID: "node.angular", Type: "node", Dir: ".angular", Label: rebuild},
	{ID: "node.turbo", Type: "node", Dir: ".turbo", Label: rebuild},
	{ID: "node.parcel", Type: "node", Dir: ".parcel-cache", Label: rebuild},
	{ID: "php.vendor", Type: "php", Dir: "vendor", Has: "composer/installed.json", Label: redownload},
	{ID: "python.venv", Type: "python", Dir: ".venv", Has: "pyvenv.cfg", Label: redownload},
	{ID: "python.venv", Type: "python", Dir: "venv", Has: "pyvenv.cfg", Label: redownload},
	{ID: "python.tox", Type: "python", Dir: ".tox", Label: redownload},
	{ID: "python.nox", Type: "python", Dir: ".nox", Label: redownload},
	{ID: "python.pycache", Dir: "__pycache__", Label: rebuild},
	{ID: "python.pytest", Dir: ".pytest_cache", Label: rebuild},
	{ID: "python.mypy", Dir: ".mypy_cache", Label: rebuild},
	{ID: "python.ruff", Dir: ".ruff_cache", Label: rebuild},
	{ID: "rust.target", Type: "rust", Dir: "target", Label: rebuild},
	{ID: "maven.target", Type: "maven", Dir: "target", Label: rebuild},
	{ID: "gradle.build", Type: "gradle", Dir: "build", Label: rebuild},
	{ID: "gradle.gradle", Type: "gradle", Dir: ".gradle", Label: rebuild},
	{ID: "dotnet.bin", Type: "dotnet", Dir: "bin", Label: rebuild},
	{ID: "dotnet.obj", Type: "dotnet", Dir: "obj", Label: rebuild},
	{ID: "dart.dart_tool", Type: "dart", Dir: ".dart_tool", Label: rebuild},
	{ID: "dart.build", Type: "dart", Dir: "build", Label: rebuild},
	{ID: "elixir.build", Type: "elixir", Dir: "_build", Label: rebuild},
	{ID: "elixir.deps", Type: "elixir", Dir: "deps", Label: redownload},
	{ID: "zig.cache", Type: "zig", Dir: ".zig-cache", Label: rebuild},
	{ID: "zig.cache", Type: "zig", Dir: "zig-cache", Label: rebuild},
	{ID: "zig.out", Type: "zig", Dir: "zig-out", Label: rebuild},
	{ID: "cmake.build", Type: "cmake", Dir: "build*", Has: "CMakeCache.txt", Label: rebuild},
	{ID: "cmake.build", Type: "cmake", Dir: "cmake-build-*", Has: "CMakeCache.txt", Label: rebuild},
	{ID: "swift.build", Type: "swift", Dir: ".build", Label: rebuild},
	{ID: "terraform.terraform", Type: "terraform", Dir: ".terraform", Label: redownload},
	{ID: "unity.library", Type: "unity", Dir: "Library", Label: rebuild},
	{ID: "godot.godot", Type: "godot", Dir: ".godot", Label: rebuild},
	{ID: "unreal.intermediate", Type: "unreal", Dir: "Intermediate", Label: rebuild},
	{ID: "haskell.stack", Type: "haskell", Dir: ".stack-work", Label: rebuild},
	{ID: "haskell.dist", Type: "haskell", Dir: "dist-newstyle", Label: rebuild},
	{ID: "scala.target", Type: "scala", Dir: "target", Label: rebuild},
	{ID: "ocaml.build", Type: "ocaml", Dir: "_build", Label: rebuild},
	{ID: "elm.stuff", Type: "elm", Dir: "elm-stuff", Label: redownload},
}

// FindRule is the rule with this ID.
func FindRule(id string) (Rule, bool) {
	i := slices.IndexFunc(Rules, func(r Rule) bool { return r.ID == id })
	if i < 0 {
		return Rule{}, false
	}
	return Rules[i], true
}

var markers = map[string]string{
	"package.json": "node", "composer.json": "php", "pyproject.toml": "python", "requirements.txt": "python", "setup.py": "python",
	"Pipfile": "python", "Cargo.toml": "rust", "go.mod": "go", "pom.xml": "maven", "build.gradle": "gradle",
	"build.gradle.kts": "gradle", "settings.gradle": "gradle", "settings.gradle.kts": "gradle", "pubspec.yaml": "dart",
	"mix.exs": "elixir", "build.zig": "zig", "CMakeLists.txt": "cmake", "Package.swift": "swift", "project.godot": "godot",
	"stack.yaml": "haskell", "cabal.project": "haskell", "build.sbt": "scala", "dune-project": "ocaml", "elm.json": "elm",
	"Gemfile": "ruby", "deno.json": "deno", "deno.jsonc": "deno",
}

var markerExts = map[string]string{
	".csproj": "dotnet", ".fsproj": "dotnet", ".vbproj": "dotnet", ".tf": "terraform", ".uproject": "unreal", ".cabal": "haskell",
}

// projectTypes are the types a folder's file names give it, sorted.
func projectTypes(names []string) []string {
	var out []string
	add := func(t string) {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	unity := 0
	for _, n := range names {
		if t, ok := markers[n]; ok {
			add(t)
		} else if i := strings.LastIndexByte(n, '.'); i > 0 {
			if t, ok := markerExts[n[i:]]; ok {
				add(t)
			}
		}
		if n == "Assets" || n == "ProjectSettings" {
			unity++
		}
	}
	if unity == 2 {
		add("unity")
	}
	slices.Sort(out)
	return out
}

// artifact finds the rule for the folder name in a folder of these types;
// has says whether the folder holds a file.
func artifact(types []string, name string, has func(rel string) bool) *Rule {
	for i := range Rules {
		r := &Rules[i]
		if stem, wild := strings.CutSuffix(r.Dir, "*"); wild && !strings.HasPrefix(name, stem) || !wild && name != r.Dir {
			continue
		}
		if (r.Type == "" || slices.Contains(types, r.Type)) && (r.Has == "" || has(r.Has)) {
			return r
		}
	}
	return nil
}
