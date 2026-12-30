package homepage

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Why a service cannot be opened (docs/specs/plus.md C8): one main reason,
// what it was read from, and one thing to do. The UI words all three.
const (
	WhyWorks       = "works"
	WhyNoNetwork   = "no_network"
	WhyNoName      = "no_name"
	WhyHostSilent  = "host_silent"
	WhyStopped     = "container_stopped"
	WhyRestarting  = "container_restarting"
	WhyUnhealthy   = "container_unhealthy"
	WhyLocalOnly   = "local_only"
	WhyPortChanged = "port_changed"
	WhyPortHidden  = "port_unpublished"
	WhyPortClosed  = "port_closed"
	WhyFirewall    = "firewall"
	WhyIsTLS       = "is_tls"
	WhyNotTLS      = "not_tls"
	WhyExpired     = "cert_expired"
	WhyUntrusted   = "cert_untrusted"
	WhyCertName    = "cert_name"
	WhyCertChanged = "cert_changed"
	WhyHelper      = "helper_down"
	WhyAppError    = "app_error"
	WhyBadAnswer   = "bad_answer"
	WhyNotAllowed  = "not_allowed"
)

// Fact is one thing the diagnosis saw; Key is worded by the UI and Value is
// shown as it is.
type Fact struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Fix is what would help. It names an action the UI already has; nothing is
// done here.
type Fix struct {
	Kind string `json:"kind"`          // "start", "restart", "logs", "address", "certificate", "firewall", "network"
	Arg  string `json:"arg,omitempty"` // a container's ID, an address, a fingerprint
}

// Why is the answer to "Why can't I open it?".
type Why struct {
	Reason string `json:"reason"`
	URL    string `json:"url"`
	Facts  []Fact `json:"facts"`
	Fixes  []Fix  `json:"fixes"`
	Time   int64  `json:"time"`
}

// Listening is a TCP port a program on this machine listens on.
type Listening struct {
	IP      netip.Addr
	Port    int
	Process string // "" when it is another user's
}

// Doctor finds out why a service cannot be opened.
type Doctor struct {
	Checker *Checker
	// Own returns this machine's own addresses.
	Own func() []netip.Addr
	// Listeners returns the listening TCP ports.
	Listeners func() []Listening
	// Ports are asked to tell a machine that is off from one that hides a
	// port; the default is commonPorts.
	Ports []int
}

var commonPorts = []int{22, 53, 80, 139, 443, 445, 5000, 8006}

