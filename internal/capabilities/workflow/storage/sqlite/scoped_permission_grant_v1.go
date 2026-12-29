//go:build darwin || linux

package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

const (
	scopedPermissionLedgerApplicationIDV1 = 0x59535031
	scopedPermissionLedgerSchemaV1        = 1
	scopedPermissionLedgerFileMaxV1       = 64 << 20
	scopedPermissionGrantSQLV1            = `CREATE TABLE scoped_permission_grant_v1 (
        singleton INTEGER PRIMARY KEY CHECK(singleton=1),
        digest TEXT NOT NULL,
        body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 69632)
    )`
	scopedPermissionEventSQLV1 = `CREATE TABLE scoped_permission_event_v1 (
        seq INTEGER PRIMARY KEY CHECK(seq BETWEEN 1 AND 4097),
        event_hash TEXT NOT NULL UNIQUE,
        body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 8192)
    )`
)

var ErrScopedPermissionLedgerUnconfirmedV1 = errors.New("scoped permission ledger commit or cold readback unconfirmed; do not retry")

// ScopedPermissionLedgerPinV1 is the original physical ledger identity returned
// at issuance. It is not authentication and may not be minted from a cold file.
type ScopedPermissionLedgerPinV1 struct {
	Device, Inode, DirectoryDevice, DirectoryInode uint64
	ScopeKey, GrantDigest                          string
}
type ScopedPermissionLedgerReadV1 struct {
	Grant    contract.ScopedPermissionGrantV1
	Events   []contract.ScopedPermissionLedgerEventV1
	Snapshot contract.ScopedPermissionLedgerSnapshotV1
}
type ScopedPermissionLedgerReceiptV1 struct {
	Attempted contract.ScopedPermissionLedgerEventV1
	Confirmed bool
	Head      contract.ScopedPermissionHeadV1
}

func ScopedPermissionLedgerFilenameV1(g contract.ScopedPermissionGrantV1) (string, error) {
	key, e := g.ScopeKey()
	if e != nil {
		return "", e
	}
	return "scoped-permission-v1-" + strings.TrimPrefix(key, "sha256:") + ".db", nil
}
func scopedPermissionLedgerPathV1(path string, g contract.ScopedPermissionGrantV1) error {
	name, e := ScopedPermissionLedgerFilenameV1(g)
	if e != nil || filepath.Base(path) != name {
		return contract.ErrScopedPermissionV1
	}
	if e = workerDecisionHandoffPathV1(path); e != nil {
		return e
	}
	return workerDecisionHandoffNoSidecarsV1(path)
}

type scopedPermissionLedgerFilesV1 struct {
	file, dir os.FileInfo
	pin       ScopedPermissionLedgerPinV1
}

