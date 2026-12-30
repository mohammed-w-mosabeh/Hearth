package confhist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
)

// ActionUndo is the polkit action for writing /etc back: auth_admin with no
// keep.
const ActionUndo = "org.hearth.config.undo"

// The units, each with only the rights its job needs. The broker itself can
// neither read everything in /etc nor write there.
const (
	SnapshotUnit = "hearth-config-snapshot.service"
	CheckUnit    = "hearth-config-check.service"
	UndoUnit     = "hearth-config-undo.service"
)

// History is the broker's side: it reads the store and starts the units.
type History struct {
	Store *Store
	Dpkg  Dpkg
	Etc   string
	// Start runs one of the units to its end.
	Start func(ctx context.Context, unit string) error
	Log   *slog.Logger

	mu   sync.Mutex // one unit at a time
	last time.Time  // of the last snapshot unit
}

// etcWriters are the broker's methods that write below /etc.
var etcWriters = []string{
	"lynis.schedule", "stack.backup.schedule", "stack.remove", "unit.override", "unit.disable",
	"ufw.rule", "ufw.set", "pkg.purge", "leftovers.archive", "leftovers.restore",
	"sched.save", "sched.delete", "sched.pause", "restore.rollback",
}

// Watch puts a snapshot before and after each method that writes to /etc and
// records when it ran, so its changes are known as Hearth's. A snapshot that
// fails holds up nothing: the hourly pass finds the change too.
//
// A name that no method has is a mistake that would go unseen, so it is an
// error and the broker does not start.
func (h *History) Watch(methods []broker.Method) ([]broker.Method, error) {
	out := slices.Clone(methods)
	for _, name := range etcWriters {
		if !slices.ContainsFunc(out, func(m broker.Method) bool { return m.Name == name && m.Handle != nil }) {
			return nil, errors.New("config history: no method " + name)
		}
	}
	for i := range out {
		if !slices.Contains(etcWriters, out[i].Name) {
			continue
		}
		name, run := out[i].Name, out[i].Handle
		if out[i].Timeout > 0 {
			out[i].Timeout += time.Minute
		}
		out[i].Handle = func(ctx context.Context, c broker.Caller, p json.RawMessage) (any, error) {
			h.Take(ctx, "before "+name)
			from := time.Now()
			res, err := run(ctx, c, p)
			if werr := h.Store.Record(Window{Method: name, From: from.UnixMilli(), To: time.Now().UnixMilli()}); werr != nil {
				h.Log.Warn("config history: the window was not recorded", "err", werr.Error())
			}
			h.Take(context.WithoutCancel(ctx), "after "+name)
			return res, err
		}
	}
	return out, nil
}

// Take asks for a snapshot now. That it fails is logged and holds up nothing.
func (h *History) Take(ctx context.Context, when string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := h.Start(ctx, SnapshotUnit); err != nil {
		h.Log.Warn("config history: no snapshot", "when", when, "err", err.Error())
	}
}

// ReadParams are config.history.read's params. Which ones count depends on
// the view.
type ReadParams struct {
	View     string   `json:"view"`
	Snapshot string   `json:"snapshot,omitempty"`
	To       string   `json:"to,omitempty"`
	Entry    string   `json:"entry,omitempty"`
	Entries  []string `json:"entries,omitempty"`
	Side     string   `json:"side,omitempty"`
	Keep     string   `json:"keep,omitempty"`
	Page     int      `json:"page,omitempty"`
}

// SearchParams are config.search's params.
type SearchParams struct {
	Text string `json:"text"`
}

// UndoParams are config.undo's params.
type UndoParams struct {
	Request
	Hash string `json:"hash"`
}

// MergeParams are config.merge's params.
type MergeParams struct {
	Entry string `json:"entry"` // of the waiting file
	Keep  string `json:"keep"`  // mine or package
	Hash  string `json:"hash"`
}

// UndoResult is what an undo or a merge did, or why it was refused.
type UndoResult struct {
	Checked Checked  `json:"checked"`
	Outcome *Outcome `json:"outcome,omitempty"` // nil: a check refused it
}

func parse(p json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(p))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.More() {
		return broker.Errorf(broker.CodeBadParams, "bad params")
	}
	return nil
}

