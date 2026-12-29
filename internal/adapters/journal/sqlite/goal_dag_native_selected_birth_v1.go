//go:build darwin || linux

// Original scope-only native Worker birth facts: no Journal creation,
// migration, model, authority or recovery. The caller holds original leases.
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

var ErrGoalDAGNativeSelectedBirthUnconfirmedV1 = errors.New("native selected original Journal birth commit/readback unconfirmed; no retry")

type GoalDAGNativeSelectedBirthPinV1 struct{ File, Directory os.FileInfo }
type GoalDAGNativeSelectedBirthReceiptV1 struct {
	Events [2]domain.Event
	Pin    GoalDAGNativeSelectedBirthPinV1
}

// Allow only explicit native birth payload members. References must not carry
// preview text, implicit context or a different media. App independently
// validates stored artifact bytes and their original physical source.
type nativeSelectedBirthRefV1 struct {
	SHA256           string  `json:"sha256"`
	Bytes            int64   `json:"bytes"`
	MediaType        string  `json:"media_type"`
	TruncatedPreview *string `json:"truncated_preview,omitempty"`
}

func (r nativeSelectedBirthRefV1) valid(media string) bool {
	return contract.ValidEvidenceDigest(r.SHA256) && r.Bytes > 0 && r.MediaType == media && (r.TruncatedPreview == nil || *r.TruncatedPreview == "")
}

type nativeSelectedBirthCreatedV1 struct {
	PayloadVersion uint64 `json:"payload_version"`
	domain.RunCreatedPayload
	ConfigRef                nativeSelectedBirthRefV1 `json:"config_ref"`
	TaskRef                  nativeSelectedBirthRefV1 `json:"task_ref"`
	WorkflowMaxModelRequests uint64                   `json:"workflow_max_model_requests"`
}
type nativeSelectedBirthStartedV1 struct {
	PayloadVersion uint64                              `json:"payload_version"`
	Invocation     string                              `json:"invocation"`
	Admission      domain.GoalDAGPermissionAdmissionV1 `json:"goal_dag_permission_admission_v1"`
}

