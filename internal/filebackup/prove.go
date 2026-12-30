package filebackup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// Test is one test of a backup.
type Test = proof.Test

func sampleFile(dir, id string) string { return filepath.Join(dir, "sample-"+id+".json") }

func (w *worker) prover(r restic.Repo) *proof.Prover {
	return &proof.Prover{Repo: r, Tmp: filepath.Join(w.dir, "tmp"), Broken: broken, Now: w.now, Fits: w.fits,
		Sample: func() (s proof.Sample, ok bool) {
			return s, proof.ReadJSON(sampleFile(w.dir, w.req.Plan.ID), &s) == nil
		},
		Tell: w.told}
}

// prove runs the tests that hearthd asked for.
func (w *worker) prove(ctx context.Context) Answer {
	var r restic.Repo
	err := w.present()
	if err == nil {
		r, err = w.repo(ctx)
	}
	if err == nil {
		w.tell(Progress{Phase: "open"})
		err = r.Unlock(ctx)
	}
	p := w.prover(r)
	return Answer{Tests: p.All(ctx, w.req.Tests, err, func(ctx context.Context, t *Test) error { return w.rehearse(ctx, p, t) })}
}

// present checks that a local target is there at all, so that a disk that is
// not plugged in is no lost backup.
func (w *worker) present() error {
	dir, err := w.folder()
	if err != nil || dir == "" {
		return err
	}
	if w.req.Plan.Target.Kind == restic.Folder && !exists(dir) && !exists(filepath.Dir(dir)) {
		return coded{Code: codeDisk, Detail: dir}
	}
	return nil
}

// rehearse restores all of the newest run and reads it back.
func (w *worker) rehearse(ctx context.Context, p *proof.Prover, t *Test) error {
	a := w.req.Ask
	t.Run = a.Time
	if err := os.Mkdir(a.Dir, 0o700); err != nil {
		return coded{Code: codeAnswer, Detail: a.Dir}
	}
	err := p.Rehearse(ctx, t, a.Snapshot, a.Dir)
	if a.Keep && ctx.Err() == nil {
		t.Dir = a.Dir
		return err
	}
	_ = os.RemoveAll(a.Dir)
	return err
}

// tests lists the tests that are due, or all of them.
func (b *Backup) tests(at time.Time, all bool) []Test {
	if !b.ready() {
		return []Test{}
	}
	c := proof.Case{Now: at, LastOK: b.LastOK, Daily: b.When == Daily, Of: b.slices(), All: all}
	if i := slices.IndexFunc(b.Runs, func(r Run) bool { return r.Mended }); i >= 0 {
		c.Mended = b.Runs[i].Started
	}
	return b.Tests.Due(c)
}

// slices is in how many parts all data is read back.
func (p Plan) slices() int { return proof.Slices(p.When == Daily, p.Weeks) }
