package fullpoint

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/grubcfg"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// RescueInit starts hearth-rescue instead of the system: nothing of what may
// be broken is needed then, neither systemd nor a library nor a password that
// was never set.
const RescueInit = "init=/usr/bin/" + rescueName

const rescueID = "hearth-rescue"

// InMenu reports whether GRUB offers it.
func (m *Machine) InMenu() bool { return strings.Contains(m.read("boot/grub/grub.cfg"), RescueInit) }

var timeoutRe = lazyre.New(`(?m)^\s*set timeout=(\d+)\s*$`)

// Card gathers what to do on this machine when it does not start.
func (m *Machine) Card(place string) Card {
	c := Card{UEFI: m.has("sys/firmware/efi")}
	for l := range strings.Lines(m.read("etc/os-release")) {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			c.System = shown(strings.Trim(v, "\"\n"))
		}
	}
	c.Model = shown(strings.TrimSpace(m.read("sys/class/dmi/id/sys_vendor")) + " " + strings.TrimSpace(m.read("sys/class/dmi/id/product_name")))
	cfg := m.read("boot/grub/grub.cfg")
	c.Hidden = strings.Contains(cfg, "set timeout_style=hidden")
	if l := timeoutRe.FindAllStringSubmatch(cfg, -1); len(l) > 0 { // the last is the one for a usual start
		c.Seconds, _ = strconv.Atoi(l[len(l)-1][1])
	}
	c.Hidden = c.Hidden || c.Seconds == 0
	for l := range strings.Lines(m.read("etc/shadow")) {
		if v, ok := strings.CutPrefix(l, "root:"); ok {
			hash, _, _ := strings.Cut(v, ":")
			c.RootLocked = hash == "" || strings.ContainsAny(hash[:1], "!*") // only that is kept
		}
	}
	if place != "" {
		c.Beside = filepath.Join(place, rescueName)
	}
	return c
}

func shown(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s))
	return s[:min(len(s), 120)]
}

// MenuEntry is GRUB's entry for hearth-rescue, made after the first entry of
// the menu. It is empty while full points are off.
func (m *Machine) MenuEntry(s *Store) (string, error) {
	if !s.Settings().On {
		return "", nil
	}
	cfg := m.read("boot/grub/grub.cfg.new") // what update-grub has written so far
	e := grubcfg.Default(cfg)
	if e == nil {
		e = grubcfg.Default(m.read("boot/grub/grub.cfg"))
	}
	if e == nil {
		return "", errors.New("the menu has no entry to go by")
	}
	b := "menuentry 'Hearth rescue: go back to a restore point' --id " + rescueID + " {\n"
	for _, l := range e.Body {
		if l == e.Options {
			words := slices.DeleteFunc(strings.Fields(l), func(w string) bool {
				return w == "quiet" || w == "splash" || strings.HasPrefix(w, "init=") || strings.HasPrefix(w, "$vt_handoff")
			})
			l = "\t" + strings.Join(words, " ") + " " + RescueInit + " panic=30"
		}
		if strings.TrimSpace(l) != "savedefault" { // it never becomes the usual entry
			b += l + "\n"
		}
	}
	return b + "}\n", nil
}

// PreviousKernel is the newest kernel in the menu that is not the one that
// starts by itself, and its entry.
func (m *Machine) PreviousKernel() (release, entry string) {
	cfg := m.read("boot/grub/grub.cfg")
	first := grubcfg.Default(cfg)
	if first == nil || !strings.Contains(cfg, grubcfg.Forgets) || !m.Restartable() {
		return "", ""
	}
	for _, e := range grubcfg.Entries(cfg) {
		if e.Kernel != "" && e.Kernel != first.Kernel && !e.Recovery() {
			if id := grubcfg.ForKernel(cfg, e.Kernel, rescueID); id != "" {
				return e.Kernel, id
			}
		}
	}
	return "", ""
}

// StartOnce chooses a menu entry for the next start.
func (m *Machine) StartOnce(entry string) error {
	return grubcfg.ChooseOnce(filepath.Join(m.Root, "boot/grub/grubenv"), entry)
}

// Adopt learns of the points beside the program itself, for when root's own
// list is what was lost.
func (s *Store) Adopt(dir string) int {
	var c Settings
	if len(s.points()) > 0 || getJSON(filepath.Join(dir, settingsFile), &c) != nil || c.Provider != ByCopy {
		return 0
	}
	if os.MkdirAll(filepath.Join(s.Dir, pointsDir), 0o700) != nil || s.Put(settingsFile, c) != nil {
		return 0
	}
	n := 0
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		var p Point
		if idRe.MatchString(e.Name()) && getJSON(filepath.Join(dir, e.Name(), "point.json"), &p) == nil && p.ID == e.Name() && s.save(&p) == nil {
			n++
		}
	}
	var r Restoring
	if getJSON(filepath.Join(dir, restoringFile), &r) == nil {
		_ = s.Put(restoringFile, r)
	}
	return n
}

func (s *Store) points() []string {
	l, _ := filepath.Glob(filepath.Join(s.Dir, pointsDir, "*.json"))
	return l
}
