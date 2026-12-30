package flatperm

import (
	"cmp"
	"slices"
	"strings"
)

// Where a right comes from.
const (
	FromApp    = "app"    // the app's own metadata
	FromSystem = "system" // an override of the administrator
	FromAll    = "all"    // the user's override for all apps
	FromMe     = "me"     // the user's override for this app
	FromDialog = "dialog" // an answer in a dialog
)

// Groups of rights, as the page shows them.
const (
	GroupFiles   = "files"
	GroupMedia   = "media"
	GroupNetwork = "network"
	GroupDevices = "devices"
	GroupApps    = "apps"
	GroupSystem  = "system"
)

// Kinds of rights: a list in [Context], a bus, or something of the portal.
const (
	KindShared   = "shared"
	KindSockets  = "sockets"
	KindDevices  = "devices"
	KindFeatures = "features"
	KindFiles    = "filesystems"
	KindSession  = "session"
	KindSysbus   = "system"
	KindUSB      = "usb"
	KindPortal   = "portal"
	KindDocument = "document"
	KindOther    = "other" // something this Hearth does not know
)

// Modes. A right that is only on or off is ModeOn or ModeOff.
const (
	ModeOff    = "off"
	ModeOn     = "on"
	ModeRead   = "ro"
	ModeWrite  = "rw"
	ModeCreate = "create"
	ModeSee    = "see"
	ModeTalk   = "talk"
	ModeOwn    = "own"
	ModeAsk    = "ask"
)

// rank orders modes: what is higher allows more.
var rank = map[string]int{ModeOff: 0, ModeSee: 1, ModeRead: 1, ModeAsk: 0, ModeOn: 2, ModeWrite: 2, ModeTalk: 2, ModeCreate: 3, ModeOwn: 3}

// Right is one thing an app may or may not reach.
type Right struct {
	ID    string `json:"id"` // kind:key
	Kind  string `json:"kind"`
	Key   string `json:"key"`
	Group string `json:"group"`
	Mode  string `json:"mode"`
	// Own is what the app itself asks for, "" for nothing.
	Own  string `json:"own,omitempty"`
	From string `json:"from"`
	// If are conditions of newer Flatpaks, as they are written.
	If []string `json:"if,omitempty"`
	// Breaks says what will likely stop working without it.
	Breaks string `json:"breaks,omitempty"`
	// Fixed: Hearth only shows it.
	Fixed bool `json:"fixed,omitempty"`
	// Name of a document that was given to the app.
	Name string `json:"name,omitempty"`
}

func (r Right) on() bool { return rank[r.Mode] > 0 }

// known are the names each list may hold, with the group and what breaks.
var known = map[string]map[string]struct{ group, breaks string }{
	KindShared: {"network": {GroupNetwork, "net"}, "ipc": {GroupSystem, "speed"}},
	KindSockets: {
		"x11": {GroupApps, "window"}, "wayland": {GroupApps, "window"}, "fallback-x11": {GroupApps, "window"},
		"inherit-wayland-socket": {GroupApps, "window"}, "pulseaudio": {GroupMedia, "sound"},
		"session-bus": {GroupSystem, "desktop"}, "system-bus": {GroupSystem, "desktop"},
		"ssh-auth": {GroupFiles, "keys"}, "gpg-agent": {GroupFiles, "keys"}, "pcsc": {GroupDevices, "cards"}, "cups": {GroupDevices, "print"},
	},
	KindDevices: {
		"dri": {GroupDevices, "speed"}, "all": {GroupDevices, "devices"}, "kvm": {GroupDevices, "vm"},
		"shm": {GroupSystem, "sound"}, "input": {GroupDevices, "input"}, "usb": {GroupDevices, "devices"},
	},
	KindFeatures: {
		"devel": {GroupSystem, "debug"}, "multiarch": {GroupSystem, "games"}, "bluetooth": {GroupDevices, "bluetooth"},
		"canbus": {GroupDevices, "devices"}, "per-app-dev-shm": {GroupSystem, "sound"},
	},
}

var busKinds = map[string]string{groupSession: KindSession, groupSystem: KindSysbus}

// layer is one source of rights.
type layer struct {
	from string
	file *keyfile
}

type state struct {
	Right
	seq int
}

