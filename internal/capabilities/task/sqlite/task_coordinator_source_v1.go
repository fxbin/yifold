// Coordinator 源只读原本机普通未分配任务；不跟随特殊父任务的子证据。
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

const taskCoordinatorSourceMaxBytesV1 = 512 * 1024

// ReadColdOrdinaryUnassignedTaskV1 仅在无边车的原库读取一个有界普通任务；
// 分配只作存在判断。旧任务冷读、Goal 聚合验收和历史接口不受影响。
func ReadColdOrdinaryUnassignedTaskV1(ctx context.Context, path string, id task.ID, workspace string, revision uint64) (out task.Task, err error) {
	if ctx == nil || ctx.Err() != nil || id == "" || !contract.ValidEvidenceDigest(workspace) || revision == 0 || revision > 1<<53-1 {
		return out, task.ErrConflict
	}
	before, e := coldTaskFile(path)
	if e != nil {
		return out, e
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return out, e
	}
	db.SetMaxOpenConns(1)
	store := Store{db: db}
	closed := false
	defer func() {
		if !closed {
			if e := store.Close(); e != nil {
				out = task.Task{}
				err = errors.Join(err, e)
			}
		}
	}()
	if e = store.initialize(ctx, true); e != nil {
		return out, e
	}
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	var raw []byte
	// 先按原坐标限定单行；不加载超限/非 BLOB 或任何分配正文。
	if e = tx.QueryRowContext(ctx, `SELECT CASE WHEN typeof(body)='blob' AND length(body)<=? THEN body ELSE NULL END FROM tasks WHERE id=? AND revision=?`, taskCoordinatorSourceMaxBytesV1, id, revision).Scan(&raw); e != nil || len(raw) == 0 {
		return out, task.ErrConflict
	}
	var shape struct {
		SchemaVersion int `json:"schema_version"`
	}
	if json.Unmarshal(raw, &shape) != nil || shape.SchemaVersion != task.SchemaVersion {
		return out, task.ErrConflict
	}
	current, e := decodeTask(raw, id, revision)
	if e != nil || current.SchemaVersion != task.SchemaVersion || current.WorkspaceHash != workspace || current.State != task.Active || current.Definition.IssueSource != nil || current.WorkflowBinding != nil || current.Completion != nil || current.GoalAggregateAcceptance != nil || current.WorkerDecisionThroughReviewAcceptance != nil {
		return out, task.ErrConflict
	}
	canonical, e := json.Marshal(current)
	if e != nil || !bytes.Equal(canonical, raw) {
		return out, task.ErrConflict
	}
	var assigned bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assignments WHERE task_id=?)`, id).Scan(&assigned); e != nil || assigned {
		return out, task.ErrConflict
	}
	if e = tx.Rollback(); e != nil {
		return out, e
	}
	e = store.Close()
	closed = true
	if e != nil {
		return out, e
	}
	after, e := coldTaskFile(path)
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) || ctx.Err() != nil {
		return out, task.ErrConflict
	}
	return current, nil
}
