package homepage

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var errNotAllowed = errors.New("the Launcher never connects to this address")

// metadata are the addresses that hand out a cloud machine's credentials and
// are not link-local.
var metadata = map[netip.Addr]bool{
	netip.MustParseAddr("fd00:ec2::254"):   true,
	netip.MustParseAddr("100.100.100.200"): true,
	netip.MustParseAddr("192.0.0.192"):     true,
	netip.MustParseAddr("168.63.129.16"):   true,
}

// nat64 addresses carry an IPv4 address in their last four bytes.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

var broadcast = netip.MustParseAddr("255.255.255.255")

// Forbidden reports whether Hearth must not connect to ip (SECURITY S27).
func Forbidden(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if nat64.Contains(ip) {
		b := ip.As16()
		return Forbidden(netip.AddrFrom4([4]byte(b[12:])))
	}
	return !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip == broadcast || metadata[ip]
}

// Dialer connects to services. It resolves a name itself, drops every
// address it must not use, and connects to exactly the address it checked,
// so a name that changes its answer in between gains nothing.
type Dialer struct {
	SelfPort int // hearthd's own port, refused on loopback; 0 for none
	Lookup   func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial     func(ctx context.Context, network, addr string) (net.Conn, error)
}

// NewDialer returns a Dialer that uses the system's resolver.
func NewDialer(selfPort int) *Dialer {
	return &Dialer{
		SelfPort: selfPort,
		Lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		Dial: (&net.Dialer{}).DialContext,
	}
}

// Resolve returns the addresses of host that Hearth may connect to.
func (d *Dialer) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.TrimSuffix(host, ".")
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else if l := strings.ToLower(host); l == "localhost" || strings.HasSuffix(l, ".localhost") {
		ips = []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1}), netip.IPv6Loopback()} // RFC 6761
	} else if ips, err = d.Lookup(ctx, host); err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if !Forbidden(ip) {
			out = append(out, ip.Unmap())
		}
	}
	if len(out) == 0 {
		if len(ips) == 0 {
			return nil, &net.DNSError{Err: "no address", Name: host, IsNotFound: true}
		}
		return nil, errNotAllowed
	}
	return out, nil
}

// DialContext is for http.Transport and for port checks.
func (d *Dialer) DialContext(ctx context.Context, _, addr string) (net.Conn, error) {
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(p, 10, 16)
	if err != nil || port == 0 {
		return nil, errNotAllowed
	}
	ips, err := d.Resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	var first error // the first address says most: a machine without IPv6 fails on ::1
	for i, ip := range ips {
		if ip.IsLoopback() && int(port) == d.SelfPort {
			continue
		}
		// Each address gets its share of the time that is left.
		ictx, cancel := ctx, context.CancelFunc(func() {})
		if end, ok := ctx.Deadline(); ok && i < len(ips)-1 {
			ictx, cancel = context.WithTimeout(ctx, time.Until(end)/time.Duration(len(ips)-i))
		}
		conn, err := d.Dial(ictx, "tcp", netip.AddrPortFrom(ip, uint16(port)).String())
		cancel()
		if err == nil {
			return conn, nil
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = errNotAllowed // only Hearth's own port
	}
	return nil, first
}

// Why a connection failed.
const (
	failName       = "no_name"
	failRefused    = "refused"
	failTimeout    = "timeout"
	failRoute      = "no_route"
	failBlocked    = "blocked"
	failNotAllowed = "not_allowed"
	failBadAnswer  = "bad_answer"
)

// failOf names the reason of a failed connection or request.
func failOf(err error) string {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case errors.Is(err, errNotAllowed):
		return failNotAllowed
	case errors.As(err, &dns):
		return failName
	case errors.Is(err, syscall.ECONNREFUSED):
		return failRefused
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		return failBlocked
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTDOWN), errors.Is(err, syscall.ENETDOWN):
		return failRoute
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return failTimeout
	}
	return failBadAnswer // hung up, or not the protocol that was asked
}
