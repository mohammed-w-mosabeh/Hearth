package store

import (
	"context"
	"fmt"
)

// FileBackup is one file_backups row. Times are unix milliseconds, 0 for
// never.
type FileBackup struct {
	ID, Spec, Host                    string
	MadeAt, ReadyAt, KitAt, ClearedAt int64
	KitWhere                          string
}

// FileBackupRun is one file_backup_runs row; Data is JSON.
type FileBackupRun struct {
	ID           int64
	Backup       string
	Started      int64
	Result, Data string
}

// maxFileBackupRuns is how many runs of a backup stay in the history.
const maxFileBackupRuns = 500

// FileBackups lists the backups, oldest first.
func (db *DB) FileBackups(ctx context.Context) ([]FileBackup, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, spec, host, made_at, ready_at, kit_at, kit_where, cleared_at FROM file_backups ORDER BY made_at, id`)
	if err != nil {
		return nil, fmt.Errorf("store: file backups: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []FileBackup{}
	for rows.Next() {
		var b FileBackup
		if err := rows.Scan(&b.ID, &b.Spec, &b.Host, &b.MadeAt, &b.ReadyAt, &b.KitAt, &b.KitWhere, &b.ClearedAt); err != nil {
			return nil, fmt.Errorf("store: file backups: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// PutFileBackup adds or replaces a backup.
func (db *DB) PutFileBackup(ctx context.Context, b FileBackup) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO file_backups (id, spec, host, made_at, ready_at, kit_at, kit_where, cleared_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET spec = excluded.spec, ready_at = excluded.ready_at, kit_at = excluded.kit_at, kit_where = excluded.kit_where, cleared_at = excluded.cleared_at`,
		b.ID, b.Spec, b.Host, b.MadeAt, b.ReadyAt, b.KitAt, b.KitWhere, b.ClearedAt); err != nil {
		return fmt.Errorf("store: put file backup: %w", err)
	}
	return nil
}

// DeleteFileBackup deletes a backup and its history here.
func (db *DB) DeleteFileBackup(ctx context.Context, id string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM file_backup_runs WHERE backup = ?`, id); err != nil {
		return fmt.Errorf("store: delete file backup: %w", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM file_backup_tests WHERE backup = ?`, id); err != nil {
		return fmt.Errorf("store: delete file backup: %w", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM file_backups WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: delete file backup: %w", err)
	}
	return nil
}

// AddFileBackupRun stores a run and drops the oldest beyond the limit.
func (db *DB) AddFileBackupRun(ctx context.Context, r FileBackupRun) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO file_backup_runs (backup, started, result, data) VALUES (?, ?, ?, ?)`, r.Backup, r.Started, r.Result, r.Data); err != nil {
		return fmt.Errorf("store: add file backup run: %w", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM file_backup_runs WHERE backup = ? AND id NOT IN (SELECT id FROM file_backup_runs WHERE backup = ? ORDER BY started DESC, id DESC LIMIT ?)`,
		r.Backup, r.Backup, maxFileBackupRuns); err != nil {
		return fmt.Errorf("store: trim file backup runs: %w", err)
	}
	return nil
}

// FileBackupRuns lists the last runs of a backup, newest first.
func (db *DB) FileBackupRuns(ctx context.Context, id string, limit int) ([]FileBackupRun, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, backup, started, result, data FROM file_backup_runs WHERE backup = ? ORDER BY started DESC, id DESC LIMIT ?`, id, limit)
	if err != nil {
		return nil, fmt.Errorf("store: file backup runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []FileBackupRun{}
	for rows.Next() {
		var r FileBackupRun
		if err := rows.Scan(&r.ID, &r.Backup, &r.Started, &r.Result, &r.Data); err != nil {
			return nil, fmt.Errorf("store: file backup runs: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FileBackupTest is one file_backup_tests row; Data is JSON.
type FileBackupTest struct {
	ID           int64
	Backup, Kind string
	Started      int64
	Result, Data string
}

// AddFileBackupTest stores a test and drops the oldest beyond the limit.
func (db *DB) AddFileBackupTest(ctx context.Context, t FileBackupTest) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO file_backup_tests (backup, kind, started, result, data) VALUES (?, ?, ?, ?, ?)`, t.Backup, t.Kind, t.Started, t.Result, t.Data); err != nil {
		return fmt.Errorf("store: add file backup test: %w", err)
	}
	// By kind, so that the daily tests do not push out the rare ones.
	if _, err := db.ExecContext(ctx, `DELETE FROM file_backup_tests WHERE backup = ? AND kind = ? AND id NOT IN (SELECT id FROM file_backup_tests WHERE backup = ? AND kind = ? ORDER BY started DESC, id DESC LIMIT ?)`,
		t.Backup, t.Kind, t.Backup, t.Kind, maxFileBackupRuns); err != nil {
		return fmt.Errorf("store: trim file backup tests: %w", err)
	}
	return nil
}

// FileBackupTests lists the last tests of each kind of a backup, newest first.
func (db *DB) FileBackupTests(ctx context.Context, id string, each int) ([]FileBackupTest, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, backup, kind, started, result, data FROM (
			SELECT *, row_number() OVER (PARTITION BY kind ORDER BY started DESC, id DESC) AS n FROM file_backup_tests WHERE backup = ?)
		WHERE n <= ? ORDER BY started DESC, id DESC`, id, each)
	if err != nil {
		return nil, fmt.Errorf("store: file backup tests: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []FileBackupTest{}
	for rows.Next() {
		var t FileBackupTest
		if err := rows.Scan(&t.ID, &t.Backup, &t.Kind, &t.Started, &t.Result, &t.Data); err != nil {
			return nil, fmt.Errorf("store: file backup tests: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
