package points

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
)

// The polkit actions (SECURITY S31).
const (
	ActionRollback = "org.hearth.restore.rollback" // auth_admin, no keep
	ActionManage   = "org.hearth.restore.manage"   // setup, pin, delete
)

// The units, each with only the rights its job needs.
const (
	MakeUnit     = "hearth-point.service"
	PlanUnit     = "hearth-point-plan.service"
	RollbackUnit = "hearth-point-rollback.service"
	HealthUnit   = "hearth-point-health.service"
)

// Service is the broker's side: it keeps the store's short answers and starts
// the units. It never opens a package file.
type Service struct {
	Store *Store
	// Start runs a unit to its end; Kick only starts it.
	Start func(ctx context.Context, unit string) error
	Kick  func(ctx context.Context, unit string) error
	// Record takes a snapshot of the config history first.
	Record func(ctx context.Context, when string)
	Log    *slog.Logger

	mu sync.Mutex // one unit at a time
}

// maxPerDay bounds the points made on request, so that nobody can push good
// ones out by making many.
const maxPerDay = 12

// Brief is a point in the list.
type Brief struct {
	ID       string  `json:"id"`
	Time     int64   `json:"time"`
	Level    string  `json:"level"`
	Trigger  string  `json:"trigger"`
	Count    int     `json:"count"`
	Changed  int     `json:"changed"`
	Saved    int     `json:"saved"`
	Not      int     `json:"not"`
	Size     int64   `json:"size"`
	Pinned   bool    `json:"pinned"`
	Kept     bool    `json:"kept"` // the newest after which everything worked
	Snapshot string  `json:"snapshot"`
	Kernel   string  `json:"kernel"`
	After    *After  `json:"after,omitempty"`
	Names    []Named `json:"names"` // the first few
}

