package tabib

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// FixTimeout bounds one apply or undo as hearthd waits for it. The helper
// goes on by itself if hearthd leaves; its limit is 20 minutes.
const FixTimeout = 21 * time.Minute

// Operations on a fix.
const (
	OpApply  = "apply"
	OpRevert = "revert"
	OpVerify = "verify"
)

// Offer is a recipe with what the last checks say about it.
type Offer struct {
	proto.Recipe
	// Needed is "yes" when the last check found what it repairs, "no" when
	// it looked and did not, and "unknown" when it has not looked.
	Needed string `json:"needed"`
}

// FixesReply is GET /api/v1/tabib/fixes. When hearth-fixd is away, the
// last known fixes are sent.
type FixesReply struct {
	Available   bool        `json:"available"`
	Unavailable string      `json:"unavailable,omitempty"`
	Recipes     []Offer     `json:"recipes"`
	Bad         []string    `json:"bad"` // the administrator's own files that were refused
	Fixes       []proto.Fix `json:"fixes"`
	Going       *Going      `json:"going,omitempty"`
	Last        *Outcome    `json:"last,omitempty"`
}

// Going is the operation that is running.
type Going struct {
	Op     string `json:"op"`
	Recipe string `json:"recipe,omitempty"`
	Fix    int64  `json:"fix,omitempty"`
}

// Outcome is how the last operation of this hearthd ended.
type Outcome struct {
	Going
	// Error is a code: the engine's reason ("plan_changed") or the helper
	// client's ("timeout"). Empty: it was done, see the fix's state.
	Error  string   `json:"error,omitempty"`
	Detail string   `json:"detail,omitempty"`
	Found  []string `json:"found,omitempty"` // what the check still finds
}

var reasonRE = lazyre.New(`^[a-z][a-z_]{2,63}$`)

// reason splits the engine's refusals: "package_removes foo: bar".
func reason(err error) (code, detail string) {
	var pe *proto.Error
	if !errors.As(err, &pe) {
		return proto.CodeInternal, ""
	}
	if pe.Code == proto.CodeBadArgs {
		if c, d, _ := strings.Cut(pe.Message, " "); reasonRE.MatchString(c) {
			return c, clip(d)
		}
	}
	return pe.Code, ""
}

