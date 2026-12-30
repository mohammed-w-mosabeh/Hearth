package store

import (
	"context"
	"fmt"
)

// FlatpakRights is one flatpak_rights row; Rights and Gained are JSON.
type FlatpakRights struct {
	App, Rights, Gained string
	At                  int64
}

// FlatpakChange is one flatpak_changes row; What and Steps are JSON.
type FlatpakChange struct {
	ID          int64
	App         string
	At          int64
	What, Steps string
	Undone      int64
}

// maxFlatpakChanges is how many changes stay.
const maxFlatpakChanges = 500

// FlatpakRights lists what each app asked for when it was last seen.
func (db *DB) FlatpakRights(ctx context.Context) (map[string]FlatpakRights, error) {
	rows, err := db.QueryContext(ctx, `SELECT app, rights, gained, at FROM flatpak_rights`)
	if err != nil {
		return nil, fmt.Errorf("store: flatpak rights: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]FlatpakRights{}
	for rows.Next() {
		var r FlatpakRights
		if err := rows.Scan(&r.App, &r.Rights, &r.Gained, &r.At); err != nil {
			return nil, fmt.Errorf("store: flatpak rights: %w", err)
		}
		out[r.App] = r
	}
	return out, rows.Err()
}

// PutFlatpakRights adds or replaces a row.
func (db *DB) PutFlatpakRights(ctx context.Context, r FlatpakRights) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO flatpak_rights (app, rights, gained, at) VALUES (?, ?, ?, ?)
		ON CONFLICT (app) DO UPDATE SET rights = excluded.rights, gained = excluded.gained, at = excluded.at`, r.App, r.Rights, r.Gained, r.At); err != nil {
		return fmt.Errorf("store: put flatpak rights: %w", err)
	}
	return nil
}

// DeleteFlatpakRights forgets an app that is gone.
func (db *DB) DeleteFlatpakRights(ctx context.Context, app string) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM flatpak_rights WHERE app = ?`, app); err != nil {
		return fmt.Errorf("store: delete flatpak rights: %w", err)
	}
	return nil
}

// AddFlatpakChange stores a change and gives its ID.
func (db *DB) AddFlatpakChange(ctx context.Context, c FlatpakChange) (int64, error) {
	res, err := db.ExecContext(ctx, `INSERT INTO flatpak_changes (app, at, what, steps) VALUES (?, ?, ?, ?)`, c.App, c.At, c.What, c.Steps)
	if err != nil {
		return 0, fmt.Errorf("store: add flatpak change: %w", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM flatpak_changes WHERE id NOT IN (SELECT id FROM flatpak_changes ORDER BY id DESC LIMIT ?)`, maxFlatpakChanges); err != nil {
		return 0, fmt.Errorf("store: trim flatpak changes: %w", err)
	}
	return res.LastInsertId()
}

// DropFlatpakChange forgets a change that did not happen.
func (db *DB) DropFlatpakChange(ctx context.Context, id int64) error {
	if _, err := db.ExecContext(ctx, `DELETE FROM flatpak_changes WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: drop flatpak change: %w", err)
	}
	return nil
}

// FlatpakChanges lists the changes, newest first.
func (db *DB) FlatpakChanges(ctx context.Context) ([]FlatpakChange, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, app, at, what, steps, undone FROM flatpak_changes ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: flatpak changes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []FlatpakChange{}
	for rows.Next() {
		var c FlatpakChange
		if err := rows.Scan(&c.ID, &c.App, &c.At, &c.What, &c.Steps, &c.Undone); err != nil {
			return nil, fmt.Errorf("store: flatpak changes: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UndoneFlatpakChange marks a change as undone.
func (db *DB) UndoneFlatpakChange(ctx context.Context, id, at int64) error {
	if _, err := db.ExecContext(ctx, `UPDATE flatpak_changes SET undone = ? WHERE id = ?`, at, id); err != nil {
		return fmt.Errorf("store: undone flatpak change: %w", err)
	}
	return nil
}
