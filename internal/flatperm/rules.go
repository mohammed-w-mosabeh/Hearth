package flatperm

import (
	"path/filepath"
	"slices"
	"strings"
)

// Places are the folders that names in an app's rights stand for.
type Places struct {
	Home string
	Run  string            // the runtime folder of the user
	Dirs map[string]string // DESKTOP and so on, from user-dirs.dirs
}

// path is where an entry of filesystems leads, "" for one that leads nowhere.
func (p Places) path(key string) string {
	head, rest, _ := strings.Cut(key, "/")
	base := ""
	switch head {
	case "":
		return filepath.Clean(key)
	case "~", "home":
		base = p.Home
	case "xdg-config":
		base = filepath.Join(p.Home, ".config")
	case "xdg-cache":
		base = filepath.Join(p.Home, ".cache")
	case "xdg-data":
		base = filepath.Join(p.Home, ".local/share")
	case "xdg-run":
		base = p.Run
	default:
		base = p.Dirs[xdgDirs[head]]
		if base == filepath.Clean(p.Home) { // that is how a folder is turned off
			return ""
		}
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, rest)
}

// reserved are the folders in / that "host" leaves out.
var reserved = []string{"/app", "/bin", "/boot", "/dev", "/efi", "/etc", "/lib", "/lib32", "/lib64", "/proc", "/root", "/run", "/sbin", "/sys", "/tmp", "/usr", "/var"}

// refused are folders Flatpak never shares, nor a folder that holds one.
var refused = []string{"/app", "/dev", "/etc", "/proc", "/run/flatpak", "/run/host", "/usr", "/bin", "/lib", "/lib32", "/lib64", "/sbin"}

func shareable(dir string) bool {
	return dir != "" && !slices.ContainsFunc(refused, func(d string) bool { return under(dir, d) || under(d, dir) })
}

