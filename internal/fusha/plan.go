package fusha

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/catalog"
	"github.com/mohammed-w-mosabeh/hearth/internal/fusha/clean"
	"github.com/mohammed-w-mosabeh/hearth/internal/pkgs"
	"github.com/mohammed-w-mosabeh/hearth/internal/store"
)

const (
	tokenTTL   = 10 * time.Minute
	workLimit  = 30 * time.Minute
	workMemory = 200 << 20
	// What a tool's own command may take.
	commandLimit  = 10 * time.Minute
	commandMemory = 1 << 30
	pastPlans     = 20
	confirmFor    = "delete" // typed when a plan removes something for good
	// Rows of plans that were previewed and never run go after this.
	keepUnused = 24 * time.Hour
	// How long a start waits for a worker of the run before to end.
	workerEnds = 15 * time.Minute
)

// Errors the API turns into answers of their own.
var (
	ErrToken   = errors.New("this preview has expired or was already used: review it again")
	ErrWorking = errors.New("a cleanup is already running")
	ErrStale   = errors.New("the list has changed since: load it again")
	ErrConfirm = errors.New("the word to confirm is missing")
)

// Step is one thing a plan does.
type Step struct {
	Finding int64  `json:"finding"`
	Title   string `json:"title"`
	Path    string `json:"path,omitempty"`
	Bytes   int64  `json:"bytes"`
	Label   string `json:"label"`
	Method  string `json:"method"` // hold, delete, command, package, trash, broker or docker
	Command string `json:"command,omitempty"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`

	op      int64 // its row
	id      clean.ID
	known   bool
	project string
	catalog string
}

// Refused is a finding the plan leaves alone.
type Refused struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
	By     string `json:"by,omitempty"` // the program that has it open
}

// Plan is a preview: what would happen, in order.
type Plan struct {
	ID      int64     `json:"id"`
	Token   string    `json:"token"`
	Mode    string    `json:"mode"`
	Now     int64     `json:"now"`   // bytes freed at once
	Later   int64     `json:"later"` // and when the hold ends
	Steps   []Step    `json:"steps"`
	Refused []Refused `json:"refused"`
	Confirm string    `json:"confirm,omitempty"`
	// Snapshots: Btrfs snapshots of the home may hold on to what goes.
	Snapshots bool `json:"snapshots,omitempty"`
}

type grant struct {
	what    string // plan or restore, its number and its hash
	expires time.Time
}

// issue makes a token that is good once, for what.
func (s *Service) issue(what string) string {
	var b [18]byte
	_, _ = rand.Read(b[:]) // never fails
	id := base64.RawURLEncoding.EncodeToString(b[:])
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, g := range s.grants {
		if now.After(g.expires) {
			delete(s.grants, k)
		}
	}
	s.grants[id] = grant{what: what, expires: now.Add(tokenTTL)}
	return id
}

// redeem uses a token up, whatever comes of it.
func (s *Service) redeem(id, what string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.grants[id]
	delete(s.grants, id)
	if !ok || s.cfg.Now().After(g.expires) || subtle.ConstantTimeCompare([]byte(g.what), []byte(what)) != 1 {
		return ErrToken
	}
	return nil
}

var labelOrder = map[string]int{"rebuild": 0, "redownload": 1, "restorable": 2, "permanent": 3}

