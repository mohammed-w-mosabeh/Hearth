package fullpoint

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Risk is something the user should know before the first point.
type Risk struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// Ready is the readiness check: what a full point would be here.
type Ready struct {
	Provider string     `json:"provider"` // "" when there can be none
	Why      string     `json:"why"`      // the reason for the provider, or against any
	Missing  string     `json:"missing"`  // a package to install first
	Places   []Place    `json:"places"`
	Place    string     `json:"place"` // the one that would be used
	Parts    []Part     `json:"parts"`
	Left     []string   `json:"left"` // what is on other disks and not in it
	Skip     []string   `json:"skip"`
	Docker   Containers `json:"docker"`
	First    int64      `json:"first"` // bytes, about
	Later    int64      `json:"later"`
	After    int64      `json:"after"` // free on the place then
	Fits     bool       `json:"fits"`
	Risks    []Risk     `json:"risks"`
	Rescue   bool       `json:"rescue"` // GRUB can start hearth-rescue
	Settings Settings   `json:"settings"`
	Time     int64      `json:"time"`
}

// Why there is a provider, or none.
const (
	WhyBtrfs     = "btrfs"       // snapshots of @rootfs or @
	WhyCopy      = "copy"        // any other Linux file system
	WhyBtrfsOdd  = "btrfs_other" // Btrfs in a layout snapper's snapshots cannot go back in
	WhyZFS       = "zfs"
	WhySdboot    = "systemd_boot"
	WhyNoGrub    = "no_grub"
	WhyNoPlace   = "no_place"
	WhyUnknownFS = "filesystem"
)

// sdboot reports systemd-boot. GRUB 2.12 leaves LoaderInfo as well, so what it
// says counts: four bytes of flags, then UTF-16.
func (m *Machine) sdboot() bool {
	l, _ := filepath.Glob(filepath.Join(m.Root, "sys/firmware/efi/efivars/LoaderInfo-*"))
	for _, n := range l {
		b, _ := os.ReadFile(n) // #nosec G304 -- found by a fixed pattern
		if strings.HasPrefix(strings.ReplaceAll(string(b[min(4, len(b)):]), "\x00", ""), "systemd-boot") {
			return true
		}
	}
	return !m.has("boot/grub/grub.cfg") && (m.has("boot/efi/loader/loader.conf") || m.has("efi/loader/loader.conf"))
}

// provider decides how, and says why.
func (m *Machine) provider(root Mount) (provider, why string) {
	switch {
	case root.FS == "zfs":
		return "", WhyZFS
	case m.sdboot():
		return "", WhySdboot
	case !m.has("boot/grub/grub.cfg"):
		return "", WhyNoGrub
	case root.FS == "btrfs" && slices.Contains([]string{"@rootfs", "@"}, rel(root.Sub)):
		return BySnapper, WhyBtrfs
	case root.FS == "btrfs":
		return ByCopy, WhyBtrfsOdd
	case slices.Contains(linuxFS, root.FS):
		return ByCopy, WhyCopy
	}
	return "", WhyUnknownFS
}

// survey is what both the check and the making of a point look at.
type survey struct {
	Ready
	mounts []Mount
}

func (m *Machine) survey(c Settings) (*survey, error) {
	mounts, err := m.Mounts()
	if err != nil {
		return nil, err
	}
	s := &survey{mounts: mounts, Ready: Ready{Left: []string{}, Risks: []Risk{}, Settings: c}}
	var root Mount
	s.Parts, root = m.parts(mounts, c.Binds)
	s.Places = m.places(mounts)
	s.Docker = m.containers(mounts)
	s.Provider, s.Why = m.provider(root)
	s.Rescue = m.InMenu()
	if s.Provider == BySnapper && !m.has("usr/bin/snapper") {
		s.Missing = "snapper"
	}
	if s.Provider == ByCopy {
		switch {
		case slices.ContainsFunc(s.Places, func(p Place) bool { return p.ID == c.Place }):
			s.Place = c.Place
		case len(s.Places) > 0:
			s.Place = s.Places[0].ID
		default:
			s.Provider, s.Why = "", WhyNoPlace
		}
	}
	for _, x := range mounts {
		p := rel(x.At)
		if x.At == "/" || skipped(p, Excluded()) || slices.ContainsFunc(s.Parts, func(q Part) bool { return q.Path == p }) || !strings.HasPrefix(x.Source, "/dev/") || x.FS == "squashfs" {
			continue
		}
		s.Left = append(s.Left, x.At)
	}
	s.Skip = Excluded(slices.Concat(s.Docker.Roots, s.Docker.Mounts, m.swapFiles())...)
	for _, p := range s.Docker.Risky {
		s.Risks = append(s.Risks, Risk{Kind: "container_system_folder", Path: p})
	}
	for i := range s.Parts {
		if p := &s.Parts[i]; s.Provider == BySnapper && !p.Bind && p.Path != "" && p.Path != "boot" {
			p.Include = false // a snapshot of the root holds nothing of another subvolume or disk
			s.Risks = append(s.Risks, Risk{Kind: "not_in_snapshot", Path: "/" + p.Path})
			continue
		}
		p := s.Parts[i]
		if s.Provider == BySnapper && p.Bind {
			s.Parts[i].Include, p.Include = false, false
		}
		switch {
		case p.Where.UUID == "":
			s.Risks = append(s.Risks, Risk{Kind: "unknown_disk", Path: "/" + p.Path})
		case p.Bind && !p.Include:
			s.Risks = append(s.Risks, Risk{Kind: "bind_left_out", Path: "/" + p.Path})
		case p.Bind:
			s.Risks = append(s.Risks, Risk{Kind: "bind_included", Path: "/" + p.Path})
		}
	}
	for _, p := range s.Places {
		if p.ID == s.Place && p.Root {
			s.Risks = append(s.Risks, Risk{Kind: "same_disk"})
		}
		if p.ID == s.Place && !p.Root {
			kind := "plain_place" // whoever takes the disk away can read it
			if m.encrypted(mounts, p.At) {
				kind = "encrypted_place"
			}
			s.Risks = append(s.Risks, Risk{Kind: kind})
		}
	}
	if s.Provider == BySnapper {
		s.Risks = append(s.Risks, Risk{Kind: "same_disk"})
	}
	return s, nil
}

