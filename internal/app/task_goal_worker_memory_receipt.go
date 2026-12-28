// [INPUT]: 指定工作区中选定 Run 的原创建事件坐标。
// [OUTPUT]: 仅将原首个 Worker 已记录的历史参考投影为无正文的冷读回执。
// [POS]: 不查询当前记忆资格，不派发、不改变任务或授权；记录制品不证明物理模型请求内容。

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

// GoalWorkerMemoryReceiptQuery 只接受已读取的创建事件原坐标，不接受任意引用、来源或文件路径。
type GoalWorkerMemoryReceiptQuery struct {
	WorkspaceHash     string       `json:"workspace_hash"`
	RunID             domain.RunID `json:"run_id"`
	CreationSeq       uint64       `json:"creation_seq"`
	CreationEventHash string       `json:"creation_event_hash"`
}

// GoalWorkerMemoryReceipt 仅记录历史制品存在及受核对的归属；不证明实际使用、送达或收益。
type GoalWorkerMemoryReceipt struct {
	Status string `json:"status"`
	GoalWorkerMemoryReceiptQuery
	Reference *GoalWorkerMemoryReceiptReference `json:"reference,omitempty"`
}

// GoalWorkerMemoryReceiptReference 仅投影原来源、目标和不可变摘要，不返回指导或模型正文。
type GoalWorkerMemoryReceiptReference struct {
	SourceTaskID           TaskID       `json:"source_task_id"`
	SourceTaskRevision     uint64       `json:"source_task_revision"`
	SourceReviewRunID      domain.RunID `json:"source_review_run_id"`
	SourceCriterionID      string       `json:"source_criterion_id"`
	SourceEvidenceSHA256   string       `json:"source_evidence_sha256"`
	TargetTaskID           TaskID       `json:"target_task_id"`
	TargetWorkflowID       workflow.ID  `json:"target_workflow_id"`
	TargetPreparedRevision uint64       `json:"target_prepared_revision"`
	CandidateID            string       `json:"candidate_id"`
	ExpiresAt              time.Time    `json:"expires_at"`
	ReferenceDigest        string       `json:"reference_digest"`
	MaterialSHA256         string       `json:"material_sha256"`
	MaterialBytes          int64        `json:"material_bytes"`
	PreviousSequenceDigest string       `json:"previous_sequence_digest"`
	CurrentSequenceDigest  string       `json:"current_sequence_digest"`
	AcceptedPrefix         int          `json:"accepted_prefix"`
	StatementSHA256        string       `json:"statement_sha256"`
	WireProof              string       `json:"wire_proof"`
}

const (
	goalWorkerMemoryReceiptKind     = "yifold.goal-worker-memory-reference.v1"
	goalWorkerMemoryReceiptBoundary = "历史参考，必须在当前任务重新验证；不授予权限，不代表本次验收，不证明经验收益。"
)

