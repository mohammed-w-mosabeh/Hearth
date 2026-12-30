package fullpoint

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/points"
)

// tree writes files: a name that ends in "/" is a folder, "-> x" a link and
// "= x" a hard link.
func tree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	names := []string{}
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, late := range []bool{false, true} {
		for _, n := range names {
			p, c := filepath.Join(dir, n), files[n]
			if strings.HasPrefix(c, "= ") != late {
				continue
			}
			must(t, os.MkdirAll(filepath.Dir(p), 0o750))
			switch {
			case strings.HasSuffix(n, "/"):
				must(t, os.MkdirAll(p, 0o750))
			case strings.HasPrefix(c, "-> "):
				must(t, os.Symlink(c[3:], p))
			case late:
				must(t, os.Link(filepath.Join(dir, c[2:]), p))
			default:
				must(t, os.WriteFile(p, []byte(c), 0o600))
			}
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// look lists all there is, with everything a restore has to give back.
func look(t *testing.T, dir string, skip Skip) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, walk(context.Background(), dir, func(rel string, m *meta) (bool, error) {
		what := skip.of(rel)
		if what == skipAll {
			return false, nil
		}
		s := fmt.Sprintf("%o %d:%d %s %v %d", m.mode, m.uid, m.gid, m.link, m.x, m.rdev)
		if m.kind() != unix.S_IFLNK && what != skipInside {
			s += fmt.Sprintf(" t%d", m.mtime)
		}
		if m.regular() {
			b, err := os.ReadFile(filepath.Join(dir, rel)) // #nosec G304 -- a file this test made
			if err != nil {
				return false, err
			}
			s += fmt.Sprintf(" n%d %q", m.links, b[:min(len(b), 100)])
		}
		out[rel] = s
		return what != skipInside, nil
	}))
	return out
}

func same(t *testing.T, want, got map[string]string) {
	t.Helper()
	for n, w := range want {
		if got[n] != w {
			t.Errorf("%s: %s, not %s", n, got[n], w)
		}
	}
	for n := range got {
		if _, ok := want[n]; !ok {
			t.Errorf("%s is there", n)
		}
	}
}

const grubMenu = `menuentry 'Debian' --class debian $menuentry_id_option 'gnulinux-simple-a' {
	search --no-floppy --fs-uuid --set=root a
	linux	/boot/vmlinuz-6.12.9 root=UUID=a ro quiet splash
	initrd	/boot/initrd.img-6.12.9
}
submenu 'Advanced options' $menuentry_id_option 'gnulinux-advanced-a' {
	menuentry 'Debian, 6.12.9' $menuentry_id_option 'gnulinux-6.12.9-advanced-a' {
		linux	/boot/vmlinuz-6.12.9 root=UUID=a ro quiet
	}
	menuentry 'Debian, 6.12.6' $menuentry_id_option 'gnulinux-6.12.6-advanced-a' {
		linux	/boot/vmlinuz-6.12.6 root=UUID=a ro quiet
	}
}
`

func status(pkgs ...string) string {
	var b strings.Builder
	for _, p := range pkgs {
		n, v, _ := strings.Cut(p, "=")
		fmt.Fprintf(&b, "Package: %s\nStatus: install ok installed\nArchitecture: amd64\nVersion: %s\n\n", n, v)
	}
	return b.String()
}

const (
	rootID = "aaaaaaaa-0000-0000-0000-000000000001"
	homeID = "bbbbbbbb-0000-0000-0000-000000000002"
)

// l1 is a small root with /opt bind-mounted from a large /home.
const l1 = `25 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw,errors=remount-ro
26 25 8:2 / /home rw,relatime shared:2 - ext4 /dev/sda2 rw
27 25 8:2 /system/opt /opt rw,relatime shared:3 - ext4 /dev/sda2 rw
28 25 8:2 /system/flatpak /var/lib/flatpak rw,relatime shared:4 - ext4 /dev/sda2 rw
29 25 0:5 / /proc rw - proc proc rw
30 25 8:17 / /media/user/My\040Stick rw - vfat /dev/sdb1 rw
31 25 0:50 / /home/system/docker/overlay2/x/merged rw - overlay overlay rw,lowerdir=/a,upperdir=/home/system/docker/overlay2/x/diff,workdir=/w
`

