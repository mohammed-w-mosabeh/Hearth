package netd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/google/nftables"
	"github.com/google/nftables/expr"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

// Engine owns table inet hissa (spec 5.6). The nftables engine is the
// only one so far; an eBPF cgroup_skb backend can replace it behind the
// same methods later.
type Engine interface {
	// Install replaces the table with rs (a fresh table: counters start
	// at zero).
	Install(rs Ruleset) error
	// AddApp adds an app's counters, verdict chain and input rule.
	AddApp(id uint32, v Verdict) error
	// SetVerdict changes what happens to a target's packets: an app id,
	// TargetUnknown or TargetFwd. Its counters go on.
	SetVerdict(target uint32, v Verdict) error
	// AddScope adds one cgroup's output rule; its app must exist.
	AddScope(s RuleScope) error
	// RemoveScope removes a cgroup's rule (its app's counters stay).
	RemoveScope(cgroupID uint64) error
	// Counters reads every counter's bytes, by counter name.
	Counters() (map[string]uint64, error)
	// Present says whether the table exists.
	Present() (bool, error)
	// Teardown deletes the table; no table is not an error.
	Teardown() error
}

// NFT is the Engine over nftables netlink (github.com/google/nftables):
// no nft process, no shell, no ruleset text parsed from anywhere.
//
// Every change goes through one lasting netlink socket. Unless the
// ruleset is fail-closed, the table is created with the owner flag, so
// the kernel deletes it when that socket closes: a netd that is killed
// can never leave a table behind that blocks.
type NFT struct {
	mu     sync.Mutex
	c      *nftables.Conn // the lasting socket; nil until needed
	raw    *netlink.Conn  // the same socket, for the owner flag
	owned  bool           // the table belongs to c
	levels map[uint64]int // cgroup id → level, for RemoveScope
}

var errNoTable = errors.New("hissa table not installed")

// lastingLocked returns the socket every change uses.
func (e *NFT) lastingLocked() (*nftables.Conn, error) {
	if e.c != nil {
		return e.c, nil
	}
	var raw *netlink.Conn
	c, err := nftables.New(nftables.AsLasting(), nftables.WithSockOptions(func(n *netlink.Conn) error {
		raw = n
		_ = n.SetReadBuffer(1 << 20) // more room for acks; the default also works
		return nil
	}))
	if err != nil {
		return nil, err
	}
	e.c, e.raw = c, raw
	return c, nil
}

// closeLocked drops the socket, and with it an owned table.
func (e *NFT) closeLocked() {
	if e.c != nil {
		_ = e.c.CloseLasting()
	}
	e.c, e.raw, e.owned, e.levels = nil, nil, false, nil
}

// flushLocked sends the queued batch. Lost acks leave the socket out of
// step, so it is closed: a fail-open table goes with it, and the daemon's
// next call reports it.
func (e *NFT) flushLocked(c *nftables.Conn) error {
	err := c.Flush()
	if errors.Is(err, unix.ENOBUFS) {
		e.closeLocked()
	}
	return err
}

// tableOwner is NFT_TABLE_F_OWNER (linux/netfilter/nf_tables.h, 5.12).
const tableOwner = 0x2

// createOwnedLocked creates the empty table with the owner flag, which
// the library cannot set, on the lasting socket.
func (e *NFT) createOwnedLocked() error {
	attrs, err := netlink.MarshalAttributes([]netlink.Attribute{
		{Type: unix.NFTA_TABLE_NAME, Data: []byte(TableName + "\x00")},
		{Type: unix.NFTA_TABLE_FLAGS, Data: binary.BigEndian.AppendUint32(nil, tableOwner)},
	})
	if err != nil {
		return err
	}
	nfgen := func(family byte, res uint16) []byte {
		return binary.BigEndian.AppendUint16([]byte{family, unix.NFNETLINK_V0}, res)
	}
	batch := func(t netlink.HeaderType) netlink.Message {
		return netlink.Message{Header: netlink.Header{Type: t, Flags: netlink.Request}, Data: nfgen(0, unix.NFNL_SUBSYS_NFTABLES)}
	}
	if _, err := e.raw.SendMessages([]netlink.Message{
		batch(unix.NFNL_MSG_BATCH_BEGIN),
		{
			Header: netlink.Header{Type: unix.NFNL_SUBSYS_NFTABLES<<8 | unix.NFT_MSG_NEWTABLE,
				Flags: netlink.Request | netlink.Acknowledge | netlink.Create | netlink.Excl},
			Data: append(nfgen(unix.NFPROTO_INET, 0), attrs...),
		},
		batch(unix.NFNL_MSG_BATCH_END),
	}); err != nil {
		return err
	}
	_, err = e.raw.Receive()
	return err
}