// NewPlan looks at the chosen findings again and says what cleaning them
// would do. Nothing is changed.
func (s *Service) NewPlan(ctx context.Context, ids []int64, mode, origin string) (Plan, error) {
	out := Plan{Mode: mode, Steps: []Step{}, Refused: []Refused{}}
	if len(ids) == 0 || len(ids) > clean.MaxItems {
		return out, badRequest(fmt.Sprintf("choose 1 to %d items", clean.MaxItems))
	}
	if mode != "hold" && mode != "emergency" {
		return out, badRequest("mode must be hold or emergency")
	}
	all, err := s.Findings(ctx)
	if err != nil {
		return out, err
	}
	byID := make(map[int64]Finding, len(all))
	for _, f := range all {
		byID[f.ID] = f
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	var items []clean.Item
	var system []Finding
	for _, id := range ids {
		f, ok := byID[id]
		if !ok || f.Readonly {
			return out, ErrStale
		}
		if f.Alone && len(ids) > 1 {
			return out, badRequest("a volume with a name goes only by itself")
		}
		if isJunk(f.catalogID) {
			system = append(system, f)
			continue
		}
		items = append(items, s.item(id, f.Path, f.id(), f.known(), f.project, f.catalogID))
	}
	// Of two where one holds the other, the outer one covers both.
	items = slices.DeleteFunc(items, func(a clean.Item) bool {
		return slices.ContainsFunc(items, func(b clean.Item) bool { return strings.HasPrefix(a.Path, b.Path+"/") })
	})
	lines := map[int64]clean.Line{}
	if len(items) > 0 {
		if lines, err = s.work(ctx, "check", s.cfg.Now().UnixNano(), clean.OpCheck, items); err != nil {
			return out, err
		}
	}
	for _, it := range items {
		f := byID[it.N]
		l, ok := lines[it.N]
		if !ok {
			return out, errors.New("fusha: the check gave no answer for an item")
		}
		if l.Reason != "" {
			out.Refused = append(out.Refused, Refused{Title: f.Title, Reason: string(l.Reason), By: l.By})
			continue
		}
		st := Step{Finding: f.ID, Title: f.Title, Path: f.Path, Bytes: l.Bytes, Label: f.Label, Method: "hold", Status: "pending", id: it.ID, known: it.Known, project: it.Project, catalog: f.catalogID}
		if w := s.wayOf(f.catalogID, f.Path); w.method == "command" {
			st.Method, st.Command, st.Bytes = w.method, strings.Join(w.argv, " "), max(0, f.Bytes-f.Shared)
		} else if f.Label == "permanent" || mode == "emergency" && f.Label != "restorable" {
			st.Method = "delete"
		}
		out.Steps = append(out.Steps, st)
	}
	steps, refused, err := s.junkSteps(ctx, system)
	if err != nil {
		return out, err
	}
	out.Steps, out.Refused = append(out.Steps, steps...), append(out.Refused, refused...)
	slices.SortStableFunc(out.Steps, func(a, b Step) int {
		return cmp.Or(cmp.Compare(late(a), late(b)), cmp.Compare(labelOrder[a.Label], labelOrder[b.Label]), cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Finding, b.Finding))
	})
	out.sum()
	out.Snapshots = hasSnapshots(mountOf(s.mounts(ctx), s.cfg.Home)) && slices.ContainsFunc(out.Steps, func(st Step) bool { return !slices.Contains([]string{"broker", "package", "docker"}, st.Method) })
	if len(out.Steps) == 0 {
		return out, nil // nothing to run, so no token either
	}
	if err := s.keepPlan(ctx, &out, origin); err != nil {
		return out, err
	}
	out.Token = s.issue(planGrant(out))
	return out, nil
}

// methods in the order they run: nothing brings back what comes after the
// first two, and those that may ask for a password are next to each other.
var methods = []string{"hold", "delete", "command", "trash", "package", "broker", "docker"}

func late(st Step) int {
	if st.Method == "delete" {
		return 0 // along with what is held
	}
	return slices.Index(methods, st.Method)
}

// moves says whether the worker carries out the step, rather than a tool.
func (st Step) moves() bool { return st.Method == "hold" || st.Method == "delete" }

func (p *Plan) sum() {
	for _, st := range p.Steps {
		if st.Method == "hold" {
			p.Later += st.Bytes
		} else {
			p.Now += st.Bytes
		}
		if st.Label == "permanent" {
			p.Confirm = confirmFor
		}
		if e, ok := errandOf(st.catalog); ok && e.named {
			p.Confirm = e.id // the plan is this step alone
		}
	}
}

// hash covers all that a run acts on.
func (p Plan) hash() string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(p.Mode)
	for _, st := range p.Steps {
		_ = enc.Encode([]any{st.Finding, st.Path, st.id, st.known, st.project, st.Label, st.Method, st.Bytes, st.Command, st.catalog})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func planGrant(p Plan) string { return fmt.Sprintf("plan %d %s", p.ID, p.hash()) }

func (s *Service) keepPlan(ctx context.Context, p *Plan, origin string) error {
	now := s.cfg.Now().UTC()
	tx, err := s.cfg.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fusha_plans WHERE status IN ('previewed', 'expired') AND created_at < ?`, now.Add(-keepUnused).Format(iso)); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO fusha_plans (created_at, plan_hash, mode, status, bytes_now, bytes_after_hold, origin) VALUES (?, ?, ?, 'previewed', ?, ?, ?)`,
		now.Format(iso), p.hash(), p.Mode, p.Now, p.Later, origin)
	if err != nil {
		return err
	}
	if p.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	for i, st := range p.Steps {
		if _, err := tx.ExecContext(ctx, `INSERT INTO fusha_ops (plan_id, step, finding_id, title, label, method, path, dev, ino, born, known, project, catalog_id, bytes, status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending')`,
			p.ID, i, st.Finding, st.Title, st.Label, st.Method, st.Path, int64(st.id.Dev), int64(st.id.Ino), st.id.Born, st.known, st.project, st.catalog, st.Bytes); err != nil { // #nosec G115 -- kept bit for bit
			return err
		}
	}
	return tx.Commit()
}

