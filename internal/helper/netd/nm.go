package netd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

const (
	nmDest     = "org.freedesktop.NetworkManager"
	nmPath     = dbus.ObjectPath("/org/freedesktop/NetworkManager")
	nmSettings = dbus.ObjectPath("/org/freedesktop/NetworkManager/Settings")
	nmIfc      = "org.freedesktop.NetworkManager"
)

// NMMetered values (NMMetered in NetworkManager's API).
var nmMetered = map[uint32]string{0: "unknown", 1: "yes", 2: "no", 3: "guess-yes", 4: "guess-no"}

// usbTetherDrivers are the kernel drivers of a phone shared over USB.
var usbTetherDrivers = map[string]bool{"rndis_host": true, "cdc_ether": true, "cdc_ncm": true, "ipheth": true, "cdc_mbim": true}

var (
	uuidRE  = lazyre.New(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	macRE   = lazyre.New(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)
	ifaceRE = lazyre.New(`^[A-Za-z0-9._@-]{1,15}$`)
)

// NMNetwork is the current network as NetworkManager reports it, before
// Hissa's policy is applied.
type NMNetwork struct {
	Connected  bool
	UUID, Name string
	SSID       string
	BSSID      string
	GatewayMAC string
	Kind       string
	Interface  string
	Metered    string // nmMetered value
}

// NetworkManager is what netd needs from NetworkManager; tests fake it.
type NetworkManager interface {
	Current(ctx context.Context) (NMNetwork, error)
	// SetMetered sets a connection's connection.metered (yes, no,
	// unknown), keeping every other setting.
	SetMetered(ctx context.Context, uuid, value string) error
	// Changes signals (coalesced) whenever NetworkManager's state may
	// have changed; closed when ctx ends or the bus drops.
	Changes(ctx context.Context) (<-chan struct{}, error)
}

// NM reads NetworkManager over the system bus.
type NM struct {
	Bus dbusx.Bus
	// Dial, if set, connects when Bus is nil, and again after the bus
	// dropped (the system bus restarted).
	Dial func(ctx context.Context) (dbusx.Bus, error)
	// ARP is the ARP table to read the gateway's MAC from.
	ARP string

	mu sync.Mutex
}

func (n *NM) bus(ctx context.Context) (dbusx.Bus, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.Bus == nil {
		if n.Dial == nil {
			return nil, ErrNoNM
		}
		b, err := n.Dial(ctx)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoNM, err)
		}
		n.Bus = b
	}
	return n.Bus, nil
}

// drop forgets a bus that failed, so the next call dials again.
func (n *NM) drop(b dbusx.Bus) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.Dial == nil || n.Bus != b {
		return
	}
	if c, ok := b.(io.Closer); ok {
		_ = c.Close()
	}
	n.Bus = nil
}

// ErrNoNM is returned when NetworkManager is not on the bus.
var ErrNoNM = errors.New("NetworkManager is not running")

