package fullpoint

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/points"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// The units, each with only the rights its job needs.
const (
	PlanUnit    = "hearth-full-plan.service"
	JobUnit     = "hearth-full.service"
	RestoreUnit = "hearth-full-restore.service"
	// MenuUnit writes GRUB's menu, with the entry that starts hearth-rescue.
	MenuUnit = "hearth-fix-grub.service"
	// DebsUnit shows the saved package files of light points where their
	// units look, wherever they are kept.
	DebsUnit = "var-lib-hearth-points-debs.mount"
)

// Service is the broker's side: it leaves a request for a unit, starts it and
// reads what it says. It opens no point.
type Service struct {
	Store *Store
	Start func(ctx context.Context, unit string) error
	// Mount starts or stops DebsUnit.
	Mount func(ctx context.Context, on bool) error
	// Light makes a light point of the packages that are about to change and
	// returns its ID; Lights lists them.
	Light  func(ctx context.Context, names []string) (string, error)
	Lights func() ([]points.Point, error)
	// Record takes a snapshot of the config history and returns its ID.
	Record func(ctx context.Context, when string) string
	// InMenu reports whether the boot menu offers hearth-rescue.
	InMenu func() bool
	Log    *slog.Logger

	mu sync.Mutex // one unit at a time
}

// List is restore.full.list's answer.
type List struct {
	Points    []Point    `json:"points"`
	Settings  Settings   `json:"settings"`
	Work      *Work      `json:"work,omitempty"`
	Restoring *Restoring `json:"restoring,omitempty"`
	Restored  *Restored  `json:"restored,omitempty"`
	Card      *Card      `json:"card,omitempty"`
	Menu      bool       `json:"menu"`    // GRUB offers hearth-rescue
	Restart   bool       `json:"restart"` // the running system is still the one from before the restore; hearthd says so, since the broker cannot read which start this is
}

// CreateParams ask for a point. Update is the one made by itself: only when
// the user turned that on and the packages are such that it is worth it.
type CreateParams struct {
	Trigger  string   `json:"trigger"`
	Packages []string `json:"packages"`
	Light    string   `json:"light"`
}

// SetupParams are the choices.
type SetupParams struct {
	On    bool            `json:"on"`
	Auto  bool            `json:"auto"`
	Keep  int             `json:"keep"`
	Place string          `json:"place"`
	Binds map[string]bool `json:"binds"`
}

// ReadyParams are choices that are being thought about.
type ReadyParams struct {
	Place string          `json:"place"`
	Binds map[string]bool `json:"binds"`
}

type idParams struct {
	ID string `json:"id"`
}

type goParams struct {
	ID   string `json:"id"`
	Hash string `json:"hash"`
}

type pinParams struct {
	ID string `json:"id"`
	On bool   `json:"on"`
}

func parse(p json.RawMessage, v any) error {
	d := json.NewDecoder(bytes.NewReader(p))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil || d.More() {
		return bad("bad params")
	}
	return nil
}

func bad(text string) error { return broker.Errorf(broker.CodeBadParams, "%s", text) }

func known(id string) error {
	if !idRe.MatchString(id) {
		return bad("bad id")
	}
	return nil
}

// there refuses the ID of a point that is gone, before a password is asked.
func (s *Service) there(id string) error {
	if err := known(id); err != nil {
		return err
	}
	if _, err := s.Store.Point(id); errors.Is(err, ErrNoPoint) {
		return answer(code(err))
	}
	return nil
}

func choices(place string, binds map[string]bool) error {
	if place != "" && !plainName(place) || len(binds) > 100 {
		return bad("bad params")
	}
	for b := range binds { // only compared with what is mounted, never opened
		if b == "" || len(b) > 1024 || rel(b) != b || !filepath.IsLocal(b) || strings.ContainsAny(b, "\x00\n") {
			return bad("bad params")
		}
	}
	return nil
}

func (r SetupParams) check() error {
	if r.Keep < MinKeep || r.Keep > MaxKeep {
		return broker.Errorf(broker.CodeBadParams, "keep %d to %d points", MinKeep, MaxKeep)
	}
	return choices(r.Place, r.Binds)
}

func (r CreateParams) check() error {
	if !slices.Contains([]string{points.ByUpdate, points.ByHand}, r.Trigger) || len(r.Packages) > 10000 || r.Light != "" && !idRe.MatchString(r.Light) {
		return bad("bad params")
	}
	for _, n := range r.Packages {
		if safeexec.DebPackageArch(n) != nil {
			return bad("bad package")
		}
	}
	return nil
}

