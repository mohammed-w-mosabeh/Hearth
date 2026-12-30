package netd

import (
	"fmt"
	"slices"
	"strings"
)

// TableName is the only table Hissa owns (spec 5.6). Removing Hissa
// completely is `nft delete table inet hissa`.
const TableName = "hissa"

// Chain priorities. Outgoing traffic is counted after other filters
// (ufw, firewalld, Docker at 0) so a dropped packet is not counted;
// incoming traffic as soon as conntrack has run (-200), since it has
// already crossed the interface whatever happens to it next.
const (
	PrioOut = 300
	PrioIn  = -150
)

// markShift: Hissa keeps its app id in the top 16 bits of the
// connection mark and leaves the low 16 bits to others.
const (
	markShift = 16
	markMask  = 0xffff0000
	MaxAppID  = 0xffff
)

// Counter names for the buckets that are not apps.
const (
	CounterUnknownOut = "unknown-out"
	CounterUnknownIn  = "unknown-in"
	CounterFwdOut     = "fwd-out"
	CounterFwdIn      = "fwd-in"
	// What a verdict dropped: never sent, so counted apart.
	CounterUnknownDrop = "unknown-drop"
	CounterFwdDrop     = "fwd-drop"
)

// Verdict is what happens to an app's packets. The zero value accepts, so
// a missing entry never blocks.
type Verdict struct {
	// Block drops everything it sends. What still arrives has crossed the
	// network already, so it is counted and passed on.
	Block bool
	// RateKB, if not 0, drops what is over this many kilobytes per second,
	// each way; a sender slows down when its packets are lost.
	RateKB int64
}

// The two plain verdicts.
var (
	Accept = Verdict{}
	Drop   = Verdict{Block: true}
)

// Limit is the throttling verdict.
func Limit(rateKB int64) Verdict { return Verdict{RateKB: rateKB} }

// limitBurst is added to a throttle's bucket, in bytes. The kernel's
// bucket holds one second of the rate and this: it hands over packets of
// up to 64 KB, and one larger than the bucket would never pass. An app
// that was quiet may therefore send that much at full speed first.
const limitBurst = 64 << 10

// Verdict targets besides app ids: the buckets that are not apps.
const (
	TargetUnknown uint32 = 0
	TargetFwd     uint32 = MaxAppID + 1
)

// RuleScope is one cgroup's rule.
type RuleScope struct {
	Level    int
	CgroupID uint64
	AppID    uint32
	Rel      string // for the text form only
}

// Ruleset is the whole ruleset for one metered interface.
type Ruleset struct {
	Iface  string
	AppIDs []uint32 // chain a<id> and its counters exist for each
	Scopes []RuleScope
	// Verdicts by app id or target; a missing one is Accept.
	Verdicts map[uint32]Verdict
	// Closed: the table outlives netd (fail-closed). Otherwise it is
	// owned by netd's netlink socket and the kernel deletes it with it.
	Closed bool
}

// OutCounter and InCounter name an app's counters.
func OutCounter(id uint32) string { return fmt.Sprintf("a%d-out", id) }
func InCounter(id uint32) string  { return fmt.Sprintf("a%d-in", id) }

// DropCounter names the counter of what an app was not allowed to send.
func DropCounter(id uint32) string { return fmt.Sprintf("a%d-drop", id) }

// VerdictChain names the chain that counts and decides a target's packets.
// Changing a verdict rewrites only this chain, in one atomic batch.
func VerdictChain(target uint32) string {
	switch target {
	case TargetUnknown:
		return "v-unknown"
	case TargetFwd:
		return "v-fwd"
	}
	return fmt.Sprintf("v-a%d", target)
}

// ReceiveChain names the chain that counts, and under a throttle limits,
// what a target receives.
func ReceiveChain(target uint32) string {
	switch target {
	case TargetUnknown:
		return "r-unknown"
	case TargetFwd:
		return "r-fwd"
	}
	return fmt.Sprintf("r-a%d", target)
}

// receiveCounter is the counter a target's receive chain uses.
func receiveCounter(target uint32) string {
	switch target {
	case TargetUnknown:
		return CounterUnknownIn
	case TargetFwd:
		return CounterFwdIn
	}
	return InCounter(target)
}

// verdictCounters are the counters a target's chain uses: sent, dropped.
func verdictCounters(target uint32) (sent, dropped string) {
	switch target {
	case TargetUnknown:
		return CounterUnknownOut, CounterUnknownDrop
	case TargetFwd:
		return CounterFwdOut, CounterFwdDrop
	}
	return OutCounter(target), DropCounter(target)
}

// Kernel traffic with no owning cgroup that a blocked Unknown bucket must
// not stop: ICMP, IGMP and ICMPv6 (errors, path MTU, neighbour discovery)
// and DHCP. A process's own pings have a cgroup and are decided before.
var (
	essentialProtos = []byte{1, 2, 58}
	essentialPorts  = [][2]uint16{{68, 67}, {546, 547}}
)

// InAppsChain holds one rule per app on the way in; chain in jumps to it
// and counts what none matched as Unknown. A new app is appended, with no
// position to find.
const InAppsChain = "in-apps"

// LevelChain names the chain holding the rules of one cgroup depth.
func LevelChain(level int) string { return fmt.Sprintf("out-l%d", level) }

// MaxLevel bounds cgroup depth; deeper cgroups are not counted on their
// own (their traffic falls to their nearest counted ancestor or Unknown).
const MaxLevel = 16

