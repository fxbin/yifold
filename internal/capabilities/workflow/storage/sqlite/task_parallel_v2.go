/*
 * [INPUT]: 同一 workflow.db 的既有事件表、已保存定义索引、Task V2 规范事件与预期完整链头。
 * [OUTPUT]: 事务内候选重放、一次身份追加、独立冷读回执和严格 Run 领取归属查询。
 * [POS]: 新事件世代专用存储；不修改旧迁移，不签发权限、不启动或恢复 Run。
 */
// 本文件持久化 Task 并行实例的独立事件世代。
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrTaskParallelCommitUnconfirmedV2 表示提交或其后观察未能确认；调用者只能按原身份冷查，不能重领。
var ErrTaskParallelCommitUnconfirmedV2 = errors.New("task parallel v2 commit or cold readback unconfirmed; do not retry")

// TaskParallelHeadV2 比较当前链头的连续序号和原始哈希。
type TaskParallelHeadV2 struct {
	Sequence uint64
	Hash     string
}

// TaskParallelReadV2 是同一 SQLite 读取快照的原始链与严格领域投影。
type TaskParallelReadV2 struct {
	Events   []workflow.Event
	Snapshot *workflow.TaskParallelSnapshotV2
}

// TaskParallelAppendReceiptV2 仅当 Confirmed 为真时表示独立冷查已经确认原尝试。
type TaskParallelAppendReceiptV2 struct {
	Attempted    workflow.Event
	Confirmed    bool
	ReadbackHead TaskParallelHeadV2
}

// TaskParallelRunOwnerV2 保留准确预分配的领取及可能存在的绑定，不宣称实际 Journal 已存在。
type TaskParallelRunOwnerV2 struct {
	WorkflowID    workflow.ID
	WorkspaceHash string
	Head          TaskParallelHeadV2
	Created       workflow.TaskParallelCreatedPayloadV2
	Node          workflow.TaskParallelNodeV2
}

// taskParallelEventHeadV2 返回投影对应的唯一链头。
func taskParallelEventHeadV2(snapshot *workflow.TaskParallelSnapshotV2) TaskParallelHeadV2 {
	return TaskParallelHeadV2{Sequence: snapshot.HeadSeq, Hash: snapshot.HeadHash}
}

// loadTaskParallelEventsV2 在同一事务中读取有界原始行；完整链形状由纯投影再次验证。
func loadTaskParallelEventsV2(ctx context.Context, tx *sql.Tx, id workflow.ID) ([]workflow.Event, error) {
	const maxRead = workflow.TaskParallelDecisionDeliveryMaxEventsV2 + 1
	// schema4/5/6 原始负载必须是实际写入的 BLOB；schema5/6 限制原负载大小，旧行仍使用原有解码。
	rows, err := tx.QueryContext(ctx, `SELECT schema_version, event_id, workflow_id, workspace_hash, seq, occurred_at, event_type,
		CASE WHEN schema_version IN (?, ?, ?, ?) AND typeof(payload_json) <> 'blob' THEN NULL
		WHEN schema_version IN (?, ?, ?) AND length(payload_json) > ? THEN NULL
		WHEN schema_version = ? AND (typeof(payload_json) <> 'blob' OR length(payload_json) > ?) THEN NULL
		WHEN schema_version IN (?, ?) AND (typeof(payload_json) <> 'blob' OR length(payload_json) > ?) THEN NULL
		WHEN (schema_version = ? OR `+verifiedProcedureAssistMarkerPredicateV1+`) AND (typeof(payload_json) <> 'blob' OR length(payload_json) > ?) THEN NULL
 WHEN (schema_version = ? OR substr(workflow_id,1,?) = ?) AND (typeof(payload_json) <> 'blob' OR length(payload_json) > ?) THEN NULL
		WHEN (schema_version = ? OR event_type IN (?, ?, ?)) AND (typeof(payload_json) <> 'blob' OR length(payload_json) > ?) THEN NULL ELSE payload_json END,
		prev_hash, event_hash FROM workflow_events WHERE workflow_id = ? ORDER BY seq ASC LIMIT ?`,
		workflow.TaskParallelBatchSecondEventSchemaV2, workflow.TaskParallelDecisionDeliveryEventSchemaV1, workflow.TaskParallelDecisionDeliveryEventSchemaV2, workflow.TaskParallelDecisionDeliveryEventSchemaV3,
		workflow.TaskParallelDecisionDeliveryEventSchemaV1, workflow.TaskParallelDecisionDeliveryEventSchemaV2, workflow.TaskParallelDecisionDeliveryEventSchemaV3, taskParallelDecisionDeliveryStorePayloadMaxV1,
		workflow.GoalWorkerMemoryIntentEventSchemaV1, workflow.MaxGoalWorkerMemoryIntentPayloadBytes,
		workflow.ManualSkillStartIntentEventSchemaV1, workflow.ManualSkillReferenceStartIntentEventSchemaV1, workflow.MaxManualSkillStartIntentPayloadBytes,
		workflow.VerifiedProcedureAssistIntentEventSchemaV1, workflow.MaxVerifiedProcedureAssistIntentPayloadBytesV1,
		workflow.GoalDAGClaimIntentEventSchemaV1, len(workflow.GoalDAGClaimWorkflowIDPrefixV1), workflow.GoalDAGClaimWorkflowIDPrefixV1, workflow.MaxGoalDAGClaimIntentPayloadBytesV1,
		workflow.BuilderAgentParallelRootsSchemaV1, workflow.BuilderAgentParallelRootsClaimedV1, workflow.BuilderAgentParallelJoinClaimedV1, workflow.BuilderAgentParallelHumanDecidedV1, workflow.BuilderAgentParallelRootsMaxPayloadV1, id, maxRead)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]workflow.Event, 0, maxRead)
	for rows.Next() {
		event, err := scanWorkflowEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

// verifyTaskParallelDefinitionIndexV2 确认真正保存的定义索引仍与原始定义制品锚点完全一致。
func verifyTaskParallelDefinitionIndexV2(ctx context.Context, tx *sql.Tx, s *workflow.TaskParallelSnapshotV2) error {
	return verifyTaskParallelDefinitionRefV2(ctx, tx, s.WorkspaceHash, s.Created.Definition)
}

// verifyTaskParallelDefinitionRefV2 核对共用既有定义索引，不依赖事件世代。
func verifyTaskParallelDefinitionRefV2(ctx context.Context, tx *sql.Tx, workspace string, ref workflow.DefinitionRef) error {
	var sha string
	var size int64
	err := tx.QueryRowContext(ctx, `SELECT artifact_sha256, artifact_bytes FROM workflow_definitions WHERE workspace_hash = ? AND definition_id = ? AND revision = ?`, workspace, ref.ID, ref.Revision).Scan(&sha, &size)
	if err != nil {
		return fmt.Errorf("%w: task parallel v2 definition index: %w", ErrPersistedContent, err)
	}
	if sha != ref.Artifact.SHA256 || size != ref.Artifact.Bytes {
		return fmt.Errorf("%w: task parallel v2 definition index mismatch", ErrPersistedContent)
	}
	return nil
}

// projectTaskParallelTxV2 从同一事务的原始行、精确定义索引与正文完成重放。
func projectTaskParallelTxV2(ctx context.Context, tx *sql.Tx, id workflow.ID, definitionJSON []byte) (TaskParallelReadV2, error) {
	events, err := loadTaskParallelEventsV2(ctx, tx, id)
	if err != nil {
		return TaskParallelReadV2{}, err
	}
	if len(events) == 0 {
		return TaskParallelReadV2{}, sql.ErrNoRows
	}
	s, err := workflow.ProjectTaskParallelV2(events, definitionJSON)
	if err != nil || s.WorkflowID != id {
		return TaskParallelReadV2{}, fmt.Errorf("%w: invalid task parallel v2 chain: %v", ErrPersistedContent, err)
	}
	if err := verifyTaskParallelDefinitionIndexV2(ctx, tx, s); err != nil {
		return TaskParallelReadV2{}, err
	}
	return TaskParallelReadV2{Events: events, Snapshot: s}, nil
}

// openTaskParallelReadV2 使用原 Store 的既有规范路径独立冷读；不新建或迁移数据库。
func (store *Store) openTaskParallelReadV2(ctx context.Context) (*Store, *sql.Tx, error) {
	if store == nil || store.path == "" {
		return nil, nil, errors.New("task parallel v2 requires a path-bound workflow store")
	}
	cold, err := OpenReadOnly(store.path)
	if err != nil {
		return nil, nil, err
	}
	tx, err := cold.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		_ = cold.Close()
		return nil, nil, err
	}
	return cold, tx, nil
}

