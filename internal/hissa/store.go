// Package hissa is Hissa's Hearth side (docs/specs/hissa-tabib.md, Phase
// 2): it subscribes to hearth-netd's events, persists every CountersFlush
// as per-day usage and per-session totals in hearth.db, publishes live
// updates on the WebSocket topic "hissa", and serves /api/v1/hissa/*.
// hearthd never runs as root: every change to the system goes through
// hearth-netd's typed commands (SECURITY S26).
package hissa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// ErrNotFound is returned for a network id with no row.
var ErrNotFound = errors.New("hissa: not found")

// Store reads and writes Hissa's tables (migrations 0026, 0028 and 0029).
type Store struct {
	DB *sql.DB
}

// Network is one hissa_networks row.
type Network struct {
	ID            int64  `json:"id"`
	NMUUID        string `json:"nm_uuid"`
	Name          string `json:"name"`
	SSID          string `json:"ssid"`
	BSSID         string `json:"bssid"`
	GatewayMAC    string `json:"gateway_mac"`
	Kind          string `json:"kind"`
	MeteredPolicy string `json:"metered_policy"`
	// ProfileID is 0 without a profile.
	ProfileID int64 `json:"profile_id"`
	// CycleCapMB is the data plan's size, 0 without one; CycleStartDay is
	// the day of the month its billing cycle starts.
	CycleCapMB    int64  `json:"cycle_cap_mb"`
	CycleStartDay int64  `json:"cycle_start_day"`
	LastSeenAt    string `json:"last_seen_at"`
	// Tether is a Tether* value, "" when it does not look like one.
	Tether string `json:"hotspot"`
}

// Usage is one app's bytes over a period.
type Usage struct {
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

// FlushApp is one app's session totals in a flush, after Docker ids were
// mapped to names.
type FlushApp struct {
	Key, Kind, Name string
	In, Out         int64
	Action          string
	Blocked         int64
	Day, Cycle      int64
	Capped          string
	Once            bool
}

func kindOf(k string) string {
	switch k {
	case "wifi", "ethernet", "usb-tether", "mobile":
		return k
	}
	return "other"
}

func (s *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// SaveNetwork records the network netd reports, keyed by its
// NetworkManager uuid, and returns its id.
func (s *Store) SaveNetwork(ctx context.Context, n proto.Network, now time.Time) (int64, error) {
	var id int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = saveNetwork(ctx, tx, n, now)
		return err
	})
	return id, err
}

func saveNetwork(ctx context.Context, tx *sql.Tx, n proto.Network, now time.Time) (int64, error) {
	if n.NMUUID == "" {
		return 0, errors.New("hissa: network without a uuid")
	}
	policy := n.Policy
	if policy == "" {
		policy = proto.PolicyAuto
	}
	policy, watched := splitPolicy(policy)
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO hissa_networks (nm_uuid, name, ssid, bssid, gateway_mac, kind, metered_policy, watched, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (nm_uuid) DO UPDATE SET name = excluded.name, ssid = excluded.ssid, bssid = excluded.bssid,
			gateway_mac = excluded.gateway_mac, kind = excluded.kind, metered_policy = excluded.metered_policy,
			watched = excluded.watched,
			last_seen_at = excluded.last_seen_at
		RETURNING id`,
		n.NMUUID, n.Name, n.SSID, n.BSSID, n.GatewayMAC, kindOf(n.Kind), policy, watched, now.UTC().Format(time.RFC3339)).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("hissa: save network: %w", err)
	}
	return id, nil
}

// networkID finds a network by uuid, adding a bare row for one never seen
// (a flush that arrives before its NetworkChanged).
func networkID(ctx context.Context, tx *sql.Tx, uuid string, now time.Time) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM hissa_networks WHERE nm_uuid = ?`, uuid).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return saveNetwork(ctx, tx, proto.Network{NMUUID: uuid, Kind: "other"}, now)
	}
	return id, err
}

// SaveApp records an app the first time it is seen; a later call only
// refreshes its display name.
func (s *Store) SaveApp(ctx context.Context, key, kind, name string, now time.Time) (int64, error) {
	var id int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = saveApp(ctx, tx, key, kind, name, now)
		return err
	})
	return id, err
}

