// Conservative upgrade boundary for a Goal's private parent Task scope.
// An ordinary historical binding does not identify its source Goal, so no
// existing bound/assigned/unknown row is classified as irrelevant.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	goalDAGParentMaxTaskRowsV1   = 256
	goalDAGParentTaskRowBytesV1  = 1 << 20
	goalDAGParentTaskScanBytesV1 = 16 << 20
)

// RequireColdGoalDAGParentTaskHistoryClearV1 is read-only, bounded and scans
// the original physical parent database. It is intentionally stricter than
// ordinary reads: existing history needs an explicit future migration rather
// than inference from the absence of a new mode marker.
func RequireColdGoalDAGParentTaskHistoryClearV1(ctx context.Context, path string, expected os.FileInfo, workspace string, parent task.ID, parentRevision uint64, parentDigest string) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || parent == "" || parentRevision == 0 || !contract.ValidEvidenceDigest(workspace) || !contract.ValidEvidenceDigest(parentDigest) {
		return task.ErrConflict
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != path {
		return errors.Join(task.ErrConflict, e)
	}
	before, e := coldTaskFile(path)
	if e != nil || !os.SameFile(before, expected) || before.Mode() != expected.Mode() {
		return errors.Join(task.ErrConflict, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		ce := db.Close()
		after, ae := coldTaskFile(path)
		if ce != nil || ae != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || ctx.Err() != nil {
			err = errors.Join(err, task.ErrConflict, ce, ae, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyExistingTaskSchema(ctx, tx); e != nil {
		return e
	}
	if e = requireGoalDAGParentTaskHistoryTxV1(ctx, tx, workspace, parent, parentRevision, parentDigest, nil); e != nil {
		return e
	}
	if e = tx.Rollback(); e != nil {
		return e
	}
	return ctx.Err()
}

// Same bounded scan used by the original pristine cold gate and the new
// dedicated atomic parent CAS. Only its exact selected reserved row may differ;
// all other Task rows and assignments retain the original conservative boundary.
func requireGoalDAGParentTaskHistoryTxV1(ctx context.Context, tx *sql.Tx, workspace string, parent task.ID, parentRevision uint64, parentDigest string, expectedReserved *task.Task) error {
	var e error
	var assigned bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assignments LIMIT 1)`).Scan(&assigned); e != nil || assigned {
		return errors.Join(task.ErrConflict, e)
	}
	rows, e := tx.QueryContext(ctx, `SELECT id,revision,length(body),CASE WHEN typeof(body)='blob' AND length(body)<=? THEN body ELSE NULL END FROM tasks ORDER BY id LIMIT ?`, goalDAGParentTaskRowBytesV1, goalDAGParentMaxTaskRowsV1+1)
	if e != nil {
		return e
	}
	defer rows.Close()
	count, found := 0, false
	var total int64
	for rows.Next() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var id task.ID
		var rev uint64
		var size int64
		var raw []byte
		if e = rows.Scan(&id, &rev, &size, &raw); e != nil {
			return e
		}
		count++
		if count > goalDAGParentMaxTaskRowsV1 || size <= 0 || size > goalDAGParentTaskRowBytesV1 || size > goalDAGParentTaskScanBytesV1-total || rev == 0 || rev > 1<<53-1 {
			return task.ErrConflict
		}
		total += size
		current, e := canonicalGoalAggregateRowV1(id, rev, size, raw)
		if e != nil || current.WorkspaceHash != workspace {
			return errors.Join(task.ErrConflict, e)
		}
		if expectedReserved != nil && id == parent {
			if found || current.SchemaVersion != task.GoalDAGParentCapacitySchemaVersionV1 || !reflect.DeepEqual(current, *expectedReserved) {
				return task.ErrConflict
			}
			found = true
			continue
		}
		if current.SchemaVersion != task.SchemaVersion || current.Definition.IssueSource != nil || current.WorkflowBinding != nil || current.Completion != nil || current.GoalAggregateAcceptance != nil || current.WorkerDecisionThroughReviewAcceptance != nil ||
			!contract.ValidAcceptanceIdentifier(string(current.ID)) || strings.TrimSpace(current.Definition.Goal) == "" || len(current.Definition.Acceptance) == 0 || current.CreatedAt.IsZero() || current.UpdatedAt.IsZero() || current.CreatedAt.Location() != time.UTC || current.UpdatedAt.Location() != time.UTC || current.UpdatedAt.Before(current.CreatedAt) ||
			(current.State != task.Active && current.State != task.Paused && current.State != task.Cancelled) {
			return errors.Join(task.ErrConflict, e)
		}
		if _, _, e = current.Definition.Contract(); e != nil {
			return errors.Join(task.ErrConflict, e)
		}
		if id == parent {
			digest, e := task.GoalDAGChildTaskDigestV1(current)
			if found || e != nil || current.Revision != parentRevision || digest != parentDigest {
				return errors.Join(task.ErrConflict, e)
			}
			found = true
		}
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return e
	}
	if !found {
		return task.ErrConflict
	}
	return ctx.Err()
}
