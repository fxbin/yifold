// 原协调器的进展只推进一个已存在的普通未分配任务；不改变通用更新入口。
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

func ordinaryCoordinatorProgressTaskV1(t task.Task) bool {
	return t.SchemaVersion == task.SchemaVersion && t.ValidateSchema() == nil && t.Definition.IssueSource == nil && t.GoalAggregateAcceptance == nil && t.WorkerDecisionThroughReviewAcceptance == nil && t.Revision > 0 && t.Revision <= 1<<53-1
}

func coordinatorJoinProgressRowV1(ctx context.Context, tx *sql.Tx, id task.ID, workspace string) (task.Task, []byte, bool, error) {
	var zero task.Task
	var rev uint64
	var raw []byte
	if e := tx.QueryRowContext(ctx, `SELECT revision, CASE WHEN typeof(body)='blob' AND length(body)<=? THEN body ELSE NULL END FROM tasks WHERE id=?`, taskCoordinatorSourceMaxBytesV1, id).Scan(&rev, &raw); e != nil || len(raw) == 0 {
		return zero, nil, false, task.ErrConflict
	}
	t, e := decodeTask(raw, id, rev)
	canonical, ce := json.Marshal(t)
	if e != nil || ce != nil || !bytes.Equal(raw, canonical) || !ordinaryCoordinatorProgressTaskV1(t) || t.WorkspaceHash != workspace {
		return zero, nil, false, task.ErrConflict
	}
	var assigned bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assignments WHERE task_id=?)`, id).Scan(&assigned); e != nil {
		return zero, nil, false, e
	}
	return t, raw, assigned, nil
}

// ReadColdCoordinatorJoinProgressV1 reads only the selected current row and an
// assignment existence bit. Later revisions are current facts, not adoption history.
func ReadColdCoordinatorJoinProgressV1(ctx context.Context, path string, expected os.FileInfo, id task.ID, workspace string) (out task.Task, assigned bool, err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || id == "" || !contract.ValidEvidenceDigest(workspace) {
		return out, false, task.ErrConflict
	}
	before, e := coldTaskFile(path)
	if e != nil || !os.SameFile(before, expected) {
		return out, false, task.ErrConflict
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return out, false, e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if ce := db.Close(); ce != nil {
			out = task.Task{}
			assigned = false
			err = errors.Join(err, ce)
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return out, false, e
	}
	defer tx.Rollback()
	if e = verifyExistingTaskSchema(ctx, tx); e != nil {
		return out, false, e
	}
	t, _, assigned, e := coordinatorJoinProgressRowV1(ctx, tx, id, workspace)
	if e != nil {
		return out, false, e
	}
	if e = tx.Rollback(); e != nil {
		return out, false, e
	}
	after, e := coldTaskFile(path)
	if e != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || ctx.Err() != nil {
		return out, false, task.ErrConflict
	}
	return t, assigned, nil
}

// CommitCoordinatorJoinProgressV1 performs exact same-row CAS under an
// existing strict-schema store. The caller owns the original workspace lease
// and separately authenticates the accepted historical Join.
func (store *Store) CommitCoordinatorJoinProgressV1(ctx context.Context, prior task.Task, summary string, at time.Time, verify func() error) (task.Task, error) {
	var zero task.Task
	if ctx == nil || ctx.Err() != nil || verify == nil || !ordinaryCoordinatorProgressTaskV1(prior) || prior.State != task.Active || prior.WorkflowBinding != nil || prior.Completion != nil || prior.Revision >= 1<<53-1 || at.IsZero() || at.Location() != time.UTC || at.Before(prior.UpdatedAt) || len(summary) > 8192 || !utf8.ValidString(summary) || strings.TrimSpace(summary) != summary || string(contract.Redact([]byte(summary))) != summary {
		return zero, task.ErrConflict
	}
	prefix := prior.Progress.Summary
	if prefix != "" {
		prefix += "\n\n"
	}
	if !strings.HasPrefix(summary, prefix) || len(summary) <= len(prefix) {
		return zero, task.ErrConflict
	}
	next := prior
	if e := next.RecordProgress(task.Progress{Summary: summary, Remaining: prior.Progress.Remaining}); e != nil || next.Progress.Summary != summary || !slices.Equal(next.Progress.Remaining, prior.Progress.Remaining) {
		return zero, task.ErrConflict
	}
	next.Progress.Remaining = prior.Progress.Remaining
	next.Revision++
	next.UpdatedAt = at
	tx, e := store.db.BeginTx(ctx, nil)
	if e != nil {
		return zero, e
	}
	defer tx.Rollback()
	if e = verifyExistingTaskSchema(ctx, tx); e != nil {
		return zero, e
	}
	got, old, assigned, e := coordinatorJoinProgressRowV1(ctx, tx, prior.ID, prior.WorkspaceHash)
	expected, ee := json.Marshal(prior)
	body, be := json.Marshal(next)
	if e != nil || ee != nil || be != nil || assigned || !reflect.DeepEqual(got, prior) || !bytes.Equal(old, expected) || ctx.Err() != nil {
		return zero, task.ErrConflict
	}
	if e = verify(); e != nil {
		return zero, e
	}
	res, e := tx.ExecContext(ctx, `UPDATE tasks SET revision=?,body=? WHERE id=? AND revision=? AND body=?`, next.Revision, body, prior.ID, prior.Revision, expected)
	if e != nil {
		return zero, e
	}
	n, e := res.RowsAffected()
	if e != nil || n != 1 {
		return zero, task.ErrConflict
	}
	if e = verify(); e != nil {
		return zero, e
	}
	if e = tx.Commit(); e != nil {
		return zero, e
	}
	return next, nil
}
