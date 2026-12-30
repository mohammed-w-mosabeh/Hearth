// Package tailnet shows the state of Tailscale (docs/specs/plus.md C6). It
// only reads: it asks tailscaled on its local socket for the same answers
// that "tailscale status --json" and "tailscale serve status --json" print,
// and changes nothing.
package tailnet

import (
	"cmp"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/loose"
)

// The versions the answers were tested with, major.minor.
const (
	OldestTested = "1.58"
	NewestTested = "1.106"
)

// States of the page.
const (
	Running    = "running"
	Stopped    = "stopped"
	Login      = "login"    // not signed in
	Approval   = "approval" // an administrator of the network has to let it in
	Starting   = "starting"
	OtherUser  = "other_user" // Windows, or another user holds it
	NoDaemon   = "no_daemon"  // the service does not run
	StateOther = "other"      // a word this version of Hearth does not know
)

// Expire is how long before a key ends the user hears of it.
const Expire = 7 * 24 * time.Hour

const (
	maxDevices = 2000
	maxServed  = 200
)

// Device is one machine in the network.
type Device struct {
	Name  string   `json:"name"`
	DNS   string   `json:"dns"`
	IPs   []string `json:"ips"`
	OS    string   `json:"os"`
	Mine  bool     `json:"mine"`
	User  string   `json:"user"` // whose, if it is somebody else's and names are shown
	Tags  []string `json:"tags"`
	On    bool     `json:"online"`
	Seen  int64    `json:"seen"` // unix ms, when offline
	Path  string   `json:"path"` // direct, relay, peer_relay, or "" when nothing was sent lately
	Relay string   `json:"relay"`
	// Exit: this machine's traffic goes out through it now.
	Exit     bool     `json:"exit"`
	ExitCan  bool     `json:"exit_can"`
	Routes   []string `json:"routes"` // networks behind it
	Expires  int64    `json:"expires"`
	Expired  bool     `json:"expired"`
	Shared   bool     `json:"shared"`   // from another network
	Nameless bool     `json:"nameless"` // somebody else's, its name is left out
}

// Served is something this machine publishes.
type Served struct {
	Service string `json:"service"` // of a Tailscale service, or ""
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Path    string `json:"path"` // below the address, for web
	Kind    string `json:"kind"` // web or tcp
	To      string `json:"to"`   // where it leads
	What    string `json:"what"` // proxy, files, text, redirect, tcp or other
	// Public: anybody on the internet can open it (Funnel).
	Public bool `json:"public"`
	// Brief: a command in a terminal holds it open.
	Brief bool `json:"brief"`
}

// View is the page.
type View struct {
	Installed bool   `json:"installed"`
	State     string `json:"state"`
	Word      string `json:"word"` // Tailscale's own word for the state
	Version   string `json:"version"`
	// Tested: this version's answers are known to be read right.
	Tested   bool     `json:"tested"`
	Update   string   `json:"update"` // the version that waits
	Security bool     `json:"security"`
	Network  string   `json:"network"`
	Suffix   string   `json:"suffix"`
	Me       *Device  `json:"me"`
	Devices  []Device `json:"devices"`
	Exit     string   `json:"exit"` // the exit node in use
	Health   []string `json:"health"`
	Served   []Served `json:"served"`
	// ServeUnknown: what is published could not be read.
	ServeUnknown bool `json:"serve_unknown"`
	// Others is how many names of other people were left out.
	Others int `json:"others"`
}

var states = map[string]string{"Running": Running, "Stopped": Stopped, "NeedsLogin": Login, "NeedsMachineAuth": Approval, "Starting": Starting, "InUseOtherUser": OtherUser, "NoState": Starting}