// ReadGoalWorkerMemoryReceipt 只从原选定 Run 的真实创建事实派生所有后续读取身份。
// 即使历史候选现在已经过期或撤回，也不改变当时的参考回执；普通创建不是送达证明。
func (service Service) ReadGoalWorkerMemoryReceipt(ctx context.Context, input TaskScope, q GoalWorkerMemoryReceiptQuery) (GoalWorkerMemoryReceipt, error) {
	var zero GoalWorkerMemoryReceipt
	if q.CreationSeq != 1 || !validIssueDigest(q.WorkspaceHash) || !validIssueDigest("sha256:"+q.CreationEventHash) ||
		!WorkflowDefinitionID(q.RunID).Valid() || !strings.HasPrefix(string(q.RunID), "run_") {
		return zero, ErrTaskConflict
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return zero, err
	}
	if hash != q.WorkspaceHash {
		return zero, ErrTaskConflict
	}
	journal, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if err != nil {
		return zero, err
	}
	defer journal.Close()
	events, err := journal.Load(ctx, q.RunID)
	if err != nil {
		return zero, err
	}
	if len(events) == 0 || events[0].Seq != q.CreationSeq || events[0].EventHash != q.CreationEventHash || events[0].Type != domain.EventRunCreated {
		return zero, ErrTaskConflict
	}
	run, err := domain.Replay(events)
	if err != nil || run.ID != q.RunID || run.WorkspaceHash != hash {
		return zero, ErrStateCorrupt
	}
	var created struct {
		TaskRef  *contract.Ref `json:"task_ref"`
		PriorRef *contract.Ref `json:"prior_context_ref"`
	}
	if json.Unmarshal(events[0].Payload, &created) != nil {
		return zero, ErrStateCorrupt
	}
	absent := GoalWorkerMemoryReceipt{Status: "not_applicable", GoalWorkerMemoryReceiptQuery: q}
	// 未声明普通工作流归属的 Run、程序或独立审查无需读取其前情制品。
	if created.TaskRef == nil || created.TaskRef.MediaType != workflowRunLinkMediaType {
		return absent, nil
	}
	artifacts := &artifact.Store{Root: manifestArtifactRoot(scope.StateDir, hash)}
	linkRaw, err := readGoalWorkerMemoryReceiptArtifact(artifacts, *created.TaskRef, 16*1024)
	if err != nil {
		return zero, err
	}
	var link workflowRunLink
	if json.Unmarshal(linkRaw, &link) != nil || !WorkflowDefinitionID(link.StepID).Valid() ||
		!WorkflowDefinitionID(link.WorkflowID).Valid() || created.TaskRef.TruncatedPreview != "" {
		return zero, ErrStateCorrupt
	}
	exactLink, err := contract.EncodeRedactedJSON(link)
	if err != nil || !bytes.Equal(linkRaw, exactLink) {
		return zero, ErrStateCorrupt
	}
	wid := workflow.ID(link.WorkflowID)
	if link.StepID != taskWorkerStepID || workflow.IsTaskParallelWorkflowIDV2(wid) ||
		workflow.IsTaskParallelBatchWorkflowIDV1(wid) || isDecisionDeliveryGenericExcludedWorkflowV1(wid) ||
		workflow.IsScheduleDispatchWorkflowID(wid) {
		return absent, nil
	}
	// 先核真实实例的原身份及其声明所指任务，不投影其它 Run 的正文，不依据材料自称选任务。
	workflows, err := openWorkflowStoreReadOnly(scope.StateDir, hash)
	if err != nil {
		return zero, err
	}
	defer workflows.Close()
	w, err := (workflowExecution{store: workflows, workspaceHash: hash, stateDir: scope.StateDir}).reload(ctx, wid)
	if err != nil {
		return zero, err
	}
	if link.GoalWorkerMemoryIntent != nil && (link.ManualSkillStartIntent != nil || link.ManualSkillReferenceStartIntent != nil) || !sameGoalWorkerMemoryIntent(w.GoalWorkerMemoryIntent, link.GoalWorkerMemoryIntent) {
		return zero, ErrStateCorrupt
	}
	if w.TaskID == "" {
		return absent, nil
	}
	tasks, err := tasksqlite.Open(ctx, scope.databasePath(hash), true)
	if err != nil {
		return zero, err
	}
	defer tasks.Close()
	target, assignments, err := tasks.Read(ctx, TaskID(w.TaskID))
	if err != nil {
		return zero, err
	}
	b := target.WorkflowBinding
	if b == nil || target.WorkspaceHash != hash || b.WorkflowID != link.WorkflowID || !b.Attached {
		return zero, ErrStateCorrupt
	}
	if legacyTaskMemorySourceExcluded(b) || b.PlanMode != "" || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 ||
		target.Definition.IssueSource != nil || b.GoalSequenceDigest == "" {
		return absent, nil
	}
	if len(assignments) != 0 || validateTaskWorkflowBinding(target) != nil || validateTaskWorkflowSnapshot(target, w) != nil ||
		!validIssueDigest(b.GoalSequenceDigest) || len(w.Steps) != 4 || w.Steps[0].ID != taskWorkerStepID ||
		w.Kinds[taskWorkerStepID] != workflow.StepKindExecute {
		return zero, ErrStateCorrupt
	}
	attempts := w.Attempts[taskWorkerStepID]
	idxAttempt := slices.IndexFunc(attempts, func(a workflow.Attempt) bool { return a.RunID == q.RunID })
	if idxAttempt < 0 {
		return zero, ErrStateCorrupt
	}
	a := attempts[idxAttempt]
	if !validIssueDigest(a.ConfigFingerprint) || validateWorkflowAttemptRun(hash, w.SessionID, a, run, events) != nil {
		return zero, ErrStateCorrupt
	}
	if idxAttempt != 0 {
		return absent, nil
	}
	if a.Number != 1 || len(a.Dependencies) != 0 || run.PrevRunID != "" || run.ParentRunID != "" || run.ForkSource != nil {
		return zero, ErrStateCorrupt
	}
	// 只有真实原首位普通 Goal Worker 的有界前情才可能是本查询的历史参考。
	if created.PriorRef == nil {
		if w.GoalWorkerMemoryIntent != nil {
			return zero, ErrStateCorrupt
		}
		return absent, nil
	}
	if err := verifyGoalWorkerMemoryRecordedAttempt(scope.StateDir, hash, w, taskWorkerStepID, a, events); err != nil {
		return zero, err
	}
	p := *created.PriorRef
	if p.MediaType != "text/plain" {
		return zero, ErrStateCorrupt
	}
	raw, err := readGoalWorkerMemoryReceiptArtifact(artifacts, p, goalWorkerMemoryMaxBytes)
	if err != nil {
		return zero, err
	}
	material, applicable, err := decodeGoalWorkerMemoryReceiptMaterial(raw)
	if err != nil {
		return zero, err
	}
	if !applicable {
		return absent, nil
	}
	r := material.Reference
	if target.ID != r.TargetTaskID || r.TargetWorkflowID != wid || b.GoalSequenceDigest != r.Lineage.CurrentSequenceDigest ||
		r.TargetPreparedRevision < 2 || b.AuthorizedRevision != r.TargetPreparedRevision-1 || target.Revision <= r.TargetPreparedRevision ||
		r.TargetPlan != (TaskPlanReviewAnchor{TaskRevision: b.AuthorizedRevision, DefinitionRevision: b.DefinitionRevision, Digest: b.ReviewedPlanDigest}) ||
		r.TargetDefinitionSHA256 != b.DefinitionArtifact.SHA256 || r.TargetAcceptanceDigest != target.Definition.AcceptanceDigest ||
		r.TargetConfigFingerprint != b.ConfigFingerprint {
		return zero, ErrStateCorrupt
	}
	definition, err := verificationBoundDefinition(scope.StateDir, hash, w)
	if err != nil {
		return zero, err
	}
	reviewed, err := reviewedTaskPlan(target, b.AuthorizedRevision, definition)
	if err != nil || reviewed.Digest != b.ReviewedPlanDigest || validateTaskWorkflowDefinition(target, &definition) != nil ||
		definition.Verification == nil || definition.Verification.Digest != r.TargetAcceptanceDigest || link.MaxModelRequests != definition.MaxModelRequests {
		return zero, ErrStateCorrupt
	}
	// 只有已经独立接受的精确同标准才是本数据制品的来源。
	if err := validateGoalWorkerMemoryReceiptDigests(scope.StateDir, hash, run, material); err != nil {
		return zero, err
	}
	source, err := service.GetTask(ctx, scope, r.Source.TaskID)
	if err != nil {
		return zero, err
	}
	accepted, ok := projectAcceptedTaskCriterion(source, r.CriterionID)
	if !ok || accepted != r.Source || source.UpdatedAt.After(run.CreatedAt) || source.WorkflowBinding == nil ||
		source.WorkflowBinding.PlanMode != "" || source.WorkflowBinding.RecurringSeriesID != "" || source.Definition.IssueSource != nil {
		return zero, ErrStateCorrupt
	}
	tail, err := goalMemoryLineageTail(&source, r.Lineage.PreviousSequenceDigest)
	if err != nil || tail != r.Lineage.Predecessor {
		return zero, ErrStateCorrupt
	}
	guidance, err := projectGoalMemoryGuidance(&source, []AcceptedTaskCriterion{accepted})
	if err != nil || len(guidance) != 1 || !reflect.DeepEqual(guidance[0], material.Guidance) {
		return zero, ErrStateCorrupt
	}
	criterion := contract.AcceptanceCriterion{ID: material.Guidance.CriterionID, Statement: material.Guidance.Statement, Required: material.Guidance.Required, Checks: material.Guidance.CheckIDs}
	idx := slices.IndexFunc(definition.Verification.Criteria, func(c contract.AcceptanceCriterion) bool { return c.ID == r.CriterionID })
	if idx < 0 || len(goalMemoryCriterionDifferences(criterion, definition.Verification.Criteria[idx])) != 0 {
		return zero, ErrStateCorrupt
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	// 旧完整交接列表未随本制品保存，故只投影当时记录的前缀摘要及已重核尾锚，不声称重建整批。
	return GoalWorkerMemoryReceipt{Status: "recorded", GoalWorkerMemoryReceiptQuery: q, Reference: &GoalWorkerMemoryReceiptReference{
		SourceTaskID: r.Source.TaskID, SourceTaskRevision: r.Source.TaskRevision, SourceReviewRunID: domain.RunID(r.Source.ReviewRunID),
		SourceCriterionID: r.CriterionID, SourceEvidenceSHA256: r.Source.EvidenceSHA256, TargetTaskID: r.TargetTaskID,
		TargetWorkflowID: r.TargetWorkflowID, TargetPreparedRevision: r.TargetPreparedRevision, CandidateID: r.CandidateID, ExpiresAt: r.ExpiresAt.UTC(),
		ReferenceDigest: r.Digest, MaterialSHA256: p.SHA256, MaterialBytes: p.Bytes, PreviousSequenceDigest: r.Lineage.PreviousSequenceDigest,
		CurrentSequenceDigest: r.Lineage.CurrentSequenceDigest, AcceptedPrefix: r.Lineage.AcceptedPrefix, StatementSHA256: r.StatementSHA256,
		WireProof: "not_bound_to_material",
	}}, nil
}

// readGoalWorkerMemoryReceiptArtifact 先限额再校验内容寻址实体及精确原字节。
func readGoalWorkerMemoryReceiptArtifact(store *artifact.Store, ref contract.Ref, limit int64) ([]byte, error) {
	if !validIssueDigest(ref.SHA256) || ref.Bytes <= 0 || ref.Bytes > limit {
		return nil, ErrStateCorrupt
	}
	raw, err := store.OpenBounded(ref, limit)
	if err != nil || int64(len(raw)) != ref.Bytes || !utf8.Valid(raw) {
		return nil, ErrStateCorrupt
	}
	return raw, nil
}

// decodeGoalWorkerMemoryReceiptMaterial 不展示普通前情；已声明本参考格式的内容不允许退回普通前情。
func decodeGoalWorkerMemoryReceiptMaterial(raw []byte) (goalWorkerMemoryMaterial, bool, error) {
	var zero goalWorkerMemoryMaterial
	var marker struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &marker) != nil {
		if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) && bytes.Contains(raw, []byte("yifold.goal-worker-memory-reference")) {
			return zero, false, ErrStateCorrupt
		}
		return zero, false, nil
	}
	if !strings.HasPrefix(marker.Kind, "yifold.goal-worker-memory-reference") {
		if bytes.Contains(raw, []byte("yifold.goal-worker-memory-reference")) {
			return zero, false, ErrStateCorrupt
		}
		return zero, false, nil
	}
	var m goalWorkerMemoryMaterial
	if marker.Kind != goalWorkerMemoryReceiptKind || json.Unmarshal(raw, &m) != nil ||
		m.Boundary != goalWorkerMemoryReceiptBoundary || !bytes.Equal(contract.Redact(raw), raw) {
		return zero, false, ErrStateCorrupt
	}
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(canonical, raw) {
		return zero, false, ErrStateCorrupt
	}
	return m, true, nil
}

