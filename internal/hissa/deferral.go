package hissa

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Waiting for an unmetered network (spec 5.6, Phase 8). hearth-netd holds
// and releases apt and snapd and blocks the rest; hearthd keeps the list,
// queues the Docker downloads the user asks for, and does what needs the
// user's own session: Flatpak and Sayl.

// Sources only hearthd knows.
const (
	sourceFlatpak = "flatpak"
	sourceSayl    = "sayl"
)

// States of a row.
const (
	waiting   = "waiting"
	running   = "running"
	released  = "released"
	failed    = "failed"
	cancelled = "cancelled"
)

// Sayl's queue on the session bus (spec 5.6).
const (
	saylDest = "org.sayl.Queue"
	saylPath = dbus.ObjectPath("/org/sayl/Queue")
)

const optFlatpak = "flatpak_after"

// Runner runs an action the user has approved.
type Runner interface {
	RunApproved(ctx context.Context, key string, req actions.Request, approved actions.Plan, by string) (actions.Result, error)
}

// Deferred is one row of the waiting list.
type Deferred struct {
	ID         int64  `json:"id"`
	Source     string `json:"source"`
	Ref        string `json:"ref"`
	State      string `json:"state"`
	Error      string `json:"error,omitempty"`
	CreatedAt  string `json:"created_at"`
	ReleasedAt string `json:"released_at,omitempty"`
	request    download
}

// download is a Docker action as the user approved it.
type download struct {
	Key    string            `json:"key,omitempty"` // kind/action
	Target string            `json:"target,omitempty"`
	Params map[string]string `json:"params,omitempty"`
	Items  []actions.Item    `json:"items,omitempty"`
	Risk   actions.Risk      `json:"risk,omitempty"`
}

// downloads are the actions that pull images and can run later as they
// are. A deployment carries its whole spec, so it is refused instead.
var downloads = map[string]bool{"image/pull": true, "project/update": true, "stack/update": true}

const maxDeferred = 200

// AddDeferred puts something on the list; what waits already stays one row.
func (s *Store) AddDeferred(ctx context.Context, uuid, source, ref string, d download, now time.Time) (added bool, err error) {
	b, err := json.Marshal(d)
	if err != nil {
		return false, err
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var net any
		if uuid != "" {
			id, err := networkID(ctx, tx, uuid, now)
			if err != nil {
				return err
			}
			net = id
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO hissa_deferred (source, ref, state, network_id, request, created_at) VALUES (?, ?, 'waiting', ?, ?, ?)
			ON CONFLICT DO NOTHING`, source, ref, net, string(b), now.UTC().Format(time.RFC3339))
		if err != nil {
			return fmt.Errorf("hissa: deferred: %w", err)
		}
		n, err := res.RowsAffected()
		added = n > 0
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM hissa_deferred WHERE state NOT IN ('waiting', 'running') AND id <= (SELECT MAX(id) FROM hissa_deferred) - ?`, maxDeferred)
		return err
	})
	return added && err == nil, err
}

