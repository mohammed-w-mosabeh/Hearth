package netd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Ledger is what each app has used on each network, per day. Day and
// cycle caps are judged by it, so they hold across sessions and reboots,
// and while hearthd is not running. Two files under
// /var/lib/hearth/netd: usage.json holds the current day and is written
// with the state file (once a minute while metered); usage-days.json holds
// the days before it and is written when a day ends. The daemon's loop is
// the ledger's only user.
type Ledger struct {
	Path, DaysPath string

	nets      map[string]*netUsage
	daysDirty bool
}

type netUsage struct {
	Day  string           `json:"day"`
	Apps map[string]int64 `json:"apps"` // this day's bytes, both ways
	Seen string           `json:"seen"`

	days map[string]map[string]int64 // finished days
	// The cycle's finished days, summed for cycleStart.
	cycleStart string
	past       map[string]int64
	pastTotal  int64
}

const (
	// maxLedgerApps bounds one network's day; what more apps use is
	// booked as Unknown.
	maxLedgerApps = 2048
	// keepDays covers the longest billing cycle, whichever day it starts.
	keepDays = 32
)

// Load reads both files; a damaged one is set aside.
func (l *Ledger) Load() error {
	l.nets = map[string]*netUsage{}
	var nets map[string]*netUsage
	var days map[string]map[string]map[string]int64
	err := errors.Join(readJSON(l.Path, &nets), readJSON(l.DaysPath, &days))
	for k, n := range nets {
		if n != nil && uuidRE.MatchString(k) && validDay(n.Day) {
			l.nets[k] = &netUsage{Day: n.Day, Seen: n.Seen, Apps: cleanDay(n.Apps), days: map[string]map[string]int64{}}
		}
	}
	for k, ds := range days {
		if !uuidRE.MatchString(k) {
			continue
		}
		n := l.nets[k]
		if n == nil {
			n = &netUsage{Apps: map[string]int64{}, days: map[string]map[string]int64{}}
			l.nets[k] = n
		}
		for d, apps := range ds {
			if validDay(d) && d != n.Day {
				n.days[d] = cleanDay(apps)
			}
		}
	}
	return err
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path) // #nosec G304 -- netd's own files
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		_ = os.Rename(path, path+".bad")
		return fmt.Errorf("%s unreadable, set aside: %w", path, err)
	}
	return nil
}

func validDay(d string) bool {
	_, err := time.Parse(time.DateOnly, d)
	return err == nil
}

func cleanDay(in map[string]int64) map[string]int64 {
	out := map[string]int64{}
	for k, v := range in {
		if keyRE.MatchString(k) && v > 0 && len(out) <= maxLedgerApps {
			out[k] = v
		}
	}
	return out
}

// Save writes the current day, after the finished ones if one was added:
// a cut between the two files leaves a day in both, and Load takes it
// once.
func (l *Ledger) Save() error {
	if l.daysDirty {
		days := map[string]map[string]map[string]int64{}
		for k, n := range l.nets {
			if len(n.days) > 0 {
				days[k] = n.days
			}
		}
		b, err := json.Marshal(days)
		if err != nil {
			return err
		}
		if err := writeAtomic(l.DaysPath, append(b, '\n')); err != nil {
			return err
		}
		l.daysDirty = false
	}
	b, err := json.Marshal(l.nets)
	if err != nil {
		return err
	}
	return writeAtomic(l.Path, append(b, '\n'))
}

// at returns a network's usage for the day and cycle holding now.
func (l *Ledger) at(uuid string, now time.Time, startDay int64) *netUsage {
	if l.nets == nil {
		l.nets = map[string]*netUsage{}
	}
	n := l.nets[uuid]
	if n == nil {
		if len(l.nets) >= MaxNetworks {
			l.dropOldest()
		}
		n = &netUsage{Apps: map[string]int64{}, days: map[string]map[string]int64{}}
		l.nets[uuid] = n
	}
	n.Seen = now.UTC().Format(time.RFC3339)
	today := now.Format(time.DateOnly)
	if n.Day != today {
		if n.Day != "" && len(n.Apps) > 0 {
			n.days[n.Day] = n.Apps
			l.daysDirty = true
		}
		// A clock set back finds the day it left.
		n.Day, n.Apps = today, n.days[today]
		if n.Apps == nil {
			n.Apps = map[string]int64{}
		}
		delete(n.days, today)
		oldest := now.AddDate(0, 0, -keepDays).Format(time.DateOnly)
		maps.DeleteFunc(n.days, func(d string, _ map[string]int64) bool { return d < oldest })
		n.cycleStart = ""
	}
	if start := proto.CycleStart(now, startDay).Format(time.DateOnly); n.cycleStart != start {
		n.cycleStart, n.past, n.pastTotal = start, map[string]int64{}, 0
		for d, apps := range n.days {
			if d < start || d > today {
				continue
			}
			for k, v := range apps {
				n.past[k] += v
				n.pastTotal += v
			}
		}
	}
	return n
}

func (l *Ledger) dropOldest() {
	oldest := ""
	for k, n := range l.nets {
		if oldest == "" || n.Seen < l.nets[oldest].Seen {
			oldest = k
		}
	}
	delete(l.nets, oldest)
	l.daysDirty = true
}

// add books bytes for an app. They are negative when traffic counted as
// Unknown gets its name.
func (n *netUsage) add(key string, bytes int64) {
	if bytes == 0 {
		return
	}
	if _, ok := n.Apps[key]; !ok && len(n.Apps) >= maxLedgerApps {
		key = UnknownKey
	}
	if v := n.Apps[key] + bytes; v > 0 {
		n.Apps[key] = v
	} else {
		delete(n.Apps, key)
	}
}

// app returns an app's bytes today and this cycle.
func (n *netUsage) app(key string) (day, cycle int64) {
	return n.Apps[key], n.past[key] + n.Apps[key]
}

// total is the network's bytes this cycle.
func (n *netUsage) total() int64 {
	t := n.pastTotal
	for _, v := range n.Apps {
		t += v
	}
	return t
}
