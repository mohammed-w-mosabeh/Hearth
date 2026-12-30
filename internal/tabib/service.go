package tabib

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Topic is the WebSocket topic a run's progress goes to.
const Topic = "tabib"

// ProbeTimeout bounds one automatic probe. The first call may have to wait
// for systemd to start hearth-fixd.
const ProbeTimeout = 40 * time.Second

// ErrBusy means a run is already going.
var ErrBusy = errors.New("tabib: a run is already going")

// Fixd is the part of the helper client the service uses.
type Fixd interface {
	Call(ctx context.Context, cmd string, args, result any) error
}

// Publisher is hearthd's WebSocket hub.
type Publisher interface {
	Publish(topic string, data any) error
}

// Service runs diagnoses and answers the API.
type Service struct {
	Fixd  Fixd
	Store *Store
	Pub   Publisher
	Log   *slog.Logger
	Now   func() time.Time
	Local Local // for the guided probes hearthd runs itself
	// RestartAudio restarts the user's sound system after a fix to it.
	RestartAudio func(ctx context.Context) error

	// Notify shows a desktop notification.
	Notify func(ctx context.Context, summary, body string)

	mu     sync.Mutex
	active int64 // the running run, 0 for none; -1 while one starts
	stop   context.CancelFunc
	guided string // the guided probe that is going
	image  string // the camera's picture, until the user has answered
	going  *Going // the operation on a fix that is going
	last   *Outcome
	closed bool
	wg     sync.WaitGroup
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) warn(msg string, err error) {
	l := s.Log
	if l == nil {
		l = slog.Default()
	}
	l.Warn("tabib: "+msg, "err", err.Error())
}

func code(err error) string {
	var pe *proto.Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return proto.CodeInternal
}

// machine asks hearth-fixd for the fingerprint and stores it.
func (s *Service) machine(ctx context.Context) (Machine, error) {
	m := Machine{CapturedAt: stamp(s.now())}
	if err := s.Fixd.Call(ctx, "GetMachine", proto.GetMachineArgs{}, &m.Machine); err != nil {
		return m, err
	}
	id, err := s.Store.SaveMachine(ctx, m.Machine, s.now())
	m.ID = id
	return m, err
}

// busy reports whether a probe or a fix is going; s.mu is held.
func (s *Service) busy() bool { return s.active != 0 || s.guided != "" || s.going != nil || s.closed }

// Start begins a run of every automatic probe and returns it at once; the
// probes follow in the background, one at a time.
func (s *Service) Start(ctx context.Context) (Run, error) {
	s.mu.Lock()
	if s.busy() {
		s.mu.Unlock()
		return Run{}, ErrBusy
	}
	s.active = -1
	s.mu.Unlock()

	id, err := s.begin(ctx)
	if err != nil {
		s.mu.Lock()
		s.active = 0
		s.mu.Unlock()
		return Run{}, err
	}
	// The run outlives the request that started it; Close ends it.
	rctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.mu.Lock()
	if s.closed {
		s.active = 0
		s.mu.Unlock()
		cancel()
		return Run{}, ErrBusy
	}
	s.active, s.stop = id, cancel
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		defer cancel()
		s.probe(rctx, id)
	}()
	return s.Run(ctx, id)
}

func (s *Service) begin(ctx context.Context) (int64, error) {
	m, err := s.machine(ctx)
	if err != nil {
		return 0, err
	}
	return s.Store.NewRun(ctx, m.ID, m.Machine.Kernel, s.now())
}

func (s *Service) probe(ctx context.Context, id int64) {
	for _, key := range proto.Probes {
		var res proto.RunProbeResult
		pctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
		err := s.Fixd.Call(pctx, "RunProbe", proto.RunProbeArgs{Probe: key}, &res)
		cancel()
		if ctx.Err() != nil {
			break // hearthd is stopping: the run stays unfinished
		}
		r := Result{Probe: key, Status: res.Status, Evidence: res.Evidence}
		if err == nil && res.Probe != key {
			err = proto.Errorf(proto.CodeBadReply, "answered for another probe")
		}
		if err != nil {
			r.Status, r.Evidence = proto.StatusSkipped, notRun(err)
		}
		if err := s.Store.SaveResult(ctx, id, r); err != nil {
			s.warn("store a result", err)
		}
		s.publish(ctx, id)
	}
	if ctx.Err() == nil {
		if err := s.Store.FinishRun(ctx, id, s.now()); err != nil {
			s.warn("finish the run", err)
		}
	}
	s.mu.Lock()
	s.active, s.stop = 0, nil
	s.mu.Unlock()
	if ctx.Err() == nil {
		s.publish(ctx, id)
	}
}

