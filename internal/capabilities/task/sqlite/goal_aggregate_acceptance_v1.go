package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

const goalAggregateReferenceLimitV1 = 256
const goalAggregateMaxRowBytesV1 = 1 << 20
const goalAggregateMaxScanBytesV1 = 16 << 20

func hasGoalAggregateTaskV1(current task.Task) bool {
	return current.SchemaVersion == task.GoalAggregateAcceptedSchemaVersionV1 || current.GoalAggregateAcceptance != nil
}

// 旧信封不能夹带即使为 null 的保留字段；其余旧 JSON 编码兼容性不变。
func hasGoalAggregateJSONFieldV1(raw []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return true
	}
	for key := range fields {
		if strings.EqualFold(key, "goal_aggregate_acceptance_v1") {
			return true
		}
	}
	return false
}

func canonicalGoalAggregateRowV1(id task.ID, revision uint64, size int64, raw []byte) (task.Task, error) {
	if id == "" || size <= 0 || size > goalAggregateMaxRowBytesV1 || int64(len(raw)) != size {
		return task.Task{}, task.ErrConflict
	}
	current, e := decodeTask(raw, id, revision)
	if e != nil {
		return task.Task{}, e
	}
	canonical, e := json.Marshal(current)
	if e != nil || !bytes.Equal(canonical, raw) {
		return task.Task{}, task.ErrConflict
	}
	return current, nil
}

// 限制 SQLite 返回给进程的单行实际字节，避免先加载过量或不透明损坏的行。
func readGoalAggregateRowV1(ctx context.Context, tx *sql.Tx, id task.ID) (task.Task, []byte, error) {
	var revision uint64
	var size int64
	var raw []byte
	e := tx.QueryRowContext(ctx, `SELECT revision,length(body),CASE WHEN length(body)<=? THEN body ELSE NULL END FROM tasks WHERE id=?`, goalAggregateMaxRowBytesV1, id).Scan(&revision, &size, &raw)
	if errors.Is(e, sql.ErrNoRows) {
		return task.Task{}, nil, task.ErrConflict
	}
	if e != nil {
		return task.Task{}, nil, e
	}
	current, e := canonicalGoalAggregateRowV1(id, revision, size, raw)
	return current, raw, e
}

