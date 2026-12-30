package fixd

import (
	"regexp"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/sysroot"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

const maxLogLine = 300

// What a kernel line can carry about the person or this one machine.
var scrubs = []struct {
	re *lazyre.Regexp
	to string
}{
	{lazyre.New(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`), "<uuid>"},
	{lazyre.New(`(?i)\b(?:[0-9a-f]{2}[:-]){5,}[0-9a-f]{2}\b`), "<mac>"},
	{lazyre.New(`(?i)\b(serial(?:[ _-]?(?:number|no|num))?\.?\s*[:=]\s*)\S.*$`), "${1}<serial>"},
	{lazyre.New(`(?i)\b(s/n\s*[:=]?\s*)\S+`), "${1}<serial>"},
	{lazyre.New(`\b\d{1,3}(?:\.\d{1,3}){3}\b`), "<ip>"},
	{lazyre.New(`(?i)\b(?:[0-9a-f]{1,4}:){4,7}(?::|[0-9a-f]{1,4})\b`), "<ip>"},
	{lazyre.New(`(/home/)[^/\s]+`), "${1}<user>"},
}

// Scrubber removes addresses, serial numbers and names from log lines.
type Scrubber struct {
	names []*regexp.Regexp
}

// NewScrubber also removes each of names (the hostname, a user name) where
// it stands as a word. Very short names are left: they would eat ordinary
// words.
func NewScrubber(names ...string) *Scrubber {
	s := &Scrubber{}
	for _, n := range names {
		if n = strings.TrimSpace(n); len(n) < 3 || n == "localhost" || n == "root" {
			continue
		}
		s.names = append(s.names, regexp.MustCompile(`(?i)(^|[^0-9A-Za-z])`+regexp.QuoteMeta(n)+`($|[^0-9A-Za-z])`))
	}
	return s
}

// Line returns line without what identifies the machine or its user.
func (s *Scrubber) Line(line string) string {
	// One clean line first: a newline or an escape would end a pattern
	// early.
	line = sysroot.Clean(line, maxLogLine*4)
	for _, r := range scrubs {
		line = r.re.ReplaceAllString(line, r.to)
	}
	for _, re := range s.names {
		// Twice: neighbouring matches share their separator.
		line = re.ReplaceAllString(line, "${1}<name>${2}")
		line = re.ReplaceAllString(line, "${1}<name>${2}")
	}
	return sysroot.Clean(line, maxLogLine)
}

// hostScrubber knows the machine's hostname.
func hostScrubber(r *sysroot.Root, more ...string) *Scrubber {
	host := r.Text("etc/hostname")
	short, _, _ := strings.Cut(host, ".")
	return NewScrubber(append([]string{host, short}, more...)...)
}
