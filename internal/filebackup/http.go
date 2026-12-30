package filebackup

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/mohammed-w-mosabeh/hearth/internal/actions"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

// Wish is a backup as the page sends it. Keys and Password are only ever
// sent to hearthd, never back.
type Wish struct {
	Plan Plan        `json:"plan"`
	Keys restic.Keys `json:"keys"` // empty: those that are kept already
	// Password opens a repository that is there already, "" for a new one.
	Password string `json:"password"`
}

var (
	errKeys  = errors.New("the target needs its keys")
	errMany  = errors.New("there are too many backups")
	errTail  = errors.New("this is not the end of the password")
	errReady = errors.New("the backup is not set up yet")
)

func isDir(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }

// Save adds or changes a backup and keeps its secrets apart.
func (s *Service) Save(ctx context.Context, w Wish) (string, error) {
	p := w.Plan
	if p.Skip == nil {
		p.Skip = []string{}
	}
	if err := p.check(); err != nil {
		return "", err
	}
	if !validKey(w.Keys.ID) || !validKey(w.Keys.Secret) || !validKey(w.Password) || w.Password != "" && len(w.Password) < 4 {
		return "", errBad
	}
	for _, f := range p.Folders {
		if !isDir(f) {
			return "", coded{Code: codeSource, Detail: f}
		}
	}
	all, err := s.all(ctx)
	if err != nil {
		return "", err
	}
	b := &Backup{Host: s.cfg.Host, MadeAt: s.cfg.Now().UnixMilli()}
	if p.ID == "" {
		if len(all) >= maxPlans {
			return "", errMany
		}
		p.ID = newID()
	} else if b, err = s.one(ctx, p.ID); err != nil {
		return "", err
	} else if j := s.running(); j != nil && j.Backup == p.ID {
		return "", errBusy
	}
	e, had, err := s.cfg.Keys.Get(p.ID)
	if err != nil {
		return "", err
	}
	before := e
	whose := p.Target.Whose()
	if e.For != whose {
		e.Target, e.For = restic.Keys{}, whose
	}
	if w.Keys != (restic.Keys{}) {
		e.Target = w.Keys
	}
	if p.Target.NeedsKeys() && (e.Target.ID == "" || e.Target.Secret == "") {
		return "", errKeys
	}
	if w.Password != "" {
		e.Password = w.Password
	}
	if e.Password == "" {
		e.Password = restic.NewPassword()
	}
	if !had || e != before {
		if err := s.cfg.Keys.Put(p.ID, &e); err != nil {
			return "", err
		}
	}
	// The kit says where the backup is and what opens it.
	if p.Target != b.Target || e.Password != before.Password {
		b.ReadyAt, b.KitAt, b.KitWhere = 0, 0, ""
	}
	if !reflect.DeepEqual(p.Folders, b.Folders) || !reflect.DeepEqual(p.Skip, b.Skip) || p.LeaveOut != b.LeaveOut {
		_ = os.Remove(s.lookFile(p.ID))
	}
	b.Plan = p
	if err := s.put(ctx, b); err != nil {
		return "", err
	}
	s.audit(ctx, "backup.save", b)
	s.cfg.Changed()
	s.poke()
	return p.ID, nil
}

func (s *Service) audit(ctx context.Context, what string, b *Backup) {
	if err := s.cfg.DB.Audit(ctx, store.AuditEntry{Origin: store.OriginLocal, UID: os.Getuid(), Action: what, Target: b.ID,
		Params: map[string]any{"name": b.Name, "folders": b.Folders, "target": b.Target.Kind + " " + b.Target.Describe(), "when": b.When}, Result: "ok"}); err != nil {
		s.cfg.Log.Error("backups: audit", "err", err)
	}
}

// Kit returns a backup's recovery kit.
func (s *Service) Kit(ctx context.Context, id string) (*Kit, error) {
	b, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.ReadyAt == 0 {
		return nil, errReady
	}
	e, _, err := s.cfg.Keys.Get(id)
	if err != nil {
		return nil, err
	}
	s.audit(ctx, "backup.kit", b)
	return kitOf(b.Plan, b.Host, e.Password, s.cfg.Now())
}

