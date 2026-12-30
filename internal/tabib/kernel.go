package tabib

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// Kernel regression watch (spec Phase 9): on the first start of a new
// kernel the automatic probes run once and are compared with the last run on
// the kernel before it. A trial start that waits for its check is announced
// here too.

// Worse is one problem the kernel before did not have.
type Worse struct {
	Probe   string `json:"probe"`
	Code    string `json:"code"`
	Subject string `json:"subject,omitempty"`
}

// Kernel is GET /api/v1/tabib/kernel.
type Kernel struct {
	Kernel    string  `json:"kernel"`
	Previous  string  `json:"previous"`
	Worse     []Worse `json:"worse"` // empty: nothing to say
	CheckedAt string  `json:"checked_at"`
	// Installed: the previous kernel can still be started.
	Installed bool `json:"installed"`
}

// notTheKernel are probes whose outcome moves by itself.
var notTheKernel = []string{proto.ProbeBattery, proto.ProbeFirmware}

// compare lists what is worse in now than in before. A probe that did not
// look before says nothing, and neither does a machine that lacks a part.
func compare(before, now Run) []Worse {
	out := []Worse{}
	for _, r := range now.Results {
		if slices.Contains(notTheKernel, r.Probe) || r.Status == proto.StatusSkipped {
			continue
		}
		i := slices.IndexFunc(before.Results, func(b Result) bool { return b.Probe == r.Probe })
		if i < 0 || before.Results[i].Status == proto.StatusSkipped {
			continue
		}
		had := before.Results[i].Evidence.Findings
		for _, f := range r.Evidence.Findings {
			if f.Level == proto.LevelInfo || slices.ContainsFunc(had, func(h proto.Finding) bool { return h.Code == f.Code && h.Package == f.Package }) ||
				slices.ContainsFunc(out, func(w Worse) bool { return w.Probe == r.Probe && w.Code == f.Code }) {
				continue
			}
			out = append(out, Worse{Probe: r.Probe, Code: f.Code, Subject: f.Subject})
		}
	}
	return out
}

func (s *Store) lastFinished(ctx context.Context, where, kernel string) (Run, error) {
	var id int64
	q := `SELECT id FROM tabib_runs WHERE finished_at IS NOT NULL AND kernel = ? ORDER BY id DESC LIMIT 1`
	if where == "other" {
		q = `SELECT id FROM tabib_runs WHERE finished_at IS NOT NULL AND kernel <> ? ORDER BY id DESC LIMIT 1`
	}
	if err := s.DB.QueryRowContext(ctx, q, kernel).Scan(&id); errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNotFound
	} else if err != nil {
		return Run{}, fmt.Errorf("tabib: kernel: %w", err)
	}
	return s.Run(ctx, id)
}

// SaveKernel stores a comparison.
func (s *Store) SaveKernel(ctx context.Context, k Kernel) error {
	b, err := json.Marshal(k.Worse)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT OR REPLACE INTO tabib_kernels (kernel, previous, worse, checked_at) VALUES (?, ?, ?, ?)`,
		k.Kernel, k.Previous, string(b), k.CheckedAt); err != nil {
		return fmt.Errorf("tabib: kernel: %w", err)
	}
	return nil
}

// Kernel returns a release's comparison, or ErrNotFound. A dismissed one
// lists nothing.
func (s *Store) Kernel(ctx context.Context, release string) (Kernel, error) {
	k := Kernel{Kernel: release, Worse: []Worse{}}
	var worse string
	var dismissed bool
	err := s.DB.QueryRowContext(ctx, `SELECT previous, worse, checked_at, dismissed FROM tabib_kernels WHERE kernel = ?`, release).
		Scan(&k.Previous, &worse, &k.CheckedAt, &dismissed)
	if errors.Is(err, sql.ErrNoRows) {
		return k, ErrNotFound
	} else if err != nil {
		return k, fmt.Errorf("tabib: kernel: %w", err)
	}
	if dismissed {
		return k, nil
	}
	return k, json.Unmarshal([]byte(worse), &k.Worse)
}

func (s *Store) dismissKernel(ctx context.Context, release string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE tabib_kernels SET dismissed = 1 WHERE kernel = ?`, release)
	return err
}

// Delays of Watch: the desktop and the devices come up first.
const (
	trialDelay  = 40 * time.Second
	kernelDelay = 4 * time.Minute
	kernelRetry = 10 * time.Minute
)

// Watch looks once after each start; it ends when there is nothing left to
// do. sleep waits, and is false when ctx ended.
func (s *Service) Watch(ctx context.Context, sleep func(context.Context, time.Duration) bool) {
	if !sleep(ctx, trialDelay) {
		return
	}
	s.checkTrial(ctx)
	if !sleep(ctx, kernelDelay-trialDelay) {
		return
	}
	for range 6 {
		done, err := s.checkKernel(ctx, sleep)
		if err != nil && ctx.Err() == nil {
			s.warn("compare the kernels", err)
		}
		if done || !sleep(ctx, kernelRetry) {
			return
		}
	}
}

// Sleep is Watch's wait.
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (s *Service) tell(ctx context.Context, summary, body string) {
	if s.Notify != nil {
		s.Notify(ctx, summary, body)
	}
}