// Named is a package in a line.
type Named struct {
	Name string `json:"name"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

// List is restore.list's answer.
type List struct {
	Points   []Brief  `json:"points"`
	Settings Settings `json:"settings"`
	Used     int64    `json:"used"`
	Free     uint64   `json:"free"`
	Total    uint64   `json:"total"`
	Open     bool     `json:"open"` // an update is still to be looked at
}

func (s *Service) list() (*List, error) {
	all, err := s.Store.List()
	if err != nil {
		return nil, broker.Errorf(broker.CodeFailed, "the restore points could not be read")
	}
	out := &List{Points: []Brief{}, Settings: s.Store.Settings(), Used: s.Store.Used()}
	out.Free, out.Total, _ = s.Store.Free(s.Store.Dir)
	_, err = os.Lstat(filepath.Join(s.Store.Dir, openFile))
	out.Open = err == nil
	healthy := Healthy(all)
	for _, p := range all {
		b := Brief{ID: p.ID, Time: p.Time, Level: p.Level, Trigger: p.Trigger, Count: p.Count, Pinned: p.Pinned, Kept: p.ID == healthy,
			Snapshot: p.Snapshot, Kernel: p.State.Kernel, After: p.After, Names: []Named{}}
		for _, c := range p.Changes {
			if c.File != nil {
				b.Saved++
				b.Size += c.File.Size
			} else if c.Old != "" {
				b.Not++
			}
			if p.After == nil || c.New != c.Old {
				b.Changed++
				if len(b.Names) < 6 {
					b.Names = append(b.Names, Named{c.Name, c.Old, c.New})
				}
			}
		}
		out.Points = append(out.Points, b)
	}
	return out, nil
}

func parse(p json.RawMessage, v any) error {
	d := json.NewDecoder(bytes.NewReader(p))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil || d.More() {
		return broker.Errorf(broker.CodeBadParams, "bad params")
	}
	return nil
}

func none(p json.RawMessage) error {
	if len(p) > 0 && string(p) != "null" && string(p) != "{}" {
		return broker.Errorf(broker.CodeBadParams, "this method takes no params")
	}
	return nil
}

type idParams struct {
	ID string `json:"id"`
}

type pinParams struct {
	ID string `json:"id"`
	On bool   `json:"on"`
}

func (s *Service) id(p json.RawMessage) (string, error) {
	var q idParams
	if err := parse(p, &q); err != nil {
		return "", err
	}
	return q.ID, s.known(q.ID)
}

func (s *Service) known(id string) error {
	if !idRe.MatchString(id) {
		return broker.Errorf(broker.CodeBadParams, "bad id")
	}
	return nil
}

// there refuses the ID of a point that is gone, before a password is asked.
func (s *Service) there(id string) error {
	if err := s.known(id); err != nil {
		return err
	}
	_, err := s.Store.Point(id)
	return answer(err)
}

func answer(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNoPoint):
		return broker.Errorf(broker.CodeNotFound, "%s", ErrNoPoint.Error())
	case errors.Is(err, ErrBusy), errors.Is(err, ErrKept):
		return broker.Errorf(broker.CodeConflict, "%s", err.Error())
	}
	return broker.Errorf(broker.CodeFailed, "the restore point could not be changed")
}

// Methods are the broker's restore.* methods.
func (s *Service) Methods() []broker.Method {
	rollback := func(p json.RawMessage) (RollbackRequest, error) {
		var r RollbackRequest
		if err := parse(p, &r); err != nil {
			return r, err
		}
		if r.validate() != nil || r.Hash == "" {
			return r, broker.Errorf(broker.CodeBadParams, "bad params")
		}
		return r, nil
	}
	managed := func(name string, check func(json.RawMessage) error, do func(json.RawMessage) error) broker.Method {
		return broker.Method{Name: name, Privileged: true, ConflictFirst: true, Action: ActionManage, Timeout: 2 * time.Minute,
			Check: func(_ context.Context, p json.RawMessage) error { return check(p) },
			Handle: func(_ context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
				if err := check(p); err != nil {
					return nil, err
				}
				if err := do(p); err != nil {
					return nil, answer(err)
				}
				return map[string]bool{"ok": true}, nil
			}}
	}
	return []broker.Method{{
		Name: "restore.list", Timeout: 20 * time.Second,
		Handle: func(_ context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			if err := none(p); err != nil {
				return nil, err
			}
			return s.list()
		},
	}, {
		Name: "restore.read", Timeout: 20 * time.Second,
		Handle: func(_ context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			id, err := s.id(p)
			if err != nil {
				return nil, err
			}
			pt, err := s.Store.Point(id)
			if err != nil {
				return nil, answer(err)
			}
			return pt, nil
		},
	}, {
		Name: "restore.create", Timeout: time.Hour,
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			var r Request
			if err := parse(p, &r); err != nil {
				return nil, err
			}
			if r.validate() != nil {
				return nil, broker.Errorf(broker.CodeBadParams, "bad params")
			}
			return s.create(ctx, r)
		},
	}, {
		Name: "restore.check", Timeout: 20 * time.Second,
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			if err := none(p); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, s.Kick(ctx, HealthUnit)
		},
	}, {
		Name: "restore.preview", Timeout: 5 * time.Minute,
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			var r RollbackRequest
			if err := parse(p, &r); err != nil {
				return nil, err
			}
			if r.validate() != nil || r.Hash != "" {
				return nil, broker.Errorf(broker.CodeBadParams, "bad params")
			}
			return s.preview(ctx, r)
		},
	}, {
		Name: "restore.rollback", Privileged: true, ConflictFirst: true, Action: ActionRollback, Timeout: 70 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error {
			r, err := rollback(p)
			if err != nil {
				return err
			}
			return s.there(r.Point)
		},
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			r, err := rollback(p)
			if err != nil {
				return nil, err
			}
			return s.rollback(ctx, r)
		},
	},
		managed("restore.setup", func(p json.RawMessage) error {
			var c Settings
			if err := parse(p, &c); err != nil {
				return err
			}
			if c.Keep < MinKeep || c.Keep > MaxKeep {
				return broker.Errorf(broker.CodeBadParams, "keep %d to %d points", MinKeep, MaxKeep)
			}
			return nil
		}, func(p json.RawMessage) error {
			var c Settings
			if err := parse(p, &c); err != nil {
				return err
			}
			return s.Store.Set(c)
		}),
		managed("restore.pin", func(p json.RawMessage) error {
			var q pinParams
			if err := parse(p, &q); err != nil {
				return err
			}
			return s.there(q.ID)
		}, func(p json.RawMessage) error {
			var q pinParams
			if err := parse(p, &q); err != nil {
				return err
			}
			return s.Store.Pin(q.ID, q.On)
		}),
		managed("restore.delete", func(p json.RawMessage) error {
			id, err := s.id(p)
			if err != nil {
				return err
			}
			return s.there(id)
		}, func(p json.RawMessage) error {
			id, err := s.id(p)
			if err != nil {
				return err
			}
			return s.Store.Delete(id)
		}),
	}
}

// Before makes a light point of the packages a full restore is about to
// change. Nothing is fetched for it.
func (s *Service) Before(ctx context.Context, names []string) (string, error) {
	res, err := s.create(ctx, Request{Trigger: ByRollback, Packages: names, Download: No})
	if err != nil {
		return "", err
	}
	return res.ID, nil
}

func (s *Service) create(ctx context.Context, r Request) (*Result, error) {
	if !s.mu.TryLock() {
		return nil, answer(ErrBusy)
	}
	defer s.mu.Unlock()
	list, err := s.Store.List()
	if err != nil {
		return nil, answer(err)
	}
	day := s.Store.Now().Add(-24 * time.Hour).UnixMilli()
	if r.Trigger != ByRollback && len(slices.DeleteFunc(list, func(p Point) bool { return p.Time < day || p.Trigger != ByUpdate && p.Trigger != ByHand })) >= maxPerDay {
		return nil, broker.Errorf(broker.CodeConflict, "enough restore points were made today")
	}
	s.Record(ctx, "before a restore point")
	if err := s.request(requestFile, r, resultFile); err != nil {
		return nil, answer(err)
	}
	runErr := s.Start(ctx, MakeUnit)
	var res Result
	if err := s.Store.get(resultFile, &res); err != nil {
		return nil, cmp.Or(runErr, answer(err))
	}
	switch res.Error {
	case "":
	case "busy":
		return nil, answer(ErrBusy)
	case "space":
		return nil, broker.Errorf(broker.CodeFailed, "the disk is too full for a restore point")
	default:
		return nil, broker.Errorf(broker.CodeFailed, "the restore point could not be made")
	}
	return &res, nil
}

// request leaves a file for a unit and takes away an older answer.
func (s *Service) request(name string, v any, result string) error {
	if err := os.MkdirAll(s.Store.Dir, 0o700); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.Store.Dir, result)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return s.Store.put(name, v)
}

func (s *Service) preview(ctx context.Context, r RollbackRequest) (*Plan, error) {
	if !s.mu.TryLock() {
		return nil, answer(ErrBusy)
	}
	defer s.mu.Unlock()
	if _, err := s.Store.Point(r.Point); err != nil {
		return nil, answer(err)
	}
	if err := s.request(rollbackFile, r, planFile); err != nil {
		return nil, answer(err)
	}
	runErr := s.Start(ctx, PlanUnit)
	var a planAnswer
	if err := s.Store.get(planFile, &a); err != nil {
		return nil, cmp.Or(runErr, answer(err))
	}
	if a.Error == "busy" {
		return nil, answer(ErrBusy)
	}
	if a.Plan == nil {
		return nil, broker.Errorf(broker.CodeFailed, "what going back would do could not be worked out")
	}
	return a.Plan, nil
}

func (s *Service) rollback(ctx context.Context, r RollbackRequest) (*Outcome, error) {
	if !s.mu.TryLock() {
		return nil, answer(ErrBusy)
	}
	defer s.mu.Unlock()
	if err := s.request(rollbackFile, r, outcomeFile); err != nil {
		return nil, answer(err)
	}
	runErr := s.Start(ctx, RollbackUnit)
	var out Outcome
	if err := s.Store.get(outcomeFile, &out); err != nil {
		return nil, cmp.Or(runErr, answer(err))
	}
	if out.Error == "" || out.Error == "failed" {
		if err := s.Kick(context.WithoutCancel(ctx), HealthUnit); err != nil {
			s.Log.Warn("restore points: the check after a rollback did not start", "err", err.Error())
		}
	}
	return &out, nil
}
