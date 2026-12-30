package confhist

import (
	"bufio"
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Sources are where a cause can be found. Zero values mean the system's.
type Sources struct {
	Log  string // folder with dpkg.log
	Info string // dpkg's lists of files
	// Sessions lists when someone was root, since a time. It carries no
	// command, only the times and the user.
	Sessions func(ctx context.Context, since time.Time) []Session
	// Windows are the times Hearth itself wrote, oldest first.
	Windows func(since time.Time) []Window
}

const (
	runGap   = 90 * time.Second // of silence in dpkg's log ends a run
	runTail  = 15 * time.Second // hooks that apt starts after dpkg
	maxNames = 6
)

// writesEtc are the commands of hearth-fixd that write to /etc.
var writesEtc = map[string]bool{"ApplyRecipe": true, "Revert": true}

// dpkgRun is one stretch of dpkg's work.
type dpkgRun struct {
	from, to time.Time
	at       []time.Time       // the seconds with a line in the log
	pkgs     map[string]string // name -> version now in place, "" when removed
}

var dpkgLogLine = lazyre.New(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) (\S+)(?: (\S+) (\S+)(?: (\S+))?)?`)

// dpkgRuns reads the runs that touch the time after since. The log has local
// time in whole seconds.
func dpkgRuns(dir string, since time.Time) []dpkgRun {
	var out []dpkgRun
	for _, name := range []string{"dpkg.log.1", "dpkg.log"} {
		f, err := os.Open(filepath.Join(dir, name)) // #nosec G304 -- two fixed names
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 64<<10)
		for sc.Scan() {
			m := dpkgLogLine.FindStringSubmatch(sc.Text())
			if m == nil {
				continue
			}
			t, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local)
			if err != nil || t.Before(since.Add(-runGap)) {
				continue
			}
			if n := len(out); n == 0 || t.Sub(out[n-1].to) > runGap || t.Before(out[n-1].from) {
				out = append(out, dpkgRun{from: t, to: t, pkgs: map[string]string{}})
			}
			r := &out[len(out)-1]
			if r.to = t; len(r.at) == 0 || !r.at[len(r.at)-1].Equal(t) {
				r.at = append(r.at, t)
			}
			pkg, _, _ := strings.Cut(m[3], ":")
			switch m[2] {
			case "install", "upgrade":
				r.pkgs[pkg] = m[5]
			case "configure":
				r.pkgs[pkg] = m[4]
			case "remove", "purge":
				r.pkgs[pkg] = ""
			}
		}
		_ = f.Close()
	}
	return slices.DeleteFunc(out, func(r dpkgRun) bool { return len(r.pkgs) == 0 })
}

// Owners finds the packages that own paths below /etc: all, or those in want.
func Owners(info string, want map[string]bool) map[string]string {
	out := map[string]string{}
	files, err := os.ReadDir(info)
	if err != nil {
		return out
	}
	for _, f := range files {
		pkg, ok := strings.CutSuffix(f.Name(), ".list")
		if !ok {
			continue
		}
		pkg, _, _ = strings.Cut(pkg, ":")
		etcLines(filepath.Join(info, f.Name()), func(p string) {
			if want == nil || want[p] {
				out[p] = pkg
			}
		})
	}
	return out
}

// etcLines calls f for each line of file that is a path below /etc.
func etcLines(file string, f func(p string)) {
	h, err := os.Open(file) // #nosec G304 -- in dpkg's own folder
	if err != nil {
		return
	}
	defer func() { _ = h.Close() }()
	sc := bufio.NewScanner(h)
	sc.Buffer(make([]byte, 16<<10), 64<<10)
	for sc.Scan() {
		if p, ok := strings.CutPrefix(sc.Text(), "/etc/"); ok {
			f(p)
		}
	}
}

// explain gives each change its time and cause. since is the snapshot
// before: nothing older can have caused it.
func (src Sources) explain(ctx context.Context, list []Change, now map[string]*Entry, since time.Time) {
	if len(list) == 0 {
		return
	}
	runs := dpkgRuns(src.Log, since)
	want := map[string]bool{}
	for i := range list {
		c := &list[i]
		c.When = changedAt(c, now)
		want[c.At().Path] = true
	}
	var own map[string]string
	if len(runs) > 0 {
		own = Owners(src.Info, want)
	}
	var windows []Window
	if src.Windows != nil {
		windows = src.Windows(since)
	}
	var sessions []Session
	asked := false
	root := func(t time.Time) *Session {
		if !asked && src.Sessions != nil {
			sessions, asked = src.Sessions(ctx, since.Add(-sessionReach)), true
		}
		return becameRoot(sessions, t)
	}
	for i := range list {
		c := &list[i]
		t := time.UnixMilli(c.When)
		if c.When > 0 {
			if w := inWindow(windows, t); w != nil {
				c.Cause = Cause{Kind: CauseHearth, Names: []string{w.Method}}
				continue
			}
			r := during(runs, t)
			if r != nil {
				c.Cause = r.cause(own[c.At().Path])
				if c.Cause.Owner {
					continue
				}
			}
			// Someone who was root while dpkg did nothing did it by hand,
			// however soon after an installation.
			s := root(t)
			if r != nil && (s == nil || r.worked(s)) {
				continue
			}
			if s != nil {
				c.Cause = Cause{Kind: CauseHand, UID: s.UID}
				continue
			}
		}
		c.Cause = Cause{Kind: CauseUnknown}
	}
}

// changedAt is when a path last changed: its own ctime, which no program can
// set, or for a removed one that of the folder it was in.
func changedAt(c *Change, now map[string]*Entry) int64 {
	if c.New != nil {
		return c.New.Ctime / 1e6
	}
	for d := path.Dir(c.Old.Path); d != "."; d = path.Dir(d) {
		if e := now[entryID(d)]; e != nil {
			return e.Ctime / 1e6
		}
	}
	return 0
}

func during(runs []dpkgRun, t time.Time) *dpkgRun {
	for i := range runs {
		if r := &runs[i]; !t.Before(r.from.Add(-time.Second)) && !t.After(r.to.Add(runTail)) {
			return r
		}
	}
	return nil
}

// worked reports whether dpkg did anything during a session.
func (r *dpkgRun) worked(s *Session) bool {
	return slices.ContainsFunc(r.at, func(t time.Time) bool {
		return !t.Before(s.From.Add(-time.Second)) && !t.After(s.To.Add(time.Second))
	})
}

func (r *dpkgRun) cause(owner string) Cause {
	label := func(p string) string {
		if v := r.pkgs[p]; v != "" {
			return p + " " + v
		}
		return p
	}
	if _, ok := r.pkgs[owner]; ok && owner != "" {
		return Cause{Kind: CausePackage, Names: []string{label(owner)}, Owner: true}
	}
	var names []string
	for p := range r.pkgs {
		names = append(names, label(p))
	}
	slices.Sort(names)
	if len(names) > maxNames {
		names = append(names[:maxNames], "…")
	}
	return Cause{Kind: CausePackage, Names: names}
}

// becameRoot finds the last session that was open at t.
func becameRoot(list []Session, t time.Time) *Session {
	var best *Session
	for i := range list {
		s := &list[i]
		if !s.From.After(t.Add(time.Second)) && !s.To.Before(t.Add(-5*time.Second)) && (best == nil || s.From.After(best.From)) {
			best = s
		}
	}
	return best
}

func inWindow(list []Window, t time.Time) *Window {
	for i := range list {
		if w := &list[i]; t.UnixMilli() >= w.From-20 && t.UnixMilli() <= w.To+20 {
			return w
		}
	}
	return nil
}