// Deferred lists what waits, oldest first, then the newest of the rest.
func (s *Store) Deferred(ctx context.Context) ([]Deferred, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, source, ref, state, error, created_at, released_at, request FROM hissa_deferred
		ORDER BY state NOT IN ('waiting', 'running'), CASE WHEN state IN ('waiting', 'running') THEN id ELSE -id END LIMIT 100`)
	if err != nil {
		return nil, fmt.Errorf("hissa: deferred: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Deferred{}
	for rows.Next() {
		var d Deferred
		var req string
		if err := rows.Scan(&d.ID, &d.Source, &d.Ref, &d.State, &d.Error, &d.CreatedAt, &d.ReleasedAt, &req); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(req), &d.request); err != nil {
			return nil, fmt.Errorf("hissa: deferred %d: %w", d.ID, err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// moveDeferred changes a row's state if it is one of from.
func (s *Store) moveDeferred(ctx context.Context, id int64, to, why string, now time.Time, from ...string) (bool, error) {
	at := ""
	if to == released || to == failed || to == cancelled {
		at = now.UTC().Format(time.RFC3339)
	}
	args := []any{to, clipText(why, 300), at, id}
	for _, f := range from {
		args = append(args, f)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE hissa_deferred SET state = ?, error = ?, released_at = ? WHERE id = ? AND state IN (?`+strings.Repeat(", ?", len(from)-1)+`)`, args...) // #nosec G202 -- only placeholders are added
	if err != nil {
		return false, fmt.Errorf("hissa: deferred: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func clipText(s string, limit int) string {
	if len(s) > limit {
		s = s[:limit]
	}
	return strings.ToValidUTF8(s, "")
}

// Option reads one of hissa_options, "" when it is not set.
func (s *Store) Option(ctx context.Context, key string) (string, error) {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM hissa_options WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetOption stores one.
func (s *Store) SetOption(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO hissa_options (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// deferState is the live part of the list, guarded by Service.mu.
type deferState struct {
	ev proto.DeferChanged
	// settled: ev is about the current network. NetworkChanged comes just
	// before the DeferChanged of a network that holds updates.
	settled bool
	work    chan func(ctx context.Context) // one release at a time
}

func (s *Service) held(source string) bool {
	return s.deferral.ev.Active && slices.Contains(s.deferral.ev.Sources, proto.DeferSource{Source: source, State: proto.DeferHeld})
}

// Intercept is the action registry's hook: while Docker's downloads wait, a
// pull is put on the list instead of failing against the block.
func (s *Service) Intercept(ctx context.Context, key string, req actions.Request, plan actions.Plan, risk actions.Risk) (queued bool, err error) {
	if !downloads[key] && key != "stack/deploy" {
		return false, nil
	}
	s.mu.Lock()
	held, uuid := s.held(proto.SourceDocker), s.deferral.ev.NMUUID
	s.mu.Unlock()
	if !held || len(plan.Items) == 0 {
		return false, nil
	}
	if key == "stack/deploy" {
		return false, actions.Errorf(http.StatusConflict, "Docker downloads wait while this network is metered. Allow Docker for this session on the Hissa page, or deploy the app later")
	}
	_, err = s.Store.AddDeferred(ctx, uuid, proto.SourceDocker, clipText(key+" "+req.Target, 512),
		download{Key: key, Target: req.Target, Params: req.Params, Items: plan.Items, Risk: risk}, s.now())
	if err != nil {
		return false, err
	}
	s.publishDeferred()
	return true, nil
}

// deferChanged follows hearth-netd: rows appear for what is held now, and
// are released with it.
func (s *Service) deferChanged(ctx context.Context, ev proto.DeferChanged) {
	s.mu.Lock()
	began := ev.Active && !s.deferral.ev.Active
	s.deferral.ev, s.deferral.settled = ev, true
	since := s.status.Network.Since
	s.mu.Unlock()
	if !ev.Active {
		s.maybeRelease()
		s.publishDeferred()
		return
	}
	for _, x := range ev.Sources {
		if x.State == proto.DeferHeld && x.Source != proto.SourceDocker {
			s.wait(ctx, ev.NMUUID, x.Source)
		}
	}
	if began {
		if on, _ := s.Store.Option(ctx, optFlatpak); on == "1" {
			s.wait(ctx, ev.NMUUID, sourceFlatpak)
		}
		if _, err := s.Store.AddEvent(ctx, ev.NMUUID, "deferred|"+ev.NMUUID+"|"+since, Event{Type: "deferred"}, s.now()); err != nil {
			s.log().Warn("hissa: event", "err", err.Error())
		}
	}
	s.pauseSayl(ctx)
	s.publishDeferred()
}

func (s *Service) wait(ctx context.Context, uuid, source string) {
	if _, err := s.Store.AddDeferred(ctx, uuid, source, "", download{}, s.now()); err != nil {
		s.log().Warn("hissa: waiting list", "err", err.Error())
	}
}

// sayl calls Sayl's queue if Sayl runs; ok is false when it does not.
func (s *Service) sayl(ctx context.Context, method string) (ok bool, err error) {
	if s.Session == nil {
		return false, nil
	}
	bus, done, err := s.Session(ctx)
	if err != nil {
		return false, nil //nolint:nilerr // no session bus: no Sayl
	}
	defer done()
	return callSayl(ctx, bus, method)
}

func callSayl(ctx context.Context, bus dbusx.Bus, method string) (bool, error) {
	var has bool
	if err := bus.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus.NameHasOwner", []any{&has}, saylDest); err != nil || !has {
		return false, err
	}
	return true, bus.Call(ctx, saylDest, saylPath, saylDest+"."+method, nil)
}

// pauseSayl pauses Sayl's downloads once per hold. It is tried again with
// each minute's counters, for a Sayl that starts later.
func (s *Service) pauseSayl(ctx context.Context) {
	s.mu.Lock()
	active, uuid := s.deferral.ev.Active, s.deferral.ev.NMUUID
	s.mu.Unlock()
	if !active || s.Session == nil {
		return
	}
	list, err := s.Store.Deferred(ctx)
	if err != nil || slices.ContainsFunc(list, func(d Deferred) bool { return d.Source == sourceSayl && d.State == waiting }) {
		return
	}
	if ok, err := s.sayl(ctx, "Pause"); err != nil {
		s.log().Warn("hissa: pause Sayl", "err", err.Error())
	} else if ok {
		s.wait(ctx, uuid, sourceSayl)
		s.publishDeferred()
	}
}

// maybeRelease lets everything go when nothing is held any more and there
// is a network to use. Between networks the list waits.
func (s *Service) maybeRelease() {
	if s.canRelease() {
		s.enqueue(s.release)
	}
}

func (s *Service) canRelease() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	return s.connected && !s.deferral.ev.Active && s.deferral.settled && st.Network.Connected
}

func (s *Service) enqueue(f func(ctx context.Context)) bool {
	select {
	case s.workCh() <- f:
		return true
	default: // a release is already due
		return false
	}
}

func (s *Service) workCh() chan func(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deferral.work == nil {
		s.deferral.work = make(chan func(ctx context.Context), 16)
	}
	return s.deferral.work
}

// releaser runs releases and single downloads, one at a time.
func (s *Service) releaser(ctx context.Context) {
	ch := s.workCh()
	// What a stop of hearthd cut off is tried again with the next release.
	if _, err := s.Store.DB.ExecContext(ctx, `UPDATE hissa_deferred SET state = 'waiting' WHERE state = 'running'`); err != nil {
		s.log().Warn("hissa: waiting list", "err", err.Error())
	}
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-ch:
			f(ctx)
		}
	}
}

