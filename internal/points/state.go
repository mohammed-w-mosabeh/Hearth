package points

import (
	"bufio"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/secret"
)

// Unit is one line of systemd's list.
type Unit struct {
	Name   string
	Active string
	Sub    string
}

// Eyes looks at how the system is doing.
type Eyes struct {
	Root  string
	Units func(ctx context.Context) ([]Unit, error)
	Run   Runner
	// Resolve looks up the name of a source; nil error means it works.
	Resolve func(ctx context.Context, host string) error
}

const (
	maxUnits = 2000
	maxPorts = 500
)

// passing are units that come and go by themselves.
var passing = lazyre.New(`^(?:hearth-|run-|session-|user@|user-runtime-dir@|systemd-coredump@|apt-|packagekit|needrestart|man-db|dpkg-)`)

// See takes the state of now.
func (e *Eyes) See(ctx context.Context) State {
	s := State{Kernels: []string{}, Failed: []string{}, Active: []string{}, Ports: []Port{}, Audit: []string{}}
	var un syscall.Utsname
	if syscall.Uname(&un) == nil {
		for _, c := range un.Release {
			if c == 0 {
				break
			}
			s.Kernel += string(rune(byte(c))) // #nosec G115 -- a C string
		}
	}
	files, _ := filepath.Glob(filepath.Join(e.Root, "/boot/vmlinuz-*"))
	for _, f := range files {
		s.Kernels = append(s.Kernels, strings.TrimPrefix(filepath.Base(f), "vmlinuz-"))
	}
	units, _ := e.Units(ctx)
	for _, u := range units {
		if passing.MatchString(u.Name) || safeexec.UnitName(u.Name) != nil || len(s.Failed)+len(s.Active) > maxUnits {
			continue
		}
		switch {
		case u.Active == "failed":
			s.Failed = append(s.Failed, u.Name)
		case u.Active == "active" && u.Sub == "running" && strings.HasSuffix(u.Name, ".service"):
			s.Active = append(s.Active, u.Name)
		}
	}
	slices.Sort(s.Failed)
	slices.Sort(s.Active)
	s.Ports = listening(filepath.Join(e.Root, "/proc"))
	if res, err := e.Run(ctx, "points-audit", "--audit"); err == nil || len(res.Stdout) > 0 {
		s.Audit = lines(string(res.Stdout), 50)
	}
	if host := e.host(); host != "" && e.Resolve != nil {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		ok := e.Resolve(rctx, host) == nil
		cancel()
		s.Resolves = &ok
	}
	return s
}

func lines(text string, limit int) []string {
	out := []string{}
	for l := range strings.SplitSeq(text, "\n") {
		if l = strings.TrimRight(strings.ToValidUTF8(l, "?"), " \r\t"); strings.TrimSpace(l) == "" || len(out) >= limit {
			continue
		}
		if secret.Line(l) {
			l = secret.Mask
		}
		if r := []rune(l); len(r) > 300 {
			l = string(r[:300]) + "…"
		}
		out = append(out, l)
	}
	return out
}

var sourceHost = lazyre.New(`(?m)^(?:URIs: *|deb (?:\[[^\]]*\] *)?)https?://(?:[^/@\s]*@)?([A-Za-z0-9.-]+)`)

// host is the first source's: a name this machine asks for anyway.
func (e *Eyes) host() string {
	files, _ := filepath.Glob(filepath.Join(e.Root, "/etc/apt/sources.list.d/*"))
	for _, f := range append([]string{filepath.Join(e.Root, "/etc/apt/sources.list")}, files...) {
		b, err := os.ReadFile(f) // #nosec G304 -- apt's own folder
		if err != nil {
			continue
		}
		if m := sourceHost.FindSubmatch(b); m != nil && strings.Trim(string(m[1]), "0123456789.") != "" {
			return string(m[1])
		}
	}
	return ""
}