// ReadTaskParallelV2 从现有 workflow.db 独立冷读专属链；不会把旧线性链读作新模式。
func (store *Store) ReadTaskParallelV2(ctx context.Context, id workflow.ID, definitionJSON []byte) (TaskParallelReadV2, error) {
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return TaskParallelReadV2{}, err
	}
	defer cold.Close()
	defer tx.Rollback()
	return projectTaskParallelTxV2(ctx, tx, id, definitionJSON)
}

// taskParallelOwnerIDsV2 从冻结领取事件中查找候选，不以候选声称已存在 Run。
func taskParallelOwnerIDsV2(ctx context.Context, tx *sql.Tx, workspace string, runID domain.RunID, creationID string, includeLegacy bool) ([]workflow.ID, error) {
	if runID == "" && creationID == "" {
		return nil, errors.New("task parallel v2 owner requires an identity")
	}
	runs, creations, err := taskParallelReservationsTxV2(ctx, tx, workspace)
	if err != nil {
		return nil, err
	}
	// 仅新增专属领取需要先核旧身份：普通 legacy-only 的旧追加保持原行为。
	if includeLegacy && len(runs) == 0 && len(creations) == 0 {
		if err := verifyLegacyReservationOverlapV2(ctx, tx, workspace, runs, creations); err != nil {
			return nil, err
		}
	}
	query := `SELECT DISTINCT e.workflow_id FROM workflow_events e, json_each(CAST(e.payload_json AS TEXT), '$.claims') c WHERE e.workspace_hash = ? AND e.event_type IN (?, ?, ?, ?, ?, ?, ?, ?) AND ((? != '' AND json_extract(c.value, '$.run_id') = ?) OR (? != '' AND json_extract(c.value, '$.creation_event_id') = ?))`
	args := []any{workspace, workflow.TaskParallelWaveClaimedV2, workflow.TaskParallelBatchWaveClaimedV1, workflow.TaskParallelBatchSecondWaveClaimedV2, workflow.TaskParallelDecisionDeliveryWaveClaimedV1, workflow.TaskParallelDecisionDeliveryWaveClaimedV2, workflow.TaskParallelDecisionDeliveryWaveClaimedV3, workflow.BuilderAgentParallelRootsClaimedV1, workflow.BuilderAgentParallelJoinClaimedV1, runID, runID, creationID, creationID}
	// 预留的自动 Join 已由完整原链扫描核验；它与后续同号领取属于同一个所有者。
	query += ` UNION SELECT DISTINCT workflow_id FROM workflow_events WHERE workspace_hash = ? AND schema_version = ? AND event_type = ? AND ((? != '' AND json_extract(CAST(payload_json AS TEXT), '$.auto_join_v1.join.run_id') = ?) OR (? != '' AND json_extract(CAST(payload_json AS TEXT), '$.auto_join_v1.join.creation_event_id') = ?))`
	args = append(args, workspace, workflow.BuilderAgentParallelRootsSchemaV1, workflow.BuilderAgentParallelRootsClaimedV1, runID, runID, creationID, creationID)
	// schema12 has an immutable first-Worker reservation in its Created envelope.
	query += ` UNION SELECT DISTINCT workflow_id FROM workflow_events WHERE workspace_hash = ? AND schema_version = ? AND event_type = ? AND ((? != '' AND json_extract(CAST(payload_json AS TEXT), '$.goal_dag_claim_intent_v1.worker_run_id') = ?) OR (? != '' AND json_extract(CAST(payload_json AS TEXT), '$.goal_dag_claim_intent_v1.worker_creation_event_id') = ?))`
	args = append(args, workspace, workflow.GoalDAGClaimIntentEventSchemaV1, workflow.EventRunCreated, runID, runID, creationID, creationID)
	// Window schema12 reserves an independent Reviewer coordinate in Created,
	// not a started Reviewer Run. The complete scanner authenticates the marker shape.
	query += ` UNION SELECT DISTINCT workflow_id FROM workflow_events WHERE workspace_hash=? AND schema_version=? AND event_type=? AND json_extract(CAST(payload_json AS TEXT), '$.goal_dag_claim_intent_v1.selected_mode')=? AND ((? != '' AND json_extract(CAST(payload_json AS TEXT), '$.goal_dag_claim_intent_v1.reviewer_run_id')=?) OR (? != '' AND json_extract(CAST(payload_json AS TEXT), '$.goal_dag_claim_intent_v1.reviewer_creation_event_id')=?))`
	args = append(args, workspace, workflow.GoalDAGClaimIntentEventSchemaV1, workflow.EventRunCreated, workflow.GoalDAGNativeWindowScopedModeV2, runID, runID, creationID, creationID)
	// The ordinary assisted schema13 has a dedicated original Worker reservation.
	query += ` UNION SELECT DISTINCT workflow_id FROM workflow_events WHERE workspace_hash=? AND schema_version=? AND event_type=? AND ((? != '' AND json_extract(CAST(payload_json AS TEXT), '$.verified_procedure_assist_intent_v1.worker_run_id')=?) OR (? != '' AND json_extract(CAST(payload_json AS TEXT), '$.verified_procedure_assist_intent_v1.worker_creation_event_id')=?))`
	args = append(args, workspace, workflow.VerifiedProcedureAssistIntentEventSchemaV1, workflow.EventRunCreated, runID, runID, creationID, creationID)
	// The exact projected seq4 Program and seq6 Reviewer are dedicated reservations, not a legacy
	// fallback. Full chain verification above validates its role, fields and ancestry.
	query += ` UNION SELECT DISTINCT workflow_id FROM workflow_events WHERE workspace_hash = ? AND substr(workflow_id,1,?) = ? AND schema_version = ? AND seq IN (4,6) AND event_type = ? AND ((? != '' AND json_extract(CAST(payload_json AS TEXT), '$.run_id') = ?) OR (? != '' AND json_extract(CAST(payload_json AS TEXT), '$.creation_event_id') = ?))`
	args = append(args, workspace, len(workflow.GoalDAGClaimWorkflowIDPrefixV1), workflow.GoalDAGClaimWorkflowIDPrefixV1, workflow.SchemaVersion, workflow.EventStepStarted, runID, runID, creationID, creationID)
	if includeLegacy {
		query += ` UNION SELECT DISTINCT workflow_id FROM workflow_events WHERE workspace_hash = ? AND event_type = ? AND ((? != '' AND json_extract(CAST(payload_json AS TEXT), '$.run_id') = ?) OR (? != '' AND json_extract(CAST(payload_json AS TEXT), '$.creation_event_id') = ?))`
		args = append(args, workspace, workflow.EventStepStarted, runID, runID, creationID, creationID)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []workflow.ID{}
	for rows.Next() {
		var id workflow.ID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// rejectTaskParallelReservationCollisionV2 拒绝旧追加占用已在新世代冻结的 Run 或创建事件身份。
func rejectTaskParallelReservationCollisionV2(ctx context.Context, tx *sql.Tx, event workflow.Event) error {
	if event.Type != workflow.EventStepStarted {
		return nil
	}
	var p workflow.StepStartedPayload
	if err := json.Unmarshal(event.Payload, &p); err != nil {
		return err
	}
	if p.RunID == "" && p.CreationEventID == "" {
		return nil
	}
	ids, err := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, domain.RunID(p.RunID), p.CreationEventID, false)
	if err != nil {
		return err
	}
	if len(ids) != 0 {
		return fmt.Errorf("%w: task parallel v2 reservation already owns Run identity", workflow.ErrConflict)
	}
	return nil
}

// ReadTaskParallelRunOwnerV2 冷查唯一 V2 领取，并在同一读取快照重放其真实保存定义与完整链。
// 仅旧实例归属或无匹配返回 sql.ErrNoRows；重复或不完整新链失败关闭。
func (store *Store) ReadTaskParallelRunOwnerV2(ctx context.Context, workspace string, runID domain.RunID, definitionJSON []byte) (TaskParallelRunOwnerV2, error) {
	if workspace == "" || runID == "" {
		return TaskParallelRunOwnerV2{}, errors.New("task parallel v2 owner requires workspace and RunID")
	}
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return TaskParallelRunOwnerV2{}, err
	}
	defer cold.Close()
	defer tx.Rollback()
	v2, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", false)
	if err != nil {
		return TaskParallelRunOwnerV2{}, err
	}
	if len(v2) == 0 {
		return TaskParallelRunOwnerV2{}, sql.ErrNoRows
	}
	all, err := taskParallelOwnerIDsV2(ctx, tx, workspace, runID, "", true)
	if err != nil {
		return TaskParallelRunOwnerV2{}, err
	}
	if len(v2) != 1 || len(all) != 1 || all[0] != v2[0] {
		return TaskParallelRunOwnerV2{}, fmt.Errorf("%w: nonunique task parallel v2 Run owner", ErrPersistedContent)
	}
	loaded, err := projectTaskParallelTxV2(ctx, tx, v2[0], definitionJSON)
	if err != nil {
		return TaskParallelRunOwnerV2{}, err
	}
	s := loaded.Snapshot
	if s.WorkspaceHash != workspace {
		return TaskParallelRunOwnerV2{}, fmt.Errorf("%w: task parallel v2 owner workspace mismatch", ErrPersistedContent)
	}
	for _, n := range s.Nodes {
		if n.Claim != nil && n.Claim.RunID == runID {
			ids, err := taskParallelOwnerIDsV2(ctx, tx, workspace, "", n.Claim.CreationEventID, true)
			if err != nil {
				return TaskParallelRunOwnerV2{}, err
			}
			if len(ids) != 1 || ids[0] != v2[0] {
				return TaskParallelRunOwnerV2{}, fmt.Errorf("%w: nonunique task parallel v2 creation identity", ErrPersistedContent)
			}
			return TaskParallelRunOwnerV2{WorkflowID: s.WorkflowID, WorkspaceHash: s.WorkspaceHash, Head: taskParallelEventHeadV2(s), Created: s.Created, Node: n}, nil
		}
	}
	return TaskParallelRunOwnerV2{}, fmt.Errorf("%w: task parallel v2 claim owner index mismatch", ErrPersistedContent)
}

// equalTaskParallelEventV2 比较原尝试的所有持久字段与负载字节，不用新事件推测提交结果。
func equalTaskParallelEventV2(a, b workflow.Event) bool {
	return a.SchemaVersion == b.SchemaVersion && a.EventID == b.EventID && a.WorkflowID == b.WorkflowID && a.WorkspaceHash == b.WorkspaceHash &&
		a.Seq == b.Seq && a.OccurredAt.Equal(b.OccurredAt) && a.Type == b.Type &&
		bytes.Equal(a.Payload, b.Payload) && a.PrevHash == b.PrevHash && a.EventHash == b.EventHash
}

// AppendTaskParallelV2 在现有 workflow.db 中以 exact seq/hash CAS、完整候选重放及一次身份追加声明。
// 返回成功仅表示独立冷读确认；未知提交保留原尝试身份供显式查询，不重试。
func (store *Store) AppendTaskParallelV2(ctx context.Context, expected TaskParallelHeadV2, draft workflow.EventDraft, eventID string, definitionJSON []byte) (TaskParallelAppendReceiptV2, error) {
	if store == nil || store.path == "" || store.readOnly || !strings.HasPrefix(string(draft.WorkflowID), workflow.TaskParallelWorkflowIDPrefixV2) ||
		expected.Sequence >= math.MaxInt64 || draft.OccurredAt.IsZero() || len(definitionJSON) == 0 {
		return TaskParallelAppendReceiptV2{}, errors.New("task parallel v2 requires a writable path-bound Store, exact draft and definition")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	defer tx.Rollback()
	events, err := loadTaskParallelEventsV2(ctx, tx, draft.WorkflowID)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	head := TaskParallelHeadV2{Hash: workflow.GenesisHash}
	if len(events) != 0 {
		s, err := workflow.ProjectTaskParallelV2(events, definitionJSON)
		if err != nil {
			return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel v2 old chain: %v", ErrPersistedContent, err)
		}
		head = taskParallelEventHeadV2(s)
		if err := verifyTaskParallelDefinitionIndexV2(ctx, tx, s); err != nil {
			return TaskParallelAppendReceiptV2{}, err
		}
	}
	if head != expected {
		return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel v2 exact head changed", workflow.ErrConflict)
	}
	event, err := workflow.NewTaskParallelEventV2(draft, eventID, head.Sequence+1, head.Hash)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	candidate, err := workflow.ProjectTaskParallelV2(append(events, event), definitionJSON)
	if err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if err := verifyTaskParallelDefinitionIndexV2(ctx, tx, candidate); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	if event.Type == workflow.TaskParallelWaveClaimedV2 {
		var wave workflow.TaskParallelWavePayloadV2
		// 已由完整候选重放精确规范解码，此处只索引冻结的 Run 和创建身份。
		if err := json.Unmarshal(event.Payload, &wave); err != nil {
			return TaskParallelAppendReceiptV2{}, err
		}
		for _, c := range wave.Claims {
			ids, err := taskParallelOwnerIDsV2(ctx, tx, event.WorkspaceHash, c.RunID, c.CreationEventID, true)
			if err != nil {
				return TaskParallelAppendReceiptV2{}, err
			}
			if len(ids) != 0 {
				return TaskParallelAppendReceiptV2{}, fmt.Errorf("%w: task parallel v2 Run or creation identity already reserved", workflow.ErrConflict)
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.UTC().Format(time.RFC3339Nano),
		event.Type, []byte(event.Payload), event.PrevHash, event.EventHash); err != nil {
		return TaskParallelAppendReceiptV2{}, err
	}
	result := TaskParallelAppendReceiptV2{Attempted: event}
	if err := tx.Commit(); err != nil {
		return result, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	readback, err := store.ReadTaskParallelV2(ctx, event.WorkflowID, definitionJSON)
	if err != nil {
		return result, errors.Join(ErrTaskParallelCommitUnconfirmedV2, err)
	}
	if uint64(len(readback.Events)) < event.Seq || !equalTaskParallelEventV2(readback.Events[event.Seq-1], event) {
		return result, ErrTaskParallelCommitUnconfirmedV2
	}
	result.Confirmed = true
	result.ReadbackHead = taskParallelEventHeadV2(readback.Snapshot)
	return result, nil
}

// HasTaskParallelRunReservationV2 只读否定准入检查；候选领取不代表已创建或可启动 Run。
func (store *Store) HasTaskParallelRunReservationV2(ctx context.Context, workspace string, runID domain.RunID) (bool, error) {
	if workspace == "" || runID == "" {
		return false, errors.New("task parallel v2 reservation requires exact workspace and RunID")
	}
	cold, tx, err := store.openTaskParallelReadV2(ctx)
	if err != nil {
		return false, err
	}
	defer cold.Close()
	defer tx.Rollback()
	runs, _, err := taskParallelReservationsTxV2(ctx, tx, workspace)
	if err != nil {
		return false, err
	}
	return runs[runID], nil
}

// taskParallelReservationsTxV2 在同一快照严格重建所有保留世代原链，负向查询不能因索引字段损坏而放行。
func taskParallelReservationsTxV2(ctx context.Context, tx *sql.Tx, workspace string) (map[domain.RunID]bool, map[string]bool, error) {
	return taskParallelReservationsWithDeliverySlotsTxV1(ctx, tx, workspace, make(map[workflow.WorkerDecisionDeliverySlotV1]bool))
}

// taskParallelReservationsWithDeliverySlotsTxV1 同一原快照另核 schema5 的稳定材料接收槽，不改变旧查询声明。
func taskParallelReservationsWithDeliverySlotsTxV1(ctx context.Context, tx *sql.Tx, workspace string, slots map[workflow.WorkerDecisionDeliverySlotV1]bool) (map[domain.RunID]bool, map[string]bool, error) {
	// 不能只按 JSON 中的 run_id 找候选：损坏的原领取可能恰好删掉该字段。
	// 同一冷读事务内，先核实本工作区全部保留命名或 V2 世代的有界原始链。
	const maxChains = 4096
	// This selected ordinary route owns only the original physical workspace.
	var foreign int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? AND (schema_version=? OR `+verifiedProcedureAssistMarkerPredicateV1+`) LIMIT 1`, workspace, workflow.VerifiedProcedureAssistIntentEventSchemaV1).Scan(&foreign)
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, errors.Join(ErrPersistedContent, err)
	}
	args := []any{workspace, len(workflow.TaskParallelWorkflowIDPrefixV2), workflow.TaskParallelWorkflowIDPrefixV2, workflow.GoalDAGClaimIntentEventSchemaV1, len(workflow.GoalDAGClaimWorkflowIDPrefixV1), workflow.GoalDAGClaimWorkflowIDPrefixV1, workflow.VerifiedProcedureAssistIntentEventSchemaV1}
	args = append(args, taskParallelReservedEventArgsV2()...)
	args = append(args, maxChains+1)
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT workflow_id FROM workflow_events WHERE workspace_hash = ? AND
		(substr(workflow_id, 1, ?) = ? OR schema_version = ? OR substr(workflow_id, 1, ?) = ? OR schema_version=? OR `+verifiedProcedureAssistMarkerPredicateV1+` OR `+taskParallelReservedEventPredicateV2+`)
		ORDER BY workflow_id LIMIT ?`, args...)
	if err != nil {
		return nil, nil, err
	}
	var ids []workflow.ID
	for rows.Next() {
		var id workflow.ID
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, nil, err
	}
	if len(ids) > maxChains {
		return nil, nil, fmt.Errorf("%w: task parallel v2 reservation scope exceeds cold-read bound", ErrPersistedContent)
	}
	claimed := make(map[domain.RunID]bool)
	creationIDs := make(map[string]bool)
	dagSeen := false
	dagBinds := make(map[string]workflow.Event)
	for _, id := range ids {
		events, err := loadTaskParallelEventsV2(ctx, tx, id)
		if err != nil {
			return nil, nil, err
		}
		if len(events) == 0 {
			return nil, nil, fmt.Errorf("%w: missing task parallel v2 reservation chain", ErrPersistedContent)
		}
		if events[0].SchemaVersion == workflow.VerifiedProcedureAssistIntentEventSchemaV1 {
			m, e := validateVerifiedProcedureAssistOwnerMarkerV1(ctx, tx, events, id, workspace)
			if e != nil {
				return nil, nil, e
			}
			run := domain.RunID(m.WorkerRunID)
			if claimed[run] || creationIDs[m.WorkerCreationEventID] {
				return nil, nil, fmt.Errorf("%w: duplicate verified procedure assist reservation", ErrPersistedContent)
			}
			claimed[run] = true
			creationIDs[m.WorkerCreationEventID] = true
			continue
		}
		if workflow.IsGoalDAGClaimWorkflowIDV1(id) || events[0].SchemaVersion == workflow.GoalDAGClaimIntentEventSchemaV1 {
			if dagSeen {
				return nil, nil, fmt.Errorf("%w: multiple Goal DAG reservation chains", ErrPersistedContent)
			}
			m, e := validateGoalDAGOwnerMarkerV1(ctx, tx, events, id, workspace)
			if e != nil {
				return nil, nil, e
			}
			run := domain.RunID(m.WorkerRunID)
			if claimed[run] || creationIDs[m.WorkerCreationEventID] {
				return nil, nil, fmt.Errorf("%w: duplicate Goal DAG reservation", ErrPersistedContent)
			}
			claimed[run] = true
			creationIDs[m.WorkerCreationEventID] = true
			if m.SelectedMode == workflow.GoalDAGNativeWindowScopedModeV2 {
				reviewer := domain.RunID(m.ReviewerRunID)
				if claimed[reviewer] || creationIDs[m.ReviewerCreationEventID] {
					return nil, nil, fmt.Errorf("%w: duplicate Goal DAG Window Reviewer reservation", ErrPersistedContent)
				}
				claimed[reviewer] = true
				creationIDs[m.ReviewerCreationEventID] = true
			}
			dagSeen = true
			if len(events) >= 2 {
				dagBinds[events[1].EventID] = events[1]
			}
			if len(events) >= 4 {
				var p workflow.StepStartedPayload
				if e := json.Unmarshal(events[3].Payload, &p); e != nil || p.RunID == "" || p.CreationEventID == "" || claimed[domain.RunID(p.RunID)] || creationIDs[p.CreationEventID] {
					return nil, nil, fmt.Errorf("%w: duplicate or invalid Goal DAG Program reservation", ErrPersistedContent)
				}
				claimed[domain.RunID(p.RunID)] = true
				creationIDs[p.CreationEventID] = true
				dagBinds[events[3].EventID] = events[3]
			}
			if len(events) >= 6 {
				var r workflow.StepStartedPayload
				if e := json.Unmarshal(events[5].Payload, &r); e != nil || r.RunID == "" || r.CreationEventID == "" || claimed[domain.RunID(r.RunID)] || creationIDs[r.CreationEventID] {
					return nil, nil, fmt.Errorf("%w: duplicate or invalid Goal DAG Reviewer reservation", ErrPersistedContent)
				}
				claimed[domain.RunID(r.RunID)] = true
				creationIDs[r.CreationEventID] = true
				dagBinds[events[5].EventID] = events[5]
			}
			continue
		}
		if events[0].SchemaVersion == workflow.BuilderAgentParallelRootsSchemaV1 || events[0].Type == workflow.BuilderAgentParallelRootsClaimedV1 {
			if err := scanBuilderAgentParallelRootsReservationsV1(events, id, workspace, claimed, creationIDs); err != nil {
				return nil, nil, err
			}
			continue
		}
		if workflow.IsTaskParallelDecisionDeliveryWorkflowIDV3(id) {
			if err := scanTaskParallelDecisionDeliveryReservationsV3(events, id, workspace, claimed, creationIDs, slots); err != nil {
				return nil, nil, err
			}
			continue
		}
		if workflow.IsTaskParallelDecisionDeliveryWorkflowIDV2(id) {
			if err := scanTaskParallelDecisionDeliveryReservationsV2(events, id, workspace, claimed, creationIDs, slots); err != nil {
				return nil, nil, err
			}
			continue
		}
		if workflow.IsTaskParallelDecisionDeliveryWorkflowIDV1(id) {
			if err := scanTaskParallelDecisionDeliveryReservationsV1(events, id, workspace, claimed, creationIDs, slots); err != nil {
				return nil, nil, err
			}
			continue
		}
		prev, finished := workflow.GenesisHash, false
		seen := make(map[string]bool, len(events))
		for i, event := range events {
			draft := workflow.EventDraft{WorkflowID: event.WorkflowID, WorkspaceHash: event.WorkspaceHash, Type: event.Type, OccurredAt: event.OccurredAt, Payload: event.Payload}
			var rebuilt workflow.Event
			var err error
			if workflow.IsTaskParallelBatchSecondWorkflowIDV2(id) {
				rebuilt, err = workflow.NewTaskParallelBatchSecondEventV2(draft, event.EventID, uint64(i+1), prev)
			} else if workflow.IsTaskParallelBatchWorkflowIDV1(id) {
				rebuilt, err = workflow.NewTaskParallelBatchEventV1(draft, event.EventID, uint64(i+1), prev)
			} else {
				rebuilt, err = workflow.NewTaskParallelEventV2(draft, event.EventID, uint64(i+1), prev)
			}
			if err != nil || finished || seen[event.EventID] || event.WorkflowID != id || event.WorkspaceHash != workspace ||
				event.SchemaVersion != rebuilt.SchemaVersion || event.Seq != rebuilt.Seq || event.PrevHash != prev || event.EventHash != rebuilt.EventHash {
				return nil, nil, fmt.Errorf("%w: damaged task parallel v2 reservation chain", ErrPersistedContent)
			}
			seen[event.EventID], prev = true, event.EventHash
			finished = event.Type == workflow.TaskParallelFinishedV2 || event.Type == workflow.TaskParallelBatchFinishedV1 || event.Type == workflow.TaskParallelBatchSecondFinishedV2
			if event.Type == workflow.TaskParallelWaveClaimedV2 || event.Type == workflow.TaskParallelBatchWaveClaimedV1 || event.Type == workflow.TaskParallelBatchSecondWaveClaimedV2 {
				var wave workflow.TaskParallelWavePayloadV2
				if err := json.Unmarshal(event.Payload, &wave); err != nil || len(wave.Claims) == 0 || len(wave.Claims) > 2 {
					return nil, nil, fmt.Errorf("%w: invalid task parallel v2 reservation", ErrPersistedContent)
				}
				for _, claim := range wave.Claims {
					if claim.RunID == "" || claim.CreationEventID == "" || claimed[claim.RunID] || creationIDs[claim.CreationEventID] {
						return nil, nil, fmt.Errorf("%w: missing or duplicate task parallel v2 reservation", ErrPersistedContent)
					}
					claimed[claim.RunID] = true
					creationIDs[claim.CreationEventID] = true
				}
			}
		}
	}
	// 候选保留身份必须与旧 StepStarted 事实不相撞；旧行原始哈希核验并不等于旧链语义重放。
	if len(claimed) != 0 || len(creationIDs) != 0 {
		if err := verifyLegacyReservationOverlapWithDAGV1(ctx, tx, workspace, claimed, creationIDs, dagBinds); err != nil {
			return nil, nil, err
		}
	}
	return claimed, creationIDs, nil
}

// 同一保留世代识别表供普通追加拒绝和全工作区负向保留扫描共用。
// 不能只看首行或前缀：损坏的外来标识/后续混入事件仍必须失败关闭。
// schema8 仅普通 Goal 历史引用创建锚，不是并行 Run 领取，故不列入保留谓词。
const taskParallelReservedEventPredicateV2 = "(schema_version IN (?, ?, ?, ?, ?, ?, ?) OR event_type IN (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?))"

func taskParallelReservedEventArgsV2() []any {
	return []any{
		workflow.TaskParallelEventSchemaV2, workflow.TaskParallelBatchEventSchemaV1, workflow.TaskParallelBatchSecondEventSchemaV2, workflow.TaskParallelDecisionDeliveryEventSchemaV1, workflow.TaskParallelDecisionDeliveryEventSchemaV2, workflow.TaskParallelDecisionDeliveryEventSchemaV3, workflow.BuilderAgentParallelRootsSchemaV1,
		workflow.BuilderAgentParallelRootsClaimedV1, workflow.BuilderAgentParallelJoinClaimedV1, workflow.BuilderAgentParallelHumanDecidedV1, workflow.TaskParallelCreatedV2, workflow.TaskParallelWaveClaimedV2, workflow.TaskParallelRunBoundV2,
		workflow.TaskParallelAttemptObservedV2, workflow.TaskParallelGateDecidedV2, workflow.TaskParallelFinishedV2,
		workflow.TaskParallelBatchCreatedV1, workflow.TaskParallelBatchWaveClaimedV1, workflow.TaskParallelBatchRunBoundV1,
		workflow.TaskParallelBatchAttemptObservedV1, workflow.TaskParallelBatchGateDecidedV1, workflow.TaskParallelBatchFinishedV1,
		workflow.TaskParallelBatchSecondCreatedV2, workflow.TaskParallelBatchSecondWaveClaimedV2, workflow.TaskParallelBatchSecondRunBoundV2,
		workflow.TaskParallelBatchSecondAttemptObservedV2, workflow.TaskParallelBatchSecondGateDecidedV2, workflow.TaskParallelBatchSecondFinishedV2,
		workflow.TaskParallelDecisionDeliveryCreatedV1, workflow.TaskParallelDecisionDeliveryWaveClaimedV1, workflow.TaskParallelDecisionDeliveryRunBoundV1,
		workflow.TaskParallelDecisionDeliveryDispatchPinnedV1, workflow.TaskParallelDecisionDeliveryRootObservedV1, workflow.TaskParallelDecisionDeliveryQuestionV1,
		workflow.TaskParallelDecisionDeliveryProposalV1, workflow.TaskParallelDecisionDeliverySupersessionV1, workflow.TaskParallelDecisionDeliveryWriterAskObservedV1,
		workflow.TaskParallelDecisionDeliveryCreatedV2, workflow.TaskParallelDecisionDeliveryWaveClaimedV2, workflow.TaskParallelDecisionDeliveryRunBoundV2,
		workflow.TaskParallelDecisionDeliveryDispatchPinnedV2, workflow.TaskParallelDecisionDeliveryRootObservedV2, workflow.TaskParallelDecisionDeliveryQuestionV2,
		workflow.TaskParallelDecisionDeliveryProposalV2, workflow.TaskParallelDecisionDeliverySupersessionV2, workflow.TaskParallelDecisionDeliveryWriterAskObservedV2,
		workflow.TaskParallelDecisionDeliveryWriterApprovalPinnedV2, workflow.TaskParallelDecisionDeliveryWriterObservedV2, workflow.TaskParallelDecisionDeliveryProgramAskObservedV2,
		workflow.TaskParallelDecisionDeliveryProgramApprovalPinnedV2, workflow.TaskParallelDecisionDeliveryProgramObservedV2, workflow.TaskParallelDecisionDeliveryReviewReadObservedV2, workflow.TaskParallelDecisionDeliveryReviewerObservedV2,
		workflow.TaskParallelDecisionDeliveryCreatedV3, workflow.TaskParallelDecisionDeliveryWaveClaimedV3, workflow.TaskParallelDecisionDeliveryRunBoundV3, workflow.TaskParallelDecisionDeliveryDispatchPinnedV3, workflow.TaskParallelDecisionDeliveryRootObservedV3, workflow.TaskParallelDecisionDeliveryQuestionV3, workflow.TaskParallelDecisionDeliveryProposalV3, workflow.TaskParallelDecisionDeliverySupersessionV3, workflow.TaskParallelDecisionDeliveryWriterAskObservedV3, workflow.TaskParallelDecisionDeliveryWriterApprovalPinnedV3, workflow.TaskParallelDecisionDeliveryWriterObservedV3, workflow.TaskParallelDecisionDeliveryProgramAskObservedV3, workflow.TaskParallelDecisionDeliveryProgramApprovalPinnedV3, workflow.TaskParallelDecisionDeliveryProgramObservedV3, workflow.TaskParallelDecisionDeliveryReviewReadObservedV3, workflow.TaskParallelDecisionDeliveryReviewerObservedV3,
	}
}

// verifyLegacyReservationOverlapV2 仅核旧 StepStarted 原行的声明和哈希，与新保留身份的交集。
// 不修改旧 optional Run/creation 字段，也不核验旧↔旧的分配或宣称完整旧链重放。
func verifyLegacyReservationOverlapV2(ctx context.Context, tx *sql.Tx, workspace string, runs map[domain.RunID]bool, creations map[string]bool) error {
	return verifyLegacyReservationOverlapWithDAGV1(ctx, tx, workspace, runs, creations, nil)
}

func verifyLegacyReservationOverlapWithDAGV1(ctx context.Context, tx *sql.Tx, workspace string, runs map[domain.RunID]bool, creations map[string]bool, dagBinds map[string]workflow.Event) error {
	const maxLegacyStarts = 65536
	rows, err := tx.QueryContext(ctx, `SELECT schema_version,event_id,workflow_id,workspace_hash,seq,occurred_at,event_type,
		CASE WHEN length(payload_json) > ? THEN NULL ELSE payload_json END,prev_hash,event_hash FROM workflow_events
		WHERE workspace_hash = ? AND event_type = ? ORDER BY workflow_id,seq LIMIT ?`,
		workflow.MaxDefinitionArtifactBytes, workspace, workflow.EventStepStarted, maxLegacyStarts+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > maxLegacyStarts {
			return fmt.Errorf("%w: legacy reservation overlap scope exceeds bound", ErrPersistedContent)
		}
		event, err := scanWorkflowEvent(rows)
		if err != nil {
			return err
		}
		hash, hashErr := workflow.ComputeEventHash(event)
		var started workflow.StepStartedPayload
		if hashErr != nil || hash != event.EventHash || workflow.ValidateOrdinaryEventSchema(event) != nil || event.Seq == 0 ||
			event.WorkspaceHash != workspace || json.Unmarshal(event.Payload, &started) != nil || started.StepID == "" {
			return fmt.Errorf("%w: damaged legacy StepStarted reservation observation", ErrPersistedContent)
		}
		if exact, ok := dagBinds[event.EventID]; ok {
			if !equalTaskParallelEventV2(exact, event) {
				return fmt.Errorf("%w: changed original Goal DAG step bind", ErrPersistedContent)
			}
			continue
		}
		if started.RunID != "" && runs[domain.RunID(started.RunID)] || started.CreationEventID != "" && creations[started.CreationEventID] {
			return fmt.Errorf("%w: legacy and task parallel reservation collide", ErrPersistedContent)
		}
	}
	return rows.Err()
}

// validateGoalDAGOwnerMarkerV1 independently checks schema12 and optional exact Worker bind/settlement and Program bind in
// the same transaction as all other reservation identities. Unknown or mixed
// rows cannot be interpreted as a negative owner lookup.
func validateGoalDAGOwnerMarkerV1(ctx context.Context, tx *sql.Tx, events []workflow.Event, id workflow.ID, workspace string) (workflow.GoalDAGClaimIntentV1, error) {
	var zero workflow.GoalDAGClaimIntentV1
	if len(events) < 1 || (len(events) > 9 || len(events) == 8) || events[0].SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || events[0].WorkflowID != id || events[0].WorkspaceHash != workspace {
		return zero, fmt.Errorf("%w: damaged Goal DAG reservation chain", ErrPersistedContent)
	}
	if len(events) >= 2 && (events[1].Type != workflow.EventStepStarted || events[1].SchemaVersion != workflow.SchemaVersion || events[1].Seq != 2 || events[1].WorkflowID != id || events[1].WorkspaceHash != workspace) {
		return zero, fmt.Errorf("%w: unknown Goal DAG continuation", ErrPersistedContent)
	}
	if len(events) >= 3 && (events[2].Type != workflow.EventStepFinished || events[2].SchemaVersion != workflow.SchemaVersion || events[2].Seq != 3 || events[2].WorkflowID != id || events[2].WorkspaceHash != workspace) {
		return zero, fmt.Errorf("%w: unknown Goal DAG Worker settlement", ErrPersistedContent)
	}
	if len(events) >= 4 && (events[3].Type != workflow.EventStepStarted || events[3].SchemaVersion != workflow.SchemaVersion || events[3].Seq != 4 || events[3].WorkflowID != id || events[3].WorkspaceHash != workspace) {
		return zero, fmt.Errorf("%w: unknown Goal DAG Program bind", ErrPersistedContent)
	}
	if len(events) >= 5 && (events[4].Type != workflow.EventStepFinished || events[4].SchemaVersion != workflow.SchemaVersion || events[4].Seq != 5 || events[4].WorkflowID != id || events[4].WorkspaceHash != workspace) {
		return zero, fmt.Errorf("%w: unknown Goal DAG Program settlement", ErrPersistedContent)
	}
	if len(events) >= 6 && (events[5].Type != workflow.EventStepStarted || events[5].SchemaVersion != workflow.SchemaVersion || events[5].Seq != 6 || events[5].WorkflowID != id || events[5].WorkspaceHash != workspace) {
		return zero, fmt.Errorf("%w: unknown Goal DAG Reviewer bind", ErrPersistedContent)
	}
	if len(events) >= 7 && (events[6].Type != workflow.EventStepFinished || events[6].SchemaVersion != workflow.SchemaVersion || events[6].Seq != 7 || events[6].WorkflowID != id || events[6].WorkspaceHash != workspace) {
		return zero, fmt.Errorf("%w: unknown Goal DAG Reviewer settlement", ErrPersistedContent)
	}

	if len(events) == 9 && (events[7].Type != workflow.EventGateDecided || events[7].SchemaVersion != workflow.SchemaVersion || events[7].Seq != 8 || events[7].WorkflowID != id || events[7].WorkspaceHash != workspace || events[8].Type != workflow.EventRunFinished || events[8].SchemaVersion != workflow.SchemaVersion || events[8].Seq != 9 || events[8].WorkflowID != id || events[8].WorkspaceHash != workspace) {
		return zero, fmt.Errorf("%w: unknown Goal DAG acceptance chain", ErrPersistedContent)
	}

	snap, e := workflow.Project(events)
	if e != nil || snap == nil || snap.GoalDAGClaimIntent == nil || snap.Definition == nil || snap.LastSeq != uint64(len(events)) {
		return zero, fmt.Errorf("%w: invalid Goal DAG reservation marker", ErrPersistedContent)
	}
	if e = verifyTaskParallelDefinitionRefV2(ctx, tx, workspace, *snap.Definition); e != nil {
		return zero, e
	}
	if snap.GoalDAGClaimIntent.HasNativeSelectedClaimV1() && len(events) > 2 {
		return zero, fmt.Errorf("%w: native selected Goal DAG beyond first binding", ErrPersistedContent)
	}
	return *snap.GoalDAGClaimIntent, nil
}

// RequireColdGoalDAGFirstWorkerReservationV1 proves only the exact original
// first-Worker reservation and unique ownership of both coordinates. It does
// not authorize a Run, skip policy, create a Journal or grant a control token.
func RequireColdGoalDAGFirstWorkerReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, head ColdWorkflowHeadV1, runID domain.RunID, creationID string) error {
	return requireColdGoalDAGFirstWorkerReservationV1(ctx, path, expected, workspace, id, head, head, runID, creationID, false)
}

// RequireColdGoalDAGNativeSelectedFirstWorkerReservationV1 proves both
// original selected birth Workflow anchors and unique held coordinates only.
func RequireColdGoalDAGNativeSelectedFirstWorkerReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, createdHead, boundHead ColdWorkflowHeadV1, runID domain.RunID, creationID string) error {
	if boundHead.Sequence != 2 {
		return workflow.ErrConflict
	}
	return requireColdGoalDAGFirstWorkerReservationV1(ctx, path, expected, workspace, id, createdHead, boundHead, runID, creationID, true)
}

// RequireColdGoalDAGNativeSelectedCreatedReservationV1 additionally proves
// the complete fresh original selected child DB contains only its seq1.
func RequireColdGoalDAGNativeSelectedCreatedReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, createdHead ColdWorkflowHeadV1, runID domain.RunID, creationID string) error {
	return requireColdGoalDAGFirstWorkerReservationV1(ctx, path, expected, workspace, id, createdHead, createdHead, runID, creationID, true)
}

func requireNativeSelectedWorkflowHistoryCountV1(ctx context.Context, tx *sql.Tx, want int) error {
	var count int
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM workflow_events`).Scan(&count); e != nil || count != want {
		return errors.Join(workflow.ErrConflict, e)
	}
	return nil
}

func requireColdGoalDAGFirstWorkerReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, createdHead, head ColdWorkflowHeadV1, runID domain.RunID, creationID string, nativeSelected bool) (err error) {
	if ctx == nil || expected == nil || workspace == "" || !workflow.IsGoalDAGClaimWorkflowIDV1(id) || createdHead.Sequence != 1 || !validColdWorkflowHeadV1(createdHead) || (!nativeSelected && head != createdHead) || (nativeSelected && (head.Sequence != 2 && head != createdHead)) || !validColdWorkflowHeadV1(head) || runID == "" || creationID == "" {
		return workflow.ErrConflict
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) || nativeSelected && (before.wal != nil || before.shm != nil) {
		return errors.Join(workflow.ErrConflict, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		closeErr := db.Close()
		after, observeErr := observeColdWorkflowFilesV1(path)
		if closeErr != nil || observeErr != nil || !before.same(after) || ctx.Err() != nil {
			err = errors.Join(err, workflow.ErrConflict, closeErr, observeErr, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return e
	}
	events, e := loadTaskParallelEventsV2(ctx, tx, id)
	if e != nil {
		return e
	}
	if nativeSelected {
		if e = requireNativeSelectedWorkflowHistoryCountV1(ctx, tx, int(head.Sequence)); e != nil {
			return e
		}
	}
	if len(events) != int(head.Sequence) {
		return workflow.ErrConflict
	}
	marker, e := validateGoalDAGOwnerMarkerV1(ctx, tx, events, id, workspace)
	if e != nil || events[0].EventHash != createdHead.EventHash || events[len(events)-1].EventHash != head.EventHash || (!nativeSelected && marker.SelectedMode == workflow.GoalDAGNativeWindowScopedModeV2) || nativeSelected && !nativeSelectedFirstWorkerCurrentV1(marker, events[len(events)-1].OccurredAt) || marker.WorkerRunID != string(runID) || marker.WorkerCreationEventID != creationID {
		return errors.Join(workflow.ErrConflict, e)
	}
	for _, pair := range []struct {
		run      domain.RunID
		creation string
	}{{run: runID}, {creation: creationID}} {
		ids, e := taskParallelOwnerIDsV2(ctx, tx, workspace, pair.run, pair.creation, true)
		if e != nil || len(ids) != 1 || ids[0] != id {
			return errors.Join(workflow.ErrConflict, e)
		}
	}
	return nil
}

// HasTaskParallelRunReservationColdFirstV1 preserves the no-new-sidecar
// invariant for frozen reservation reads. A genuinely hot legacy WAL with
// existing SHM can use the original read-only transaction, but never for a
// schema12 namespace, unknown schema or corrupted legacy reservation chain.
func HasTaskParallelRunReservationColdFirstV1(ctx context.Context, path, workspace string, runID domain.RunID) (reserved bool, err error) {
	if ctx == nil || workspace == "" || runID == "" {
		return false, workflow.ErrConflict
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return false, e
	}
	initial, e := os.Lstat(abs)
	if errors.Is(e, os.ErrNotExist) {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, x := os.Lstat(abs + suffix); !errors.Is(x, os.ErrNotExist) {
				return false, errors.Join(workflow.ErrConflict, x)
			}
		}
		return false, os.ErrNotExist
	} else if e != nil || !initial.Mode().IsRegular() {
		return false, errors.Join(workflow.ErrConflict, e)
	}
	path, e = filepath.EvalSymlinks(abs)
	if e != nil {
		return false, errors.Join(workflow.ErrConflict, e)
	}
	resolved, e := os.Lstat(path)
	if e != nil || !os.SameFile(initial, resolved) {
		return false, errors.Join(workflow.ErrConflict, e)
	}
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil {
		return hotLegacyReservationOnlyV1(ctx, path, workspace, runID, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return false, e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		closeErr := db.Close()
		after, observeErr := observeColdWorkflowFilesV1(path)
		if closeErr != nil || observeErr != nil || !before.same(after) || ctx.Err() != nil {
			reserved = false
			err = errors.Join(err, workflow.ErrConflict, closeErr, observeErr, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	if e = verifyReservationReadSchemaV1(ctx, tx); e != nil {
		return false, e
	}
	var found int
	e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? AND (schema_version=? OR substr(workflow_id,1,?)=?) LIMIT 1`, workspace, workflow.GoalDAGClaimIntentEventSchemaV1, len(workflow.GoalDAGClaimWorkflowIDPrefixV1), workflow.GoalDAGClaimWorkflowIDPrefixV1).Scan(&found)
	if !errors.Is(e, sql.ErrNoRows) {
		return false, errors.Join(workflow.ErrConflict, e)
	}
	runs, _, e := taskParallelReservationsTxV2(ctx, tx, workspace)
	if e != nil {
		return false, e
	}
	return runs[runID], nil
}