// Confirm takes the end of the password as a sign that the kit is saved, and
// where the user says it is.
func (s *Service) Confirm(ctx context.Context, id, tail, where string) error {
	if !slices.Contains([]string{"paper", "elsewhere", "here"}, where) {
		return errBad
	}
	b, err := s.one(ctx, id)
	if err != nil {
		return err
	}
	if b.ReadyAt == 0 {
		return errReady
	}
	e, _, err := s.cfg.Keys.Get(id)
	if err != nil {
		return err
	}
	if !restic.SameTail(e.Password, tail) {
		return errTail
	}
	b.KitAt, b.KitWhere = s.cfg.Now().UnixMilli(), where
	if err := s.put(ctx, b); err != nil {
		return err
	}
	s.audit(ctx, "backup.kit.saved", b)
	s.cfg.Changed()
	s.poke()
	return nil
}

// Attention is what Home shows: the worst trouble of each backup.
type Attention struct {
	Items []AttentionItem `json:"items"`
}

// AttentionItem is one backup in trouble.
type AttentionItem struct {
	Backup string `json:"backup"`
	Name   string `json:"name"`
	Trouble
}

// Attention asks for no disk and no network.
func (s *Service) Attention(ctx context.Context) (*Attention, error) {
	l, err := s.all(ctx)
	if err != nil {
		return nil, err
	}
	out := &Attention{Items: []AttentionItem{}}
	for i := range l {
		t := l[i].troubles(s.cfg.Now(), s.kitsOf(l[i].ID))
		if len(t) == 0 {
			continue
		}
		worst := t[0]
		for _, x := range t {
			if x.Severity == "crit" {
				worst = x
				break
			}
		}
		out.Items = append(out.Items, AttentionItem{Backup: l[i].ID, Name: l[i].Name, Trouble: worst})
	}
	if s.cfg.Also != nil {
		out.Items = append(out.Items, s.cfg.Also()...)
	}
	return out, nil
}