func (n *NM) Current(ctx context.Context) (NMNetwork, error) {
	b, err := n.bus(ctx)
	if err != nil {
		return NMNetwork{}, err
	}
	props, err := b.GetAll(ctx, nmDest, nmPath, nmIfc)
	if err != nil {
		return NMNetwork{}, fmt.Errorf("%w: %w", ErrNoNM, err)
	}
	primary, _ := props["PrimaryConnection"].Value().(dbus.ObjectPath)
	if primary == "" || primary == "/" {
		return NMNetwork{}, nil
	}
	ac, err := b.GetAll(ctx, nmDest, primary, nmIfc+".Connection.Active")
	if err != nil {
		return NMNetwork{}, nil // gone between the two reads: no network for now
	}
	out := NMNetwork{Connected: true, Name: clip(str(ac["Id"]), 256), Metered: "unknown"}
	if u := str(ac["Uuid"]); uuidRE.MatchString(u) {
		out.UUID = u
	}
	devs, _ := ac["Devices"].Value().([]dbus.ObjectPath)
	if len(devs) > 0 {
		n.readDevice(ctx, b, devs[0], &out)
	}
	if out.Kind == "" {
		switch str(ac["Type"]) {
		case "802-11-wireless":
			out.Kind = "wifi"
		case "802-3-ethernet":
			out.Kind = "ethernet"
		case "gsm", "cdma":
			out.Kind = "mobile"
		default:
			out.Kind = "other"
		}
	}
	if ip4, _ := ac["Ip4Config"].Value().(dbus.ObjectPath); ip4 != "" && ip4 != "/" {
		if cfg, err := b.GetAll(ctx, nmDest, ip4, nmIfc+".IP4Config"); err == nil {
			if gw, err := netip.ParseAddr(str(cfg["Gateway"])); err == nil && gw.Is4() {
				out.GatewayMAC = arpMAC(n.ARP, gw.String(), out.Interface)
			}
		}
	}
	return out, nil
}

func (n *NM) readDevice(ctx context.Context, b dbusx.Bus, dev dbus.ObjectPath, out *NMNetwork) {
	dp, err := b.GetAll(ctx, nmDest, dev, nmIfc+".Device")
	if err != nil {
		return
	}
	iface := str(dp["IpInterface"])
	if iface == "" {
		iface = str(dp["Interface"])
	}
	if ifaceRE.MatchString(iface) {
		out.Interface = iface
	}
	if m, ok := dp["Metered"].Value().(uint32); ok {
		if v, ok := nmMetered[m]; ok {
			out.Metered = v
		}
	}
	t, _ := dp["DeviceType"].Value().(uint32)
	switch t {
	case 2: // NM_DEVICE_TYPE_WIFI
		out.Kind = "wifi"
		out.SSID, out.BSSID = n.accessPoint(ctx, b, dev)
	case 1: // NM_DEVICE_TYPE_ETHERNET
		out.Kind = "ethernet"
		if usbTetherDrivers[str(dp["Driver"])] {
			out.Kind = "usb-tether"
		}
	case 8: // NM_DEVICE_TYPE_MODEM
		out.Kind = "mobile"
	case 5: // NM_DEVICE_TYPE_BT (phone over Bluetooth)
		out.Kind = "usb-tether"
	}
}

func (n *NM) accessPoint(ctx context.Context, b dbusx.Bus, dev dbus.ObjectPath) (ssid, bssid string) {
	wp, err := b.GetAll(ctx, nmDest, dev, nmIfc+".Device.Wireless")
	if err != nil {
		return "", ""
	}
	ap, _ := wp["ActiveAccessPoint"].Value().(dbus.ObjectPath)
	if ap == "" || ap == "/" {
		return "", ""
	}
	props, err := b.GetAll(ctx, nmDest, ap, nmIfc+".AccessPoint")
	if err != nil {
		return "", ""
	}
	raw, _ := props["Ssid"].Value().([]byte)
	ssid = clip(strings.ToValidUTF8(string(raw), "\uFFFD"), 128)
	if b := strings.ToLower(str(props["HwAddress"])); macRE.MatchString(b) {
		bssid = b
	}
	return ssid, bssid
}

// arpMAC finds ip's hardware address on iface in /proc/net/arp.
func arpMAC(path, ip, iface string) string {
	if path == "" {
		path = "/proc/self/net/arp"
	}
	b, err := os.ReadFile(path) // #nosec G304 -- the ARP table, /proc/self/net/arp or a test fixture
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l) // IP, HW type, Flags, HW address, Mask, Device
		if len(f) >= 6 && f[0] == ip && (iface == "" || f[5] == iface) {
			if m := strings.ToLower(f[3]); macRE.MatchString(m) && m != "00:00:00:00:00:00" {
				return m
			}
		}
	}
	return ""
}