// validateGoalWorkerMemoryReceiptDigests 重算当时两层审阅摘要，不打开当前候选库或刷新原有效期。
func validateGoalWorkerMemoryReceiptDigests(stateDir, hash string, run domain.RunProjection, m goalWorkerMemoryMaterial) error {
	r := m.Reference
	if r.Source.WorkspaceHash != hash || r.Source.TaskID == r.TargetTaskID || r.Source.ReviewRunID == string(run.ID) ||
		r.Source.TaskRevision == 0 || r.Source.ReviewSequence == 0 || !validIssueDigest("sha256:"+r.Source.ReviewEventHash) ||
		!validIssueDigest(r.Source.AcceptanceDigest) || !validIssueDigest(r.Source.EvidenceSHA256) ||
		!validIssueDigest(r.TargetDefinitionSHA256) || !validIssueDigest(r.TargetAcceptanceDigest) || !validIssueDigest(r.TargetConfigFingerprint) ||
		!validIssueDigest(r.TargetPlan.Digest) || !validIssueDigest(r.Digest) || !validIssueDigest(r.SourceReferenceDigest) ||
		!validIssueDigest(r.Lineage.PreviousSequenceDigest) || !validIssueDigest(r.Lineage.CurrentSequenceDigest) ||
		r.Lineage.PreviousSequenceDigest == r.Lineage.CurrentSequenceDigest || r.Lineage.AcceptedPrefix < 1 || r.Lineage.AcceptedPrefix >= goalSequenceMaxCandidates ||
		!contract.ValidAcceptanceIdentifier(r.CriterionID) || r.Source.CriterionID != r.CriterionID || m.Guidance.CriterionID != r.CriterionID ||
		r.CandidateID != memory.CandidateID(hash, r.Source.ReviewRunID) || !r.ExpiresAt.After(run.CreatedAt) ||
		r.StatementSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(m.Guidance.Statement))) {
		return ErrStateCorrupt
	}
	historical := TaskMemoryReference{Source: r.Source, CandidateID: r.CandidateID, ExpiresAt: r.ExpiresAt}
	sourceDigest, err := canonicaljson.Fingerprint("yifold.memory.task-reference.v1", struct {
		StateDir  string              `json:"state_dir"`
		Reference TaskMemoryReference `json:"reference"`
	}{stateDir, historical})
	if err != nil || sourceDigest != r.SourceReferenceDigest {
		return ErrStateCorrupt
	}
	expected := r.Digest
	r.Digest = ""
	digest, err := canonicaljson.Fingerprint("yifold.task.goal-worker-memory-reference.v1", struct {
		StateDir  string                    `json:"state_dir"`
		Reference GoalWorkerMemoryReference `json:"reference"`
		Guidance  GoalMemoryGuidance        `json:"guidance"`
	}{stateDir, r, m.Guidance})
	if err != nil || digest != expected {
		return ErrStateCorrupt
	}
	return nil
}
