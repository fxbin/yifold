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
	"regexp"
	"strings"
	"syscall"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const (
	sharedOutputLedgerApplicationIDV1 = 0x59544231
	sharedOutputLedgerVersionV1       = 1
	sharedOutputLedgerFileMaxV1       = 64 << 20
	sharedOutputLedgerReviewMaxV1     = 128 << 10
	sharedOutputLedgerEventMaxV1      = 8192
	sharedOutputLedgerEventCountV1    = 1024
	sharedOutputLedgerReviewSQLV1     = `CREATE TABLE shared_output_review_v1 (
        singleton INTEGER PRIMARY KEY CHECK(singleton=1),
        scope_key TEXT NOT NULL,
        review_digest TEXT NOT NULL,
        body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 131072)
    )`
	sharedOutputLedgerEventSQLV1 = `CREATE TABLE shared_output_event_v1 (
        seq INTEGER PRIMARY KEY CHECK(seq BETWEEN 1 AND 1024),
        event_hash TEXT NOT NULL UNIQUE,
        body BLOB NOT NULL CHECK(length(body) BETWEEN 1 AND 8192)
    )`
	SharedModelOutputLedgerSourcePresentV1    = "present"
	SharedModelOutputLedgerSourceNotCreatedV1 = "not_created"
)

var (
	ErrSharedModelOutputLedgerUnconfirmedV1 = errors.New("shared model output ledger creation/commit/readback unconfirmed; preserve original scope and do not retry")
	sharedOutputLedgerParentIDV1            = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
)

// SharedModelOutputLedgerSourceV1 is an externally authenticated, read-only
// member observation. All reviewed members must be represented exactly once.
// A missing member needs an explicit original-scope not-created observation;
// it is not inferred from a failed lookup or empty event slice.
type SharedModelOutputLedgerSourceV1 struct {
	ParticipantID, PhysicalScopeDigest, State string
	Events                                    []domain.Event
}

// This resolver is exclusively a trusted host seam, not generic authority.
// The future App must pin the original native journals or prove absence there,
// authenticate the parent/plan membership, and never execute effects or acquire
// nested root locks here. This storage cannot authenticate a caller's source.
type SharedModelOutputLedgerSourceReaderV1 func(context.Context) ([]SharedModelOutputLedgerSourceV1, error)

type SharedModelOutputLedgerPinV1 struct {
	Device, Inode, DirectoryDevice, DirectoryInode uint64
	ParentTaskID, ScopeKey, ReviewDigest           string
}
type SharedModelOutputLedgerReadV1 struct {
	Events   []contract.SharedModelOutputBudgetEventV1
	Snapshot contract.SharedModelOutputBudgetSnapshotV1
}
type SharedModelOutputLedgerReceiptV1 struct {
	Attempted contract.SharedModelOutputBudgetEventV1
	Confirmed bool
	Head      contract.SharedModelOutputBudgetHeadV1
}
type sharedOutputLedgerReviewBodyV1 struct {
	Version      int                                      `json:"version"`
	ParentTaskID string                                   `json:"parent_task_id"`
	Review       contract.SharedModelOutputBudgetReviewV1 `json:"review"`
}

// Slot is stable across grant, plan, revision, member and budget changes.
// V1 never rolls over or issues another ledger for this original parent.
func sharedOutputLedgerScopeKeyV1(parent, owner string) (string, error) {
	if !sharedOutputLedgerParentIDV1.MatchString(parent) || !contract.ValidEvidenceDigest(owner) {
		return "", contract.ErrSharedModelOutputConflictV1
	}
	return canonicaljson.Fingerprint("yifold-shared-model-output-parent-slot-v1", struct{ Parent, Owner string }{parent, owner})
}
func SharedModelOutputLedgerFilenameV1(parent, owner string) (string, error) {
	key, err := sharedOutputLedgerScopeKeyV1(parent, owner)
	if err != nil {
		return "", err
	}
	return "shared-model-output-v1-" + strings.TrimPrefix(key, "sha256:") + ".db", nil
}
func sharedOutputLedgerPathV1(path, parent string, r contract.SharedModelOutputBudgetReviewV1) error {
	name, err := SharedModelOutputLedgerFilenameV1(parent, r.OwnerScopeDigest)
	if err != nil || r.Validate() != nil || filepath.Base(path) != name {
		return contract.ErrSharedModelOutputConflictV1
	}
	if err = workerDecisionHandoffPathV1(path); err != nil {
		return err
	}
	return workerDecisionHandoffNoSidecarsV1(path)
}