// status reads tailscaled's status. Names of other people are left out
// unless names is set.
func status(b []byte, names bool) (*View, bool) {
	o, ok := loose.Read(b)
	if _, has := o["BackendState"]; !ok || !has {
		return nil, false
	}
	v := &View{Installed: true, Word: o.Str("BackendState"), Version: o.Str("Version"), Devices: []Device{}, Served: []Served{}, Health: o.List("Health", 50)}
	v.State = cmp.Or(states[v.Word], StateOther)
	v.Tested = tested(v.Version)
	c := o.Obj("ClientVersion")
	if latest := c.Str("LatestVersion"); latest != "" && !c.Bool("RunningLatest") {
		v.Update, v.Security = latest, c.Bool("UrgentSecurityUpdate")
	}
	net := o.Obj("CurrentTailnet")
	v.Network, v.Suffix = net.Str("Name"), cmp.Or(net.Str("MagicDNSSuffix"), o.Str("MagicDNSSuffix"))
	users, self := o.Obj("User"), o.Obj("Self")
	me := string(self["UserID"])
	if len(self) > 0 {
		d := device(self)
		d.Mine = true
		if len(d.IPs) == 0 {
			d.IPs = o.List("TailscaleIPs", 10)
		}
		v.Me = &d
	}
	for i, p := range o.Obj("Peer").Each() {
		if i == maxDevices {
			break
		}
		d := device(p)
		id := string(p["UserID"])
		d.Mine = id == me && id != "" && len(d.Tags) == 0
		// A machine with a tag belongs to the network and to no person.
		if !d.Mine && len(d.Tags) == 0 {
			if names {
				u := users.Obj(strings.Trim(id, `"`))
				d.User = cmp.Or(u.Str("DisplayName"), u.Str("LoginName"))
			} else {
				v.Others++
				d.Name, d.DNS, d.Nameless = "", "", true
			}
		}
		if d.Exit {
			v.Exit = cmp.Or(d.Name, first(d.IPs))
		}
		v.Devices = append(v.Devices, d)
	}
	slices.SortStableFunc(v.Devices, func(a, b Device) int {
		return cmp.Or(yesFirst(a.On, b.On), yesFirst(a.Mine, b.Mine), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(first(a.IPs), first(b.IPs)))
	})
	return v, true
}

func yesFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func first(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return l[0]
}

func device(p loose.Obj) Device {
	d := Device{DNS: strings.TrimSuffix(p.Str("DNSName"), "."), OS: p.Str("OS"), IPs: []string{}, Tags: p.List("Tags", 50), On: p.Bool("Online"), Seen: p.Time("LastSeen"),
		Relay: p.Str("Relay"), Exit: p.Bool("ExitNode"), ExitCan: p.Bool("ExitNodeOption"), Routes: []string{}, Expires: p.Time("KeyExpiry"), Expired: p.Bool("Expired"), Shared: p.Bool("ShareeNode")}
	// The name in the network is the one that counts; the machine's own may
	// be the same for several.
	d.Name = p.Str("HostName")
	if n, _, _ := strings.Cut(d.DNS, "."); n != "" {
		d.Name = n
	}
	for _, x := range p.List("TailscaleIPs", 10) {
		if _, err := netip.ParseAddr(x); err == nil {
			d.IPs = append(d.IPs, x)
		}
	}
	for _, x := range p.List("PrimaryRoutes", 200) {
		if n, err := netip.ParsePrefix(x); err == nil && n.Bits() > 0 { // 0.0.0.0/0 is the exit node's
			d.Routes = append(d.Routes, x)
		}
	}
	switch {
	case p.Str("CurAddr") != "":
		d.Path = "direct"
	case p.Str("PeerRelay") != "":
		d.Path = "peer_relay"
	case p.Bool("Active") && d.Relay != "":
		d.Path = "relay"
	}
	if d.On {
		d.Seen = 0
	}
	return d
}

// tested compares major.minor with the versions of the tests.
func tested(version string) bool {
	num := func(s string) (int, bool) {
		a, rest, _ := strings.Cut(s, ".")
		b, _, _ := strings.Cut(rest, ".")
		b, _, _ = strings.Cut(b, "-")
		x, err1 := strconv.Atoi(a)
		y, err2 := strconv.Atoi(b)
		return x*100000 + y, err1 == nil && err2 == nil && x >= 0 && y >= 0 && y < 100000 && x < 1000
	}
	v, ok := num(version)
	lo, _ := num(OldestTested)
	hi, _ := num(NewestTested)
	return ok && v >= lo && v <= hi
}

