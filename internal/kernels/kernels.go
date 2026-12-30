// Package kernels says which installed kernels are old enough to go (SECURITY
// S16c, S16k): never the running one, nor the two newest.
package kernels

import (
	"sort"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/discovery"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// kept is how many of the newest stay, besides the running one.
const kept = 2

// Kernel is an old kernel's package.
type Kernel struct {
	Package string // name:arch, as package/remove takes it
	Kernel  string
	Size    int64
}

var (
	imageRe = lazyre.New(`^linux-image-([0-9]+\.[0-9]+.*)$`)
	numRe   = lazyre.New(`[0-9]+|[^0-9]+`)
	kinds   = []string{"linux-image-", "linux-headers-", "linux-modules-", "linux-kbuild-"}
)

// Compare orders releases, numbers as numbers (6.12.9 < 6.12.10).
func Compare(a, b string) int {
	x, y := numRe.FindAllString(a, -1), numRe.FindAllString(b, -1)
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] == y[i] {
			continue
		}
		n, err1 := strconv.Atoi(x[i])
		m, err2 := strconv.Atoi(y[i])
		if err1 == nil && err2 == nil {
			if n < m {
				return -1
			}
			return 1
		}
		return strings.Compare(x[i], y[i])
	}
	return len(x) - len(y)
}

// Old lists the packages of kernels neither running nor among the
// newest. Without knowing what runs it offers nothing.
func Old(pkgs []discovery.Package, running string) []Kernel {
	out := []Kernel{}
	if running == "" {
		return out
	}
	var releases []string
	for _, p := range pkgs {
		if m := imageRe.FindStringSubmatch(p.Name); m != nil && p.State == "installed" && !strings.HasSuffix(m[1], "-dbg") && !strings.HasSuffix(m[1], "-unsigned") {
			releases = append(releases, m[1])
		}
	}
	sort.Slice(releases, func(i, j int) bool { return Compare(releases[i], releases[j]) > 0 })
	if len(releases) <= kept {
		return out
	}
	for _, rel := range releases[kept:] {
		if rel == running {
			continue
		}
		abi := rel // "6.12.1+deb13" of "6.12.1+deb13-amd64": headers-common, kbuild
		if i := strings.LastIndexByte(rel, '-'); i > 0 {
			abi = rel[:i]
		}
		for _, p := range pkgs {
			if p.State != "installed" {
				continue
			}
			for _, k := range kinds {
				rest, ok := strings.CutPrefix(p.Name, k)
				if ok && (rest == rel || rest == abi || strings.HasPrefix(rest, abi+"-")) && !sameABI(rest, running) {
					out = append(out, Kernel{Package: p.ID(), Kernel: rel, Size: p.InstalledKiB << 10})
				}
			}
		}
	}
	return out
}

// sameABI reports whether a package's name part belongs to the running
// kernel (another flavour of the same version shares its headers).
func sameABI(rest, running string) bool {
	if rest == running {
		return true
	}
	if i := strings.LastIndexByte(running, '-'); i > 0 {
		return rest == running[:i] || strings.HasPrefix(rest, running[:i]+"-")
	}
	return false
}

// Kept reports whether the package name is a kernel package that is
// never removed: the running kernel's, one of the two newest, or a kernel
// package this rule cannot place (meta packages such as linux-image-amd64
// included). Only what Old lists may go
// (SECURITY S16c, S16k). Without the running release, every kernel
// package is kept.
func Kept(pkgs []discovery.Package, running, name string) bool {
	kernel := false
	for _, k := range kinds {
		if strings.HasPrefix(name, k) {
			kernel = true
			break
		}
	}
	if !kernel {
		return false
	}
	for _, k := range Old(pkgs, running) {
		if n, _, _ := strings.Cut(k.Package, ":"); n == name {
			return false
		}
	}
	return true
}
