package catalog

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func none(string) string { return "" }

func TestEmbeddedCatalog(t *testing.T) {
	es, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, eco := range ecosystems {
		if !slices.ContainsFunc(es, func(e Entry) bool { return e.Ecosystem == eco }) {
			t.Errorf("no entry for %s", eco)
		}
	}
	for _, e := range es {
		if on, _ := time.Parse(time.DateOnly, e.VerifiedOn); on.After(time.Now().Add(24 * time.Hour)) {
			t.Errorf("%s: verified in the future", e.ID)
		}
		for _, p := range e.Paths {
			full, err := Expand(p, "/home/u", none)
			if err != nil || strings.Count(full, "/") < 4 && full != "/home/u/.cache/"+filepath.Base(full) {
				t.Errorf("%s: %s expands to %q, %v: too close to the home", e.ID, p, full, err)
			}
		}
	}
}

// An entry nobody checked must not load.
func TestEntryNeedsItsProof(t *testing.T) {
	raw, err := os.ReadFile("data/php.toml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"source", "verified_on", "verified_by", "verified_with", "restore_hint", "label", "fallback"} {
		var out []string
		for _, l := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(l, key+" =") {
				out = append(out, l)
			}
		}
		if _, err := Parse([]byte(strings.Join(out, "\n"))); err == nil {
			t.Errorf("an entry without %s was accepted", key)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	raw, _ := os.ReadFile("data/php.toml")
	good := string(raw)
	for name, sub := range map[string][2]string{
		"unknown key":      {`name = "Composer cache"`, "name = \"Composer cache\"\nshell = \"x\""},
		"shell argument":   {`"clear-cache"`, `"clear-cache; rm"`},
		"path in argv":     {`"clear-cache"`, `"/etc"`},
		"unknown variable": {"COMPOSER_CACHE_DIR", "LD_PRELOAD"},
		"parent folder":    {"}\"]", "}/../..\"]"},
		"permanent":        {`"redownload"`, `"permanent"`},
		"plain http":       {"https://", "http://"},
		"argv for a hold":  {`"tool_command"`, `"hold"`},
	} {
		bad := strings.Replace(good, sub[0], sub[1], 1)
		if bad == good {
			t.Fatalf("%s: nothing replaced", name)
		}
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := load(fstest.MapFS{"data/a.toml": {Data: raw}, "data/b.toml": {Data: raw}}); err == nil {
		t.Error("an id listed twice was accepted")
	}
}

func TestExpand(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	const p = "${PIP_CACHE_DIR:-$XDG_CACHE_HOME/pip}/http"
	for _, tc := range []struct {
		path string
		env  map[string]string
		want string
	}{
		{p, nil, "/home/u/.cache/pip/http"},
		{p, map[string]string{"XDG_CACHE_HOME": "/home/u/c"}, "/home/u/c/pip/http"},
		{p, map[string]string{"XDG_CACHE_HOME": "/etc"}, "/home/u/.cache/pip/http"},
		{p, map[string]string{"PIP_CACHE_DIR": "/home/u/p"}, "/home/u/p/http"},
		{p, map[string]string{"PIP_CACHE_DIR": "/srv/p"}, ""},
		{p, map[string]string{"PIP_CACHE_DIR": "/home/u"}, ""},
		{p, map[string]string{"PIP_CACHE_DIR": "/home/u/../v"}, ""},
		{p, map[string]string{"PIP_CACHE_DIR": "/home/u/*"}, ""},
		{"$HOME/.x/*", nil, "/home/u/.x/*"},
		{"$HOME", nil, ""},
		{"$HOME/*", nil, ""},
		{"$HOME/.x/*/*", nil, "/home/u/.x/*/*"},
		{"$HOME/.x/*/*/*", nil, ""},
		{"/etc/x", nil, ""},
		{"$PATH/x", nil, ""},
	} {
		got, err := Expand(tc.path, "/home/u", env(tc.env))
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("Expand(%q, %v) = %q, %v; want %q", tc.path, tc.env, got, err, tc.want)
		}
	}
}

func FuzzParse(f *testing.F) {
	files, _ := dataFS.ReadDir("data")
	for _, n := range files {
		raw, _ := dataFS.ReadFile("data/" + n.Name())
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		es, err := Parse(raw)
		if err != nil {
			return
		}
		for _, e := range es {
			for _, p := range slices.Concat(e.Paths, e.BlockedByPath) {
				full, err := Expand(p, "/home/u", none)
				if err != nil || !strings.HasPrefix(full, "/home/u/") || filepath.Clean(full) != full {
					t.Fatalf("%q expands to %q, %v", p, full, err)
				}
			}
		}
	})
}

func FuzzExpandEnv(f *testing.F) {
	f.Add("/home/u/x", "/home/u/.c")
	f.Add("/home/u/../../etc", "relative")
	f.Fuzz(func(t *testing.T, tool, xdg string) {
		full, err := Expand("${UV_CACHE_DIR:-$XDG_CACHE_HOME/uv}/a", "/home/u", func(k string) string {
			if k == "UV_CACHE_DIR" {
				return tool
			}
			return xdg
		})
		if err == nil && (!strings.HasPrefix(full, "/home/u/") || filepath.Clean(full) != full) {
			t.Fatalf("%q, %q expand to %q", tool, xdg, full)
		}
	})
}