func (r goParams) check() error {
	if len(r.Hash) != 64 || strings.Trim(r.Hash, "0123456789abcdef") != "" {
		return bad("bad params")
	}
	return known(r.ID)
}

// texts are the answers of the units in words.
var texts = map[string]struct {
	code int
	text string
}{
	"busy":    {broker.CodeConflict, points.ErrBusy.Error()},
	"space":   {broker.CodeConflict, "the disk is too full for a full restore point"},
	"off":     {broker.CodeConflict, ErrOff.Error()},
	"no_way":  {broker.CodeConflict, ErrNoWay.Error()},
	"missing": {broker.CodeConflict, "snapper is not installed"},
	"gone":    {broker.CodeNotFound, ErrNoPoint.Error()},
	"kept":    {broker.CodeConflict, points.ErrKept.Error()},
	"changed": {broker.CodeConflict, ErrChanged.Error()},
}

func answer(code string) error {
	if t, ok := texts[code]; ok {
		return broker.Errorf(t.code, "%s", t.text)
	}
	return broker.Errorf(broker.CodeFailed, "the full restore point could not be worked on")
}

// ask leaves a request, runs the unit and reads its answer.
func (s *Service) ask(ctx context.Context, name string, v any, unit, answerFile string) (*Done, error) {
	if !s.mu.TryLock() {
		return nil, answer("busy")
	}
	defer s.mu.Unlock()
	return s.asked(ctx, name, v, unit, answerFile)
}

func (s *Service) asked(ctx context.Context, name string, v any, unit, answerFile string) (*Done, error) {
	free, err := s.Store.lock() // hearth-rescue may be at work
	if err != nil {
		return nil, answer(code(err))
	}
	free()
	if err := errors.Join(s.Store.Drop(answerFile), s.Store.Put(name, v)); err != nil {
		return nil, answer("")
	}
	runErr := s.Start(ctx, unit)
	var d Done
	if err := s.Store.Get(answerFile, &d); err != nil {
		return nil, cmp.Or(runErr, answer(""))
	}
	if d.Error != "" {
		return nil, answer(d.Error)
	}
	return &d, nil
}

func (s *Service) list() (*List, error) {
	if lights, err := s.Lights(); err == nil {
		s.Store.Learn(lights)
	}
	l, err := s.Store.List()
	if err != nil {
		return nil, answer("")
	}
	r := s.Store.Restored()
	var card *Card
	if c := new(Card); s.Store.Get(cardFile, c) == nil {
		card = c
	}
	return &List{Card: card, Menu: s.InMenu(), Points: l, Settings: s.Store.Settings(), Work: s.Store.Work(), Restoring: s.Store.Restoring(), Restored: r}, nil
}

func (s *Service) create(ctx context.Context, r CreateParams) (any, error) {
	if r.Trigger == points.ByUpdate && !s.Store.Due(r.Packages) {
		return map[string]string{"id": ""}, nil
	}
	req := Request{Trigger: r.Trigger, Light: r.Light, Snapshot: s.Record(ctx, "before a restore point")}
	d, err := s.ask(ctx, askFile, Job{Do: "make", Make: &req}, JobUnit, doneFile)
	if err != nil {
		return nil, err
	}
	return map[string]string{"id": d.ID}, nil
}

func (s *Service) rollback(ctx context.Context, r goParams) (*Outcome, error) {
	if !s.mu.TryLock() {
		return nil, answer("busy")
	}
	defer s.mu.Unlock()
	s.Record(ctx, "before going back")
	if s.Store.Restoring() == nil { // a mixture is not worth a point
		var v Done
		names := []string{}
		if s.Store.Get(previewFile, &v) == nil && v.Preview != nil && v.Preview.Point != nil && v.Preview.Point.ID == r.ID {
			for _, p := range v.Preview.Packages {
				if p.Now != "" && safeexec.DebPackageArch(p.Name) == nil {
					names = append(names, p.Name)
				}
			}
		}
		if _, err := s.Light(ctx, names); err != nil {
			// The system may be too broken for one, which is why it goes back.
			s.Log.Warn("full restore points: no light point before going back", "err", err.Error())
		}
	}
	d, err := s.asked(ctx, goFile, Go{Point: r.ID, Hash: r.Hash}, RestoreUnit, outcomeFile)
	if err != nil {
		return nil, err
	}
	s.Record(ctx, "after going back")
	return d.Outcome, nil
}