type box struct {
	*Maker
	root, home string
}

// machine makes L1 out of folders; nothing is mounted.
func machine(t *testing.T) box {
	t.Helper()
	dir := t.TempDir()
	b := box{root: filepath.Join(dir, "root"), home: filepath.Join(dir, "disk2")}
	tree(t, b.root, map[string]string{
		"boot/vmlinuz-6.12.9": "kernel", "boot/initrd.img-6.12.9": "initrd", "boot/grub/grub.cfg": grubMenu, "boot/grub/i386-pc/x.mod": "m",
		"usr/lib/modules/6.12.9/modules.dep": "x", "usr/lib/libc.so": "good library", "usr/bin/tool": "tool", "usr/bin/tool2": "= usr/bin/tool", "lib": "-> usr/lib",
		"etc/fstab": "good", "etc/passwd": "me", "etc/systemd/system/app.service": "unit", "etc/docker/daemon.json": `{"data-root":"/home/system/docker"}`,
		"var/lib/dpkg/status": status("app=1.0", "base=2"), "var/lib/dpkg/info/app.list": "/.\n/opt\n/opt/app\n/opt/app/run\n", "var/lib/app/state": "one", "var/lib/dpkg/lock": "", "var/lib/dpkg/lock-frontend": "",
		"var/log/syslog": "log", "var/lib/docker/": "", "home/": "", "root/.bashrc": "mine", "opt/": "", "var/lib/hearth/points/": "", "proc/": "", "srv/web/index": "page",
		"usr/share/big": strings.Repeat("\x00", 700<<10) + "end",
	})
	tree(t, b.home, map[string]string{"user/file": "my file", "system/opt/app/run": "app 1", "system/docker/volumes/v/_data/db": "rows", "system/flatpak/repo": "x"})
	must(t, unix.Setxattr(filepath.Join(b.root, "usr/bin/tool"), "user.note", []byte("kept"), 0))
	must(t, unix.Chmod(filepath.Join(b.root, "usr/bin/tool"), 0o4755))
	must(t, os.Symlink(filepath.Join(b.home, "system"), filepath.Join(b.root, "home/system"))) // what the machine sees through /home
	store := Open(filepath.Join(dir, "state"))
	desk := NewDesk(dir)
	desk.seen[""], desk.seen[rootID], desk.seen[homeID] = b.root, b.root, b.home
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	store.Now = func() time.Time { now = now.Add(time.Minute); return now }
	store.Snap = filepath.Join(dir, "none")
	b.Maker = &Maker{Store: store, Desk: desk, Kernel: func() string { return "6.12.9" }, Machine: &Machine{Root: b.root,
		Mounts: func() ([]Mount, error) { return parseMounts(l1), nil },
		UUID:   func(m Mount) string { return map[string]string{"/dev/sda1": rootID, "/dev/sda2": homeID}[m.Source] },
		Space: func(d string) (uint64, uint64, error) {
			if strings.Contains(d, "disk2") || strings.HasSuffix(d, "home") {
				return 50 << 30, 60 << 30, nil
			}
			return 3 << 29, 20 << 30, nil
		}}}
	return b
}

