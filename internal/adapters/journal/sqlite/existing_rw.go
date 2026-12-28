package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OpenExistingReadWriteContext opens the already observed regular original DB
// without creating the database or applying migrations. Caller holds the
// existing workspace lease and checks workspace/root identity. SQLite may
// maintain WAL/SHM as it normally does; this is not a filesystem zero-write claim.
func OpenExistingReadWriteContext(ctx context.Context, path string, expected os.FileInfo) (*Journal, error) {
	bad := errors.New("existing current journal not confirmed")
	if ctx == nil || ctx.Err() != nil || !filepath.IsAbs(path) || filepath.Clean(path) != path || expected == nil || !expected.Mode().IsRegular() {
		return nil, bad
	}
	same := func() bool {
		i, e := os.Lstat(path)
		return e == nil && i.Mode().IsRegular() && i.Mode() == expected.Mode() && os.SameFile(i, expected)
	}
	if !same() {
		return nil, bad
	}
	// Reuse established platform URI path encoding, not sqlite.Open's
	// intentionally non-URI create/migrate path.
	ro := readOnlyDSN(path)
	if !strings.HasSuffix(ro, "?mode=ro") {
		return nil, bad
	}
	db, e := sql.Open("sqlite", strings.TrimSuffix(ro, "?mode=ro")+"?mode=rw&_txlock=immediate")
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	failed := true
	defer func() {
		if failed {
			_ = db.Close()
		}
	}()
	if e = db.PingContext(ctx); e != nil || !same() {
		return nil, errors.Join(bad, e)
	}
	var mode string
	var version int
	if e = db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); e != nil || mode != "wal" {
		return nil, errors.Join(bad, e)
	}
	if e = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil || version != 1 {
		return nil, errors.Join(bad, e)
	}
	var n int
	var name, hash, applied string
	if e = db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&n); e != nil || n != 1 {
		return nil, errors.Join(bad, e)
	}
	if e = db.QueryRowContext(ctx, "SELECT name,sha256,applied_at FROM schema_migrations WHERE version=1").Scan(&name, &hash, &applied); e != nil || name != "001_event_journal_v1" || hash != "yifold-schema-v1-event-journal" {
		return nil, errors.Join(bad, e)
	}
	if stamp, e := time.Parse(time.RFC3339Nano, applied); e != nil || stamp.IsZero() {
		return nil, bad
	}
	// Require current authoritative event and migration table/index schema.
	// Unrelated host recovery fence table may legitimately exist; this use
	// neither accesses it nor allows any trigger attached to our event table.
	expectedSQL := map[string]string{
		"schema_migrations":       "CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY,name TEXT NOT NULL,sha256 TEXT NOT NULL,applied_at TEXT NOT NULL)",
		"events":                  "CREATE TABLE events(run_id TEXT NOT NULL,workspace_hash TEXT NOT NULL,seq INTEGER NOT NULL,event_id TEXT NOT NULL UNIQUE,schema_version INTEGER NOT NULL,occurred_at TEXT NOT NULL,event_type TEXT NOT NULL,turn_id TEXT,operation_id TEXT,attempt_id TEXT,payload_json BLOB NOT NULL,prev_hash TEXT NOT NULL,event_hash TEXT NOT NULL,PRIMARY KEY (run_id, seq))",
		"events_by_operation":     "CREATE INDEX events_by_operation ON events(run_id, operation_id, seq) WHERE operation_id IS NOT NULL",
		"events_by_workspace_run": "CREATE INDEX events_by_workspace_run ON events(workspace_hash, run_id, seq)",
	}
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }
	for object, want := range expectedSQL {
		var got string
		if e = db.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE name=?", object).Scan(&got); e != nil || norm(got) != norm(want) {
			return nil, errors.Join(bad, e)
		}
	}
	if e = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='trigger' AND lower(tbl_name)='events'").Scan(&n); e != nil || n != 0 {
		return nil, errors.Join(bad, e)
	}
	// Connection-scoped durability only; journal_mode above is a read, no DDL.
	for _, statement := range []string{"PRAGMA synchronous = FULL", "PRAGMA foreign_keys = ON", "PRAGMA busy_timeout = 5000"} {
		if _, e = db.ExecContext(ctx, statement); e != nil {
			return nil, e
		}
	}
	if ctx.Err() != nil || !same() {
		return nil, bad
	}
	failed = false
	return &Journal{db: db}, nil
}