// encrypted reports whether a disk is one that has to be unlocked by itself,
// which hearth-rescue cannot do when it runs instead of the system.
func (m *Machine) encrypted(mounts []Mount, at string) bool {
	for _, x := range mounts {
		if x.At == at {
			return m.crypt("sys/dev/block/"+x.Dev, 0)
		}
	}
	return false
}

// crypt looks through what a device is made of: LVM may lie on LUKS.
func (m *Machine) crypt(dev string, depth int) bool {
	if strings.HasPrefix(m.read(dev+"/dm/uuid"), "CRYPT-") {
		return true
	}
	below, _ := filepath.Glob(filepath.Join(m.Root, dev, "slaves", "*"))
	return depth < 5 && slices.ContainsFunc(below, func(p string) bool { return m.crypt(filepath.Join(dev, "slaves", filepath.Base(p)), depth+1) })
}

// Check is the readiness check. It reads the whole system once to say how
// large the first point would be.
func (m *Machine) Check(ctx context.Context, d *Desk, c Settings, earlier []Point) (*Ready, error) {
	s, err := m.survey(c)
	if err != nil {
		return nil, err
	}
	if s.Provider == "" {
		return &s.Ready, nil
	}
	for i := range s.Parts {
		p := &s.Parts[i]
		at, err := open(d, *p)
		if err != nil {
			s.Risks = append(s.Risks, Risk{Kind: "unreadable", Path: "/" + p.Path})
			p.Include = false
			continue
		}
		skip := NewSkip(within(s.Skip, p.Path, s.Parts))
		err = walk(ctx, at, func(rel string, x *meta) (bool, error) {
			what := skip.of(rel)
			if what == skipAll {
				return false, nil
			}
			if x.regular() {
				p.Files++
				p.Size += x.room / int64(max(x.links, 1)) // #nosec G115 -- a count of links
			}
			return what != skipInside, nil
		})
		if err != nil {
			return nil, err
		}
		if p.Include {
			s.First += p.Size
		}
	}
	s.Later = s.First / 10 // changed files are copied, the rest is shared
	n, sum := int64(0), int64(0)
	for _, e := range earlier {
		if e.Provider == ByCopy && e.Written < e.Bytes {
			n, sum = n+1, sum+e.Written
		}
	}
	if n > 0 {
		s.Later = sum / n
	}
	if s.Provider == BySnapper {
		s.First, s.Later = 0, 0 // it grows as files change
		s.Fits = true
		for _, p := range s.Places {
			if p.Root {
				s.After = int64(p.Free)                                // #nosec G115 -- bytes of a disk
				s.Fits = p.Free > max(leastFree, p.Total/100*keepFree) // room to grow
			}
		}
		return &s.Ready, nil
	}
	for _, p := range s.Places {
		if p.ID == s.Place {
			s.After = int64(p.Free) - s.First                               // #nosec G115 -- bytes of a disk
			s.Fits = s.After >= int64(max(leastFree, p.Total/100*keepFree)) // #nosec G115 -- as above
		}
	}
	return &s.Ready, nil
}

// open returns the folder a part is in.
func open(d *Desk, p Part) (string, error) {
	if p.Path == "" {
		return d.Root()
	}
	return d.Find(p.Where)
}
