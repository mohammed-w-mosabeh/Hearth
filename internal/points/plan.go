package points

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/debver"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
	"github.com/mohammed-w-mosabeh/hearth/internal/updwhy"
)

// Why a package stays as it is.
const (
	StayCore    = "core"      // going back would break programs
	StayKernel  = "kernel"    // boot the one before instead
	StayBoot    = "boot"      // the boot loader
	StayData    = "data"      // its data may have a newer format; the user may choose it
	StayMissing = "not_saved" // its old version was not saved
	StayAltered = "altered"   // the saved file is not what was saved
	StayNeeded  = "needed"    // something installed since needs it
)

// Item is one package in a plan.
type Item struct {
	Name string `json:"name"`
	Arch string `json:"arch"`
	Now  string `json:"now,omitempty"` // empty: not installed
	Then string `json:"then,omitempty"`
	Why  string `json:"why,omitempty"`
	File *File  `json:"file,omitempty"`
	auto bool
	hold bool
}

// ID is name:arch.
func (i Item) ID() string { return i.Name + ":" + i.Arch }

// Plan is what a rollback to a light point would do.
type Plan struct {
	Point   string   `json:"point"`
	Back    []Item   `json:"back"`
	Remove  []Item   `json:"remove"`
	Stay    []Item   `json:"stay"`
	Include []string `json:"include"`
	// Blocked says, in apt's words, why it cannot be done as a whole.
	Blocked []string `json:"blocked"`
	Hash    string   `json:"hash"`
}

var (
	coreSource = lazyre.New(`^(?:glibc|dpkg|apt|systemd|base-files|util-linux|pam|openssl|libxcrypt)$`)
	bootSource = lazyre.New(`^(?:grub2|grub-efi-.*|shim|shim-.*|refind|systemd-boot.*|efibootmgr|os-prober|initramfs-tools|dracut)$`)
	kernelName = lazyre.New(`^linux-(?:image|headers|modules|kbuild|base|libc-dev|support)`)
	// dataSource are programs that may bring their data into a new format when
	// they start, after which the old program cannot read it.
	dataSource = lazyre.New(`^(?:postgresql(?:-.*)?|mariadb(?:-.*)?|mysql(?:-.*)?|percona.*|mongo.*|redis|valkey|influxdb.*|elasticsearch|opensearch|couchdb|cassandra|neo4j|clickhouse.*|rabbitmq-server|openldap|docker.*|containerd.*|podman|libvirt|gitea|forgejo|grafana.*|prometheus|nextcloud.*|jellyfin.*|plexmediaserver|home-assistant.*|firefox.*|thunderbird.*|chromium.*|google-chrome.*|brave-browser|evolution-data-server|akonadi|digikam|hearth)$`)
)

// stays tells why a package never goes back by itself, "" when it may.
func stays(p Package) string {
	src := p.Source
	switch {
	case kernelName.MatchString(p.Name) || strings.HasPrefix(src, "linux-signed"):
		return StayKernel
	case bootSource.MatchString(src) || bootSource.MatchString(p.Name):
		return StayBoot
	case coreSource.MatchString(src):
		return StayCore
	case dataSource.MatchString(src) || dataSource.MatchString(p.Name):
		return StayData
	}
	return ""
}

// Planner works a rollback out and carries it out.
type Planner struct {
	Store *Store
	Root  string
	Run   Runner
	Stage string // default safeexec.PointsStage
	// Before makes a light point of the state of now.
	Before func(ctx context.Context, spare string, packages []string) error
}

func (p *Planner) stage() string {
	if p.Stage != "" {
		return p.Stage
	}
	return safeexec.PointsStage
}