// Compile builds the ruleset for iface from the live scopes; appOf
// gives each scope's app id (0: not counted on its own).
func Compile(iface string, scopes []Scope, appOf func(Scope) uint32) Ruleset {
	rs := Ruleset{Iface: iface}
	seen := map[uint32]bool{}
	for _, s := range scopes {
		id := appOf(s)
		if s.Level < 1 || s.Level > MaxLevel || id == 0 || id > MaxAppID {
			continue
		}
		rs.Scopes = append(rs.Scopes, RuleScope{Level: s.Level, CgroupID: s.ID, AppID: id, Rel: s.Rel})
		if !seen[id] {
			seen[id] = true
			rs.AppIDs = append(rs.AppIDs, id)
		}
	}
	slices.Sort(rs.AppIDs)
	slices.SortFunc(rs.Scopes, func(a, b RuleScope) int {
		if a.Level != b.Level {
			return b.Level - a.Level
		}
		return strings.Compare(a.Rel, b.Rel)
	})
	return rs
}

// ByKey is an appOf for Compile from a key → id map.
func ByKey(ids map[string]uint32) func(Scope) uint32 {
	return func(s Scope) uint32 { return ids[s.App.Key] }
}

// Text renders the ruleset in nft's own syntax, the form the golden
// files hold and an administrator would read with `nft list table inet
// hissa` (cgroup ids instead of paths, which nft prints when it cannot
// resolve them, with the path as a comment).
func (rs Ruleset) Text() string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("table inet %s {", TableName)
	if !rs.Closed {
		w("\tflags owner")
	}
	for _, c := range baseCounters {
		w("\tcounter %s {\n\t}", c)
	}
	for _, id := range rs.AppIDs {
		w("\tcounter %s {\n\t}", InCounter(id))
		w("\tcounter %s {\n\t}", OutCounter(id))
		w("\tcounter %s {\n\t}", DropCounter(id))
	}
	for _, target := range append([]uint32{TargetUnknown, TargetFwd}, rs.AppIDs...) {
		sent, dropped := verdictCounters(target)
		v := rs.Verdicts[target]
		w("")
		w("\tchain %s {", VerdictChain(target))
		if v.RateKB > 0 && !v.Block {
			w("\t\tlimit rate over %d bytes/second burst %d bytes counter name %q drop", v.RateKB*1000, limitBurst, dropped)
		}
		if v.Block {
			w("\t\tcounter name %q drop", dropped)
		} else {
			w("\t\tcounter name %q accept", sent)
		}
		w("\t}")
		w("")
		w("\tchain %s {", ReceiveChain(target))
		w("\t\tcounter name %q", receiveCounter(target))
		if v.RateKB > 0 && !v.Block {
			w("\t\tlimit rate over %d bytes/second burst %d bytes drop", v.RateKB*1000, limitBurst)
		}
		w("\t\taccept")
		w("\t}")
	}
	w("")
	w("\tchain out {")
	w("\t\ttype filter hook output priority %d; policy accept;", PrioOut)
	w("\t\toifname != %q accept", rs.Iface)
	for _, l := range rs.levels() {
		w("\t\tjump %s", LevelChain(l))
	}
	for _, p := range essentialProtos {
		w("\t\tmeta l4proto %d counter name %q accept", p, CounterUnknownOut)
	}
	for _, p := range essentialPorts {
		w("\t\tudp sport %d udp dport %d counter name %q accept", p[0], p[1], CounterUnknownOut)
	}
	w("\t\tct mark & 0x%08x != 0x00000000 counter name %q accept", uint32(markMask), CounterUnknownOut)
	w("\t\tjump %s", VerdictChain(TargetUnknown))
	w("\t}")
	for _, l := range rs.levels() {
		w("")
		w("\tchain %s {", LevelChain(l))
		for _, s := range rs.Scopes {
			if s.Level == l {
				w("\t\tsocket cgroupv2 level %d %d ct mark set ct mark & 0x%08x | 0x%08x jump %s # %s",
					l, s.CgroupID, ^uint32(markMask), s.AppID<<markShift, VerdictChain(s.AppID), s.Rel)
			}
		}
		w("\t}")
	}
	w("")
	w("\tchain in {")
	w("\t\ttype filter hook input priority %d; policy accept;", PrioIn)
	w("\t\tiifname != %q accept", rs.Iface)
	w("\t\tjump %s", InAppsChain)
	w("\t\tjump %s", ReceiveChain(TargetUnknown))
	w("\t}")
	w("")
	w("\tchain %s {", InAppsChain)
	for _, id := range rs.AppIDs {
		w("\t\tct mark & 0x%08x == 0x%08x jump %s", uint32(markMask), id<<markShift, ReceiveChain(id))
	}
	w("\t}")
	w("")
	w("\tchain fwd-out {")
	w("\t\ttype filter hook forward priority %d; policy accept;", PrioOut)
	w("\t\toifname %q jump %s", rs.Iface, VerdictChain(TargetFwd))
	w("\t}")
	w("")
	w("\tchain fwd-in {")
	w("\t\ttype filter hook forward priority %d; policy accept;", PrioIn)
	w("\t\tiifname %q jump %s", rs.Iface, ReceiveChain(TargetFwd))
	w("\t}")
	w("}")
	return b.String()
}

var baseCounters = []string{CounterFwdIn, CounterFwdOut, CounterFwdDrop, CounterUnknownIn, CounterUnknownOut, CounterUnknownDrop}

// levels lists every depth chain, deepest first: a deeper cgroup is more
// specific, and the first rule that matches counts. All exist from the
// start so a new scope never has to reorder the jumps.
func (rs Ruleset) levels() []int {
	out := make([]int, 0, MaxLevel)
	for l := MaxLevel; l >= 1; l-- {
		out = append(out, l)
	}
	return out
}
