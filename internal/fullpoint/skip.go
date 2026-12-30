package fullpoint

import (
	"path"
	"slices"
	"strings"
)

// skipping is what is left out of a point, and untouched by a restore.
type skipping int

const (
	skipNone   skipping = iota
	skipInside          // the folder is there, but not what is in it
	skipAll
)

// Skip holds paths without a leading slash. A path that ends in "/*" means
// what is in the folder.
type Skip struct {
	paths map[string]skipping
	up    map[string]bool // folders above one of them
}

// NewSkip makes the list.
func NewSkip(list []string) Skip {
	s := Skip{paths: map[string]skipping{}, up: map[string]bool{}}
	for _, l := range list {
		l = strings.Trim(l, "/")
		how := skipAll
		if d, ok := strings.CutSuffix(l, "/*"); ok {
			l, how = d, skipInside
		}
		if l == "" || l == "." {
			continue
		}
		s.paths[l] = max(s.paths[l], how)
		for d := path.Dir(l); d != "." && d != "/"; d = path.Dir(d) {
			s.up[d] = true
		}
	}
	return s
}

func (s Skip) of(rel string) skipping {
	if strings.HasPrefix(path.Base(rel), tempPrefix) {
		return skipNone
	}
	return s.paths[rel]
}

// below reports whether something under the folder is left alone.
func (s Skip) below(rel string) bool { return rel == "" || s.up[rel] || s.paths[rel] != skipNone }

// data are folders with what belongs to the user, to a container or to a
// database: never in a point, never touched by a restore. Hearth's own folder
// is one of them, because it holds the points.
var data = []string{
	"home/*", "root/*", "srv/*", "media/*", "mnt/*", "var/www/*", "var/mail/*", "var/spool/mail/*",
	"var/lib/docker", "var/lib/containerd", "var/lib/containers", "var/lib/lxc", "var/lib/lxd", "var/lib/incus", "var/lib/machines", "var/lib/portables", "var/lib/libvirt/images", "var/lib/rancher", "var/lib/kubelet",
	"var/lib/postgresql", "var/lib/mysql", "var/lib/mysql-files", "var/lib/mysql-keyring", "var/lib/mongodb", "var/lib/redis", "var/lib/valkey", "var/lib/influxdb", "var/lib/couchdb", "var/lib/clickhouse", "var/lib/ldap", "var/lib/neo4j",
	"var/lib/hearth", "var/lib/flatpak", "var/lib/snapd", "var/snap", "snap/*",
}

// passing are folders with nothing to keep.
var passing = []string{
	"proc/*", "sys/*", "dev/*", "run/*", "tmp/*", "var/tmp/*", "var/run/*", "var/lock/*", "lost+found", "boot/lost+found", "cdrom/*",
	"var/cache/apt/archives/*", "var/cache/apt/pkgcache.bin", "var/cache/apt/srcpkgcache.bin", "var/lib/apt/lists/*", "var/cache/man/*", "var/crash/*",
	"var/log/*", "var/lib/systemd/coredump/*", "var/lib/systemd/random-seed", "var/lib/systemd/timers/*", "var/lib/dhcp/*",
	".snapshots", "timeshift", "timeshift-btrfs", "hearth-points", "hearth-replaced",
	// dpkg's locks are held while a point goes back.
	"var/lib/dpkg/lock", "var/lib/dpkg/lock-frontend",
	// GRUB's own part belongs to what it wrote before the first partition or
	// to the EFI partition, and those are not in a point.
	"boot/grub/i386-pc", "boot/grub/x86_64-efi", "boot/grub/i386-efi", "boot/grub/arm64-efi", "boot/grub/grubenv", "boot/efi/*", "efi/*",
}

// Excluded is what every point leaves out: containers', databases' and the
// user's own data, and more folders found on this machine.
func Excluded(more ...string) []string {
	return slices.Concat(data, passing, more)
}
