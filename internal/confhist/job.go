package confhist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// The files through which the broker and its two units talk, in the store.
const (
	planFile    = "undo.plan.json"
	checkedFile = "undo.checked.json"
	outcomeFile = "undo.outcome.json"
)

func (s *Store) put(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return write(filepath.Join(s.Dir, name), b, false)
}

func (s *Store) get(name string, v any) error {
	b, err := readBounded(filepath.Join(s.Dir, name), maxMeta)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Prepare leaves a plan for the units and removes what an earlier one said.
func (s *Store) Prepare(p *Plan) error {
	s.Forget()
	return s.put(planFile, p)
}

// Forget removes the files of an undo.
func (s *Store) Forget() {
	for _, n := range []string{planFile, checkedFile, outcomeFile} {
		_ = os.Remove(filepath.Join(s.Dir, n))
	}
}

// Verdict reads what the check said.
func (s *Store) Verdict() (*Checked, error) {
	var c Checked
	if err := s.get(checkedFile, &c); err != nil {
		return nil, errors.New("the check left no result")
	}
	return &c, nil
}

// Outcome reads what the undo did.
func (s *Store) Outcome() (*Outcome, error) {
	var o Outcome
	if err := s.get(outcomeFile, &o); err != nil {
		return nil, errors.New("the undo left no result")
	}
	return &o, nil
}

// RunCheck is hearth-config-check.service.
func (s *Store) RunCheck(ctx context.Context, run Runner) error {
	var p Plan
	if err := s.get(planFile, &p); err != nil {
		return err
	}
	// Opened now: soon /var is only this process's own view of it.
	f, err := os.OpenFile(filepath.Join(s.Dir, checkedFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	c, err := s.check(ctx, &p, run)
	if err != nil {
		return fmt.Errorf("the check could not run: %w", err)
	}
	return json.NewEncoder(f).Encode(c)
}

// RunUndo is hearth-config-undo.service. It writes only a plan that passed
// its check, and only while every file is as the plan found it.
func (s *Store) RunUndo(ctx context.Context, etc string) error {
	var p Plan
	if err := s.get(planFile, &p); err != nil {
		return err
	}
	c, err := s.Verdict()
	if err != nil {
		return err
	}
	if p.Hash == "" || c.Hash != p.Hash || !c.OK {
		return errors.New("the plan has not passed its check")
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	out, err := s.run(etc, &p, true)
	if errors.Is(err, ErrChanged) {
		out = &Outcome{Done: []string{}, Failed: []Failed{{Text: ErrChanged.Error()}}}
	} else if err != nil {
		return err
	}
	return s.put(outcomeFile, out)
}

// UndoNow carries a plan out without asking programs about it first, for
// hearth-rescue, where they may not run. The files must still be as the plan
// found them.
func (s *Store) UndoNow(ctx context.Context, etc string, p *Plan) (*Outcome, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return s.run(etc, p, true)
}