func (s *Service) release(ctx context.Context) {
	list, err := s.Store.Deferred(ctx)
	if err != nil {
		s.log().Warn("hissa: waiting list", "err", err.Error())
		return
	}
	did := false
	for _, d := range list {
		if d.State != waiting {
			continue
		}
		if !s.canRelease() {
			return // metered again: the rest goes on waiting
		}
		did = true
		s.releaseOne(ctx, d)
	}
	if !did {
		return
	}
	s.mu.Lock()
	n := s.status.Network
	s.mu.Unlock()
	if _, err := s.Store.AddEvent(ctx, n.NMUUID, "released|"+n.NMUUID+"|"+n.Since+"|"+s.now().UTC().Format(time.RFC3339), Event{Type: "released"}, s.now()); err != nil {
		s.log().Warn("hissa: event", "err", err.Error())
	}
	s.publishDeferred()
}

// releaseOne does what a row waited for. apt, snapd and the software
// centre go on by themselves once hearth-netd lets them.
func (s *Service) releaseOne(ctx context.Context, d Deferred) {
	if ok, err := s.Store.moveDeferred(ctx, d.ID, running, "", s.now(), waiting, failed); err != nil || !ok {
		return // cancelled meanwhile
	}
	s.publishDeferred()
	var err error
	again := false
	switch d.Source {
	case proto.SourceDocker:
		again, err = s.pull(ctx, d.request)
	case sourceFlatpak:
		if s.Flatpak != nil {
			err = s.Flatpak(ctx)
		}
	case sourceSayl:
		_, err = s.sayl(ctx, "Resume")
	}
	if ctx.Err() != nil {
		return // hearthd stops; releaser puts the row back
	}
	to, why := released, ""
	switch {
	case again:
		to = waiting
	case err != nil:
		to, why = failed, err.Error()
	}
	if _, err := s.Store.moveDeferred(ctx, d.ID, to, why, s.now(), running); err != nil {
		s.log().Warn("hissa: waiting list", "err", err.Error())
	}
	s.publishDeferred()
}

