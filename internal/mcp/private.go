package mcp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/secret"
)

// What a placeholder stands for: it starts with one of these.
const (
	wordUser  = "user"
	wordHost  = "host"
	wordWifi  = "wifi"
	wordEmail = "email"
	wordIP    = "ip"
	wordMAC   = "mac"
)

const (
	maxWords = 1000
	maxBack  = 5000
)

// common are names that point at nobody: replacing them would only make the
// text harder to follow.
var common = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`admin adm all any app apps backup bin cache computer container data debian default desktop
		dns docker ext fedora gateway guest hearth home host hosts internal ip ipv4 ipv6 kali kubernetes lan laptop
		linux local localdomain localhost log logs machine main me mint my nas net network nobody none office pc phone pi pop-os print
		printer private proxy public raspberrypi root router samba self server service shared switch system tailscale
		test tester the this tv ubuntu unknown user users web wifi wlan workstation`) {
		m[w] = true
	}
	return m
}()

var (
	emailRe = lazyre.New(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.([A-Za-z]{2,24})\b`)
	macRe   = lazyre.New(`\b[0-9A-Fa-f]{2}(?:[:-][0-9A-Fa-f]{2}){5}\b`)
	ip4Re   = lazyre.New(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)
	ip6Re   = lazyre.New(`[0-9A-Fa-f]{0,4}:[0-9A-Fa-f:]*:[0-9A-Fa-f.:]*`)
	homeRe  = lazyre.New(`(/home/|/media/|/run/media/|\\Users\\|/Users/)([^/\\\s"':,;)\]}]+)`)
	holder  = lazyre.New(`\b(?:user|host|wifi|email|ip|mac)-[a-z2-7]{6}\b`)
	unitEnd = map[string]bool{"service": true, "socket": true, "timer": true, "mount": true, "automount": true, "target": true,
		"slice": true, "scope": true, "path": true, "device": true, "swap": true}
)

// Private replaces what would tell who and where somebody is. The same thing
// always becomes the same placeholder, so a program can still tell two of
// them apart and follow one through several answers.
type Private struct {
	key []byte

	mu    sync.Mutex
	words []learned // the longest first
	have  map[string]bool
	back  map[string]string // placeholder -> what it stands for
}

type learned struct{ lower, as string }

func newPrivate(key string) *Private {
	return &Private{key: []byte(key), have: map[string]bool{}, back: map[string]string{}}
}

var base = base32.StdEncoding.WithPadding(base32.NoPadding)

func (p *Private) as(kind, v string) string {
	h := hmac.New(sha256.New, p.key)
	h.Write([]byte(kind + "\x00" + strings.ToLower(v)))
	out := kind + "-" + strings.ToLower(base.EncodeToString(h.Sum(nil))[:6])
	p.mu.Lock()
	if len(p.back) < maxBack {
		p.back[out] = v
	}
	p.mu.Unlock()
	return out
}

// Learn adds names to replace wherever they turn up.
func (p *Private) Learn(kind string, names ...string) {
	for _, n := range names {
		n = strings.TrimSpace(n)
		l := strings.ToLower(n)
		if len(n) < 3 || len(n) > 100 || common[l] || holder.MatchString(l) || strings.Trim(l, "0123456789.-:") == "" {
			continue
		}
		p.mu.Lock()
		full := p.have[l] || len(p.words) >= maxWords
		p.mu.Unlock()
		if full {
			continue
		}
		w := learned{l, p.as(kind, n)}
		p.mu.Lock()
		p.have[l] = true
		p.words = append(slices.Clone(p.words), w)
		slices.SortStableFunc(p.words, func(a, b learned) int { return len(b.lower) - len(a.lower) })
		p.mu.Unlock()
	}
}

// Real puts back what a program got as a placeholder and now asks about.
func (p *Private) Real(s string) string {
	return holder.ReplaceAllStringFunc(s, func(m string) string {
		p.mu.Lock()
		defer p.mu.Unlock()
		if v, ok := p.back[m]; ok {
			return v
		}
		return m
	})
}

// Hide replaces everything private in s.
func (p *Private) Hide(s string) string {
	if len(s) < 3 {
		return s
	}
	s = emailRe.ReplaceAllStringFunc(s, func(m string) string {
		if unitEnd[m[strings.LastIndexByte(m, '.')+1:]] { // user@1000.service
			return m
		}
		return p.as(wordEmail, m)
	})
	s = homeRe.ReplaceAllStringFunc(s, func(m string) string {
		i := strings.LastIndexAny(m, `/\`) + 1
		if common[strings.ToLower(m[i:])] || holder.MatchString(m[i:]) {
			return m
		}
		return m[:i] + p.as(wordUser, m[i:])
	})
	s = macRe.ReplaceAllStringFunc(s, func(m string) string {
		if strings.Trim(m, "0:-") == "" || strings.Trim(strings.ToLower(m), "f:-") == "" {
			return m
		}
		return p.as(wordMAC, strings.ReplaceAll(m, "-", ":"))
	})
	s = ip4Re.ReplaceAllStringFunc(s, func(m string) string {
		if a, err := netip.ParseAddr(m); err != nil || !public(a) {
			return m
		}
		return p.as(wordIP, m)
	})
	s = ip6Re.ReplaceAllStringFunc(s, func(m string) string {
		a, err := netip.ParseAddr(m)
		if err != nil {
			// An address with a port or a full stop after it.
			if i := strings.LastIndexAny(m, ":."); i > 0 {
				if b, err := netip.ParseAddr(m[:i]); err == nil && b.Is6() && public(b) {
					return p.as(wordIP, b.String()) + m[i:]
				}
			}
			return m
		}
		if !public(a) {
			return m
		}
		return p.as(wordIP, a.String())
	})
	p.mu.Lock()
	words := p.words
	p.mu.Unlock()
	if len(words) == 0 {
		return s
	}
	low := lower(s)
	for _, w := range words {
		if strings.Contains(low, w.lower) {
			s = p.replaceWord(s, low, w)
			low = lower(s)
		}
	}
	return s
}

// public reports an address that says where somebody is: one of the
// internet, or a link-local one, which can hold the network card's own.
func public(a netip.Addr) bool {
	a = a.Unmap()
	if a.Is6() && a.IsLinkLocalUnicast() {
		return true
	}
	return a.IsGlobalUnicast() && !a.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(a) && !a.IsLinkLocalUnicast()
}

// lower keeps every byte where it was.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func letter(c byte) bool {
	return c >= 0x80 || unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))
}

// replaceWord replaces w where it stands alone; a long name also at the start
// of a longer word, as in "alexandra-laptop2".
func (p *Private) replaceWord(s, low string, w learned) string {
	var b strings.Builder
	from := 0
	for {
		i := strings.Index(low[from:], w.lower)
		if i < 0 {
			break
		}
		i += from
		end := i + len(w.lower)
		if (i == 0 || !letter(low[i-1])) && (end == len(low) || !letter(low[end]) || len(w.lower) >= 6) {
			b.WriteString(s[from:i])
			if end < len(low) && letter(low[end]) { // the longer word has a placeholder of its own
				for end < len(low) && letter(low[end]) {
					end++
				}
				kind, _, _ := strings.Cut(w.as, "-")
				b.WriteString(p.as(kind, s[i:end]))
			} else {
				b.WriteString(w.as)
			}
		} else {
			b.WriteString(s[from:end])
		}
		from = end
	}
	b.WriteString(s[from:])
	return b.String()
}

// clean drops what a person would not see but a model would read: colours,
// control characters, invisible and direction-changing ones.
func clean(s string) string {
	s = ansi.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r':
			return '\n'
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == unicode.ReplacementChar, 0xFE00 <= r && r <= 0xFE0F, 0xE0000 <= r && r <= 0xE01EF:
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

var ansi = lazyre.New(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[@-Z\\-_])`)

// hide makes one text fit to be sent: secrets first, always.
func (c *call) hide(s string) string {
	s = secret.Text(clean(s))
	if !c.client.Real {
		s = c.s.private.Hide(s)
	}
	return s
}
