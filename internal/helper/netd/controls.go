package netd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Controls is what the user decided and netd must know without Hearth: the
// profile of each network and whether Hissa is paused. It is kept in
// /var/lib/hearth/netd/control.json (root 0600), so a restart or a reboot
// on a metered network enforces the same rules before hearthd runs.
type Controls struct {
	Path string

	mu sync.Mutex
	s  controlState
}

type controlState struct {
	Paused   bool                     `json:"paused"`
	Profiles map[string]proto.Profile `json:"profiles"`
	Plans    map[string]proto.Plan    `json:"plans"`
}

// noPlan is a network's plan until the user sets one.
var noPlan = proto.Plan{StartDay: 1}

func checkPlan(p proto.Plan) error {
	if p.StartDay < 1 || p.StartDay > 31 || p.CapMB < 0 || p.CapMB > proto.MaxCapMB {
		return errors.New("bad data plan")
	}
	return nil
}

func checkRule(r proto.Rule) error {
	switch r.Action {
	case proto.ActionAllow, proto.ActionBlock:
		if r.RateKB != 0 {
			return errors.New("only a throttle has a rate")
		}
	case proto.ActionThrottle:
		if r.RateKB < proto.MinRateKB || r.RateKB > proto.MaxRateKB {
			return fmt.Errorf("a throttle's rate must be %d to %d kB/s", proto.MinRateKB, proto.MaxRateKB)
		}
	default:
		return errors.New("a rule's action must be allow, block or throttle")
	}
	for _, mb := range []int64{r.SessionMB, r.DayMB, r.CycleMB} {
		if mb < 0 || mb > proto.MaxCapMB {
			return errors.New("bad cap")
		}
	}
	return nil
}

// noProfile allows everything: Hissa only counts.
var noProfile = proto.Profile{DefaultAction: proto.ActionAllow, FailMode: proto.FailOpen}

// CheckProfile refuses a profile netd could not apply as written.
func CheckProfile(p proto.Profile) error {
	switch {
	case len(p.Name) > 64:
		return errors.New("profile name too long")
	case p.DefaultAction != proto.ActionAllow && p.DefaultAction != proto.ActionBlock:
		return errors.New("default_action must be allow or block")
	case p.FailMode != proto.FailOpen && p.FailMode != proto.FailClosed:
		return errors.New("fail_mode must be open or closed")
	case len(p.Rules) > proto.MaxRules:
		return fmt.Errorf("more than %d rules", proto.MaxRules)
	}
	seen := map[string]bool{}
	for _, r := range p.Rules {
		switch {
		case !keyRE.MatchString(r.Key):
			return errors.New("bad app key")
		case seen[r.Key]:
			return errors.New("two rules for one app")
		}
		if err := checkRule(r); err != nil {
			return err
		}
		seen[r.Key] = true
	}
	return nil
}

// Load reads the file. A missing file is no profiles; a damaged one is set
// aside, and nothing is blocked.
func (c *Controls) Load() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.s = controlState{Profiles: map[string]proto.Profile{}, Plans: map[string]proto.Plan{}}
	b, err := os.ReadFile(c.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var s controlState
	if err := json.Unmarshal(b, &s); err != nil {
		_ = os.Rename(c.Path, c.Path+".bad")
		return fmt.Errorf("control file unreadable, set aside: %w", err)
	}
	c.s.Paused = s.Paused
	for k, p := range s.Profiles {
		if uuidRE.MatchString(k) && p.Name != "" && CheckProfile(p) == nil {
			c.s.Profiles[k] = p
		}
	}
	for k, p := range s.Plans {
		if uuidRE.MatchString(k) && checkPlan(p) == nil {
			c.s.Plans[k] = p
		}
	}
	return nil
}

// saveLocked stores next, and only then makes it current.
func (c *Controls) saveLocked(next controlState) error {
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(c.Path, append(b, '\n')); err != nil {
		return err
	}
	c.s = next
	return nil
}

func (c *Controls) copyLocked() controlState {
	n := controlState{Paused: c.s.Paused, Profiles: make(map[string]proto.Profile, len(c.s.Profiles)+1),
		Plans: make(map[string]proto.Plan, len(c.s.Plans)+1)}
	for k, p := range c.s.Plans {
		n.Plans[k] = p
	}
	for k, p := range c.s.Profiles {
		n.Profiles[k] = p
	}
	return n
}

// Profile returns a network's profile; ok is false when it has none.
func (c *Controls) Profile(uuid string) (p proto.Profile, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.s.Profiles[uuid]; ok {
		return p, true
	}
	return noProfile, false
}

// Plan returns a network's data plan.
func (c *Controls) Plan(uuid string) proto.Plan {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.s.Plans[uuid]; ok {
		return p
	}
	return noPlan
}