// combine puts the layers together the way Flatpak does: later layers win,
// entry by entry, "!x" takes x away, and host:reset forgets all folders of
// the layers below.
func combine(layers []layer) []Right {
	all := map[string]*state{}
	seq := 0
	put := func(from, kind, key, group, mode, breaks string, fixed bool) *state {
		id := kind + ":" + key
		s := all[id]
		if s == nil {
			seq++
			s = &state{Right: Right{ID: id, Kind: kind, Key: key, Group: group, Breaks: breaks, Fixed: fixed}, seq: seq}
			all[id] = s
		}
		if mode == ModeOff {
			s.If = nil
		}
		s.Mode, s.From = mode, from
		if from == FromApp {
			s.Own = mode
		}
		return s
	}
	for _, l := range layers {
		pairs := l.file.pairs()
		if v, ok := l.file.get(groupContext, KindFiles); ok {
			for _, it := range splitList(v) {
				if f, ok := parseFS(unescape(it)); ok && f.key == "host-reset" {
					for _, s := range all {
						if s.Kind == KindFiles && s.on() {
							s.Mode, s.From = ModeOff, l.from
						}
					}
				}
			}
		}
		for _, p := range pairs {
			switch {
			case p.group == groupContext && known[p.key] != nil:
				for _, raw := range splitList(p.value) {
					name, off := strings.CutPrefix(unescape(raw), "!")
					cond := ""
					if rest, ok := strings.CutPrefix(name, "if:"); ok && !off {
						name, cond, _ = strings.Cut(rest, ":")
					}
					if name == "" {
						continue
					}
					mode := ModeOn
					if off {
						mode = ModeOff
					}
					k, ok := known[p.key][name]
					if !ok {
						put(l.from, KindOther, p.key+"="+name, GroupSystem, mode, "", true)
						continue
					}
					s := put(l.from, p.key, name, k.group, mode, k.breaks, false)
					if cond != "" && len(s.If) < 8 {
						s.If = append(s.If, cond)
					}
				}
			case p.group == groupContext && p.key == KindFiles:
				for _, raw := range splitList(p.value) {
					it := unescape(raw)
					f, ok := parseFS(it)
					if !ok {
						if it != "" {
							put(l.from, KindOther, KindFiles+"="+it, GroupSystem, ModeOn, "", true)
						}
						continue
					}
					if f.key == "host-reset" {
						f.key = "host"
					}
					put(l.from, KindFiles, f.key, GroupFiles, f.mode, "files", false)
				}
			case p.group == groupContext && (p.key == "persistent" || p.key == "unset-environment"):
				// Folders of its own, and variables: no rights.
			case p.group == groupContext:
				put(l.from, KindOther, p.key+"="+unescape(p.value), GroupSystem, ModeOn, "", true)
			case busKinds[p.group] != "":
				mode := map[string]string{"none": ModeOff, "see": ModeSee, "talk": ModeTalk, "own": ModeOwn}[strings.TrimSpace(p.value)]
				if mode == "" || !busNameRe.MatchString(p.key) {
					put(l.from, KindOther, p.key+"="+unescape(p.value), GroupSystem, ModeOn, "", true)
					continue
				}
				group := GroupApps
				if p.group == groupSystem {
					group = GroupSystem
				}
				put(l.from, busKinds[p.group], p.key, group, mode, "desktop", false)
			case p.group == groupUSB && p.key == "enumerable-devices":
				for _, raw := range splitList(p.value) {
					put(l.from, KindUSB, unescape(raw), GroupDevices, ModeOn, "devices", true)
				}
			}
		}
	}
	list := make([]*state, 0, len(all))
	for _, s := range all {
		list = append(list, s)
	}
	slices.SortFunc(list, func(a, b *state) int { return cmp.Compare(a.seq, b.seq) })
	out := make([]Right, 0, len(list))
	for _, s := range list {
		// What nobody ever had is no news.
		if !s.on() && s.Own == "" && s.From == FromApp {
			continue
		}
		out = append(out, s.Right)
	}
	return out
}

// fs is one entry of filesystems.
type fs struct{ key, mode string }

var special = []string{"home", "host", "host-etc", "host-os", "host-reset"}

var xdgDirs = map[string]string{
	"xdg-desktop": "DESKTOP", "xdg-documents": "DOCUMENTS", "xdg-download": "DOWNLOAD", "xdg-music": "MUSIC", "xdg-pictures": "PICTURES",
	"xdg-public-share": "PUBLICSHARE", "xdg-templates": "TEMPLATES", "xdg-videos": "VIDEOS",
	"xdg-config": "", "xdg-cache": "", "xdg-data": "", "xdg-run": "",
}

// parseFS reads one entry as Flatpak does.
func parseFS(s string) (fs, bool) {
	s, off := strings.CutPrefix(s, "!")
	mode := ModeWrite
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] != ':' {
			continue
		}
		switch flag := s[i+1:]; {
		case flag == "ro":
			mode = ModeRead
		case flag == "rw":
		case flag == "create":
			mode = ModeCreate
		case flag == "reset" && off:
			mode = "reset"
		default:
			return fs{}, false
		}
		s = s[:i]
		break
	}
	key := unescapePath(s)
	if mode == "reset" {
		if key != "host" {
			return fs{}, false
		}
		return fs{"host-reset", ModeOff}, true
	}
	if off {
		mode = ModeOff
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return fs{}, false
		}
	}
	if i := strings.IndexByte(key, '/'); i >= 0 {
		head, rest := key[:i], key[i:]
		parts := []string{}
		for _, p := range strings.Split(rest, "/") {
			switch p {
			case "", ".":
			case "..":
				return fs{}, false
			default:
				parts = append(parts, p)
			}
		}
		key = head
		if len(parts) > 0 {
			key += "/" + strings.Join(parts, "/")
		}
	}
	head, rest, sub := strings.Cut(key, "/")
	_, xdg := xdgDirs[head]
	switch {
	case key == "":
		return fs{}, false
	case key == "~", key == "home":
		return fs{"home", mode}, true
	case head == "home" && sub:
		return fs{"~/" + rest, mode}, true
	case slices.Contains(special, key) && key != "host-reset", xdg, head == "~" && sub, head == "" && sub:
		return fs{key, mode}, true
	}
	return fs{}, false
}

func unescapePath(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func escapePath(s string) string {
	return strings.NewReplacer(`\`, `\\`, ":", `\:`).Replace(s)
}