func nativeSelectedBirthExactPayloadV1(raw []byte, dst any) bool {
	if len(raw) == 0 || len(raw) > 128<<10 || json.Unmarshal(raw, dst) != nil {
		return false
	}
	normalized, e := canonicaljson.NormalizeObjectMembers(raw)
	typed, te := canonicaljson.Marshal(dst)
	return e == nil && te == nil && bytes.Equal(normalized, typed)
}
func nativeSelectedBirthFactsV1(events [2]domain.Event, route domain.GoalDAGPermissionRouteV1) bool {
	first, second := events[0], events[1]
	if route.Validate() != nil || route.NativeSelectedScope == nil || route.NativeSelectedScope.SelectedMode != domain.GoalDAGNativeSelectedScopeOnlyV1 || first.Type != domain.EventRunCreated || second.Type != domain.EventRunStarted || first.Seq != 1 || second.Seq != 2 || first.EventID != route.WorkerCreationEventID || second.EventID == "" || second.EventID == first.EventID || first.RunID != route.WorkerRunID || second.RunID != first.RunID || first.WorkspaceHash != route.WorkspaceHash || second.WorkspaceHash != first.WorkspaceHash {
		return false
	}
	var c nativeSelectedBirthCreatedV1
	var s nativeSelectedBirthStartedV1
	if !nativeSelectedBirthExactPayloadV1(first.Payload, &c) || !nativeSelectedBirthExactPayloadV1(second.Payload, &s) || c.PayloadVersion != 1 || s.PayloadVersion != 1 || c.GoalDAGPermissionRouteV1 == nil || !reflect.DeepEqual(*c.GoalDAGPermissionRouteV1, route) || c.GoalDAGSharedOutputRouteV1 != nil || !filepath.IsAbs(c.Workspace) || filepath.Clean(c.Workspace) != c.Workspace || !c.ConfigRef.valid("application/json") || !c.TaskRef.valid("application/vnd.yifold.workflow-run+json") || s.Invocation == "" || len(s.Invocation) > 256 {
		return false
	}
	p, e := domain.Replay(events[:])
	r, a, ok := p.GoalDAGPermissionFactsV1()
	return e == nil && ok && reflect.DeepEqual(r, route) && reflect.DeepEqual(a, s.Admission) && a.NativeSelectedScope != nil && p.ID == first.RunID && p.LastSeq == 2 && p.State == domain.RunRunning && p.CurrentTurn == nil && p.PendingApproval == nil && p.PendingOperation == nil && len(p.StartedOperations()) == 0 && p.LastMutationSeq == 0 && p.LastVerificationSeq == 0 && len(p.Children) == 0
}
func nativeSelectedBirthCurrentV1(ctx context.Context, events [2]domain.Event, r domain.GoalDAGPermissionRouteV1) bool {
	if ctx == nil || ctx.Err() != nil || r.NativeSelectedScope == nil {
		return false
	}
	now := time.Now().UTC()
	if !now.Before(r.NativeSelectedScope.ExpiresAt) || events[0].OccurredAt.After(now) || events[1].OccurredAt.After(now) {
		return false
	}
	if d, ok := ctx.Deadline(); ok && (!now.Before(d) || !events[0].OccurredAt.Before(d) || !events[1].OccurredAt.Before(d)) {
		return false
	}
	return true
}
func nativeSelectedBirthCandidatesV1(drafts [2]domain.EventDraft, r domain.GoalDAGPermissionRouteV1) (out [2]domain.Event, err error) {
	p, e := domain.Replay(nil)
	if e != nil {
		return out, e
	}
	prev := domain.GenesisHash
	for i, d := range drafts {
		if d.EventID == "" || d.OccurredAt.IsZero() || d.OccurredAt.Location() != time.UTC || d.TurnID != nil || d.OperationID != nil || d.AttemptID != nil {
			return [2]domain.Event{}, ErrConflict
		}
		if e = p.ValidateDraft(d); e != nil {
			return [2]domain.Event{}, errors.Join(ErrConflict, e)
		}
		ev, e := domain.NewEvent(d, uint64(i+1), prev)
		if e != nil {
			return [2]domain.Event{}, errors.Join(ErrConflict, e)
		}
		if e = p.Apply(ev); e != nil {
			return [2]domain.Event{}, errors.Join(ErrConflict, e)
		}
		out[i] = ev
		prev = ev.EventHash
	}
	if !nativeSelectedBirthFactsV1(out, r) {
		return [2]domain.Event{}, ErrConflict
	}
	return out, nil
}
func nativeSelectedBirthObserveV1(path string, cold bool) (GoalDAGNativeSelectedBirthPinV1, error) {
	var out GoalDAGNativeSelectedBirthPinV1
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != "runs.db" {
		return out, ErrConflict
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != path {
		return out, ErrConflict
	}
	f, e := os.Lstat(path)
	if e != nil || f.Mode() != 0600 || f.Size() == 0 {
		return out, ErrConflict
	}
	d, e := os.Lstat(filepath.Dir(path))
	if e != nil || d.Mode() != (os.ModeDir|0700) {
		return out, ErrConflict
	}
	fs, fok := f.Sys().(*syscall.Stat_t)
	ds, dok := d.Sys().(*syscall.Stat_t)
	if !fok || !dok || fs.Nlink != 1 || uint64(fs.Uid) != uint64(os.Geteuid()) || uint64(ds.Uid) != uint64(os.Geteuid()) {
		return out, ErrConflict
	}
	if cold {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
				return out, ErrConflict
			}
		}
	}
	return GoalDAGNativeSelectedBirthPinV1{File: f, Directory: d}, nil
}
func nativeSelectedBirthSameV1(a, b GoalDAGNativeSelectedBirthPinV1, metadata bool) bool {
	same := func(x, y os.FileInfo) bool {
		return x != nil && y != nil && os.SameFile(x, y) && x.Mode() == y.Mode() && (!metadata || x.Size() == y.Size() && x.ModTime().Equal(y.ModTime()))
	}
	return same(a.File, b.File) && same(a.Directory, b.Directory)
}
func nativeSelectedBirthSchemaV1(ctx context.Context, tx *sql.Tx, write bool) error {
	var ver int
	if e := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&ver); e != nil || ver != 1 {
		return errors.Join(ErrConflict, e)
	}
	if write {
		var mode string
		var sync int
		if e := tx.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); e != nil || mode != "wal" {
			return errors.Join(ErrConflict, e)
		}
		if e := tx.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&sync); e != nil || sync != 2 {
			return errors.Join(ErrConflict, e)
		}
	}
	// Fresh original private database only. Refuse added objects/triggers
	// rather than interpreting a shaped but altered schema as an empty Journal.
	want := map[string]string{
		"schema_migrations":       "CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY,name TEXT NOT NULL,sha256 TEXT NOT NULL,applied_at TEXT NOT NULL)",
		"events":                  "CREATE TABLE events(run_id TEXT NOT NULL,workspace_hash TEXT NOT NULL,seq INTEGER NOT NULL,event_id TEXT NOT NULL UNIQUE,schema_version INTEGER NOT NULL,occurred_at TEXT NOT NULL,event_type TEXT NOT NULL,turn_id TEXT,operation_id TEXT,attempt_id TEXT,payload_json BLOB NOT NULL,prev_hash TEXT NOT NULL,event_hash TEXT NOT NULL,PRIMARY KEY (run_id, seq))",
		"events_by_operation":     "CREATE INDEX events_by_operation ON events(run_id, operation_id, seq) WHERE operation_id IS NOT NULL",
		"events_by_workspace_run": "CREATE INDEX events_by_workspace_run ON events(workspace_hash, run_id, seq)",
	}
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }
	rows, e := tx.QueryContext(ctx, `SELECT name,sql FROM sqlite_master WHERE substr(name,1,7) != 'sqlite_' ORDER BY name LIMIT 5`)
	if e != nil {
		return e
	}
	count := 0
	for rows.Next() {
		var name, body string
		if e = rows.Scan(&name, &body); e != nil || want[name] == "" || norm(body) != norm(want[name]) {
			_ = rows.Close()
			return errors.Join(ErrConflict, e)
		}
		delete(want, name)
		count++
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil || count != 4 || len(want) != 0 {
		return errors.Join(ErrConflict, e)
	}
	var migrationCount int
	if e = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM schema_migrations LIMIT 2)`).Scan(&migrationCount); e != nil || migrationCount != 1 {
		return errors.Join(ErrConflict, e)
	}
	var name, hash, stamp string
	if e = tx.QueryRowContext(ctx, "SELECT name,sha256,applied_at FROM schema_migrations WHERE version=1").Scan(&name, &hash, &stamp); e != nil || name != "001_event_journal_v1" || hash != "yifold-schema-v1-event-journal" {
		return errors.Join(ErrConflict, e)
	}
	if at, e := time.Parse(time.RFC3339Nano, stamp); e != nil || at.IsZero() {
		return ErrConflict
	}
	return nil
}
func nativeSelectedBirthCountV1(ctx context.Context, tx *sql.Tx, want int) error {
	var n int
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM events LIMIT ?)`, want+1).Scan(&n); e != nil || n != want {
		return errors.Join(ErrConflict, e)
	}
	return nil
}