// sockets maps the links of listening sockets to their ports.
func sockets(proc string) map[string]Port {
	inode := map[string]Port{}
	for _, t := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(proc, "net", t)) // #nosec G304 -- /proc
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			w := strings.Fields(sc.Text())
			if len(w) < 10 || w[3] != "0A" {
				continue
			}
			_, port, _ := strings.Cut(w[1], ":")
			b, err := hex.DecodeString(port)
			if err != nil || len(b) != 2 {
				continue
			}
			inode["socket:["+w[9]+"]"] = Port{Proto: "tcp", Port: int(b[0])<<8 | int(b[1])}
		}
		_ = f.Close()
	}
	return inode
}

// listening reads which system services listen for TCP connections.
func listening(proc string) []Port {
	inode, out := sockets(proc), []Port{}
	if len(inode) == 0 {
		return out
	}
	pids, _ := os.ReadDir(proc)
	for _, d := range pids {
		if _, err := strconv.Atoi(d.Name()); err != nil {
			continue
		}
		unit := ""
		fds, _ := os.ReadDir(filepath.Join(proc, d.Name(), "fd"))
		for _, fd := range fds {
			to, err := os.Readlink(filepath.Join(proc, d.Name(), "fd", fd.Name()))
			if err != nil {
				continue
			}
			p, ok := inode[to]
			if !ok {
				continue
			}
			if unit == "" {
				if unit = unitOf(filepath.Join(proc, d.Name(), "cgroup")); unit == "" {
					break // a program of a user: it comes and goes
				}
			}
			if p.Unit = unit; !slices.Contains(out, p) && len(out) < maxPorts {
				out = append(out, p)
			}
		}
	}
	slices.SortFunc(out, func(a, b Port) int { return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Unit, b.Unit)) })
	return out
}

func unitOf(name string) string {
	b, err := os.ReadFile(name) // #nosec G304 -- /proc
	if err != nil {
		return ""
	}
	_, p, ok := strings.Cut(strings.TrimSpace(string(b)), "0::")
	if !ok || !strings.HasPrefix(p, "/system.slice/") {
		return ""
	}
	for d := range strings.SplitSeq(p, "/") {
		if strings.HasSuffix(d, ".service") && !passing.MatchString(d) {
			return d
		}
	}
	return ""
}

// display is the unit that brings the login screen, if there is one.
func (e *Eyes) display() string {
	to, err := os.Readlink(filepath.Join(e.Root, "/etc/systemd/system/display-manager.service"))
	if err != nil {
		return ""
	}
	return path.Base(to)
}

// installed reports whether a unit still has a file: one that went with its
// package has not stopped, it is gone.
func (e *Eyes) installed(unit string) bool {
	name, inst, _ := strings.Cut(strings.TrimSuffix(unit, ".service"), "@")
	if inst != "" {
		unit = name + "@.service"
	}
	for _, d := range []string{"/etc/systemd/system", "/run/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system"} {
		if _, err := os.Stat(filepath.Join(e.Root, d, unit)); err == nil {
			return true
		}
	}
	return false
}

// Compare names what works no longer.
func (e *Eyes) Compare(ctx context.Context, before, now State) []Trouble {
	out := []Trouble{}
	display := e.display()
	named := map[string]bool{}
	add := func(kind, unit string) {
		if unit == display || unit == "display-manager.service" {
			kind = "display"
		}
		t := Trouble{Kind: kind, Unit: unit}
		if res, err := e.Run(ctx, "journalctl-tail", safeexec.UnitTail(unit)...); err == nil {
			t.Lines = lines(string(res.Stdout), 20)
		}
		named[unit] = true
		out = append(out, t)
	}
	for _, u := range now.Failed {
		if !slices.Contains(before.Failed, u) {
			add("failed", u)
		}
	}
	for _, u := range before.Active {
		if !named[u] && !slices.Contains(now.Active, u) && !slices.Contains(now.Failed, u) && e.installed(u) {
			add("stopped", u)
		}
	}
	for _, p := range before.Ports {
		if !named[p.Unit] && !slices.Contains(now.Ports, p) && e.installed(p.Unit) {
			out = append(out, Trouble{Kind: "port", Unit: p.Unit, Port: p.Port})
		}
	}
	if before.Resolves != nil && *before.Resolves && now.Resolves != nil && !*now.Resolves {
		out = append(out, Trouble{Kind: "names"})
	}
	if l := slices.DeleteFunc(slices.Clone(now.Audit), func(l string) bool { return slices.Contains(before.Audit, l) }); len(l) > 0 {
		out = append(out, Trouble{Kind: "audit", Lines: l})
	}
	return out[:min(len(out), 100)]
}