// Register adds the routes.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	id := func(r *http.Request) string { return r.PathValue("id") }
	done := map[string]bool{"ok": true}
	mux.HandleFunc("GET /api/v1/backups", s.reply(func(r *http.Request) (any, error) { return s.View(r.Context()) }))
	mux.HandleFunc("GET /api/v1/backups/attention", s.reply(func(r *http.Request) (any, error) { return s.Attention(r.Context()) }))
	mux.HandleFunc("GET /api/v1/backups/disks", s.reply(func(r *http.Request) (any, error) { return s.disks(r.Context()), nil }))
	mux.HandleFunc("GET /api/v1/backups/remotes", s.reply(func(r *http.Request) (any, error) {
		if !exists(s.cfg.Rclone) {
			return []string{}, nil
		}
		return s.cfg.Remotes(r.Context())
	}))
	mux.HandleFunc("POST /api/v1/backups", s.reply(func(r *http.Request) (any, error) {
		var w Wish
		if err := body(r, &w); err != nil {
			return nil, err
		}
		id, err := s.Save(r.Context(), w)
		return map[string]string{"id": id}, err
	}))
	// Measures what a plan that is not saved yet would hold.
	mux.HandleFunc("POST /api/v1/backups/look", s.reply(func(r *http.Request) (any, error) {
		var p Plan
		if err := body(r, &p); err != nil {
			return nil, err
		}
		// Where it goes does not matter yet.
		p.Name, p.Target, p.When = "look", restic.Target{Kind: restic.SFTP, Host: "localhost", User: "u", Path: "p"}, ByHand
		if err := p.check(); err != nil {
			return nil, err
		}
		return done, s.begin(r.Context(), &Backup{Plan: p, Host: s.cfg.Host}, DoLook)
	}))
	mux.HandleFunc("GET /api/v1/backups/ended/{do}", s.reply(func(r *http.Request) (any, error) {
		j, ok := s.ended(r.URL.Query().Get("backup"), r.PathValue("do"))
		if !ok {
			return map[string]any{}, nil
		}
		return j, nil
	}))
	mux.HandleFunc("GET /api/v1/backups/plans/{id}/look", s.reply(func(r *http.Request) (any, error) {
		if !planRe.MatchString(id(r)) {
			return nil, errGone
		}
		var l Look
		if proof.ReadJSON(s.lookFile(id(r)), &l) != nil {
			return map[string]any{}, nil
		}
		return l, nil
	}))
	for _, do := range []string{DoPlace, DoInit} {
		mux.HandleFunc("POST /api/v1/backups/plans/{id}/"+do, s.reply(func(r *http.Request) (any, error) {
			b, err := s.one(r.Context(), id(r))
			if err != nil {
				return nil, err
			}
			return done, s.begin(r.Context(), b, do)
		}))
	}
	// What is stored: a job each, since restic has to open the repository.
	for _, do := range []string{DoRuns, DoList, DoFind, DoPeek, DoSize} {
		mux.HandleFunc("POST /api/v1/backups/plans/{id}/"+do, s.reply(func(r *http.Request) (any, error) {
			var a Ask
			if err := body(r, &a); err != nil {
				return nil, err
			}
			a.Dir, a.Keep = "", false // not for the page to say
			if do == DoSize && !a.Place && a.To == "" {
				a.To = s.cfg.Home
			}
			if err := a.check(do); err != nil {
				return nil, err
			}
			b, err := s.one(r.Context(), id(r))
			if err != nil {
				return nil, err
			}
			if b.ReadyAt == 0 {
				return nil, errReady
			}
			return done, s.begin(r.Context(), b, do, func(q *Request) { q.Ask = a })
		}))
	}
	// A POST, since it shows the password: no link and no picture can ask.
	mux.HandleFunc("POST /api/v1/backups/plans/{id}/kit", s.reply(func(r *http.Request) (any, error) { return s.Kit(r.Context(), id(r)) }))
	mux.HandleFunc("POST /api/v1/backups/plans/{id}/kit/saved", s.reply(func(r *http.Request) (any, error) {
		var v struct {
			Tail  string `json:"tail"`
			Where string `json:"where"`
		}
		if err := body(r, &v); err != nil {
			return nil, err
		}
		return done, s.Confirm(r.Context(), id(r), v.Tail, v.Where)
	}))
}

func body(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 128<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.More() {
		return errBad
	}
	return nil
}