// SetMetered changes only connection.metered. The settings read back
// carry no secrets (GetSettings never returns them), and NetworkManager
// keeps the stored secrets on update.
func (n *NM) SetMetered(ctx context.Context, uuid, value string) error {
	if !uuidRE.MatchString(uuid) {
		return errors.New("bad connection uuid")
	}
	b, err := n.bus(ctx)
	if err != nil {
		return err
	}
	var path dbus.ObjectPath
	if err := b.Call(ctx, nmDest, nmSettings, nmIfc+".Settings.GetConnectionByUuid", []any{&path}, uuid); err != nil {
		return err
	}
	var settings map[string]map[string]dbus.Variant
	if err := b.Call(ctx, nmDest, path, nmIfc+".Settings.Connection.GetSettings", []any{&settings}); err != nil {
		return err
	}
	if err := setMetered(settings, value); err != nil {
		return err
	}
	var result map[string]dbus.Variant
	// Update2 flag 0x1: save to disk, as nmcli does.
	return b.Call(ctx, nmDest, path, nmIfc+".Settings.Connection.Update2", []any{&result},
		settings, uint32(0x1), map[string]dbus.Variant{})
}

// setMetered edits settings in place: connection.metered, and the
// deprecated address and route lists dropped where the newer -data forms
// carry the same (NetworkManager rejects updates that hold both in some
// versions).
func setMetered(settings map[string]map[string]dbus.Variant, value string) error {
	v := map[string]int32{"unknown": 0, "yes": 1, "no": 2}
	m, ok := v[value]
	if !ok {
		return fmt.Errorf("bad metered value %q", value)
	}
	c, ok := settings["connection"]
	if !ok {
		return errors.New("connection settings without a connection section")
	}
	c["metered"] = dbus.MakeVariant(m)
	for _, ip := range []string{"ipv4", "ipv6"} {
		s, ok := settings[ip]
		if !ok {
			continue
		}
		if _, ok := s["address-data"]; ok {
			delete(s, "addresses")
		}
		if _, ok := s["route-data"]; ok {
			delete(s, "routes")
		}
	}
	return nil
}

// Changes signals NetworkManager property changes: the primary
// connection, a device's state or metered flag. No polling.
func (n *NM) Changes(ctx context.Context) (<-chan struct{}, error) {
	b, err := n.bus(ctx)
	if err != nil {
		return nil, err
	}
	sigs, err := b.Watch(ctx,
		dbus.WithMatchSender(nmDest),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchPathNamespace(nmPath))
	if err != nil {
		n.drop(b)
		return nil, err
	}
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		defer func() {
			if ctx.Err() == nil {
				n.drop(b) // the bus went away
			}
		}()
		for range sigs {
			select {
			case out <- struct{}{}:
			default:
			}
		}
	}()
	return out, nil
}

func str(v dbus.Variant) string {
	s, _ := v.Value().(string)
	return s
}

// clip cuts s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// Effective turns NetworkManager's view and the user's policy into the
// Network netd reports.
func Effective(n NMNetwork, policy, since string) proto.Network {
	if !n.Connected {
		return proto.Network{}
	}
	if policy == "" {
		policy = proto.PolicyAuto
	}
	metered := false
	switch policy {
	case proto.PolicyAlways:
		metered = true
	case proto.PolicyNever, proto.PolicyWatch:
		metered = false
	default:
		metered = n.Metered == "yes" || n.Metered == "guess-yes"
	}
	// No interface: nothing to count on.
	if n.Interface == "" {
		metered = false
	}
	return proto.Network{
		Connected: true, NMUUID: n.UUID, Name: n.Name, SSID: n.SSID, BSSID: n.BSSID,
		GatewayMAC: n.GatewayMAC, Kind: n.Kind, Interface: n.Interface, NMMetered: n.Metered,
		Policy: policy, Metered: metered, Active: metered || policy == proto.PolicyWatch && n.Interface != "", Since: since,
	}
}