type sharedOutputLedgerFilesV1 struct {
	file, dir os.FileInfo
	pin       SharedModelOutputLedgerPinV1
}

func sharedOutputLedgerFilesReadV1(path, parent string, r contract.SharedModelOutputBudgetReviewV1) (sharedOutputLedgerFilesV1, error) {
	var zero sharedOutputLedgerFilesV1
	if err := sharedOutputLedgerPathV1(path, parent, r); err != nil {
		return zero, err
	}
	file, err := os.Lstat(path)
	if err != nil {
		return zero, err
	}
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return zero, err
	}
	if !file.Mode().IsRegular() || file.Mode().Perm() != 0600 || file.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || file.Size() < 0 || file.Size() > sharedOutputLedgerFileMaxV1 || !dir.IsDir() || dir.Mode().Perm() != 0700 || dir.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return zero, ErrPersistedContent
	}
	fst, ok := file.Sys().(*syscall.Stat_t)
	dst, dok := dir.Sys().(*syscall.Stat_t)
	if !ok || !dok || fst.Uid != uint32(os.Geteuid()) || dst.Uid != uint32(os.Geteuid()) || fst.Nlink != 1 || fst.Dev == 0 || fst.Ino == 0 || dst.Dev == 0 || dst.Ino == 0 {
		return zero, ErrPersistedContent
	}
	key, err := sharedOutputLedgerScopeKeyV1(parent, r.OwnerScopeDigest)
	if err != nil {
		return zero, err
	}
	d, err := r.Digest()
	if err != nil {
		return zero, err
	}
	return sharedOutputLedgerFilesV1{file: file, dir: dir, pin: SharedModelOutputLedgerPinV1{Device: uint64(fst.Dev), Inode: uint64(fst.Ino), DirectoryDevice: uint64(dst.Dev), DirectoryInode: uint64(dst.Ino), ParentTaskID: parent, ScopeKey: key, ReviewDigest: d}}, nil
}
func sameSharedOutputLedgerFilesV1(a, b sharedOutputLedgerFilesV1, metadata bool) bool {
	return a.pin == b.pin && a.file != nil && b.file != nil && a.dir != nil && b.dir != nil && os.SameFile(a.file, b.file) && os.SameFile(a.dir, b.dir) && a.file.Mode() == b.file.Mode() && a.dir.Mode() == b.dir.Mode() && (!metadata || (a.file.Size() == b.file.Size() && a.file.ModTime().Equal(b.file.ModTime()) && a.dir.ModTime().Equal(b.dir.ModTime())))
}
func sharedOutputLedgerWritePinV1(path string, before sharedOutputLedgerFilesV1) error {
	if e := workerDecisionHandoffPathV1(path); e != nil {
		return e
	}
	file, e := os.Lstat(path)
	dir, de := os.Lstat(filepath.Dir(path))
	if e != nil || de != nil || !os.SameFile(before.file, file) || !os.SameFile(before.dir, dir) || file.Mode() != before.file.Mode() || dir.Mode() != before.dir.Mode() || file.Size() < 0 || file.Size() > sharedOutputLedgerFileMaxV1 {
		return errors.Join(ErrPersistedContent, e, de)
	}
	f, ok := file.Sys().(*syscall.Stat_t)
	d, dok := dir.Sys().(*syscall.Stat_t)
	if !ok || !dok || f.Nlink != 1 || f.Uid != uint32(os.Geteuid()) || d.Uid != uint32(os.Geteuid()) {
		return ErrPersistedContent
	}
	return nil
}
func sharedOutputLedgerSyncV1(path string, before sharedOutputLedgerFilesV1) error {
	if e := sharedOutputLedgerWritePinV1(path, before); e != nil {
		return e
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	info, e := f.Stat()
	if e != nil || !os.SameFile(info, before.file) {
		_ = f.Close()
		return errors.Join(ErrPersistedContent, e)
	}
	if e = errors.Join(f.Sync(), f.Close()); e != nil {
		return e
	}
	dir, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	info, e = dir.Stat()
	if e != nil || !os.SameFile(info, before.dir) {
		_ = dir.Close()
		return errors.Join(ErrPersistedContent, e)
	}
	if e = errors.Join(dir.Sync(), dir.Close()); e != nil {
		return e
	}
	return sharedOutputLedgerWritePinV1(path, before)
}

// Resolve and copy bounded original observations; no raw model bodies are
// persisted here. Pure replay authenticates native hash-chain consistency;
// physical provenance remains the responsibility of the trusted host.
func sharedOutputLedgerSourcesV1(ctx context.Context, r contract.SharedModelOutputBudgetReviewV1, reader SharedModelOutputLedgerSourceReaderV1) ([]contract.SharedModelOutputRunSourceV1, error) {
	if ctx == nil || ctx.Err() != nil || reader == nil || r.Validate() != nil {
		return nil, contract.ErrSharedModelOutputConflictV1
	}
	observed, e := reader(ctx)
	if e != nil || ctx.Err() != nil || len(observed) != len(r.Participants) {
		return nil, errors.Join(contract.ErrSharedModelOutputConflictV1, e, ctx.Err())
	}
	members := map[string]string{}
	for _, p := range r.Participants {
		members[p.ID] = p.PhysicalScopeDigest
	}
	var out []contract.SharedModelOutputRunSourceV1
	count, size := 0, 0
	for _, s := range observed {
		scope, ok := members[s.ParticipantID]
		if !ok || scope != s.PhysicalScopeDigest {
			return nil, contract.ErrSharedModelOutputConflictV1
		}
		delete(members, s.ParticipantID)
		switch s.State {
		case SharedModelOutputLedgerSourceNotCreatedV1:
			if len(s.Events) != 0 {
				return nil, contract.ErrSharedModelOutputConflictV1
			}
		case SharedModelOutputLedgerSourcePresentV1:
			if len(s.Events) == 0 || len(s.Events) > 65536-count {
				return nil, contract.ErrSharedModelOutputConflictV1
			}
			count += len(s.Events)
			events := make([]domain.Event, len(s.Events))
			for i, v := range s.Events {
				if len(v.Payload) > 1<<20 || len(v.Payload) > (64<<20)-size {
					return nil, contract.ErrSharedModelOutputConflictV1
				}
				size += len(v.Payload)
				if v.TurnID != nil {
					x := *v.TurnID
					v.TurnID = &x
				}
				if v.AttemptID != nil {
					x := *v.AttemptID
					v.AttemptID = &x
				}
				if v.OperationID != nil {
					x := *v.OperationID
					v.OperationID = &x
				}
				v.Payload = bytes.Clone(v.Payload)
				events[i] = v
			}
			out = append(out, contract.SharedModelOutputRunSourceV1{ParticipantID: s.ParticipantID, PhysicalScopeDigest: s.PhysicalScopeDigest, Events: events})
		default:
			return nil, contract.ErrSharedModelOutputConflictV1
		}
	}
	return out, ctx.Err()
}

func sharedOutputLedgerSchemaCheckV1(ctx context.Context, tx *sql.Tx) error {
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
	if id != sharedOutputLedgerApplicationIDV1 || v != sharedOutputLedgerVersionV1 || mode != "delete" {
		return ErrPersistedContent
	}
	type object struct {
		kind, name, table string
		sql               sql.NullString
	}
	expected := []object{{"index", "sqlite_autoindex_shared_output_event_v1_1", "shared_output_event_v1", sql.NullString{}}, {"table", "shared_output_event_v1", "shared_output_event_v1", sql.NullString{String: sharedOutputLedgerEventSQLV1, Valid: true}}, {"table", "shared_output_review_v1", "shared_output_review_v1", sql.NullString{String: sharedOutputLedgerReviewSQLV1, Valid: true}}}
	rows, e := tx.QueryContext(ctx, "SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY type,name LIMIT 4")
	if e != nil {
		return e
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var obj object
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
func sharedOutputLedgerReviewRawV1(parent string, r contract.SharedModelOutputBudgetReviewV1) ([]byte, error) {
	if r.Validate() != nil {
		return nil, contract.ErrSharedModelOutputConflictV1
	}
	raw, e := canonicaljson.Marshal(sharedOutputLedgerReviewBodyV1{Version: 1, ParentTaskID: parent, Review: r})
	if e != nil || len(raw) == 0 || len(raw) > sharedOutputLedgerReviewMaxV1 {
		return nil, contract.ErrSharedModelOutputConflictV1
	}
	return raw, nil
}
func loadSharedOutputLedgerV1(ctx context.Context, tx *sql.Tx, pin SharedModelOutputLedgerPinV1, parent string, r contract.SharedModelOutputBudgetReviewV1, head contract.SharedModelOutputBudgetHeadV1, sources []contract.SharedModelOutputRunSourceV1) (SharedModelOutputLedgerReadV1, error) {
	var zero SharedModelOutputLedgerReadV1
	if e := sharedOutputLedgerSchemaCheckV1(ctx, tx); e != nil {
		return zero, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(singleton)='integer' THEN singleton END,CASE WHEN typeof(scope_key)='text' AND length(CAST(scope_key AS BLOB))=71 THEN scope_key END,CASE WHEN typeof(review_digest)='text' AND length(CAST(review_digest AS BLOB))=71 THEN review_digest END,CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body END FROM shared_output_review_v1 LIMIT 2`, sharedOutputLedgerReviewMaxV1)
	if e != nil {
		return zero, e
	}
	var n int
	var key, digest string
	var raw []byte
	if !rows.Next() || rows.Scan(&n, &key, &digest, &raw) != nil || n != 1 || rows.Next() {
		_ = rows.Close()
		return zero, ErrPersistedContent
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return zero, e
	}
	expected, e := sharedOutputLedgerReviewRawV1(parent, r)
	if e != nil || key != pin.ScopeKey || digest != pin.ReviewDigest || !bytes.Equal(raw, expected) {
		return zero, contract.ErrSharedModelOutputConflictV1
	}
	events, e := tx.QueryContext(ctx, `SELECT CASE WHEN typeof(seq)='integer' AND seq BETWEEN 1 AND ? THEN seq END,CASE WHEN typeof(event_hash)='text' AND length(CAST(event_hash AS BLOB))=71 THEN event_hash END,CASE WHEN typeof(body)='blob' AND length(body) BETWEEN 1 AND ? THEN body END FROM shared_output_event_v1 ORDER BY seq LIMIT ?`, sharedOutputLedgerEventCountV1, sharedOutputLedgerEventMaxV1, sharedOutputLedgerEventCountV1+1)
	if e != nil {
		return zero, e
	}
	defer events.Close()
	var out SharedModelOutputLedgerReadV1
	for events.Next() {
		if ctx.Err() != nil || len(out.Events) >= sharedOutputLedgerEventCountV1 {
			return zero, ErrPersistedContent
		}
		var seq uint64
		var hash string
		var body []byte
		if events.Scan(&seq, &hash, &body) != nil {
			return zero, ErrPersistedContent
		}
		ev, e := contract.DecodeSharedModelOutputBudgetEventV1(body)
		if e != nil || ev.Sequence != seq || ev.EventHash != hash {
			return zero, ErrPersistedContent
		}
		out.Events = append(out.Events, ev)
	}
	if e = errors.Join(events.Err(), events.Close()); e != nil {
		return zero, e
	}
	out.Snapshot, e = contract.ProjectSharedModelOutputBudgetV1(r, out.Events, sources)
	if e != nil || out.Snapshot.Head != head {
		return zero, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	return out, nil
}

// Create records the already authenticated original parent accounting envelope
// once. It cannot issue any model/send capability or reissue an existing slot.
func CreateSharedModelOutputLedgerV1(ctx context.Context, path string, ownerDir os.FileInfo, parent string, r contract.SharedModelOutputBudgetReviewV1, reader SharedModelOutputLedgerSourceReaderV1) (SharedModelOutputLedgerPinV1, contract.SharedModelOutputBudgetHeadV1, error) {
	var pin SharedModelOutputLedgerPinV1
	var head contract.SharedModelOutputBudgetHeadV1
	if ctx == nil || ctx.Err() != nil || ownerDir == nil || !ownerDir.IsDir() {
		return pin, head, contract.ErrSharedModelOutputConflictV1
	}
	if e := sharedOutputLedgerPathV1(path, parent, r); e != nil {
		return pin, head, e
	}
	sources, e := sharedOutputLedgerSourcesV1(ctx, r, reader)
	if e != nil {
		return pin, head, e
	}
	if _, e = contract.ProjectSharedModelOutputBudgetV1(r, nil, sources); e != nil {
		return pin, head, e
	}
	head, e = contract.SharedModelOutputGenesisHeadV1(r)
	if e != nil {
		return pin, head, e
	}
	raw, e := sharedOutputLedgerReviewRawV1(parent, r)
	if e != nil {
		return pin, head, e
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil || !os.SameFile(ownerDir, dir) || ownerDir.Mode() != dir.Mode() {
		return pin, head, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	f, e := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return pin, head, e
	}
	created, e := f.Stat()
	e = errors.Join(e, f.Close())
	if e != nil {
		return pin, head, errors.Join(ErrSharedModelOutputLedgerUnconfirmedV1, e)
	}
	before, e := sharedOutputLedgerFilesReadV1(path, parent, r)
	if e != nil || !os.SameFile(created, before.file) || !os.SameFile(ownerDir, before.dir) {
		return pin, head, errors.Join(ErrSharedModelOutputLedgerUnconfirmedV1, e)
	}
	pin = before.pin
	fail := func(e error) (SharedModelOutputLedgerPinV1, contract.SharedModelOutputBudgetHeadV1, error) {
		return pin, head, errors.Join(ErrSharedModelOutputLedgerUnconfirmedV1, e)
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
	// Opening an empty exclusive SQLite file can create its own rollback
	// journal immediately. Pre-open absence was proven; inside this writer
	// check the original physical pin without treating its own log as foreign.
	if e = sharedOutputLedgerWritePinV1(path, before); e != nil {
		return fail(e)
	}
	var id, ver, objects, sync int
	var mode string
	for _, q := range []struct {
		sql string
		dst *int
	}{{"PRAGMA application_id", &id}, {"PRAGMA user_version", &ver}, {"SELECT count(*) FROM sqlite_schema", &objects}, {"PRAGMA synchronous", &sync}} {
		if e = tx.QueryRowContext(ctx, q.sql).Scan(q.dst); e != nil {
			return fail(e)
		}
	}
	if e = tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); e != nil || id != 0 || ver != 0 || objects != 0 || sync != 2 || mode != "delete" {
		return fail(errors.Join(ErrPersistedContent, e))
	}
	for _, sql := range []string{sharedOutputLedgerReviewSQLV1, sharedOutputLedgerEventSQLV1, fmt.Sprintf("PRAGMA application_id=%d", sharedOutputLedgerApplicationIDV1), fmt.Sprintf("PRAGMA user_version=%d", sharedOutputLedgerVersionV1)} {
		if _, e = tx.ExecContext(ctx, sql); e != nil {
			return fail(e)
		}
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO shared_output_review_v1(singleton,scope_key,review_digest,body) VALUES(1,?,?,?)", pin.ScopeKey, pin.ReviewDigest, raw); e != nil {
		return fail(e)
	}
	sources, e = sharedOutputLedgerSourcesV1(ctx, r, reader)
	if e != nil {
		return fail(e)
	}
	if _, e = contract.ProjectSharedModelOutputBudgetV1(r, nil, sources); e != nil {
		return fail(e)
	}
	if e = sharedOutputLedgerWritePinV1(path, before); e != nil {
		return fail(e)
	}
	if e = tx.Commit(); e != nil {
		return fail(e)
	}
	if e = db.Close(); e != nil {
		return fail(e)
	}
	if e = sharedOutputLedgerSyncV1(path, before); e != nil {
		return fail(e)
	}
	cold, e := ReadSharedModelOutputLedgerV1(ctx, path, pin, parent, r, head, reader)
	if e != nil || len(cold.Events) != 0 {
		return fail(e)
	}
	return pin, head, nil
}

// Read requires the externally retained original physical pin and exact head.
// It never discovers a latest head, opens a writer, or repairs a rollback log.
func ReadSharedModelOutputLedgerV1(ctx context.Context, path string, pin SharedModelOutputLedgerPinV1, parent string, r contract.SharedModelOutputBudgetReviewV1, head contract.SharedModelOutputBudgetHeadV1, reader SharedModelOutputLedgerSourceReaderV1) (out SharedModelOutputLedgerReadV1, err error) {
	var zero SharedModelOutputLedgerReadV1
	if ctx == nil || ctx.Err() != nil || r.Validate() != nil || !contract.ValidEvidenceDigest(head.Hash) {
		return zero, contract.ErrSharedModelOutputConflictV1
	}
	before, e := sharedOutputLedgerFilesReadV1(path, parent, r)
	if e != nil || before.pin != pin || before.file.Size() == 0 {
		return zero, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	sources, e := sharedOutputLedgerSourcesV1(ctx, r, reader)
	if e != nil {
		return zero, e
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1&_pragma=query_only(ON)&_pragma=trusted_schema(OFF)"))
	if e != nil {
		return zero, e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		ce := db.Close()
		after, ae := sharedOutputLedgerFilesReadV1(path, parent, r)
		if ce != nil || ae != nil || !sameSharedOutputLedgerFilesV1(before, after, true) || ctx.Err() != nil {
			out = zero
			err = errors.Join(err, contract.ErrSharedModelOutputConflictV1, ce, ae, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return zero, e
	}
	defer tx.Rollback()
	opened, e := sharedOutputLedgerFilesReadV1(path, parent, r)
	if e != nil || !sameSharedOutputLedgerFilesV1(before, opened, true) {
		return zero, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	out, e = loadSharedOutputLedgerV1(ctx, tx, pin, parent, r, head, sources)
	if e != nil {
		return zero, e
	}
	if e = tx.Rollback(); e != nil {
		return zero, e
	}
	fresh, e := sharedOutputLedgerSourcesV1(ctx, r, reader)
	if e != nil {
		return zero, e
	}
	verified, e := contract.ProjectSharedModelOutputBudgetV1(r, out.Events, fresh)
	if e != nil || verified != out.Snapshot {
		return zero, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	return out, nil
}

type sharedOutputLedgerCandidateV1 func([]contract.SharedModelOutputBudgetEventV1, []contract.SharedModelOutputRunSourceV1) (contract.SharedModelOutputBudgetEventV1, error)

func ReserveSharedModelOutputLedgerV1(ctx context.Context, path string, pin SharedModelOutputLedgerPinV1, parent string, r contract.SharedModelOutputBudgetReviewV1, head contract.SharedModelOutputBudgetHeadV1, reader SharedModelOutputLedgerSourceReaderV1, participant string, request uint64) (SharedModelOutputLedgerReceiptV1, error) {
	return appendSharedOutputLedgerV1(ctx, path, pin, parent, r, head, reader, func(events []contract.SharedModelOutputBudgetEventV1, sources []contract.SharedModelOutputRunSourceV1) (contract.SharedModelOutputBudgetEventV1, error) {
		return contract.ReserveSharedModelOutputV1(r, events, head, sources, participant, request)
	}, nil)
}
func SettleSharedModelOutputLedgerV1(ctx context.Context, path string, pin SharedModelOutputLedgerPinV1, parent string, r contract.SharedModelOutputBudgetReviewV1, head contract.SharedModelOutputBudgetHeadV1, reader SharedModelOutputLedgerSourceReaderV1, attempt domain.AttemptID) (SharedModelOutputLedgerReceiptV1, error) {
	return appendSharedOutputLedgerV1(ctx, path, pin, parent, r, head, reader, func(events []contract.SharedModelOutputBudgetEventV1, sources []contract.SharedModelOutputRunSourceV1) (contract.SharedModelOutputBudgetEventV1, error) {
		return contract.SettleSharedModelOutputV1(r, events, head, sources, attempt)
	}, nil)
}

// No exported generic append. Every candidate is replayed from exact native
// sources and the original head both before and inside the CAS transaction.
// The resulting receipt records accounting only; even confirmed is not send
// authority. A postcommit error leaves original attempted identity HOLD.
func appendSharedOutputLedgerV1(ctx context.Context, path string, pin SharedModelOutputLedgerPinV1, parent string, r contract.SharedModelOutputBudgetReviewV1, head contract.SharedModelOutputBudgetHeadV1, reader SharedModelOutputLedgerSourceReaderV1, candidate sharedOutputLedgerCandidateV1, afterCommit func() error) (out SharedModelOutputLedgerReceiptV1, err error) {
	if candidate == nil {
		return out, contract.ErrSharedModelOutputConflictV1
	}
	prior, e := ReadSharedModelOutputLedgerV1(ctx, path, pin, parent, r, head, reader)
	if e != nil {
		return out, e
	}
	sources, e := sharedOutputLedgerSourcesV1(ctx, r, reader)
	if e != nil {
		return out, e
	}
	want, e := candidate(prior.Events, sources)
	if e != nil {
		return out, e
	}
	if _, e = contract.ProjectSharedModelOutputBudgetV1(r, append(append([]contract.SharedModelOutputBudgetEventV1{}, prior.Events...), want), sources); e != nil {
		return out, e
	}
	before, e := sharedOutputLedgerFilesReadV1(path, parent, r)
	if e != nil || before.pin != pin {
		return out, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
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
	opened, e := sharedOutputLedgerFilesReadV1(path, parent, r)
	if e != nil || !sameSharedOutputLedgerFilesV1(before, opened, true) {
		return out, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	sources, e = sharedOutputLedgerSourcesV1(ctx, r, reader)
	if e != nil {
		return out, e
	}
	current, e := loadSharedOutputLedgerV1(ctx, tx, pin, parent, r, head, sources)
	if e != nil {
		return out, e
	}
	var sync int
	if e = tx.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&sync); e != nil || sync != 2 {
		return out, errors.Join(ErrPersistedContent, e)
	}
	ev, e := candidate(current.Events, sources)
	if e != nil || !reflect.DeepEqual(ev, want) {
		return out, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	expectedProjection, e := contract.ProjectSharedModelOutputBudgetV1(r, append(append([]contract.SharedModelOutputBudgetEventV1{}, current.Events...), ev), sources)
	if e != nil {
		return out, e
	}
	raw, e := contract.EncodeSharedModelOutputBudgetEventV1(ev)
	if e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO shared_output_event_v1(seq,event_hash,body) VALUES(?,?,?)", ev.Sequence, ev.EventHash, raw); e != nil {
		return out, e
	}
	sources, e = sharedOutputLedgerSourcesV1(ctx, r, reader)
	if e != nil {
		return out, e
	}
	again, e := candidate(current.Events, sources)
	if e != nil || !reflect.DeepEqual(again, ev) {
		return out, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	check, e := contract.ProjectSharedModelOutputBudgetV1(r, append(append([]contract.SharedModelOutputBudgetEventV1{}, current.Events...), ev), sources)
	if e != nil || check != expectedProjection {
		return out, errors.Join(contract.ErrSharedModelOutputConflictV1, e)
	}
	if e = sharedOutputLedgerWritePinV1(path, before); e != nil {
		return out, e
	}
	out.Attempted = ev
	if e = tx.Commit(); e != nil {
		return out, errors.Join(ErrSharedModelOutputLedgerUnconfirmedV1, e)
	}
	if e = db.Close(); e != nil {
		return out, errors.Join(ErrSharedModelOutputLedgerUnconfirmedV1, e)
	}
	if e = sharedOutputLedgerSyncV1(path, before); e != nil {
		return out, errors.Join(ErrSharedModelOutputLedgerUnconfirmedV1, e)
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, errors.Join(ErrSharedModelOutputLedgerUnconfirmedV1, e)
		}
	}
	newHead := contract.SharedModelOutputBudgetHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
	cold, e := ReadSharedModelOutputLedgerV1(ctx, path, pin, parent, r, newHead, reader)
	if e != nil || len(cold.Events) != int(ev.Sequence) || !reflect.DeepEqual(cold.Events[len(cold.Events)-1], ev) || cold.Snapshot != expectedProjection {
		return out, errors.Join(ErrSharedModelOutputLedgerUnconfirmedV1, e)
	}
	out.Confirmed = true
	out.Head = newHead
	return out, nil
}