func scopedPermissionLedgerFilesReadV1(path string, g contract.ScopedPermissionGrantV1) (scopedPermissionLedgerFilesV1, error) {
	var zero scopedPermissionLedgerFilesV1
	if e := scopedPermissionLedgerPathV1(path, g); e != nil {
		return zero, e
	}
	file, e := os.Lstat(path)
	if e != nil {
		return zero, e
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil {
		return zero, e
	}
	if !file.Mode().IsRegular() || file.Mode().Perm() != 0600 || file.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || file.Size() < 0 || file.Size() > scopedPermissionLedgerFileMaxV1 || !dir.IsDir() || dir.Mode().Perm() != 0700 {
		return zero, ErrPersistedContent
	}
	fst, ok := file.Sys().(*syscall.Stat_t)
	dst, dok := dir.Sys().(*syscall.Stat_t)
	if !ok || !dok || fst.Uid != uint32(os.Geteuid()) || dst.Uid != uint32(os.Geteuid()) || fst.Nlink != 1 || fst.Dev == 0 || fst.Ino == 0 || dst.Dev == 0 || dst.Ino == 0 {
		return zero, ErrPersistedContent
	}
	scope, e := g.ScopeKey()
	if e != nil {
		return zero, e
	}
	digest, e := g.Digest()
	if e != nil {
		return zero, e
	}
	return scopedPermissionLedgerFilesV1{file: file, dir: dir, pin: ScopedPermissionLedgerPinV1{Device: uint64(fst.Dev), Inode: uint64(fst.Ino), DirectoryDevice: uint64(dst.Dev), DirectoryInode: uint64(dst.Ino), ScopeKey: scope, GrantDigest: digest}}, nil
}
func scopedPermissionLedgerSameV1(a, b scopedPermissionLedgerFilesV1, metadata bool) bool {
	return a.pin == b.pin && a.file != nil && b.file != nil && os.SameFile(a.file, b.file) && os.SameFile(a.dir, b.dir) && a.file.Mode() == b.file.Mode() && a.dir.Mode() == b.dir.Mode() && (!metadata || (a.file.Size() == b.file.Size() && a.file.ModTime().Equal(b.file.ModTime()) && a.dir.ModTime().Equal(b.dir.ModTime())))
}
func scopedPermissionLedgerSchemaCheckV1(ctx context.Context, tx *sql.Tx) error {
	var id, v int
	var mode string
	if e := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); e != nil {
		return e
	}
	if e := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); e != nil {
		return e
	}
	if e := tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); e != nil {
		return e
	}
	if id != scopedPermissionLedgerApplicationIDV1 || v != scopedPermissionLedgerSchemaV1 || mode != "delete" {
		return ErrPersistedContent
	}
	type schemaObject struct {
		kind, name, table string
		sql               sql.NullString
	}
	expected := []schemaObject{
		{"index", "sqlite_autoindex_scoped_permission_event_v1_1", "scoped_permission_event_v1", sql.NullString{}},
		{"table", "scoped_permission_event_v1", "scoped_permission_event_v1", sql.NullString{String: scopedPermissionEventSQLV1, Valid: true}},
		{"table", "scoped_permission_grant_v1", "scoped_permission_grant_v1", sql.NullString{String: scopedPermissionGrantSQLV1, Valid: true}},
	}
	rows, e := tx.QueryContext(ctx, "SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name LIMIT 4")
	if e != nil {
		return e
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var obj schemaObject
		if i >= len(expected) || rows.Scan(&obj.kind, &obj.name, &obj.table, &obj.sql) != nil || obj != expected[i] {
			return ErrPersistedContent
		}
		i++
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return e
	}
	if i != len(expected) {
		return ErrPersistedContent
	}
	var check string
	if e = tx.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&check); e != nil || check != "ok" {
		return errors.Join(ErrPersistedContent, e)
	}
	return nil
}
func loadScopedPermissionLedgerV1(ctx context.Context, tx *sql.Tx, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1) (ScopedPermissionLedgerReadV1, error) {
	var zero ScopedPermissionLedgerReadV1
	if e := scopedPermissionLedgerSchemaCheckV1(ctx, tx); e != nil {
		return zero, e
	}
	// Guard types and body bounds prior to allocation; exact canonical row.
	rows, e := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(singleton)='integer' THEN singleton END, CASE WHEN typeof(digest)='text' AND length(CAST(digest AS BLOB))=71 THEN digest END, CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body END FROM scoped_permission_grant_v1 LIMIT 2`, contract.ScopedPermissionMaxGrantBytesV1)
	if e != nil {
		return zero, e
	}
	var n int
	var digest string
	var raw []byte
	if !rows.Next() || rows.Scan(&n, &digest, &raw) != nil || n != 1 || rows.Next() {
		_ = rows.Close()
		return zero, ErrPersistedContent
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return zero, e
	}
	saved, e := contract.DecodeScopedPermissionGrantV1(raw)
	if e != nil || !reflect.DeepEqual(saved, g) {
		return zero, contract.ErrScopedPermissionV1
	}
	encoded, e := contract.EncodeScopedPermissionGrantV1(saved)
	if e != nil || !bytes.Equal(raw, encoded) {
		return zero, ErrPersistedContent
	}
	want, e := saved.Digest()
	if e != nil || digest != want {
		return zero, ErrPersistedContent
	}
	events, e := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(seq)='integer' AND seq BETWEEN 1 AND ? THEN seq END,CASE WHEN typeof(event_hash)='text' AND length(CAST(event_hash AS BLOB))=71 THEN event_hash END,CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body END FROM scoped_permission_event_v1 ORDER BY seq LIMIT ?`, contract.ScopedPermissionMaxLedgerEventsV1, contract.ScopedPermissionMaxEventBytesV1, contract.ScopedPermissionMaxLedgerEventsV1+1)
	if e != nil {
		return zero, e
	}
	defer events.Close()
	out := ScopedPermissionLedgerReadV1{Grant: saved}
	for events.Next() {
		if ctx.Err() != nil || len(out.Events) >= contract.ScopedPermissionMaxLedgerEventsV1 {
			return zero, ErrPersistedContent
		}
		var seq uint64
		var hash string
		var body []byte
		if events.Scan(&seq, &hash, &body) != nil {
			return zero, ErrPersistedContent
		}
		ev, e := contract.DecodeScopedPermissionLedgerEventV1(body)
		if e != nil || ev.Sequence != seq || ev.EventHash != hash {
			return zero, ErrPersistedContent
		}
		canonical, e := contract.EncodeScopedPermissionLedgerEventV1(ev)
		if e != nil || !bytes.Equal(canonical, body) {
			return zero, ErrPersistedContent
		}
		out.Events = append(out.Events, ev)
	}
	if e = errors.Join(events.Err(), events.Close()); e != nil {
		return zero, e
	}
	out.Snapshot, e = contract.ProjectScopedPermissionLedgerV1(saved, out.Events)
	if e != nil || out.Snapshot.Head != head {
		return zero, errors.Join(contract.ErrScopedPermissionV1, e)
	}
	return out, nil
}

