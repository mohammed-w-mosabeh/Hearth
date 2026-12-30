package netd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// fakeBus is NetworkManager on a fake system bus.
type fakeBus struct {
	props    map[string]map[string]dbus.Variant // path|iface
	settings map[string]map[string]dbus.Variant
	updated  map[string]map[string]dbus.Variant
	flags    uint32
}

func (b *fakeBus) GetAll(_ context.Context, _ string, path dbus.ObjectPath, iface string) (map[string]dbus.Variant, error) {
	p, ok := b.props[string(path)+"|"+iface]
	if !ok {
		return nil, errors.New("no such object")
	}
	return p, nil
}

func (b *fakeBus) Call(_ context.Context, _ string, _ dbus.ObjectPath, method string, out []any, args ...any) error {
	switch method {
	case nmIfc + ".Settings.GetConnectionByUuid":
		*(out[0].(*dbus.ObjectPath)) = "/org/freedesktop/NetworkManager/Settings/7"
	case nmIfc + ".Settings.Connection.GetSettings":
		*(out[0].(*map[string]map[string]dbus.Variant)) = b.settings
	case nmIfc + ".Settings.Connection.Update2":
		b.updated = args[0].(map[string]map[string]dbus.Variant)
		b.flags = args[1].(uint32)
	default:
		return errors.New("unexpected call " + method)
	}
	return nil
}

func (b *fakeBus) Set(context.Context, string, dbus.ObjectPath, string, string, any) error {
	return errors.New("not used")
}

func (b *fakeBus) Watch(context.Context, ...dbus.MatchOption) (<-chan *dbus.Signal, error) {
	return nil, errors.New("not used")
}

const testUUID = "0b5b1f6e-7c43-4c8e-9a3e-2f1d9b0c6a11"

func hotspotBus(t *testing.T) (*fakeBus, string) {
	v := dbus.MakeVariant
	arp := filepath.Join(t.TempDir(), "arp")
	if err := os.WriteFile(arp, []byte("IP address       HW type     Flags       HW address            Mask     Device\n"+
		"192.168.43.1     0x1         0x2         AA:BB:CC:00:11:22     *        wlp2s0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &fakeBus{props: map[string]map[string]dbus.Variant{
		"/org/freedesktop/NetworkManager|" + nmIfc: {"PrimaryConnection": v(dbus.ObjectPath("/ac/1"))},
		"/ac/1|" + nmIfc + ".Connection.Active": {"Id": v("Phone"), "Uuid": v(testUUID), "Type": v("802-11-wireless"),
			"Devices": v([]dbus.ObjectPath{"/dev/3"}), "Ip4Config": v(dbus.ObjectPath("/ip4/1"))},
		"/dev/3|" + nmIfc + ".Device":          {"Interface": v("wlp2s0"), "IpInterface": v("wlp2s0"), "DeviceType": v(uint32(2)), "Metered": v(uint32(3))},
		"/dev/3|" + nmIfc + ".Device.Wireless": {"ActiveAccessPoint": v(dbus.ObjectPath("/ap/9"))},
		"/ap/9|" + nmIfc + ".AccessPoint":      {"Ssid": v([]byte("Phone \xff")), "HwAddress": v("AA:BB:CC:00:11:22")},
		"/ip4/1|" + nmIfc + ".IP4Config":       {"Gateway": v("192.168.43.1")},
	}}, arp
}

func TestNMCurrentHotspot(t *testing.T) {
	bus, arp := hotspotBus(t)
	n, err := (&NM{Bus: bus, ARP: arp}).Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := NMNetwork{Connected: true, UUID: testUUID, Name: "Phone", SSID: "Phone \uFFFD", BSSID: "aa:bb:cc:00:11:22",
		GatewayMAC: "aa:bb:cc:00:11:22", Kind: "wifi", Interface: "wlp2s0", Metered: "guess-yes"}
	if n != want {
		t.Fatalf("got %+v\nwant %+v", n, want)
	}
	if e := Effective(n, "", "t"); !e.Metered || e.Policy != proto.PolicyAuto {
		t.Errorf("guess-yes under auto: %+v", e)
	}
	if e := Effective(n, proto.PolicyNever, "t"); e.Metered {
		t.Error("never is never metered")
	}
	n.Metered = "no"
	if e := Effective(n, proto.PolicyAlways, "t"); !e.Metered {
		t.Error("always is always metered")
	}
	if e := Effective(n, proto.PolicyWatch, "t"); e.Metered || !e.Active {
		t.Errorf("watch is active and not metered: %+v", e)
	}
	n.Interface = ""
	if e := Effective(n, proto.PolicyWatch, "t"); e.Active {
		t.Error("active without an interface")
	}
	if e := Effective(n, proto.PolicyAlways, "t"); e.Metered {
		t.Error("metered without an interface")
	}
}