// Diagnose goes through the reasons in the order of the spec and stops at
// the first that holds.
func (d *Doctor) Diagnose(ctx context.Context, t store.Tile, helpers []store.Tile) Why {
	w := Why{URL: t.URL, Facts: []Fact{}, Fixes: []Fix{}, Time: time.Now().UnixMilli()}
	fact := func(k, v string) { w.Facts = append(w.Facts, Fact{k, v}) }
	fix := func(kind, arg string) { w.Fixes = append(w.Fixes, Fix{kind, arg}) }
	done := func(reason string) Why { w.Reason = reason; return w }

	addr, err := store.SplitAddress(t.URL)
	if err != nil {
		return done(WhyNotAllowed)
	}
	port := portOf(addr)
	if t.CheckPort > 0 {
		port = t.CheckPort
	}
	fact("address", net.JoinHostPort(addr.Host, strconv.Itoa(port)))
	self := store.SelfHost(addr.Host)

	// 1. This machine has no network.
	if _, online := d.Checker.cfg.Network(); !online && !self {
		fix("network", "")
		return done(WhyNoNetwork)
	}

	// 2. The name does not resolve.
	rctx, cancel := context.WithTimeout(ctx, checkTimeout)
	ips, err := d.Checker.cfg.Dialer.Resolve(rctx, addr.Host)
	cancel()
	if err != nil {
		if failOf(err) == failNotAllowed {
			return done(WhyNotAllowed)
		}
		fact("name", addr.Host)
		fix("address", "")
		return done(WhyNoName)
	}
	if ips[0].String() != addr.Host {
		fact("resolves", ips[0].String())
	}
	if own := d.own(); slices.ContainsFunc(ips, func(ip netip.Addr) bool { return ip.IsLoopback() || slices.Contains(own, ip) }) {
		self = true
	}

	// 3. The host does not answer.
	conn := d.Checker.prober.connect(ctx, addr.Host, port, timeoutOf(t))
	silent := conn.Fail == failTimeout || conn.Fail == failRoute
	if silent && !self && !d.alive(ctx, addr.Host) {
		fact("tried", portList(d.ports()))
		fix("address", "")
		return done(WhyHostSilent)
	}

	// 4. The container is stopped, restarting or unhealthy.
	var box ContainerState
	var name string
	if self && d.Checker.cfg.Containers != nil {
		if all, err := d.Checker.cfg.Containers(ctx); err == nil {
			name, box = findContainer(all, t.Container, port)
		}
	} else if t.Container != "" && d.Checker.cfg.Containers != nil {
		if all, err := d.Checker.cfg.Containers(ctx); err == nil {
			name, box = findContainer(all, t.Container, 0)
		}
	}
	if name != "" {
		fact("container", name)
		if box.Status != "" {
			fact("container_status", box.Status)
		}
		switch box.State {
		case "running":
		case "restarting":
			fix("logs", box.ID)
			return done(WhyRestarting)
		default:
			fix("start", box.ID)
			fix("logs", box.ID)
			return done(WhyStopped)
		}
	}
	unhealthy := box.Health == "unhealthy"

	if conn.Fail != "" {
		if unhealthy {
			fix("restart", box.ID)
			fix("logs", box.ID)
			return done(WhyUnhealthy)
		}
		if self && conn.Fail == failRefused {
			// 5. The app listens on 127.0.0.1 but the address is another.
			if !ips[0].IsLoopback() {
				if l, ok := d.onlyLocal(port); ok {
					fact("listens", net.JoinHostPort(l.IP.String(), strconv.Itoa(l.Port)))
					if l.Process != "" {
						fact("program", l.Process)
					}
					here := addr
					here.Host = "127.0.0.1"
					fix("address", here.String())
					return done(WhyLocalOnly)
				}
			}
			// 6. The port is not published or has changed.
			if name != "" {
				published := publicPorts(box)
				if len(published) == 0 {
					for _, p := range box.Ports {
						fact("inside", strconv.Itoa(p.Private))
					}
					fix("logs", box.ID)
					return done(WhyPortHidden)
				}
				if !slices.Contains(published, port) {
					for _, p := range published {
						fact("published", strconv.Itoa(p))
					}
					next := addr
					next.Port = published[0]
					fix("address", next.String())
					return done(WhyPortChanged)
				}
			}
		}
		switch conn.Fail {
		case failRefused:
			fix("address", "")
			return done(WhyPortClosed)
		case failBlocked, failTimeout, failRoute: // 7. The host is there, this port is not let through.
			if conn.Fail == failBlocked || self {
				fact("where", "here")
			} else {
				fact("where", "there")
			}
			fix("firewall", "")
			return done(WhyFirewall)
		case failNotAllowed:
			return done(WhyNotAllowed)
		}
		return done(WhyBadAnswer)
	}
	if t.CheckPort > 0 || !isWeb(addr.Scheme) {
		return done(WhyWorks)
	}

	// 8 to 10: the port is open, so ask the app itself.
	a := d.Checker.prober.probe(ctx, t, t.URL)
	other := addr
	other.Scheme = map[string]string{"http": "https", "https": "http"}[addr.Scheme]
	switch a.Fail {
	case failBadAnswer:
		// A server that hangs up on the wrong scheme says nothing about it.
		if b := d.Checker.prober.ask(ctx, other.String(), "GET", "", timeoutOf(t), 1); b.Code != 0 || b.CertSHA != "" {
			fix("address", other.String())
			if addr.Scheme == "http" {
				return done(WhyIsTLS)
			}
			return done(WhyNotTLS)
		}
	case failIsTLS, failNotTLS:
		fix("address", other.String())
		return done(a.Fail)
	case failCertExpired, failCertTrust, failCertName, failCertChanged:
		if !a.CertEnd.IsZero() {
			fact("cert_ends", a.CertEnd.UTC().Format("2006-01-02"))
		}
		if a.CertFor != "" {
			fact("cert_for", a.CertFor)
		}
		sha := a.CertSHA
		if a.Fail == failCertChanged { // read the new one, without trusting it
			b := d.Checker.prober.ask(ctx, t.URL, "HEAD", "", timeoutOf(t), 0)
			sha = b.CertSHA
			fact("fingerprint_before", t.CertSHA)
		}
		if sha != "" {
			fact("fingerprint", sha)
			fix("certificate", sha)
		}
		return done(a.Fail)
	}
	if a.Fail != "" {
		if a.Code != 0 {
			fact("code", strconv.Itoa(a.Code))
		}
		if h := d.downHelper(ctx, helpers); h != nil {
			fact("helper", h.Name)
			return done(WhyHelper)
		}
		if unhealthy {
			fix("restart", box.ID)
			fix("logs", box.ID)
			return done(WhyUnhealthy)
		}
		if name != "" {
			fix("logs", box.ID)
		}
		if a.Fail == failAppError {
			return done(WhyAppError)
		}
		if a.Fail == failTimeout {
			fact("waited", timeoutOf(t).String())
		}
		return done(WhyBadAnswer)
	}
	return done(WhyWorks)
}