// CreateScopedPermissionLedgerV1 records an already-authenticated grant once.
// The caller must prove the original human review independently, and persist
// the returned pin/head in its trusted host. A failed creation is never retried.
func CreateScopedPermissionLedgerV1(ctx context.Context, path string, g contract.ScopedPermissionGrantV1) (ScopedPermissionLedgerPinV1, contract.ScopedPermissionHeadV1, error) {
	var zero ScopedPermissionLedgerPinV1
	var head contract.ScopedPermissionHeadV1
	if ctx == nil || ctx.Err() != nil || g.Validate() != nil || !g.Review.ActiveAt(time.Now().UTC()) || time.Now().UTC().Before(g.ApprovedAt) {
		return zero, head, contract.ErrScopedPermissionV1
	}
	if e := scopedPermissionLedgerPathV1(path, g); e != nil {
		return zero, head, e
	}
	raw, e := contract.EncodeScopedPermissionGrantV1(g)
	if e != nil {
		return zero, head, e
	}
	head, e = contract.ScopedPermissionGenesisHeadV1(g)
	if e != nil {
		return zero, head, e
	}
	originalDir, e := os.Lstat(filepath.Dir(path))
	if e != nil {
		return zero, head, e
	}
	f, e := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return zero, head, e
	}
	created, e := f.Stat()
	e = errors.Join(e, f.Close())
	if e != nil {
		return zero, head, errors.Join(ErrScopedPermissionLedgerUnconfirmedV1, e)
	}
	before, e := scopedPermissionLedgerFilesReadV1(path, g)
	if e != nil || !os.SameFile(created, before.file) || !os.SameFile(originalDir, before.dir) {
		return zero, head, errors.Join(ErrScopedPermissionLedgerUnconfirmedV1, e)
	}
	pin := before.pin
	fail := func(e error) (ScopedPermissionLedgerPinV1, contract.ScopedPermissionHeadV1, error) {
		return pin, head, errors.Join(ErrScopedPermissionLedgerUnconfirmedV1, e)
	}
	db, e := openWorkerDecisionHandoffDBV1(path, false)
	if e != nil {
		return fail(e)
	}
	defer db.Close()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return fail(e)
	}
	defer tx.Rollback()
	var id, version, objects, sync int
	var mode string
	if e = tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); e != nil {
		return fail(e)
	}
	if e = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil {
		return fail(e)
	}
	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); e != nil {
		return fail(e)
	}
	if e = tx.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&sync); e != nil {
		return fail(e)
	}
	if e = tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); e != nil {
		return fail(e)
	}
	if id != 0 || version != 0 || objects != 0 || sync != 2 || mode != "delete" {
		return fail(ErrPersistedContent)
	}
	for _, stmt := range []string{scopedPermissionGrantSQLV1, scopedPermissionEventSQLV1, fmt.Sprintf("PRAGMA application_id=%d", scopedPermissionLedgerApplicationIDV1), fmt.Sprintf("PRAGMA user_version=%d", scopedPermissionLedgerSchemaV1)} {
		if _, e = tx.ExecContext(ctx, stmt); e != nil {
			return fail(e)
		}
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO scoped_permission_grant_v1(singleton,digest,body) VALUES(1,?,?)", pin.GrantDigest, raw); e != nil {
		return fail(e)
	}
	if !g.Review.ActiveAt(time.Now().UTC()) {
		return fail(contract.ErrScopedPermissionV1)
	}
	if e = tx.Commit(); e != nil {
		return fail(e)
	}
	if e = db.Close(); e != nil {
		return fail(e)
	}
	dir, e := os.Open(filepath.Dir(path))
	if e != nil {
		return fail(e)
	}
	if e = errors.Join(dir.Sync(), dir.Close()); e != nil {
		return fail(e)
	}
	read, e := ReadScopedPermissionLedgerV1(ctx, path, pin, g, head)
	if e != nil || len(read.Events) != 0 || !g.Review.ActiveAt(time.Now().UTC()) {
		return fail(e)
	}
	return pin, head, nil
}