// method makes one whose params are checked before polkit asks anything.
func method[T any](name, action string, wait time.Duration, check func(T) error, do func(context.Context, T) (any, error)) broker.Method {
	read := func(p json.RawMessage) (T, error) {
		var v T
		if len(p) == 0 || string(p) == "null" {
			p = json.RawMessage("{}")
		}
		if err := parse(p, &v); err != nil {
			return v, err
		}
		return v, check(v)
	}
	m := broker.Method{Name: name, Timeout: wait, Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
		v, err := read(p)
		if err != nil {
			return nil, err
		}
		return do(ctx, v)
	}}
	if action != "" {
		m.Privileged, m.ConflictFirst, m.Action = true, true, action
		m.Check = func(_ context.Context, p json.RawMessage) error { _, err := read(p); return err }
	}
	return m
}

type nothing struct{}

var okay = map[string]bool{"ok": true}

// Methods are the broker's restore.full.* methods.
func (s *Service) Methods() []broker.Method {
	return []broker.Method{
		method("restore.full.list", "", 20*time.Second, func(nothing) error { return nil }, func(context.Context, nothing) (any, error) { return s.list() }),
		method("restore.full.ready", "", 20*time.Minute, func(r ReadyParams) error { return choices(r.Place, r.Binds) }, func(ctx context.Context, r ReadyParams) (any, error) {
			d, err := s.ask(ctx, askFile, Ask{Place: r.Place, Binds: r.Binds}, PlanUnit, readyFile)
			if err != nil {
				return nil, err
			}
			return d.Ready, nil
		}),
		method("restore.full.setup", points.ActionManage, 15*time.Minute, SetupParams.check, func(ctx context.Context, r SetupParams) (any, error) {
			c := Settings{On: r.On, Auto: r.Auto, Keep: r.Keep, Place: r.Place, Binds: r.Binds}
			if err := s.Mount(ctx, false); err != nil {
				return nil, answer("busy") // a light point is being made
			}
			_, err := s.ask(ctx, askFile, Job{Do: "setup", Setup: &c}, JobUnit, doneFile)
			if err := cmp.Or(err, s.Mount(ctx, true)); err != nil {
				return nil, err
			}
			if err := s.Start(ctx, MenuUnit); err != nil {
				s.Log.Warn("full restore points: the boot menu was not written", "err", err.Error())
				return nil, broker.Errorf(broker.CodeFailed, "the settings are saved, but the boot menu has no rescue entry yet: update-grub failed")
			}
			return okay, nil
		}),
		// Made by itself before an update, which the user allowed in the setup.
		method("restore.full.auto", "", 3*time.Hour, func(r CreateParams) error {
			if r.Trigger != points.ByUpdate {
				return bad("bad params")
			}
			return r.check()
		}, s.create),
		method("restore.full.create", points.ActionManage, 3*time.Hour, func(r CreateParams) error {
			if r.Trigger != points.ByHand {
				return bad("bad params")
			}
			return r.check()
		}, s.create),
		method("restore.full.preview", "", 20*time.Minute, func(r idParams) error { return known(r.ID) }, func(ctx context.Context, r idParams) (any, error) {
			d, err := s.ask(ctx, askFile, Ask{Point: r.ID}, PlanUnit, previewFile)
			if err != nil {
				return nil, err
			}
			return d.Preview, nil
		}),
		method("restore.full.rollback", points.ActionRollback, 3*time.Hour, func(r goParams) error {
			if err := r.check(); err != nil {
				return err
			}
			return s.there(r.ID)
		}, func(ctx context.Context, r goParams) (any, error) { return s.rollback(ctx, r) }),
		method("restore.full.pin", points.ActionManage, 20*time.Second, func(r pinParams) error { return s.there(r.ID) }, func(_ context.Context, r pinParams) (any, error) {
			if err := s.Store.Pin(r.ID, r.On); err != nil {
				return nil, answer(code(err))
			}
			return okay, nil
		}),
		method("restore.full.delete", points.ActionManage, 30*time.Minute, func(r idParams) error { return s.there(r.ID) }, func(ctx context.Context, r idParams) (any, error) {
			if _, err := s.ask(ctx, askFile, Job{Do: "delete", Delete: r.ID}, JobUnit, doneFile); err != nil {
				return nil, err
			}
			return okay, nil
		}),
	}
}
