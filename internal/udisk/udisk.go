// Package udisk lists, mounts and unmounts file systems through udisks2.
package udisk

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
)

// Volumes are the file systems of this machine, as udisks2 knows them. It
// also mounts a disk that the desktop has not mounted, without a password
// where the user may do so by hand.
type Volumes struct {
	Dial func(ctx context.Context) (dbusx.Bus, error)
}

// Volume is a file system that a backup can go to.
type Volume struct {
	UUID      string `json:"uuid"`
	Label     string `json:"label"`
	Model     string `json:"model"`
	FS        string `json:"fs"`
	Size      uint64 `json:"size"`
	At        string `json:"at"` // where it is mounted, "" when it is not
	Removable bool   `json:"removable"`

	path dbus.ObjectPath
}

const (
	udisks    = "org.freedesktop.UDisks2"
	udisksObj = dbus.ObjectPath("/org/freedesktop/UDisks2")
	udisksFS  = udisks + ".Filesystem"
	mountWait = 40 * time.Second
)

// ErrNoDisk: no such file system is plugged in.
var ErrNoDisk = errors.New("the disk is not plugged in")

// List returns the file systems that are plugged in, removable ones first.
func (v Volumes) List(ctx context.Context) ([]Volume, error) {
	bus, err := v.Dial(ctx)
	if err != nil {
		return nil, err
	}
	defer closeBus(bus)
	var all map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := bus.Call(ctx, udisks, udisksObj, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", []any{&all}); err != nil {
		return nil, err
	}
	return volumesOf(all), nil
}

func volumesOf(all map[dbus.ObjectPath]map[string]map[string]dbus.Variant) []Volume {
	out := []Volume{}
	for path, ifs := range all {
		b, fs := ifs[udisks+".Block"], ifs[udisksFS]
		if b == nil || fs == nil {
			continue
		}
		one := Volume{UUID: text(b["IdUUID"]), Label: text(b["IdLabel"]), FS: text(b["IdType"]), path: path}
		one.Size, _ = b["Size"].Value().(uint64)
		ignore, _ := b["HintIgnore"].Value().(bool)
		if one.UUID == "" || ignore || one.FS == "swap" || strings.HasPrefix(one.FS, "crypto") {
			continue
		}
		if points, ok := fs["MountPoints"].Value().([][]byte); ok && len(points) > 0 {
			one.At = strings.TrimRight(string(points[0]), "\x00")
		}
		system, _ := b["HintSystem"].Value().(bool)
		one.Removable = !system
		if p, ok := b["Drive"].Value().(dbus.ObjectPath); ok {
			d := all[p][udisks+".Drive"]
			one.Model = strings.TrimSpace(text(d["Vendor"]) + " " + text(d["Model"]))
			if r, _ := d["Removable"].Value().(bool); r {
				one.Removable = true
			}
		}
		out = append(out, one)
	}
	slices.SortFunc(out, func(a, b Volume) int {
		if a.Removable != b.Removable {
			if a.Removable {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(a.Label, b.Label), strings.Compare(a.UUID, b.UUID))
	})
	return out
}

func text(v dbus.Variant) string {
	s, _ := v.Value().(string)
	return strings.ToValidUTF8(s, "")
}

func closeBus(b dbusx.Bus) {
	if c, ok := b.(interface{ Close() error }); ok {
		_ = c.Close()
	}
}

// slow is a call that may take longer than others: a disk has to spin up, or
// to write what is left. The options forbid the question it could ask.
func slow(b dbusx.Bus) func(ctx context.Context, dest string, path dbus.ObjectPath, method string, out []any, args ...any) error {
	if c, ok := b.(*dbusx.Conn); ok {
		return c.CallInteractive
	}
	return b.Call
}

// Mount returns where a file system is mounted, and mounts it first if need
// be; mine says that it was not mounted before.
func (v Volumes) Mount(ctx context.Context, uuid string) (at string, mine bool, err error) {
	l, err := v.List(ctx)
	if err != nil {
		return "", false, err
	}
	i := slices.IndexFunc(l, func(x Volume) bool { return x.UUID == uuid })
	if i < 0 {
		return "", false, ErrNoDisk
	}
	if l[i].At != "" {
		return l[i].At, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, mountWait)
	defer cancel()
	bus, err := v.Dial(ctx)
	if err != nil {
		return "", false, err
	}
	defer closeBus(bus)
	// Nobody is asked for a password by a run that nobody started.
	err = slow(bus)(ctx, udisks, l[i].path, udisksFS+".Mount", []any{&at}, map[string]dbus.Variant{"auth.no_user_interaction": dbus.MakeVariant(true)})
	return at, err == nil, err
}

// Unmount unmounts a file system that Mount mounted. One in use stays.
func (v Volumes) Unmount(ctx context.Context, uuid string) error {
	l, err := v.List(ctx)
	if err != nil {
		return err
	}
	for _, x := range l {
		if x.UUID != uuid || x.At == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, mountWait)
		defer cancel()
		bus, err := v.Dial(ctx)
		if err != nil {
			return err
		}
		defer closeBus(bus)
		return slow(bus)(ctx, udisks, x.path, udisksFS+".Unmount", nil, map[string]dbus.Variant{"auth.no_user_interaction": dbus.MakeVariant(true)})
	}
	return nil
}

// Watch sends when a file system appears, until ctx ends or the bus is gone.
func (v Volumes) Watch(ctx context.Context, changed chan<- struct{}) error {
	bus, err := v.Dial(ctx)
	if err != nil {
		return err
	}
	defer closeBus(bus)
	sigs, err := bus.Watch(ctx, dbus.WithMatchSender(udisks), dbus.WithMatchObjectPath(udisksObj), dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"), dbus.WithMatchMember("InterfacesAdded"))
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case s, ok := <-sigs:
			if !ok {
				return errors.New("lost the connection to udisks")
			}
			if len(s.Body) != 2 {
				continue
			}
			if ifs, _ := s.Body[1].(map[string]map[string]dbus.Variant); ifs[udisksFS] == nil {
				continue
			}
			select {
			case changed <- struct{}{}:
			default:
			}
		}
	}
}
