package hissa

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// ErrNameTaken is returned for a second profile with one name.
var ErrNameTaken = errors.New("hissa: a profile with that name exists")

// Rule is one app's entry in a profile, with what the UI shows of the app.
type Rule struct {
	Key    string `json:"key"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Action string `json:"action"`
	Limits
}

// Limits are a rule's numbers, 0 for none. RateKB is a throttle's speed in
// kB/s, each way; it is remembered while the action is another. The caps
// are megabytes, both ways.
type Limits struct {
	RateKB    int64 `json:"rate_kb"`
	SessionMB int64 `json:"session_mb"`
	DayMB     int64 `json:"day_mb"`
	CycleMB   int64 `json:"cycle_mb"`
}

// Profile is one hissa_profiles row with its rules.
type Profile struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	DefaultAction string `json:"default_action"`
	FailMode      string `json:"fail_mode"`
	DeferUpdates  bool   `json:"defer_updates"`
	Rules         []Rule `json:"rules"`
}

// ProfileInput is a profile's own fields, as POST and PUT take them. Rules
// change one at a time, through PUT /profiles/{id}/rules.
type ProfileInput struct {
	Name          string `json:"name"`
	DefaultAction string `json:"default_action"`
	FailMode      string `json:"fail_mode"`
	DeferUpdates  bool   `json:"defer_updates"`
}

func (p *ProfileInput) check() string {
	p.Name = strings.TrimSpace(p.Name)
	switch {
	case p.Name == "" || len(p.Name) > 64 || !utf8.ValidString(p.Name) || strings.ContainsFunc(p.Name, unicode.IsControl):
		return "name must be 1 to 64 bytes"
	case p.DefaultAction != proto.ActionAllow && p.DefaultAction != proto.ActionBlock:
		return "default_action must be allow or block"
	case p.FailMode != proto.FailOpen && p.FailMode != proto.FailClosed:
		return "fail_mode must be open or closed"
	}
	return ""
}

// Profiles lists every profile with its rules, by name.
func (s *Store) Profiles(ctx context.Context) ([]Profile, error) {
	return s.profiles(ctx, 0)
}

// Profile returns one profile.
func (s *Store) Profile(ctx context.Context, id int64) (Profile, error) {
	ps, err := s.profiles(ctx, id)
	if err != nil {
		return Profile{}, err
	}
	if len(ps) == 0 {
		return Profile{}, ErrNotFound
	}
	return ps[0], nil
}

// profiles reads one profile, or all for id 0, in one query.
func (s *Store) profiles(ctx context.Context, id int64) ([]Profile, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id, p.name, p.default_action, p.fail_mode, p.defer_updates, a.app_key, a.kind, a.display_name, r.action,
		COALESCE(r.rate_kbps, 0), COALESCE(r.cap_session_mb, 0), COALESCE(r.cap_day_mb, 0), COALESCE(r.cap_cycle_mb, 0)
		FROM hissa_profiles p LEFT JOIN hissa_rules r ON r.profile_id = p.id LEFT JOIN hissa_apps a ON a.id = r.app_id
		WHERE ?1 = 0 OR p.id = ?1 ORDER BY p.name COLLATE NOCASE, p.id, a.display_name COLLATE NOCASE, a.app_key`, id)
	if err != nil {
		return nil, fmt.Errorf("hissa: profiles: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Profile{}
	for rows.Next() {
		p := Profile{Rules: []Rule{}}
		var key, kind, name, action sql.NullString
		var l Limits
		if err := rows.Scan(&p.ID, &p.Name, &p.DefaultAction, &p.FailMode, &p.DeferUpdates, &key, &kind, &name, &action,
			&l.RateKB, &l.SessionMB, &l.DayMB, &l.CycleMB); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != p.ID {
			out = append(out, p)
		}
		if key.Valid {
			last := &out[len(out)-1]
			last.Rules = append(last.Rules, Rule{Key: key.String, Kind: kind.String, Name: name.String, Action: action.String, Limits: l})
		}
	}
	return out, rows.Err()
}

// SaveProfile adds a profile (id 0) or changes one, and returns its id.
func (s *Store) SaveProfile(ctx context.Context, id int64, p ProfileInput) (int64, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var other int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM hissa_profiles WHERE name = ? AND id <> ?`, p.Name, id).Scan(&other)
		if err == nil {
			return ErrNameTaken
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if id == 0 {
			return tx.QueryRowContext(ctx, `INSERT INTO hissa_profiles (name, default_action, fail_mode, defer_updates) VALUES (?, ?, ?, ?) RETURNING id`,
				p.Name, p.DefaultAction, p.FailMode, p.DeferUpdates).Scan(&id)
		}
		res, err := tx.ExecContext(ctx, `UPDATE hissa_profiles SET name = ?, default_action = ?, fail_mode = ?, defer_updates = ? WHERE id = ?`,
			p.Name, p.DefaultAction, p.FailMode, p.DeferUpdates, id)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, ErrNotFound)
		}
		return nil
	})
	return id, err
}

// DeleteProfile removes a profile and its rules; its networks are left
// without one.
func (s *Store) DeleteProfile(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM hissa_profiles WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrNotFound)
	}
	return nil
}

// SetRule sets or, with proto.ActionDefault, removes an app's rule. Limits
// u does not name stay as they are. An app not seen yet (allowed ahead of
// its first use) is recorded.
func (s *Store) SetRule(ctx context.Context, profile int64, u RuleUpdate) error {
	key, action := u.Key, u.Action
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM hissa_rules r JOIN hissa_apps a ON a.id = r.app_id
			WHERE r.profile_id = p.id AND a.app_key <> ?) FROM hissa_profiles p WHERE p.id = ?`, key,
			profile).Scan(&n); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if action == proto.ActionDefault {
			_, err := tx.ExecContext(ctx, `DELETE FROM hissa_rules WHERE profile_id = ? AND app_id = (SELECT id FROM hissa_apps WHERE app_key = ?)`, profile, key)
			return err
		}
		if n >= proto.MaxRules {
			return errTooManyRules
		}
		kind, name, _ := strings.Cut(key, ":")
		if name == "" {
			name = "Unknown"
		}
		var l Limits
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(rate_kbps, 0), COALESCE(cap_session_mb, 0), COALESCE(cap_day_mb, 0), COALESCE(cap_cycle_mb, 0)
			FROM hissa_rules WHERE profile_id = ? AND app_id = (SELECT id FROM hissa_apps WHERE app_key = ?)`, profile, key).
			Scan(&l.RateKB, &l.SessionMB, &l.DayMB, &l.CycleMB); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for _, f := range []struct{ to, from *int64 }{{&l.RateKB, u.RateKB}, {&l.SessionMB, u.SessionMB}, {&l.DayMB, u.DayMB}, {&l.CycleMB, u.CycleMB}} {
			if f.from != nil {
				*f.to = *f.from
			}
		}
		if action == proto.ActionThrottle && l.RateKB == 0 {
			return errNoRate
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO hissa_apps (app_key, kind, display_name, first_seen_at)
			VALUES (?, ?, ?, strftime('%Y-%m-%dT%H:%M:%SZ', 'now')) ON CONFLICT (app_key) DO NOTHING`, key, kind, name); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO hissa_rules (profile_id, app_id, action, rate_kbps, cap_session_mb, cap_day_mb, cap_cycle_mb)
			SELECT ?, id, ?, NULLIF(?, 0), NULLIF(?, 0), NULLIF(?, 0), NULLIF(?, 0) FROM hissa_apps WHERE app_key = ?
			ON CONFLICT (profile_id, app_id) DO UPDATE SET action = excluded.action, rate_kbps = excluded.rate_kbps,
				cap_session_mb = excluded.cap_session_mb, cap_day_mb = excluded.cap_day_mb, cap_cycle_mb = excluded.cap_cycle_mb`,
			profile, action, l.RateKB, l.SessionMB, l.DayMB, l.CycleMB, key)
		return err
	})
}

var errNoRate = errors.New("hissa: a throttle needs a rate")

var errTooManyRules = fmt.Errorf("hissa: a profile holds at most %d rules", proto.MaxRules)

// SetNetworkProfile gives a network a profile; 0 takes it away.
func (s *Store) SetNetworkProfile(ctx context.Context, network, profile int64) error {
	var p any
	if profile != 0 {
		if _, err := s.Profile(ctx, profile); err != nil {
			return err
		}
		p = profile
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE hissa_networks SET profile_id = ? WHERE id = ?`, p, network)
	return err
}