// SaveFixes replaces the copy.
func (s *Store) SaveFixes(ctx context.Context, fixes []proto.Fix) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("tabib: fixes: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM tabib_fixes`); err != nil {
		return fmt.Errorf("tabib: fixes: %w", err)
	}
	for _, f := range fixes {
		b, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tabib_fixes (id, recipe_id, recipe_version, state, applied_at, fix) VALUES (?, ?, ?, ?, ?, ?)`,
			f.ID, f.Recipe, f.Version, f.State, f.CreatedAt, string(b)); err != nil {
			return fmt.Errorf("tabib: fixes: %w", err)
		}
	}
	return tx.Commit()
}

// Fixes is the copy, the newest first.
func (s *Store) Fixes(ctx context.Context) ([]proto.Fix, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT fix FROM tabib_fixes ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("tabib: fixes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []proto.Fix{}
	for rows.Next() {
		var b string
		var f proto.Fix
		if err := rows.Scan(&b); err != nil {
			return nil, fmt.Errorf("tabib: fixes: %w", err)
		}
		if err := json.Unmarshal([]byte(b), &f); err != nil {
			return nil, fmt.Errorf("tabib: fixes: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// evidenceNow is the last evidence of every probe, automatic and guided.
func (s *Service) evidenceNow(ctx context.Context) (map[string]Result, error) {
	out := map[string]Result{}
	runs, err := s.Store.Runs(ctx, 1)
	if err != nil {
		return nil, err
	}
	if len(runs) > 0 {
		r, err := s.Store.Run(ctx, runs[0].ID)
		if err != nil {
			return nil, err
		}
		for _, x := range r.Results {
			out[x.Probe] = x
		}
	}
	guided, err := s.Store.LastGuided(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range guided {
		if g.Evidence != nil {
			out[g.Probe] = Result{Probe: g.Probe, Status: g.Status, Evidence: *g.Evidence}
		}
	}
	return out, nil
}

func needed(sy proto.Symptom, now map[string]Result) string {
	r, ok := now[sy.Probe]
	if !ok || r.Status == proto.StatusSkipped {
		return "unknown"
	}
	for _, f := range r.Evidence.Findings {
		if f.Code == sy.Finding && (sy.Package == "" || f.Package == sy.Package) {
			return "yes"
		}
	}
	return "no"
}

// Offers asks hearth-fixd for recipes and fixes. A helper that is away is
// not an error: the reply says so and carries the copy.
func (s *Service) Offers(ctx context.Context) (FixesReply, error) {
	out := FixesReply{Recipes: []Offer{}, Bad: []string{}, Fixes: []proto.Fix{}}
	s.mu.Lock()
	if s.going != nil {
		g := *s.going
		out.Going = &g
	}
	if s.last != nil {
		l := *s.last
		out.Last = &l
	}
	s.mu.Unlock()
	var recipes proto.ListRecipesResult
	var fixes proto.ListFixesResult
	err := proto.Errorf("busy", "")
	if out.Going == nil {
		// Two calls, one after the other: the engine takes one at a time.
		if e := s.Fixd.Call(ctx, "ListRecipes", proto.ListRecipesArgs{}, &recipes); e != nil {
			err = asProto(e)
		} else if e := s.Fixd.Call(ctx, "ListFixes", proto.ListFixesArgs{}, &fixes); e != nil {
			err = asProto(e)
		} else {
			err = nil
		}
	}
	if err != nil {
		out.Unavailable = err.Code
		if out.Going == nil && err.Code == proto.CodeBadArgs {
			out.Unavailable = "busy" // the command line tool holds the lock
		}
		known, serr := s.Store.Fixes(ctx)
		out.Fixes = known
		return out, serr
	}
	now, serr := s.evidenceNow(ctx)
	if serr != nil {
		return out, serr
	}
	out.Available, out.Bad, out.Fixes = true, recipes.Bad, fixes.Fixes
	for _, r := range recipes.Recipes {
		out.Recipes = append(out.Recipes, Offer{Recipe: r, Needed: needed(r.Symptom, now)})
	}
	return out, s.Store.SaveFixes(ctx, fixes.Fixes)
}

func asProto(err error) *proto.Error {
	var pe *proto.Error
	if errors.As(err, &pe) {
		return pe
	}
	return proto.Errorf(proto.CodeInternal, "")
}

// operate starts one operation in the background.
func (s *Service) operate(ctx context.Context, g Going, do func(ctx context.Context) (proto.FixResult, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy() {
		return ErrBusy
	}
	octx, cancel := context.WithTimeout(context.WithoutCancel(ctx), FixTimeout)
	s.going, s.last, s.stop = &g, nil, cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		s.fixesChanged()
		res, err := do(octx)
		o := Outcome{Going: g, Found: res.Found}
		if err != nil {
			o.Error, o.Detail = reason(err)
		} else if o.Fix = res.Fix.ID; res.Fix.UserAudio && g.Op != OpVerify && s.RestartAudio != nil {
			// The sound system reads its files only when it starts.
			actx, stop := context.WithTimeout(octx, 20*time.Second)
			if err := s.RestartAudio(actx); err != nil {
				s.warn("restart the sound system", err)
				o.Detail = "audio_restart"
			}
			stop()
		}
		s.mu.Lock()
		s.going, s.stop, s.last = nil, nil, &o
		s.mu.Unlock()
		s.fixesChanged()
	}()
	return nil
}

func (s *Service) fixesChanged() {
	if s.Pub != nil {
		_ = s.Pub.Publish(Topic, map[string]any{"fixes": true})
	}
}

// Apply starts an apply of the plan the user saw.
func (s *Service) Apply(ctx context.Context, recipe, plan string) error {
	return s.operate(ctx, Going{Op: OpApply, Recipe: recipe}, func(ctx context.Context) (res proto.FixResult, err error) {
		err = s.Fixd.Call(ctx, "ApplyRecipe", proto.ApplyRecipeArgs{ID: recipe, Plan: plan}, &res)
		return res, err
	})
}

// Revert starts an undo.
func (s *Service) Revert(ctx context.Context, id int64) error {
	return s.operate(ctx, Going{Op: OpRevert, Fix: id}, func(ctx context.Context) (res proto.FixResult, err error) {
		err = s.Fixd.Call(ctx, "Revert", proto.RevertArgs{ID: id}, &res)
		return res, err
	})
}

// Verify starts the check of a fix. Where only the user can tell, it takes
// what they answered since the fix took effect.
func (s *Service) Verify(ctx context.Context, id int64) error {
	fixes, err := s.Store.Fixes(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(fixes, func(f proto.Fix) bool { return f.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	args := proto.VerifyFixArgs{ID: id}
	if proto.Asked(fixes[i].Verify) {
		passed, err := s.answered(ctx, fixes[i])
		if err != nil {
			return err
		}
		args.Passed = &passed
	}
	return s.operate(ctx, Going{Op: OpVerify, Fix: id, Recipe: fixes[i].Recipe}, func(ctx context.Context) (res proto.FixResult, err error) {
		ctx, cancel := context.WithTimeout(ctx, GuidedTimeout)
		defer cancel()
		err = s.Fixd.Call(ctx, "VerifyFix", args, &res)
		return res, err
	})
}

// ErrNoCheck means the check that verifies a fix was not done since.
var ErrNoCheck = errors.New("tabib: do the check first")

func (s *Service) answered(ctx context.Context, f proto.Fix) (bool, error) {
	guided, err := s.Store.LastGuided(ctx)
	if err != nil {
		return false, err
	}
	since, err := time.Parse(time.RFC3339, f.CreatedAt)
	if err != nil {
		return false, ErrNoCheck
	}
	if f.Takes == proto.TakesReboot {
		if b := s.Local.bootTime(); b.After(since) {
			since = b
		}
	}
	for _, g := range guided {
		if g.Probe != f.Verify {
			continue
		}
		at, err := time.Parse(time.RFC3339, g.At)
		if err == nil && !at.Before(since) && (g.Status == proto.StatusPass || g.Status == proto.StatusFail || g.Status == proto.StatusPartial) {
			return g.Status == proto.StatusPass, nil
		}
	}
	return false, ErrNoCheck
}

// bootTime is when the machine started, or zero.
func (l Local) bootTime() time.Time {
	b, err := os.ReadFile(l.path("proc/stat"))
	if err != nil {
		return time.Time{}
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return time.Unix(n, 0)
			}
		}
	}
	return time.Time{}
}

// --- API -------------------------------------------------------------------

var (
	recipeRE = lazyre.New(`^[a-z0-9][a-z0-9-]{2,63}$`)
	planRE   = lazyre.New(`^[0-9a-f]{64}$`)
)

func (s *Service) handleFixes(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	reply, err := s.Offers(ctx)
	if err != nil {
		s.warn("read the fixes", err)
		writeError(w, http.StatusInternalServerError, "the fixes could not be read", "")
		return
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Service) handleDryRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !recipeRE.MatchString(id) {
		writeError(w, http.StatusBadRequest, "bad recipe id", "")
		return
	}
	var res proto.DryRunRecipeResult
	ctx, cancel := context.WithTimeout(r.Context(), 85*time.Second)
	defer cancel()
	if err := s.Fixd.Call(ctx, "DryRunRecipe", proto.DryRunRecipeArgs{ID: id}, &res); err != nil {
		code, _ := reason(err)
		writeError(w, http.StatusServiceUnavailable, "the changes could not be worked out", code)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// started answers a request that began an operation.
func (s *Service) started(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrBusy):
		writeError(w, http.StatusConflict, "something is already running", "busy")
	case errors.Is(err, ErrNoCheck):
		writeError(w, http.StatusConflict, "do the check of this fix first", "check_first")
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "no such fix", "")
	case err != nil:
		s.warn("start on a fix", err)
		writeError(w, http.StatusInternalServerError, "it could not start", "")
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

// handleApply is POST /tabib/fixes. The plan's hash ties it to the preview
// the user confirmed.
func (s *Service) handleApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Recipe  string `json:"recipe"`
		Plan    string `json:"plan"`
		Confirm bool   `json:"confirm"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !recipeRE.MatchString(body.Recipe) || !planRE.MatchString(body.Plan) {
		writeError(w, http.StatusBadRequest, "bad recipe or plan", "")
		return
	}
	if !body.Confirm {
		writeError(w, http.StatusConflict, "this changes the system: confirm it", "confirm")
		return
	}
	s.started(w, s.Apply(r.Context(), body.Recipe, body.Plan))
}

func (s *Service) fixID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "bad fix id", "")
		return 0, false
	}
	return id, true
}

// handleRevert is POST /tabib/fixes/{id}/revert.
func (s *Service) handleRevert(w http.ResponseWriter, r *http.Request) {
	id, ok := s.fixID(w, r)
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !ok || !decode(w, r, &body) {
		return
	}
	if !body.Confirm {
		writeError(w, http.StatusConflict, "this changes the system: confirm it", "confirm")
		return
	}
	s.started(w, s.Revert(r.Context(), id))
}

// handleVerify is POST /tabib/fixes/{id}/verify. A check that needs the
// user, such as a sleep, has to be confirmed.
func (s *Service) handleVerify(w http.ResponseWriter, r *http.Request) {
	id, ok := s.fixID(w, r)
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !ok || !decode(w, r, &body) {
		return
	}
	fixes, err := s.Store.Fixes(r.Context())
	if err != nil {
		s.started(w, err)
		return
	}
	for _, f := range fixes {
		if f.ID == id && f.Verify == proto.ProbeSleep && !body.Confirm {
			writeError(w, http.StatusConflict, "this puts the machine to sleep for half a minute: confirm it", "confirm")
			return
		}
	}
	s.started(w, s.Verify(r.Context(), id))
}
