package updwhy

import (
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// The kinds of trouble a source can be in.
const (
	SourceUnreachable = "unreachable"
	SourceNotFound    = "not_found" // no such address or suite: 404
	SourceExpired     = "expired"
	SourceRenamed     = "renamed"
	SourceKey         = "key"      // the key that signed it is not the one it is bound to, or is missing
	SourceTampered    = "tampered" // the signature does not fit the content
	SourceUnsigned    = "unsigned"
	SourceComponent   = "component"
	SourceDenied      = "denied"
	SourceTLS         = "tls"
	SourceMalformed   = "malformed"
	SourceMismatch    = "mismatch" // a list is not the one the source signed
	SourceOther       = "other"
)

// Problem is what apt says about one source.
type Problem struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"` // apt's own words
	Value  string `json:"value,omitempty"`
}

type sourceProblem struct {
	URI, Suite string
	File       string // for an entry that cannot be read
	Entry      int
	Problem
}

var (
	quotedRe    = lazyre.New(`'(\S+) (\S+?/?) (?:InRelease|Release)'`)
	verifyRe    = lazyre.New(`verification failed: (\S+) (\S+) InRelease: (.*)$`)
	failedRe    = lazyre.New(`^W: Failed to fetch (\S+)/dists/(\S+)/(?:InRelease|Release|Release\.gpg|\S+/(?:Packages|Contents|Translation)\S*)  ?(.*)$`)
	failedFlat  = lazyre.New(`^[WE]: Failed to fetch (\S+?)/?(?:InRelease|Release|Packages)(?:\.\S+)?  ?(.*)$`)
	expiredRe   = lazyre.New(`^E: Release file for (\S+)/dists/(\S+)/InRelease is (?:expired|not valid yet)`)
	changedRe   = lazyre.New(`changed its '(\w+)' value from '([^']*)' to '([^']*)'`)
	componentRe = lazyre.New(`doesn't have the component '([^']*)'`)
	malformedRe = lazyre.New(`^E: Malformed (?:entry|line|stanza) (\d+) in (?:sources|source|source list|list) (?:file )?(/etc/apt/[A-Za-z0-9_./-]+)`)
	missingKey  = lazyre.New(`(?:Missing key|NO_PUBKEY) ([0-9A-F]{8,64})`)
)

// kindOf sorts what a download or a signature check says.
func kindOf(text string) (kind, value string) {
	if m := missingKey.FindStringSubmatch(text); m != nil {
		return SourceKey, m[1]
	}
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(text, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("Failed to parse keyring", "could not be verified because the public key", "NO_PUBKEY", "unreadable keyring", "No keyring"):
		return SourceKey, ""
	case has("manipulated", "BADSIG", "invalid signature", "Bad signature", "sqv returned", "gpgv returned", "NODATA"):
		return SourceTampered, ""
	case has("Hash Sum mismatch", "File has unexpected size", "Mirror sync in progress"):
		return SourceMismatch, ""
	case has("404 ", "410 "):
		return SourceNotFound, ""
	case has("401 ", "403 ", "407 "):
		return SourceDenied, ""
	case has("certificate", "SSL", "TLS"):
		return SourceTLS, ""
	case has("Could not resolve", "Temporary failure resolving", "Could not connect", "Cannot initiate the connection", "Unable to connect", "timed out", "Connection ", "unreachable", "Something wicked", "No route"):
		return SourceUnreachable, ""
	}
	return SourceOther, ""
}

// parseCheck reads what "apt-get update" says, each source's first and
// heaviest trouble.
func parseCheck(text string) (found []sourceProblem, answered bool) {
	add := func(p sourceProblem) {
		p.URI, p.Detail = display(p.URI), clip(display(strings.TrimSpace(p.Detail)), 500)
		for i := range found {
			f := &found[i]
			if f.URI == p.URI && f.Suite == p.Suite && f.File == p.File && f.Entry == p.Entry {
				if f.Kind == SourceOther || f.Kind == SourceUnsigned && p.Kind != SourceOther {
					*f = p
				}
				return
			}
		}
		if len(found) < maxSources {
			found = append(found, p)
		}
	}
	missing := map[string]string{} // address and suite -> what the server said
	last := ""
	for l := range strings.SplitSeq(text, "\n") {
		switch {
		case strings.HasPrefix(l, "Reading package lists"):
			answered = true
		case strings.HasPrefix(l, "Err:"):
			if f := strings.Fields(l); len(f) >= 3 {
				last = f[1] + " " + f[2]
			}
			continue
		case strings.HasPrefix(l, "  ") && last != "":
			missing[last] = strings.TrimSpace(l)
		}
		last = ""
		if m := malformedRe.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			answered = true
			add(sourceProblem{File: m[2], Entry: n, Problem: Problem{Kind: SourceMalformed, Detail: l[3:]}})
			continue
		}
		if m := verifyRe.FindStringSubmatch(l); m != nil {
			k, v := kindOf(m[3])
			add(sourceProblem{URI: m[1], Suite: m[2], Problem: Problem{Kind: k, Value: v, Detail: m[3]}})
			continue
		}
		if m := expiredRe.FindStringSubmatch(l); m != nil {
			add(sourceProblem{URI: m[1], Suite: m[2], Problem: Problem{Kind: SourceExpired, Detail: l[3:]}})
			continue
		}
		if m := failedRe.FindStringSubmatch(l); m != nil {
			k, v := kindOf(m[3])
			add(sourceProblem{URI: m[1], Suite: m[2], Problem: Problem{Kind: k, Value: v, Detail: m[3]}})
			continue
		}
		if m := failedFlat.FindStringSubmatch(l); m != nil {
			k, v := kindOf(m[2])
			add(sourceProblem{URI: m[1], Suite: "./", Problem: Problem{Kind: k, Value: v, Detail: m[2]}})
			continue
		}
		q := quotedRe.FindStringSubmatch(l)
		if q == nil {
			continue
		}
		p := sourceProblem{URI: q[1], Suite: q[2]}
		p.Detail = strings.TrimSpace(l[min(3, len(l)):])
		switch {
		case changedRe.MatchString(l):
			c := changedRe.FindStringSubmatch(l)
			p.Kind, p.Value = SourceRenamed, c[3]
		case componentRe.MatchString(l):
			p.Kind, p.Value = SourceComponent, componentRe.FindStringSubmatch(l)[1]
		case strings.Contains(l, "Release file"):
			p.Kind = SourceNotFound
			if why := missing[q[1]+" "+q[2]]; why != "" {
				if p.Detail = why; !strings.Contains(why, "404") {
					p.Kind, p.Value = kindOf(why)
				}
			}
		case strings.Contains(l, "is not signed"), strings.Contains(l, "no longer signed"):
			p.Kind = SourceUnsigned
		default:
			continue
		}
		add(p)
	}
	return found, answered
}
