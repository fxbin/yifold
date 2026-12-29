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

// Neutral original Journal physical observations and exact known schema. An
// explicit checkpointed observer may read only a pinned zero WAL/exact SHM;
// neither this leaf nor the marker parser owns execution or a memory Run.
type nativeSelectedMarkerPinV1 struct{ file, dir, wal, shm os.FileInfo }

func observeNativeSelectedMarkerPinV1(path string, allowEmpty bool) (nativeSelectedMarkerPinV1, error) {
	var zero nativeSelectedMarkerPinV1
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return zero, ErrConflict
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return zero, errors.Join(ErrConflict, e)
	}
	if _, e := os.Lstat(path + "-journal"); !errors.Is(e, os.ErrNotExist) {
		return zero, errors.Join(ErrConflict, e)
	}
	wal, we := os.Lstat(path + "-wal")
	shm, se := os.Lstat(path + "-shm")
	if !errors.Is(we, os.ErrNotExist) || !errors.Is(se, os.ErrNotExist) {
		if !allowEmpty || we != nil || se != nil || !wal.Mode().IsRegular() || !shm.Mode().IsRegular() || wal.Size() != 0 || shm.Size() != 32768 {
			return zero, ErrConflict
		}
	}
	f, e := os.Lstat(path)
	if e != nil || !f.Mode().IsRegular() || f.Size() <= 0 || !verifiedProcedureMarkerModeV1(f, allowEmpty) {
		return zero, errors.Join(ErrConflict, e)
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil || !dir.IsDir() {
		return zero, errors.Join(ErrConflict, e)
	}
	return nativeSelectedMarkerPinV1{f, dir, wal, shm}, nil
}
func (p nativeSelectedMarkerPinV1) same(q nativeSelectedMarkerPinV1) bool {
	return sameNativeSelectedMarkerFileV1(p.file, q.file) && sameNativeSelectedMarkerFileV1(p.dir, q.dir) && sameOptionalNativeSelectedMarkerFileV1(p.wal, q.wal) && sameOptionalNativeSelectedMarkerFileV1(p.shm, q.shm)
}

func sameNativeSelectedMarkerFileV1(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func sameOptionalNativeSelectedMarkerFileV1(a, b os.FileInfo) bool {
	return a == nil && b == nil || sameNativeSelectedMarkerFileV1(a, b)
}
func nativeSelectedMarkerSideFDV1(fd *os.File, pin os.FileInfo) bool {
	actual, e := fd.Stat()
	return e == nil && sameNativeSelectedMarkerFileV1(pin, actual) && verifiedProcedureMarkerOwnerV1(fd, actual)
}

func verifyNativeSelectedMarkerJournalSchemaV1(ctx context.Context, tx *sql.Tx) error {
	var version, count int
	if e := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil || version != 1 {
		return errors.Join(ErrConflict, e)
	}
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&count); e != nil || count != 1 {
		return errors.Join(ErrConflict, e)
	}
	var name, hash, applied string
	if e := tx.QueryRowContext(ctx, "SELECT name,sha256,applied_at FROM schema_migrations WHERE version=1").Scan(&name, &hash, &applied); e != nil || name != "001_event_journal_v1" || hash != "yifold-schema-v1-event-journal" {
		return errors.Join(ErrConflict, e)
	}
	if ts, e := time.Parse(time.RFC3339Nano, applied); e != nil || ts.IsZero() {
		return ErrConflict
	}
	type shape struct{ kind, table, sql string }
	expected := map[string]shape{
		"schema_migrations":         {"table", "schema_migrations", "CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY,name TEXT NOT NULL,sha256 TEXT NOT NULL,applied_at TEXT NOT NULL)"},
		"events":                    {"table", "events", "CREATE TABLE events(run_id TEXT NOT NULL,workspace_hash TEXT NOT NULL,seq INTEGER NOT NULL,event_id TEXT NOT NULL UNIQUE,schema_version INTEGER NOT NULL,occurred_at TEXT NOT NULL,event_type TEXT NOT NULL,turn_id TEXT,operation_id TEXT,attempt_id TEXT,payload_json BLOB NOT NULL,prev_hash TEXT NOT NULL,event_hash TEXT NOT NULL,PRIMARY KEY (run_id, seq))"},
		"events_by_operation":       {"index", "events", "CREATE INDEX events_by_operation ON events(run_id, operation_id, seq) WHERE operation_id IS NOT NULL"},
		"events_by_workspace_run":   {"index", "events", "CREATE INDEX events_by_workspace_run ON events(workspace_hash, run_id, seq)"},
		"sqlite_autoindex_events_1": {"index", "events", ""},
		"sqlite_autoindex_events_2": {"index", "events", ""},
	}
	optional := map[string]shape{
		"host_recovery_fences":                    {"table", "host_recovery_fences", "CREATE TABLE host_recovery_fences(workspace_hash TEXT NOT NULL,run_id TEXT NOT NULL,operation_id TEXT NOT NULL,started_hash TEXT NOT NULL,actor TEXT NOT NULL,generation INTEGER NOT NULL,reconciled_hash TEXT NOT NULL,PRIMARY KEY (run_id, operation_id),CHECK ((generation = 1 AND reconciled_hash = '') OR (generation = 2 AND length(reconciled_hash) = 64)))"},
		"sqlite_autoindex_host_recovery_fences_1": {"index", "host_recovery_fences", ""},
	}
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }
	rows, e := tx.QueryContext(ctx, "SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY name LIMIT ?", len(expected)+len(optional)+1)
	if e != nil {
		return e
	}
	defer rows.Close()
	seenOptional := 0
	for rows.Next() {
		var kind, object, table string
		var body sql.NullString
		if e = rows.Scan(&kind, &object, &table, &body); e != nil {
			return e
		}
		wanted, ok := expected[object]
		if ok {
			delete(expected, object)
		} else {
			wanted, ok = optional[object]
			if ok {
				delete(optional, object)
				seenOptional++
			}
		}
		if !ok || kind != wanted.kind || table != wanted.table || body.Valid != (wanted.sql != "") || norm(body.String) != norm(wanted.sql) {
			return ErrConflict
		}
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil || len(expected) != 0 || seenOptional != 0 && seenOptional != 2 {
		return errors.Join(ErrConflict, e)
	}
	return nil
}