// Plan says what going back to a point would do. Include names packages the
// user wants back although their data may have changed.
func (p *Planner) Plan(ctx context.Context, id string, include []string) (*Plan, error) {
	pt, err := p.Store.Point(id)
	if err != nil {
		return nil, err
	}
	old, err := p.Store.Packages(id)
	if err != nil {
		return nil, err
	}
	now, _, err := installed(p.Root)
	if err != nil {
		return nil, err
	}
	was, is := map[string]Package{}, map[string]Package{}
	for _, q := range old {
		was[q.ID()] = q
	}
	for _, q := range now {
		is[q.ID()] = q
	}
	changes := pt.Changes
	if pt.After == nil { // nobody looked at what the update did
		changes = settle(changes, old, now)
	}
	files := p.files()
	out := &Plan{Point: id, Back: []Item{}, Remove: []Item{}, Stay: []Item{}, Include: slices.Clone(include), Blocked: []string{}}
	slices.Sort(out.Include)
	out.Include = slices.Compact(out.Include)
	for _, c := range changes {
		cur, there := is[c.ID()]
		it := Item{Name: c.Name, Arch: c.Arch, Now: cur.Version, Then: c.Old}
		if c.Old == "" {
			if !there {
				continue
			}
			if it.Why = stays(cur); it.Why != "" && it.Why != StayData {
				out.Stay = append(out.Stay, it)
			} else {
				it.Why = ""
				out.Remove = append(out.Remove, it)
			}
			continue
		}
		if cur.Version == c.Old {
			continue
		}
		then := was[c.ID()]
		it.auto, it.hold = then.Auto, then.Hold
		if it.File = c.File; it.File == nil {
			it.File = files[c.ID()+"="+c.Old]
		}
		it.Why = stays(then)
		if it.Why == StayData && slices.Contains(include, it.ID()) || !there && it.Why != StayKernel {
			it.Why = "" // chosen, or removed: installing it again lowers nothing
		}
		if it.Why == "" {
			if it.File == nil {
				it.Why = StayMissing
			} else if p.Store.verify(it.File) != nil {
				it.Why = StayAltered
			}
		}
		if it.Why != "" {
			it.File = nil
			out.Stay = append(out.Stay, it)
			continue
		}
		out.Back = append(out.Back, it)
	}
	if err := p.simulate(ctx, out); err != nil {
		return nil, err
	}
	out.Hash = out.hash()
	return out, nil
}

// files maps "name:arch=version" to the package files of every point.
func (p *Planner) files() map[string]*File {
	out := map[string]*File{}
	list, _ := p.Store.List()
	for _, pt := range list {
		for _, c := range pt.Changes {
			if c.File != nil {
				out[c.ID()+"="+c.Old] = c.File
			}
		}
	}
	return out
}

func (pl *Plan) hash() string {
	c := *pl
	c.Hash = ""
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// put stages the package files and returns apt's arguments for the plan.
func (p *Planner) put(pl *Plan) (files, remove []string, err error) {
	if err := os.RemoveAll(p.stage()); err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(p.stage(), 0o700); err != nil {
		return nil, nil, err
	}
	for _, i := range pl.Back {
		name := filepath.Join(p.stage(), debName(Package{Name: i.Name, Arch: i.Arch, Version: i.Then}))
		if err := os.Link(p.Store.deb(i.File.SHA), name); err != nil {
			return nil, nil, err
		}
		files = append(files, name)
	}
	for _, i := range pl.Remove {
		remove = append(remove, i.ID())
	}
	return files, remove, nil
}

// simulate asks apt whether it would do exactly this and nothing else.
func (p *Planner) simulate(ctx context.Context, pl *Plan) error {
	if len(pl.Back)+len(pl.Remove) == 0 {
		return nil
	}
	defer func() { _ = os.RemoveAll(p.stage()) }()
	try := func() (extra []string, ok bool, err error) {
		files, remove, err := p.put(pl)
		if err != nil || len(files)+len(remove) == 0 {
			return nil, true, err
		}
		res, err := p.Run(ctx, "points-simulate", safeexec.PointsRollback(true, files, remove)...)
		if err != nil {
			if ctx.Err() != nil || res.ExitCode == 0 {
				return nil, false, err
			}
			return updwhy.Chain(string(res.Stdout), string(res.Stderr)), false, nil
		}
		sim, err := updwhy.ParseSim(string(res.Stdout))
		if err != nil {
			return nil, false, err
		}
		for _, s := range sim.Inst {
			if !slices.ContainsFunc(pl.Back, func(i Item) bool { return same(s.Name, i) && i.Then == s.New }) {
				extra = append(extra, "+ "+s.Name+" "+s.New)
			}
		}
		for _, s := range sim.Remv {
			if !slices.ContainsFunc(pl.Remove, func(i Item) bool { return same(s.Name, i) }) {
				extra = append(extra, "- "+s.Name+" "+s.Old)
			}
		}
		return extra, len(extra) == 0, nil
	}
	extra, ok, err := try()
	if err != nil {
		return err
	}
	if !ok && len(pl.Remove) > 0 {
		// Perhaps something installed since needs what the update added.
		remove, stay := pl.Remove, pl.Stay
		for _, i := range remove {
			i.Why = StayNeeded
			pl.Stay = append(slices.Clip(pl.Stay), i)
		}
		pl.Remove = []Item{}
		if _, ok, err = try(); err != nil {
			return err
		}
		if !ok {
			pl.Remove, pl.Stay = remove, stay
		}
	}
	if !ok {
		if len(extra) == 0 {
			extra = []string{"apt refuses it"}
		}
		pl.Blocked = extra[:min(len(extra), 40)]
	}
	return nil
}

func same(name string, i Item) bool { return name == i.Name || name == i.ID() }

// Outcome is what a rollback did.
type Outcome struct {
	Done  bool     `json:"done"`
	Error string   `json:"error,omitempty"` // changed, busy, blocked, failed
	Left  []string `json:"left"`            // packages that are not at the version of the point
	Lines []string `json:"lines"`           // the end of what apt said, when it failed
}

// Rollback carries a plan out, if it is still the one that was shown.
func (p *Planner) Rollback(ctx context.Context, r RollbackRequest) (*Outcome, error) {
	out := &Outcome{Left: []string{}, Lines: []string{}}
	pl, err := p.Plan(ctx, r.Point, r.Include)
	if err != nil {
		return nil, err
	}
	switch {
	case pl.Hash != r.Hash:
		out.Error = "changed"
		return out, nil
	case len(pl.Blocked) > 0 || len(pl.Back)+len(pl.Remove) == 0:
		out.Error, out.Lines = "blocked", pl.Blocked
		return out, nil
	}
	names := []string{}
	for _, i := range slices.Concat(pl.Back, pl.Remove) {
		if i.Now != "" {
			names = append(names, i.ID())
		}
	}
	if err := p.Before(ctx, r.Point, names); err != nil {
		return nil, err
	}
	done, err := p.Store.Lock()
	if err != nil {
		return nil, err
	}
	defer done()
	files, remove, err := p.put(pl)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(p.stage()) }()
	for _, i := range pl.Back { // read once more, right before it is installed
		if err := p.Store.verify(i.File); err != nil {
			return nil, err
		}
	}
	res, runErr := p.Run(ctx, "points-rollback", safeexec.PointsRollback(false, files, remove)...)
	if runErr != nil {
		l := lines(string(res.Stdout)+"\n"+string(res.Stderr), 2000)
		out.Lines = l[max(0, len(l)-30):]
	}
	now, _, err := installed(p.Root)
	if err != nil {
		return nil, err
	}
	is := map[string]string{}
	for _, q := range now {
		is[q.ID()] = q.Version
	}
	auto := []string{}
	for _, i := range slices.Concat(pl.Back, pl.Remove) {
		if v := is[i.ID()]; v != i.Then && (v == "" || i.Then == "" || debver.Compare(v, i.Then) != 0) {
			out.Left = append(out.Left, i.ID())
		} else if i.Then != "" && i.auto {
			auto = append(auto, i.ID())
		}
	}
	if len(auto) > 0 {
		_, _ = p.Run(ctx, "points-auto", append([]string{"auto"}, auto...)...)
	}
	for _, i := range pl.Back {
		if i.hold {
			_, _ = p.Run(ctx, "apt-mark-hold", "hold", i.ID())
		}
	}
	if out.Done = runErr == nil && len(out.Left) == 0; !out.Done {
		out.Error = "failed"
	}
	return out, nil
}