func (s *Service) reply(do func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := do(r)
		status := http.StatusOK
		if err != nil {
			var code string
			status, code = failure(err)
			if status == http.StatusInternalServerError {
				s.cfg.Log.Warn("backups: request failed", "path", r.Pattern, "err", err)
			}
			v = map[string]string{"error": code, "code": code} // the page has the words
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
}

func failure(err error) (int, string) {
	var t restic.ErrTarget
	var c coded
	var r *restic.Error
	switch {
	case errors.As(err, &t):
		return http.StatusBadRequest, "target_" + string(t)
	case errors.Is(err, errBad):
		return http.StatusBadRequest, "bad"
	case errors.Is(err, errKeys):
		return http.StatusBadRequest, "keys"
	case errors.Is(err, errInside):
		return http.StatusConflict, codeInside
	case errors.Is(err, errGone):
		return http.StatusNotFound, "gone"
	case errors.Is(err, errBusy):
		return http.StatusConflict, "busy"
	case errors.Is(err, errTail):
		return http.StatusConflict, "tail"
	case errors.Is(err, errReady):
		return http.StatusConflict, "not_ready"
	case errors.Is(err, errMany):
		return http.StatusConflict, "many"
	case errors.Is(err, errNoJob):
		return http.StatusConflict, "none"
	case errors.As(err, &c):
		return http.StatusConflict, c.Code
	case errors.As(err, &r):
		return http.StatusConflict, string(r.Code)
	}
	return http.StatusInternalServerError, "failed"
}

// RegisterActions adds what the page may do with a backup. The target is its
// ID.
func (s *Service) RegisterActions(reg *actions.Registry) {
	valid := func(r actions.Request) error {
		if !planRe.MatchString(r.Target) || len(r.Params) > 0 {
			return errBad
		}
		return nil
	}
	s.registerRestore(reg)
	find := func(ctx context.Context, r actions.Request) (*Backup, actions.Plan, error) {
		b, err := s.one(ctx, r.Target)
		if err != nil {
			return nil, actions.Plan{}, refusal(err)
		}
		return b, actions.Plan{Items: []actions.Item{{ID: b.ID, Name: b.Name, Detail: b.Target.Describe()}}, Blocked: []actions.Blocked{}}, nil
	}
	ok := actions.Result{Done: 1, Failed: []actions.Blocked{}, Blocked: []actions.Blocked{}}
	add := func(name string, risk actions.Risk, summary, confirm string, run func(ctx context.Context, b *Backup) error) {
		reg.Register(actions.Action{Kind: "backup", Name: name, Risk: risk, Authority: actions.AuthorityNone, Validate: valid,
			Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
				_, p, err := find(ctx, r)
				p.Summary, p.Confirm = summary, confirm
				return p, err
			},
			Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
				b, _, err := find(ctx, r)
				if err != nil {
					return actions.Result{}, err
				}
				if err := run(ctx, b); err != nil {
					return actions.Result{}, refusal(err)
				}
				return ok, nil
			}})
	}
	add("run", actions.Safe, "back up now", "", func(ctx context.Context, b *Backup) error {
		if !b.ready() {
			return errReady
		}
		return s.begin(ctx, b, DoRun)
	})
	add("test", actions.Safe, "test this backup now", "", func(ctx context.Context, b *Backup) error {
		due := b.tests(s.cfg.Now(), true)
		if len(due) == 0 {
			return errReady
		}
		return s.begin(ctx, b, DoTest, func(r *Request) { r.Tests = due })
	})
	add("mend", actions.Destructive, "drop what is damaged at the target, store it again from this machine, and take files that cannot be saved out of the old runs", "", func(ctx context.Context, b *Backup) error {
		if !b.ready() {
			return errReady
		}
		if b.Tests.Broken() == nil {
			return errNoJob
		}
		return s.begin(ctx, b, DoRun, func(r *Request) { r.Mend, r.Packs = true, b.Tests.Packs() })
	})
	add("stop", actions.Safe, "stop the running backup", "", func(_ context.Context, b *Backup) error {
		if j := s.running(); j == nil || j.Backup != b.ID {
			return errNoJob
		}
		return s.Stop()
	})
	add("clear", actions.Safe, "the changes were wanted: delete old runs again as set", "", func(ctx context.Context, b *Backup) error {
		b.Cleared = s.cfg.Now().UnixMilli()
		return s.put(ctx, b)
	})
	add("forget", actions.Destructive, "forget this backup and its password on this machine; what is stored at the target stays", "FORGET", func(ctx context.Context, b *Backup) error {
		if j := s.running(); j != nil && j.Backup == b.ID {
			return errBusy
		}
		if err := s.cfg.DB.DeleteFileBackup(ctx, b.ID); err != nil {
			return err
		}
		_ = os.Remove(s.lookFile(b.ID))
		_ = os.Remove(sampleFile(s.cfg.Dir, b.ID))
		_ = os.Remove(filepath.Join(s.cfg.Canary, b.ID+".txt"))
		return s.cfg.Keys.Put(b.ID, nil)
	})
}

const errAsk = "ask" // the page has to measure again

// asked is a restore that was measured. Its paths never come with the action.
func (s *Service) asked(b, id string) (Ask, *Size, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.asks[id]
	j := s.last[b+" "+DoSize]
	if !ok || j.Sized != id || j.Answer == nil || j.Answer.Size == nil {
		return Ask{}, nil, coded{Code: errAsk, Detail: ""}
	}
	return a, j.Answer.Size, nil
}

