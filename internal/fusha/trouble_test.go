package fusha

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
)

func (f *fixture) sql(text string, args ...any) {
	f.t.Helper()
	if _, err := f.cfg.DB.Exec(text, args...); err != nil {
		f.t.Fatal(err)
	}
}

// fails makes the database refuse one kind of change until the returned
// function is called.
func (f *fixture) fails(change string) func() {
	f.t.Helper()
	f.sql("CREATE TRIGGER trouble BEFORE " + change + " BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	return func() { f.sql("DROP TRIGGER trouble") }
}

func (f *fixture) restore(id int64) {
	f.t.Helper()
	var r RestorePreview
	path := fmt.Sprintf("/ops/%d/restore", id)
	f.call("GET", path, "", 200, &r)
	f.call("POST", path, `{"token":"`+r.Token+`"}`, 200, nil)
}

// A run that could not be recorded is recorded at the next start.
func TestARunThatCannotBeRecorded(t *testing.T) {
	for _, change := range []string{"UPDATE OF hold_until ON fusha_ops", "UPDATE ON fusha_plans WHEN new.status = 'done'"} {
		f, found := cleanable(t)
		p := f.plan("hold", 200, found["big.mkv"].ID)
		works := f.fails(change)
		f.execute(p, 200)
		if exists(found["big.mkv"].Path) || f.ops().Past[0].Status != "failed" {
			t.Fatalf("%s: %+v", change, f.ops())
		}
		works()
		if held := f.ops().Held; len(held) == 1 { // that much was recorded: it can go back before the restart
			f.restore(held[0].ID)
			if err := f.recover(context.Background()); err != nil || len(f.ops().Held) != 0 || f.ops().Past[0].Status != "done" {
				t.Errorf("%s: what was restored is held again: %+v, %v", change, f.ops(), err)
			}
			continue
		}
		if err := f.recover(context.Background()); err != nil {
			t.Fatal(err)
		}
		o := f.ops()
		if len(o.Held) != 1 || o.Past[0].Status != "done" {
			t.Fatalf("%s: what was moved is lost: %+v", change, o)
		}
		f.restore(o.Held[0].ID)
		if !exists(found["big.mkv"].Path) {
			t.Errorf("%s: it did not come back", change)
		}
		if left, _ := filepath.Glob(filepath.Join(f.cfg.Dir, "work-*")); len(left) != 0 {
			t.Errorf("left: %v", left)
		}
	}
}

// When the database cannot be written to or read, nothing is moved.
func TestNothingMovesWithoutARecord(t *testing.T) {
	ctx := context.Background()
	for _, change := range []string{"INSERT ON fusha_plans", "INSERT ON fusha_ops", "DELETE ON fusha_plans"} {
		f, found := cleanable(t)
		id := []int64{found["big.mkv"].ID}
		f.sql(`INSERT INTO fusha_plans (created_at, plan_hash, mode, status, bytes_now, bytes_after_hold, origin) VALUES ('2000-01-01T00:00:00Z', 'x', 'hold', 'previewed', 0, 0, 'ui')`)
		works := f.fails(change)
		if p, err := f.NewPlan(ctx, id, "hold", "ui"); err == nil || p.Token != "" {
			t.Errorf("%s: %+v, %v", change, p, err)
		}
		works()
	}
	f, found := cleanable(t)
	big := found["big.mkv"]
	p := f.plan("hold", 200, big.ID)
	works := f.fails("UPDATE ON fusha_plans")
	if err := f.Execute(ctx, p.ID, p.Token, ""); err == nil {
		t.Error("it ran without being marked as running")
	}
	works()
	if !f.working.TryLock() {
		t.Fatal("the failed start still counts as at work")
	}
	f.working.Unlock()
	p = f.plan("hold", 200, big.ID)
	for _, table := range []string{"fusha_ops", "fusha_plans", "fusha_findings"} {
		f.sql("ALTER TABLE " + table + " RENAME TO away")
		if err := f.Execute(ctx, p.ID, p.Token, ""); table != "fusha_findings" && err == nil {
			t.Errorf("%s: it ran", table)
		}
		f.wg.Wait()
		if _, err := f.NewPlan(ctx, []int64{big.ID}, "hold", "ui"); err == nil {
			t.Errorf("%s: a plan was made", table)
		}
		if table != "fusha_findings" {
			if _, err := f.Ops(ctx); err == nil {
				t.Errorf("%s: the hold area was listed", table)
			}
			if !exists(big.Path) {
				t.Fatalf("%s: it was moved", table)
			}
		}
		if table == "fusha_ops" {
			if _, err := f.PreviewRestore(ctx, 1); err == nil {
				t.Error("a restore was previewed")
			}
			if err := errors.Join(f.Restore(ctx, 1, "x"), f.expire(ctx)); err == nil {
				t.Error("restore and expire say all is well")
			}
		}
		if table == "fusha_plans" {
			if err := f.recover(ctx); err == nil {
				t.Error("recover says all is well")
			}
		}
		f.sql("ALTER TABLE away RENAME TO " + table)
	}
}

// The worker stops, or answers for less than it was asked.
func TestAWorkerThatFails(t *testing.T) {
	ctx := context.Background()
	f, found := cleanable(t)
	big := found["big.mkv"]
	f.run = func(context.Context, pkgs.Job) (string, error) { return "", errors.New("no unit") }
	if _, err := f.NewPlan(ctx, []int64{big.ID}, "hold", "ui"); err == nil {
		t.Error("a plan without a check")
	}
	f.run = func(_ context.Context, j pkgs.Job) (string, error) {
		return "", os.WriteFile(clean.Answer(j.Argv[2]), nil, 0o600) // #nosec G703 -- a test's own folder
	}
	if _, err := f.NewPlan(ctx, []int64{big.ID}, "hold", "ui"); err == nil {
		t.Error("a plan without an answer")
	}
	f.run = nil
	f.execute(f.plan("hold", 200, big.ID), 200)
	h := f.ops().Held[0]
	restore := func() error {
		r, err := f.PreviewRestore(ctx, h.ID)
		if err != nil {
			t.Fatal(err)
		}
		return f.Restore(ctx, h.ID, r.Token)
	}
	f.working.Lock()
	if err := restore(); !errors.Is(err, ErrWorking) {
		t.Errorf("while at work: %v", err)
	}
	f.now = f.now.Add(100 * 24 * time.Hour)
	if err := f.expire(ctx); err != nil || len(f.ops().Held) != 1 {
		t.Errorf("expired while at work: %v", err)
	}
	f.working.Unlock()
	f.run = func(context.Context, pkgs.Job) (string, error) { return "", errors.New("no unit") }
	if err := errors.Join(restore()); err == nil {
		t.Error("restored without a worker")
	}
	if err := f.expire(ctx); err == nil || len(f.ops().Held) != 1 {
		t.Errorf("expired without a worker: %v", err)
	}
	answer := func(reason clean.Reason) func(context.Context, pkgs.Job) (string, error) {
		return func(_ context.Context, j pkgs.Job) (string, error) {
			return "", os.WriteFile(clean.Answer(j.Argv[2]), fmt.Appendf(nil, "{\"n\":%d,\"reason\":%q}\n", h.ID, reason), 0o600) // #nosec G703 -- a test's own folder
		}
	}
	for reason, want := range map[clean.Reason]error{clean.Taken: ErrStale, clean.Failed: clean.Failed} {
		f.run = answer(reason)
		if err := restore(); !errors.Is(err, want) {
			t.Errorf("%s: %v", reason, err)
		}
	}
	if err := f.expire(ctx); err != nil || len(f.ops().Held) != 1 {
		t.Errorf("one that could not be deleted is tried again: %v", err)
	}
	f.run = answer(clean.Gone) // taken out of the Trash by hand
	if err := restore(); !errors.Is(err, ErrNotHeld) || len(f.ops().Held) != 0 {
		t.Errorf("gone: %v", err)
	}
}

func TestRestoreFindsAName(t *testing.T) {
	ctx := context.Background()
	f, found := cleanable(t)
	f.sql(`UPDATE fusha_findings SET path = path WHERE id = ?`, found["big.mkv"].ID)
	f.execute(f.plan("hold", 200, found["big.mkv"].ID), 200)
	h := f.ops().Held[0]
	name := filepath.Join(f.home, ".profile")
	put(t, name, 1)
	f.sql(`UPDATE fusha_ops SET path = ? WHERE id = ?`, name, h.ID)
	if r, err := f.PreviewRestore(ctx, h.ID); err != nil || r.To != name+" (restored 1)" {
		t.Errorf("%+v, %v", r, err)
	}
	for n := 1; n <= 100; n++ {
		put(t, fmt.Sprintf("%s (restored %d)", name, n), 1)
	}
	if _, err := f.PreviewRestore(ctx, h.ID); err == nil || !strings.Contains(err.Error(), "no free name") {
		t.Errorf("err = %v", err)
	}
	// A token whose time is up is thrown away with the next one.
	old := f.issue("x")
	f.now = f.now.Add(time.Hour)
	f.issue("y")
	if _, ok := f.grants[old]; ok {
		t.Error("the old token is kept")
	}
}