func table() *nftables.Table {
	return &nftables.Table{Name: TableName, Family: nftables.TableFamilyINet}
}

func baseChain(t *nftables.Table, name string, hook *nftables.ChainHook, prio int) *nftables.Chain {
	accept := nftables.ChainPolicyAccept
	return &nftables.Chain{
		Name: name, Table: t, Type: nftables.ChainTypeFilter, Hooknum: hook,
		Priority: nftables.ChainPriorityRef(nftables.ChainPriority(prio)), Policy: &accept, // #nosec G115 -- PrioOut or PrioIn
	}
}

func chain(t *nftables.Table, name string) *nftables.Chain {
	return &nftables.Chain{Name: name, Table: t}
}

// ifname is an interface name as nft compares it: NUL-padded to IFNAMSIZ.
func ifname(n string) []byte {
	b := make([]byte, unix.IFNAMSIZ)
	copy(b, n)
	return b
}

func u32(v uint32) []byte { return binary.NativeEndian.AppendUint32(nil, v) }
func u64(v uint64) []byte { return binary.NativeEndian.AppendUint64(nil, v) }

var accept = &expr.Verdict{Kind: expr.VerdictAccept}

func counterRef(name string) expr.Any {
	return &expr.Objref{Type: int(nftables.ObjTypeCounter), Name: name}
}

func ifRule(key expr.MetaKey, op expr.CmpOp, iface string, tail ...expr.Any) []expr.Any {
	return append([]expr.Any{
		&expr.Meta{Key: key, Register: 1},
		&expr.Cmp{Op: op, Register: 1, Data: ifname(iface)},
	}, tail...)
}

func scopeExprs(s RuleScope) []expr.Any {
	return []expr.Any{
		&expr.Socket{Key: expr.SocketKeyCgroupv2, Level: uint32(s.Level), Register: 1}, // #nosec G115 -- 1..MaxLevel
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: u64(s.CgroupID)},
		// ct mark set ct mark & 0x0000ffff | id<<16
		&expr.Ct{Key: expr.CtKeyMARK, Register: 1},
		&expr.Bitwise{SourceRegister: 1, DestRegister: 1, Len: 4, Mask: u32(^uint32(markMask)), Xor: u32(s.AppID << markShift)},
		&expr.Ct{Key: expr.CtKeyMARK, Register: 1, SourceRegister: true},
		jump(VerdictChain(s.AppID)),
	}
}

func jump(name string) expr.Any { return &expr.Verdict{Kind: expr.VerdictJump, Chain: name} }

var drop = &expr.Verdict{Kind: expr.VerdictDrop}

// overRate matches what is over a throttle's rate.
func overRate(v Verdict) expr.Any {
	return &expr.Limit{Type: expr.LimitTypePktBytes, Rate: uint64(v.RateKB) * 1000, Unit: expr.LimitTimeSecond, Over: true, Burst: limitBurst} // #nosec G115 -- 8..MaxRateKB
}

func (v Verdict) throttles() bool { return !v.Block && v.RateKB > 0 }

// verdictRules are a verdict chain's rules, receiveRules a receive chain's.
func verdictRules(target uint32, v Verdict) [][]expr.Any {
	sent, dropped := verdictCounters(target)
	switch {
	case v.Block:
		return [][]expr.Any{{counterRef(dropped), drop}}
	case v.throttles():
		return [][]expr.Any{{overRate(v), counterRef(dropped), drop}, {counterRef(sent), accept}}
	}
	return [][]expr.Any{{counterRef(sent), accept}}
}