func goalAggregateNoAssignmentsV1(ctx context.Context, tx *sql.Tx, id task.ID) error {
	var exists bool
	if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assignments WHERE task_id=?)`, id).Scan(&exists); e != nil {
		return e
	}
	if exists {
		return task.ErrConflict
	}
	return nil
}

// 只排除与原 parent 关联的显式特殊绑定；旧 batch 的父身份在外部制品中，
// SQLite 无法独立判定，故保守拒绝同工作区的该批族，不猜测制品正文。
func goalAggregateConflictingReferenceV1(current task.Task, parentID task.ID) bool {
	if b := current.WorkflowBinding; b != nil {
		if b.HasGoalParallelBatchV1() || b.DecisionDelivery != nil && b.DecisionDelivery.GoalID == parentID || b.DecisionThroughReview != nil && b.DecisionThroughReview.GoalID == parentID || b.DecisionThroughReviewBounded != nil && b.DecisionThroughReviewBounded.GoalID == parentID {
			return true
		}
	}
	if r := current.WorkerDecisionThroughReviewAcceptance; r != nil && r.GoalID == parentID {
		return true
	}
	if r := current.GoalAggregateAcceptance; r != nil {
		for _, p := range r.Children {
			if p.TaskID == parentID {
				return true
			}
		}
	}
	return false
}

func validateGoalAggregateParentReferencesTxV1(ctx context.Context, tx *sql.Tx, workspaceHash string, parentID task.ID) error {
	if !contract.ValidEvidenceDigest(workspaceHash) || parentID == "" {
		return task.ErrConflict
	}
	rows, e := tx.QueryContext(ctx, `SELECT id,revision,length(body),CASE WHEN length(body)<=? THEN body ELSE NULL END FROM tasks ORDER BY id LIMIT ?`, goalAggregateMaxRowBytesV1, goalAggregateReferenceLimitV1+1)
	if e != nil {
		return e
	}
	defer rows.Close()
	found := false
	count := 0
	var total int64
	for rows.Next() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var id task.ID
		var revision uint64
		var size int64
		var raw []byte
		if e = rows.Scan(&id, &revision, &size, &raw); e != nil {
			return e
		}
		count++
		if count > goalAggregateReferenceLimitV1 || size <= 0 || size > goalAggregateMaxRowBytesV1 || size > goalAggregateMaxScanBytesV1-total {
			return task.ErrConflict
		}
		total += size
		current, e := canonicalGoalAggregateRowV1(id, revision, size, raw)
		if e != nil || current.WorkspaceHash != workspaceHash {
			return task.ErrConflict
		}
		if id == parentID {
			if found || task.ValidateGoalAggregateParentV1(current) != nil {
				return task.ErrConflict
			}
			found = true
		} else if goalAggregateConflictingReferenceV1(current, parentID) {
			return task.ErrConflict
		}
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return e
	}
	if !found {
		return task.ErrConflict
	}
	return goalAggregateNoAssignmentsV1(ctx, tx, parentID)
}

// ValidateGoalAggregateParentReferencesV1 在同一有界只读快照内排除原父目标的
// 不兼容专属来源。提交时必须在写事务内重复核对，预览本身不授权验收。
func (store *Store) ValidateGoalAggregateParentReferencesV1(ctx context.Context, workspaceHash string, parentID task.ID) error {
	if ctx == nil || ctx.Err() != nil {
		return task.ErrConflict
	}
	tx, e := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	return validateGoalAggregateParentReferencesTxV1(ctx, tx, workspaceHash, parentID)
}

// 冷读只核原父目标与实际子 pin，不让之后无关记录改变历史验收。
func verifyGoalAggregateChildPinsV1(ctx context.Context, tx *sql.Tx, current task.Task) error {
	prior, e := task.GoalAggregatePriorTaskV1(current)
	if e != nil {
		return e
	}
	r := current.GoalAggregateAcceptance
	if e = goalAggregateNoAssignmentsV1(ctx, tx, current.ID); e != nil {
		return e
	}
	for _, pin := range r.Children {
		child, _, e := readGoalAggregateRowV1(ctx, tx, pin.TaskID)
		if e != nil {
			return e
		}
		if task.ValidateGoalAggregateChildV1(prior, child, pin) != nil || child.UpdatedAt.IsZero() || !r.AcceptedAt.After(child.UpdatedAt) {
			return task.ErrConflict
		}
		if e = goalAggregateNoAssignmentsV1(ctx, tx, pin.TaskID); e != nil {
			return e
		}
	}
	return nil
}

// CommitGoalAggregateCompletionV1 仅允许原 schema1/rev1 到已经验证的新
// schema8/rev2，原 Task/全部 child pin/关联排除均在同一 SQLite 事务核验。
// App 负责原租约、Journal 与制品真实性、显式人验；这里不产生任何 Run。
func (store *Store) CommitGoalAggregateCompletionV1(ctx context.Context, current task.Task, expectedPriorDigest string) (task.Task, error) {
	var zero task.Task
	if ctx == nil || ctx.Err() != nil || current.SchemaVersion != task.GoalAggregateAcceptedSchemaVersionV1 || current.Revision != 2 || current.GoalAggregateAcceptance == nil || current.GoalAggregateAcceptance.PriorTaskDigest != expectedPriorDigest || !contract.ValidEvidenceDigest(expectedPriorDigest) {
		return zero, task.ErrConflict
	}
	prior, e := task.GoalAggregatePriorTaskV1(current)
	if e != nil {
		return zero, e
	}
	want, e := json.Marshal(prior)
	if e != nil {
		return zero, e
	}
	body, e := json.Marshal(current)
	if e != nil {
		return zero, e
	}
	if len(body) > goalAggregateMaxRowBytesV1 {
		return zero, task.ErrConflict
	}
	tx, e := store.db.BeginTx(ctx, nil)
	if e != nil {
		return zero, e
	}
	defer tx.Rollback()
	saved, raw, e := readGoalAggregateRowV1(ctx, tx, current.ID)
	if e != nil {
		return zero, e
	}
	digest, e := task.GoalAggregateTaskDigestV1(saved)
	if e != nil || digest != expectedPriorDigest || saved.Revision != 1 || !bytes.Equal(raw, want) {
		return zero, task.ErrConflict
	}
	if e = validateGoalAggregateParentReferencesTxV1(ctx, tx, current.WorkspaceHash, current.ID); e != nil {
		return zero, e
	}
	if e = verifyGoalAggregateChildPinsV1(ctx, tx, current); e != nil {
		return zero, e
	}
	result, e := tx.ExecContext(ctx, `UPDATE tasks SET revision=?,body=? WHERE id=? AND revision=? AND body=?`, current.Revision, body, current.ID, prior.Revision, raw)
	if e != nil {
		return zero, e
	}
	n, e := result.RowsAffected()
	if e != nil {
		return zero, e
	}
	if n != 1 {
		return zero, task.ErrConflict
	}
	if e = tx.Commit(); e != nil {
		return zero, e
	}
	return current, nil
}