// profileNetworks lists the uuids of the networks using a profile, as their
// own or the mode's.
func (s *Store) profileNetworks(ctx context.Context, profile int64) ([]string, error) {
	ns, err := s.Networks(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range ns {
		if n.ProfileID == profile {
			out = append(out, n.NMUUID)
		}
	}
	m, err := s.readMode(ctx)
	if err == nil && m.ID == profile {
		for _, u := range m.Networks {
			if !slices.Contains(out, u) {
				out = append(out, u)
			}
		}
	}
	return out, err
}

// networkProfile is the profile that counts on a network, if there is one:
// the mode's, else its own.
func (s *Store) networkProfile(ctx context.Context, uuid string) (Profile, bool, error) {
	var id sql.NullInt64
	var watched bool
	err := s.DB.QueryRowContext(ctx, `SELECT profile_id, watched FROM hissa_networks WHERE nm_uuid = ?`, uuid).Scan(&id, &watched)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Profile{}, false, err
	}
	if !watched { // a mode is for metered networks
		if p, ok, err := s.ModeProfile(ctx); ok || err != nil {
			return p, ok, err
		}
	}
	if !id.Valid {
		return Profile{}, false, nil
	}
	p, err := s.Profile(ctx, id.Int64)
	return p, err == nil, err
}

