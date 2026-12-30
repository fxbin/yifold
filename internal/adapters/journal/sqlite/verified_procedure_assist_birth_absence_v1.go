package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const verifiedProcedureBirthJournalMaxBytesV1 int64 = 128 << 20

var verifiedProcedureBirthRunIDV1 = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var verifiedProcedureBirthEventIDV1 = regexp.MustCompile(`^evt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func sameVerifiedProcedureJournalFileV1(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

type verifiedProcedureJournalColdPinV1 struct{ file, dir os.FileInfo }

func observeVerifiedProcedureJournalV1(path string) (verifiedProcedureJournalColdPinV1, error) {
	var zero verifiedProcedureJournalColdPinV1
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return zero, ErrConflict
	}
	canonical, e := filepath.EvalSymlinks(path)
	if e != nil || canonical != path {
		return zero, ErrConflict
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) {
			return zero, ErrConflict
		}
	}
	f, e := os.Lstat(path)
	if e != nil || !f.Mode().IsRegular() || f.Mode().Perm()&0022 != 0 || f.Size() < 1 || f.Size() > verifiedProcedureBirthJournalMaxBytesV1 {
		return zero, ErrConflict
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil || !dir.IsDir() {
		return zero, ErrConflict
	}
	return verifiedProcedureJournalColdPinV1{f, dir}, nil
}
func (p verifiedProcedureJournalColdPinV1) same(q verifiedProcedureJournalColdPinV1) bool {
	return sameVerifiedProcedureJournalFileV1(p.file, q.file) && sameVerifiedProcedureJournalFileV1(p.dir, q.dir)
}
func verifiedProcedureJournalHashV1(ctx context.Context, f *os.File, pin os.FileInfo) ([32]byte, error) {
	var zero [32]byte
	opened, e := f.Stat()
	if e != nil || !sameVerifiedProcedureJournalFileV1(pin, opened) {
		return zero, ErrConflict
	}
	r := io.NewSectionReader(f, 0, pin.Size())
	h := sha256.New()
	buf := make([]byte, 128<<10)
	var read int64
	for {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		n, e := r.Read(buf)
		if n > 0 {
			read += int64(n)
			if _, we := h.Write(buf[:n]); we != nil {
				return zero, we
			}
		}
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil || n == 0 {
			return zero, errors.Join(ErrConflict, e)
		}
	}
	if read != pin.Size() {
		return zero, ErrConflict
	}
	after, e := f.Stat()
	if e != nil || !sameVerifiedProcedureJournalFileV1(pin, after) || ctx.Err() != nil {
		return zero, ErrConflict
	}
	copy(zero[:], h.Sum(nil))
	return zero, nil
}

// Validate exact existing native journal schema without migrations, opening
// a writable handle, or enumerating any Run body. The existing optional
// host recovery-fence table is accepted only in its exact original shape.
func verifyVerifiedProcedureJournalSchemaV1(ctx context.Context, tx *sql.Tx) error {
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

// RequireColdVerifiedProcedureBirthAbsenceV1 verifies factual absence of
// both prospective IDs in the actual existing caller-pinned cold Journal.
// A global EventID lookup is independent of RunID, never filtered to the
// selected source. It creates no Run, marker, reservation or authority; the
// native first birth path must separately recheck current exact ownership.
func RequireColdVerifiedProcedureBirthAbsenceV1(ctx context.Context, path string, expected os.FileInfo, workspace string, runID domain.RunID, eventID string) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || !contract.ValidEvidenceDigest(workspace) || !verifiedProcedureBirthRunIDV1.MatchString(string(runID)) || !verifiedProcedureBirthEventIDV1.MatchString(eventID) {
		return ErrConflict
	}
	before, e := observeVerifiedProcedureJournalV1(path)
	if e != nil || !sameVerifiedProcedureJournalFileV1(expected, before.file) {
		return errors.Join(ErrConflict, e)
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	hash, e := verifiedProcedureJournalHashV1(ctx, f, before.file)
	if e != nil {
		return e
	}
	after, e := observeVerifiedProcedureJournalV1(path)
	if e != nil || !before.same(after) {
		return ErrConflict
	}
	db, e := sql.Open("sqlite", readOnlyDSN(path)+"&immutable=1")
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		ce := db.Close()
		actual, he := verifiedProcedureJournalHashV1(ctx, f, before.file)
		last, pe := observeVerifiedProcedureJournalV1(path)
		if ce != nil || he != nil || pe != nil || actual != hash || !before.same(last) || ctx.Err() != nil {
			err = errors.Join(err, ErrConflict, ce, he, pe, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyVerifiedProcedureJournalSchemaV1(ctx, tx); e != nil {
		return e
	}
	var found int
	// A known original workspace must exist; a foreign/mixed file is not
	// authority even if its candidate identities happen to be absent.
	if e = tx.QueryRowContext(ctx, "SELECT 1 FROM events WHERE workspace_hash=? AND event_type=? LIMIT 1", workspace, domain.EventRunCreated).Scan(&found); e != nil {
		return errors.Join(ErrConflict, e)
	}
	if e = tx.QueryRowContext(ctx, "SELECT 1 FROM events WHERE workspace_hash<>? LIMIT 1", workspace).Scan(&found); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(ErrConflict, e)
	}
	if e = tx.QueryRowContext(ctx, "SELECT 1 FROM events WHERE run_id=? LIMIT 1", runID).Scan(&found); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(ErrConflict, e)
	}
	if e = tx.QueryRowContext(ctx, "SELECT 1 FROM events WHERE event_id=? LIMIT 1", eventID).Scan(&found); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(ErrConflict, e)
	}
	return tx.Rollback()
}
