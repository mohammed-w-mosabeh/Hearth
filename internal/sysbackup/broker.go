package sysbackup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/broker"
	"github.com/mohammed-w-mosabeh/hearth/internal/proof"
	"github.com/mohammed-w-mosabeh/hearth/internal/restic"
)

// Action is the polkit action of all that needs a yes: auth_admin, no keep.
const Action = "org.hearth.backup.system"

// UnitName does the work.
const UnitName = "hearth-system-backup.service"

// Service is the broker's side. It never opens the repository.
type Service struct {
	Dir Dir
	// Start runs a unit to its end; Kick only starts it.
	Start func(ctx context.Context, unit string) error
	Kick  func(ctx context.Context, unit string) error
	Host  string
	Now   func() time.Time

	mu sync.Mutex
}

// Trouble is something the user should know.
type Trouble struct {
	Kind     string      `json:"kind"` // failed, unusual, overdue, kit_missing, broken, unproven
	Severity string      `json:"severity"`
	Code     string      `json:"code,omitempty"`
	Since    int64       `json:"since,omitempty"`
	Test     *proof.Test `json:"test,omitempty"`
}

// Status is backup.system.status's answer. It holds no secret.
type Status struct {
	Plan     *Plan         `json:"plan"` // nil when it is not set up
	Place    string        `json:"place"`
	Runs     []proof.Run   `json:"runs"`
	Tests    proof.History `json:"tests"`
	Stored   []Stored      `json:"stored"`
	LastOK   int64         `json:"last_ok"`
	Proven   int64         `json:"proven"`
	Round    proof.Round   `json:"round"`
	Trouble  []Trouble     `json:"trouble"`
	Busy     bool          `json:"busy"`
	Progress *Progress     `json:"progress,omitempty"`
	Answer   *Answer       `json:"answer,omitempty"` // how the last request ended
}

func (s *Service) status() *Status {
	st := s.Dir.state()
	out := &Status{Runs: st.Runs, Tests: st.Tests, Stored: st.Stored, LastOK: st.lastOK(), Proven: st.Tests.Proven(), Trouble: []Trouble{}}
	out.Busy = s.busy() || s.asked()
	if out.Busy {
		var p Progress
		if proof.ReadJSON(s.Dir.at(progressFile), &p) == nil {
			out.Progress = &p
		}
	}
	var a Answer
	if proof.ReadJSON(s.Dir.at(answerFile), &a) == nil {
		out.Answer = &a
	}
	p, ok := s.Dir.plan()
	if !ok {
		return out
	}
	out.Plan, out.Place = &p, p.Target.Describe()
	out.Round = st.Tests.Round(proof.Slices(p.When == Daily, weeks))
	if p.ReadyAt > 0 {
		out.Trouble = p.troubles(s.Now(), st)
	}
	return out
}

func (p Plan) troubles(now time.Time, s *State) []Trouble {
	out := []Trouble{}
	if p.KitAt == 0 {
		return append(out, Trouble{Kind: "kit_missing", Severity: "warn", Since: p.ReadyAt})
	}
	ok := s.lastOK()
	if t := s.Tests.Broken(); t != nil {
		out = append(out, Trouble{Kind: "broken", Severity: "crit", Code: t.Code, Since: t.Started, Test: t})
	} else if ok > 0 && len(s.Runs) > 0 && now.Sub(time.UnixMilli(max(s.Tests.Proven(), s.Runs[len(s.Runs)-1].Started))) > proof.Unproven {
		out = append(out, Trouble{Kind: "unproven", Severity: "warn", Since: s.Tests.Proven()})
	}
	if s.unseen() {
		out = append(out, Trouble{Kind: "unusual", Severity: "crit"})
	}
	late := 3 * 24 * time.Hour
	if p.When == Weekly {
		late = 10 * 24 * time.Hour
	}
	old := now.Sub(time.UnixMilli(max(ok, p.KitAt))) > late
	switch {
	case len(s.Runs) > 0 && s.Runs[0].Result == proof.Failed:
		sev := "warn"
		if old {
			sev = "crit"
		}
		out = append(out, Trouble{Kind: "failed", Severity: sev, Code: s.Runs[0].Code, Since: s.Runs[0].Started})
	case old && p.When != ByHand:
		out = append(out, Trouble{Kind: "overdue", Severity: "warn", Since: ok})
	}
	return out
}