// push sends each network's stored profile to hearth-netd. It reports
// whether all of them were taken; hearth.db stays right either way, and
// the next connection or network change sends the profile again.
func (s *Service) push(ctx context.Context, uuids ...string) bool {
	ok := true
	for _, uuid := range uuids {
		if err := s.pushOne(ctx, uuid); err != nil {
			s.log().Warn("hissa: send profile", "err", err.Error())
			ok = false
		}
	}
	return ok
}

func (s *Service) pushOne(ctx context.Context, uuid string) error {
	s.pushMu.Lock() // read and send in one piece: the last write wins on both sides
	defer s.pushMu.Unlock()
	p, has, err := s.Store.networkProfile(ctx, uuid)
	if err != nil {
		return err
	}
	plan := proto.Plan{StartDay: 1}
	if n, err := s.Store.networkByUUID(ctx, uuid); err == nil {
		plan = proto.Plan{StartDay: n.CycleStartDay, CapMB: n.CycleCapMB}
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	out := proto.Profile{DefaultAction: proto.ActionAllow, FailMode: proto.FailOpen, Rules: []proto.Rule{}}
	if has {
		out.Name, out.DefaultAction, out.FailMode, out.DeferUpdates = p.Name, p.DefaultAction, p.FailMode, p.DeferUpdates
		out.Rules = s.netdRules(ctx, p.Rules)
	}
	if err := s.sentMode(ctx, uuid); err != nil {
		return err
	}
	return s.Netd.Call(ctx, "SetProfile", proto.SetProfileArgs{NMUUID: uuid, Profile: out, Plan: plan}, &proto.SetProfileResult{})
}

// netdRules turns Hearth's container names back into the ids netd sees
// (mapApps in reverse); a container that does not run needs no rule.
func (s *Service) netdRules(ctx context.Context, rules []Rule) []proto.Rule {
	out := []proto.Rule{}
	var names map[string]string
	for _, r := range rules {
		pr := proto.Rule{Key: r.Key, Action: r.Action, SessionMB: r.SessionMB, DayMB: r.DayMB, CycleMB: r.CycleMB}
		if r.Action == proto.ActionThrottle {
			pr.RateKB = r.RateKB
		}
		name, docker := strings.CutPrefix(r.Key, "docker:")
		if !docker || r.Key == forwardedKey || dockerIDRE.MatchString(r.Key) {
			out = append(out, pr)
			continue
		}
		if names == nil {
			names = s.containerNames(ctx)
		}
		for id, n := range names {
			if n == name {
				pr.Key = "docker:" + id
				out = append(out, pr)
			}
		}
	}
	return out
}

// forwardedKey is netd's bucket for bridged containers and VMs.
const forwardedKey = "docker:forwarded"

func decode(w http.ResponseWriter, r *http.Request, v any, want string) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || proto.DecodeStrict(json.RawMessage(body), v) != nil {
		writeError(w, http.StatusBadRequest, "body must be "+want)
		return false
	}
	return true
}

func (s *Service) handleProfiles(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.Profiles(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "profiles could not be read")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": ps})
}

// answerProfile sends the profile to the networks that use it and answers
// with it; applied false means hearth-netd did not take it (yet).
func (s *Service) answerProfile(w http.ResponseWriter, r *http.Request, status int, id int64) {
	p, err := s.Store.Profile(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	uuids, err := s.Store.profileNetworks(r.Context(), id)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, status, map[string]any{"profile": p, "applied": s.push(r.Context(), uuids...)})
}

func storeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "no such profile")
	case errors.Is(err, ErrNameTaken):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a profile with that name exists", "code": "name_taken"})
	case errors.Is(err, errNoRate):
		writeError(w, http.StatusBadRequest, "a throttle needs rate_kb")
	case errors.Is(err, errTooManyRules):
		writeError(w, http.StatusConflict, fmt.Sprintf("a profile holds at most %d rules", proto.MaxRules))
	default:
		writeError(w, http.StatusInternalServerError, "the profile could not be saved")
	}
}

