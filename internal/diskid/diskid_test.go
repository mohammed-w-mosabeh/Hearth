package diskid

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

// machine has a disk sda with / (sda1), a LUKS volume (sda2) with /home, a
// second disk sdb in a volume group with sdc, a stick, a loop file, Btrfs on
// sda3, an NTFS disk through FUSE and a network folder.
func machine(t *testing.T) (Reader, func(string) string) {
	t.Helper()
	root := t.TempDir()
	put := func(p, c string) {
		p = filepath.Join(root, p)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o750), os.WriteFile(p, []byte(c), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	link := func(to, at string) {
		at = filepath.Join(root, at)
		if err := errors.Join(os.MkdirAll(filepath.Dir(at), 0o750), os.Symlink(filepath.Join(root, to), at)); err != nil {
			t.Fatal(err)
		}
	}
	block := func(dir, dev string, parts ...string) {
		put(dir+"/dev", dev+"\n")
		link(dir, "sys/dev/block/"+dev)
		link(dir, "sys/class/block/"+filepath.Base(dir))
		put("dev/"+filepath.Base(dir), "")
		for _, p := range parts {
			put(dir+"/"+p+"/dev", "")
		}
	}
	pci := "sys/devices/pci0/ata1/block/"
	for _, d := range [][2]string{{"sda", "8:0"}, {"sdb", "8:16"}, {"sdc", "8:32"}, {"sde", "8:64"}} {
		block(pci+d[0], d[1])
		put(pci+d[0]+"/removable", "0\n")
	}
	for _, p := range [][3]string{{"sda", "sda1", "8:1"}, {"sda", "sda2", "8:2"}, {"sda", "sda3", "8:3"}, {"sdb", "sdb1", "8:17"}, {"sde", "sde1", "8:65"}} {
		block(pci+p[0]+"/"+p[1], p[2])
		put(pci+p[0]+"/"+p[1]+"/partition", "1\n")
	}
	usb := "sys/devices/pci0/usb1/1-1/block/sdd"
	block(usb, "8:48")
	block(usb+"/sdd1", "8:49")
	put(usb+"/sdd1/partition", "1\n")
	for n, v := range map[string]struct {
		dev   string
		parts []string
	}{"dm-0": {"253:0", []string{pci + "sda/sda2"}}, "dm-1": {"253:1", []string{pci + "sdb/sdb1", pci + "sdc"}}} {
		dir := "sys/devices/virtual/block/" + n
		block(dir, v.dev)
		for _, p := range v.parts {
			link(p, dir+"/slaves/"+filepath.Base(p))
		}
	}
	link("dev/dm-0", "dev/mapper/home")
	link("dev/sdd1", "dev/disk/by-uuid/AB-12")
	link("dev/sde1", "dev/disk/by-uuid/NTFS1")
	link("dev/sda3", "dev/disk/by-uuid/btrfs-1")
	at := func(p string) string { return filepath.Join(root, "fs", p) }
	block("sys/devices/virtual/block/loop0", "7:0")
	put("sys/devices/virtual/block/loop0/loop/backing_file", at("home/disk.img")+"\n")
	info := ""
	devs := map[string]uint64{}
	for i, m := range []struct {
		path, dev, inside, fs, source string
		major, minor                  uint32
	}{
		{"", "8:1", "/", "ext4", "/dev/sda1", 8, 1}, {"home", "253:0", "/", "ext4", "/dev/mapper/home", 253, 0}, {"opt", "253:0", "/system/opt", "ext4", "/dev/mapper/home", 253, 0},
		{"data", "253:1", "/", "xfs", "/dev/dm-1", 253, 1}, {`my\040stick`, "8:49", "/", "vfat", "/dev/sdd1", 8, 49}, {"img", "7:0", "/", "ext4", "/dev/loop0", 7, 0},
		{"btr", "0:40", "/@sub", "btrfs", "/dev/sda3", 0, 41}, {"ntfs", "0:50", "/", "fuseblk", "/dev/sde1", 0, 50}, {"nas", "0:60", "/", "nfs4", "nas:/x", 0, 60}, {"ram", "0:70", "/", "tmpfs", "tmpfs", 0, 70},
	} {
		at := filepath.Join(root, "fs", m.path)
		info += "1 1 " + m.dev + " " + m.inside + " " + at + " rw shared:1 - " + m.fs + " " + m.source + " rw\n"
		_ = i
		devs[filepath.Join(root, "fs", unescaped(m.path))] = unix.Mkdev(m.major, m.minor)
	}
	put("proc/self/mountinfo", info+"broken line\n")
	for p := range devs {
		if err := os.MkdirAll(filepath.Join(p, "in"), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	put("fs/home/disk.img", "x")
	return Reader{Root: root, Stat: func(p string) (uint64, error) {
		for ; len(p) >= len(root); p = filepath.Dir(p) {
			if d, ok := devs[p]; ok {
				return d, nil
			}
		}
		return 0, os.ErrNotExist
	}}, at
}

func unescaped(s string) string {
	if s == `my\040stick` {
		return "my stick"
	}
	return s
}

func TestOf(t *testing.T) {
	r, at := machine(t)
	for _, c := range []struct {
		path              string
		disks             []string
		uuid              string
		remote, removable bool
	}{
		{"in", []string{"sda"}, "", false, false},
		{"home/in", []string{"sda"}, "", false, false}, // LUKS on the same disk
		{"opt/in", []string{"sda"}, "", false, false},  // a bind mount of it
		{"data/in", []string{"sdb", "sdc"}, "", false, false},
		{"my stick/in", []string{"sdd"}, "AB-12", false, true},
		{"img/in", []string{"sda"}, "", false, false}, // a file in /home
		{"btr/in", []string{"sda"}, "btrfs-1", false, false},
		{"ntfs/in", []string{"sde"}, "NTFS1", false, false},
		{"nas/in", nil, "", true, false},
	} {
		w, err := r.Of(at(c.path))
		if err != nil || !slices.Equal(w.Disks, c.disks) || w.UUID != c.uuid || w.Remote != c.remote || w.Removable != c.removable {
			t.Errorf("%s: %+v %v", c.path, w, err)
		}
	}
	if _, err := r.Of(at("ram/in")); !errors.Is(err, ErrUnknown) {
		t.Errorf("a folder in memory: %v", err)
	}
	if _, err := r.Of(at("none")); err == nil {
		t.Error("a folder that is not there")
	}
	home, _ := r.Of(at("home"))
	root, _ := r.Of(at(""))
	data, _ := r.Of(at("data"))
	if len(Shared(home, root)) != 1 || len(Shared(home, data)) != 0 {
		t.Error("shared disks")
	}
}

func TestMounted(t *testing.T) {
	r, at := machine(t)
	for uuid, want := range map[string]string{"AB-12": at("my stick"), "NTFS1": at("ntfs"), "btrfs-1": at("btr"), "none": "", "../x": "", "": ""} {
		if got := r.Mounted(uuid); got != want {
			t.Errorf("%s: %q, want %q", uuid, got, want)
		}
	}
}

func FuzzMounts(f *testing.F) {
	f.Add("25 1 8:1 / / rw shared:1 - ext4 /dev/sda1 rw\n26 25 0:40 /@ /a\\040b rw - btrfs /dev/sda3 rw")
	f.Fuzz(func(t *testing.T, s string) {
		for _, m := range mounts(s) {
			if m.at == "" || m.dev == "" {
				t.Fatalf("%+v", m)
			}
		}
	})
}
