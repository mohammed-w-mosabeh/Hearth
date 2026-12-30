package confhist

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
)

// history is the broker's side over a world: its units run here, and the
// check says what the test wants.
func (w *world) history(verdict *Checked) (*History, *[]string) {
	var units []string
	h := &History{Store: w.Store, Etc: w.etc, Log: slog.New(slog.DiscardHandler)}
	h.Start = func(ctx context.Context, unit string) error {
		units = append(units, unit)
		switch unit {
		case SnapshotUnit:
			w.snap()
		case CheckUnit:
			var p Plan
			if err := w.Store.get(planFile, &p); err != nil {
				return err
			}
			verdict.Hash = p.Hash
			return w.Store.put(checkedFile, verdict)
		case UndoUnit:
			return w.Store.RunUndo(ctx, w.etc)
		}
		return nil
	}
	return h, &units
}

func (w *world) call(h *History, method string, params any) (json.RawMessage, error) {
	w.t.Helper()
	i := slices.IndexFunc(h.Methods(), func(m broker.Method) bool { return m.Name == method })
	if i < 0 {
		w.t.Fatal("no method " + method)
	}
	m := h.Methods()[i]
	p, err := json.Marshal(params)
	if err != nil {
		w.t.Fatal(err)
	}
	if m.Check != nil {
		if err := m.Check(context.Background(), p); err != nil {
			return nil, err
		}
	}
	v, err := m.Handle(context.Background(), broker.Caller{}, p)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		w.t.Fatal(err)
	}
	return b, nil
}

func code(err error) int {
	var be *broker.Error
	if errors.As(err, &be) {
		return be.Code
	}
	return 0
}

func TestBrokerUndo(t *testing.T) {
	w := newWorld(t)
	w.write("a.conf", "before\n", 0o644)
	w.snap()
	w.write("a.conf", "after\n", 0o644)
	s := w.snap()
	r := Request{Snapshot: s.ID, Side: "old", Entries: []string{entryID("a.conf")}}
	h, units := w.history(&Checked{OK: false, Results: []CheckResult{{Name: "nginx -t", Output: []string{"no"}}}})
	hash := func() string {
		b, err := w.call(h, "config.history.read", ReadParams{View: "undo", Snapshot: r.Snapshot, Entries: r.Entries, Side: r.Side})
		var p Preview
		if err != nil || json.Unmarshal(b, &p) != nil || len(p.Steps) != 1 {
			t.Fatal(string(b), err)
		}
		return p.Hash
	}
	text := func() string { b, _ := os.ReadFile(filepath.Join(w.etc, "a.conf")); return string(b) }

	// Another preview's hash is refused before anything is prepared.
	if _, err := w.call(h, "config.undo", UndoParams{Request: r, Hash: strings.Repeat("0", 64)}); code(err) != int(broker.CodeConflict) {
		t.Errorf("%v", err)
	}
	// That, and a snapshot or an entry that is gone, before the password.
	for name, params := range map[string]any{"config.undo": UndoParams{Request: r, Hash: strings.Repeat("0", 64)}, "config.undo of a gone one": UndoParams{Request: Request{Snapshot: "20200101T000000.000", Entries: r.Entries, Side: r.Side}, Hash: strings.Repeat("0", 64)},
		"config.merge": map[string]string{"entry": "0123456789abcdef", "keep": HoldsMine, "hash": strings.Repeat("0", 64)}} {
		ms := h.Methods()
		m := ms[slices.IndexFunc(ms, func(m broker.Method) bool { return m.Name == strings.TrimSuffix(name, " of a gone one") })]
		p, _ := json.Marshal(params)
		if c := code(m.Check(context.Background(), p)); !m.ConflictFirst || c != int(broker.CodeConflict) && c != int(broker.CodeNotFound) {
			t.Errorf("%s: %d", name, c)
		}
	}
	// A failed check writes nothing.
	b, err := w.call(h, "config.undo", UndoParams{Request: r, Hash: hash()})
	if err != nil || strings.Contains(string(b), "outcome") || !strings.Contains(string(b), "nginx -t") || text() != "after\n" {
		t.Errorf("%s %v %q", b, err, text())
	}
	if slices.Contains(*units, UndoUnit) {
		t.Error("the undo unit ran after a failed check")
	}
	// The file changes after the preview: refused.
	old := hash()
	w.write("a.conf", "third\n", 0o644)
	if _, err := w.call(h, "config.undo", UndoParams{Request: r, Hash: old}); code(err) != int(broker.CodeConflict) || text() != "third\n" {
		t.Errorf("%v %q", err, text())
	}
	// A passed check: saved first, written, recorded as Hearth's.
	h, units = w.history(&Checked{OK: true, Results: []CheckResult{}})
	*units = nil
	b, err = w.call(h, "config.undo", UndoParams{Request: r, Hash: hash()})
	if err != nil || text() != "before\n" || !strings.Contains(string(b), `"done":["a.conf"]`) {
		t.Fatalf("%s %v %q", b, err, text())
	}
	if !slices.Equal(*units, []string{SnapshotUnit, CheckUnit, UndoUnit, SnapshotUnit}) {
		t.Error(*units)
	}
	if l, _ := filepath.Glob(filepath.Join(w.Store.Dir, "undo.*")); len(l) != 0 {
		t.Error("left behind:", l)
	}
	if win := w.Store.Windows(w.now.AddDate(-1, 0, 0)); len(win) != 1 || win[0].Method != "config.undo" {
		t.Errorf("%+v", win)
	}
}

