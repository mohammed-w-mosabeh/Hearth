package mcp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// How long, and how much at most, of what was sent can be opened.
const (
	keepSent    = time.Hour
	maxSentSize = 64 << 20
)

// sent keeps for an hour exactly what each call sent, one 0600 file for each
// in a folder that hearthd's own backups leave out. A timer runs only while
// there is something to delete.
type sent struct {
	dir string
	now func() time.Time

	mu    sync.Mutex
	timer *time.Timer
	done  bool
}

func newSent(dir string, now func() time.Time) *sent {
	s := &sent{dir: dir, now: now}
	s.sweep()
	return s
}

func (s *sent) path(id int64) string { return filepath.Join(s.dir, strconv.FormatInt(id, 10)+".json") }

func (s *sent) keep(id int64, b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writePrivate(s.path(id), b); err == nil && s.timer == nil && !s.done {
		s.timer = time.AfterFunc(keepSent/12, s.sweep)
	}
}

// open returns what was sent, or false once the hour is over.
func (s *sent) open(id int64) ([]byte, bool) {
	fi, err := os.Lstat(s.path(id))
	if err != nil || s.now().Sub(fi.ModTime()) >= keepSent {
		return nil, false
	}
	b, err := os.ReadFile(s.path(id))
	return b, err == nil
}

func (s *sent) has(id int64) bool {
	fi, err := os.Lstat(s.path(id))
	return err == nil && s.now().Sub(fi.ModTime()) < keepSent
}

// sweep deletes what is over, the oldest first also what is too much, and
// comes back while something is left.
func (s *sent) sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	l, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return
	}
	left, size := 0, int64(0)
	for i := len(l) - 1; i >= 0; i-- { // by name, so nearly the newest first
		if !strings.HasSuffix(l[i].Name(), ".json") && !strings.HasPrefix(l[i].Name(), ".new-") {
			continue
		}
		fi, err := l[i].Info()
		if err != nil {
			continue
		}
		size += fi.Size()
		if s.now().Sub(fi.ModTime()) >= keepSent-time.Minute || size > maxSentSize {
			_ = os.Remove(filepath.Join(s.dir, l[i].Name()))
			continue
		}
		left++
	}
	if left > 0 && !s.done {
		s.timer = time.AfterFunc(keepSent/12, s.sweep)
	}
}

func (s *sent) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}