// checkTrial asks the helper only when the last list had a trial. The call
// alone takes back a trial that did not come up.
func (s *Service) checkTrial(ctx context.Context) {
	known, err := s.Store.Fixes(ctx)
	if err != nil {
		s.warn("read the fixes", err)
		return
	}
	i := slices.IndexFunc(known, func(f proto.Fix) bool { return f.State == proto.FixTrial })
	if i < 0 {
		return
	}
	var now proto.ListFixesResult
	cctx, cancel := context.WithTimeout(ctx, FixTimeout)
	defer cancel()
	if err := s.Fixd.Call(cctx, "ListFixes", proto.ListFixesArgs{}, &now); err != nil {
		s.warn("look at the trial", err)
		return
	}
	if err := s.Store.SaveFixes(ctx, now.Fixes); err != nil {
		s.warn("store the fixes", err)
	}
	s.fixesChanged()
	for _, f := range now.Fixes {
		if f.ID != known[i].ID {
			continue
		}
		switch {
		case f.State == proto.FixTrial && f.Rebooted:
			s.tell(ctx, "A hardware fix is on trial", f.Title+". Check it on the Tabib page: without a passed check, the next start goes back to how it was.")
		case f.State == proto.FixFailed:
			s.tell(ctx, "A hardware fix was not kept", f.Title+". The machine started without it, and nothing of it is left.")
		}
	}
}

func (s *Service) checkKernel(ctx context.Context, sleep func(context.Context, time.Duration) bool) (done bool, err error) {
	release := s.Local.text("proc/sys/kernel/osrelease")
	if release == "" {
		return true, nil
	}
	if _, err := s.Store.Kernel(ctx, release); !errors.Is(err, ErrNotFound) {
		return err == nil, err
	}
	now, err := s.Store.lastFinished(ctx, "this", release)
	if errors.Is(err, ErrNotFound) {
		run, serr := s.Start(ctx)
		if errors.Is(serr, ErrBusy) {
			return false, nil
		}
		if serr != nil {
			return false, serr
		}
		for run.State == StateRunning {
			if !sleep(ctx, 2*time.Second) {
				return true, nil
			}
			if run, err = s.Run(ctx, run.ID); err != nil {
				return false, err
			}
		}
		now, err = s.Store.lastFinished(ctx, "this", release)
	}
	if err != nil {
		return false, err
	}
	k := Kernel{Kernel: release, Worse: []Worse{}, CheckedAt: stamp(s.now())}
	before, err := s.Store.lastFinished(ctx, "other", release)
	switch {
	case err == nil:
		k.Previous, k.Worse = before.Kernel, compare(before, now)
	case !errors.Is(err, ErrNotFound):
		return false, err
	}
	if err := s.Store.SaveKernel(ctx, k); err != nil {
		return false, err
	}
	if len(k.Worse) > 0 {
		s.kernelChanged()
		s.tell(ctx, "The new kernel has new problems", fmt.Sprintf("Since the update to %s, %d hardware checks found something that %s did not have. See the Tabib page.", k.Kernel, len(k.Worse), k.Previous))
	}
	return true, nil
}

func (s *Service) kernelChanged() {
	if s.Pub != nil {
		_ = s.Pub.Publish(Topic, map[string]any{"kernel": true})
	}
}

func (s *Service) kernel(ctx context.Context) (Kernel, error) {
	k, err := s.Store.Kernel(ctx, s.Local.text("proc/sys/kernel/osrelease"))
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	if k.Previous != "" && !strings.ContainsRune(k.Previous, '/') {
		_, serr := os.Stat(s.Local.path("boot/vmlinuz-" + k.Previous))
		k.Installed = serr == nil
	}
	return k, err
}

func (s *Service) handleKernel(w http.ResponseWriter, r *http.Request) {
	k, err := s.kernel(r.Context())
	if err != nil {
		s.warn("read the kernels", err)
		writeError(w, http.StatusInternalServerError, "the comparison could not be read", "")
		return
	}
	writeJSON(w, http.StatusOK, k)
}

func (s *Service) handleKernelDismiss(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.dismissKernel(r.Context(), s.Local.text("proc/sys/kernel/osrelease")); err != nil {
		s.warn("dismiss", err)
		writeError(w, http.StatusInternalServerError, "it could not be stored", "")
		return
	}
	s.kernelChanged()
	w.WriteHeader(http.StatusNoContent)
}

// handleKernelOnce is POST /tabib/kernel/previous: the kernel the comparison
// names, at the next start only. The page sends no name of its own.
func (s *Service) handleKernelOnce(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !body.Confirm {
		writeError(w, http.StatusConflict, "this changes the next start: confirm it", "confirm")
		return
	}
	k, err := s.kernel(r.Context())
	if err != nil || !k.Installed {
		writeError(w, http.StatusConflict, "the previous kernel is not installed", "kernel_gone")
		return
	}
	var res proto.StartKernelOnceResult
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute) // the password dialog
	defer cancel()
	if err := s.Fixd.Call(ctx, "StartKernelOnce", proto.StartKernelOnceArgs{Kernel: k.Previous}, &res); err != nil {
		switch code, _ := reason(err); code {
		case "not_authorized":
			writeError(w, http.StatusForbidden, "the password was not given, so nothing was changed", code)
		case "boot_unsafe", "boot_unsupported":
			writeError(w, http.StatusConflict, "this boot loader cannot start another kernel once", code)
		default:
			writeError(w, http.StatusConflict, "the next start could not be changed", code)
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}
