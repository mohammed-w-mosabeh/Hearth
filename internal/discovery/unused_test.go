package discovery

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestFlatpakUnused(t *testing.T) {
	home, sys := t.TempDir(), t.TempDir()
	install := func(root, kind, id, branch, meta string) {
		t.Helper()
		d := filepath.Join(root, kind, id, "x86_64", branch, "active")
		if err := os.MkdirAll(filepath.Join(d, "files"), 0o755); err != nil { // #nosec G301 -- a test's own folder
			t.Fatal(err)
		}
		for name, text := range map[string]string{"metadata": meta, "files/blob": "0123456789"} {
			if err := os.WriteFile(filepath.Join(d, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	user := filepath.Join(home, ".local/share/flatpak")
	install(user, "app", "org.x.App", "stable", "[Application]\nname=org.x.App\nruntime=org.y.Platform/x86_64/24\nsdk=org.y.Sdk/x86_64/24\n\n[Extension org.x.Plugin]\ndirectory=p\n")
	install(sys, "runtime", "org.y.Platform", "24", "[Runtime]\nname=org.y.Platform\n\n[Extension org.gtk.Theme@3]\nsubdirectories=true\n")
	install(sys, "runtime", "org.y.Platform", "23", "[Runtime]\nname=org.y.Platform\n") // older, but its name is in use
	for _, id := range []string{"org.y.Sdk", "org.y.Platform.GL.default", "org.gtk.Theme.Dark", "org.x.Plugin", "org.pinned.Platform", "org.old.Platform", "org.y.PlatformOther"} {
		install(sys, "runtime", id, "24", "[Runtime]\nname="+id+"\n")
	}
	if err := os.MkdirAll(filepath.Join(sys, "repo"), 0o755); err != nil { // #nosec G301 -- a test's own folder
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sys, "repo", "config"), []byte("[core]\nrepo_version=1\nxa.pinned=runtime/org.pinned.*/*/*;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range FlatpakUnused(context.Background(), ExtraConfig{Home: home, Roots: []string{sys}}) {
		got = append(got, u.ID)
		if u.Bytes <= 0 || u.Manager != "flatpak" {
			t.Errorf("%+v", u)
		}
	}
	slices.Sort(got)
	// Flatpak would take org.y.Platform 23 too: Hearth leaves it, since it
	// goes by the name alone.
	if want := []string{"system/runtime/org.old.Platform/x86_64/24", "system/runtime/org.y.PlatformOther/x86_64/24"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestSnapUnused(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "snapd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "/v2/snaps?select=all" {
			t.Errorf("asked %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"result":[
			{"name":"firefox","version":"130","revision":"41","status":"installed","installed-size":900},
			{"name":"firefox","version":"131","revision":"42","status":"active","installed-size":950},
			{"name":"local","version":"1","revision":"x1","status":"installed","installed-size":5},
			{"name":"local","version":"2","revision":"x2","status":"active","installed-size":5},
			{"name":"off","version":"1","revision":"7","status":"installed","installed-size":5},
			{"name":"firefox","version":"1","revision":"../x","status":"installed","installed-size":5},
			{"name":"../etc","version":"1","revision":"1","status":"installed","installed-size":5}]}`)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	got := SnapUnused(context.Background(), ExtraConfig{SnapSocket: sock})
	if len(got) != 2 || got[0].ID != "firefox" || got[0].Revision != "41" || got[0].Bytes != 900 || got[1].Revision != "x1" {
		t.Errorf("%+v", got)
	}
	if got := SnapUnused(context.Background(), ExtraConfig{SnapSocket: sock + "x"}); got != nil {
		t.Errorf("without snapd: %+v", got)
	}
}