func (s *Service) handleSaveProfile(w http.ResponseWriter, r *http.Request) {
	var id int64
	status := http.StatusCreated
	if r.PathValue("id") != "" {
		var ok bool
		if id, ok = pathID(w, r); !ok {
			return
		}
		status = http.StatusOK
	}
	var in ProfileInput
	if !decode(w, r, &in, `{"name", "default_action", "fail_mode"}`) {
		return
	}
	if msg := in.check(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	id, err := s.Store.SaveProfile(r.Context(), id, in)
	if err != nil {
		storeError(w, err)
		return
	}
	s.answerProfile(w, r, status, id)
}

func (s *Service) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	uuids, err := s.Store.profileNetworks(r.Context(), id)
	if err == nil {
		err = s.Store.DeleteProfile(r.Context(), id)
	}
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"applied": s.push(r.Context(), uuids...)})
}

// RuleUpdate is PUT /api/v1/hissa/profiles/{id}/rules's body. Limits that
// are not named stay as they are; a cap of 0 is removed.
type RuleUpdate struct {
	Key       string `json:"key"`
	Action    string `json:"action"`
	RateKB    *int64 `json:"rate_kb,omitempty"`
	SessionMB *int64 `json:"session_mb,omitempty"`
	DayMB     *int64 `json:"day_mb,omitempty"`
	CycleMB   *int64 `json:"cycle_mb,omitempty"`
}

func (u RuleUpdate) check() string {
	switch {
	case !keyRE.MatchString(u.Key):
		return "bad app key"
	case u.Action != proto.ActionAllow && u.Action != proto.ActionBlock && u.Action != proto.ActionThrottle && u.Action != proto.ActionDefault:
		return "action must be allow, block, throttle or default"
	case u.RateKB != nil && (*u.RateKB < proto.MinRateKB || *u.RateKB > proto.MaxRateKB):
		return fmt.Sprintf("rate_kb must be %d to %d", proto.MinRateKB, proto.MaxRateKB)
	}
	for _, mb := range []*int64{u.SessionMB, u.DayMB, u.CycleMB} {
		if mb != nil && (*mb < 0 || *mb > proto.MaxCapMB) {
			return fmt.Sprintf("a cap must be 0 to %d MB", proto.MaxCapMB)
		}
	}
	return ""
}

func (s *Service) handlePutRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var u RuleUpdate
	if !decode(w, r, &u, `{"key", "action", "rate_kb", "session_mb", "day_mb", "cycle_mb"}`) {
		return
	}
	if msg := u.check(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.Store.SetRule(r.Context(), id, u); err != nil {
		storeError(w, err)
		return
	}
	s.answerProfile(w, r, http.StatusOK, id)
}

// OnceUpdate is POST /api/v1/hissa/once's body: an app's action on the
// current network until it disconnects. The profile stays as it is.
type OnceUpdate struct {
	Key    string `json:"key"`
	Action string `json:"action"`
}

func (s *Service) handleOnce(w http.ResponseWriter, r *http.Request) {
	var u OnceUpdate
	if !decode(w, r, &u, `{"key", "action"}`) {
		return
	}
	if !keyRE.MatchString(u.Key) || (u.Action != proto.ActionAllow && u.Action != proto.ActionBlock && u.Action != proto.ActionDefault) {
		writeError(w, http.StatusBadRequest, "bad app key, or action not allow, block or default")
		return
	}
	s.mu.Lock()
	uuid, session := s.status.Network.NMUUID, s.session
	s.mu.Unlock()
	// netdRules turns a container's name into the ids netd knows.
	rules := s.netdRules(r.Context(), []Rule{{Key: u.Key, Action: u.Action}})
	if uuid == "" || session == "" || len(rules) == 0 {
		writeError(w, http.StatusConflict, "no metered session has this app now")
		return
	}
	applied := true
	for _, x := range rules {
		var res proto.SetRuleResult
		if err := s.Netd.Call(r.Context(), "SetRule", proto.SetRuleArgs{NMUUID: uuid, Key: x.Key, Action: u.Action, Once: true}, &res); err != nil {
			netdError(w, err)
			return
		}
		applied = applied && res.Applied
	}
	writeJSON(w, http.StatusOK, map[string]any{"applied": applied})
}

// handlePause serves both pause and resume.
func (s *Service) handlePause(cmd string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var args any = proto.PauseHissaArgs{}
		if cmd == "ResumeHissa" {
			args = proto.ResumeHissaArgs{}
		}
		var res proto.PauseResult
		if err := s.Netd.Call(r.Context(), cmd, args, &res); err != nil {
			netdError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func netdError(w http.ResponseWriter, err error) {
	code := proto.CodeInternal
	var pe *proto.Error
	if errors.As(err, &pe) {
		code = pe.Code
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "hearth-netd refused or is not running", "code": code})
}