// SetProfile stores a network's profile, one without a name removing it,
// and its data plan.
func (c *Controls) SetProfile(uuid string, p proto.Profile, plan proto.Plan) error {
	if !uuidRE.MatchString(uuid) {
		return proto.Errorf(proto.CodeBadArgs, "bad network")
	}
	if err := CheckProfile(p); err != nil {
		return proto.Errorf(proto.CodeBadArgs, "%s", err.Error())
	}
	if err := checkPlan(plan); err != nil {
		return proto.Errorf(proto.CodeBadArgs, "%s", err.Error())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	next := c.copyLocked()
	if plan == noPlan {
		delete(next.Plans, uuid)
	} else {
		if _, had := next.Plans[uuid]; !had && len(next.Plans) >= MaxNetworks {
			return proto.Errorf(proto.CodeBadArgs, "more than %d networks with a plan", MaxNetworks)
		}
		next.Plans[uuid] = plan
	}
	if p.Name == "" {
		delete(next.Profiles, uuid)
	} else {
		if _, had := next.Profiles[uuid]; !had && len(next.Profiles) >= MaxNetworks {
			return proto.Errorf(proto.CodeBadArgs, "more than %d networks with a profile", MaxNetworks)
		}
		p.Rules = slices.Clone(p.Rules)
		next.Profiles[uuid] = p
	}
	return c.saveLocked(next)
}

// SetRule changes one app's action in a network's profile, keeping its
// caps.
func (c *Controls) SetRule(uuid, key, action string) error {
	if !keyRE.MatchString(key) {
		return proto.Errorf(proto.CodeBadArgs, "bad app key")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.s.Profiles[uuid]
	if !ok {
		return proto.Errorf(proto.CodeBadArgs, "the network has no profile")
	}
	rule := proto.Rule{Key: key}
	p.Rules = slices.DeleteFunc(slices.Clone(p.Rules), func(r proto.Rule) bool {
		if r.Key == key {
			rule = r
		}
		return r.Key == key
	})
	if action != proto.ActionDefault {
		rule.Action, rule.RateKB = action, 0
		p.Rules = append(p.Rules, rule)
	}
	if err := CheckProfile(p); err != nil {
		return proto.Errorf(proto.CodeBadArgs, "%s", err.Error())
	}
	next := c.copyLocked()
	next.Profiles[uuid] = p
	return c.saveLocked(next)
}

// Paused says whether the user paused Hissa.
func (c *Controls) Paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.s.Paused
}

// SetPaused stores the pause.
func (c *Controls) SetPaused(v bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.s.Paused == v {
		return nil
	}
	next := c.copyLocked()
	next.Paused = v
	return c.saveLocked(next)
}

// AnyClosed says whether a table left by an earlier netd may be meant to
// keep blocking.
func (c *Controls) AnyClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.s.Paused {
		return false
	}
	for _, p := range c.s.Profiles {
		if p.FailMode == proto.FailClosed {
			return true
		}
	}
	return false
}

// essentialUnits may always use the network (spec 5.6), so a profile can
// never cut the machine off: the resolver, NetworkManager and what it
// drives. DHCP and ICMP outside any cgroup are rules of their own
// (essentialRules).
var essentialUnits = map[string]bool{
	"systemd-resolved.service":          true,
	"systemd-networkd.service":          true,
	"NetworkManager.service":            true,
	"NetworkManager-dispatcher.service": true,
	"wpa_supplicant.service":            true,
	"iwd.service":                       true,
	"ModemManager.service":              true,
	"hearth-netd.service":               true,
}

// Essential says whether a cgroup is always allowed. The whole path is
// compared, not the app key, so a user unit that borrows a system
// service's name gains nothing.
func Essential(rel string) bool {
	if name, ok := strings.CutPrefix(rel, "system.slice/"); ok {
		return essentialUnits[name]
	}
	// hearthd, in each user's own systemd manager.
	return strings.HasPrefix(rel, "user.slice/user-") && strings.HasSuffix(rel, ".service/app.slice/hearthd.service")
}

// policy is a profile ready to answer for one app.
type policy struct {
	name   string
	def    string
	closed bool
	rules  map[string]proto.Rule
	hold   bool // background updates wait
}

func compilePolicy(p proto.Profile) policy {
	out := policy{name: p.Name, def: p.DefaultAction, closed: p.FailMode == proto.FailClosed, rules: map[string]proto.Rule{}}
	for _, r := range p.Rules {
		out.rules[r.Key] = r
	}
	if out.hold = p.DeferUpdates; out.hold {
		for _, keys := range deferKeys {
			for _, k := range keys {
				if _, own := out.rules[k]; !own {
					out.rules[k] = proto.Rule{Key: k, Action: proto.ActionBlock}
				}
			}
		}
	}
	return out
}

// rule returns the app's rule, or one made of the profile's default.
func (p policy) rule(key string) (r proto.Rule, own bool) {
	if r, ok := p.rules[key]; ok {
		return r, true
	}
	if p.def == proto.ActionBlock {
		return proto.Rule{Key: key, Action: proto.ActionBlock}, false
	}
	return proto.Rule{Key: key, Action: proto.ActionAllow}, false
}
