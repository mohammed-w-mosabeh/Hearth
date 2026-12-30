package netd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// NetworkRecord is what netd remembers of a network (spec 5.6, network
// memory): the user's policy and how to recognise it.
type NetworkRecord struct {
	Policy     string `json:"policy"`
	Name       string `json:"name,omitempty"`
	SSID       string `json:"ssid,omitempty"`
	BSSID      string `json:"bssid,omitempty"`
	GatewayMAC string `json:"gateway_mac,omitempty"`
	Kind       string `json:"kind,omitempty"`
	LastSeen   string `json:"last_seen,omitempty"`
}

// MaxNetworks bounds the memory; the least recently seen go first.
const MaxNetworks = 512

// Policies is the network memory, kept in /var/lib/hearth/netd/
// networks.json (root 0600), keyed by NetworkManager connection UUID.
type Policies struct {
	Path string

	mu sync.Mutex
	m  map[string]NetworkRecord
}

// Load reads the file; a missing file is an empty memory. A damaged
// file is set aside (renamed .bad) rather than trusted or lost silently.
func (p *Policies) Load() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.m = map[string]NetworkRecord{}
	b, err := os.ReadFile(p.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var m map[string]NetworkRecord
	if err := json.Unmarshal(b, &m); err != nil {
		_ = os.Rename(p.Path, p.Path+".bad")
		return fmt.Errorf("network memory unreadable, set aside: %w", err)
	}
	for k, r := range m {
		if uuidRE.MatchString(k) && validPolicy(r.Policy) {
			p.m[k] = r
		}
	}
	return nil
}

func validPolicy(s string) bool {
	return s == proto.PolicyAuto || s == proto.PolicyAlways || s == proto.PolicyNever || s == proto.PolicyWatch
}

// Get returns a network's policy: auto when unknown.
func (p *Policies) Get(uuid string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r, ok := p.m[uuid]; ok {
		return r.Policy
	}
	return proto.PolicyAuto
}

// Set stores a policy, with what is known of the network.
func (p *Policies) Set(uuid, policy string, n NMNetwork, now string) error {
	if !uuidRE.MatchString(uuid) || !validPolicy(policy) {
		return errors.New("bad network or policy")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	r := p.m[uuid]
	r.Policy = policy
	if n.UUID == uuid {
		r.Name, r.SSID, r.BSSID, r.GatewayMAC, r.Kind, r.LastSeen = n.Name, n.SSID, n.BSSID, n.GatewayMAC, n.Kind, now
	}
	if p.m == nil {
		p.m = map[string]NetworkRecord{}
	}
	p.m[uuid] = r
	return p.saveLocked()
}

// Seen records that a network with a stored policy is current again
// (other networks are not written: auto is the default and needs no
// record).
func (p *Policies) Seen(n NMNetwork, now string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.m[n.UUID]
	if !ok {
		return nil
	}
	r.Name, r.SSID, r.BSSID, r.GatewayMAC, r.Kind, r.LastSeen = n.Name, n.SSID, n.BSSID, n.GatewayMAC, n.Kind, now
	p.m[n.UUID] = r
	return p.saveLocked()
}

func (p *Policies) saveLocked() error {
	for len(p.m) > MaxNetworks {
		keys := make([]string, 0, len(p.m))
		for k := range p.m {
			keys = append(keys, k)
		}
		oldest := slices.MinFunc(keys, func(a, b string) int {
			if p.m[a].LastSeen < p.m[b].LastSeen {
				return -1
			}
			if p.m[a].LastSeen > p.m[b].LastSeen {
				return 1
			}
			return 0
		})
		delete(p.m, oldest)
	}
	b, err := json.MarshalIndent(p.m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(p.Path, append(b, '\n'))
}

// writeAtomic writes a root-only file: temp file, fsync, rename, so a
// power cut leaves the old file or the new one, never half of one.
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