func TestReady(t *testing.T) {
	b := machine(t)
	r, err := b.Machine.Check(t.Context(), b.Desk, b.Store.Settings(), nil)
	must(t, err)
	if r.Provider != ByCopy || r.Why != WhyCopy || r.Place != homeID || len(r.Places) != 2 || r.Places[1].ID != rootID || !r.Places[1].Root || !r.Fits || r.First == 0 {
		t.Errorf("%+v", r)
	}
	if len(r.Parts) != 3 || r.Parts[0].Path != "" || r.Parts[1].Path != "opt" || !r.Parts[1].Bind || !r.Parts[1].Include || r.Parts[1].From != "/home/system/opt" ||
		r.Parts[2].Path != "var/lib/flatpak" || r.Parts[2].Include {
		t.Errorf("parts %+v", r.Parts)
	}
	if !slices.Equal(r.Docker.Roots, []string{"/home/system/docker"}) || !slices.Equal(r.Left, []string{}) {
		t.Errorf("docker %+v, left %q", r.Docker, r.Left)
	}
	for kind, want := range map[string]Mount{WhyZFS: {FS: "zfs"}, WhyBtrfs: {FS: "btrfs", Sub: "/@rootfs"}, WhyBtrfsOdd: {FS: "btrfs", Sub: "/"}, WhyUnknownFS: {FS: "bcachefs"}} {
		if _, why := b.Machine.provider(want); why != kind {
			t.Errorf("%+v: %s", want, why)
		}
	}
	must(t, os.MkdirAll(filepath.Join(b.root, "sys/firmware/efi/efivars"), 0o750))
	loader := func(name string) {
		raw := []byte{6, 0, 0, 0}
		for _, c := range []byte(name) {
			raw = append(raw, c, 0)
		}
		must(t, os.WriteFile(filepath.Join(b.root, "sys/firmware/efi/efivars/LoaderInfo-x"), append(raw, 0, 0), 0o600))
	}
	loader("GRUB 2.12")
	if r, err = b.Machine.Check(t.Context(), b.Desk, Settings{}, nil); err != nil || r.Provider != ByCopy {
		t.Errorf("GRUB on UEFI: %+v %v", r, err)
	}
	loader("systemd-boot 257.8-1")
	if p, why := b.Machine.provider(Mount{FS: "ext4"}); p != "" || why != WhySdboot {
		t.Error("systemd-boot was not seen")
	}
}

func setup(t *testing.T, b box) {
	t.Helper()
	must(t, b.Setup(t.Context(), Settings{On: true, Auto: true, Keep: 2}))
	if c := b.Store.Settings(); c.Place != homeID || c.Where.Sub != placeDir || c.Provider != ByCopy {
		t.Fatalf("%+v", c)
	}
}

func damage(t *testing.T, b box) {
	t.Helper()
	at := func(n string) string { return filepath.Join(b.root, n) }
	fi, err := os.Stat(at("usr/lib/libc.so"))
	must(t, err)
	must(t, os.WriteFile(at("usr/lib/libc.so"), []byte("evil library"), 0o600)) // the same size and time
	must(t, os.Chtimes(at("usr/lib/libc.so"), fi.ModTime(), fi.ModTime()))
	must(t, os.Remove(at("etc/systemd/system/app.service")))
	must(t, os.WriteFile(at("etc/fstab"), []byte("bad line"), 0o600))
	must(t, os.Remove(at("usr/bin/tool")))
	must(t, os.RemoveAll(at("var/lib/app")))
	must(t, os.WriteFile(at("var/lib/app"), []byte("a file now"), 0o600))
	tree(t, b.root, map[string]string{"usr/new/deep/file": "added", "boot/vmlinuz-6.13": "newer", "etc/passwd.d/x": "x", "home/note": "of today", "srv/web/new": "page 2"})
	must(t, os.WriteFile(at("var/lib/dpkg/status"), []byte(status("app=2.0", "base=2", "extra=1")), 0o600))
	must(t, os.WriteFile(filepath.Join(b.home, "system/opt/app/run"), []byte("app 2, longer"), 0o600))
	must(t, os.WriteFile(filepath.Join(b.home, "system/docker/volumes/v/_data/db"), []byte("more rows"), 0o600))
}

