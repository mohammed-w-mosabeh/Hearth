package tabib

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/dbusx"
	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
	"github.com/mohammed-w-mosabeh/hearth/internal/safeexec"
)

// GuidedTimeout bounds one guided probe; hearth-fixd's own limit is 90 s.
const GuidedTimeout = 100 * time.Second

// keepGuided is how many tries of each guided probe hearth.db keeps.
const keepGuided = 20

// Guided is the last try of a guided probe.
type Guided struct {
	Probe    string          `json:"probe"`
	Status   string          `json:"status,omitempty"` // empty: never tried
	Kernel   string          `json:"kernel,omitempty"`
	At       string          `json:"at,omitempty"`
	Evidence *proto.Evidence `json:"evidence,omitempty"`
	id       int64
}

// GuidedReply is GET /api/v1/tabib/guided.
type GuidedReply struct {
	Active string   `json:"active"` // the probe that is going, or empty
	Probes []Guided `json:"probes"`
	// Image is the camera's picture while its question is open: base64
	// JPEG, kept in memory only.
	Image string `json:"image,omitempty"`
}

// Local is what hearthd's own guided probes use: they need no root, so
// they run here, as the user.
type Local struct {
	Root    string // file system root, "/" when empty
	System  func(ctx context.Context) (dbusx.Bus, func(), error)
	Command func(ctx context.Context, name string, args ...string) (safeexec.Result, error)
	TempDir string // for the recording; "/tmp" when empty (private to the service)
}

// SaveGuided stores a try and drops the oldest beyond keepGuided.
func (s *Store) SaveGuided(ctx context.Context, g Guided) error {
	ev, err := json.Marshal(g.Evidence)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO tabib_guided (probe_key, kernel, status, evidence, at) VALUES (?, ?, ?, ?, ?)`,
		g.Probe, g.Kernel, g.Status, string(ev), g.At); err != nil {
		return fmt.Errorf("tabib: guided: %w", err)
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM tabib_guided WHERE probe_key = ? AND id NOT IN
		(SELECT id FROM tabib_guided WHERE probe_key = ? ORDER BY id DESC LIMIT ?)`, g.Probe, g.Probe, keepGuided); err != nil {
		return fmt.Errorf("tabib: guided: %w", err)
	}
	return nil
}

// LastGuided is the last try of every guided probe, in the page's order.
func (s *Store) LastGuided(ctx context.Context) ([]Guided, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, probe_key, kernel, status, evidence, at FROM tabib_guided
		WHERE id IN (SELECT max(id) FROM tabib_guided GROUP BY probe_key)`)
	if err != nil {
		return nil, fmt.Errorf("tabib: guided: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]Guided, len(proto.GuidedProbes))
	for i, p := range proto.GuidedProbes {
		out[i].Probe = p
	}
	for rows.Next() {
		var g Guided
		var ev string
		if err := rows.Scan(&g.id, &g.Probe, &g.Kernel, &g.Status, &ev, &g.At); err != nil {
			return nil, fmt.Errorf("tabib: guided: %w", err)
		}
		if err := json.Unmarshal([]byte(ev), &g.Evidence); err != nil {
			return nil, fmt.Errorf("tabib: guided: %w", err)
		}
		if i := slices.Index(proto.GuidedProbes, g.Probe); i >= 0 {
			out[i] = g
		}
	}
	return out, rows.Err()
}

// answer replaces a question's outcome with what the user said.
func (s *Store) answer(ctx context.Context, g Guided) error {
	ev, err := json.Marshal(g.Evidence)
	if err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE tabib_guided SET status = ?, evidence = ? WHERE id = ? AND status = ?`,
		g.Status, string(ev), g.id, proto.StatusNeedsUser)
	if err != nil {
		return fmt.Errorf("tabib: answer: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(ErrNotFound, err)
	}
	return nil
}

// evidence collects what a local probe finds, as hearth-fixd's probes do.
type evidence struct {
	proto.Evidence
	fail, warn, skip, ask bool
}

func newEvidence() *evidence {
	return &evidence{Evidence: proto.Evidence{Findings: []proto.Finding{}, Items: []proto.Item{}, Log: []string{}}}
}

func (e *evidence) find(level, code, subject string) {
	e.fail, e.warn = e.fail || level == proto.LevelFail, e.warn || level == proto.LevelWarn
	if len(e.Findings) < 40 {
		e.Findings = append(e.Findings, proto.Finding{Code: code, Level: level, Subject: clip(subject)})
	}
}

func (e *evidence) skipped(code, subject string) {
	e.skip = true
	e.find(proto.LevelInfo, code, subject)
}

func (e *evidence) item(name string, kv ...string) {
	it := proto.Item{Name: clip(name), Facts: []proto.Fact{}}
	for i := 0; i+1 < len(kv); i += 2 {
		it.Facts = append(it.Facts, proto.Fact{Key: kv[i], Value: clip(kv[i+1])})
	}
	e.Items = append(e.Items, it)
}

func (e *evidence) status() string {
	switch {
	case e.fail:
		return proto.StatusFail
	case e.warn:
		return proto.StatusPartial
	case e.skip:
		return proto.StatusSkipped
	case e.ask:
		return proto.StatusNeedsUser
	}
	return proto.StatusPass
}

// clip bounds text that came from the system.
func clip(s string) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "?")
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "")
	}
	return s
}