func bad(err error) error { return broker.Errorf(broker.CodeBadParams, "%s", err.Error()) }

// Check refuses a view that misses what it needs.
func (v ReadParams) Check() error {
	id := v.Snapshot == "" || ValidID(v.Snapshot)
	if !id || (v.To != "" && !ValidID(v.To)) || (v.Entry != "" && !ValidEntry(v.Entry)) || v.Page < 0 || v.Page > 1000 {
		return errors.New("not an ID of the history")
	}
	need := func(ok bool) error {
		if !ok {
			return errors.New("the view misses an ID")
		}
		return nil
	}
	switch v.View {
	case "status", "timeline", "mine", "merges":
		return nil
	case "snapshot":
		return need(v.Snapshot != "")
	case "change":
		return need(v.Snapshot != "" && v.Entry != "")
	case "compare":
		return need(v.Snapshot != "" && v.To != "" && v.Entry != "")
	case "versions", "shipped", "merge":
		return need(v.Entry != "")
	case "undo":
		return (Request{Snapshot: v.Snapshot, Entries: v.Entries, Side: v.Side}).Check()
	case "merge-plan":
		return need(v.Entry != "" && (v.Keep == HoldsMine || v.Keep == HoldsPackage))
	}
	return errors.New("unknown view")
}

func (h *History) read(ctx context.Context, v ReadParams) (any, error) {
	s := h.Store
	preview := func(p *Plan, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		return s.Preview(p)
	}
	switch v.View {
	case "status":
		return s.Status()
	case "timeline":
		return s.Timeline(v.Snapshot)
	case "snapshot":
		return s.List(v.Snapshot, v.Page)
	case "change":
		return s.Change(v.Snapshot, v.Entry)
	case "compare":
		return s.Compare(v.Entry, v.Snapshot, v.To)
	case "versions":
		return s.Versions(ctx, v.Entry)
	case "mine":
		return s.Mine(h.Dpkg)
	case "merges", "merge":
		return s.Merges(h.Dpkg, v.Entry)
	case "shipped":
		return s.Shipped(h.Dpkg, v.Entry)
	case "undo":
		return preview(s.PlanUndo(Request{Snapshot: v.Snapshot, Entries: v.Entries, Side: v.Side}))
	}
	return preview(s.PlanMerge(v.Entry, v.Keep))
}

// answer turns the store's own errors into the broker's.
func answer(v any, err error) (any, error) {
	switch {
	case err == nil:
		return v, nil
	case errors.Is(err, ErrNone):
		return nil, broker.Errorf(broker.CodeNotFound, "it is no longer in the history")
	case errors.Is(err, ErrChanged):
		return nil, broker.Errorf(broker.CodeConflict, "%s", err.Error())
	}
	var be *broker.Error
	if errors.As(err, &be) {
		return nil, be
	}
	return nil, broker.Errorf(broker.CodeFailed, "%s", err.Error())
}

// still refuses a plan that is not the one that was shown, before a password
// is asked; write looks again.
func still(hash string, plan func() (*Plan, error)) error {
	p, err := plan()
	if err == nil && p.Hash != hash {
		err = ErrChanged
	}
	_, err = answer(nil, err)
	return err
}

// snapshotEvery holds back a page that asks too often.
const snapshotEvery = 5 * time.Second

