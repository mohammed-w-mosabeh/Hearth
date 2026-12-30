package confhist

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Session is one time that someone was root, through sudo, su, pkexec or a
// login. To is a guess where the journal does not say when it ended.
type Session struct {
	From, To time.Time
	UID      int64
}

const (
	sessionReach = 24 * time.Hour // sessions that began this long before still count
	pkexecReach  = time.Hour      // pkexec never logs its end
)

var (
	sessionOpened = lazyre.New(`^pam_unix\((sudo|sudo-i|su|su-l|pkexec|polkit-1|sshd|login)[a-z:-]*:session\): session opened for user root(?:\(uid=0\))? by [^()]{0,64}\(uid=(\d{1,10})\)`)
	sessionClosed = lazyre.New(`^pam_unix\((?:sudo|sudo-i|su|su-l|pkexec|polkit-1|sshd|login)[a-z:-]*:session\): session closed for user root$`)
)

// ParseSessions reads journalctl's JSON lines, oldest first. Everything but
// the start and end of root's sessions is dropped unread.
func ParseSessions(out []byte, now time.Time) []Session {
	var list []Session
	open := map[string]int{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 256<<10)
	for sc.Scan() {
		var l struct {
			Time    string `json:"__REALTIME_TIMESTAMP"`
			PID     string `json:"_PID"`
			Message any    `json:"MESSAGE"`
		}
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		msg, _ := l.Message.(string)
		us, err := strconv.ParseInt(l.Time, 10, 64)
		if err != nil || us < 0 {
			continue
		}
		at := time.UnixMicro(us)
		if m := sessionOpened.FindStringSubmatch(msg); m != nil {
			uid, err := strconv.ParseInt(m[2], 10, 64)
			if err != nil {
				continue
			}
			s := Session{From: at, To: now, UID: uid}
			if m[1] == "pkexec" || m[1] == "polkit-1" {
				s.To = at.Add(pkexecReach)
			}
			open[l.PID] = len(list)
			list = append(list, s)
		} else if sessionClosed.MatchString(msg) {
			if i, ok := open[l.PID]; ok {
				list[i].To = at
				delete(open, l.PID)
			}
		}
	}
	return list
}

// Window is a time in which Hearth itself wrote to /etc.
type Window struct {
	Method string `json:"method"`
	From   int64  `json:"from"` // Unix ms
	To     int64  `json:"to"`
}

const (
	windowsFile = "hearth.jsonl"
	maxWindows  = 2000
)

// Record adds a window. The file is short: old lines go.
func (s *Store) Record(w Window) error {
	if err := s.init(); err != nil {
		return err
	}
	list := s.Windows(time.Time{})
	list = append(list, w)
	if len(list) > maxWindows {
		list = slices.Delete(list, 0, len(list)-maxWindows)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, x := range list {
		if err := enc.Encode(x); err != nil {
			return err
		}
	}
	return write(filepath.Join(s.Dir, windowsFile), b.Bytes(), false)
}

// Windows lists the windows that ended after since.
func (s *Store) Windows(since time.Time) []Window {
	f, err := os.Open(filepath.Join(s.Dir, windowsFile))
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	return readWindows(f, func(b []byte) (Window, bool) {
		var w Window
		err := json.Unmarshal(b, &w)
		return w, err == nil && w.To >= since.UnixMilli()
	})
}

func readWindows(f *os.File, parse func([]byte) (Window, bool)) []Window {
	var out []Window
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 16<<10), 128<<10)
	for sc.Scan() {
		if w, ok := parse(sc.Bytes()); ok {
			out = append(out, w)
		}
	}
	return out
}

// helperReach is how long one command of hearth-fixd may write.
const helperReach = 15 * time.Minute

// HelperWindows reads when hearth-fixd changed something, from the helpers'
// audit log, which has the time each command ended. from is when the last
// snapshot was taken: hearth-fixd has one taken right before it writes.
func HelperWindows(log string, from time.Time) []Window {
	f, err := os.Open(log) // #nosec G304 -- a fixed path
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	return readWindows(f, func(b []byte) (Window, bool) {
		var e struct {
			TS     time.Time `json:"ts"`
			Helper string    `json:"helper"`
			Cmd    string    `json:"cmd"`
		}
		if json.Unmarshal(b, &e) != nil || e.Helper != "fixd" || e.TS.Before(from) || !writesEtc[e.Cmd] {
			return Window{}, false
		}
		start := e.TS.Add(-helperReach)
		if start.Before(from) {
			start = from
		}
		return Window{Method: "tabib." + e.Cmd, From: start.UnixMilli(), To: e.TS.UnixMilli()}, true
	})
}