// AppendGoalDAGNativeSelectedBirthPairV1 records only two exact durable facts
// in a caller-owned already initialized fresh original Journal. No Run launch.
func AppendGoalDAGNativeSelectedBirthPairV1(ctx context.Context, path string, pin GoalDAGNativeSelectedBirthPinV1, drafts [2]domain.EventDraft, route domain.GoalDAGPermissionRouteV1) (GoalDAGNativeSelectedBirthReceiptV1, error) {
	return appendGoalDAGNativeSelectedBirthPairV1(ctx, path, pin, drafts, route, nil)
}
func appendGoalDAGNativeSelectedBirthPairV1(ctx context.Context, path string, pin GoalDAGNativeSelectedBirthPinV1, drafts [2]domain.EventDraft, route domain.GoalDAGPermissionRouteV1, afterCommit func() error) (GoalDAGNativeSelectedBirthReceiptV1, error) {
	return appendGoalDAGNativeSelectedBirthPairObservedV1(ctx, path, pin, drafts, route, nil, afterCommit)
}
func appendGoalDAGNativeSelectedBirthPairObservedV1(ctx context.Context, path string, pin GoalDAGNativeSelectedBirthPinV1, drafts [2]domain.EventDraft, route domain.GoalDAGPermissionRouteV1, beforeCommit, afterCommit func() error) (out GoalDAGNativeSelectedBirthReceiptV1, retErr error) {
	events, e := nativeSelectedBirthCandidatesV1(drafts, route)
	if e != nil || !nativeSelectedBirthCurrentV1(ctx, events, route) {
		return out, errors.Join(ErrConflict, e)
	}
	before, e := nativeSelectedBirthObserveV1(path, true)
	if e != nil || !nativeSelectedBirthSameV1(before, pin, true) {
		return out, errors.Join(ErrConflict, e)
	}
	j, e := OpenExistingReadWriteContext(ctx, path, before.File)
	if e != nil {
		return out, e
	}
	closed := false
	defer func() {
		if !closed {
			ce := j.Close()
			if ce != nil {
				if out.Events[0].EventID != "" {
					retErr = errors.Join(retErr, ErrGoalDAGNativeSelectedBirthUnconfirmedV1, ce)
				} else {
					retErr = errors.Join(retErr, ce)
				}
			}
		}
	}()
	tx, e := j.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	current, e := nativeSelectedBirthObserveV1(path, false)
	if e != nil || !nativeSelectedBirthSameV1(before, current, false) {
		return out, errors.Join(ErrConflict, e)
	}
	if e = nativeSelectedBirthSchemaV1(ctx, tx, true); e != nil {
		return out, e
	}
	if e = nativeSelectedBirthCountV1(ctx, tx, 0); e != nil {
		return out, e
	}
	for _, ev := range events {
		if e = insertJournalEvent(ctx, tx, ev); e != nil {
			return out, e
		}
	}
	if e = nativeSelectedBirthCountV1(ctx, tx, 2); e != nil {
		return out, e
	}
	if beforeCommit != nil {
		if e = beforeCommit(); e != nil {
			return out, e
		}
	}
	if !nativeSelectedBirthCurrentV1(ctx, events, route) {
		return out, ErrConflict
	}
	current, e = nativeSelectedBirthObserveV1(path, false)
	if e != nil || !nativeSelectedBirthSameV1(before, current, false) {
		return out, errors.Join(ErrConflict, e)
	}
	out.Events = events
	if e = tx.Commit(); e != nil {
		return out, errors.Join(ErrGoalDAGNativeSelectedBirthUnconfirmedV1, e)
	}
	if afterCommit != nil {
		if e = afterCommit(); e != nil {
			return out, errors.Join(ErrGoalDAGNativeSelectedBirthUnconfirmedV1, e)
		}
	}
	e = j.Close()
	closed = true
	if e != nil {
		return out, errors.Join(ErrGoalDAGNativeSelectedBirthUnconfirmedV1, e)
	}
	final, e := nativeSelectedBirthObserveV1(path, true)
	if e != nil || !nativeSelectedBirthSameV1(before, final, false) || !nativeSelectedBirthCurrentV1(ctx, events, route) {
		return out, errors.Join(ErrGoalDAGNativeSelectedBirthUnconfirmedV1, e)
	}
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairV1(ctx, path, final, events, route); e != nil || !nativeSelectedBirthCurrentV1(ctx, events, route) {
		return out, errors.Join(ErrGoalDAGNativeSelectedBirthUnconfirmedV1, e)
	}
	out.Pin = final
	return out, nil
}