// loadPlan reads a plan back with its steps.
func (s *Service) loadPlan(ctx context.Context, id int64) (Plan, string, error) {
	p := Plan{ID: id}
	var status string
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT mode, status FROM fusha_plans WHERE id = ?`, id).Scan(&p.Mode, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return p, "", ErrToken
	}
	if err != nil {
		return p, "", err
	}
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT id, coalesce(finding_id, 0), title, label, method, path, dev, ino, born, known, project, catalog_id, bytes, status, error FROM fusha_ops WHERE plan_id = ? ORDER BY step`, id)
	if err != nil {
		return p, "", err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var st Step
		var dev, ino int64
		if err := rows.Scan(&st.op, &st.Finding, &st.Title, &st.Label, &st.Method, &st.Path, &dev, &ino, &st.id.Born, &st.known, &st.project, &st.catalog, &st.Bytes, &st.Status, &st.Error); err != nil {
			return p, "", err
		}
		st.id.Dev, st.id.Ino = uint64(dev), uint64(ino) // #nosec G115 -- kept bit for bit
		if e, ok := errandOf(st.catalog); ok {
			st.Command = e.command
		} else if st.Method == "command" {
			st.Command = strings.Join(s.wayOf(st.catalog, st.Path).argv, " ")
		}
		p.Steps = append(p.Steps, st)
	}
	p.sum()
	return p, status, rows.Err()
}

// Execute starts a previewed plan and returns at once.
func (s *Service) Execute(ctx context.Context, id int64, token, typed string) error {
	_, err := s.start(ctx, id, token, typed)
	return err
}