func TestRestore(t *testing.T) {
	b := machine(t)
	setup(t, b)
	skip := NewSkip(Excluded("proc", "opt"))
	before, opt := look(t, b.root, skip), look(t, filepath.Join(b.home, "system/opt"), Skip{})
	p, err := b.Make(t.Context(), Request{Trigger: points.ByHand})
	must(t, err)
	if p.Packages != 2 || p.Files == 0 || p.Written != p.Bytes || len(p.Parts) != 2 {
		t.Errorf("%+v", p)
	}
	place := filepath.Join(b.home, placeDir)
	for _, n := range []string{"tree/root/home/user", "tree/root/var/lib/docker", "tree/root/var/log/syslog", "tree/root/root/.bashrc", "tree/root/srv/web", "tree/root/var/lib/hearth", "tree/root/boot/grub/i386-pc"} {
		if _, err := os.Lstat(filepath.Join(place, p.ID, n)); err == nil {
			t.Errorf("%s is in the point", n)
		}
	}
	if fi, err := os.Stat(place); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%v %v", fi.Mode(), err)
	}
	// A second point shares what did not change.
	q, err := b.Make(t.Context(), Request{Trigger: points.ByHand})
	must(t, err)
	if q.Written != 0 || q.Bytes != p.Bytes || q.Files != p.Files {
		t.Errorf("%+v", q)
	}
	damage(t, b)
	v, err := b.Preview(t.Context(), p.ID)
	must(t, err)
	if v.Blocked != "" || v.Kernel != "6.12.9" || v.Hash == "" || !slices.Equal(v.Packages, []Pkg{{"app:amd64", "2.0", "1.0"}, {"extra:amd64", "1", ""}}) || !slices.Equal(v.Folders, []string{"/var/lib/app"}) || v.Accounts {
		t.Errorf("%+v", v)
	}
	if names := fmt.Sprint(v.Config); !strings.Contains(names, "/etc/fstab write") || !strings.Contains(names, "/etc/passwd.d/x delete") || !strings.Contains(names, "app.service write") {
		t.Error(names)
	}
	if _, err := b.Restore(t.Context(), p.ID, strings.Repeat("0", 64)); err == nil {
		t.Error("another preview's hash was taken")
	}
	out, err := b.Restore(t.Context(), p.ID, v.Hash)
	must(t, err)
	if !out.Done || len(out.Failed) > 0 || !out.Restart || b.Store.Restoring() != nil || b.Store.Restored() == nil {
		t.Errorf("%+v", out)
	}
	same(t, before, look(t, b.root, skip))
	same(t, opt, look(t, filepath.Join(b.home, "system/opt"), Skip{}))
	for n, want := range map[string]string{filepath.Join(b.root, "home/note"): "of today", filepath.Join(b.root, "srv/web/new"): "page 2", filepath.Join(b.home, "system/docker/volumes/v/_data/db"): "more rows"} {
		if got, _ := os.ReadFile(n); string(got) != want { // #nosec G304 -- a file this test made
			t.Errorf("%s: %q", n, got)
		}
	}
}

// A restore that is cut off anywhere is finished by running it again.
func TestCut(t *testing.T) {
	b := machine(t)
	setup(t, b)
	skip := NewSkip(Excluded("proc", "opt"))
	before := look(t, b.root, skip)
	p, err := b.Make(t.Context(), Request{Trigger: points.ByHand})
	must(t, err)
	for cut := range 12 {
		damage(t, b)
		ctx, stop := context.WithCancel(t.Context())
		must(t, b.Store.Put(restoringFile, Restoring{Point: p.ID}))
		v, jobs, lists, err := b.preview(ctx, p, true)
		must(t, err)
		n := 0
		for _, j := range jobs {
			j.r.Tick = func(int64) {
				if n++; n > cut {
					stop()
				}
			}
		}
		_ = b.apply(ctx, jobs, lists, &Outcome{})
		stop()
		must(t, os.WriteFile(filepath.Join(b.root, "usr/lib", tempPrefix+"0011"), []byte("half"), 0o600))
		if r := b.Store.Restoring(); r == nil || r.Point != p.ID {
			t.Fatal("nothing says that it was cut off")
		}
		out, err := b.Restore(t.Context(), p.ID, "")
		must(t, err)
		if !out.Done || len(out.Failed) > 0 {
			t.Errorf("cut %d: %+v", cut, out)
		}
		same(t, before, look(t, b.root, skip))
		if v.Blocked != "" {
			t.Error(v.Blocked)
		}
	}
}