// busy says whether the unit is at work.
func (s *Service) busy() bool {
	if _, err := os.Lstat(s.Dir.at(lockFile)); err != nil {
		return false
	}
	release, ok := s.Dir.lock()
	if ok {
		release()
	}
	return !ok
}

// asked says whether the unit was asked and has not begun yet.
func (s *Service) asked() bool {
	fi, err := os.Lstat(s.Dir.at(requestFile))
	return err == nil && s.Now().Sub(fi.ModTime()) < 30*time.Second
}

func parse(p json.RawMessage, v any) error {
	d := json.NewDecoder(bytes.NewReader(p))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil || d.More() {
		return broker.Errorf(broker.CodeBadParams, "bad params")
	}
	return nil
}

func none(p json.RawMessage) error {
	if len(p) > 0 && string(p) != "null" && string(p) != "{}" {
		return broker.Errorf(broker.CodeBadParams, "this method takes no params")
	}
	return nil
}

var (
	errNone = broker.Errorf(broker.CodeNotFound, "the system's backup is not set up")
	errBusy = broker.Errorf(broker.CodeConflict, "the system's backup is at work")
)

func (s *Service) isReady() error {
	if p, ok := s.Dir.plan(); !ok || !p.ready() {
		return errNone
	}
	return nil
}

// ask leaves a request for the unit and starts it.
func (s *Service) ask(ctx context.Context, q request, start func(context.Context, string) error) error {
	if s.busy() {
		return errBusy
	}
	_ = os.Remove(s.Dir.at(answerFile))
	if err := proof.WriteJSON(s.Dir.at(requestFile), q); err != nil {
		return broker.Errorf(broker.CodeFailed, "the request could not be written")
	}
	err := start(ctx, UnitName)
	if err != nil {
		_ = os.Remove(s.Dir.at(requestFile))
	}
	return err
}

var okay = map[string]bool{"ok": true}

// setup checks the target with the unit before anything is kept. When it
// cannot be used, what was set up before stays.
func (s *Service) setup(ctx context.Context, q Setup) (*Answer, error) {
	p, err := q.plan()
	if err != nil {
		return nil, broker.Errorf(broker.CodeBadParams, "%s", err.Error())
	}
	if s.busy() {
		return nil, errBusy
	}
	if err := s.Dir.make(); err != nil {
		return nil, broker.Errorf(broker.CodeFailed, "Hearth's folder could not be written")
	}
	old, had := s.Dir.plan()
	oldKeys, _ := s.Dir.secret()
	p.Host = s.Host
	keys := secret{Password: q.Password, Keys: q.Keys}
	switch {
	case q.Password != "":
		p.KitAt = s.Now().UnixMilli() // who can type it has it
	case had && old.Target == p.Target && oldKeys.Password != "":
		keys.Password, p.KitAt = oldKeys.Password, old.KitAt
		if q.Keys == (restic.Keys{}) {
			keys.Keys = oldKeys.Keys
		}
	default:
		keys.Password = restic.NewPassword()
	}
	oldState := s.Dir.state()
	if !had || old.Target != p.Target { // another repository has another history
		if err := proof.WriteJSON(s.Dir.at(stateFile), &State{Last: oldState.Last}); err != nil {
			return nil, broker.Errorf(broker.CodeFailed, "Hearth's folder could not be written")
		}
		_ = os.Remove(s.Dir.at(sampleFile))
	}
	err = errors.Join(proof.WriteJSON(s.Dir.at(secretFile), keys), proof.WriteJSON(s.Dir.at(planFile), p))
	if err == nil {
		err = s.ask(ctx, request{Do: doMake}, s.Start)
	}
	a := &Answer{Code: "failed"}
	if err == nil {
		err = proof.ReadJSON(s.Dir.at(answerFile), a)
	}
	if err == nil && a.Code == "" {
		return a, nil
	}
	// As it was.
	if had {
		err = errors.Join(err, proof.WriteJSON(s.Dir.at(secretFile), oldKeys), proof.WriteJSON(s.Dir.at(planFile), old), proof.WriteJSON(s.Dir.at(stateFile), oldState))
	} else {
		_, _, _ = os.Remove(s.Dir.at(planFile)), os.Remove(s.Dir.at(secretFile)), os.Remove(s.Dir.at(stateFile))
	}
	if be := (*broker.Error)(nil); errors.As(err, &be) {
		return nil, be
	}
	return a, nil
}

