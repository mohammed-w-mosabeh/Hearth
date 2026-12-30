package store

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Address is a service's address in parts (docs/specs/plus.md C8): the host
// is kept apart, so that it can change for every service on it at once.
type Address struct {
	Host   string // as written: "nas.local", "192.168.1.20", "::1"
	Scheme string
	Port   int    // 0: none written
	Path   string // with query and fragment, as written
}

// SplitAddress takes a whole address apart. It keeps the text of each part,
// so String gives back the same link.
func SplitAddress(s string) (Address, error) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Hostname() == "" || u.User != nil {
		return Address{}, errors.New("not a whole address")
	}
	a := Address{Host: u.Hostname(), Scheme: u.Scheme}
	if p := u.Port(); p != "" {
		if a.Port, err = strconv.Atoi(p); err != nil || a.Port < 1 || a.Port > 65535 {
			return Address{}, errors.New("not a port")
		}
	}
	_, rest, _ := strings.Cut(s, "://")
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		a.Path = rest[i:]
	}
	// url.Parse also takes "x://::1" (a host ":") and "x://%25" (a host "%"),
	// whose parts do not make the same address again.
	if v, err := url.Parse(a.String()); err != nil || v.Hostname() != a.Host {
		return Address{}, errors.New("not a whole address")
	}
	return a, nil
}

// String is the whole address.
func (a Address) String() string {
	host := a.Host
	if strings.Contains(host, ":") { // IPv6, perhaps with a zone
		host = "[" + strings.ReplaceAll(host, "%", "%25") + "]"
	}
	if a.Port != 0 {
		host += ":" + strconv.Itoa(a.Port)
	}
	return a.Scheme + "://" + host + a.Path
}

// SelfHost reports whether host names this machine from inside it.
func SelfHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.Unmap().IsLoopback()
}

// sameHost compares two hosts as written: names without case, IPs by value.
func sameHost(a, b string) bool {
	if x, y := net.ParseIP(a), net.ParseIP(b); x != nil && y != nil {
		return x.Equal(y)
	}
	return strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}
