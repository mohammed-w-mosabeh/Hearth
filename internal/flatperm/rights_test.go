package flatperm

import (
	"slices"
	"strings"
	"testing"
)

func kf(t testing.TB, s string) *keyfile {
	t.Helper()
	k, err := parseKeyfile([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func modes(rs []Right) map[string]string {
	out := map[string]string{}
	for _, r := range rs {
		out[r.ID] = r.Mode + " " + r.From
	}
	return out
}

func TestCombine(t *testing.T) {
	meta := `[Application]
name=org.x.App
[Context]
shared=network;ipc;
sockets=x11;pulseaudio;!cups;cups;newsocket;if:wayland:has-wayland;
devices=all;
filesystems=host:ro;xdg-download;~/Games:create;/srv/a\;b;home/x;~;../bad;xdg-nothing;
newlist=a;b;
[Session Bus Policy]
org.freedesktop.Flatpak=talk
org.x.*=own
[System Bus Policy]
org.freedesktop.UPower=none
[Something New]
key=value
`
	got := modes(combine([]layer{{FromApp, kf(t, meta)}, {FromSystem, kf(t, "[Context]\nsockets=!pulseaudio;\n")},
		{FromAll, kf(t, "[Context]\ndevices=dri;\n")}, {FromMe, kf(t, "[Context]\nfilesystems=!host;xdg-music:ro;\nshared=!network;\n[Session Bus Policy]\norg.freedesktop.Flatpak=none\n")}}))
	want := map[string]string{
		"shared:network": "off me", "shared:ipc": "on app", "sockets:x11": "on app", "sockets:pulseaudio": "off system", "sockets:cups": "on app",
		"sockets:wayland": "on app", "other:sockets=newsocket": "on app", "devices:all": "on app", "devices:dri": "on all",
		"filesystems:host": "off me", "filesystems:xdg-download": "rw app", "filesystems:~/Games": "create app", "filesystems:/srv/a;b": "rw app",
		"filesystems:~/x": "rw app", "filesystems:home": "rw app", "other:filesystems=../bad": "on app", "other:filesystems=xdg-nothing": "on app",
		"filesystems:xdg-music": "ro me", "other:newlist=a;b;": "on app", "session:org.freedesktop.Flatpak": "off me", "session:org.x.*": "own app",
		"system:org.freedesktop.UPower": "off app",
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %q, want %q", id, got[id], w)
		}
		delete(got, id)
	}
	if len(got) != 0 {
		t.Errorf("also %v", got)
	}
	// host:reset forgets the folders below, not those beside it.
	got = modes(combine([]layer{{FromApp, kf(t, "[Context]\nfilesystems=home;/srv;\n")}, {FromMe, kf(t, "[Context]\nfilesystems=xdg-music;!host:reset;\n")}}))
	if got["filesystems:home"] != "off me" || got["filesystems:/srv"] != "off me" || got["filesystems:xdg-music"] != "rw me" {
		t.Errorf("reset: %v", got)
	}
	// Conditions are kept as text, and taking the right away drops them.
	r := combine([]layer{{FromApp, kf(t, "[Context]\nsockets=x11;if:x11:!has-wayland;if:x11:new-thing;\n")}})[0]
	if !slices.Equal(r.If, []string{"!has-wayland", "new-thing"}) || r.Mode != ModeOn {
		t.Errorf("conditions: %+v", r)
	}
}

var places = Places{Home: "/home/me", Run: "/run/user/1000", Dirs: map[string]string{"DOWNLOAD": "/home/me/Downloads", "MUSIC": "/home/me", "DOCUMENTS": "/data/docs"}}

func TestVerdictsAndSideDoors(t *testing.T) {
	for name, c := range map[string]struct {
		context, session, system string
		verdict, doors           string
		reach                    string // what:rule,rule in order
	}{
		"nothing":            {"", "", "", VerdictWell, "", ""},
		"network and window": {"shared=network;ipc;\nsockets=wayland;fallback-x11;", "", "", VerdictWell, "", "network:own screen:fallback-x11"},
		"downloads":          {"filesystems=xdg-download;", "", "", VerdictWell, "", "files:folder"},
		"a disabled folder":  {"filesystems=xdg-music;", "", "", VerdictWell, "", ""},
		"all devices":        {"devices=all;", "", "", VerdictSome, "all-devices", "camera:all-devices microphone:all-devices"},
		"sound":              {"sockets=pulseaudio;", "", "", VerdictWell, "", "microphone:sound"},
		"x11":                {"sockets=x11;", "", "", VerdictSome, "x11", "screen:x11"},
		"ssh agent":          {"sockets=ssh-auth;", "", "", VerdictSome, "ssh-agent", "ssh:ssh-agent"},
		"reads home":         {"filesystems=home:ro;", "", "", VerdictFiles, "files-read ssh-files", "files:all-files ssh:ssh-files"},
		"reads host":         {"filesystems=host:ro;", "", "", VerdictFiles, "files-read ssh-files", "files:all-files ssh:ssh-files"},
		"home without ssh":   {"filesystems=home:ro;!~/.ssh;", "", "", VerdictFiles, "files-read", "files:all-files"},
		"writes home":        {"filesystems=home;", "", "", VerdictNone, "files-write start-files", "camera:outside microphone:outside files:all-files,outside ssh:ssh-files,outside location:outside network:outside screen:outside"},
		"not home but host":  {"filesystems=host;!home;", "", "", VerdictNone, "files-write start-files", "camera:outside microphone:outside files:all-files,outside ssh:ssh-files,outside location:outside network:outside screen:outside"},
		"writes settings":    {"filesystems=xdg-config;", "", "", VerdictNone, "start-files", "camera:outside microphone:outside files:folder,outside ssh:outside location:outside network:outside screen:outside"},
		"reads settings":     {"filesystems=xdg-config:ro;", "", "", VerdictWell, "", "files:folder"},
		"one setting":        {"filesystems=xdg-config/kdeglobals:ro;", "", "", VerdictWell, "", "files:folder"},
		"the session bus":    {"sockets=session-bus;", "", "", VerdictNone, "session-bus", "camera:outside microphone:outside files:outside ssh:outside location:outside network:outside screen:outside"},
		"flatpak's service":  {"", "org.freedesktop.Flatpak=talk", "", VerdictNone, "flatpak-bus", "camera:outside microphone:outside files:outside ssh:outside location:outside network:outside screen:outside"},
		"by a wildcard":      {"", "org.freedesktop.*=talk", "", VerdictNone, "flatpak-bus systemd-bus", "camera:outside microphone:outside files:outside ssh:outside location:outside network:outside screen:outside"},
		"only seeing it":     {"", "org.freedesktop.Flatpak=see", "", VerdictWell, "", ""},
		"docker":             {"filesystems=/run/docker.sock;", "", "", VerdictNone, "docker", "camera:outside microphone:outside files:outside ssh:outside location:outside network:outside screen:outside"},
		"units of the user":  {"filesystems=xdg-config/systemd/user;", "", "", VerdictNone, "start-files", "camera:outside microphone:outside files:folder,outside ssh:outside location:outside network:outside screen:outside"},
		"podman":             {"filesystems=xdg-run/podman:ro;", "", "", VerdictNone, "docker", "camera:outside microphone:outside files:outside ssh:outside location:outside network:outside screen:outside"},
		"what is refused":    {"filesystems=/run;/;/usr;/etc/x;", "", "", VerdictWell, "", ""},
		"other apps":         {"filesystems=~/.var/app;", "", "", VerdictSome, "other-apps", "files:folder"},
		"location":           {"", "", "org.freedesktop.GeoClue2=talk", VerdictWell, "", "location:own"},
		"the system bus":     {"sockets=system-bus;", "", "", VerdictSome, "system-bus", "location:system-bus"},
		"pipewire":           {"filesystems=xdg-run/pipewire-0;", "", "", VerdictWell, "", "camera:pipewire microphone:pipewire screen:pipewire"},
	} {
		rights := combine([]layer{{FromApp, kf(t, "[Context]\n"+c.context+"\n[Session Bus Policy]\n"+c.session+"\n[System Bus Policy]\n"+c.system+"\n")}})
		v, doors := places.verdict(rights)
		var d, r []string
		for _, x := range doors {
			d = append(d, x.Rule)
		}
		got := places.reaches(rights)
		for _, what := range Reaches {
			if len(got[what]) > 0 {
				var rules []string
				for _, x := range got[what] {
					rules = append(rules, x.Rule)
				}
				r = append(r, what+":"+strings.Join(rules, ","))
			}
		}
		if v != c.verdict || strings.Join(d, " ") != c.doors {
			t.Errorf("%s: %s %v, want %s [%s]", name, v, d, c.verdict, c.doors)
		}
		if strings.Join(r, " ") != c.reach {
			t.Errorf("%s: reaches %v, want %s", name, r, c.reach)
		}
	}
}

func TestEdit(t *testing.T) {
	below := []layer{{FromApp, kf(t, "[Context]\nshared=network;\nsockets=x11;\nfilesystems=home;xdg-music:ro;\n[Session Bus Policy]\norg.a.B=talk\n")}}
	flatseal := "# by hand\n[Context]\nsockets=!wayland;\nunknown=1\n\n[Environment]\nFOO=bar\n"
	for _, c := range []struct{ mine, kind, key, mode, want string }{
		{"", KindShared, "network", ModeOff, "[Context]\nshared=!network;\n"},
		{"[Context]\nshared=!network;\n", KindShared, "network", ModeOn, ""},
		{flatseal, KindSockets, "x11", ModeOff, "# by hand\n[Context]\nsockets=!wayland;!x11;\nunknown=1\n\n[Environment]\nFOO=bar\n"},
		{flatseal, KindDevices, "dri", ModeOn, "# by hand\n[Context]\nsockets=!wayland;\nunknown=1\ndevices=dri;\n\n[Environment]\nFOO=bar\n"},
		{"", KindFiles, "home", ModeOff, "[Context]\nfilesystems=!home;\n"},
		{"", KindFiles, "home", ModeRead, "[Context]\nfilesystems=home:ro;\n"},
		{"[Context]\nfilesystems=!~;xdg-music;\n", KindFiles, "home", ModeRead, "[Context]\nfilesystems=xdg-music;home:ro;\n"},
		{"[Context]\nfilesystems=xdg-music;\n", KindFiles, "xdg-music", ModeRead, ""},
		{"", KindSession, "org.a.B", ModeOff, "[Session Bus Policy]\norg.a.B=none\n"},
		{"[Session Bus Policy]\norg.a.B=none\n", KindSession, "org.a.B", ModeTalk, ""},
		{"[Environment]\nA=1", KindFeatures, "devel", ModeOn, "[Environment]\nA=1\n\n[Context]\nfeatures=devel;\n"},
	} {
		got, err := edit(below, kf(t, c.mine), c.kind, c.key, c.mode)
		if err != nil {
			t.Errorf("%s:%s %s: %v", c.kind, c.key, c.mode, err)
			continue
		}
		if string(got.bytes()) != c.want {
			t.Errorf("%s:%s %s on %q:\n%s\nwant\n%s", c.kind, c.key, c.mode, c.mine, got.bytes(), c.want)
		}
	}
	for _, c := range [][3]string{{KindShared, "nothing", ModeOn}, {KindShared, "network", ModeRead}, {KindOther, "x", ModeOff}, {KindFiles, "../x", ModeOff}, {KindFiles, "a;b", ModeOff}, {KindFiles, "/a\x00b", ModeRead}, {KindFiles, "/a\xff", ModeWrite}, {KindSession, "a b", ModeOff}, {KindSession, "x\n[Context]", ModeOff}} {
		if _, err := edit(below, kf(t, ""), c[0], c[1], c[2]); err == nil {
			t.Errorf("%v was not refused", c)
		}
	}
}

func FuzzEdit(f *testing.F) {
	f.Add("[Context]\nfilesystems=home;\n", "[Context]\nfilesystems=!home;x;\n", uint8(4), "home", uint8(0))
	f.Add("[Context]\nsockets=x11;if:x11:a;\n", "# c\n[Context]\nsockets=!x11;\nsockets=x11\n[Context]\n", uint8(1), "x11", uint8(1))
	f.Add("[Session Bus Policy]\na.b=talk\n", "[Session Bus Policy]\na.b=none\n\n[Environment]\nA=\\s;\n", uint8(5), "a.b", uint8(2))
	f.Add("", "[Context]\nfilesystems=/a\\\\\\:b;!host:reset;\n", uint8(4), "/a:b", uint8(1))
	kinds := []string{KindShared, KindSockets, KindDevices, KindFeatures, KindFiles, KindSession, KindSysbus}
	f.Fuzz(func(t *testing.T, meta, mine string, kind uint8, key string, mode uint8) {
		m, err1 := parseKeyfile([]byte(meta))
		k, err2 := parseKeyfile([]byte(mine))
		if err1 != nil || err2 != nil || len(meta)+len(mine) > 4096 {
			return
		}
		below := []layer{{FromApp, m}}
		kd := kinds[int(kind)%len(kinds)]
		w := wants(kd)
		want := w[int(mode)%len(w)]
		rights := combine(append(below, layer{FromMe, k}))
		places.verdict(rights)
		places.reaches(rights)
		before := modes(rights)
		next, err := edit(below, k, kd, key, want)
		if err != nil {
			return
		}
		// It still reads the same after a round through a file, says what was
		// asked for, and changes no other right.
		again, err := parseKeyfile(next.bytes())
		if err != nil {
			t.Fatal(err)
		}
		after := combine(append(below, layer{FromMe, again}))
		got := ModeOff
		for _, r := range after {
			if r.Kind == kd && r.Key == key {
				got = r.Mode
			} else if before[r.ID] != r.Mode+" "+r.From {
				t.Fatalf("%q -> %q also changed %s: %q, now %q", mine, next.bytes(), r.ID, before[r.ID], r.Mode+" "+r.From)
			}
		}
		if got != want && (got != ModeCreate || want != ModeWrite) {
			t.Fatalf("%s:%q is %s, want %s\n%q", kd, key, got, want, next.bytes())
		}
	})
}

func FuzzParseFS(f *testing.F) {
	for _, s := range []string{"home", "!host:reset", "~/a//./b/", `/x\:y:ro`, "xdg-run/x:create", "/..", "home/../x", "~"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, ok := parseFS(s)
		if !ok || v.key == "host-reset" {
			return
		}
		if again, ok := parseFS(escapePath(v.key)); !ok || again.key != v.key {
			t.Fatalf("%q is %q, and that is %q", s, v.key, again.key)
		}
		if slices.Contains(strings.Split(v.key, "/"), "..") {
			t.Fatalf("%q leads up: %q", s, v.key)
		}
		if p := places.path(v.key); p != "" && p[0] != '/' {
			t.Fatalf("%q leads to %q", s, p)
		}
	})
}