func verifyReservationReadSchemaV1(ctx context.Context, tx *sql.Tx) error {
	var version int
	if e := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil {
		return e
	}
	if version < 1 || version > definitionSchemaVersion {
		return ErrPersistedContent
	}
	if e := migrateWorkflowEvents(ctx, tx, version); e != nil {
		return e
	}
	if version == definitionSchemaVersion {
		return migrateDefinitions(ctx, tx, version)
	}
	return nil
}

func hotLegacyReservationOnlyV1(ctx context.Context, path, workspace string, runID domain.RunID, coldErr error) (bool, error) {
	// Only an already-present, nonempty WAL and its existing regular SHM are
	// eligible for legacy fallback; symlinks, orphan sidecars, empty WAL and
	// rollback journals never permit initializing a new sidecar.
	dbInfo, e := os.Lstat(path)
	if e != nil || !dbInfo.Mode().IsRegular() || dbInfo.Size() == 0 {
		return false, errors.Join(workflow.ErrConflict, coldErr, e)
	}
	dirInfo, e := os.Lstat(filepath.Dir(path))
	if e != nil || !dirInfo.IsDir() {
		return false, errors.Join(workflow.ErrConflict, coldErr, e)
	}
	wal, e := os.Lstat(path + "-wal")
	if e != nil || !wal.Mode().IsRegular() || wal.Size() == 0 {
		return false, errors.Join(workflow.ErrConflict, coldErr, e)
	}
	shm, e := os.Lstat(path + "-shm")
	if e != nil || !shm.Mode().IsRegular() {
		return false, errors.Join(workflow.ErrConflict, coldErr, e)
	}
	if _, e = os.Lstat(path + "-journal"); !errors.Is(e, os.ErrNotExist) {
		return false, errors.Join(workflow.ErrConflict, coldErr, e)
	}
	s, e := OpenReadOnly(path)
	if e != nil {
		return false, e
	}
	defer s.Close()
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	if e = verifyReservationReadSchemaV1(ctx, tx); e != nil {
		return false, e
	}
	var found int
	// No hot schema12 history (even malformed or under a foreign workspace)
	// is recognized as a safe legacy mode.
	e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE schema_version NOT IN (1,2,3,4,5,6,7,8,9,10,11) OR substr(workflow_id,1,?)=? LIMIT 1`, len(workflow.GoalDAGClaimWorkflowIDPrefixV1), workflow.GoalDAGClaimWorkflowIDPrefixV1).Scan(&found)
	if !errors.Is(e, sql.ErrNoRows) {
		return false, errors.Join(workflow.ErrConflict, e)
	}
	runs, creations, e := taskParallelReservationsTxV2(ctx, tx, workspace)
	if e != nil {
		return false, e
	}
	if e = verifyLegacyReservationOverlapV2(ctx, tx, workspace, runs, creations); e != nil {
		return false, e
	}
	if e = verifyHotLegacyOrdinaryHistoryV1(ctx, tx, workspace); e != nil {
		return false, e
	}
	// The existing hot database and both sidecars must remain the same physical
	// objects during the snapshot. A writer may legitimately change their size.
	for _, pin := range []struct {
		path string
		info os.FileInfo
	}{{path, dbInfo}, {filepath.Dir(path), dirInfo}, {path + "-wal", wal}, {path + "-shm", shm}} {
		got, e := os.Lstat(pin.path)
		if e != nil || !os.SameFile(got, pin.info) {
			return false, errors.Join(workflow.ErrConflict, e)
		}
	}
	if e = ctx.Err(); e != nil {
		return false, e
	}
	return runs[runID], nil
}

// A hot fallback must recognize old ordinary history as well as specialized
// reservations. Limit aggregate raw bytes and replay each exact old chain;
// an ambiguous or damaged mixed history never permits a negative lookup.
func verifyHotLegacyOrdinaryHistoryV1(ctx context.Context, tx *sql.Tx, workspace string) error {
	var count, maxBytes, totalBytes int64
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(length(CAST(payload_json AS BLOB))),0),COALESCE(SUM(length(CAST(payload_json AS BLOB))),0) FROM workflow_events WHERE workspace_hash=? AND schema_version IN (1,8,9,11)`, workspace).Scan(&count, &maxBytes, &totalBytes); e != nil {
		return e
	}
	if count > 65536 || maxBytes > coldWorkflowMaxEventBytesV1 || totalBytes > coldWorkflowMaxBodyBytesV1 {
		return ErrPersistedContent
	}
	rows, e := tx.QueryContext(ctx, `SELECT schema_version,event_id,workflow_id,workspace_hash,seq,occurred_at,event_type,payload_json,prev_hash,event_hash FROM workflow_events WHERE workspace_hash=? AND schema_version IN (1,8,9,11) ORDER BY workflow_id,seq`, workspace)
	if e != nil {
		return e
	}
	defer rows.Close()
	var chain []workflow.Event
	verify := func() error {
		if len(chain) == 0 {
			return nil
		}
		snap, e := workflow.Project(chain)
		if e != nil || snap == nil || snap.WorkspaceHash != workspace || snap.GoalDAGClaimIntent != nil {
			return errors.Join(ErrPersistedContent, e)
		}
		return nil
	}
	for rows.Next() {
		event, e := scanWorkflowEvent(rows)
		if e != nil {
			return e
		}
		if len(chain) > 0 && chain[0].WorkflowID != event.WorkflowID {
			if e = verify(); e != nil {
				return e
			}
			chain = nil
		}
		if len(chain) >= coldWorkflowMaxEventsV1 {
			return ErrPersistedContent
		}
		chain = append(chain, event)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	return verify()
}