// ReadColdGoalDAGNativeSelectedBirthPairV1 is immutable exact factual readback,
// not time-current permission. An expired original pair may be inspected.
func ReadColdGoalDAGNativeSelectedBirthPairV1(ctx context.Context, path string, pin GoalDAGNativeSelectedBirthPinV1, expected [2]domain.Event, route domain.GoalDAGPermissionRouteV1) (out [2]domain.Event, retErr error) {
	if ctx == nil || ctx.Err() != nil || !nativeSelectedBirthFactsV1(expected, route) {
		return out, ErrConflict
	}
	before, e := nativeSelectedBirthObserveV1(path, true)
	if e != nil || !nativeSelectedBirthSameV1(before, pin, true) {
		return out, errors.Join(ErrConflict, e)
	}
	j, e := OpenBuilderJoinColdV1(ctx, path, before.File)
	if e != nil {
		return out, e
	}
	defer func() {
		ce := j.Close()
		after, oe := nativeSelectedBirthObserveV1(path, true)
		if ce != nil || oe != nil || !nativeSelectedBirthSameV1(before, after, true) || ctx.Err() != nil {
			out = [2]domain.Event{}
			retErr = errors.Join(retErr, ErrConflict, ce, oe, ctx.Err())
		}
	}()
	tx, e := j.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = nativeSelectedBirthSchemaV1(ctx, tx, false); e != nil {
		return out, e
	}
	if e = nativeSelectedBirthCountV1(ctx, tx, 2); e != nil {
		return out, e
	}
	events, e := queryEventsFrom(ctx, tx, loadRunEventsSQL+" LIMIT 3", expected[0].RunID)
	if e != nil || len(events) != 2 || !reflect.DeepEqual(events[0], expected[0]) || !reflect.DeepEqual(events[1], expected[1]) {
		return out, errors.Join(ErrConflict, e)
	}
	out = [2]domain.Event{events[0], events[1]}
	if !nativeSelectedBirthFactsV1(out, route) {
		return [2]domain.Event{}, ErrConflict
	}
	return out, nil
}
