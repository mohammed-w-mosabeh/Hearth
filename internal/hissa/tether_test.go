package hissa

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

const ouis = `# comment
OUI:0017F2*
 ID_OUI_FROM_DATABASE=Apple, Inc.

OUI:F4F5E8*
 ID_OUI_FROM_DATABASE=Google, Inc.

OUI:001122*
 ID_OUI_FROM_DATABASE=Applebaum Routers
`

func TestTetherHint(t *testing.T) {
	open := func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(ouis)), nil }
	for _, c := range []struct{ kind, mac, gw, want string }{
		{"wifi", "", "172.20.10.1", TetherIPhone},
		{"wifi", "", "::ffff:172.20.10.1", TetherIPhone},
		{"wifi", "", "172.20.10.17", ""},
		{"ethernet", "", "172.20.10.1", ""}, // an office's own subnet
		{"usb-tether", "", "", TetherUSB},
		{"wifi", "00:17:f2:01:02:03", "192.168.1.1", TetherPhone},
		{"wifi", "f4:f5:e8:01:02:03", "192.168.1.1", ""}, // Google sells routers
		{"wifi", "00:11:22:01:02:03", "192.168.1.1", ""}, // a name that only starts alike
		{"wifi", "00:99:99:01:02:03", "192.168.1.1", ""}, // no such maker
		{"wifi", "8a:01:02:03:04:05", "192.168.43.1", TetherPhone},
		{"wifi", "", "", ""},
		{"mobile", "8a:01:02:03:04:05", "", ""},
	} {
		gw, _ := netip.ParseAddr(c.gw)
		if got := hotspotHint(proto.Network{Kind: c.kind, GatewayMAC: c.mac}, gw, open); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	none := func() (io.ReadCloser, error) { return nil, errors.New("no list") }
	if phoneMAC("00:17:f2:01:02:03", none) {
		t.Error("guessed a maker without the list")
	}
}

// Gate 10: a first-seen iPhone hotspot asks "Is this a hotspot?", once.
func TestTetherIsAskedOnce(t *testing.T) {
	nd := &fakeNetd{callFn: func(a proto.SetNetworkPolicyArgs) (proto.SetNetworkPolicyResult, error) {
		return proto.SetNetworkPolicyResult{}, nil
	}}
	s, _ := newService(t, nd)
	s.Gateway = func(iface string) netip.Addr {
		if iface != "wlp2s0" {
			t.Errorf("asked for %q", iface)
		}
		return netip.MustParseAddr("172.20.10.1")
	}
	s.Notify = func(context.Context, string, string, string) error { return nil }
	ctx := context.Background()
	event := func(policy string) {
		b, _ := json.Marshal(proto.NetworkChanged{Network: proto.Network{Connected: true, NMUUID: uuid, Name: "Phone", Kind: "wifi",
			Interface: "wlp2s0", Policy: policy}, State: proto.StateUnmetered})
		s.handle("NetworkChanged", b)
	}
	get := func() Network {
		n, err := s.Store.networkByUUID(ctx, uuid)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	event(proto.PolicyAlways)
	if get().Tether != "" || len(s.noticeCh()) != 0 {
		t.Fatal("asked though the user had decided")
	}
	event(proto.PolicyAuto)
	event(proto.PolicyAuto)
	if get().Tether != TetherIPhone || len(s.noticeCh()) != 1 {
		t.Fatalf("%+v, %d notices", get(), len(s.noticeCh()))
	}
	travel := profileByName(t, s.Store, "Travel")

	// An answer that could not be carried out leaves the question.
	nd.callFn = func(proto.SetNetworkPolicyArgs) (proto.SetNetworkPolicyResult, error) {
		return proto.SetNetworkPolicyResult{}, proto.Errorf(proto.CodeUnavailable, "gone")
	}
	id := itoa(get().ID)
	if code := putNetwork(t, s, id, `{"hotspot":true}`); code == http.StatusOK || get().Tether != TetherIPhone {
		t.Fatalf("%d, %+v", code, get())
	}
	var asked string
	nd.callFn = func(a proto.SetNetworkPolicyArgs) (proto.SetNetworkPolicyResult, error) {
		asked = a.Policy
		return proto.SetNetworkPolicyResult{}, nil
	}
	if code := putNetwork(t, s, id, `{"hotspot":true,"profile_id":`+itoa(travel.ID)+`}`); code != http.StatusOK {
		t.Fatal(code)
	}
	if n := get(); n.Tether != TetherYes || n.MeteredPolicy != proto.PolicyAlways || n.ProfileID != travel.ID || asked != proto.PolicyAlways {
		t.Fatalf("%+v, netd was told %q", n, asked)
	}

	// No changes nothing else, and is never asked again.
	if err := s.Store.SetPolicy(ctx, get().ID, proto.PolicyAuto); err != nil {
		t.Fatal(err)
	}
	asked = ""
	if code := putNetwork(t, s, id, `{"hotspot":false}`); code != http.StatusOK || asked != "" {
		t.Fatal(code, asked)
	}
	event(proto.PolicyAuto)
	if get().Tether != TetherNo || len(s.noticeCh()) != 1 {
		t.Fatalf("asked again: %+v", get())
	}
}

func putNetwork(t *testing.T, s *Service, id, body string) int {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, "/api/v1/hissa/networks/"+id, strings.NewReader(body))
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	s.handlePutNetwork(w, r)
	return w.Code
}