// Watcher looks at the system after an update.
type Watcher struct {
	Store    *Store
	Root     string
	See      func(ctx context.Context) State
	Compare  func(ctx context.Context, before, now State) []Trouble
	Snapshot func() string
	// Busy reports whether a package program still works.
	Busy func() bool
	Wait func(ctx context.Context, d time.Duration) error
}

// Looks are taken this long after the update: some services fail late.
const (
	firstLook  = 8 * time.Second
	secondLook = 25 * time.Second
)

// Check compares the system with the point that was made before the update,
// and records what the update did. Without an open point it does nothing.
func (w *Watcher) Check(ctx context.Context) error {
	b, err := readFile(filepath.Join(w.Store.Dir, openFile))
	if err != nil {
		return nil // nothing to look at
	}
	id := strings.TrimSpace(string(b))
	p, err := w.Store.Point(id)
	if err != nil {
		_ = os.Remove(filepath.Join(w.Store.Dir, openFile))
		return nil
	}
	for w.Busy() {
		if err := w.Wait(ctx, time.Second); err != nil {
			return err
		}
	}
	var trouble []Trouble
	for _, d := range []time.Duration{firstLook, secondLook} {
		if err := w.Wait(ctx, d); err != nil {
			return err
		}
		trouble = w.Compare(ctx, p.State, w.See(ctx)) // the last look counts
	}
	done, err := w.Store.Lock()
	for errors.Is(err, ErrBusy) {
		if werr := w.Wait(ctx, time.Second); werr != nil {
			return werr
		}
		done, err = w.Store.Lock()
	}
	if err != nil {
		return err
	}
	defer done()
	if p, err = w.Store.Point(id); err != nil {
		return err
	}
	old, err := w.Store.Packages(id)
	if err != nil {
		return err
	}
	now, _, err := installed(w.Root)
	if err != nil {
		return err
	}
	p.Changes = settle(p.Changes, old, now)
	p.After = &After{Time: w.Store.Now().UnixMilli(), Health: Health{Time: w.Store.Now().UnixMilli(), OK: len(trouble) == 0, Trouble: trouble}}
	if w.Snapshot != nil {
		p.After.Snapshot = w.Snapshot()
	}
	if err := w.Store.update(p); err != nil {
		return err
	}
	return os.Remove(filepath.Join(w.Store.Dir, openFile))
}

// settle turns what was planned into what happened.
func settle(planned []Change, old, now []Package) []Change {
	was, is := map[string]string{}, map[string]string{}
	for _, p := range old {
		was[p.ID()] = p.Version
	}
	for _, p := range now {
		is[p.ID()] = p.Version
	}
	out, seen := []Change{}, map[string]bool{}
	for _, c := range planned {
		c.New, seen[c.ID()] = is[c.ID()], true
		out = append(out, c)
	}
	for _, p := range old {
		if v := is[p.ID()]; v != p.Version && !seen[p.ID()] {
			out = append(out, Change{Name: p.Name, Arch: p.Arch, Old: p.Version, New: v, Not: NotAsked})
		}
	}
	for _, p := range now {
		if was[p.ID()] == "" && !seen[p.ID()] {
			out = append(out, Change{Name: p.Name, Arch: p.Arch, New: p.Version})
		}
	}
	return out
}

// Listens reports whether anything listens on a TCP port.
func Listens(proc string, port int) bool {
	for _, p := range sockets(proc) {
		if p.Port == port {
			return true
		}
	}
	return false
}
