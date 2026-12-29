package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrColdReservationProofUnavailableV1 表示专属保留族标记存在或不能证明缺失；
// 不表示选中 Run 已被领取，也不允许据此取消、恢复或验收任何 Run。
var ErrColdReservationProofUnavailableV1 = errors.New("cold selected Run reservation exclusion unavailable")

// RequireColdNoTaskParallelDecisionReservationsV1 仅在原工作区库没有任何现有保留族标记
// 时提供保守否定筛查。混合工作区必须走专属保留核验；不能只用 JSON run_id 过滤（损坏的
// 原保留可能丢该字段），也不扫描/重放其他任务正文。caller 仍须独立验证选中原 Workflow、Run 和验收事实。
func RequireColdNoTaskParallelDecisionReservationsV1(ctx context.Context, path string, expected os.FileInfo, workspaceHash string, ids []domain.RunID) (err error) {
	if ctx == nil || expected == nil || !contract.ValidEvidenceDigest(workspaceHash) || len(ids) == 0 || len(ids) > 32 {
		return ErrColdReservationProofUnavailableV1
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	selected := map[domain.RunID]bool{}
	for _, id := range ids {
		if !strings.HasPrefix(string(id), "run_") || !workflow.DefinitionID(id).Valid() || selected[id] {
			return ErrColdReservationProofUnavailableV1
		}
		selected[id] = true
	}
	// 比普通冷链更窄：当前经验引用路由只接受完全无边车的已检查点数据库。
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil {
		return errors.Join(ErrColdReservationProofUnavailableV1, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return errors.Join(ErrColdReservationProofUnavailableV1, e)
	}
	db.SetMaxOpenConns(1)
	defer func() {
		closeErr := db.Close()
		after, observeErr := observeColdWorkflowFilesV1(path)
		if closeErr != nil || observeErr != nil || !before.same(after) || ctx.Err() != nil {
			err = errors.Join(err, ErrColdReservationProofUnavailableV1, closeErr, observeErr, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return errors.Join(ErrColdReservationProofUnavailableV1, e)
	}
	defer tx.Rollback()
	var version int
	if e = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil || version < 1 || version > definitionSchemaVersion {
		return errors.Join(ErrColdReservationProofUnavailableV1, e)
	}
	// 只复用既有已登记迁移的核验分支，不运行建表或升级；immutable 是第二道物理只读门。
	if e = migrateWorkflowEvents(ctx, tx, version); e != nil {
		return errors.Join(ErrColdReservationProofUnavailableV1, e)
	}
	if version == definitionSchemaVersion {
		if e = migrateDefinitions(ctx, tx, version); e != nil {
			return errors.Join(ErrColdReservationProofUnavailableV1, e)
		}
	}
	// 缺失原工作区行不能把任意/外国库冒充同一空保留工作区。
	var marker int
	if e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash=? LIMIT 1`, workspaceHash).Scan(&marker); e != nil {
		return errors.Join(ErrColdReservationProofUnavailableV1, e)
	}
	// 仅按持久行的保留世代/类型/前缀查存在性。任一保留标记即拒绝，哪怕属于其他 Run；
	// 未知世代亦不能被证明为普通链。不要取 payload_json、列举 WorkflowID 或打开通用 Store。
	args := []any{workspaceHash, len(workflow.TaskParallelWorkflowIDPrefixV2), workflow.TaskParallelWorkflowIDPrefixV2, workflow.SchemaVersion, workflow.GoalWorkerMemoryIntentEventSchemaV1, workflow.ManualSkillStartIntentEventSchemaV1, workflow.ManualSkillReferenceStartIntentEventSchemaV1, workflow.EventRunCreated, workflow.EventStepStarted, workflow.EventStepFinished, workflow.EventRunFinished, workflow.EventWorkflowPaused, workflow.EventWorkflowContinued, workflow.EventRetryAuthorized, workflow.EventGateDecided}
	args = append(args, taskParallelReservedEventArgsV2()...)
	e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash=? AND (substr(workflow_id,1,?)=? OR typeof(workflow_id)<>'text' OR typeof(schema_version)<>'integer' OR typeof(event_type)<>'text' OR schema_version NOT IN (0,?,?,?,?) OR event_type NOT IN (?,?,?,?,?,?,?,?) OR `+taskParallelReservedEventPredicateV2+`) LIMIT 1`, args...).Scan(&marker)
	if !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(ErrColdReservationProofUnavailableV1, e)
	}
	if e = tx.Rollback(); e != nil {
		return errors.Join(ErrColdReservationProofUnavailableV1, e)
	}
	return nil
}
