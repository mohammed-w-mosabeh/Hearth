package hissa

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// History limits (docs/specs/hissa-tabib.md, Phase 10).
const (
	maxCyclesBack = 24
	historyApps   = 10
)

// DayUsage is a network's bytes on one day.
type DayUsage struct {
	Day string `json:"day"` // YYYY-MM-DD, local time
	Usage
}

// AppUsage is an app's bytes in a billing cycle.
type AppUsage struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Usage
}

// History is one network's billing cycle.
type History struct {
	From  string     `json:"from"` // the cycle's first day
	To    string     `json:"to"`   // its last day
	CapMB int64      `json:"cap_mb"`
	Total Usage      `json:"total"`
	Days  []DayUsage `json:"days"` // days with traffic only, oldest first
	Apps  []AppUsage `json:"apps"` // the busiest ones
	// Earlier: there is usage before From.
	Earlier bool `json:"earlier"`
}

// cycleAt is the first and last day of the billing cycle that is back
// cycles before the one holding now.
func cycleAt(now time.Time, startDay int64, back int) (from, to time.Time) {
	from = proto.CycleStart(now, startDay)
	for range back {
		from = proto.CycleStart(from.AddDate(0, 0, -1), startDay)
	}
	// 32 days after a cycle's start is always in the next one.
	return from, proto.CycleStart(from.AddDate(0, 0, 32), startDay).AddDate(0, 0, -1)
}

// History reads a network's usage in one billing cycle.
func (s *Store) History(ctx context.Context, n Network, now time.Time, back int) (History, error) {
	from, to := cycleAt(now, n.CycleStartDay, back)
	h := History{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), CapMB: n.CycleCapMB, Days: []DayUsage{}, Apps: []AppUsage{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT day, SUM(bytes_in), SUM(bytes_out) FROM hissa_usage
		WHERE network_id = ? AND day BETWEEN ? AND ? GROUP BY day ORDER BY day`, n.ID, h.From, h.To)
	if err != nil {
		return h, fmt.Errorf("hissa: history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var d DayUsage
		if err := rows.Scan(&d.Day, &d.In, &d.Out); err != nil {
			return h, err
		}
		h.Total.In += d.In
		h.Total.Out += d.Out
		h.Days = append(h.Days, d)
	}
	if err := rows.Err(); err != nil {
		return h, err
	}
	apps, err := s.DB.QueryContext(ctx, `SELECT a.app_key, a.display_name, SUM(u.bytes_in), SUM(u.bytes_out)
		FROM hissa_usage u JOIN hissa_apps a ON a.id = u.app_id
		WHERE u.network_id = ? AND u.day BETWEEN ? AND ?
		GROUP BY a.id ORDER BY SUM(u.bytes_in + u.bytes_out) DESC, a.app_key LIMIT ?`, n.ID, h.From, h.To, historyApps)
	if err != nil {
		return h, fmt.Errorf("hissa: history: %w", err)
	}
	defer func() { _ = apps.Close() }()
	for apps.Next() {
		var a AppUsage
		if err := apps.Scan(&a.Key, &a.Name, &a.In, &a.Out); err != nil {
			return h, err
		}
		h.Apps = append(h.Apps, a)
	}
	if err := apps.Err(); err != nil {
		return h, err
	}
	err = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM hissa_usage WHERE network_id = ? AND day < ?)`, n.ID, h.From).Scan(&h.Earlier)
	h.Earlier = h.Earlier && back < maxCyclesBack
	return h, err
}

func (s *Service) handleHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	back := 0
	if q := r.URL.Query().Get("back"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 0 || n > maxCyclesBack {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("back must be 0 to %d", maxCyclesBack))
			return
		}
		back = n
	}
	n, err := s.Store.Network(r.Context(), id)
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such network")
		return
	}
	var h History
	if err == nil {
		h, err = s.Store.History(r.Context(), n, s.now(), back)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the history could not be read")
		return
	}
	writeJSON(w, http.StatusOK, h)
}