func (s *Service) kit() (*restic.Kit, error) {
	p, ok := s.Dir.plan()
	k, err := s.Dir.secret()
	if !ok || p.ReadyAt == 0 || err != nil {
		return nil, errNone
	}
	kit, err := restic.KitFor{File: "hearth-recovery-kit-system.txt", Name: "System", Target: p.Target, Host: p.Host, Password: k.Password, Now: s.Now(), Root: true,
		Holds: []string{
			"This backup holds the archives of your apps with their data and their",
			"secrets, the history of /etc and the lists of packages. Whoever has this page",
			"can read them. Without the password nobody can, not even you. Keep it on",
			"paper, or on something that is not this computer."},
		After: []string{
			"The archives of the apps are then in",
			"/home/restored/var/lib/hearth/backups, one folder for each app. With Hearth",
			"installed, set up the system's part again with this password instead, and it",
			"puts them back where its restore of apps finds them."}}.Kit()
	if err != nil {
		return nil, broker.Errorf(broker.CodeFailed, "the recovery kit could not be made")
	}
	return kit, nil
}

type (
	testParams struct {
		Full bool `json:"full"`
	}
	restoreParams struct {
		Snapshot string `json:"snapshot"`
	}
	tailParams struct {
		Tail string `json:"tail"`
	}
)

