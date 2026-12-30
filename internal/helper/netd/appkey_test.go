package netd

import "testing"

func TestClassify(t *testing.T) {
	u := "user.slice/user-1000.slice/user@1000.service/"
	for _, c := range []struct {
		rel, key, kind, name string
		resolve              bool
	}{
		{u + "app.slice/app-gnome-firefox-4211.scope", "desktop:firefox", KindDesktop, "firefox", false},
		{u + `app.slice/app-gnome-firefox\x2desr-4211.scope`, "desktop:firefox-esr", KindDesktop, "firefox-esr", false},
		{u + "app.slice/app-gnome-org.gnome.Nautilus-1234.scope", "desktop:org.gnome.Nautilus", KindDesktop, "Nautilus", false},
		{u + "app.slice/app-org.gnome.Terminal@5f0c2e1d.service", "desktop:org.gnome.Terminal", KindDesktop, "Terminal", false},
		{u + "app.slice/app-gnome-org.gnome.Console-7f3c9b62a1d84e5f9a0b1c2d3e4f5a6b.scope", "desktop:org.gnome.Console", KindDesktop, "Console", false},
		{u + "app.slice/app-kde-org.kde.dolphin-2222.scope", "desktop:org.kde.dolphin", KindDesktop, "dolphin", false},
		{u + "app.slice/app-flatpak-org.mozilla.firefox-4211.scope", "flatpak:org.mozilla.firefox", KindFlatpak, "firefox", false},
		{u + "app.slice/snap.spotify.spotify-3f2b8f39-6a4c-4c0e-9d59-2f0b1d3a5e77.scope", "snap:spotify", KindSnap, "spotify", false},
		{"system.slice/snap.lxd.daemon.service", "snap:lxd", KindSnap, "lxd", false},
		{"system.slice/apt-daily.service", "unit:apt-daily.service", KindUnit, "apt-daily", false},
		{"system.slice/packagekit.service", "unit:packagekit.service", KindUnit, "packagekit", false},
		{"system.slice/system-getty.slice/getty@tty1.service", "unit:getty@tty1.service", KindUnit, "getty@tty1", false},
		{"system.slice/docker-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.scope", "docker:0123456789ab", KindDocker, "container 0123456789ab", false},
		{u + "app.slice/vte-spawn-1b2c3d4e-5f60-7182-93a4-b5c6d7e8f901.scope", "cmd:vte-spawn-1b2c3d4e-5f60-7182-93a4-b5c6d7e8f901", KindCmd, "vte-spawn-1b2c3d4e-5f60-7182-93a4-b5c6d7e8f901", true},
		{"user.slice/user-1000.slice/session-3.scope", "cmd:session-3", KindCmd, "session-3", true},
		{"system.slice/run-u42.service", "cmd:run-u42", KindCmd, "run-u42", true},
		{u + "app.slice/app-gnome-we$ird;name-12.scope", "desktop:we_ird_name", KindDesktop, "we$ird;name", false},
	} {
		a, ok := Classify(c.rel)
		if !ok || a.Key != c.key || a.Kind != c.kind || a.Name != c.name || a.Resolve != c.resolve {
			t.Errorf("Classify(%q) = %+v %v; want %s %s %q resolve=%v", c.rel, a, ok, c.key, c.kind, c.name, c.resolve)
		}
	}
	for _, rel := range []string{"", "user.slice", "system.slice", "user.slice/user-1000.slice", "init.scope", u + "init.scope", u + "app.slice"} {
		if a, ok := Classify(rel); ok {
			t.Errorf("Classify(%q) = %+v; want skipped", rel, a)
		}
	}
}

func TestCommandApp(t *testing.T) {
	for _, c := range []struct {
		comms []string
		key   string
	}{
		{[]string{"bash", "curl"}, "cmd:curl"},
		{[]string{"bash", "sudo", "apt"}, "cmd:apt"},
		{[]string{"bash", "apt", "sudo"}, "cmd:apt"},
		{[]string{"bash"}, "cmd:bash"},
		{nil, "cmd:session"},
		{[]string{"bash", "my tool!"}, "cmd:my_tool_"},
	} {
		if a := CommandApp(c.comms); a.Key != c.key || a.Kind != KindCmd {
			t.Errorf("CommandApp(%q) = %+v; want %s", c.comms, a, c.key)
		}
	}
}

func FuzzClassify(f *testing.F) {
	f.Add("user.slice/user-1000.slice/user@1000.service/app.slice/app-gnome-firefox-4211.scope")
	f.Add(`app-\x2d\xzz-1.scope`)
	f.Fuzz(func(t *testing.T, rel string) {
		a, ok := Classify(rel)
		if !ok {
			return
		}
		if !keyRE.MatchString(a.Key) || len(a.Name) > 128 {
			t.Fatalf("Classify(%q) = %+v breaks the key pattern", rel, a)
		}
	})
}
