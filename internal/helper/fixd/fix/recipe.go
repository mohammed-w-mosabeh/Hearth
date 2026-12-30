// Package fix is Tabib's fix engine (docs/specs/hissa-tabib.md 5.7, Phase
// 7): recipes made of typed steps, a preview of every change, a restore
// point written before the first change, and an undo for each step.
//
// A recipe is data. Its steps come from a closed list, every field has a
// shape (steps.go), and nothing in it is ever run or used as a path.
package fix

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Recipe is one recipe file: strict JSON (which YAML 1.2 contains).
type Recipe struct {
	ID      string  `json:"id"`
	Version int     `json:"version"`
	Title   string  `json:"title"`
	Match   Match   `json:"match"`
	Symptom Symptom `json:"symptom"`
	Risk    string  `json:"risk"`
	Takes   string  `json:"takes"`
	Steps   []Step  `json:"steps"`
	// Verify is the probe that must no longer find the symptom.
	Verify  string   `json:"verify_probe"`
	Sources []string `json:"sources"`

	local bool
	hash  string
}

// Symptom names what a probe finds where the recipe helps.
type Symptom struct {
	Probe   string `json:"probe"`
	Finding string `json:"finding"`
	Package string `json:"package,omitempty"`
}

// Match says which machines a recipe is for. An empty field matches all.
type Match struct {
	// DMI patterns by field: sys_vendor, product_name, product_version,
	// board_name. "*" and "?" work as in a file name.
	DMI map[string]string `json:"dmi,omitempty"`
	// Kernel is a range: ">=6.1 <6.8".
	Kernel string `json:"kernel,omitempty"`
	// Distro is one release id with a range: "debian>=12".
	Distro string `json:"distro,omitempty"`
}

// Host is what recipes are matched against.
type Host struct {
	DMI       map[string]string
	Kernel    string
	Distro    string // ID of os-release
	DistroVer string // VERSION_ID
}

var (
	idRE      = lazyre.New(`^[a-z0-9][a-z0-9-]{2,63}$`)
	findingRE = lazyre.New(`^[a-z][a-z0-9_]{0,63}$`)
	rangeRE   = lazyre.New(`^(>=|<=|<|>|=)([0-9]+(?:\.[0-9]+){0,3})$`)
	distroRE  = lazyre.New(`^([a-z][a-z0-9.-]{0,30})((?:>=|<=|<|>|=)[0-9]+(?:\.[0-9]+)?)?$`)
	dmiFields = []string{"sys_vendor", "product_name", "product_version", "board_name"}
)

// MaxRecipe bounds one recipe file.
const MaxRecipe = 16 << 10

// Parse reads and checks one recipe.
func Parse(b []byte) (Recipe, error) {
	var r Recipe
	if len(b) > MaxRecipe {
		return r, errors.New("the file is too long")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return r, fmt.Errorf("not a recipe: %w", err)
	}
	if d.More() {
		return r, errors.New("more than one recipe in the file")
	}
	sum := sha256.Sum256(b)
	r.hash = hex.EncodeToString(sum[:])
	return r, r.check()
}

func plain(s string, limit int) bool {
	return s != "" && len(s) <= limit && !strings.ContainsFunc(s, func(c rune) bool { return c < 0x20 || c == 0x7f || c == '\uFFFD' })
}

func (r *Recipe) check() error {
	probes := append(proto.HelperProbes(), proto.HearthProbes...)
	switch {
	case !idRE.MatchString(r.ID):
		return errors.New("bad id")
	case r.Version < 1 || r.Version > 1<<20:
		return errors.New("bad version")
	case !plain(r.Title, 200):
		return errors.New("bad title")
	case !slices.Contains([]string{proto.RiskUser, proto.RiskSystem, proto.RiskBoot}, r.Risk):
		return errors.New("risk must be user, system or boot")
	case !slices.Contains([]string{proto.TakesNow, proto.TakesLogin, proto.TakesReboot}, r.Takes):
		return errors.New("takes must be now, login or reboot")
	case !slices.Contains(probes, r.Symptom.Probe) || !findingRE.MatchString(r.Symptom.Finding):
		return errors.New("bad symptom")
	case r.Symptom.Package != "" && !packageRE.MatchString(r.Symptom.Package):
		return errors.New("bad symptom package")
	case !slices.Contains(probes, r.Verify):
		return errors.New("bad verify_probe")
	case len(r.Steps) == 0 || len(r.Steps) > 20:
		return errors.New("a recipe has 1 to 20 steps")
	case len(r.Sources) == 0 || len(r.Sources) > 20 || slices.ContainsFunc(r.Sources, func(s string) bool { return !plain(s, 300) }):
		return errors.New("a recipe names its sources")
	}
	for k, v := range r.Match.DMI {
		if _, err := path.Match(v, ""); !slices.Contains(dmiFields, k) || !plain(v, 200) || err != nil {
			return errors.New("bad match.dmi")
		}
	}
	for _, f := range strings.Fields(r.Match.Kernel) {
		if !rangeRE.MatchString(f) {
			return errors.New("bad match.kernel")
		}
	}
	if r.Match.Distro != "" && !distroRE.MatchString(r.Match.Distro) {
		return errors.New("bad match.distro")
	}
	boot := false
	for i, s := range r.Steps {
		if err := s.check(); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		boot = boot || s.KernelParam != nil
	}
	// A boot-level step goes through a trial boot and nothing else does.
	if boot != (r.Risk == proto.RiskBoot) || boot && (len(r.Steps) != 1 || r.Takes != proto.TakesReboot) {
		return errors.New("a kernel_param step stands alone, with risk boot, and takes reboot")
	}
	return nil
}