// RollbackRequest is what the broker leaves for the units.
type RollbackRequest struct {
	Point   string   `json:"point"`
	Include []string `json:"include"`
	Hash    string   `json:"hash,omitempty"`
}

func (r RollbackRequest) validate() error {
	if !idRe.MatchString(r.Point) || len(r.Include) > 1000 || r.Hash != "" && !shaRe.MatchString(r.Hash) {
		return errors.New("bad request")
	}
	for _, n := range r.Include {
		if err := safeexec.DebPackageArch(n); err != nil {
			return err
		}
	}
	return nil
}

const (
	rollbackFile = "rollback.json"
	planFile     = "plan.json"
	outcomeFile  = "outcome.json"
)

type planAnswer struct {
	Plan  *Plan  `json:"plan,omitempty"`
	Error string `json:"error,omitempty"`
}

// RunPlan is hearth-point-plan.service.
func (p *Planner) RunPlan(ctx context.Context) error {
	var r RollbackRequest
	if err := p.Store.get(rollbackFile, &r); err != nil {
		return err
	}
	done, err := p.Store.Lock()
	if err != nil {
		return errors.Join(err, p.Store.put(planFile, planAnswer{Error: "busy"}))
	}
	defer done()
	pl, err := p.Plan(ctx, r.Point, r.Include)
	if err != nil {
		return errors.Join(err, p.Store.put(planFile, planAnswer{Error: "failed"}))
	}
	return p.Store.put(planFile, planAnswer{Plan: pl})
}

// RunRollback is hearth-point-rollback.service.
func (p *Planner) RunRollback(ctx context.Context) error {
	var r RollbackRequest
	if err := p.Store.get(rollbackFile, &r); err != nil {
		return err
	}
	out, err := p.Rollback(ctx, r)
	if err != nil {
		out = &Outcome{Error: "failed", Left: []string{}, Lines: []string{}}
		switch {
		case errors.Is(err, ErrBusy):
			out.Error = "busy"
		case errors.Is(err, ErrAltered):
			out.Error = "changed"
		}
	}
	return errors.Join(err, p.Store.put(outcomeFile, out))
}