func (s *Service) publish(ctx context.Context, id int64) {
	if s.Pub == nil {
		return
	}
	r, err := s.Run(ctx, id)
	if err != nil {
		s.warn("read the run", err)
		return
	}
	_ = s.Pub.Publish(Topic, map[string]any{"run": r})
}

// Close ends a run that is going and waits for it.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	if s.stop != nil {
		s.stop()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *Service) mark(r *Run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ID == s.active {
		r.State = StateRunning
	}
}

// Run is a stored run with its live state.
func (s *Service) Run(ctx context.Context, id int64) (Run, error) {
	r, err := s.Store.Run(ctx, id)
	s.mark(&r)
	return r, err
}

// --- API -----------------------------------------------------------------

// MachineReply is GET /api/v1/tabib/machine. When hearth-fixd is away,
// Available is false, Unavailable says why, and the last stored
// fingerprint is sent if there is one.
type MachineReply struct {
	Available   bool     `json:"available"`
	Unavailable string   `json:"unavailable,omitempty"`
	Machine     *Machine `json:"machine"`
}

// Register adds Tabib's routes. The API's session key, Host and Origin
// checks and rate limit apply as to every route. Applying and undoing a fix,
// and the sleep test, need a confirmation in the request. One probe or fix
// goes at a time.
func (s *Service) Register(mux interface {
	HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc("GET /api/v1/tabib/machine", s.handleMachine)
	mux.HandleFunc("GET /api/v1/tabib/runs", s.handleRuns)
	mux.HandleFunc("POST /api/v1/tabib/runs", s.handleStart)
	mux.HandleFunc("GET /api/v1/tabib/runs/{id}", s.handleRun)
	mux.HandleFunc("GET /api/v1/tabib/guided", s.handleGuided)
	mux.HandleFunc("POST /api/v1/tabib/guided/{probe}", s.handleGuidedStart)
	mux.HandleFunc("POST /api/v1/tabib/guided/{probe}/answer", s.handleAnswer)
	mux.HandleFunc("GET /api/v1/tabib/kernel", s.handleKernel)
	mux.HandleFunc("POST /api/v1/tabib/kernel/dismiss", s.handleKernelDismiss)
	mux.HandleFunc("POST /api/v1/tabib/kernel/previous", s.handleKernelOnce)
	mux.HandleFunc("GET /api/v1/tabib/fixes", s.handleFixes)
	mux.HandleFunc("POST /api/v1/tabib/fixes", s.handleApply)
	mux.HandleFunc("POST /api/v1/tabib/recipes/{id}/dry-run", s.handleDryRun)
	mux.HandleFunc("POST /api/v1/tabib/fixes/{id}/revert", s.handleRevert)
	mux.HandleFunc("POST /api/v1/tabib/fixes/{id}/verify", s.handleVerify)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg, code string) {
	m := map[string]string{"error": msg}
	if code != "" {
		m["code"] = code
	}
	writeJSON(w, status, m)
}

func (s *Service) handleMachine(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	m, err := s.machine(ctx)
	if err == nil {
		writeJSON(w, http.StatusOK, MachineReply{Available: true, Machine: &m})
		return
	}
	reply := MachineReply{Unavailable: code(err)}
	if last, err := s.Store.LastMachine(r.Context()); err == nil {
		reply.Machine = &last
	} else if !errors.Is(err, ErrNotFound) {
		s.warn("read the machine", err)
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Service) handleRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.Store.Runs(r.Context(), 20)
	if err != nil {
		s.warn("list runs", err)
		writeError(w, http.StatusInternalServerError, "the runs could not be read", "")
		return
	}
	for i := range runs {
		s.mark(&runs[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Service) handleStart(w http.ResponseWriter, r *http.Request) {
	run, err := s.Start(r.Context())
	var pe *proto.Error
	switch {
	case errors.Is(err, ErrBusy):
		writeError(w, http.StatusConflict, "a diagnosis is already running", "busy")
	case errors.As(err, &pe):
		writeError(w, http.StatusServiceUnavailable, "hearth-fixd refused or is not running", pe.Code)
	case err != nil:
		s.warn("start a run", err)
		writeError(w, http.StatusInternalServerError, "the diagnosis could not start", "")
	default:
		writeJSON(w, http.StatusAccepted, run)
	}
}

func (s *Service) handleRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "bad run id", "")
		return
	}
	run, err := s.Run(r.Context(), id)
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "no such run", "")
	case err != nil:
		s.warn("read a run", err)
		writeError(w, http.StatusInternalServerError, "the run could not be read", "")
	default:
		writeJSON(w, http.StatusOK, run)
	}
}
