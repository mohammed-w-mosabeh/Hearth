package catalog

import (
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// bases are the folders every entry's path starts from.
var bases = []string{"HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME"}

// toolVars are the tools' own variables a path may read. The list is
// closed: a catalog file cannot read any other variable.
var toolVars = []string{
	"npm_config_cache", "PNPM_HOME", "YARN_CACHE_FOLDER", "BUN_INSTALL_CACHE_DIR", "DENO_DIR", "electron_config_cache",
	"PLAYWRIGHT_BROWSERS_PATH", "PUPPETEER_CACHE_DIR", "COMPOSER_CACHE_DIR", "PIP_CACHE_DIR", "UV_CACHE_DIR",
	"POETRY_CACHE_DIR", "CONDA_PKGS_DIRS", "GOCACHE", "GOMODCACHE", "CARGO_HOME", "RUSTUP_HOME", "GRADLE_USER_HOME",
	"NUGET_PACKAGES", "NUGET_HTTP_CACHE_PATH", "PUB_CACHE", "HF_HOME", "OLLAMA_MODELS", "CODEX_HOME", "NVM_DIR", "PYENV_ROOT",
}

// A path is a base or a variable with a default built on a base, then
// segments. Up to two segments may be *, which means each child on its own.
var (
	basePathRe = lazyre.New(`^\$([A-Z_]+)((?:/[^/$]+)*)$`)
	varPathRe  = lazyre.New(`^\$\{([A-Za-z_]+):-(\$[^{}]+)\}((?:/[^/$]+)*)$`)
)

func checkPath(p string) error {
	_, err := expand(p, "/home/x", func(string) string { return "" })
	return err
}

// Expand turns a catalog path into an absolute path pattern for home. A
// tool variable counts only if it holds a clean absolute path below home:
// a cache kept elsewhere is left alone.
func Expand(p, home string, getenv func(string) string) (string, error) {
	return expand(p, home, getenv)
}

func expand(p, home string, getenv func(string) string) (string, error) {
	if len(p) > 300 {
		return "", errors.New("too long")
	}
	def, rest, fromVar := p, "", ""
	if m := varPathRe.FindStringSubmatch(p); m != nil {
		if !slices.Contains(toolVars, m[1]) {
			return "", errors.New("the variable is not on the list")
		}
		fromVar, def, rest = getenv(m[1]), m[2], m[3]
	}
	m := basePathRe.FindStringSubmatch(def)
	if m == nil || !slices.Contains(bases, m[1]) {
		return "", errors.New("it must start at a known folder")
	}
	segs := strings.Split(strings.TrimPrefix(m[2]+rest, "/"), "/")
	stars := 0
	for _, s := range segs {
		if !segmentRe.MatchString(s) || s == "." || s == ".." || strings.HasSuffix(s, " ") {
			return "", errors.New("bad folder name")
		}
		if s == "*" {
			stars++
		}
	}
	if stars > 2 || segs[0] == "*" {
		return "", errors.New("at most two *, and not first")
	}
	base := baseDir(m[1], home, getenv) + m[2]
	if fromVar != "" {
		if !below(fromVar, home) {
			return "", errors.New("the tool keeps its cache outside the home folder")
		}
		base = fromVar
	}
	return base + rest, nil
}

// baseDir is a base folder, with the XDG default when its variable is
// unset or points outside the home.
func baseDir(name, home string, getenv func(string) string) string {
	def := map[string]string{"XDG_CACHE_HOME": "/.cache", "XDG_DATA_HOME": "/.local/share", "XDG_CONFIG_HOME": "/.config"}
	d, ok := def[name]
	if !ok {
		return home
	}
	if v := getenv(name); below(v, home) {
		return v
	}
	return home + d
}

// below reports whether p is a clean absolute path strictly inside home,
// with no character that means something in a pattern.
func below(p, home string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && strings.HasPrefix(p, home+"/") && !strings.ContainsAny(p, "*?[\\\x00\n")
}

// Var is the tool's own variable that a path reads, with the folder it
// stands for now: its value, or the default. Setting it makes the tool clean
// the folder that was shown. name is "" for a path without one.
func Var(p, home string, getenv func(string) string) (name, value string) {
	m := varPathRe.FindStringSubmatch(p)
	if m == nil {
		return "", ""
	}
	full, err := expand(p, home, getenv)
	if err != nil {
		return "", ""
	}
	return m[1], strings.TrimSuffix(full, m[3])
}

// Vars are the variables of tools and bases that paths read.
func Vars() []string { return slices.Concat(bases[1:], toolVars) }