// StartGuided begins one guided probe in the background. Only one probe of
// any kind goes at a time: they would disturb each other.
func (s *Service) StartGuided(ctx context.Context, probe string) error {
	if !slices.Contains(proto.GuidedProbes, probe) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy() {
		return ErrBusy
	}
	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), GuidedTimeout)
	s.guided, s.stop, s.image = probe, cancel, ""
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		s.runGuided(gctx, probe)
	}()
	return nil
}

func (s *Service) runGuided(ctx context.Context, probe string) {
	s.changed()
	g := Guided{Probe: probe, At: stamp(s.now()), Kernel: s.Local.text("proc/sys/kernel/osrelease")}
	image := ""
	if slices.Contains(proto.HearthProbes, probe) {
		e := newEvidence()
		switch probe {
		case proto.ProbeBrightnessSet:
			s.Local.brightness(ctx, e)
		case proto.ProbeMicrophone:
			s.Local.microphone(ctx, e)
		case proto.ProbeFingerprintTouch:
			s.Local.fingerprint(ctx, e)
		}
		g.Status, g.Evidence = e.status(), &e.Evidence
	} else {
		var res proto.RunProbeResult
		err := s.Fixd.Call(ctx, "RunProbe", proto.RunProbeArgs{Probe: probe}, &res)
		if err == nil && res.Probe != probe {
			err = proto.Errorf(proto.CodeBadReply, "answered for another probe")
		}
		if err != nil {
			e := notRun(err)
			res = proto.RunProbeResult{Status: proto.StatusSkipped, Evidence: e}
		}
		g.Status, g.Evidence, image = res.Status, &res.Evidence, res.Image
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if !closed {
		// The probe's own time is over; saving gets a little of its own.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if err := s.Store.SaveGuided(sctx, g); err != nil {
			s.warn("store a guided result", err)
		}
		cancel()
	}
	s.mu.Lock()
	s.guided, s.stop = "", nil
	if g.Status == proto.StatusNeedsUser {
		s.image = image
	}
	s.mu.Unlock()
	s.changed()
}

// notRun is the evidence of a probe that did not run. That is neither a
// pass nor a fault of the hardware, and the evidence says so.
func notRun(err error) proto.Evidence {
	return proto.Evidence{Items: []proto.Item{}, Log: []string{},
		Findings: []proto.Finding{{Code: "probe_not_run", Level: proto.LevelWarn, Subject: code(err)}}}
}

// changed tells open pages to read the guided probes again.
func (s *Service) changed() {
	if s.Pub != nil {
		_ = s.Pub.Publish(Topic, map[string]any{"guided": true})
	}
}

// Answer records whether the user saw it work.
func (s *Service) Answer(ctx context.Context, probe string, works bool) error {
	all, err := s.Store.LastGuided(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(g Guided) bool { return g.Probe == probe })
	if i < 0 || all[i].Status != proto.StatusNeedsUser {
		return ErrNotFound
	}
	g := all[i]
	f := proto.Finding{Code: "user_confirmed", Level: proto.LevelInfo}
	g.Status = proto.StatusPass
	if !works {
		f = proto.Finding{Code: "user_denied", Level: proto.LevelFail}
		g.Status = proto.StatusFail
	}
	g.Evidence.Findings = append([]proto.Finding{f}, g.Evidence.Findings...)
	if err := s.Store.answer(ctx, g); err != nil {
		return err
	}
	if probe == proto.ProbeCameraFrame {
		s.mu.Lock()
		s.image = ""
		s.mu.Unlock()
	}
	s.changed()
	return nil
}

// --- API -------------------------------------------------------------------

func (s *Service) handleGuided(w http.ResponseWriter, r *http.Request) {
	probes, err := s.Store.LastGuided(r.Context())
	if err != nil {
		s.warn("read guided results", err)
		writeError(w, http.StatusInternalServerError, "the results could not be read", "")
		return
	}
	s.mu.Lock()
	reply := GuidedReply{Active: s.guided, Probes: probes, Image: s.image}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, reply)
}

// decode reads a small JSON body strictly.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad request body", "")
		return false
	}
	return true
}

// handleGuidedStart is POST /tabib/guided/{probe}. The page shows what will
// happen first; a sleep has to be confirmed in the request as well.
func (s *Service) handleGuidedStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &body) {
		return
	}
	probe := r.PathValue("probe")
	if probe == proto.ProbeSleep && !body.Confirm {
		writeError(w, http.StatusConflict, "this puts the machine to sleep for half a minute: confirm it", "confirm")
		return
	}
	switch err := s.StartGuided(r.Context(), probe); {
	case errors.Is(err, ErrBusy):
		writeError(w, http.StatusConflict, "a check is already running", "busy")
	case err != nil:
		writeError(w, http.StatusNotFound, "no such check", "")
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"active": probe})
	}
}

func (s *Service) handleAnswer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Works *bool `json:"works"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Works == nil {
		writeError(w, http.StatusBadRequest, "works is missing", "")
		return
	}
	switch err := s.Answer(r.Context(), r.PathValue("probe"), *body.Works); {
	case errors.Is(err, ErrNotFound) || errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "this check asks nothing", "")
	case err != nil:
		s.warn("store an answer", err)
		writeError(w, http.StatusInternalServerError, "the answer could not be stored", "")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