// start is Execute; done closes when the plan has ended.
func (s *Service) start(ctx context.Context, id int64, token, typed string) (done <-chan struct{}, err error) {
	p, status, err := s.loadPlan(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Confirm != "" && typed != p.Confirm {
		return nil, ErrConfirm // the token stays good
	}
	if !s.working.TryLock() {
		return nil, ErrWorking
	}
	started := false
	defer func() {
		if !started {
			s.atWork.Store(0)
			s.working.Unlock()
		}
	}()
	if err := s.redeem(token, planGrant(p)); err != nil {
		return nil, err
	}
	if status != "previewed" {
		return nil, ErrToken
	}
	s.atWork.Store(id)
	if _, err := s.cfg.DB.ExecContext(ctx, `UPDATE fusha_plans SET status = 'running' WHERE id = ?`, id); err != nil {
		return nil, err
	}
	started = true
	ended := make(chan struct{})
	s.wg.Go(func() {
		defer close(ended)
		defer s.working.Unlock()
		defer s.atWork.Store(0)
		s.runPlan(s.life, p)
	})
	return ended, nil
}

func (s *Service) runPlan(ctx context.Context, p Plan) {
	items := make([]clean.Item, 0, len(p.Steps))
	for _, st := range p.Steps {
		if st.moves() {
			it := s.item(st.op, st.Path, st.id, st.known, st.project, st.catalog)
			it.Delete = st.Method == "delete"
			items = append(items, it)
		}
	}
	lines, err := map[int64]clean.Line{}, error(nil)
	if len(items) > 0 {
		lines, err = s.work(ctx, "run", p.ID, clean.OpRun, items)
		if err != nil {
			s.cfg.Log.Warn("fusha: the cleanup did not end well", "err", err)
		}
	}
	system := false
	for _, st := range p.Steps {
		if !st.moves() {
			system = system || st.Method != "command"
			if st.Method == "command" {
				lines[st.op] = s.command(ctx, st)
			} else {
				lines[st.op] = s.runErrand(ctx, st)
			}
		}
		if l, ok := lines[st.op]; err != nil || !ok || l.Reason != "" || l.Started {
			break // nothing goes on past a failure
		}
	}
	if system {
		if err := s.lookAgain(ctx); err != nil {
			s.cfg.Log.Warn("fusha: the system was not looked at again", "err", err)
		}
	}
	s.settle(p, lines)
}

// startedMark is noted before a command starts. Nobody can say what became
// of one that was running when hearthd stopped.
const startedMark = "started"

func (s *Service) starts(ctx context.Context, st Step) error {
	_, err := s.cfg.DB.ExecContext(ctx, `UPDATE fusha_ops SET error = ? WHERE id = ?`, startedMark, st.op)
	return err
}

// command runs a step's tool, as the user.
func (s *Service) command(ctx context.Context, st Step) clean.Line {
	out := clean.Line{N: st.op, Reason: clean.Failed}
	lines, err := s.work(ctx, "check", s.cfg.Now().UnixNano(), clean.OpCheck, []clean.Item{s.item(st.op, st.Path, st.id, st.known, st.project, st.catalog)})
	if err != nil {
		out.Detail = err.Error()
		return out
	}
	if l := lines[st.op]; l.Reason != "" {
		return l
	}
	w := s.wayOf(st.catalog, st.Path)
	if w.method != "command" || strings.Join(w.argv, " ") != st.Command {
		out.Detail = "the program is gone"
		return out
	}
	if err := s.starts(ctx, st); err != nil {
		out.Detail = err.Error()
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, commandLimit)
	defer cancel()
	if _, err := s.cfg.Run(ctx, pkgs.Job{Desc: "Clean " + st.Title, Path: w.path, Argv: w.argv, Env: s.commandEnv(st.catalog), Background: true, MaxMemory: commandMemory, Stop: true}); err != nil {
		out.Detail = err.Error()
		return out
	}
	// A model's command also ends well when it found nothing to remove.
	if e := s.entry(st.catalog); e == nil || e.Clean.Kind == catalog.KindModels {
		if _, err := os.Lstat(st.Path); err == nil {
			out.Detail = "the command left it in place"
			return out
		}
	}
	return clean.Line{N: st.op}
}

// settle records what became of each step. It does so even when hearthd is
// about to stop. If that fails, the worker's answer stays and the plan counts
// as running, so that the next start records it: what was moved is not lost.
func (s *Service) settle(p Plan, lines map[int64]clean.Line) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.life), time.Minute)
	defer cancel()
	set, err := s.Settings(ctx)
	if err != nil {
		set = defaults()
	}
	status, kept := "done", true
	until := s.cfg.Now().Add(time.Duration(set.HoldDays) * 24 * time.Hour).UTC().Format(iso)
	for _, st := range p.Steps {
		l, ok := lines[st.op]
		if ok && l.Started { // cut short: look where it is
			l.Started = false
			if id, there := clean.Identify(l.Trash); l.Trash == "" || !there || id != st.id {
				l.Reason = clean.Interrupted
			}
		}
		if !ok && st.Error == startedMark {
			l, ok = clean.Line{Reason: clean.Interrupted}, true
		}
		to, why, hold := "done", "", ""
		switch {
		case !ok:
			to, status = "skipped", "failed"
		case l.Reason != "":
			to, why, status = "failed", string(l.Reason), "failed"
			if l.Detail != "" {
				s.cfg.Log.Warn("fusha: a step failed", "path", st.Path, "err", l.Detail)
			}
		case st.Method == "hold":
			hold = until
		}
		res, err := s.cfg.DB.ExecContext(ctx, `UPDATE fusha_ops SET status = ?, error = ?, trash_path = ?, hold_until = ? WHERE id = ? AND status = 'pending'`, to, why, l.Trash, hold, st.op)
		if err != nil {
			s.cfg.Log.Warn("fusha: a step was not recorded", "path", st.Path, "trash", l.Trash, "err", err)
			kept = false
		} else if n, err := res.RowsAffected(); err == nil && n == 0 {
			continue // recorded before, and perhaps restored since
		}
		if to == "skipped" {
			continue
		}
		if to == "done" && !isJunk(st.catalog) {
			if _, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM fusha_findings WHERE dev = ? AND ino = ? AND path = ?`, int64(st.id.Dev), int64(st.id.Ino), st.Path); err != nil { // #nosec G115 -- kept bit for bit
				s.cfg.Log.Warn("fusha: a finding stays listed", "err", err)
			}
		}
		target := st.Path
		if isJunk(st.catalog) {
			target = st.catalog
		}
		s.audit(ctx, "fusha."+st.Method, target, why)
	}
	if !kept {
		return
	}
	if _, err := s.cfg.DB.ExecContext(ctx, `UPDATE fusha_plans SET status = ? WHERE id = ?`, status, p.ID); err != nil {
		s.cfg.Log.Warn("fusha: the plan's end was not recorded", "err", err)
		return
	}
	_ = os.Remove(s.workFile("run", p.ID))
	_ = os.Remove(clean.Answer(s.workFile("run", p.ID)))
}

func (s *Service) audit(ctx context.Context, action, target, why string) {
	result := "ok"
	if why != "" {
		result = "failed: " + why
	}
	if err := s.cfg.DB.Audit(ctx, store.AuditEntry{Origin: store.OriginLocal, UID: os.Getuid(), Action: action, Target: target, Result: result}); err != nil {
		s.cfg.Log.Warn("fusha: not in the audit log", "action", action, "err", err)
	}
}

func (s *Service) workFile(op string, n int64) string {
	return filepath.Join(s.cfg.Dir, fmt.Sprintf("work-%s-%d.json", op, n))
}

// work has a process outside hearthd's sandbox carry out a request, and
// returns the last word on each item. The answer of a run stays until it is
// recorded.
func (s *Service) work(ctx context.Context, name string, n int64, op string, items []clean.Item) (map[int64]clean.Line, error) {
	return s.send(ctx, name, n, clean.Request{Op: op, Items: items})
}

func (s *Service) send(ctx context.Context, name string, n int64, q clean.Request) (map[int64]clean.Line, error) {
	ctx, cancel := context.WithTimeout(ctx, workLimit)
	defer cancel()
	req := s.workFile(name, n)
	if q.Op != clean.OpRun {
		defer func() { _ = os.Remove(req); _ = os.Remove(clean.Answer(req)) }()
	}
	q.Home, q.Trash, q.Own, q.User = s.cfg.Home, s.cfg.Trash, s.cfg.Own, userDirs(s.cfg.Home)
	if q.Items == nil {
		q.Items = []clean.Item{}
	}
	err := writeJSON(req, q)
	if err != nil {
		return nil, err
	}
	_, err = s.cfg.Run(ctx, pkgs.Job{Desc: "Free disk space", Path: s.cfg.Exe, Argv: []string{"hearthd", "fusha-work", req}, Background: true, MaxMemory: workMemory, Stop: true})
	if err != nil {
		_ = settled(context.WithoutCancel(ctx), clean.Answer(req), 10*time.Second) // a unit that is stopped takes a moment
	}
	lines, rerr := readLines(clean.Answer(req))
	return lines, errors.Join(err, rerr)
}

func readLines(path string) (map[int64]clean.Line, error) {
	out := map[int64]clean.Line{}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0) // #nosec G304 -- hearthd's own file
	if err != nil {
		return out, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(io.LimitReader(f, clean.MaxRequest))
	for sc.Scan() {
		var l clean.Line
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			break // cut off while it was written
		}
		out[l.N] = l
	}
	return out, sc.Err()
}

// recover ends the plans that were running when hearthd stopped. Their
// worker may still be at it, so it is waited for.
func (s *Service) recover(ctx context.Context) error {
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT id FROM fusha_plans WHERE status = 'running'`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		p, _, err := s.loadPlan(ctx, id)
		if err != nil {
			return err
		}
		answer := clean.Answer(s.workFile("run", id))
		if err := settled(ctx, answer, workerEnds); err != nil {
			return err
		}
		lines, _ := readLines(answer)
		s.settle(p, lines)
	}
	return nil
}