// registerRestore adds backup/restore and backup/replace, which carry out a
// restore that was measured, and backup/rehearse.
func (s *Service) registerRestore(reg *actions.Registry) {
	only := func(names ...string) func(actions.Request) error {
		return func(r actions.Request) error {
			if !planRe.MatchString(r.Target) {
				return errBad
			}
			for k, v := range r.Params {
				if !slices.Contains(names, k) || k == "ask" && !planRe.MatchString(v) || k == "to" && !cleanDir(v) || k == "keep" && v != "true" {
					return errBad
				}
			}
			return nil
		}
	}
	ok := actions.Result{Done: 1, Failed: []actions.Blocked{}, Blocked: []actions.Blocked{}}
	for _, v := range []struct {
		name, summary, confirm string
		risk                   actions.Risk
		place                  bool
	}{
		{"restore", "restore into a new folder", "", actions.Safe, false},
		{"replace", "put files of an earlier run in place of those that are there; those go to the trash", "RESTORE", actions.Destructive, true},
	} {
		find := func(ctx context.Context, r actions.Request) (*Backup, Ask, *Size, error) {
			b, err := s.one(ctx, r.Target)
			if err != nil {
				return nil, Ask{}, nil, err
			}
			a, size, err := s.asked(b.ID, r.Params["ask"])
			if err == nil && a.Place != v.place {
				err = errBad
			}
			return b, a, size, err
		}
		reg.Register(actions.Action{Kind: "backup", Name: v.name, Risk: v.risk, Authority: actions.AuthorityNone, Validate: only("ask"),
			Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
				_, a, _, err := find(ctx, r)
				if err != nil {
					return actions.Plan{}, refusal(err)
				}
				p := actions.Plan{Summary: v.summary, Confirm: v.confirm, Items: []actions.Item{}, Blocked: []actions.Blocked{}}
				for _, f := range a.Paths {
					p.Items = append(p.Items, actions.Item{ID: f, Name: f})
				}
				return p, nil
			},
			Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
				b, a, _, err := find(ctx, r)
				if err == nil && !v.place {
					a.Dir, err = newDir(a.To, "Restored", stamp(cmp.Or(a.Time, s.cfg.Now().UnixMilli())))
				}
				if err == nil {
					err = s.begin(ctx, b, DoRestore, func(q *Request) { q.Ask = a })
				}
				if err != nil {
					return actions.Result{}, refusal(err)
				}
				return ok, nil
			}})
	}
	reg.Register(actions.Action{Kind: "backup", Name: "rehearse", Risk: actions.Safe, Authority: actions.AuthorityNone, Validate: only("to", "keep"),
		Plan: func(ctx context.Context, r actions.Request) (actions.Plan, error) {
			b, err := s.one(ctx, r.Target)
			if err != nil {
				return actions.Plan{}, refusal(err)
			}
			return actions.Plan{Summary: "restore everything into a new folder, read it back and delete the folder", Items: []actions.Item{{ID: b.ID, Name: b.Name, Detail: cmp.Or(r.Params["to"], s.cfg.Home)}}, Blocked: []actions.Blocked{}}, nil
		},
		Run: func(ctx context.Context, r actions.Request, _ actions.Plan) (actions.Result, error) {
			b, err := s.one(ctx, r.Target)
			if err != nil {
				return actions.Result{}, refusal(err)
			}
			a := Ask{To: cmp.Or(r.Params["to"], s.cfg.Home), Keep: r.Params["keep"] != ""}
			if i := slices.IndexFunc(b.Runs, func(r Run) bool { return r.Snapshot != "" && r.Result != Failed }); i >= 0 {
				a.Snapshot, a.Time = b.Runs[i].Snapshot, b.Runs[i].Started
			} else {
				return actions.Result{}, refusal(errReady)
			}
			if !isDir(a.To) || slices.Contains(never, a.To) {
				return actions.Result{}, refusal(coded{Code: codeAnswer, Detail: a.To})
			}
			if a.Dir, err = newDir(a.To, "Hearth rehearsal", s.cfg.Now()); err == nil {
				err = s.begin(ctx, b, DoTest, func(q *Request) { q.Ask, q.Tests = a, []Test{{Kind: proof.Rehearsal}} })
			}
			if err != nil {
				return actions.Result{}, refusal(err)
			}
			return ok, nil
		}})
}

// refusal gives the page a code to explain.
func refusal(err error) error {
	status, code := failure(err)
	return actions.Errorf(status, "%s", code)
}
