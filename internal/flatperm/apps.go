package flatperm

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

var (
	// appIDRe is an application ID: it names a file, so it has no slash and
	// does not begin with a dot.
	appIDRe   = lazyre.New(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z0-9_][A-Za-z0-9_-]*){1,20}$`)
	busNameRe = lazyre.New(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)*(\.\*)?$`)
)

func validApp(id string) bool { return len(id) <= 255 && appIDRe.MatchString(id) }

// maxApps bounds one reading.
const maxApps = 1000

// Reader knows where Flatpak keeps things.
type Reader struct {
	Home string
	Data string // the user's data folder, ~/.local/share
	Run  string // the user's runtime folder
	// System is the administrator's installation, Extra the folder with
	// more of them.
	System string // /var/lib/flatpak
	Extra  string // /etc/flatpak/installations.d
}

// Mine is the folder of the user's overrides.
func (rd Reader) Mine() string { return filepath.Join(rd.Data, "flatpak/overrides") }

type install struct {
	name, dir string
	user      bool
}

func (rd Reader) installs() []install {
	out := []install{{"user", filepath.Join(rd.Data, "flatpak"), true}, {"system", rd.System, false}}
	files, _ := os.ReadDir(rd.Extra)
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".conf") || len(out) > 20 {
			continue
		}
		k, _, err := readKeyfile(filepath.Join(rd.Extra, f.Name()))
		if err != nil {
			continue
		}
		for _, p := range k.pairs() {
			name, ok := strings.CutPrefix(p.group, "Installation ")
			if dir := unescape(p.value); ok && p.key == "Path" && filepath.IsAbs(dir) {
				out = append(out, install{strings.Trim(name, `"`), filepath.Clean(dir), false})
			}
		}
	}
	return out
}

// App is one installed app.
type App struct {
	ID      string `json:"id"` // installation/app
	App     string `json:"app"`
	Install string `json:"install"`
	Name    string `json:"name"`
	Runtime string `json:"runtime,omitempty"`
	Running bool   `json:"running"`
	Verdict string `json:"verdict"`
	Doors   []Door `json:"doors"`
	// Reach says how it gets at each thing.
	Reach  map[string][]Door `json:"reach"`
	Rights []Right           `json:"rights"`
	// Changed: the user has an override for it.
	Changed bool `json:"changed"`
	// Gained are rights that an update added and nobody has looked at.
	Gained []Right `json:"gained"`
	// Broken: a file of it cannot be read; the rest is still shown.
	Broken bool `json:"broken,omitempty"`

	below []layer
	mine  *keyfile
}

// Apps reads all apps, without what the portals know.
func (rd Reader) Apps() []App {
	out := []App{}
	running := rd.running()
	overrides := func(dir, name string) (*keyfile, bool) {
		k, _, err := readKeyfile(filepath.Join(dir, name))
		if err != nil {
			return &keyfile{}, false
		}
		return k, true
	}
	sys := filepath.Join(rd.System, "overrides")
	for _, in := range rd.installs() {
		ids, _ := os.ReadDir(filepath.Join(in.dir, "app"))
		for _, e := range ids {
			id := e.Name()
			if !validApp(id) || len(out) >= maxApps {
				continue
			}
			dir := filepath.Join(in.dir, "app", id)
			active := filepath.Join(dir, "current/active")
			meta, raw, err := readKeyfile(filepath.Join(active, "metadata"))
			if err != nil || raw == nil {
				if m, _ := filepath.Glob(filepath.Join(dir, "*/*/active/metadata")); err == nil && len(m) == 0 {
					continue // left over from an app that is gone
				}
				out = append(out, App{ID: in.name + "/" + id, App: id, Install: in.name, Name: id, Broken: true, Doors: []Door{}, Rights: []Right{}, Gained: []Right{}, Reach: map[string][]Door{}, mine: &keyfile{}})
				continue
			}
			a := App{ID: in.name + "/" + id, App: id, Install: in.name, Name: id, Running: running[id], Gained: []Right{}}
			a.below = []layer{{FromApp, meta}}
			ok1, ok2 := true, true
			if !in.user { // the administrator's overrides do not count for the user's own installation
				var g, m *keyfile
				g, ok1 = overrides(sys, "global")
				m, ok2 = overrides(sys, id)
				a.below = append(a.below, layer{FromSystem, g}, layer{FromSystem, m})
			}
			g, ok3 := overrides(rd.Mine(), "global")
			mine, ok4 := overrides(rd.Mine(), id)
			a.below, a.mine = append(a.below, layer{FromAll, g}), mine
			a.Broken, a.Changed = !ok1 || !ok2 || !ok3 || !ok4, len(mine.pairs()) > 0
			a.Name, a.Runtime = about(in.dir, id, meta)
			out = append(out, a)
		}
	}
	return out
}

