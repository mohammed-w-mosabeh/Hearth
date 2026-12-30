package updwhy

import (
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/debver"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Entry is one version of a changelog or a NEWS file.
type Entry struct {
	Version string   `json:"version"`
	Suite   string   `json:"suite"`
	Urgency string   `json:"urgency,omitempty"`
	Date    string   `json:"date,omitempty"`
	Text    string   `json:"text"`
	CVEs    []string `json:"cves"`
}

const (
	maxEntries   = 100
	maxEntryText = 16 << 10
	// MaxChangelog bounds the file that is read.
	MaxChangelog = 8 << 20
)

var (
	entryRe = lazyre.New(`^[a-z0-9][a-z0-9+.-]* \(([^()\s]{1,100})\) ([^;]{1,200});(.*)$`)
	cveRe   = lazyre.New(`CVE-(?:19|20)\d\d-\d{4,7}`)
	urgency = lazyre.New(`urgency=([a-z]+)`)
)

// ParseChangelog returns the entries newer than the given version, newest
// first, and whether there were more than it keeps.
func ParseChangelog(text, newerThan string) (list []Entry, more bool) {
	list = []Entry{}
	var cur *Entry
	var body strings.Builder
	flush := func() {
		if cur == nil {
			return
		}
		cur.Text = strings.Trim(body.String(), "\n")
		cur.CVEs = cveRe.FindAllString(cur.Text, 200)
		slices.Sort(cur.CVEs)
		cur.CVEs = slices.Compact(cur.CVEs)
		if cur.CVEs == nil {
			cur.CVEs = []string{}
		}
		list, cur = append(list, *cur), nil
		body.Reset()
	}
	for l := range strings.SplitSeq(text, "\n") {
		l = strings.TrimRight(l, " \r\t")
		if m := entryRe.FindStringSubmatch(l); m != nil {
			flush()
			if debver.Compare(m[1], newerThan) <= 0 {
				return list, false
			}
			if len(list) >= maxEntries {
				return list, true
			}
			cur = &Entry{Version: m[1], Suite: strings.TrimSpace(m[2])}
			if u := urgency.FindStringSubmatch(m[3]); u != nil {
				cur.Urgency = u[1]
			}
			continue
		}
		if cur == nil {
			continue
		}
		if rest, ok := strings.CutPrefix(l, " -- "); ok {
			if _, date, ok := strings.Cut(rest, ">  "); ok {
				cur.Date = clip(date, 60)
			}
			flush()
			continue
		}
		if body.Len() < maxEntryText {
			body.WriteString(clip(l, 2000))
			body.WriteByte('\n')
		}
	}
	flush()
	return list, false
}
