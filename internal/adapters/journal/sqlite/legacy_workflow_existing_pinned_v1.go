//go:build darwin || linux

package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	modernsqlite "modernc.org/sqlite"
)

// LegacyWorkflowOriginalJournalPinV1 records the original physical DB and its
// existing nonempty WAL/SHM namespace, observed by the trusted Workflow caller.
// It is factual, not an execution permit or a generic cold-reader fallback.
type LegacyWorkflowOriginalJournalPinV1 struct {
	File, Directory, WAL, SHM os.FileInfo
}

// LegacyWorkflowOriginalPinnedJournalV1 retains the one physical existing
// connection and its original descriptors. Only the original Workflow caller
// holding the actual workspace and Workflow leases may use the returned facts.
// SQLite may maintain the original WAL/SHM during authorized recovery; this is
// intentionally not an immutable/zero-write observer.
type LegacyWorkflowOriginalPinnedJournalV1 struct {
	journal             *Journal
	path                string
	pin                 LegacyWorkflowOriginalJournalPinV1
	file, dir, wal, shm *os.File
	requireLease        func() error
	connector           *legacyWorkflowOriginalConnectorV1
	closed              bool
}

func legacyWorkflowOriginalSameIdentityV1(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode() == b.Mode() && os.SameFile(a, b)
}