func TestNMCurrentUSBTetherAndNone(t *testing.T) {
	bus, arp := hotspotBus(t)
	bus.props["/dev/3|"+nmIfc+".Device"] = map[string]dbus.Variant{"Interface": dbus.MakeVariant("enx0a1b2c3d4e5f"),
		"DeviceType": dbus.MakeVariant(uint32(1)), "Driver": dbus.MakeVariant("rndis_host"), "Metered": dbus.MakeVariant(uint32(1))}
	n, err := (&NM{Bus: bus, ARP: arp}).Current(context.Background())
	if err != nil || n.Kind != "usb-tether" || n.Interface != "enx0a1b2c3d4e5f" || n.Metered != "yes" {
		t.Fatalf("%+v %v", n, err)
	}
	bus.props["/org/freedesktop/NetworkManager|"+nmIfc]["PrimaryConnection"] = dbus.MakeVariant(dbus.ObjectPath("/"))
	if n, err := (&NM{Bus: bus}).Current(context.Background()); err != nil || n.Connected {
		t.Fatalf("no primary connection: %+v %v", n, err)
	}
	if _, err := (&NM{Bus: &fakeBus{}}).Current(context.Background()); !errors.Is(err, ErrNoNM) {
		t.Fatalf("no NetworkManager: %v", err)
	}
}

func TestSetMeteredChangesOnlyMetered(t *testing.T) {
	v := dbus.MakeVariant
	bus := &fakeBus{settings: map[string]map[string]dbus.Variant{
		"connection":      {"id": v("Phone"), "uuid": v(testUUID), "metered": v(int32(0))},
		"ipv4":            {"method": v("auto"), "addresses": v([][]uint32{}), "address-data": v([]map[string]dbus.Variant{})},
		"802-11-wireless": {"ssid": v([]byte("Phone"))},
	}}
	if err := (&NM{Bus: bus}).SetMetered(context.Background(), testUUID, "yes"); err != nil {
		t.Fatal(err)
	}
	if bus.updated["connection"]["metered"].Value().(int32) != 1 || bus.flags != 1 {
		t.Fatalf("update %+v flags %d", bus.updated["connection"], bus.flags)
	}
	if _, ok := bus.updated["ipv4"]["addresses"]; ok {
		t.Error("deprecated addresses kept beside address-data")
	}
	if bus.updated["connection"]["id"].Value().(string) != "Phone" || bus.updated["802-11-wireless"] == nil {
		t.Error("other settings lost")
	}
	if err := (&NM{Bus: bus}).SetMetered(context.Background(), "not-a-uuid", "yes"); err == nil {
		t.Error("bad uuid accepted")
	}
	if err := (&NM{Bus: bus}).SetMetered(context.Background(), testUUID, "sometimes"); err == nil {
		t.Error("bad value accepted")
	}
}

func TestPolicies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "netd", "networks.json")
	p := &Policies{Path: path}
	if err := p.Load(); err != nil {
		t.Fatal(err)
	}
	if p.Get(testUUID) != proto.PolicyAuto {
		t.Fatal("unknown network is not auto")
	}
	if err := p.Set(testUUID, proto.PolicyAlways, NMNetwork{UUID: testUUID, SSID: "Phone"}, "2026-12-21T10:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v %v", fi.Mode(), err)
	}
	q := &Policies{Path: path}
	if err := q.Load(); err != nil || q.Get(testUUID) != proto.PolicyAlways {
		t.Fatalf("reloaded %v %v", q.Get(testUUID), err)
	}
	if err := q.Set(testUUID, "sometimes", NMNetwork{}, ""); err == nil {
		t.Error("bad policy accepted")
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (&Policies{Path: path}).Load(); err == nil {
		t.Error("damaged file accepted")
	}
	if _, err := os.Stat(path + ".bad"); err != nil {
		t.Error("damaged file not set aside")
	}
}

type watchBus struct {
	fakeBus
	sigs chan *dbus.Signal
}

func (b *watchBus) Watch(context.Context, ...dbus.MatchOption) (<-chan *dbus.Signal, error) {
	return b.sigs, nil
}

func TestNMRedialsAfterTheBusDrops(t *testing.T) {
	var dials []*watchBus
	n := &NM{Dial: func(context.Context) (dbusx.Bus, error) {
		b := &watchBus{sigs: make(chan *dbus.Signal)}
		dials = append(dials, b)
		return b, nil
	}}
	ctx := context.Background()
	ch, err := n.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dials[0].sigs <- &dbus.Signal{}
	<-ch
	close(dials[0].sigs) // the system bus restarted
	if _, ok := <-ch; ok {
		t.Fatal("changes kept going on a dead bus")
	}
	if _, err := n.Changes(ctx); err != nil || len(dials) != 2 {
		t.Fatalf("no redial: %v, %d dials", err, len(dials))
	}
	if _, err := (&NM{}).Current(ctx); !errors.Is(err, ErrNoNM) {
		t.Fatalf("no bus: %v", err)
	}
}
