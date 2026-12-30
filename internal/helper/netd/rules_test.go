package netd

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil { // #nosec G306 -- a file of the repository
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path) // #nosec G304 -- a golden file under testdata
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Errorf("%s differs (go test ./internal/helper/netd -run Golden -update after checking):\n%s", name, got)
	}
}

func TestGoldenRulesets(t *testing.T) {
	u := "user.slice/user-1000.slice/user@1000.service/app.slice/"
	scope := func(rel string, id uint64) Scope {
		a, ok := Classify(rel)
		if !ok {
			t.Fatalf("%s", rel)
		}
		return Scope{Rel: rel, ID: id, Level: strings.Count(rel, "/") + 1, App: a}
	}
	scopes := []Scope{
		scope(u+"app-gnome-firefox-4211.scope", 9001),
		scope(u+"app-gnome-firefox-5120.scope", 9002), // a second window: same app
		scope(u+"app-flatpak-org.telegram.desktop-77.scope", 9003),
		scope("system.slice/apt-daily.service", 812),
		scope("system.slice/docker-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.scope", 813),
		scope("user.slice/user-1000.slice/session-3.scope", 640),
		scope("system.slice/no-id-yet.service", 814), // no app id: skipped
	}
	ids := map[string]uint32{"desktop:firefox": 1, "flatpak:org.telegram.desktop": 2, "unit:apt-daily.service": 3,
		"docker:0123456789ab": 4, "cmd:session-3": 5}
	golden(t, "desktop.nft", Compile("wlp2s0", scopes, ByKey(ids)).Text())
	strict := Compile("wlp2s0", scopes, ByKey(ids))
	strict.Closed = true
	strict.Verdicts = map[uint32]Verdict{TargetUnknown: Drop, TargetFwd: Drop, 2: Drop, 3: Drop, 4: Drop}
	golden(t, "strict.nft", strict.Text())
	limited := Compile("wlp2s0", scopes[:4], ByKey(ids))
	limited.Verdicts = map[uint32]Verdict{TargetUnknown: Limit(8), 1: Limit(250), 3: Drop}
	golden(t, "throttle.nft", limited.Text())
	golden(t, "empty.nft", Compile("enx0a1b2c3d4e5f", nil, ByKey(nil)).Text())
}

// Without a profile every verdict is accept: counting never blocks.
func TestRulesetOnlyAccepts(t *testing.T) {
	txt := Compile("wlan0", []Scope{{Rel: "a/app-gnome-x-1.scope", ID: 1, Level: 2, App: App{Key: "desktop:x"}}},
		ByKey(map[string]uint32{"desktop:x": 1})).Text()
	for _, bad := range []string{" drop\n", "reject", "limit", "queue"} {
		if strings.Contains(txt, bad) {
			t.Errorf("ruleset contains %q", bad)
		}
	}
}