// judge puts the rights together with what the portals know.
func (a *App) judge(p Places, portal []Right) {
	a.Rights = append(combine(append(slices.Clone(a.below), layer{FromMe, a.mine})), portal...)
	a.Verdict, a.Doors = p.verdict(a.Rights)
	a.Reach = p.reaches(a.Rights)
}

// own are the rights in the app's metadata alone.
func (a *App) own() []Right {
	if len(a.below) == 0 {
		return nil
	}
	return combine(a.below[:1])
}

// about finds an app's name in its desktop file.
func about(dir, id string, meta *keyfile) (name, runtime string) {
	name = id
	k, _, err := readKeyfile(filepath.Join(dir, "exports/share/applications", id+".desktop"))
	if err == nil {
		if n, _ := k.get("Desktop Entry", "Name"); n != "" && len(n) <= 200 {
			name = unescape(n)
		}
	}
	v, _ := meta.get("Application", "runtime")
	return name, unescape(v)
}

// running are the apps with an open instance.
func (rd Reader) running() map[string]bool {
	out := map[string]bool{}
	dirs, _ := os.ReadDir(filepath.Join(rd.Run, ".flatpak"))
	for i, d := range dirs {
		if i > 2000 {
			break
		}
		pid, err := os.ReadFile(filepath.Join(rd.Run, ".flatpak", filepath.Base(d.Name()), "pid")) // #nosec G304 -- Flatpak's own folder
		if err != nil || len(pid) > 12 || strings.Trim(string(pid), "0123456789") != "" || len(pid) == 0 {
			continue
		}
		if _, err := os.Stat("/proc/" + string(pid)); err != nil { // #nosec G703 -- digits only, checked above
			continue
		}
		k, _, err := readKeyfile(filepath.Join(rd.Run, ".flatpak", d.Name(), "info"))
		if err != nil {
			continue
		}
		if id, _ := k.get("Application", "name"); validApp(id) {
			out[id] = true
		}
	}
	return out
}

// places reads where the user's folders are.
func (rd Reader) places() Places {
	p := Places{Home: filepath.Clean(rd.Home), Run: rd.Run, Dirs: map[string]string{"DESKTOP": filepath.Join(rd.Home, "Desktop")}}
	f, err := os.Open(filepath.Join(rd.Home, ".config/user-dirs.dirs")) // #nosec G304 -- the user's own
	if err != nil {
		return p
	}
	defer func() { _ = f.Close() }()
	b, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		k, ok1 := strings.CutPrefix(k, "XDG_")
		k, ok2 := strings.CutSuffix(k, "_DIR")
		if !ok || !ok1 || !ok2 || len(p.Dirs) > 20 {
			continue
		}
		v = strings.Trim(v, `"`)
		if rest, ok := strings.CutPrefix(v, "$HOME"); ok {
			v = rd.Home + "/" + rest
		}
		if filepath.IsAbs(v) {
			p.Dirs[k] = filepath.Clean(v)
		}
	}
	return p
}
