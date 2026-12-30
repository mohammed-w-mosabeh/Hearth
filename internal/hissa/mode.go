package hissa

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// A mode's profile (docs/specs/hissa-tabib.md, Phase 10) stands in for each
// network's own while the mode is on. The networks' own profiles stay as
// they are, so that nothing has to be put back one by one.

const modeProfileKey = "hissa.mode_profile"

// modeProfile is the stored choice. Networks were sent it, so they are sent
// their own again when it ends.
type modeProfile struct {
	ID       int64    `json:"id"`
	Networks []string `json:"networks"`
}

func (s *Store) readMode(ctx context.Context) (modeProfile, error) {
	var m modeProfile
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, modeProfileKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	} else if err != nil {
		return m, fmt.Errorf("hissa: mode profile: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return modeProfile{}, fmt.Errorf("hissa: mode profile: %w", err)
	}
	return m, nil
}

func (s *Service) writeMode(ctx context.Context, m modeProfile) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = s.Store.DB.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, modeProfileKey, string(b), s.now().UnixMilli())
	return err
}

// ModeProfile is the profile a mode set, if one did and it still exists.
func (s *Store) ModeProfile(ctx context.Context) (Profile, bool, error) {
	m, err := s.readMode(ctx)
	if err != nil || m.ID == 0 {
		return Profile{}, false, err
	}
	p, err := s.Profile(ctx, m.ID)
	if errors.Is(err, ErrNotFound) {
		return Profile{}, false, nil
	}
	return p, err == nil, err
}

// ModeProfileName is ModeProfile's name, "" without one.
func (s *Service) ModeProfileName(ctx context.Context) (string, error) {
	p, _, err := s.Store.ModeProfile(ctx)
	return p.Name, err
}

// setModeProfile makes a profile stand in for every network's own; 0 ends
// that. The networks it reaches are sent theirs at once.
func (s *Service) setModeProfile(ctx context.Context, id int64) error {
	s.pushMu.Lock()
	m, err := s.Store.readMode(ctx)
	if err == nil {
		err = s.writeMode(ctx, modeProfile{ID: id, Networks: m.Networks})
	}
	s.pushMu.Unlock()
	if err != nil {
		return err
	}
	uuids := slices.Clone(m.Networks)
	if cur := s.currentUUID(); cur != "" && !slices.Contains(uuids, cur) {
		uuids = append(uuids, cur)
	}
	// Without an answer from netd the list stays: each network is sent its
	// profile again when it is the current one.
	sent := s.push(ctx, uuids...)
	if id == 0 && sent {
		s.pushMu.Lock()
		defer s.pushMu.Unlock()
		if m, err := s.Store.readMode(ctx); err == nil && m.ID == 0 {
			err = s.writeMode(ctx, modeProfile{Networks: []string{}})
			if err != nil {
				return err
			}
		}
	}
	s.publish(false)
	return nil
}

// sentMode remembers that a network has the mode's profile. pushMu is held.
func (s *Service) sentMode(ctx context.Context, uuid string) error {
	m, err := s.Store.readMode(ctx)
	if err != nil || m.ID == 0 || slices.Contains(m.Networks, uuid) {
		return err
	}
	m.Networks = append(m.Networks, uuid)
	return s.writeMode(ctx, m)
}

func (s *Service) currentUUID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status.Network.NMUUID
}

// RegisterActions adds hissa/profile (target: a profile's name), which a mode
// uses, and hissa/profile-own (target "mode"), which ends it. Both are the
// user's own setting: no password, audited.
func (s *Service) RegisterActions(reg *actions.Registry) {
	plan := func(summary, id, name string) actions.Plan {
		return actions.Plan{Summary: summary, Items: []actions.Item{{ID: id, Name: name}}, Blocked: []actions.Blocked{}}
	}
	reg.Register(actions.Action{Kind: "hissa", Name: "profile", Risk: actions.Safe,
		Validate: func(r actions.Request) error {
			in := ProfileInput{Name: r.Target, DefaultAction: proto.ActionAllow, FailMode: proto.FailOpen}
			if len(r.Params) != 0 || in.check() != "" || in.Name != r.Target {
				return errors.New("target must be a profile's name and params empty")
			}
			return nil
		},
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			id, err := s.Store.profileByName(ctx, r.Target)
			if errors.Is(err, ErrNotFound) {
				return actions.Plan{}, actions.Errorf(http.StatusNotFound, "no Hissa profile with that name")
			} else if err != nil {
				return actions.Plan{}, err
			}
			p := plan("use the Hissa profile "+r.Target+" on every metered network", "hissa-profile", r.Target)
			s.mu.Lock()
			connected := s.connected
			s.mu.Unlock()
			// A mode must not say that it limits data when nothing can.
			if !connected {
				p.Blocked, p.Items = []actions.Blocked{{Item: p.Items[0], Reason: "unavailable"}}, []actions.Item{}
			}
			p.State = id
			return p, nil
		},
		Run: func(ctx context.Context, _ actions.Request, p actions.Plan) (actions.Result, error) {
			id, _ := p.State.(int64)
			if id == 0 {
				return actions.Result{}, errors.New("hissa: no plan")
			}
			return modeResult(s.setModeProfile(ctx, id))
		}})
	reg.Register(actions.Action{Kind: "hissa", Name: "profile-own", Risk: actions.Safe,
		Validate: func(r actions.Request) error {
			if r.Target != "mode" || len(r.Params) != 0 {
				return errors.New(`target must be "mode" and params empty`)
			}
			return nil
		},
		Plan: func(context.Context, actions.Request) (actions.Plan, error) {
			return plan("use each network's own Hissa profile again", "hissa-profile", "Hissa"), nil
		},
		Run: func(ctx context.Context, _ actions.Request, _ actions.Plan) (actions.Result, error) {
			return modeResult(s.setModeProfile(ctx, 0))
		}})
}

func modeResult(err error) (actions.Result, error) {
	if err != nil {
		return actions.Result{}, err
	}
	return actions.Result{Done: 1, Failed: []actions.Blocked{}}, nil
}

func (s *Store) profileByName(ctx context.Context, name string) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM hissa_profiles WHERE name = ?`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}