func saveApp(ctx context.Context, tx *sql.Tx, key, kind, name string, now time.Time) (int64, error) {
	if name == "" {
		name = key
	}
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO hissa_apps (app_key, kind, display_name, first_seen_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (app_key) DO UPDATE SET display_name = excluded.display_name
		RETURNING id`, key, kind, name, now.UTC().Format(time.RFC3339)).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("hissa: save app %s: %w", key, err)
	}
	return id, nil
}

// ApplyFlush stores one CountersFlush: the session row, each app's
// session totals, and the difference since the last flush added to day's
// usage. A flush seen twice adds nothing; totals lower than stored (netd
// lost its state) count from zero. It returns each app's difference.
func (s *Store) ApplyFlush(ctx context.Context, uuid, started, at string, ended bool, apps []FlushApp, day string, now time.Time) (map[string]Usage, error) {
	deltas := map[string]Usage{}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		net, err := networkID(ctx, tx, uuid, now)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO hissa_sessions (network_id, started_at) VALUES (?, ?)
			ON CONFLICT (network_id, started_at) DO NOTHING`, net, started); err != nil {
			return fmt.Errorf("hissa: session: %w", err)
		}
		var sid int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM hissa_sessions WHERE network_id = ? AND started_at = ?`, net, started).Scan(&sid); err != nil {
			return fmt.Errorf("hissa: session: %w", err)
		}
		before, err := sessionApps(ctx, tx, sid)
		if err != nil {
			return err
		}
		for _, a := range apps {
			prev, known := before[a.Key]
			// Most apps move nothing in a minute: they cost no statement.
			if known && a.In == prev.In && a.Out == prev.Out && (a.Name == prev.name || a.Name == "" && a.Key == prev.name) {
				continue
			}
			aid, err := saveApp(ctx, tx, a.Key, a.Kind, a.Name, now)
			if err != nil {
				return err
			}
			d := Usage{In: diff(a.In, prev.In), Out: diff(a.Out, prev.Out)}
			if _, err := tx.ExecContext(ctx, `INSERT INTO hissa_session_apps (session_id, app_id, bytes_in, bytes_out) VALUES (?, ?, ?, ?)
				ON CONFLICT (session_id, app_id) DO UPDATE SET bytes_in = excluded.bytes_in, bytes_out = excluded.bytes_out`,
				sid, aid, max(a.In, 0), max(a.Out, 0)); err != nil {
				return fmt.Errorf("hissa: session app: %w", err)
			}
			if d.In+d.Out == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO hissa_usage (day, network_id, app_id, bytes_in, bytes_out) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT (day, network_id, app_id) DO UPDATE SET bytes_in = bytes_in + excluded.bytes_in,
					bytes_out = bytes_out + excluded.bytes_out`, day, net, aid, d.In, d.Out); err != nil {
				return fmt.Errorf("hissa: usage: %w", err)
			}
			deltas[a.Key] = d
		}
		var endedAt any
		if ended {
			endedAt = at
		}
		if _, err := tx.ExecContext(ctx, `UPDATE hissa_sessions SET ended_at = COALESCE(?, ended_at),
			bytes_total = (SELECT COALESCE(SUM(bytes_in + bytes_out), 0) FROM hissa_session_apps WHERE session_id = ?)
			WHERE id = ?`, endedAt, sid, sid); err != nil {
			return fmt.Errorf("hissa: session total: %w", err)
		}
		return nil
	})
	return deltas, err
}

type sessionApp struct {
	Usage
	name string
}

