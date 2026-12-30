package hissa

import (
	"bufio"
	"context"
	"io"
	"net/netip"
	"os"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Network.Tether: why a network looks like a phone's hotspot, asked once,
// and then the user's answer.
const (
	TetherIPhone = "iphone" // the subnet iPhones give out
	TetherUSB    = "usb"    // a phone on a cable, or over Bluetooth
	TetherPhone  = "phone"  // a phone maker's address, or a made-up one, at the gateway
	TetherYes    = "yes"
	TetherNo     = "no"
)

// iPhoneNet is what every iPhone's Personal Tether uses.
var iPhoneNet = netip.MustParsePrefix("172.20.10.0/28")

// ouiFile is systemd's list of the makers of network cards.
const ouiFile = "/usr/lib/udev/hwdb.d/20-OUI.hwdb"

// phoneMakers begin the names of makers whose access points are phones.
// Those that also sell routers under the same name (Google, Xiaomi, Huawei
// Technologies) are left out. A name with a comma or space after it matches.
var phoneMakers = []string{
	"apple", "samsung electronics", "huawei device", "honor device", "guangdong oppo mobile", "oneplus", "vivo mobile",
	"motorola mobility", "realme", "tecno mobile", "infinix mobility", "transsion", "nothing technology", "hmd global", "fairphone",
}

// hotspotHint is why n looks like a phone's hotspot, or "". gateway is its
// router's address; oui opens ouiFile.
func hotspotHint(n proto.Network, gateway netip.Addr, oui func() (io.ReadCloser, error)) string {
	switch n.Kind {
	case "usb-tether":
		return TetherUSB
	case "wifi":
	default:
		return ""
	}
	if iPhoneNet.Contains(gateway.Unmap()) {
		return TetherIPhone
	}
	if phoneMAC(n.GatewayMAC, oui) {
		return TetherPhone
	}
	return ""
}

// phoneMAC reports whether mac is a phone maker's, or made up (the locally
// administered bit): Android gives each hotspot a random one.
func phoneMAC(mac string, oui func() (io.ReadCloser, error)) bool {
	hex := strings.ToUpper(strings.ReplaceAll(mac, ":", ""))
	if len(hex) != 12 {
		return false
	}
	if strings.ContainsRune("2367ABEF", rune(hex[1])) {
		return true
	}
	f, err := oui()
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	want, found := "OUI:"+hex[:6]+"*", false
	for sc := bufio.NewScanner(f); sc.Scan(); {
		if !found {
			found = sc.Text() == want
			continue
		}
		maker, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "ID_OUI_FROM_DATABASE=")
		if !ok {
			return false
		}
		maker = strings.ToLower(maker)
		for _, p := range phoneMakers {
			if rest, ok := strings.CutPrefix(maker, p); ok && (rest == "" || rest[0] == ' ' || rest[0] == ',') {
				return true
			}
		}
		return false
	}
	return false
}

// lookForTether notes that the network looks like a hotspot and says so,
// once: after that the network's hotspot field is never empty again.
func (s *Service) lookForTether(ctx context.Context, n proto.Network) {
	if n.Policy != proto.PolicyAuto {
		return // the user has decided
	}
	saved, err := s.Store.networkByUUID(ctx, n.NMUUID)
	if err != nil || saved.Tether != "" {
		return
	}
	var gateway netip.Addr
	if s.Gateway != nil {
		gateway = s.Gateway(n.Interface)
	}
	hint := hotspotHint(n, gateway, func() (io.ReadCloser, error) { return os.Open(ouiFile) })
	if hint == "" {
		return
	}
	if err := s.Store.SetTether(ctx, saved.ID, hint); err != nil {
		s.log().Warn("hissa: hotspot", "err", err.Error())
		return
	}
	s.tell(notice{hotspot: s.networkName(ctx, n.NMUUID)})
}

// SetTether stores a hint or the user's answer.
func (s *Store) SetTether(ctx context.Context, id int64, v string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE hissa_networks SET hotspot = ? WHERE id = ?`, v, id)
	return err
}
