package fullpoint

import (
	"context"
	"errors"
	"slices"

	"github.com/mohammed-w-mosabeh/hearth/internal/points"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// The files through which the broker and its units talk.
const (
	askFile     = "full-ask.json"
	readyFile   = "full-ready.json"
	previewFile = "full-preview.json"
	doneFile    = "full-done.json"
	goFile      = "full-go.json"
	outcomeFile = "full-outcome.json"
)

// Ask is what hearth-full-plan.service is to work out.
type Ask struct {
	Point string `json:"point,omitempty"` // a preview; else the readiness check
	// Place and Binds are choices that are being thought about.
	Place string          `json:"place,omitempty"`
	Binds map[string]bool `json:"binds,omitempty"`
}

// Job is what hearth-full.service is to do.
type Job struct {
	Do     string    `json:"do"` // make, setup, delete
	Make   *Request  `json:"make,omitempty"`
	Setup  *Settings `json:"setup,omitempty"`
	Delete string    `json:"delete,omitempty"`
}

// Go is what hearth-full-restore.service is to do.
type Go struct {
	Point string `json:"point"`
	Hash  string `json:"hash"`
}

// Done is a unit's answer. Error is a code.
type Done struct {
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
	ID      string   `json:"id,omitempty"`
	Ready   *Ready   `json:"ready,omitempty"`
	Preview *Preview `json:"preview,omitempty"`
	Outcome *Outcome `json:"outcome,omitempty"`
}

func code(err error) string {
	for _, c := range []struct {
		err  error
		code string
	}{{points.ErrBusy, "busy"}, {ErrSpace, "space"}, {ErrOff, "off"}, {ErrNoWay, "no_way"}, {ErrMissing, "missing"}, {ErrNoPoint, "gone"}, {points.ErrKept, "kept"}, {ErrChanged, "changed"}} {
		if errors.Is(err, c.err) {
			return c.code
		}
	}
	return "failed"
}

// answer leaves what a unit has to say. A refusal is an answer, not a failure
// of the unit.
func (m *Maker) answer(name string, d Done, err error) error {
	if err != nil {
		d.Error = code(err)
	}
	d.OK = err == nil
	if d.Error != "failed" {
		err = nil
	}
	return errors.Join(err, m.Store.Put(name, d))
}

// RunPlan is hearth-full-plan.service.
func (m *Maker) RunPlan(ctx context.Context) error {
	defer m.Desk.Close()
	var a Ask
	if err := m.Store.Get(askFile, &a); err != nil {
		return err
	}
	if a.Point != "" {
		v, err := m.Preview(ctx, a.Point)
		return m.answer(previewFile, Done{Preview: v}, err)
	}
	c := m.Store.Settings()
	if a.Place != "" {
		c.Place = a.Place
	}
	if a.Binds != nil {
		c.Binds = a.Binds
	}
	list, err := m.Store.List()
	if err != nil {
		return m.answer(readyFile, Done{}, err)
	}
	r, err := m.Machine.Check(ctx, m.Desk, c, list)
	if r != nil {
		r.Time = m.Store.Now().UnixMilli()
	}
	return m.answer(readyFile, Done{Ready: r}, err)
}

// RunJob is hearth-full.service.
func (m *Maker) RunJob(ctx context.Context) error {
	defer m.Desk.Close()
	var j Job
	if err := m.Store.Get(askFile, &j); err != nil {
		return err
	}
	switch {
	case j.Do == "make" && j.Make != nil && slices.Contains([]string{points.ByHand, points.ByUpdate}, j.Make.Trigger):
		p, err := m.Make(ctx, *j.Make)
		d := Done{}
		if p != nil {
			d.ID = p.ID
		}
		return m.answer(doneFile, d, err)
	case j.Do == "setup" && j.Setup != nil:
		return m.answer(doneFile, Done{}, m.Setup(ctx, *j.Setup))
	case j.Do == "delete" && idRe.MatchString(j.Delete):
		return m.answer(doneFile, Done{}, m.Delete(ctx, j.Delete))
	}
	return errors.New("unknown job")
}

// RunRestore is hearth-full-restore.service.
func (m *Maker) RunRestore(ctx context.Context) error {
	defer m.Desk.Close()
	var g Go
	if err := m.Store.Get(goFile, &g); err != nil {
		return err
	}
	out, err := m.Restore(ctx, g.Point, g.Hash)
	return m.answer(outcomeFile, Done{Outcome: out}, err)
}

// System is a Maker for the computer it runs on.
func System(dir, desk, kernel string, ro bool) *Maker {
	d := NewDesk(desk)
	d.RO = ro
	return &Maker{Store: Open(dir), Machine: ThisMachine(), Desk: d, Run: safeexec.Run, Kernel: func() string { return kernel }, Rescue: "/usr/bin/hearth-rescue"}
}
