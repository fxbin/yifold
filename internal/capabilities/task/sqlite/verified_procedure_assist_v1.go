package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

// Inspect every original key, including overwritten aliases/nulls. Older rows
// must not hide the reserved marker behind encoding/json's last-key semantics.
func hasVerifiedProcedureAssistJSONFieldV1(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, e := d.Token(); e != nil || token != json.Delim('{') {
		return true
	}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return true
		}
		key, ok := k.(string)
		if !ok {
			return true
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return true
		}
		if strings.EqualFold(key, "verified_procedure_assist_v1") {
			return true
		}
		if strings.EqualFold(key, "schema_version") {
			var v int
			if json.Unmarshal(value, &v) == nil && v == task.VerifiedProcedureAssistSchemaVersionV1 {
				return true
			}
		}
		if !strings.EqualFold(key, "workflow_binding") {
			continue
		}
		b := json.NewDecoder(bytes.NewReader(value))
		if token, e := b.Token(); e != nil || token != json.Delim('{') {
			continue
		}
		for b.More() {
			k, e := b.Token()
			if e != nil {
				return true
			}
			field, ok := k.(string)
			if !ok {
				return true
			}
			var v json.RawMessage
			if b.Decode(&v) != nil {
				return true
			}
			if strings.EqualFold(field, "verified_procedure_assist_v1") {
				return true
			}
			if strings.EqualFold(field, "plan_mode") {
				var m string
				if json.Unmarshal(v, &m) == nil && strings.EqualFold(m, task.VerifiedProcedureAssistBindingModeV1) {
					return true
				}
			}
		}
	}
	return false
}

// VerifiedProcedureAssistSelectionV1 records physical CAS observation only.
// Attempted without Confirmed is not a retry or execution permit.
type VerifiedProcedureAssistSelectionV1 struct {
	Attempted    bool
	Confirmed    bool
	Current      task.Task
	IntentDigest string
}

// CommitVerifiedProcedureAssistSelectionV1 uses the existing original DB, never
// creates or migrates it. App supplies the independently reviewed candidate and
// must hold the original workspace lease; this storage boundary is metadata only.
func CommitVerifiedProcedureAssistSelectionV1(ctx context.Context, path string, expected os.FileInfo, candidate task.Task) (out VerifiedProcedureAssistSelectionV1, err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || candidate.WorkflowBinding == nil || candidate.WorkflowBinding.VerifiedProcedureAssist == nil {
		return out, task.ErrConflict
	}
	persisted := candidate
	persisted.Revision++
	if persisted.ValidateSchema() != nil || persisted.SchemaVersion != task.VerifiedProcedureAssistSchemaVersionV1 {
		return out, task.ErrConflict
	}
	out.IntentDigest, err = candidate.WorkflowBinding.VerifiedProcedureAssist.Digest()
	if err != nil {
		return out, err
	}
	pin, e := ObserveGoalDAGParentCapacityPinV1(path, expected) // same physical private DB geometry, not parent authority.
	if e != nil {
		return out, e
	}
	before, e := pin.cold()
	if e != nil || before.Size() != expected.Size() || !before.ModTime().Equal(expected.ModTime()) {
		return out, errors.Join(task.ErrConflict, e)
	}
	store, e := OpenExistingPinned(ctx, path, before)
	if e != nil {
		return out, e
	}
	store.verifiedProcedureAssistPin = &pin
	if e = store.verifyVerifiedProcedureAssistLiveV1(ctx, persisted); e != nil {
		return out, errors.Join(e, store.Close())
	}
	out.Attempted = true
	e = store.commit(ctx, candidate, nil, task.VerifiedProcedureAssistCASReserveV1)
	if e = errors.Join(e, store.Close()); e != nil {
		return out, e
	}
	committed, e := pin.cold()
	if e != nil {
		return out, e
	}
	current, assignments, e := ReadColdTask(ctx, path, candidate.ID)
	after, ae := pin.cold()
	if e != nil || ae != nil || ctx.Err() != nil || !os.SameFile(committed, after) || committed.Size() != after.Size() || committed.Mode() != after.Mode() || !committed.ModTime().Equal(after.ModTime()) || len(assignments) != 0 || !reflect.DeepEqual(current, persisted) {
		return out, errors.Join(task.ErrConflict, e, ae, ctx.Err())
	}
	out.Confirmed = true
	out.Current = current
	return out, nil
}

func (store *Store) verifyVerifiedProcedureAssistLiveV1(ctx context.Context, current task.Task) error {
	if ctx == nil || ctx.Err() != nil || store.verifiedProcedureAssistPin == nil || current.WorkflowBinding == nil || current.WorkflowBinding.VerifiedProcedureAssist == nil {
		return task.ErrConflict
	}
	if e := store.verifiedProcedureAssistPin.live(); e != nil {
		return e
	}
	i := current.WorkflowBinding.VerifiedProcedureAssist
	now := time.Now().UTC()
	if now.Before(i.SelectedAt) || !now.Before(i.ExpiresAt) {
		return task.ErrConflict
	}
	return nil
}
func (store *Store) verifyVerifiedProcedureAssistPriorV1(ctx context.Context, tx *sql.Tx, saved task.Task, raw []byte, current task.Task) error {
	if e := store.verifyVerifiedProcedureAssistLiveV1(ctx, current); e != nil {
		return e
	}
	canonical, e := json.Marshal(saved)
	if e != nil || len(raw) > goalAggregateMaxRowBytesV1 || !bytes.Equal(canonical, raw) || saved.WorkflowBinding == nil {
		return task.ErrConflict
	}
	var actualType string
	if e = tx.QueryRowContext(ctx, "SELECT typeof(body) FROM tasks WHERE id = ?", saved.ID).Scan(&actualType); e != nil || actualType != "blob" {
		return errors.Join(task.ErrConflict, e)
	}
	d, de := task.VerifiedProcedurePreparedTaskDigestV1(saved)
	b, be := task.VerifiedProcedurePreparedBindingDigestV1(*saved.WorkflowBinding)
	i := current.WorkflowBinding.VerifiedProcedureAssist
	if de != nil || be != nil || d != i.Receipt.PreparedTaskDigest || b != i.Receipt.PreparedBindingDigest || saved.Revision != i.Receipt.PreparedRevision || !saved.UpdatedAt.Equal(i.PreparedUpdatedAt) {
		return task.ErrConflict
	}
	return goalAggregateNoAssignmentsV1(ctx, tx, saved.ID)
}