func legacyWorkflowOriginalModeV1(i os.FileInfo, directory bool) bool {
	if i == nil || i.Mode().Perm()&0022 != 0 || i.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	if directory {
		if !i.IsDir() {
			return false
		}
	} else if !i.Mode().IsRegular() {
		return false
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && (directory || st.Nlink == 1)
}

// ObserveLegacyWorkflowOriginalJournalPinV1 does not open SQLite or authorize
// recovery. This narrowly observes only the existing native nonempty-WAL case.
func ObserveLegacyWorkflowOriginalJournalPinV1(path string) (LegacyWorkflowOriginalJournalPinV1, error) {
	zero := LegacyWorkflowOriginalJournalPinV1{}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != "runs.db" {
		return zero, ErrConflict
	}
	real, e := filepath.EvalSymlinks(path)
	if e != nil || real != path {
		return zero, errors.Join(ErrConflict, e)
	}
	if _, e = os.Lstat(path + "-journal"); !errors.Is(e, os.ErrNotExist) {
		return zero, errors.Join(ErrConflict, e)
	}
	f, e := os.Lstat(path)
	if e != nil || !legacyWorkflowOriginalModeV1(f, false) || f.Size() <= 0 {
		return zero, errors.Join(ErrConflict, e)
	}
	d, e := os.Lstat(filepath.Dir(path))
	if e != nil || !legacyWorkflowOriginalModeV1(d, true) {
		return zero, errors.Join(ErrConflict, e)
	}
	w, e := os.Lstat(path + "-wal")
	if e != nil || !legacyWorkflowOriginalModeV1(w, false) || w.Size() <= 0 {
		return zero, errors.Join(ErrConflict, e)
	}
	s, e := os.Lstat(path + "-shm")
	if e != nil || !legacyWorkflowOriginalModeV1(s, false) || s.Size() != 32768 {
		return zero, errors.Join(ErrConflict, e)
	}
	return LegacyWorkflowOriginalJournalPinV1{File: f, Directory: d, WAL: w, SHM: s}, nil
}

func legacyWorkflowOriginalPinEqualV1(a, b LegacyWorkflowOriginalJournalPinV1, metadata bool) bool {
	eq := legacyWorkflowOriginalSameIdentityV1
	if metadata {
		eq = sameNativeSelectedMarkerFileV1
	}
	return eq(a.File, b.File) && eq(a.Directory, b.Directory) && eq(a.WAL, b.WAL) && eq(a.SHM, b.SHM)
}

func (o *LegacyWorkflowOriginalPinnedJournalV1) RequireCurrentV1() error {
	if o == nil || o.closed || o.requireLease == nil || o.file == nil || o.dir == nil || o.wal == nil || o.shm == nil {
		return ErrConflict
	}
	if e := o.requireLease(); e != nil {
		return errors.Join(ErrConflict, e)
	}
	real, e := filepath.EvalSymlinks(o.path)
	if e != nil || real != o.path {
		return errors.Join(ErrConflict, e)
	}
	if _, e = os.Lstat(o.path + "-journal"); !errors.Is(e, os.ErrNotExist) {
		return errors.Join(ErrConflict, e)
	}
	type leaf struct {
		fd   *os.File
		path string
		pin  os.FileInfo
		dir  bool
	}
	for _, l := range []leaf{{o.file, o.path, o.pin.File, false}, {o.dir, filepath.Dir(o.path), o.pin.Directory, true}, {o.wal, o.path + "-wal", o.pin.WAL, false}, {o.shm, o.path + "-shm", o.pin.SHM, false}} {
		i, e := l.fd.Stat()
		if e != nil || !legacyWorkflowOriginalModeV1(i, l.dir) || !legacyWorkflowOriginalSameIdentityV1(i, l.pin) {
			return errors.Join(ErrConflict, e)
		}
		p, e := os.Lstat(l.path)
		if e != nil || !legacyWorkflowOriginalModeV1(p, l.dir) || !legacyWorkflowOriginalSameIdentityV1(i, p) {
			return errors.Join(ErrConflict, e)
		}
	}
	return o.requireLease()
}

type legacyWorkflowOriginalConnectorV1 struct {
	driver.Connector
	owner            *LegacyWorkflowOriginalPinnedJournalV1
	used             atomic.Bool
	physicalConnects atomic.Uint64
}

func (c *legacyWorkflowOriginalConnectorV1) Connect(ctx context.Context) (driver.Conn, error) {
	if !c.used.CompareAndSwap(false, true) {
		return nil, ErrConflict
	}
	if e := c.owner.RequireCurrentV1(); e != nil {
		return nil, e
	}
	c.physicalConnects.Add(1)
	conn, e := c.Connector.Connect(ctx)
	if e != nil {
		return nil, e
	}
	if e = c.owner.RequireCurrentV1(); e != nil {
		return nil, errors.Join(e, conn.Close())
	}
	return conn, nil
}

// OpenLegacyWorkflowOriginalPinnedJournalV1 is an existing-only, WAL-aware
// adapter for the trusted original Workflow mutation owner. It does not issue
// a grant, verify a Task/Workflow authority or replace the strict cold marker.
// expected is the original full chain previously observed by that owner.
// requireLease is an additional liveness check, never an authority token.
func OpenLegacyWorkflowOriginalPinnedJournalV1(ctx context.Context, path string, pin LegacyWorkflowOriginalJournalPinV1, workspace string, expected []domain.Event, requireLease func() error) (out *LegacyWorkflowOriginalPinnedJournalV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || requireLease == nil {
		return nil, ErrConflict
	}
	if e := validateLegacyWorkflowOriginalEventsV1(workspace, expected); e != nil {
		return nil, e
	}
	if e := requireLease(); e != nil {
		return nil, errors.Join(ErrConflict, e)
	}
	observed, e := ObserveLegacyWorkflowOriginalJournalPinV1(path)
	if e != nil || !legacyWorkflowOriginalPinEqualV1(pin, observed, true) {
		return nil, errors.Join(ErrConflict, e)
	}
	o := &LegacyWorkflowOriginalPinnedJournalV1{path: path, pin: pin, requireLease: requireLease}
	defer func() {
		if out == nil {
			retErr = errors.Join(retErr, o.Close())
		}
	}()
	o.dir, e = os.Open(filepath.Dir(path))
	if e != nil {
		return nil, e
	}
	o.file, e = os.Open(path)
	if e != nil {
		return nil, e
	}
	o.wal, e = os.Open(path + "-wal")
	if e != nil {
		return nil, e
	}
	o.shm, e = os.Open(path + "-shm")
	if e != nil {
		return nil, e
	}
	if e = o.RequireCurrentV1(); e != nil {
		return nil, e
	}
	observed, e = ObserveLegacyWorkflowOriginalJournalPinV1(path)
	if e != nil || !legacyWorkflowOriginalPinEqualV1(pin, observed, true) {
		return nil, errors.Join(ErrConflict, e)
	}
	ro := readOnlyDSN(path)
	if !strings.HasSuffix(ro, "?mode=ro") {
		return nil, ErrConflict
	}
	base, e := modernsqlite.NewConnector(strings.TrimSuffix(ro, "?mode=ro") + "?mode=rw&_txlock=immediate")
	if e != nil {
		return nil, e
	}
	o.connector = &legacyWorkflowOriginalConnectorV1{Connector: base, owner: o}
	db := sql.OpenDB(o.connector)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	o.journal = &Journal{db: db}
	if e = db.PingContext(ctx); e != nil {
		return nil, e
	}
	var mode string
	if e = db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); e != nil || mode != "wal" {
		return nil, errors.Join(ErrConflict, e)
	}
	for _, statement := range []string{"PRAGMA synchronous = FULL", "PRAGMA foreign_keys = ON", "PRAGMA busy_timeout = 5000"} {
		if _, e = db.ExecContext(ctx, statement); e != nil {
			return nil, e
		}
	}
	if e = o.RequireExactOriginalRunV1(ctx, workspace, expected); e != nil {
		return nil, e
	}
	return o, nil
}

const legacyWorkflowOriginalMaxEventsV1 = 16384
const legacyWorkflowOriginalMaxPayloadV1 = 4 << 20
const legacyWorkflowOriginalMaxTotalV1 = 64 << 20