func receiveRules(target uint32, v Verdict) [][]expr.Any {
	out := [][]expr.Any{{counterRef(receiveCounter(target))}}
	if v.throttles() {
		out = append(out, []expr.Any{overRate(v), drop})
	}
	return append(out, []expr.Any{accept})
}

// queueVerdict fills a target's two chains, which exist and are empty.
func queueVerdict(c *nftables.Conn, t *nftables.Table, target uint32, v Verdict) {
	for _, r := range verdictRules(target, v) {
		c.AddRule(&nftables.Rule{Table: t, Chain: chain(t, VerdictChain(target)), Exprs: r})
	}
	for _, r := range receiveRules(target, v) {
		c.AddRule(&nftables.Rule{Table: t, Chain: chain(t, ReceiveChain(target)), Exprs: r})
	}
}

// essentialRules are chain out's rules for kernel traffic without a
// cgroup (essentialProtos, essentialPorts) and for the last packets of a
// connection an app opened, whose socket is already gone.
func essentialRules() [][]expr.Any {
	var out [][]expr.Any
	for _, p := range essentialProtos {
		out = append(out, []expr.Any{
			&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{p}},
			counterRef(CounterUnknownOut), accept,
		})
	}
	for _, p := range essentialPorts {
		ports := binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, p[0]), p[1])
		out = append(out, []expr.Any{
			&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{unix.IPPROTO_UDP}},
			&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseTransportHeader, Offset: 0, Len: 4},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ports},
			counterRef(CounterUnknownOut), accept,
		})
	}
	return append(out, []expr.Any{
		&expr.Ct{Key: expr.CtKeyMARK, Register: 1},
		&expr.Bitwise{SourceRegister: 1, DestRegister: 1, Len: 4, Mask: u32(markMask), Xor: u32(0)},
		&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: u32(0)},
		counterRef(CounterUnknownOut), accept,
	})
}

func appInExprs(id uint32) []expr.Any {
	return []expr.Any{
		&expr.Ct{Key: expr.CtKeyMARK, Register: 1},
		&expr.Bitwise{SourceRegister: 1, DestRegister: 1, Len: 4, Mask: u32(markMask), Xor: u32(0)},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: u32(id << markShift)},
		jump(ReceiveChain(id)),
	}
}

func scopeTag(id uint64) []byte { return []byte("hissa:scope:" + strconv.FormatUint(id, 10)) }
func appTag(id uint32) []byte   { return []byte("hissa:app:" + strconv.FormatUint(uint64(id), 10)) }

func addCounter(c *nftables.Conn, t *nftables.Table, name string) {
	c.AddObj(&nftables.NamedObj{Table: t, Name: name, Type: nftables.ObjTypeCounter, Obj: &expr.Counter{}})
}

// batchMax bounds the netlink messages sent in one Flush. The kernel acks
// each one, and a few hundred acks overflow a socket's default receive
// buffer (ENOBUFS), which a desktop's cgroup count reaches.
const batchMax = 48