// Methods are the broker's methods for the config history (SECURITY S29).
func (h *History) Methods() []broker.Method {
	undoParams := func(p json.RawMessage) (UndoParams, error) {
		var v UndoParams
		if err := parse(p, &v); err != nil {
			return v, err
		}
		if err := v.Check(); err != nil {
			return v, bad(err)
		}
		if !ValidHash(v.Hash) {
			return v, bad(errors.New("hash is not a preview's hash"))
		}
		return v, nil
	}
	mergeParams := func(p json.RawMessage) (MergeParams, error) {
		var v MergeParams
		if err := parse(p, &v); err != nil {
			return v, err
		}
		if !ValidEntry(v.Entry) || (v.Keep != HoldsMine && v.Keep != HoldsPackage) || !ValidHash(v.Hash) {
			return v, bad(errors.New("not an entry, a choice and a preview's hash"))
		}
		return v, nil
	}
	return []broker.Method{{
		Name: "config.snapshot", Timeout: 2 * time.Minute,
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			if len(p) > 0 && string(p) != "null" && string(p) != "{}" {
				return nil, broker.Errorf(broker.CodeBadParams, "this method takes no params")
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if time.Since(h.last) >= snapshotEvery {
				if err := h.Start(ctx, SnapshotUnit); err != nil {
					return nil, err
				}
				h.last = time.Now()
			}
			return answer(h.Store.Status())
		},
	}, {
		Name: "config.history.read", Timeout: time.Minute,
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			var v ReadParams
			if err := parse(p, &v); err != nil {
				return nil, err
			}
			if err := v.Check(); err != nil {
				return nil, bad(err)
			}
			return answer(h.read(ctx, v))
		},
	}, {
		Name: "config.search", Timeout: 20 * time.Second,
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			var v SearchParams
			if err := parse(p, &v); err != nil {
				return nil, err
			}
			if err := CheckQuery(v.Text); err != nil {
				return nil, bad(err)
			}
			ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			return answer(h.Store.Search(ctx, v.Text))
		},
		// What someone looks for is not for a log, not even as a hash.
		Redact: func(json.RawMessage) json.RawMessage { return nil },
	}, {
		Name: "config.undo", Privileged: true, ConflictFirst: true, Action: ActionUndo, Timeout: 6 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error {
			v, err := undoParams(p)
			if err != nil {
				return err
			}
			return still(v.Hash, func() (*Plan, error) { return h.Store.PlanUndo(v.Request) })
		},
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			v, err := undoParams(p)
			if err != nil {
				return nil, err
			}
			return answer(h.write(ctx, "config.undo", v.Hash, func() (*Plan, error) { return h.Store.PlanUndo(v.Request) }))
		},
	}, {
		Name: "config.merge", Privileged: true, ConflictFirst: true, Action: ActionUndo, Timeout: 6 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error {
			v, err := mergeParams(p)
			if err != nil {
				return err
			}
			return still(v.Hash, func() (*Plan, error) { return h.Store.PlanMerge(v.Entry, v.Keep) })
		},
		Handle: func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			v, err := mergeParams(p)
			if err != nil {
				return nil, err
			}
			return answer(h.write(ctx, "config.merge", v.Hash, func() (*Plan, error) { return h.Store.PlanMerge(v.Entry, v.Keep) }))
		},
	}}
}

// write saves the state there is, makes the plan again from it, has it
// checked and carries it out. The plan must be the one that was shown.
func (h *History) write(ctx context.Context, method, hash string, plan func() (*Plan, error)) (*UndoResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.Start(ctx, SnapshotUnit); err != nil {
		return nil, errors.New("the state there is now could not be saved first, so nothing was changed")
	}
	p, err := plan()
	if err != nil {
		return nil, err
	}
	if p.Hash == "" || p.Hash != hash {
		return nil, ErrChanged
	}
	if len(p.Steps) == 0 {
		return nil, errors.New("there is nothing to put back")
	}
	if err := h.Store.Prepare(p); err != nil {
		return nil, err
	}
	defer h.Store.Forget()
	if err := h.Start(ctx, CheckUnit); err != nil {
		return nil, err
	}
	c, err := h.Store.Verdict()
	if err != nil {
		return nil, err
	}
	if c.Hash != hash {
		return nil, errors.New("the check looked at something else")
	}
	if !c.OK {
		return &UndoResult{Checked: *c}, nil
	}
	from := time.Now()
	err = h.Start(ctx, UndoUnit)
	werr := h.Store.Record(Window{Method: method, From: from.UnixMilli(), To: time.Now().UnixMilli()})
	if err != nil {
		return nil, err
	}
	out, err := h.Store.Outcome()
	if err != nil {
		return nil, err
	}
	if len(out.Done) == 0 && len(out.Failed) == 1 && out.Failed[0].Path == "" {
		return nil, ErrChanged
	}
	if serr := h.Start(context.WithoutCancel(ctx), SnapshotUnit); serr != nil || werr != nil {
		h.Log.Warn("config history: the undo is done, but not recorded yet")
	}
	return &UndoResult{Checked: *c, Outcome: out}, nil
}