// Methods are the broker's backup.system.* methods.
func (s *Service) Methods() []broker.Method {
	const short = 20 * time.Second
	locked := func(do func(ctx context.Context, p json.RawMessage) (any, error)) func(context.Context, broker.Caller, json.RawMessage) (any, error) {
		return func(ctx context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			if !s.mu.TryLock() {
				return nil, errBusy
			}
			defer s.mu.Unlock()
			return do(ctx, p)
		}
	}
	setup := func(p json.RawMessage) (Setup, error) {
		var q Setup
		if err := parse(p, &q); err != nil {
			return q, err
		}
		if _, err := q.plan(); err != nil {
			return q, broker.Errorf(broker.CodeBadParams, "%s", err.Error())
		}
		return q, nil
	}
	snapshot := func(p json.RawMessage) (string, error) {
		var q restoreParams
		if err := parse(p, &q); err != nil {
			return "", err
		}
		if !snapshotRe.MatchString(q.Snapshot) || !slices.ContainsFunc(s.Dir.state().Stored, func(x Stored) bool { return x.Snapshot == q.Snapshot }) {
			return "", broker.Errorf(broker.CodeBadParams, "there is no such run")
		}
		return q.Snapshot, nil
	}
	bare := func(ready func() error) func(context.Context, json.RawMessage) error {
		return func(_ context.Context, p json.RawMessage) error {
			if err := none(p); err != nil {
				return err
			}
			if ready() != nil {
				return broker.Errorf(broker.CodeBadParams, "the system's backup is not set up")
			}
			return nil
		}
	}
	made := func() error {
		if p, ok := s.Dir.plan(); !ok || p.ReadyAt == 0 {
			return errNone
		}
		return nil
	}
	kick := func(do string) func(ctx context.Context, p json.RawMessage) (any, error) {
		return func(ctx context.Context, p json.RawMessage) (any, error) {
			if err := none(p); err != nil {
				return nil, err
			}
			if err := s.isReady(); err != nil {
				return nil, err
			}
			return okay, s.ask(ctx, request{Do: do}, s.Kick)
		}
	}
	return []broker.Method{{
		Name: "backup.system.status", Timeout: short,
		Handle: func(_ context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			if err := none(p); err != nil {
				return nil, err
			}
			return s.status(), nil
		},
	}, {
		Name: "backup.system.setup", Privileged: true, Action: Action, Timeout: 10 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error { _, err := setup(p); return err },
		// No hash of a password is kept, only of the place.
		Redact: func(p json.RawMessage) json.RawMessage {
			q, err := setup(p)
			if err != nil {
				return json.RawMessage(`"bad params"`)
			}
			q.Keys, q.Password = restic.Keys{}, ""
			b, _ := json.Marshal(q) // #nosec G117 -- both were just emptied
			return b
		},
		Handle: locked(func(ctx context.Context, p json.RawMessage) (any, error) {
			q, err := setup(p)
			if err != nil {
				return nil, err
			}
			return s.setup(ctx, q)
		}),
	}, {
		Name: "backup.system.run", Timeout: short, Handle: locked(kick(doRun)),
	}, {
		Name: "backup.system.test", Timeout: short,
		Handle: locked(func(ctx context.Context, p json.RawMessage) (any, error) {
			var q testParams
			if err := parse(p, &q); err != nil {
				return nil, err
			}
			if err := s.isReady(); err != nil {
				return nil, err
			}
			return okay, s.ask(ctx, request{Do: doTest, Full: q.Full}, s.Kick)
		}),
	}, {
		Name: "backup.system.mend", Privileged: true, Action: Action, Timeout: 2 * time.Minute,
		Check: bare(s.isReady), Handle: locked(kick(doMend)),
	}, {
		Name: "backup.system.restore", Privileged: true, Action: Action, Timeout: 2 * time.Minute,
		Check: func(_ context.Context, p json.RawMessage) error { _, err := snapshot(p); return err },
		Handle: locked(func(ctx context.Context, p json.RawMessage) (any, error) {
			id, err := snapshot(p)
			if err != nil {
				return nil, err
			}
			return okay, s.ask(ctx, request{Do: doRestore, Snapshot: id}, s.Kick)
		}),
	}, {
		Name: "backup.system.password", Privileged: true, Action: Action, Timeout: 2 * time.Minute,
		Check: bare(made),
		Handle: func(_ context.Context, _ broker.Caller, p json.RawMessage) (any, error) {
			if err := none(p); err != nil {
				return nil, err
			}
			return s.kit()
		},
	}, {
		// The user types back a part of the password that was shown. Only
		// after that does anything run.
		Name: "backup.system.kept", Timeout: short,
		Redact: func(json.RawMessage) json.RawMessage { return json.RawMessage(`"a part of the password"`) },
		Handle: locked(func(ctx context.Context, p json.RawMessage) (any, error) {
			var q tailParams
			if err := parse(p, &q); err != nil {
				return nil, err
			}
			pl, ok := s.Dir.plan()
			k, err := s.Dir.secret()
			if !ok || pl.ReadyAt == 0 || err != nil {
				return nil, errNone
			}
			time.Sleep(500 * time.Millisecond) // so that nobody can try many
			if len(q.Tail) > 100 || !restic.SameTail(k.Password, q.Tail) {
				return nil, broker.Errorf(broker.CodeBadParams, "this is not how the password ends")
			}
			if s.busy() {
				return nil, errBusy
			}
			pl.KitAt = s.Now().UnixMilli()
			if err := proof.WriteJSON(s.Dir.at(planFile), pl); err != nil {
				return nil, broker.Errorf(broker.CodeFailed, "Hearth's folder could not be written")
			}
			return okay, s.Kick(ctx, UnitName) // the first run
		}),
	}, {
		Name: "backup.system.seen", Timeout: short,
		Handle: locked(func(_ context.Context, p json.RawMessage) (any, error) {
			if err := none(p); err != nil {
				return nil, err
			}
			if err := s.isReady(); err != nil {
				return nil, err
			}
			if s.busy() {
				return nil, errBusy
			}
			st := s.Dir.state()
			st.Cleared = s.Now().UnixMilli()
			if err := proof.WriteJSON(s.Dir.at(stateFile), st); err != nil {
				return nil, broker.Errorf(broker.CodeFailed, "Hearth's folder could not be written")
			}
			return okay, nil
		}),
	}, {
		// Hearth forgets the backup. The repository stays where it is.
		Name: "backup.system.forget", Privileged: true, Action: Action, Timeout: 2 * time.Minute,
		Check: bare(made),
		Handle: locked(func(_ context.Context, p json.RawMessage) (any, error) {
			if err := none(p); err != nil {
				return nil, err
			}
			if s.busy() {
				return nil, errBusy
			}
			for _, n := range []string{planFile, secretFile, stateFile, sampleFile, answerFile, requestFile} {
				if err := os.Remove(s.Dir.at(n)); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, broker.Errorf(broker.CodeFailed, "the backup could not be forgotten")
				}
			}
			_, _ = os.RemoveAll(s.Dir.at("cache")), os.RemoveAll(s.Dir.at("canary"))
			return okay, nil
		}),
	}}
}