// settled waits until no worker writes to the answer any more, at most for
// limit.
func settled(ctx context.Context, answer string, limit time.Duration) error {
	f, err := os.Open(answer) // #nosec G304 -- hearthd's own file
	if err != nil {
		return nil //nolint:nilerr // it never got to write one
	}
	defer func() { _ = f.Close() }()
	for end := time.Now().Add(limit); time.Now().Before(end); {
		if unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB) == nil { // #nosec G115 -- a descriptor
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return nil
}

// userDirs are the XDG user folders, which may have other names than the
// usual ones.
func userDirs(home string) []string {
	f, err := os.Open(filepath.Join(home, ".config", "user-dirs.dirs")) // #nosec G304 -- the user's own
	if err != nil {
		return []string{}
	}
	defer func() { _ = f.Close() }()
	out := []string{}
	sc := bufio.NewScanner(io.LimitReader(f, maxRequest))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || !strings.HasPrefix(k, "XDG_") || !strings.HasSuffix(k, "_DIR") {
			continue
		}
		v = strings.Replace(strings.Trim(v, `"`), "$HOME", home, 1)
		if v = strings.TrimSuffix(v, "/"); cleanPath(v) && len(out) < 20 {
			out = append(out, v)
		}
	}
	return out
}

// downloads is the user's Downloads folder.
func downloads(home string) string {
	f, err := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs")) // #nosec G304 -- the user's own
	if err == nil {
		for line := range strings.Lines(string(f[:min(len(f), maxRequest)])) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_DOWNLOAD_DIR="); ok {
				v = strings.TrimSuffix(strings.Replace(strings.Trim(v, `"`), "$HOME", home, 1), "/")
				if cleanPath(v) && strings.HasPrefix(v, home+"/") {
					return v
				}
			}
		}
	}
	return filepath.Join(home, "Downloads")
}
