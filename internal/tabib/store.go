// Package tabib is Tabib's Hearth side (docs/specs/hissa-tabib.md, Phase
// 3): it asks hearth-fixd for the machine fingerprint and runs its probes
// one after another, keeps both in hearth.db, publishes progress on the
// WebSocket topic "tabib", and serves /api/v1/tabib/*. hearthd never runs
// as root: everything the probes read, hearth-fixd reads (SECURITY S26).
package tabib

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/proto"
)

// ErrNotFound is returned when there is no such row.
var ErrNotFound = errors.New("tabib: not found")

// KeepRuns is how many runs hearth.db keeps.
const KeepRuns = 50

// Run states.
const (
	StateRunning     = "running"
	StateFinished    = "finished"
	StateInterrupted = "interrupted" // hearthd stopped during the run
)

// Machine is a stored fingerprint.
type Machine struct {
	ID         int64                  `json:"id"`
	CapturedAt string                 `json:"captured_at"`
	Machine    proto.GetMachineResult `json:"machine"`
}

// Result is one probe's outcome in a run.
type Result struct {
	Probe    string         `json:"probe"`
	Status   string         `json:"status"`
	Evidence proto.Evidence `json:"evidence"`
}

// Run is one diagnosis. In a list, Results is left out and Counts tells
// how it went.
type Run struct {
	ID         int64          `json:"id"`
	Kernel     string         `json:"kernel"`
	StartedAt  string         `json:"started_at"`
	FinishedAt string         `json:"finished_at,omitempty"`
	State      string         `json:"state"`
	Counts     map[string]int `json:"counts"`
	Probes     []string       `json:"probes,omitempty"` // every probe of a run, in order
	Results    []Result       `json:"results,omitempty"`
}

// Store reads and writes Tabib's tables (migration 0027).
type Store struct {
	DB *sql.DB
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// SaveMachine stores m under its hash and returns its id.
func (s *Store) SaveMachine(ctx context.Context, m proto.GetMachineResult, now time.Time) (int64, error) {
	gpus, err := json.Marshal(m.GPUs)
	if err != nil {
		return 0, err
	}
	all, err := json.Marshal(m)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.DB.QueryRowContext(ctx, `INSERT INTO tabib_machines
		(machine_hash, sys_vendor, product_name, product_version, board_name, bios_version, cpu, gpus, fingerprint, captured_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (machine_hash) DO UPDATE SET sys_vendor = excluded.sys_vendor, product_name = excluded.product_name,
			product_version = excluded.product_version, board_name = excluded.board_name, bios_version = excluded.bios_version,
			cpu = excluded.cpu, gpus = excluded.gpus, fingerprint = excluded.fingerprint, captured_at = excluded.captured_at
		RETURNING id`,
		m.MachineHash, m.SysVendor, m.ProductName, m.ProductVersion, m.BoardName, m.BIOSVersion, m.CPU,
		string(gpus), string(all), stamp(now)).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("tabib: machine: %w", err)
	}
	return id, nil
}

// LastMachine is the fingerprint taken last, or ErrNotFound.
func (s *Store) LastMachine(ctx context.Context) (Machine, error) {
	var m Machine
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT id, captured_at, fingerprint FROM tabib_machines ORDER BY captured_at DESC, id DESC LIMIT 1`).
		Scan(&m.ID, &m.CapturedAt, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	} else if err != nil {
		return m, fmt.Errorf("tabib: machine: %w", err)
	}
	return m, json.Unmarshal([]byte(raw), &m.Machine)
}

// NewRun starts a run and drops the oldest beyond KeepRuns.
func (s *Store) NewRun(ctx context.Context, machine int64, kernel string, now time.Time) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO tabib_runs (machine_id, kernel, started_at) VALUES (?, ?, ?)`, machine, kernel, stamp(now))
	if err != nil {
		return 0, fmt.Errorf("tabib: run: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM tabib_runs WHERE id NOT IN (SELECT id FROM tabib_runs ORDER BY id DESC LIMIT ?)`, KeepRuns); err != nil {
		return 0, fmt.Errorf("tabib: prune: %w", err)
	}
	return id, nil
}

// SaveResult stores one probe's outcome.
func (s *Store) SaveResult(ctx context.Context, run int64, r Result) error {
	ev, err := json.Marshal(r.Evidence)
	if err != nil {
		return err
	}
	var ref any
	if len(r.Evidence.Log) > 0 {
		ref = "journal:kernel"
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO tabib_results (run_id, probe_key, status, evidence, log_ref) VALUES (?, ?, ?, ?, ?)`,
		run, r.Probe, r.Status, string(ev), ref); err != nil {
		return fmt.Errorf("tabib: result: %w", err)
	}
	return nil
}

// FinishRun records the end of a run.
func (s *Store) FinishRun(ctx context.Context, run int64, now time.Time) error {
	if _, err := s.DB.ExecContext(ctx, `UPDATE tabib_runs SET finished_at = ? WHERE id = ?`, stamp(now), run); err != nil {
		return fmt.Errorf("tabib: finish: %w", err)
	}
	return nil
}

func state(finished sql.NullString) string {
	if finished.Valid {
		return StateFinished
	}
	return StateInterrupted // Service knows the one that is running
}

// Runs lists the newest runs, without their results.
func (s *Store) Runs(ctx context.Context, limit int) ([]Run, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.kernel, r.started_at, r.finished_at, t.status, count(t.status)
		FROM (SELECT * FROM tabib_runs ORDER BY id DESC LIMIT ?) r LEFT JOIN tabib_results t ON t.run_id = r.id
		GROUP BY r.id, t.status ORDER BY r.id DESC`, limit)
	if err != nil {
		return nil, fmt.Errorf("tabib: runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Run{}
	for rows.Next() {
		var r Run
		var fin, status sql.NullString
		var n int
		if err := rows.Scan(&r.ID, &r.Kernel, &r.StartedAt, &fin, &status, &n); err != nil {
			return nil, fmt.Errorf("tabib: runs: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].ID != r.ID {
			r.FinishedAt, r.State, r.Counts = fin.String, state(fin), map[string]int{}
			out = append(out, r)
		}
		if status.Valid {
			out[len(out)-1].Counts[status.String] = n
		}
	}
	return out, rows.Err()
}

// Run returns one run with its results in the order they ran.
func (s *Store) Run(ctx context.Context, id int64) (Run, error) {
	r := Run{ID: id, Counts: map[string]int{}, Probes: proto.Probes, Results: []Result{}}
	var fin sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT kernel, started_at, finished_at FROM tabib_runs WHERE id = ?`, id).
		Scan(&r.Kernel, &r.StartedAt, &fin)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	} else if err != nil {
		return r, fmt.Errorf("tabib: run: %w", err)
	}
	r.FinishedAt, r.State = fin.String, state(fin)
	rows, err := s.DB.QueryContext(ctx, `SELECT probe_key, status, evidence FROM tabib_results WHERE run_id = ?`, id)
	if err != nil {
		return r, fmt.Errorf("tabib: results: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var res Result
		var ev string
		if err := rows.Scan(&res.Probe, &res.Status, &ev); err != nil {
			return r, fmt.Errorf("tabib: results: %w", err)
		}
		if err := json.Unmarshal([]byte(ev), &res.Evidence); err != nil {
			return r, fmt.Errorf("tabib: results: %w", err)
		}
		r.Results = append(r.Results, res)
		r.Counts[res.Status]++
	}
	slices.SortStableFunc(r.Results, func(a, b Result) int {
		return slices.Index(proto.Probes, a.Probe) - slices.Index(proto.Probes, b.Probe)
	})
	return r, rows.Err()
}
