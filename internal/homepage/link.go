package homepage

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// defaultPort holds the schemes a service may have, with their usual port.
// Anything else (javascript, data, file) is refused.
var defaultPort = map[string]int{"http": 80, "https": 443, "ssh": 22, "sftp": 22, "smb": 445, "vnc": 5900, "rdp": 3389}

func isWeb(scheme string) bool { return scheme == "http" || scheme == "https" }

// parseLink is the part ValidURL and ValidLink share.
func parseLink(s string) (*url.URL, error) {
	if len(s) == 0 || len(s) > 2048 || strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return nil, errors.New("the address must be 1–2048 characters without spaces")
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.Opaque != "" {
		return nil, errors.New("the address must start with http:// or https:// and name a host")
	}
	if u.User != nil {
		return nil, errors.New("the address must not contain a user name or password")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, errors.New("the port must be 1–65535")
		}
	}
	return u, nil
}

// ValidURL checks a web address: http or https with a host, no credentials,
// at most 2048 bytes, no spaces or control characters.
func ValidURL(s string) error {
	u, err := parseLink(s)
	if err != nil {
		return err
	}
	if !isWeb(u.Scheme) {
		return errors.New("the address must start with http:// or https:// and name a host")
	}
	return nil
}

// ValidLink is ValidURL for everything a service may open: also ssh, sftp,
// smb, vnc and rdp. Addresses Hearth never connects to are refused at once.
func ValidLink(s string) error {
	u, err := parseLink(s)
	if err != nil {
		return err
	}
	if defaultPort[u.Scheme] == 0 {
		return errors.New("the address must start with http, https, ssh, sftp, smb, vnc or rdp")
	}
	if _, err := store.SplitAddress(s); err != nil { // "http://%25": it could not be saved
		return errors.New("not a whole address")
	}
	host := u.Hostname()
	if strings.HasPrefix(host, "-") { // a program that opens ssh:// could take it for an option
		return errors.New("a host cannot start with a dash")
	}
	if !isWeb(u.Scheme) {
		return ValidHost(host)
	}
	return allowedHost(host)
}

func allowedHost(host string) error {
	if ip, err := netip.ParseAddr(host); err == nil && Forbidden(ip) {
		return errNotAllowed
	}
	return nil
}

var hostName = lazyre.New(`^[\pL\pN]([\pL\pN_-]{0,62}[\pL\pN])?(\.[\pL\pN]([\pL\pN_-]{0,62}[\pL\pN])?)*\.?$`)

// ValidHost checks one address of a host: a name or an IP, nothing else.
func ValidHost(s string) error {
	if ip, err := netip.ParseAddr(s); err == nil {
		if ip.Zone() != "" {
			return errors.New("not a name or an IP address")
		}
		return allowedHost(s)
	}
	if len(s) > 253 || !hostName.MatchString(s) {
		return errors.New("not a name or an IP address")
	}
	return nil
}

var aliasRe = lazyre.New(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidAlias checks the name /go/ and hearth open use.
func ValidAlias(s string) bool { return aliasRe.MatchString(s) }

type codeRange struct{ from, to int }

// parseCodes reads "200-299,401".
func parseCodes(s string) ([]codeRange, error) {
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, ",")
	if len(parts) > 10 {
		return nil, errors.New("at most 10 status codes or ranges")
	}
	out := make([]codeRange, 0, len(parts))
	for _, p := range parts {
		from, to, ranged := strings.Cut(strings.TrimSpace(p), "-")
		if !ranged {
			to = from
		}
		a, err1 := strconv.Atoi(from)
		b, err2 := strconv.Atoi(to)
		if err1 != nil || err2 != nil || a < 100 || b > 599 || a > b {
			return nil, errors.New("status codes look like 200-299,401")
		}
		out = append(out, codeRange{a, b})
	}
	return out, nil
}

func hasCode(list []codeRange, code int) bool {
	for _, r := range list {
		if code >= r.from && code <= r.to {
			return true
		}
	}
	return false
}

// portOf is the port a parsed address leads to.
func portOf(a store.Address) int {
	if a.Port != 0 {
		return a.Port
	}
	return defaultPort[strings.ToLower(a.Scheme)]
}
