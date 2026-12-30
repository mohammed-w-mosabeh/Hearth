// Package netd is hearth-netd's Hissa logic (docs/specs/hissa-tabib.md,
// section 5.6; SECURITY S26): which app a cgroup is, the scopes alive on
// the machine, the counting ruleset in table inet hissa, NetworkManager's
// view of the current network, and the counters.
package netd

import (
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Kinds of app (hissa_apps.kind).
const (
	KindDesktop = "desktop"
	KindFlatpak = "flatpak"
	KindSnap    = "snap"
	KindUnit    = "unit"
	KindDocker  = "docker"
	KindCmd     = "cmd"
	KindUnknown = "unknown"
)

// UnknownKey is the bucket for traffic no scope owns.
const UnknownKey = "unknown"

// ForwardedKey holds traffic forwarded through the machine (containers
// and VMs behind a bridge): it has no local socket, so no cgroup.
const ForwardedKey = "docker:forwarded"

// App is what a cgroup is, as far as Hissa counts it.
type App struct {
	Key  string // e.g. desktop:firefox
	Kind string
	Name string // display name
	// Resolve: the key is a placeholder (a terminal or login session);
	// the process name decides it once the scope has traffic.
	Resolve bool
}

// launchers are the desktop launchers systemd's XDG naming puts after
// "app-" (app[-<launcher>]-<id>-<random>.scope).
var launchers = map[string]bool{
	"gnome": true, "kde": true, "glib": true, "xfce": true, "xfce4": true,
	"cinnamon": true, "mate": true, "budgie": true, "lxqt": true, "cosmic": true,
}

var (
	dockerScope = lazyre.New(`^(?:docker|libpod)-([0-9a-f]{64})\.scope$`)
	keyName     = lazyre.New(`[^A-Za-z0-9._@+-]`)
	scopeRand   = lazyre.New(`^([0-9]+|[0-9a-f]{32}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)
)

// Classify names the app a cgroup belongs to, from its path relative to
// the cgroup2 root (spec 5.6). ok is false for cgroups Hissa does not
// count on their own: slices (they hold no processes) and init.scope.
func Classify(rel string) (App, bool) {
	rel = strings.Trim(rel, "/")
	base := rel
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		base = rel[i+1:]
	}
	switch {
	case base == "" || strings.HasSuffix(base, ".slice") || base == "init.scope":
		return App{}, false
	case dockerScope.MatchString(base):
		id := dockerScope.FindStringSubmatch(base)[1][:12]
		return App{Key: KindDocker + ":" + id, Kind: KindDocker, Name: "container " + id}, true
	case strings.HasPrefix(base, "snap."):
		// snap.<snap>.<app>-<uuid>.scope or snap.<snap>.<app>.service
		rest := strings.TrimPrefix(base, "snap.")
		name, _, _ := strings.Cut(rest, ".")
		if name == "" {
			break
		}
		return mk(KindSnap, unescape(name), unescape(name)), true
	case strings.HasPrefix(base, "app-") && (strings.HasSuffix(base, ".scope") || strings.HasSuffix(base, ".service")):
		if a, ok := classifyApp(base); ok {
			return a, true
		}
	case strings.HasSuffix(base, ".scope") || (strings.HasPrefix(base, "run-") && strings.HasSuffix(base, ".service")):
		// A terminal tab (vte-spawn-*), a login session (session-N), a
		// systemd-run unit: the command decides.
		n := strings.TrimSuffix(strings.TrimSuffix(base, ".scope"), ".service")
		return App{Key: KindCmd + ":" + sanitize(n), Kind: KindCmd, Name: truncate(n, 128), Resolve: true}, true
	}
	if strings.HasSuffix(base, ".service") || strings.HasSuffix(base, ".socket") || strings.HasSuffix(base, ".mount") {
		u := unescape(base)
		return mk(KindUnit, u, strings.TrimSuffix(u, ".service")), true
	}
	return App{}, false
}

// classifyApp reads app[-<launcher>]-<id>-<random>.scope and
// app[-<launcher>]-<id>[@<random>].service. Dashes inside an id are
// escaped as \x2d, so splitting on '-' before unescaping is safe.
func classifyApp(base string) (App, bool) {
	var parts []string
	if s, ok := strings.CutSuffix(base, ".service"); ok {
		s, _, _ = strings.Cut(s, "@")
		parts = strings.Split(strings.TrimPrefix(s, "app-"), "-")
	} else {
		s := strings.TrimSuffix(base, ".scope")
		parts = strings.Split(strings.TrimPrefix(s, "app-"), "-")
		if len(parts) > 1 && scopeRand.MatchString(parts[len(parts)-1]) {
			parts = parts[:len(parts)-1]
		}
	}
	kind := KindDesktop
	if len(parts) > 1 && parts[0] == "flatpak" {
		kind = KindFlatpak
		parts = parts[1:]
	} else if len(parts) > 1 && launchers[parts[0]] {
		parts = parts[1:]
	}
	id := unescape(strings.Join(parts, "-"))
	if id == "" {
		return App{}, false
	}
	return mk(kind, id, displayName(id)), true
}

// displayName is the last part of a reverse-DNS id (org.gnome.Nautilus →
// Nautilus), or the id itself.
func displayName(id string) string {
	if strings.Count(id, ".") >= 2 {
		return id[strings.LastIndexByte(id, '.')+1:]
	}
	return id
}

func mk(kind, name, display string) App {
	return App{Key: kind + ":" + sanitize(name), Kind: kind, Name: truncate(display, 128)}
}

// sanitize makes name fit the key pattern: allowed characters only, a
// letter or digit first, at most 120 bytes.
func sanitize(name string) string {
	name = keyName.ReplaceAllString(name, "_")
	name = strings.TrimLeft(name, "._@+-")
	if name == "" {
		name = "x"
	}
	return truncate(name, 120)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// unescape undoes systemd's unit name escaping (\xNN).
func unescape(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// shells and wrappers are skipped when a terminal scope's command names
// it: the youngest process that is none of these is the command.
var shells = map[string]bool{
	"bash": true, "sh": true, "dash": true, "zsh": true, "fish": true, "ksh": true, "tcsh": true,
	"sudo": true, "su": true, "doas": true, "login": true, "sshd": true, "sshd-session": true,
	"tmux": true, "tmux: server": true, "screen": true, "systemd": true, "(sd-pam)": true,
	"gnome-session-b": true, "gnome-keyring-d": true,
}

// CommandApp names a terminal or session scope's app from its processes'
// names, youngest last: the youngest that is not a shell, else the
// youngest.
func CommandApp(comms []string) App {
	pick := ""
	for i := len(comms) - 1; i >= 0; i-- {
		c := strings.TrimSpace(comms[i])
		if c == "" {
			continue
		}
		if pick == "" {
			pick = c
		}
		if !shells[c] {
			pick = c
			break
		}
	}
	if pick == "" {
		pick = "session"
	}
	return mk(KindCmd, pick, pick)
}

// keyRE is proto.AppKeyPattern compiled; every key netd sends matches it.
var keyRE = lazyre.New(proto.AppKeyPattern)