// ReadScopedPermissionLedgerV1 requires the original externally held identity
// and exact current head; cold reads cannot discover a new grant or mint approval.
func ReadScopedPermissionLedgerV1(ctx context.Context, path string, pin ScopedPermissionLedgerPinV1, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1) (out ScopedPermissionLedgerReadV1, err error) {
	var zero ScopedPermissionLedgerReadV1
	if ctx == nil || ctx.Err() != nil || g.Validate() != nil || !contract.ValidEvidenceDigest(head.Hash) {
		return zero, contract.ErrScopedPermissionV1
	}
	before, e := scopedPermissionLedgerFilesReadV1(path, g)
	if e != nil || before.pin != pin || before.file.Size() == 0 {
		return zero, errors.Join(contract.ErrScopedPermissionV1, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1&_pragma=query_only(ON)&_pragma=trusted_schema(OFF)"))
	if e != nil {
		return zero, e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		closeErr := db.Close()
		after, e := scopedPermissionLedgerFilesReadV1(path, g)
		if closeErr != nil || e != nil || !scopedPermissionLedgerSameV1(before, after, true) || ctx.Err() != nil {
			out = zero
			err = errors.Join(err, contract.ErrScopedPermissionV1, closeErr, e, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return zero, e
	}
	defer tx.Rollback()
	out, e = loadScopedPermissionLedgerV1(ctx, tx, g, head)
	if e != nil {
		return zero, e
	}
	return out, tx.Rollback()
}

func ConsumeScopedPermissionLedgerV1(ctx context.Context, path string, pin ScopedPermissionLedgerPinV1, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1, c contract.ScopedPermissionConsumptionV1) (ScopedPermissionLedgerReceiptV1, error) {
	return appendScopedPermissionLedgerV1(ctx, path, pin, g, head, &c, nil)
}
func RevokeScopedPermissionLedgerV1(ctx context.Context, path string, pin ScopedPermissionLedgerPinV1, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1, r contract.ScopedPermissionRevocationV1) (ScopedPermissionLedgerReceiptV1, error) {
	return appendScopedPermissionLedgerV1(ctx, path, pin, g, head, nil, &r)
}

// The original parent must first persist this exact deterministic candidate as
// its mutation intent. This storage function only records facts; it does not
// authenticate parent source, mint authority, or retry a consumed operation.
func AppendScopedPermissionLedgerPreparedV1(ctx context.Context, path string, pin ScopedPermissionLedgerPinV1, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1, expected contract.ScopedPermissionLedgerEventV1) (ScopedPermissionLedgerReceiptV1, error) {
	return appendScopedPermissionLedgerPreparedWithObservationV1(ctx, path, pin, g, head, expected, nil)
}

const scopedPermissionPreparedMaxAgeV1 = 30 * time.Second

func scopedPermissionPreparedCurrentV1(expected *contract.ScopedPermissionLedgerEventV1, now time.Time) bool {
	return expected == nil || !expected.OccurredAt.After(now) && now.Sub(expected.OccurredAt) <= scopedPermissionPreparedMaxAgeV1
}
func appendScopedPermissionLedgerPreparedWithObservationV1(ctx context.Context, path string, pin ScopedPermissionLedgerPinV1, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1, expected contract.ScopedPermissionLedgerEventV1, afterCommit func() error) (ScopedPermissionLedgerReceiptV1, error) {
	raw, e := contract.EncodeScopedPermissionLedgerEventV1(expected)
	if e != nil {
		return ScopedPermissionLedgerReceiptV1{}, e
	}
	frozen, e := contract.DecodeScopedPermissionLedgerEventV1(raw)
	if e != nil {
		return ScopedPermissionLedgerReceiptV1{}, e
	}
	return appendScopedPermissionLedgerCandidateV1(ctx, path, pin, g, head, frozen.Consumption, frozen.Revocation, &frozen, afterCommit)
}
func scopedPermissionMutationCandidateV1(g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1, c *contract.ScopedPermissionConsumptionV1, r *contract.ScopedPermissionRevocationV1, prepared *contract.ScopedPermissionLedgerEventV1) (contract.ScopedPermissionLedgerEventV1, error) {
	now := time.Now().UTC()
	if prepared == nil {
		return contract.NewScopedPermissionLedgerEventV1(g, head, now, c, r)
	}
	if !scopedPermissionPreparedCurrentV1(prepared, now) || c != nil && !g.Review.ActiveAt(now) {
		return contract.ScopedPermissionLedgerEventV1{}, contract.ErrScopedPermissionV1
	}
	candidate, e := contract.NewScopedPermissionLedgerEventV1(g, head, prepared.OccurredAt, c, r)
	if e != nil || !reflect.DeepEqual(candidate, *prepared) {
		return contract.ScopedPermissionLedgerEventV1{}, contract.ErrScopedPermissionV1
	}
	return candidate, nil
}

// Append fact before any effect. There is intentionally no refund or replay
// API and no approval credential returned. Future trusted App must authenticate
// exact Ask/owner/human source on every call before using this recorder.
func appendScopedPermissionLedgerV1(ctx context.Context, path string, pin ScopedPermissionLedgerPinV1, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1, c *contract.ScopedPermissionConsumptionV1, r *contract.ScopedPermissionRevocationV1) (ScopedPermissionLedgerReceiptV1, error) {
	return appendScopedPermissionLedgerWithObservationV1(ctx, path, pin, g, head, c, r, nil)
}
func appendScopedPermissionLedgerWithObservationV1(ctx context.Context, path string, pin ScopedPermissionLedgerPinV1, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1, c *contract.ScopedPermissionConsumptionV1, r *contract.ScopedPermissionRevocationV1, afterCommit func() error) (out ScopedPermissionLedgerReceiptV1, err error) {
	return appendScopedPermissionLedgerCandidateV1(ctx, path, pin, g, head, c, r, nil, afterCommit)
}
func appendScopedPermissionLedgerCandidateV1(ctx context.Context, path string, pin ScopedPermissionLedgerPinV1, g contract.ScopedPermissionGrantV1, head contract.ScopedPermissionHeadV1, c *contract.ScopedPermissionConsumptionV1, r *contract.ScopedPermissionRevocationV1, prepared *contract.ScopedPermissionLedgerEventV1, afterCommit func() error) (out ScopedPermissionLedgerReceiptV1, err error) {
	if ctx == nil || ctx.Err() != nil || (c == nil) == (r == nil) {
		return out, contract.ErrScopedPermissionV1
	}
	// Cold preflight rejects invalid/stale input without opening a writer.
	prior, e := ReadScopedPermissionLedgerV1(ctx, path, pin, g, head)
	if e != nil {
		return out, e
	}
	candidate, e := scopedPermissionMutationCandidateV1(g, head, c, r, prepared)
	if e != nil {
		return out, e
	}
	if _, e = contract.ProjectScopedPermissionLedgerV1(g, append(prior.Events, candidate)); e != nil {
		return out, e
	}
	before, e := scopedPermissionLedgerFilesReadV1(path, g)
	if e != nil || before.pin != pin {
		return out, errors.Join(contract.ErrScopedPermissionV1, e)
	}
	db, e := openWorkerDecisionHandoffDBV1(path, false)
	if e != nil {
		return out, e
	}
	defer db.Close()
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	// Existing private DELETE db, immediate write lock, exact prior replay and
	// full durability; scope head checked again in the same transaction.
	opened, e := scopedPermissionLedgerFilesReadV1(path, g)
	if e != nil || !scopedPermissionLedgerSameV1(before, opened, true) {
		return out, errors.Join(contract.ErrScopedPermissionV1, e)
	}
	current, e := loadScopedPermissionLedgerV1(ctx, tx, g, head)
	if e != nil {
		return out, e
	}
	var sync int
	if e = tx.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&sync); e != nil || sync != 2 {
		return out, errors.Join(ErrPersistedContent, e)
	}
	ev, e := scopedPermissionMutationCandidateV1(g, head, c, r, prepared)
	if e != nil {
		return out, e
	}
	if _, e = contract.ProjectScopedPermissionLedgerV1(g, append(current.Events, ev)); e != nil {
		return out, e
	}
	raw, e := contract.EncodeScopedPermissionLedgerEventV1(ev)
	if e != nil {
		return out, e
	}
	if c != nil && !g.Review.ActiveAt(time.Now().UTC()) || prepared != nil && !scopedPermissionPreparedCurrentV1(prepared, time.Now().UTC()) {
		return out, contract.ErrScopedPermissionV1
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO scoped_permission_event_v1(seq,event_hash,body) VALUES(?,?,?)", ev.Sequence, ev.EventHash, raw); e != nil {
		return out, e
	}
	// During DELETE transaction the rollback journal is expected. Recheck
	// original directory/file physical pins directly before commit, not cold opener.
	file, e := os.Lstat(path)
	dir, de := os.Lstat(filepath.Dir(path))
	if e != nil || de != nil || !os.SameFile(before.file, file) || !os.SameFile(before.dir, dir) || file.Mode() != before.file.Mode() || dir.Mode() != before.dir.Mode() {
		return out, errors.Join(contract.ErrScopedPermissionV1, e, de)
	}
	if c != nil && !g.Review.ActiveAt(time.Now().UTC()) || prepared != nil && !scopedPermissionPreparedCurrentV1(prepared, time.Now().UTC()) {
		return out, contract.ErrScopedPermissionV1
	}
	out.Attempted = ev
	if e = tx.Commit(); e != nil {
		return out, errors.Join(ErrScopedPermissionLedgerUnconfirmedV1, e)
	}
	if e = db.Close(); e != nil {
		return out, errors.Join(ErrScopedPermissionLedgerUnconfirmedV1, e)
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, errors.Join(ErrScopedPermissionLedgerUnconfirmedV1, e)
		}
	}
	want := contract.ScopedPermissionHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
	cold, e := ReadScopedPermissionLedgerV1(ctx, path, pin, g, want)
	if e != nil || len(cold.Events) != int(ev.Sequence) || !reflect.DeepEqual(cold.Events[len(cold.Events)-1], ev) || (c != nil && !g.Review.ActiveAt(time.Now().UTC())) || prepared != nil && !scopedPermissionPreparedCurrentV1(prepared, time.Now().UTC()) {
		return out, errors.Join(ErrScopedPermissionLedgerUnconfirmedV1, e)
	}
	out.Confirmed, out.Head = true, want
	return out, nil
}