// Install builds the table's skeleton in one atomic batch, then its apps
// and scopes in bounded ones. Until a scope's rule is in (milliseconds),
// its packets get the Unknown bucket's verdict.
func (e *NFT) Install(rs Ruleset) error {
	if rs.Iface == "" || len(rs.Iface) >= unix.IFNAMSIZ {
		return fmt.Errorf("hissa: bad interface name %q", rs.Iface)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// An owned table cannot be replaced in place: it goes first. A table
	// that outlived an earlier netd (fail-closed) is replaced atomically
	// by another fail-closed one, so it never stops blocking.
	if e.owned || !rs.Closed {
		if err := e.teardownLocked(); err != nil {
			return err
		}
	}
	c, err := e.lastingLocked()
	if err != nil {
		return err
	}
	t := table()
	if rs.Closed {
		// Add, delete, add: no table is not an error.
		c.AddTable(t)
		c.DelTable(t)
		c.AddTable(t)
	} else {
		if err := e.createOwnedLocked(); err != nil {
			e.closeLocked()
			return fmt.Errorf("hissa: create table: %w", err)
		}
		e.owned = true
	}
	for _, n := range baseCounters {
		addCounter(c, t, n)
	}
	for _, target := range []uint32{TargetUnknown, TargetFwd} {
		c.AddChain(chain(t, VerdictChain(target)))
		c.AddChain(chain(t, ReceiveChain(target)))
		queueVerdict(c, t, target, rs.Verdicts[target])
	}
	out := c.AddChain(baseChain(t, "out", nftables.ChainHookOutput, PrioOut))
	for _, l := range rs.levels() {
		c.AddChain(chain(t, LevelChain(l)))
	}
	in := c.AddChain(baseChain(t, "in", nftables.ChainHookInput, PrioIn))
	c.AddChain(chain(t, InAppsChain))
	fwdOut := c.AddChain(baseChain(t, "fwd-out", nftables.ChainHookForward, PrioOut))
	fwdIn := c.AddChain(baseChain(t, "fwd-in", nftables.ChainHookForward, PrioIn))

	add := func(ch *nftables.Chain, exprs ...expr.Any) {
		c.AddRule(&nftables.Rule{Table: t, Chain: ch, Exprs: exprs})
	}
	add(out, ifRule(expr.MetaKeyOIFNAME, expr.CmpOpNeq, rs.Iface, accept)...)
	for _, l := range rs.levels() {
		add(out, jump(LevelChain(l)))
	}
	for _, r := range essentialRules() {
		add(out, r...)
	}
	add(out, jump(VerdictChain(TargetUnknown)))
	add(in, ifRule(expr.MetaKeyIIFNAME, expr.CmpOpNeq, rs.Iface, accept)...)
	add(in, jump(InAppsChain))
	add(in, jump(ReceiveChain(TargetUnknown)))
	add(fwdOut, ifRule(expr.MetaKeyOIFNAME, expr.CmpOpEq, rs.Iface, jump(VerdictChain(TargetFwd)))...)
	add(fwdIn, ifRule(expr.MetaKeyIIFNAME, expr.CmpOpEq, rs.Iface, jump(ReceiveChain(TargetFwd)))...)
	if err := e.flushLocked(c); err != nil {
		return fmt.Errorf("hissa: install table: %w", err)
	}

	n := 0
	flush := func(cost int) error {
		n += cost
		if n < batchMax {
			return nil
		}
		n = 0
		return e.flushLocked(c)
	}
	for _, id := range rs.AppIDs {
		queueApp(c, t, id, rs.Verdicts[id])
		if err := flush(12); err != nil {
			return fmt.Errorf("hissa: install apps: %w", err)
		}
	}
	levels := map[uint64]int{}
	for _, s := range rs.Scopes {
		c.AddRule(&nftables.Rule{Table: t, Chain: chain(t, LevelChain(s.Level)), Exprs: scopeExprs(s), UserData: scopeTag(s.CgroupID)})
		levels[s.CgroupID] = s.Level
		if err := flush(1); err != nil {
			return fmt.Errorf("hissa: install scopes: %w", err)
		}
	}
	if err := e.flushLocked(c); err != nil {
		return fmt.Errorf("hissa: install scopes: %w", err)
	}
	e.levels = levels
	return nil
}

// queueApp adds an app's three counters, its verdict and receive chains
// and its rule on the way in.
func queueApp(c *nftables.Conn, t *nftables.Table, id uint32, v Verdict) {
	addCounter(c, t, InCounter(id))
	addCounter(c, t, OutCounter(id))
	addCounter(c, t, DropCounter(id))
	c.AddChain(chain(t, VerdictChain(id)))
	c.AddChain(chain(t, ReceiveChain(id)))
	queueVerdict(c, t, id, v)
	c.AddRule(&nftables.Rule{Table: t, Chain: chain(t, InAppsChain), Exprs: appInExprs(id), UserData: appTag(id)})
}

// change runs one batch against the installed table.
func (e *NFT) change(what string, queue func(c *nftables.Conn, t *nftables.Table) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.levels == nil {
		return fmt.Errorf("hissa: %s: %w", what, errNoTable)
	}
	if err := queue(e.c, table()); err != nil {
		return fmt.Errorf("hissa: %s: %w", what, err)
	}
	if err := e.flushLocked(e.c); err != nil {
		return fmt.Errorf("hissa: %s: %w", what, err)
	}
	return nil
}

// AddApp adds an app seen after Install.
func (e *NFT) AddApp(id uint32, v Verdict) error {
	if id == 0 || id > MaxAppID {
		return fmt.Errorf("hissa: app id %d out of range", id)
	}
	return e.change("add app", func(c *nftables.Conn, t *nftables.Table) error {
		queueApp(c, t, id, v)
		return nil
	})
}

// SetVerdict rewrites a target's two chains in one atomic batch.
func (e *NFT) SetVerdict(target uint32, v Verdict) error {
	if target > TargetFwd {
		return fmt.Errorf("hissa: verdict target %d out of range", target)
	}
	return e.change("set verdict", func(c *nftables.Conn, t *nftables.Table) error {
		c.FlushChain(chain(t, VerdictChain(target)))
		c.FlushChain(chain(t, ReceiveChain(target)))
		queueVerdict(c, t, target, v)
		return nil
	})
}

// AddScope appends a cgroup's rule to its depth's chain.
func (e *NFT) AddScope(s RuleScope) error {
	if s.Level < 1 || s.Level > MaxLevel {
		return fmt.Errorf("hissa: cgroup level %d out of range", s.Level)
	}
	if err := e.change("add scope", func(c *nftables.Conn, t *nftables.Table) error {
		c.AddRule(&nftables.Rule{Table: t, Chain: chain(t, LevelChain(s.Level)), Exprs: scopeExprs(s), UserData: scopeTag(s.CgroupID)})
		return nil
	}); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.levels != nil {
		e.levels[s.CgroupID] = s.Level
	}
	return nil
}

// RemoveScope deletes a cgroup's rule, found by its tag.
func (e *NFT) RemoveScope(id uint64) error {
	e.mu.Lock()
	level, ok := e.levels[id]
	delete(e.levels, id)
	e.mu.Unlock()
	if !ok {
		return nil
	}
	return e.change("remove scope", func(c *nftables.Conn, t *nftables.Table) error {
		rd, err := nftables.New()
		if err != nil {
			return err
		}
		rules, err := rd.GetRules(t, chain(t, LevelChain(level)))
		if err != nil {
			return err
		}
		tag := string(scopeTag(id))
		for _, r := range rules {
			if string(r.UserData) == tag {
				if err := c.DelRule(r); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Counters reads every named counter in one dump.
func (e *NFT) Counters() (map[string]uint64, error) {
	c, err := nftables.New()
	if err != nil {
		return nil, err
	}
	objs, err := c.GetNamedObjects(table())
	if err != nil {
		return nil, err
	}
	out := map[string]uint64{}
	for _, o := range objs {
		switch v := o.(type) {
		case *nftables.NamedObj:
			if ctr, ok := v.Obj.(*expr.Counter); ok {
				out[v.Name] = ctr.Bytes
			}
		case *nftables.CounterObj:
			out[v.Name] = v.Bytes
		}
	}
	return out, nil
}

// Present reports whether table inet hissa exists.
func (e *NFT) Present() (bool, error) {
	c, err := nftables.New()
	if err != nil {
		return false, err
	}
	ts, err := c.ListTablesOfFamily(nftables.TableFamilyINet)
	if err != nil {
		return false, err
	}
	for _, t := range ts {
		if t.Name == TableName {
			return true, nil
		}
	}
	return false, nil
}

// Teardown deletes the table, if any. It touches no other table.
func (e *NFT) Teardown() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.teardownLocked()
}

func (e *NFT) teardownLocked() error {
	// Closing the socket deletes a table it owns; the kernel may do so a
	// moment later, so it is deleted by hand first.
	if e.owned {
		e.c.DelTable(table())
		err := e.c.Flush()
		e.closeLocked()
		if err != nil && !errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("hissa: delete table: %w", err)
		}
		return nil
	}
	e.closeLocked()
	ok, err := e.Present()
	if err != nil || !ok {
		return err
	}
	c, err := nftables.New()
	if err != nil {
		return err
	}
	c.DelTable(table())
	if err := c.Flush(); err != nil && !errors.Is(err, unix.ENOENT) {
		return fmt.Errorf("hissa: delete table: %w", err)
	}
	return nil
}