// pull runs a queued download as it was approved. again: downloads are held
// once more.
func (s *Service) pull(ctx context.Context, d download) (again bool, err error) {
	if s.Actions == nil || !downloads[d.Key] {
		return false, errors.New("this download can no longer be run")
	}
	res, err := s.Actions.RunApproved(ctx, d.Key, actions.Request{Target: d.Target, Params: d.Params}, actions.Plan{Items: d.Items, Risk: d.Risk}, "local")
	switch {
	case err != nil:
		return false, err
	case res.Waiting:
		return true, nil
	case len(res.Failed) > 0:
		return false, errors.New(res.Failed[0].Name + ": " + firstOf(res.Failed[0].Detail, res.Failed[0].Reason))
	}
	return false, nil
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// DeferredReply is GET /api/v1/hissa/deferred.
type DeferredReply struct {
	Active  bool                `json:"active"`
	Sources []proto.DeferSource `json:"sources"`
	Rows    []Deferred          `json:"rows"`
	// FlatpakAfter: run flatpak update once the network is unmetered.
	FlatpakAfter bool `json:"flatpak_after"`
}

func (s *Service) handleDeferred(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.Deferred(r.Context())
	on, err2 := s.Store.Option(r.Context(), optFlatpak)
	if err := errors.Join(err, err2); err != nil {
		writeError(w, http.StatusInternalServerError, "the waiting list could not be read")
		return
	}
	s.mu.Lock()
	out := DeferredReply{Active: s.connected && s.deferral.ev.Active, Sources: s.deferral.ev.Sources, Rows: rows, FlatpakAfter: on == "1"}
	if !s.connected || out.Sources == nil {
		out.Sources = []proto.DeferSource{}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) handlePutDeferred(w http.ResponseWriter, r *http.Request) {
	var u struct {
		FlatpakAfter *bool `json:"flatpak_after"`
	}
	if !decode(w, r, &u, `{"flatpak_after": bool}`) {
		return
	}
	if u.FlatpakAfter == nil {
		writeError(w, http.StatusBadRequest, "nothing to change")
		return
	}
	v := "0"
	if *u.FlatpakAfter {
		v = "1"
	}
	if err := s.Store.SetOption(r.Context(), optFlatpak, v); err != nil {
		writeError(w, http.StatusInternalServerError, "the choice could not be saved")
		return
	}
	s.mu.Lock()
	active, uuid := s.deferral.ev.Active, s.deferral.ev.NMUUID
	s.mu.Unlock()
	if active && v == "1" {
		s.wait(r.Context(), uuid, sourceFlatpak)
	} else if v == "0" {
		if list, err := s.Store.Deferred(r.Context()); err == nil {
			for _, d := range list {
				if d.Source == sourceFlatpak && d.State == waiting {
					_, _ = s.Store.moveDeferred(r.Context(), d.ID, cancelled, "", s.now(), waiting)
				}
			}
		}
	}
	s.publishDeferred()
	s.handleDeferred(w, r)
}

func (s *Service) deferredRow(w http.ResponseWriter, r *http.Request) (Deferred, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return Deferred{}, false
	}
	list, err := s.Store.Deferred(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the waiting list could not be read")
		return Deferred{}, false
	}
	i := slices.IndexFunc(list, func(d Deferred) bool { return d.ID == id })
	if i < 0 || list[i].Source != proto.SourceDocker {
		writeError(w, http.StatusNotFound, "no such download")
		return Deferred{}, false
	}
	return list[i], true
}

// handleRunDeferred downloads one row now, on the metered network, or tries
// a failed one again. Docker is then allowed until the session ends.
func (s *Service) handleRunDeferred(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deferredRow(w, r)
	if !ok {
		return
	}
	if d.State != waiting && d.State != failed {
		writeError(w, http.StatusConflict, "this download is not waiting")
		return
	}
	s.mu.Lock()
	held, uuid := s.held(proto.SourceDocker), s.deferral.ev.NMUUID
	s.mu.Unlock()
	if held {
		if err := s.Netd.Call(r.Context(), "SetRule", proto.SetRuleArgs{NMUUID: uuid, Key: dockerKey, Action: proto.ActionAllow, Once: true}, &proto.SetRuleResult{}); err != nil {
			netdError(w, err)
			return
		}
		s.freeDocker(uuid)
	}
	if !s.enqueue(func(ctx context.Context) { s.releaseOne(ctx, d) }) {
		writeError(w, http.StatusServiceUnavailable, "too many downloads are being started; try again soon")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

const dockerKey = "unit:docker.service"

// freeDocker notes at once what netd's next event will say.
func (s *Service) freeDocker(uuid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deferral.ev.NMUUID != uuid {
		return
	}
	src := slices.Clone(s.deferral.ev.Sources)
	for i := range src {
		if src[i].Source == proto.SourceDocker {
			src[i].State = proto.DeferFree
		}
	}
	s.deferral.ev.Sources = src
}

func (s *Service) handleCancelDeferred(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deferredRow(w, r)
	if !ok {
		return
	}
	done, err := s.Store.moveDeferred(r.Context(), d.ID, cancelled, "", s.now(), waiting, failed)
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, "the download could not be cancelled")
	case !done:
		writeError(w, http.StatusConflict, "this download is not waiting")
	default:
		s.publishDeferred()
		w.WriteHeader(http.StatusNoContent)
	}
}
