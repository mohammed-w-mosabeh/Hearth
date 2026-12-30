package fusha

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
)

// Held is an item in the hold area.
type Held struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Until string `json:"until"`

	id    clean.ID
	trash string
}

// PastPlan is a plan that ran.
type PastPlan struct {
	ID     int64  `json:"id"`
	At     string `json:"at"`
	Status string `json:"status"`
	Freed  int64  `json:"freed"`
	Steps  []Step `json:"steps"`
}

// Ops is what the hold area page shows.
type Ops struct {
	Held []Held     `json:"held"`
	Past []PastPlan `json:"past"`
}

// ErrNotHeld is for an item that is no longer in the hold area.
var ErrNotHeld = errors.New("this item is no longer held")

const heldRows = `SELECT id, title, path, bytes, hold_until, dev, ino, born, trash_path FROM fusha_ops WHERE status = 'done' AND method = 'hold' AND `

func (s *Service) held(ctx context.Context, where string, args ...any) ([]Held, error) {
	out := []Held{}
	rows, err := s.cfg.DB.QueryContext(ctx, heldRows+where, args...) // #nosec G202 -- where is a constant of this file
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var h Held
		var dev, ino int64
		if err := rows.Scan(&h.ID, &h.Title, &h.Path, &h.Bytes, &h.Until, &dev, &ino, &h.id.Born, &h.trash); err != nil {
			return nil, err
		}
		h.id.Dev, h.id.Ino = uint64(dev), uint64(ino) // #nosec G115 -- kept bit for bit
		out = append(out, h)
	}
	return out, rows.Err()
}

// Ops lists what is held and the last plans.
func (s *Service) Ops(ctx context.Context) (Ops, error) {
	out := Ops{Past: []PastPlan{}}
	var err error
	if out.Held, err = s.held(ctx, `1 ORDER BY hold_until, id`); err != nil {
		return out, err
	}
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT id, created_at, status FROM fusha_plans WHERE status IN ('running', 'done', 'failed') ORDER BY id DESC LIMIT ?`, pastPlans)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var p PastPlan
		if err := rows.Scan(&p.ID, &p.At, &p.Status); err != nil {
			_ = rows.Close()
			return out, err
		}
		out.Past = append(out.Past, p)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return out, err
	}
	for i := range out.Past {
		p := &out.Past[i]
		plan, _, err := s.loadPlan(ctx, p.ID)
		if err != nil {
			return out, err
		}
		p.Steps = plan.Steps
		if p.Status == "running" && s.atWork.Load() != p.ID {
			p.Status = "failed" // its end could not be recorded
		}
		for _, st := range p.Steps {
			// What is held has freed nothing yet.
			if st.Status == "expired" || st.Status == "done" && st.Method != "hold" {
				p.Freed += st.Bytes
			}
		}
	}
	return out, nil
}

// heldSum is how much waits in the hold area.
func (s *Service) heldSum(ctx context.Context) (n, bytes int64, err error) {
	err = s.cfg.DB.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(bytes), 0) FROM fusha_ops WHERE status = 'done' AND method = 'hold'`).Scan(&n, &bytes)
	return n, bytes, err
}

func (s *Service) heldOne(ctx context.Context, id int64) (Held, error) {
	l, err := s.held(ctx, `id = ?`, id)
	if err != nil {
		return Held{}, err
	}
	if len(l) == 0 {
		return Held{}, ErrNotHeld
	}
	return l[0], nil
}

// RestorePreview says where an item would go back to.
type RestorePreview struct {
	Token string `json:"token"`
	To    string `json:"to"`
}

// PreviewRestore finds the item's place: its old one, or a new name next to
// it if something else is there now.
func (s *Service) PreviewRestore(ctx context.Context, id int64) (RestorePreview, error) {
	h, err := s.heldOne(ctx, id)
	if err != nil {
		return RestorePreview{}, err
	}
	to := h.Path
	ext := filepath.Ext(to)
	stem := strings.TrimSuffix(to, ext)
	if filepath.Base(stem) == "." || strings.HasSuffix(stem, "/") { // a name like .cache has no ending
		stem, ext = to, ""
	}
	for n := 1; ; n++ {
		if _, err := os.Lstat(to); errors.Is(err, os.ErrNotExist) {
			break
		}
		if n > 100 {
			return RestorePreview{}, errors.New("fusha: no free name to restore to")
		}
		to = fmt.Sprintf("%s (restored %d)%s", stem, n, ext)
	}
	return RestorePreview{Token: s.issue(restoreGrant(id, to)), To: to}, nil
}

func restoreGrant(id int64, to string) string { return fmt.Sprintf("restore %d %s", id, to) }

// Restore puts an item back where its preview said.
func (s *Service) Restore(ctx context.Context, id int64, token string) error {
	h, err := s.heldOne(ctx, id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	what := s.grants[token].what
	s.mu.Unlock()
	to, ok := strings.CutPrefix(what, restoreGrant(id, ""))
	if err := s.redeem(token, restoreGrant(id, to)); err != nil || !ok {
		return ErrToken
	}
	if !s.working.TryLock() {
		return ErrWorking
	}
	defer s.working.Unlock()
	// The page may be closed meanwhile; the item is still recorded.
	ctx = context.WithoutCancel(ctx)
	lines, err := s.work(ctx, "restore", id, clean.OpRestore, []clean.Item{{N: id, Path: to, ID: h.id, Trash: h.trash}})
	l, ok := lines[id]
	if !ok {
		return errors.Join(errors.New("fusha: nothing was restored"), err)
	}
	s.audit(ctx, "fusha.restore", to, string(l.Reason))
	switch l.Reason {
	case "":
		return s.closeOp(ctx, id, "restored")
	case clean.Gone, clean.Changed: // the owner took it out of the Trash
		return errors.Join(ErrNotHeld, s.closeOp(ctx, id, "expired"))
	case clean.Taken:
		return ErrStale
	}
	return fmt.Errorf("fusha: restore: %w: %s", l.Reason, l.Detail)
}

func (s *Service) closeOp(ctx context.Context, id int64, status string) error {
	_, err := s.cfg.DB.ExecContext(ctx, `UPDATE fusha_ops SET status = ?, trash_path = '' WHERE id = ?`, status, id)
	return err
}

// expire deletes the items whose hold has ended, and nothing else.
func (s *Service) expire(ctx context.Context) error {
	due, err := s.held(ctx, `hold_until <= ? ORDER BY id LIMIT ?`, s.cfg.Now().UTC().Format(iso), clean.MaxItems)
	if err != nil || len(due) == 0 {
		return err
	}
	if !s.working.TryLock() {
		return nil // next time
	}
	defer s.working.Unlock()
	items := make([]clean.Item, 0, len(due))
	for _, h := range due {
		items = append(items, clean.Item{N: h.ID, Path: h.Path, ID: h.id, Trash: h.trash})
	}
	lines, err := s.work(ctx, "expire", s.cfg.Now().UnixNano(), clean.OpExpire, items)
	ctx = context.WithoutCancel(ctx)
	for _, h := range due {
		l, ok := lines[h.ID]
		if !ok {
			continue
		}
		switch l.Reason {
		case "", clean.Gone, clean.Changed:
			err = errors.Join(err, s.closeOp(ctx, h.ID, "expired"))
		default: // tried again the next time
			s.cfg.Log.Warn("fusha: a held item could not be deleted", "path", h.trash, "err", l.Detail)
		}
		if l.Reason != clean.Gone && l.Reason != clean.Changed {
			s.audit(ctx, "fusha.expire", h.Path, string(l.Reason))
		}
	}
	return err
}
