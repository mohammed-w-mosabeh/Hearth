package hissa

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Event types (hissa_events.type).
const (
	EventCapNear       = "cap_near"
	EventCapReached    = "cap_reached"
	EventUnknownApp    = "unknown_app"
	EventNetworkSwitch = "network_switch"
)

// MaxEvents is how many events are kept.
const MaxEvents = 2000

// EventDetail is hissa_events.detail; only a cap's event has one.
type EventDetail struct {
	Period string `json:"period,omitempty"`
	Used   int64  `json:"used,omitempty"`
	CapMB  int64  `json:"cap_mb,omitempty"`
}

// Event is one hissa_events row. Without a Key it is about the network.
type Event struct {
	ID      int64       `json:"id"`
	TS      string      `json:"ts"`
	Type    string      `json:"type"`
	Key     string      `json:"key"`
	Name    string      `json:"name"`
	Network string      `json:"network"`
	Detail  EventDetail `json:"detail"`
}

// AddEvent stores what happened on a network unless ident is known, and
// reports whether it was new.
func (s *Store) AddEvent(ctx context.Context, uuid, ident string, e Event, now time.Time) (bool, error) {
	detail, err := json.Marshal(e.Detail)
	if err != nil {
		return false, err
	}
	added := false
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		net, err := networkID(ctx, tx, uuid, now)
		if err != nil {
			return err
		}
		var app any
		if e.Key != "" {
			kind, _, _ := strings.Cut(e.Key, ":")
			// A flush knows the display name; an event may have only the key.
			if _, err := tx.ExecContext(ctx, `INSERT INTO hissa_apps (app_key, kind, display_name, first_seen_at) VALUES (?, ?, ?, ?)
				ON CONFLICT (app_key) DO NOTHING`, e.Key, kind, cmp.Or(e.Name, e.Key), now.UTC().Format(time.RFC3339)); err != nil {
				return fmt.Errorf("hissa: event app: %w", err)
			}
			var id int64
			if err := tx.QueryRowContext(ctx, `SELECT id FROM hissa_apps WHERE app_key = ?`, e.Key).Scan(&id); err != nil {
				return err
			}
			app = id
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO hissa_events (ts, type, app_id, network_id, ident, detail) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (ident) DO NOTHING`, now.UTC().Format(time.RFC3339), e.Type, app, net, ident, string(detail))
		if err != nil {
			return fmt.Errorf("hissa: event: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		added = true
		_, err = tx.ExecContext(ctx, `DELETE FROM hissa_events WHERE id <= (SELECT MAX(id) FROM hissa_events) - ?`, MaxEvents)
		return err
	})
	return added && err == nil, err
}

// Events lists the newest events first.
func (s *Store) Events(ctx context.Context, limit int) ([]Event, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.id, e.ts, e.type, COALESCE(a.app_key, ''), COALESCE(a.display_name, ''),
		COALESCE(NULLIF(n.name, ''), NULLIF(n.ssid, ''), substr(n.nm_uuid, 1, 8), ''), e.detail
		FROM hissa_events e LEFT JOIN hissa_apps a ON a.id = e.app_id LEFT JOIN hissa_networks n ON n.id = e.network_id
		ORDER BY e.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("hissa: events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Event{}
	for rows.Next() {
		var e Event
		var detail string
		if err := rows.Scan(&e.ID, &e.TS, &e.Type, &e.Key, &e.Name, &e.Network, &detail); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(detail), &e.Detail); err != nil {
			return nil, fmt.Errorf("hissa: event %d: %w", e.ID, err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Service) handleEvents(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if q := r.URL.Query().Get("limit"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 || n > 200 {
			writeError(w, http.StatusBadRequest, "limit must be 1 to 200")
			return
		}
		limit = n
	}
	es, err := s.Store.Events(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "events could not be read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": es})
}

// networkSeen records joining a metered network.
func (s *Service) networkSeen(ctx context.Context, n proto.Network) {
	if !n.Metered {
		return
	}
	if _, err := s.Store.AddEvent(ctx, n.NMUUID, strings.Join([]string{EventNetworkSwitch, n.NMUUID, n.Since}, "|"),
		Event{Type: EventNetworkSwitch}, s.now()); err != nil {
		s.log().Warn("hissa: event", "err", err.Error())
	}
}

// capHit records a cap that is near or reached and tells the user, once
// per period. ev.Key is already mapped (docker:<name>).
func (s *Service) capHit(ctx context.Context, ev proto.CapEvent) {
	typ := EventCapNear
	if ev.Level == proto.LevelReached {
		typ = EventCapReached
	}
	ident := strings.Join([]string{typ, ev.NMUUID, ev.Key, ev.Period, ev.Since, strconv.FormatInt(ev.CapMB, 10)}, "|")
	added, err := s.Store.AddEvent(ctx, ev.NMUUID, ident, Event{Type: typ, Key: ev.Key, Name: ev.Name,
		Detail: EventDetail{Period: ev.Period, Used: ev.Used, CapMB: ev.CapMB}}, s.now())
	if err != nil {
		s.log().Warn("hissa: event", "err", err.Error())
	}
	// A database that cannot write must not silence the alert.
	if added || err != nil {
		s.tell(notice{cap: &ev, network: s.networkName(ctx, ev.NMUUID)})
		s.publish(false) // the page reads the events again
	}
}

// reconcileCaps finds the caps a flush shows as reached whose events
// hearthd was not there to hear.
func (s *Service) reconcileCaps(ctx context.Context, f proto.CountersFlush, apps []FlushApp, day string) {
	if f.NMUUID == "" || f.Ended {
		return
	}
	hit := func(key, name, period, since, level string, used, mb int64) {
		s.capHit(ctx, proto.CapEvent{NMUUID: f.NMUUID, Key: key, Name: name, Period: period, Since: since, Level: level, Used: used, CapMB: mb})
	}
	if n, err := s.Store.networkByUUID(ctx, f.NMUUID); err == nil && n.CycleCapMB > 0 && f.CycleStart != "" {
		switch {
		case f.Cycle >= n.CycleCapMB*1_000_000:
			hit("", "", proto.PeriodCycle, f.CycleStart, proto.LevelReached, f.Cycle, n.CycleCapMB)
		case f.Cycle >= n.CycleCapMB*proto.NearPercent*10_000:
			hit("", "", proto.PeriodCycle, f.CycleStart, proto.LevelNear, f.Cycle, n.CycleCapMB)
		}
	}
	if !slices.ContainsFunc(apps, func(a FlushApp) bool { return a.Capped != "" }) {
		return
	}
	p, has, err := s.Store.networkProfile(ctx, f.NMUUID)
	if err != nil || !has {
		return
	}
	for _, a := range apps {
		i := slices.IndexFunc(p.Rules, func(r Rule) bool { return r.Key == a.Key })
		if a.Capped == "" || i < 0 {
			continue
		}
		since, used, mb := f.SessionStartedAt, a.In+a.Out, p.Rules[i].SessionMB
		switch a.Capped {
		case proto.PeriodDay:
			since, used, mb = day, a.Day, p.Rules[i].DayMB
		case proto.PeriodCycle:
			since, used, mb = f.CycleStart, a.Cycle, p.Rules[i].CycleMB
		}
		// The rule may have changed since netd counted.
		if mb > 0 && used >= mb*1_000_000 {
			hit(a.Key, a.Name, a.Capped, since, proto.LevelReached, used, mb)
		}
	}
}

// appBlocked records an app stopped because it has no rule.
func (s *Service) appBlocked(ctx context.Context, ev proto.AppBlocked) {
	added, err := s.Store.AddEvent(ctx, ev.NMUUID, strings.Join([]string{EventUnknownApp, ev.NMUUID, ev.Key, ev.SessionStartedAt}, "|"),
		Event{Type: EventUnknownApp, Key: ev.Key, Name: ev.Name}, s.now())
	if err != nil {
		s.log().Warn("hissa: event", "err", err.Error())
	}
	if added || err != nil {
		s.tell(notice{blocked: ev.Name, network: s.networkName(ctx, ev.NMUUID)})
		s.publish(false)
	}
}

func (s *Service) networkName(ctx context.Context, uuid string) string {
	n, err := s.Store.networkByUUID(ctx, uuid)
	switch {
	case err == nil && n.Name != "":
		return n.Name
	case err == nil && n.SSID != "":
		return n.SSID
	}
	return "this network"
}

func (s *Store) networkByUUID(ctx context.Context, uuid string) (Network, error) {
	n, err := scanNetwork(s.DB.QueryRowContext(ctx, `SELECT `+networkCols+` FROM hissa_networks WHERE nm_uuid = ?`, uuid))
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

// notice is one thing to notify: a cap, a blocked app's name, or a network
// that looks like a hotspot.
type notice struct {
	hotspot string
	cap     *proto.CapEvent
	blocked string
	network string
}

func (s *Service) tell(n notice) {
	if s.Notify == nil {
		return
	}
	select {
	case s.noticeCh() <- n:
	default:
		s.log().Warn("hissa: too many notifications waiting; one was dropped")
	}
}

func (s *Service) noticeCh() chan notice {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notices == nil {
		s.notices = make(chan notice, 64)
	}
	return s.notices
}

// notifier sends what tell queued, off the event stream: a slow channel
// must not hold up the meter. Joining a hotspot with a strict profile
// stops many apps within seconds, so blocked apps wait for each other.
func (s *Service) notifier(ctx context.Context) {
	wait := s.BlockedWait
	if wait <= 0 {
		wait = 20 * time.Second
	}
	ch := s.noticeCh()
	var blocked []string
	var network string
	var timer <-chan time.Time
	flush := func() {
		if len(blocked) > 0 {
			sum, body := describeBlocked(blocked, network)
			s.send(ctx, sum, body, "info")
		}
		blocked, timer = nil, nil
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer:
			flush()
		case n := <-ch:
			if n.cap != nil {
				sum, body, severity := describeCap(*n.cap, n.network)
				s.send(ctx, sum, body, severity)
				continue
			}
			if n.hotspot != "" {
				s.send(ctx, "Is "+n.hotspot+" a phone's hotspot?", "It looks like one. Answer on Hearth's Hissa page to count and limit what apps use on it.", "info")
				continue
			}
			if n.network != network {
				flush()
			}
			network = n.network
			if !slices.Contains(blocked, n.blocked) {
				blocked = append(blocked, n.blocked)
			}
			if timer == nil {
				timer = time.After(wait)
			}
		}
	}
}

func (s *Service) send(ctx context.Context, summary, body, severity string) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.Notify(ctx, summary, body, severity); err != nil && ctx.Err() == nil {
		s.log().Warn("hissa: notify", "err", err.Error())
	}
}

func describeCap(ev proto.CapEvent, network string) (summary, body, severity string) {
	period := map[string]string{proto.PeriodSession: "session", proto.PeriodDay: "daily", proto.PeriodCycle: "billing cycle"}[ev.Period]
	amount := fmt.Sprintf("%d MB of %d MB used on %s.", ev.Used/1_000_000, ev.CapMB, network)
	reached := ev.Level == proto.LevelReached
	if ev.Key == "" {
		if reached {
			return "The data plan is used up", amount + " Hissa does not block for it; the apps' own caps still apply.", "critical"
		}
		return "The data plan is nearly used up", amount, "warning"
	}
	if reached {
		until := map[string]string{proto.PeriodSession: "you reconnect", proto.PeriodDay: "midnight", proto.PeriodCycle: "the next billing cycle"}[ev.Period]
		return ev.Name + " reached its " + period + " cap", amount + " It is blocked until " + until + ".", "warning"
	}
	return ev.Name + " is near its " + period + " cap", amount, "info"
}

func describeBlocked(names []string, network string) (summary, body string) {
	const show = 5
	list := strings.Join(names[:min(len(names), show)], ", ")
	if n := len(names) - show; n > 0 {
		list += fmt.Sprintf(" and %d more", n)
	}
	summary = "An app was blocked on " + network
	if len(names) > 1 {
		summary = fmt.Sprintf("%d apps were blocked on %s", len(names), network)
	}
	return summary, list + ". Open Hissa in Hearth to allow or keep blocking."
}