func validateLegacyWorkflowOriginalEventsV1(workspace string, events []domain.Event) error {
	if !contract.ValidEvidenceDigest(workspace) || len(events) < 2 || len(events) > legacyWorkflowOriginalMaxEventsV1 || events[0].RunID == "" || len(events[0].RunID) > 256 || domain.HasRawGoalDAGNativeSelectedScopeMarkerV1(events) {
		return ErrConflict
	}
	total := 0
	for i, ev := range events {
		if ev.WorkspaceHash != workspace || ev.RunID != events[0].RunID || ev.Seq != uint64(i+1) || len(ev.Payload) == 0 || len(ev.Payload) > legacyWorkflowOriginalMaxPayloadV1 || i < 2 && len(ev.Payload) > nativeSelectedRawMarkerPayloadMaxV1 {
			return ErrConflict
		}
		total += len(ev.Payload)
		if total > legacyWorkflowOriginalMaxTotalV1 {
			return ErrConflict
		}
	}
	p, e := domain.Replay(events)
	if e != nil || p.ID != events[0].RunID || p.WorkspaceHash != workspace || p.LastSeq != uint64(len(events)) {
		return errors.Join(ErrConflict, e)
	}
	return nil
}

// RequireExactOriginalRunV1 repeats the raw negative marker and exact observed
// chain on the same still-current physical connection. It grants no control.
func (o *LegacyWorkflowOriginalPinnedJournalV1) RequireExactOriginalRunV1(ctx context.Context, workspace string, expected []domain.Event) (retErr error) {
	if o == nil {
		return ErrConflict
	}
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, o.Close())
		}
	}()
	if ctx == nil || ctx.Err() != nil || o.journal == nil {
		return ErrConflict
	}
	if e := o.RequireCurrentV1(); e != nil {
		return e
	}
	if e := validateLegacyWorkflowOriginalEventsV1(workspace, expected); e != nil {
		return e
	}
	defer func() { retErr = errors.Join(retErr, o.RequireCurrentV1(), ctx.Err()) }()
	tx, e := o.journal.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyNativeSelectedMarkerJournalSchemaV1(ctx, tx); e != nil {
		return e
	}
	id := expected[0].RunID
	var count, total int64
	// Count only the selected Run, cap SQL work at original count+1; avoid
	// materializing unexpected payloads when the physical history changed.
	e = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(length(payload_json)),0) FROM (SELECT payload_json FROM events WHERE run_id=? LIMIT ?)`, id, len(expected)+1).Scan(&count, &total)
	if e != nil || count != int64(len(expected)) || total < 1 || total > legacyWorkflowOriginalMaxTotalV1 {
		return errors.Join(ErrConflict, e)
	}
	rows, e := tx.QueryContext(ctx, `SELECT schema_version,event_id,run_id,workspace_hash,seq,occurred_at,event_type,turn_id,operation_id,attempt_id,CASE WHEN typeof(payload_json)='blob' AND length(payload_json)<=? THEN payload_json ELSE NULL END,prev_hash,event_hash FROM events WHERE run_id=?
	AND typeof(schema_version)='integer'
	AND typeof(event_id)='text' AND length(event_id)<=256
	AND typeof(workspace_hash)='text' AND length(workspace_hash)<=128
	AND typeof(occurred_at)='text' AND length(occurred_at)<=64
	AND typeof(event_type)='text' AND length(event_type)<=128
	AND (turn_id IS NULL OR (typeof(turn_id)='text' AND length(turn_id)<=256))
	AND (operation_id IS NULL OR (typeof(operation_id)='text' AND length(operation_id)<=256))
	AND (attempt_id IS NULL OR (typeof(attempt_id)='text' AND length(attempt_id)<=256))
	AND typeof(prev_hash)='text' AND length(prev_hash)<=64
	AND typeof(event_hash)='text' AND length(event_hash)<=64
	ORDER BY seq LIMIT ?`, legacyWorkflowOriginalMaxPayloadV1, id, len(expected)+1)
	if e != nil {
		return e
	}
	defer rows.Close()
	actual := make([]domain.Event, 0, len(expected))
	for rows.Next() {
		ev, e := scanJournalEvent(rows)
		if e != nil {
			return e
		}
		actual = append(actual, ev)
		if len(actual) > len(expected) || len(actual) <= 2 && domain.HasRawGoalDAGNativeSelectedScopeMarkerV1(actual) {
			return ErrConflict
		}
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return e
	}
	if e = validateLegacyWorkflowOriginalEventsV1(workspace, actual); e != nil {
		return e
	}
	if !reflect.DeepEqual(expected, actual) {
		return ErrConflict
	}
	return tx.Rollback()
}

// JournalV1 returns the same factual already observed connector; no further
// open or schema migration is performed. The caller owns its Workflow proof.
func (o *LegacyWorkflowOriginalPinnedJournalV1) JournalV1() *Journal {
	if o == nil {
		return nil
	}
	if o.RequireCurrentV1() != nil {
		_ = o.Close()
		return nil
	}
	return o.journal
}

func (o *LegacyWorkflowOriginalPinnedJournalV1) Close() error {
	if o == nil || o.closed {
		return nil
	}
	o.closed = true
	var e error
	// POSIX locks can be affected by closing additional descriptors. Keep all
	// originals alive until the actual SQLite connection has closed.
	if o.journal != nil {
		e = o.journal.Close()
		o.journal = nil
	}
	for _, fd := range []*os.File{o.shm, o.wal, o.file, o.dir} {
		if fd != nil {
			e = errors.Join(e, fd.Close())
		}
	}
	return e
}