// served reads the serve configuration.
func served(b []byte) ([]Served, bool) {
	o, ok := loose.Read(b)
	if !ok && strings.TrimSpace(string(b)) != "null" {
		return []Served{}, false
	}
	out := []Served{}
	add := func(o loose.Obj, service string, public loose.Obj, brief bool) {
		web := map[int]bool{}
		sites := o.Obj("Web")
		for _, at := range sites.Keys() {
			host, port := split(at)
			web[port] = true
			handlers := sites.Obj(at).Obj("Handlers")
			for _, p := range handlers.Keys() {
				x := Served{Service: service, Host: host, Port: port, Path: loose.Text(p), Kind: "web", Public: public.Bool(at), Brief: brief}
				h := handlers.Obj(p)
				switch {
				case h.Str("Proxy") != "":
					x.What, x.To = "proxy", h.Str("Proxy")
				case h.Str("Path") != "":
					x.What, x.To = "files", h.Str("Path")
				case h.Str("Text") != "":
					x.What = "text"
				case h.Str("Redirect") != "":
					x.What, x.To = "redirect", h.Str("Redirect")
				default:
					x.What = "other"
				}
				out = append(out, x)
			}
		}
		ports := o.Obj("TCP")
		for _, k := range ports.Keys() {
			port, _ := strconv.Atoi(k)
			h := ports.Obj(k)
			if web[port] && (h.Bool("HTTPS") || h.Bool("HTTP")) {
				continue
			}
			x := Served{Service: service, Port: port, Kind: "tcp", What: "tcp", To: h.Str("TCPForward"), Brief: brief}
			for _, at := range public.Keys() {
				if host, p := split(at); p == port && public.Bool(at) {
					x.Host, x.Public = host, true
				}
			}
			out = append(out, x)
		}
	}
	// One level of what terminals hold open; there is no deeper one.
	for i, c := range append([]loose.Obj{o}, o.Obj("Foreground").Each()...) {
		add(c, "", c.Obj("AllowFunnel"), i > 0)
		services := c.Obj("Services")
		for _, name := range services.Keys() {
			add(services.Obj(name), loose.Text(name), nil, i > 0)
		}
	}
	slices.SortStableFunc(out, func(a, b Served) int { return yesFirst(a.Public, b.Public) })
	return out[:min(len(out), maxServed)], true
}

func split(at string) (string, int) {
	i := strings.LastIndexByte(at, ':')
	if i < 0 {
		return loose.Text(at), 0
	}
	port, _ := strconv.Atoi(at[i+1:])
	return loose.Text(at[:i]), port
}

// Net is the answer of netcheck, without this machine's public address.
type Net struct {
	UDP      bool     `json:"udp"`
	IPv4     bool     `json:"ipv4"`
	IPv6     bool     `json:"ipv6"`
	Varies   string   `json:"varies"`  // the address changes with where it goes: yes, no or ""
	Mapping  []string `json:"mapping"` // what the router offers: UPnP, NAT-PMP, PCP
	Captive  bool     `json:"captive"`
	Relay    int      `json:"relay"`     // the nearest one's number, 0 if none answers
	RelayMS  float64  `json:"relay_ms"`  // how far it is
	RelaysUp int      `json:"relays_up"` // how many answered
}

func tri(o loose.Obj, key string) string {
	switch strings.Trim(string(o[key]), `"`) {
	case "true":
		return "yes"
	case "false":
		return "no"
	}
	return ""
}

func netcheck(out string) (*Net, bool) {
	i := strings.IndexByte(out, '{') // log lines come first
	if i < 0 {
		return nil, false
	}
	j := strings.LastIndexByte(out, '}')
	if j < i {
		return nil, false
	}
	o, ok := loose.Read([]byte(out[i : j+1]))
	if _, has := o["UDP"]; !ok || !has {
		return nil, false
	}
	n := &Net{UDP: o.Bool("UDP"), IPv4: o.Bool("IPv4"), IPv6: o.Bool("IPv6"), Varies: tri(o, "MappingVariesByDestIP"), Mapping: []string{}, Captive: tri(o, "CaptivePortal") == "yes", Relay: int(o.Num("PreferredDERP"))}
	for _, m := range [][2]string{{"UPnP", "UPnP"}, {"PMP", "NAT-PMP"}, {"PCP", "PCP"}} {
		if tri(o, m[0]) == "yes" {
			n.Mapping = append(n.Mapping, m[1])
		}
	}
	far := o.Obj("RegionLatency")
	n.RelaysUp = len(far)
	n.RelayMS = far.Num(strconv.Itoa(n.Relay)) / 1e6
	return n, true
}
