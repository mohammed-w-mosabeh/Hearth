package store

import (
	"context"
	"fmt"
	"time"
)

// maxMCPCalls is how many calls of AI clients stay listed; older ones are in
// the audit log only.
const maxMCPCalls = 5000

// MCPCall is one mcp_calls row.
type MCPCall struct {
	ID, Time           int64 // Time in Unix ms
	Client, Tool, Args string
	Bytes              int
	Millis             int64
	Result             string
}

// AddMCPCall records c in the list and in the audit log, or in neither.
func (db *DB) AddMCPCall(ctx context.Context, uid int, c MCPCall) (id int64, err error) {
	hash, err := ParamsHash(c.Args)
	if err != nil {
		return 0, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("store: mcp call: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO mcp_calls (ts, client, tool, args, bytes, ms, result) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.Time, c.Client, c.Tool, c.Args, c.Bytes, c.Millis, c.Result)
	if err != nil {
		return 0, fmt.Errorf("store: mcp call: %w", err)
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, fmt.Errorf("store: mcp call: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_calls WHERE id <= ?`, id-maxMCPCalls); err != nil {
		return 0, fmt.Errorf("store: mcp call: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO audit_log (ts, origin, uid, action, target, params_hash, result) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		time.Now().UnixMilli(), string(OriginLocal), uid, MCPCallAction, c.Client+"/"+c.Tool, hash, fmt.Sprintf("%s: %d bytes", c.Result, c.Bytes)); err != nil {
		return 0, fmt.Errorf("store: mcp call: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: mcp call: %w", err)
	}
	return id, nil
}

// MCPCallAction is the audit log's word for a call of an AI client. It is a
// read, so AuditBetween, which feeds the timeline and the reports, leaves it
// out.
const MCPCallAction = "mcp.call"

// MCPCalls returns the calls before an ID (0: all), the newest first.
func (db *DB) MCPCalls(ctx context.Context, before int64, limit int) ([]MCPCall, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, ts, client, tool, args, bytes, ms, result FROM mcp_calls
		WHERE ? = 0 OR id < ? ORDER BY id DESC LIMIT ?`, before, before, limit)
	if err != nil {
		return nil, fmt.Errorf("store: mcp calls: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []MCPCall{}
	for rows.Next() {
		var c MCPCall
		if err := rows.Scan(&c.ID, &c.Time, &c.Client, &c.Tool, &c.Args, &c.Bytes, &c.Millis, &c.Result); err != nil {
			return nil, fmt.Errorf("store: mcp calls: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