func TestRefusals(t *testing.T) {
	b := machine(t)
	setup(t, b)
	p, err := b.Make(t.Context(), Request{Trigger: points.ByHand})
	must(t, err)
	damage(t, b)
	in := filepath.Join(b.home, placeDir, p.ID, "tree/root")
	blocked := func(want string) {
		t.Helper()
		v, err := b.Preview(t.Context(), p.ID)
		must(t, err)
		if v.Blocked == "" { // found only when all is read
			before := look(t, b.root, Skip{})
			out, err := b.Restore(t.Context(), p.ID, v.Hash)
			must(t, err)
			v.Blocked = out.Error
			same(t, before, look(t, b.root, Skip{}))
		}
		if v.Blocked != want {
			t.Errorf("%q, not %q", v.Blocked, want)
		}
	}
	swap := func(n string, f func()) {
		must(t, os.Rename(filepath.Join(in, n), filepath.Join(in, "aside")))
		f()
		_ = os.RemoveAll(filepath.Join(in, n))
		must(t, os.Rename(filepath.Join(in, "aside"), filepath.Join(in, n)))
	}
	swap("etc/fstab", func() {
		must(t, os.WriteFile(filepath.Join(in, "etc/fstab"), []byte("evil"), 0o600))
		blocked(NoGood)
	})
	swap("usr/lib/modules", func() { blocked(NoModules) })
	swap("boot/initrd.img-6.12.9", func() { blocked(NoKernel) })
	space := b.Machine.Space
	b.Machine.Space = func(string) (uint64, uint64, error) { return 1 << 20, 1 << 30, nil }
	blocked(NoRoom)
	if _, err := b.Make(t.Context(), Request{Trigger: points.ByHand}); err != ErrSpace { //nolint:errorlint // as it is
		t.Errorf("a full disk: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(b.home, placeDir, "*"+partSuffix)); len(left) > 0 {
		t.Errorf("%q is left", left)
	}
	b.Machine.Space = space
	must(t, os.RemoveAll(filepath.Join(b.home, placeDir, p.ID)))
	blocked(NoTree)
}

func TestKeep(t *testing.T) {
	b := machine(t)
	setup(t, b)
	ids := []string{}
	for range 5 {
		p, err := b.Make(t.Context(), Request{Trigger: points.ByHand})
		must(t, err)
		ids = append(ids, p.ID)
		switch len(ids) {
		case 1:
			must(t, b.Store.Pin(p.ID, true))
		case 2: // everything worked after the update it was made for
			p.After = &points.After{Health: points.Health{OK: true}}
			must(t, b.Store.save(p))
		}
	}
	list, err := b.Store.List()
	must(t, err)
	got := []string{}
	for _, p := range list {
		got = append(got, p.ID)
	}
	if want := []string{ids[4], ids[3], ids[1], ids[0]}; !slices.Equal(got, want) {
		t.Errorf("%q, not %q", got, want)
	}
	for id, want := range map[string]error{ids[0]: points.ErrKept, ids[1]: points.ErrKept, ids[4]: nil, "x": ErrNoPoint} {
		if err := b.Delete(t.Context(), id); err != want { //nolint:errorlint // as it is
			t.Errorf("%s: %v", id, err)
		}
	}
	if b.Store.Due([]string{"libc6"}) || b.Store.Due([]string{"vim"}) {
		t.Error("a second one on the same day")
	}
	b.Store.Now = func() time.Time { return time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) }
	if !b.Store.Due([]string{"vim", "libc6:amd64"}) || b.Store.Due([]string{"vim"}) || !Deep(make([]string, 51)) || !Deep([]string{"linux-image-amd64"}) || Deep([]string{"linux-libc-dev"}) {
		t.Error("the wrong updates get a full point")
	}
}