func TestBrokerParams(t *testing.T) {
	w := newWorld(t)
	h, units := w.history(&Checked{OK: true})
	e := entryID("a")
	hash := strings.Repeat("a", 64)
	id := "20261223T100000.000"
	for name, list := range map[string][]string{
		"config.snapshot":     {`{"x":1}`, `[]`},
		"config.history.read": {`{}`, `{"view":"x"}`, `{"view":"status","path":"/etc/shadow"}`, `{"view":"snapshot","snapshot":"../../x"}`, `{"view":"merges","entry":"/etc/passwd"}`, `{"view":"timeline","page":-1}`},
		"config.search":       {`{}`, `{"text":"a"}`, `{"text":"` + strings.Repeat("a", 201) + `"}`, `{"text":"a\nb"}`},
		"config.undo": {`{}`, `{"snapshot":"` + id + `","entries":[],"side":"old","hash":"` + hash + `"}`, `{"snapshot":"` + id + `","entries":["` + e + `"],"side":"up","hash":"` + hash + `"}`,
			`{"snapshot":"` + id + `","entries":["` + e + `"],"side":"old","hash":"x"}`, `{"snapshot":"` + id + `","entries":["passwd"],"side":"old","hash":"` + hash + `"}`,
			`{"snapshot":"` + id + `","entries":["` + e + `"],"side":"old","hash":"` + hash + `","content":"x"}`, `{"snapshot":"` + id + `","entries":["` + strings.Repeat(e+`","`, 500) + e + `"],"side":"old","hash":"` + hash + `"}`},
		"config.merge": {`{}`, `{"entry":"` + e + `","keep":"both","hash":"` + hash + `"}`, `{"entry":"../x","keep":"mine","hash":"` + hash + `"}`},
	} {
		for _, p := range list {
			if _, err := w.call(h, name, json.RawMessage(p)); code(err) != int(broker.CodeBadParams) {
				t.Errorf("%s %.80s: %v", name, p, err)
			}
		}
	}
	if len(*units) != 0 {
		t.Error("a unit ran:", *units)
	}
	for _, m := range h.Methods() {
		writes := m.Name == "config.undo" || m.Name == "config.merge"
		if m.Privileged != writes || (writes && m.Action != ActionUndo) {
			t.Errorf("%s: privileged %v, action %q", m.Name, m.Privileged, m.Action)
		}
	}
}

func TestWatch(t *testing.T) {
	w := newWorld(t)
	w.write("a", "1", 0o644)
	h, units := w.history(nil)
	var list []broker.Method
	for _, n := range append([]string{"other"}, etcWriters...) {
		list = append(list, broker.Method{Name: n, Handle: func(context.Context, broker.Caller, json.RawMessage) (any, error) { return n, nil }})
	}
	if _, err := h.Watch(list[:len(list)-1]); err == nil {
		t.Error("a missing method went unseen")
	}
	out, err := h.Watch(list)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range out {
		*units = nil
		if v, err := m.Handle(context.Background(), broker.Caller{}, nil); v != m.Name || err != nil {
			t.Errorf("%s: %v %v", m.Name, v, err)
		}
		if want := m.Name != "other"; (len(*units) == 2) != want {
			t.Errorf("%s: %v", m.Name, *units)
		}
	}
}