func (d *Doctor) own() []netip.Addr {
	if d.Own != nil {
		return d.Own()
	}
	addrs, _ := net.InterfaceAddrs()
	var out []netip.Addr
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

func (d *Doctor) ports() []int {
	if d.Ports != nil {
		return d.Ports
	}
	return commonPorts
}

func portList(ports []int) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, ", ")
}

// alive tells whether anything on host answers: an open port, or a refusal,
// which only a running machine sends.
func (d *Doctor) alive(ctx context.Context, host string) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ok := make(chan bool, len(d.ports()))
	var wg sync.WaitGroup
	for _, p := range d.ports() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := d.Checker.prober.connect(ctx, host, p, 1500*time.Millisecond)
			ok <- a.Fail == "" || a.Fail == failRefused
		}()
	}
	go func() { wg.Wait(); close(ok) }()
	for yes := range ok {
		if yes {
			return true
		}
	}
	return false
}

// onlyLocal returns the listener on port if every one there is on loopback.
func (d *Doctor) onlyLocal(port int) (Listening, bool) {
	var found Listening
	if d.Listeners == nil {
		return found, false
	}
	for _, l := range d.Listeners() {
		if l.Port != port {
			continue
		}
		if !l.IP.IsLoopback() {
			return found, false
		}
		if !found.IP.IsValid() || l.IP.Is4() {
			found = l
		}
	}
	return found, found.IP.IsValid()
}

// findContainer returns the service's own container, or the one that has
// the port.
func findContainer(all map[string]ContainerState, linked string, port int) (string, ContainerState) {
	if c, ok := all[linked]; ok {
		return linked, c
	}
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if port != 0 && slices.Contains(publicPorts(all[n]), port) {
			return n, all[n]
		}
	}
	return "", ContainerState{}
}

func publicPorts(c ContainerState) []int {
	var out []int
	for _, p := range c.Ports {
		if p.Public != 0 && !slices.Contains(out, p.Public) {
			out = append(out, p.Public)
		}
	}
	return out
}

func (d *Doctor) downHelper(ctx context.Context, helpers []store.Tile) *store.Tile {
	var boxes map[string]ContainerState
	for i, h := range helpers {
		if h.Container != "" && d.Checker.cfg.Containers != nil {
			if boxes == nil {
				boxes, _ = d.Checker.cfg.Containers(ctx)
			}
			if c, ok := boxes[h.Container]; ok && c.State != "running" {
				return &helpers[i]
			}
		}
		if Bad(d.Checker.check(ctx, h, &deadHosts{n: map[string]int{}}).State) {
			return &helpers[i]
		}
	}
	return nil
}