func TestSnapper(t *testing.T) {
	dir := t.TempDir()
	info := func(n, more string) string {
		return `<?xml version="1.0"?><snapshot><num>` + n + `</num><date>2026-12-01 10:00:0` + n + `</date><description>apt &lt;b&gt;</description>` + more + `</snapshot>`
	}
	tree(t, dir, map[string]string{"1/info.xml": info("1", "<type>pre</type>"), "2/info.xml": info("2", "<type>post</type>"), "3/info.xml": info("3", "<type>single</type>"),
		"4/info.xml": info("4", "<type>single</type><cleanup>timeline</cleanup>"), "5/info.xml": "<snapshot", "6/info.xml": info("7", "<type>single</type>"), "x/info.xml": info("8", "")})
	s := Open(t.TempDir())
	s.Snap = dir
	list, err := s.List()
	must(t, err)
	if len(list) != 2 || list[0].Number != 3 || list[1].Number != 1 || list[1].Trigger != points.ByHook || list[1].Note != "apt <b>" || !idRe.MatchString(list[0].ID) {
		t.Errorf("%+v", list)
	}
}

func TestMounts(t *testing.T) {
	m := parseMounts(l1 + "junk\n40 25 8:2 /other /opt rw - ext4 /dev/sda2 ro\n")
	if len(m) != 7 || m[5].At != "/home/system/docker/overlay2/x/merged" || m[4].At != "/media/user/My Stick" || m[6].Sub != "/other" || !m[6].RO {
		t.Errorf("%+v", m)
	}
}

func FuzzMounts(f *testing.F) {
	f.Add(l1)
	f.Add(`1 2 3:4 / /\0401\04 rw - ext4 /dev/x`)
	f.Fuzz(func(t *testing.T, s string) {
		seen := map[string]bool{}
		for _, m := range parseMounts(s) {
			if seen[m.At] {
				t.Errorf("%q twice", m.At)
			}
			seen[m.At] = true
		}
	})
}

func FuzzSkip(f *testing.F) {
	f.Add("a/b/*\n/c\nd/", "a/b")
	f.Fuzz(func(t *testing.T, list, rel string) {
		s := NewSkip(strings.Split(list, "\n"))
		if s.of("") != skipNone {
			t.Error("the root itself is left out")
		}
		if fs.ValidPath(rel) && s.of(rel) != skipNone && !s.below(rel) {
			t.Errorf("%q could be deleted", rel)
		}
	})
}

// A disk with points on it is told as readable for whoever takes it, unless
// LUKS lies somewhere below it.
func TestEncryptedPlace(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]string{"sys/dev/block/8:17/size": "1", "sys/dev/block/254:0/dm/uuid": "CRYPT-LUKS2-x", "sys/dev/block/254:1/dm/uuid": "LVM-x", "sys/dev/block/254:1/slaves/dm-0/dm/uuid": "CRYPT-LUKS2-x"})
	m := &Machine{Root: root}
	for dev, want := range map[string]bool{"8:17": false, "254:0": true, "254:1": true, "9:9": false} {
		if got := m.encrypted([]Mount{{At: "/mnt/x", Dev: dev}}, "/mnt/x"); got != want {
			t.Errorf("%s: %v", dev, got)
		}
	}
	b := machine(t)
	r, err := b.Machine.survey(Settings{Place: homeID})
	if err != nil || !slices.ContainsFunc(r.Risks, func(k Risk) bool { return k.Kind == "plain_place" }) {
		t.Errorf("%+v %v", r, err)
	}
}