// sessionApps reads what a session's apps had at the last flush, by key.
func sessionApps(ctx context.Context, tx *sql.Tx, sid int64) (map[string]sessionApp, error) {
	rows, err := tx.QueryContext(ctx, `SELECT a.app_key, a.display_name, s.bytes_in, s.bytes_out
		FROM hissa_session_apps s JOIN hissa_apps a ON a.id = s.app_id WHERE s.session_id = ?`, sid)
	if err != nil {
		return nil, fmt.Errorf("hissa: session apps: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]sessionApp{}
	for rows.Next() {
		var key string
		var a sessionApp
		if err := rows.Scan(&key, &a.name, &a.In, &a.Out); err != nil {
			return nil, fmt.Errorf("hissa: session apps: %w", err)
		}
		out[key] = a
	}
	return out, rows.Err()
}

func diff(cur, prev int64) int64 {
	switch {
	case cur < 0:
		return 0
	case cur < prev:
		return cur
	}
	return cur - prev
}

// Day returns each app's usage on day, over every network, and the
// apps' kinds and names.
func (s *Store) Day(ctx context.Context, day string) (map[string]Usage, map[string][2]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT a.app_key, a.kind, a.display_name, SUM(u.bytes_in), SUM(u.bytes_out)
		FROM hissa_usage u JOIN hissa_apps a ON a.id = u.app_id WHERE u.day = ? GROUP BY a.id`, day)
	if err != nil {
		return nil, nil, fmt.Errorf("hissa: day: %w", err)
	}
	defer func() { _ = rows.Close() }()
	use, names := map[string]Usage{}, map[string][2]string{}
	for rows.Next() {
		var key, kind, name string
		var u Usage
		if err := rows.Scan(&key, &kind, &name, &u.In, &u.Out); err != nil {
			return nil, nil, err
		}
		use[key], names[key] = u, [2]string{kind, name}
	}
	return use, names, rows.Err()
}

// NetworkDay is one network's total on day.
func (s *Store) NetworkDay(ctx context.Context, uuid, day string) (Usage, error) {
	var u Usage
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(u.bytes_in), 0), COALESCE(SUM(u.bytes_out), 0)
		FROM hissa_usage u JOIN hissa_networks n ON n.id = u.network_id WHERE n.nm_uuid = ? AND u.day = ?`, uuid, day).Scan(&u.In, &u.Out)
	return u, err
}

const networkCols = `id, nm_uuid, name, ssid, bssid, gateway_mac, kind, CASE WHEN watched THEN 'watch' ELSE metered_policy END, COALESCE(profile_id, 0),
	COALESCE(cycle_cap_mb, 0), COALESCE(cycle_start_day, 1), last_seen_at, hotspot`

func scanNetwork(sc interface{ Scan(...any) error }) (Network, error) {
	var n Network
	err := sc.Scan(&n.ID, &n.NMUUID, &n.Name, &n.SSID, &n.BSSID, &n.GatewayMAC, &n.Kind, &n.MeteredPolicy, &n.ProfileID,
		&n.CycleCapMB, &n.CycleStartDay, &n.LastSeenAt, &n.Tether)
	return n, err
}

// Networks lists every remembered network, most recently seen first.
func (s *Store) Networks(ctx context.Context) ([]Network, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+networkCols+` FROM hissa_networks ORDER BY last_seen_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("hissa: networks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Network{}
	for rows.Next() {
		n, err := scanNetwork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Network returns one network.
func (s *Store) Network(ctx context.Context, id int64) (Network, error) {
	n, err := scanNetwork(s.DB.QueryRowContext(ctx, `SELECT `+networkCols+` FROM hissa_networks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

// SetPolicy stores a network's metered policy after netd applied it.
func (s *Store) SetPolicy(ctx context.Context, id int64, policy string) error {
	policy, watched := splitPolicy(policy)
	_, err := s.DB.ExecContext(ctx, `UPDATE hissa_networks SET metered_policy = ?, watched = ? WHERE id = ?`, policy, watched, id)
	return err
}

// splitPolicy keeps "watch" in a column of its own: see migration 0045.
func splitPolicy(policy string) (string, bool) {
	if policy == proto.PolicyWatch {
		return proto.PolicyAuto, true
	}
	return policy, false
}

// SetPlan stores a network's data plan; capMB 0 is none.
func (s *Store) SetPlan(ctx context.Context, id, capMB, startDay int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE hissa_networks SET cycle_cap_mb = NULLIF(?, 0), cycle_start_day = ? WHERE id = ?`, capMB, startDay, id)
	return err
}