func under(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// reach is what an app may do with path, and through which right: the
// closest folder counts.
func (p Places) reach(rights []Right, path string) (mode string, through Right) {
	mode = ModeOff
	best := -1
	see := func(dir string, r Right) {
		if dir != "" && under(path, dir) && len(dir) > best {
			best, mode, through = len(dir), r.Mode, r
		}
	}
	var host Right
	for _, r := range rights {
		if r.Kind == KindFiles && r.Key == "host" && r.on() {
			host = r
			if !slices.ContainsFunc(reserved, func(d string) bool { return under(path, d) }) || under(path, "/run/media") {
				see("/", r)
			}
		}
	}
	for _, r := range rights {
		if r.Kind != KindFiles {
			continue
		}
		switch r.Key {
		case "host", "host-etc", "host-os":
		case "home":
			if r.on() {
				if rank[host.Mode] > rank[r.Mode] {
					r = host
				}
				see(p.Home, r)
			}
		default:
			if dir := p.path(r.Key); shareable(dir) {
				see(dir, r)
			}
		}
	}
	return mode, through
}

// Door is one way in, by a fixed rule, and the right that opens it.
type Door struct {
	Rule  string `json:"rule"`
	Right string `json:"right"`
}

// The things a user asks about.
const (
	ReachCamera   = "camera"
	ReachMic      = "microphone"
	ReachFiles    = "files"
	ReachSSH      = "ssh"
	ReachLocation = "location"
	ReachNetwork  = "network"
	ReachScreen   = "screen"
)

// Reaches in the order of the page.
var Reaches = []string{ReachCamera, ReachMic, ReachFiles, ReachSSH, ReachLocation, ReachNetwork, ReachScreen}

// Verdicts, from the best to the worst.
const (
	VerdictWell  = "well"  // well contained
	VerdictSome  = "some"  // contained, with exceptions
	VerdictFiles = "files" // can read all files
	VerdictNone  = "none"  // not really sandboxed
)

// Rules are all rules, for the page to show. A door with one of the first
// ones means that the sandbox does not hold.
var (
	OutRules  = []string{"files-write", "session-bus", "flatpak-bus", "systemd-bus", "start-files", "docker"}
	SomeRules = []string{"x11", "all-devices", "ssh-agent", "ssh-files", "gpg", "system-bus", "other-apps"}
)

// startFiles are places that the session runs programs from. Who may write
// there runs what they like, outside.
var startFiles = []string{
	".config", ".config/autostart", ".config/systemd", ".config/environment.d", ".local", ".local/bin", ".local/share", ".local/share/applications",
	".local/share/flatpak", ".local/share/dbus-1", ".bashrc", ".bash_profile", ".profile", ".zshrc", ".ssh", "bin",
	".config/systemd/user", ".local/share/systemd/user", ".local/share/flatpak/overrides", ".local/share/dbus-1/services", ".local/share/gnome-shell/extensions", ".config/plasma-workspace/env",
}

// covers says whether a bus right for key includes name.
func covers(key, name string) bool {
	if pre, ok := strings.CutSuffix(key, ".*"); ok {
		return name == pre || strings.HasPrefix(name, pre+".")
	}
	return key == name
}

// out are the ways out of the sandbox.
func (p Places) out(rights []Right) []Door {
	doors := []Door{}
	add := func(rule, id string) {
		if !slices.ContainsFunc(doors, func(d Door) bool { return d.Rule == rule }) {
			doors = append(doors, Door{rule, id})
		}
	}
	if m, r := p.reach(rights, p.Home); rank[m] >= rank[ModeWrite] {
		add("files-write", r.ID)
	}
	for _, r := range rights {
		if !r.on() {
			continue
		}
		switch {
		case r.ID == "sockets:session-bus":
			add("session-bus", r.ID)
		case r.Kind == KindSession && rank[r.Mode] >= rank[ModeTalk]:
			if covers(r.Key, "org.freedesktop.Flatpak") {
				add("flatpak-bus", r.ID)
			}
			if covers(r.Key, "org.freedesktop.systemd1") {
				add("systemd-bus", r.ID)
			}
		}
	}
	for _, f := range startFiles {
		if m, r := p.reach(rights, filepath.Join(p.Home, f)); rank[m] >= rank[ModeWrite] {
			add("start-files", r.ID)
		}
	}
	for _, f := range []string{"/run/docker.sock", "/var/run/docker.sock", filepath.Join(p.Run, "podman/podman.sock")} {
		if m, r := p.reach(rights, f); m != ModeOff {
			add("docker", r.ID)
		}
	}
	return doors
}

// some are exceptions that do not break the sandbox but matter.
func (p Places) some(rights []Right) []Door {
	doors := []Door{}
	on := func(id string) bool {
		return slices.ContainsFunc(rights, func(r Right) bool { return r.ID == id && r.on() })
	}
	for _, s := range [][2]string{{"x11", "sockets:x11"}, {"all-devices", "devices:all"}, {"ssh-agent", "sockets:ssh-auth"}, {"gpg", "sockets:gpg-agent"}, {"system-bus", "sockets:system-bus"}} {
		if on(s[1]) {
			doors = append(doors, Door{s[0], s[1]})
		}
	}
	if m, r := p.reach(rights, filepath.Join(p.Home, ".ssh")); m != ModeOff {
		doors = append(doors, Door{"ssh-files", r.ID})
	}
	if m, r := p.reach(rights, filepath.Join(p.Home, ".var/app")); m != ModeOff && r.Key != "home" && r.Key != "host" { // Flatpak hides it from these two
		doors = append(doors, Door{"other-apps", r.ID})
	}
	return doors
}

// verdict is the short honest line about an app, and why.
func (p Places) verdict(rights []Right) (string, []Door) {
	if d := p.out(rights); len(d) > 0 {
		return VerdictNone, d
	}
	if m, r := p.reach(rights, p.Home); m != ModeOff {
		return VerdictFiles, append([]Door{{"files-read", r.ID}}, p.some(rights)...)
	}
	if d := p.some(rights); len(d) > 0 {
		return VerdictSome, d
	}
	return VerdictWell, []Door{}
}

// reaches says for each thing how the app gets at it; what it cannot reach
// is left out.
func (p Places) reaches(rights []Right) map[string][]Door {
	out := map[string][]Door{}
	add := func(what, rule, id string) {
		if !slices.ContainsFunc(out[what], func(d Door) bool { return d.Rule == rule && (d.Right == id || rule == "folder") }) {
			out[what] = append(out[what], Door{rule, id})
		}
	}
	for _, r := range rights {
		if !r.on() {
			continue
		}
		switch r.ID {
		case "devices:all":
			add(ReachCamera, "all-devices", r.ID)
			add(ReachMic, "all-devices", r.ID)
		case "sockets:pulseaudio":
			add(ReachMic, "sound", r.ID)
		case "sockets:ssh-auth":
			add(ReachSSH, "ssh-agent", r.ID)
		case "shared:network":
			add(ReachNetwork, "own", r.ID)
		case "sockets:x11":
			add(ReachScreen, "x11", r.ID)
		case "sockets:fallback-x11":
			add(ReachScreen, "fallback-x11", r.ID)
		case "sockets:system-bus":
			add(ReachLocation, "system-bus", r.ID)
		case "portal:camera":
			add(ReachCamera, "dialog", r.ID)
		case "portal:microphone":
			add(ReachMic, "dialog", r.ID)
		case "portal:location":
			add(ReachLocation, "dialog", r.ID)
		}
		switch {
		case r.Kind == KindSysbus && covers(r.Key, "org.freedesktop.GeoClue2") && rank[r.Mode] >= rank[ModeTalk]:
			add(ReachLocation, "own", r.ID)
		case r.Kind == KindDocument:
			add(ReachFiles, "given", r.ID)
		case r.Kind == KindFiles && r.Key != "host" && r.Key != "home":
			if at := p.path(r.Key); at != "" && at != p.Home && under(at, p.Home) {
				add(ReachFiles, "folder", r.ID)
			}
		}
	}
	if m, r := p.reach(rights, filepath.Join(p.Run, "pipewire-0")); m != ModeOff {
		add(ReachCamera, "pipewire", r.ID)
		add(ReachMic, "pipewire", r.ID)
		add(ReachScreen, "pipewire", r.ID)
	}
	if m, r := p.reach(rights, p.Home); m != ModeOff {
		out[ReachFiles] = append([]Door{{"all-files", r.ID}}, out[ReachFiles]...)
	}
	if m, r := p.reach(rights, filepath.Join(p.Home, ".ssh")); m != ModeOff {
		add(ReachSSH, "ssh-files", r.ID)
	}
	if d := p.out(rights); len(d) > 0 { // outside it can do what the user can
		for _, what := range Reaches {
			add(what, "outside", d[0].Right)
		}
	}
	return out
}

// gained are the rights in now that were not in old, or that allow more.
func gained(old, now []Right) []Right {
	out := []Right{}
	for _, r := range now {
		if !r.on() {
			continue
		}
		i := slices.IndexFunc(old, func(o Right) bool { return o.ID == r.ID })
		if i < 0 || rank[old[i].Mode] < rank[r.Mode] {
			out = append(out, r)
		}
	}
	return out
}