// version numbers of "6.12.48+deb13-amd64" or "13".
func numbers(s string) []int {
	var out []int
	for f := range strings.SplitSeq(s, ".") {
		end := strings.IndexFunc(f, func(c rune) bool { return c < '0' || c > '9' })
		cut := end >= 0
		if cut {
			f = f[:end]
		}
		n, err := strconv.Atoi(f)
		if err != nil {
			break
		}
		out = append(out, n)
		if cut {
			break
		}
	}
	return out
}

func compare(a, b []int) int {
	for i := range max(len(a), len(b)) {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x - y
		}
	}
	return 0
}

// inRange tests a version against ">=6.1 <6.8". "=6.12" covers 6.12.5.
func inRange(v, ranges string) bool {
	have := numbers(v)
	if len(have) == 0 {
		return strings.TrimSpace(ranges) == ""
	}
	for _, f := range strings.Fields(ranges) {
		m := rangeRE.FindStringSubmatch(f)
		if m == nil {
			return false
		}
		want := numbers(m[2])
		c := compare(have, want)
		ok := map[string]bool{">=": c >= 0, "<=": c <= 0, ">": c > 0, "<": c < 0, "=": compare(have[:min(len(have), len(want))], want) == 0}[m[1]]
		if !ok {
			return false
		}
	}
	return true
}

// Fits reports whether the recipe is for this machine.
func (r *Recipe) Fits(h Host) bool {
	for k, v := range r.Match.DMI {
		if ok, _ := path.Match(v, h.DMI[k]); !ok {
			return false
		}
	}
	if r.Match.Kernel != "" && !inRange(h.Kernel, r.Match.Kernel) {
		return false
	}
	if m := distroRE.FindStringSubmatch(r.Match.Distro); m != nil {
		return m[1] == h.Distro && (m[2] == "" || inRange(h.DistroVer, m[2]))
	}
	return true
}

func (r *Recipe) public() proto.Recipe {
	out := proto.Recipe{ID: r.ID, Version: r.Version, Title: r.Title, Risk: r.Risk, Takes: r.Takes, Verify: r.Verify,
		Symptom: proto.Symptom(r.Symptom), Steps: []string{}, Sources: r.Sources, Local: r.local, SHA256: r.hash}
	for _, s := range r.Steps {
		out.Steps = append(out.Steps, s.kind())
	}
	return out
}

// load reads every *.json of the shipped recipes and of the local folder.
// A bad shipped recipe is an error (a test covers it); a bad local one is
// reported and left out. A local recipe replaces a shipped one of its id.
func load(shipped, local fs.FS) ([]Recipe, []string, error) {
	byID := map[string]Recipe{}
	bad := []string{}
	names, err := fs.Glob(shipped, "*.json")
	if err != nil {
		return nil, nil, err
	}
	for _, n := range names {
		b, err := fs.ReadFile(shipped, n)
		if err != nil {
			return nil, nil, err
		}
		r, err := Parse(b)
		if err != nil {
			return nil, nil, fmt.Errorf("fix: recipe %s: %w", n, err)
		}
		if r.ID+".json" != n {
			return nil, nil, fmt.Errorf("fix: recipe %s has the id %s", n, r.ID)
		}
		byID[r.ID] = r
	}
	if local != nil {
		names, _ := fs.Glob(local, "*.json")
		for _, n := range names[:min(len(names), 50)] {
			r, err := parseLocal(local, n)
			if err != nil {
				if len(bad) < 20 {
					bad = append(bad, clip(n+": "+err.Error(), 300))
				}
				continue
			}
			byID[r.ID] = r
		}
	}
	out := make([]Recipe, 0, len(byID))
	for _, r := range byID {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Recipe) int { return strings.Compare(a.ID, b.ID) })
	return out, bad, nil
}

func parseLocal(dir fs.FS, name string) (Recipe, error) {
	fi, err := fs.Stat(dir, name)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxRecipe {
		return Recipe{}, errors.New("not a readable file of a recipe's size")
	}
	if fi.Mode().Perm()&0o022 != 0 || !ownedByUs(fi) {
		return Recipe{}, errors.New("only root may be able to write a recipe")
	}
	b, err := fs.ReadFile(dir, name)
	if err != nil {
		return Recipe{}, errors.New("not readable")
	}
	r, err := Parse(b)
	r.local = true
	return r, err
}

func clip(s string, limit int) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "?")
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "")
	}
	return s
}
