// [INPUT]: 已明确首启但尚未验收的一项普通 Goal，独立后项原计划及新有限授权。
// [OUTPUT]: 在原 A 实际验收后仅一次推入现有 V1 首启链；原授权/领取可独立冷查。
// [POS]: 不批准工具、工作流或 Task，不延长原时限，不从未知补派或回退普通入口。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"time"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const goalDeferredReceiptLimit = 4 * GoalHandoffMaxBytes

// GoalDeferredContinuationTargetV1 是原明确候选的双修订，不接受临时替换后的其它任务。
type GoalDeferredContinuationTargetV1 struct {
	TaskID             TaskID `json:"task_id"`
	TaskRevision       uint64 `json:"task_revision"`
	DefinitionRevision uint64 `json:"definition_revision"`
}

func (target GoalDeferredContinuationTargetV1) item() GoalSequenceItem {
	return GoalSequenceItem{TaskID: target.TaskID, TaskRevision: target.TaskRevision, DefinitionRevision: target.DefinitionRevision}
}

// GoalDeferredContinuationReviewV1 只审阅在处理中的原 A 及其后一个独立 B；不是派发授权。
type GoalDeferredContinuationReviewV1 struct {
	Version                       int                              `json:"version"`
	ReviewOnly                    bool                             `json:"review_only"`
	ScopeDigest                   string                           `json:"scope_digest"`
	OriginalA                     GoalHandoff                      `json:"original_a"`
	GoalDigest                    string                           `json:"goal_digest"`
	SourceTaskID                  TaskID                           `json:"source_task_id"`
	SourceTaskRevision            uint64                           `json:"source_task_revision"`
	SourceWorkflowID              workflow.ID                      `json:"source_workflow_id"`
	SourceBindingDigest           string                           `json:"source_binding_digest"`
	SourceWorkerRunID             domain.RunID                     `json:"source_worker_run_id"`
	SourceWorkerCreationEventID   string                           `json:"source_worker_creation_event_id"`
	SourceWorkerCreationEventHash string                           `json:"source_worker_creation_event_hash"`
	SourceCriterionID             string                           `json:"source_criterion_id"`
	SourceMaxModelRequests        uint64                           `json:"source_max_model_requests"`
	Next                          GoalDeferredContinuationTargetV1 `json:"next"`
	NextCriterionID               string                           `json:"next_criterion_id"`
	NextChildCriterionID          string                           `json:"next_child_criterion_id"`
	Admission                     ReviewedTaskExecutionAdmission   `json:"admission"`
	TotalMaxModelRequests         uint64                           `json:"total_max_model_requests"`
	Digest                        string                           `json:"digest"`
}

// GoalDeferredContinuationDecisionV1 固定一次明确决定；绝对期限恰好沿用原 V1 的 15 分钟。
type GoalDeferredContinuationDecisionV1 struct {
	ReviewDigest string    `json:"review_digest"`
	AcceptedAt   time.Time `json:"accepted_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	Reason       string    `json:"reason"`
}

// GoalDeferredContinuationGrantV1 是本地原授权记录，不代表已有运行或完成任何任务。
type GoalDeferredContinuationGrantV1 struct {
	Version      int       `json:"version"`
	ReviewDigest string    `json:"review_digest"`
	GrantDigest  string    `json:"grant_digest"`
	AcceptedAt   time.Time `json:"accepted_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// GoalDeferredContinuationObservationV1 只读查看原授权及领取。
// advance_reserved 不证明已启动或未启动；只可重新冷读原记录。
type GoalDeferredContinuationObservationV1 struct {
	Status        string                    `json:"status"`
	ReviewDigest  string                    `json:"review_digest"`
	GrantDigest   string                    `json:"grant_digest"`
	ExpiresAt     time.Time                 `json:"expires_at"`
	DerivedReview *GoalContinuationReviewV1 `json:"derived_review,omitempty"`
	Current       *TaskView                 `json:"current,omitempty"`
}

type goalDeferredGrantRecord struct {
	Version     int                                `json:"version"`
	Decision    GoalDeferredContinuationDecisionV1 `json:"decision"`
	GrantDigest string                             `json:"grant_digest"`
}

type goalDeferredAdvanceRecord struct {
	Version     int                      `json:"version"`
	GrantDigest string                   `json:"grant_digest"`
	Derived     GoalContinuationReviewV1 `json:"derived"`
}

func goalDeferredReviewDigest(r GoalDeferredContinuationReviewV1) (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-deferred-continuation.review.v1", r)
}
func goalDeferredReviewValid(r GoalDeferredContinuationReviewV1) bool {
	d, err := goalDeferredReviewDigest(r)
	return err == nil && d == r.Digest && r.Version == 1 && r.ReviewOnly && validResidentDigest(r.Digest) &&
		validResidentDigest(r.ScopeDigest) && validResidentDigest(r.GoalDigest) && validResidentDigest(r.SourceBindingDigest) &&
		r.OriginalA.Version == goalHandoffVersion && r.OriginalA.Checkpoint.SequenceVersion == goalSequenceVersion &&
		r.OriginalA.Checkpoint.Total == 1 && r.OriginalA.Checkpoint.AcceptedPrefix == 0 && r.OriginalA.Checkpoint.GoalRevision > 0 &&
		r.OriginalA.Checkpoint.TaskID == r.SourceTaskID && len(r.OriginalA.Sequence.Candidates) == 1 &&
		r.SourceTaskRevision > 0 && r.SourceTaskRevision < taskDeliverySelectionMaxJSInteger && r.SourceWorkerRunID != "" &&
		r.SourceWorkerCreationEventID != "" && validResidentDigest("sha256:"+r.SourceWorkerCreationEventHash) &&
		contract.ValidAcceptanceIdentifier(r.SourceCriterionID) && contract.ValidAcceptanceIdentifier(r.NextCriterionID) && contract.ValidAcceptanceIdentifier(r.NextChildCriterionID) &&
		r.Next.TaskID != "" && r.Next.TaskID != r.SourceTaskID && r.Admission.TaskID == r.Next.TaskID &&
		r.Admission.Anchor.TaskRevision == r.Next.TaskRevision && r.Admission.Anchor.DefinitionRevision == r.Next.DefinitionRevision &&
		validResidentDigest(r.Admission.Anchor.Digest) && validResidentDigest(r.Admission.ConfigFingerprint) &&
		goalDeferredBudgetValid(r.SourceMaxModelRequests, r.Admission.MaxModelRequests, r.TotalMaxModelRequests)
}

func goalDeferredBudgetValid(a, b, total uint64) bool {
	return a > 0 && b > 0 && a <= taskDeliverySelectionMaxJSInteger && b <= taskDeliverySelectionMaxJSInteger &&
		total <= taskDeliverySelectionMaxJSInteger && b <= total && a == total-b
}
func goalDeferredConfigAllowed(c config.Config) bool {
	return c.Preset == config.PresetCoding && c.Policy.Write == "ask" && c.Policy.Exec == "ask" &&
		!c.Tools.DelegateAsync && c.Context.TaskHandoff == nil && len(c.Hooks) == 0
}
func goalDeferredGrantDecision(r GoalDeferredContinuationReviewV1, d GoalDeferredContinuationDecisionV1) (goalDeferredGrantRecord, error) {
	var zero goalDeferredGrantRecord
	if d.ReviewDigest != r.Digest || d.AcceptedAt.IsZero() || d.AcceptedAt.Location() != time.UTC ||
		d.ExpiresAt.Location() != time.UTC || !d.ExpiresAt.Equal(d.AcceptedAt.Add(goalContinuationTTL)) || !taskPlannerTextAllowed(d.Reason) {
		return zero, ErrTaskConflict
	}
	record := goalDeferredGrantRecord{Version: 1, Decision: d}
	digest, err := canonicaljson.Fingerprint("yifold.goal-deferred-continuation.grant.v1", record)
	record.GrantDigest = digest
	return record, err
}

// GoalDeferredContinuationGrantDigestV1 仅由已选原完整审阅及决定计算待核对摘要。
// 不因已过期而拒绝历史摘要计算，不读状态、不创建或续期任何授权。
func GoalDeferredContinuationGrantDigestV1(r GoalDeferredContinuationReviewV1, d GoalDeferredContinuationDecisionV1) (string, error) {
	if !goalDeferredReviewValid(r) {
		return "", ErrTaskConflict
	}
	record, err := goalDeferredGrantDecision(r, d)
	if err != nil {
		return "", err
	}
	return record.GrantDigest, nil
}

func goalDeferredFresh(d GoalDeferredContinuationDecisionV1) bool {
	// 原 V1 最后一公里仍按相同 AcceptedAt 检查；绝不在 Advance 刷新时间。
	return freshGoalContinuationV1(GoalContinuationDecisionV1{AcceptedAt: d.AcceptedAt}) && time.Now().UTC().Before(d.ExpiresAt)
}
func (r goalDeferredGrantRecord) view() GoalDeferredContinuationGrantV1 {
	return GoalDeferredContinuationGrantV1{Version: r.Version, ReviewDigest: r.Decision.ReviewDigest, GrantDigest: r.GrantDigest, AcceptedAt: r.Decision.AcceptedAt, ExpiresAt: r.Decision.ExpiresAt}
}

// 一个目标原修订只保留这一种显式后续授权，改变候选/理由不能开另一个槽。
func goalDeferredNames(r GoalDeferredContinuationReviewV1) (grant, advance string) {
	p := r.OriginalA.Checkpoint
	return goalDeferredNamesForGoalV1(p.GoalTaskID, p.GoalRevision)
}

// Both finite authorization modes share exactly the same original Goal revision slot.
func goalDeferredNamesForGoalV1(goal TaskID, revision uint64) (grant, advance string) {
	body, _ := canonicaljson.Marshal(struct {
		Goal     TaskID
		Revision uint64
	}{goal, revision})
	base := "goal-deferred-continuation-" + residentDigest(body)[7:]
	return base + "-grant.v1", base + "-advance.v1"
}
func goalDeferredCriterion(a, b contract.AcceptanceCriterion) bool {
	return a.Statement == b.Statement && a.Required == b.Required && reflect.DeepEqual(a.Checks, b.Checks)
}
func goalDeferredChildCriterion(child TaskView, parent contract.AcceptanceCriterion) (string, error) {
	c, structured, err := child.Definition.Contract()
	if err != nil || !structured || !parent.Required {
		return "", ErrTaskConflict
	}
	var id string
	for _, criterion := range c.Criteria {
		if goalDeferredCriterion(criterion, parent) {
			if id != "" {
				return "", ErrTaskConflict
			}
			id = criterion.ID
		}
	}
	if !contract.ValidAcceptanceIdentifier(id) {
		return "", ErrTaskConflict
	}
	return id, nil
}

type goalDeferredSourceFacts struct {
	task                                 TaskView
	bindingDigest                        string
	worker                               domain.RunID
	workerCreationID, workerCreationHash string
}

// 复查 A 原创建、原 Workflow/Worker 与当前确切任务。完成时要求同一首次尝试，而非再选一个 Run。
func (service Service) goalDeferredSource(ctx context.Context, scope TaskScope, hash string, scan goalSequenceScan, accepted bool) (goalDeferredSourceFacts, error) {
	var zero goalDeferredSourceFacts
	p := scan.preview
	if p.SequenceVersion != goalSequenceVersion || len(scan.candidates) != 1 || p.Total != 1 {
		return zero, ErrTaskConflict
	}
	c := scan.candidates[0]
	// Preserve original singleton/checkpoint contract; full sequence has its own checked selector.
	if accepted {
		if p.Status != goalNextListAccepted || p.AcceptedPrefix != 1 {
			return zero, ErrTaskConflict
		}
	} else if p.Status != goalNextBlocked || p.AcceptedPrefix != 0 || p.TaskID != c.TaskID {
		return zero, ErrTaskConflict
	}
	return service.goalDeferredSequenceSource(ctx, scope, hash, c, p.SequenceDigest, accepted)
}

// goalDeferredSequenceSource reads exactly the selected ordinary original Task,
// its frozen sequence binding and first Worker creation. Caller separately
// verifies actual sequence position and accepted prefix (no fabricated scan).
func (service Service) goalDeferredSequenceSource(ctx context.Context, scope TaskScope, hash string, c goalNextCandidate, sequence string, accepted bool) (goalDeferredSourceFacts, error) {
	var zero goalDeferredSourceFacts
	a, err := service.GetTask(ctx, scope, c.TaskID)
	if err != nil {
		return zero, err
	}
	b, w := a.WorkflowBinding, a.Workflow
	if a.WorkspaceHash != hash || a.Definition.IssueSource != nil || a.WorkerDecisionThroughReviewAcceptance != nil || len(a.Assignments) != 0 ||
		b == nil || !b.Attached || !goalBindingModeMatches(b, false) || b.GoalSequenceDigest != sequence || b.RecurringSeriesID != "" ||
		b.RecurringSlotIndex != 0 || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil || b.GoalParallelBatch != nil ||
		b.ConfigFingerprint != scope.Config.Fingerprint() || b.ReworkAttempts != 0 || b.MaxModelRequests == 0 || b.WorkflowID != limitedReviewedWorkflowID(*b) ||
		b.AuthorizedRevision != c.Plan.TaskRevision || b.DefinitionRevision != c.Plan.DefinitionRevision || b.ReviewedPlanDigest != c.Plan.Digest ||
		b.AuthorizedRevision > taskDeliverySelectionMaxJSInteger-3 || w == nil || w.WorkflowID != b.WorkflowID || w.TaskID != string(a.ID) || w.WorkspaceHash != hash ||
		w.ConfigFingerprint != b.ConfigFingerprint || w.Authorization != workflow.TaskWorkflowAuthorization || w.PlanMode != "" || w.HostLaunch != nil || w.Paused ||
		w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 || w.OperationLiveness == OperationInFlight || len(w.Steps) != 4 || w.ReviewedManualReferenceSkillSelectedV1 || w.ReviewedManualSkillSelectedV1 {
		return zero, ErrTaskConflict
	}
	if accepted {
		if a.State != task.Completed || a.Revision != b.AuthorizedRevision+3 || a.Completion == nil || !w.Finished || w.FinishState != workflow.RunStateCompleted || w.PendingApproval != nil {
			return zero, ErrTaskConflict
		}
	} else {
		if a.State != task.Active || a.Revision != b.AuthorizedRevision+2 || a.Completion != nil ||
			(w.Finished && w.FinishState != workflow.RunStateCompleted) || (!w.Finished && w.PendingApproval == nil && w.Phase != "waiting_human") {
			return zero, ErrTaskConflict
		}
	}
	ids := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	for i, s := range w.Steps {
		if s.ID != ids[i] || s.Kind != kinds[i] || len(s.Attempts) > 1 {
			return zero, ErrTaskConflict
		}
		if accepted && (s.State != string(workflow.StepSucceeded) || (i < 3 && len(s.Attempts) != 1)) {
			return zero, ErrTaskConflict
		}
	}
	if w.Steps[0].RunID == "" || len(w.Steps[0].Attempts) != 1 {
		return zero, ErrTaskConflict
	}
	snapshot, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, hash, a.Task)
	if err != nil || snapshot == nil || snapshot.LastSeq != w.Sequence || snapshot.WorkflowID != workflow.ID(b.WorkflowID) || snapshot.HostLaunch != nil ||
		snapshot.GoalWorkerMemoryIntent != nil || snapshot.ManualSkillStartIntent != nil || len(snapshot.Attempts[taskWorkerStepID]) != 1 {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	attempt := snapshot.Attempts[taskWorkerStepID][0]
	if attempt.Number != 1 || attempt.RunID != w.Steps[0].RunID {
		return zero, ErrStateCorrupt
	}
	journal, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if err != nil {
		return zero, err
	}
	defer journal.Close()
	_, events, err := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(snapshot.SessionID, workflow.StepKindExecute), attempt)
	if err != nil || len(events) == 0 || events[0].Type != domain.EventRunCreated || events[0].EventID == "" || !validResidentDigest("sha256:"+events[0].EventHash) {
		return zero, errors.Join(ErrStateCorrupt, err)
	}
	digest, err := canonicaljson.Fingerprint("yifold.goal-deferred-continuation.source-binding.v1", *b)
	if err != nil {
		return zero, err
	}
	return goalDeferredSourceFacts{task: a, bindingDigest: digest, worker: attempt.RunID, workerCreationID: events[0].EventID, workerCreationHash: events[0].EventHash}, ctx.Err()
}

func (service Service) goalDeferredParent(ctx context.Context, scope TaskScope, p GoalNextTaskPreview) (TaskView, contract.AcceptanceContract, string, error) {
	var empty contract.AcceptanceContract
	goal, err := service.GetTask(ctx, scope, p.GoalTaskID)
	if err != nil || goal.HasGoalDAGParentAuthorityV1() || goal.Revision != p.GoalRevision || goal.State != task.Active || goal.Definition.IssueSource != nil || goal.WorkflowBinding != nil || goal.Completion != nil || len(goal.Assignments) != 0 {
		return TaskView{}, empty, "", errors.Join(ErrTaskConflict, err)
	}
	c, structured, err := goal.Definition.Contract()
	if err != nil || !structured || len(c.Criteria) < 2 {
		return TaskView{}, empty, "", errors.Join(ErrTaskConflict, err)
	}
	digest, err := canonicaljson.Fingerprint("yifold.goal-continuation.goal.v1", goal.Task)
	return goal, c, digest, err
}

// ReviewDeferredGoalContinuationV1 只在原 A 尚未验收时复核一个明确待审 B，零写入/模型请求。
func (service Service) ReviewDeferredGoalContinuationV1(ctx context.Context, input TaskScope, originalA []byte, next GoalSequenceItem, bMax, totalMax uint64) (GoalDeferredContinuationReviewV1, error) {
	var zero GoalDeferredContinuationReviewV1
	if ctx == nil || ctx.Err() != nil || next.CriterionID != "" || next.TaskID == "" || !goalDeferredConfigAllowed(input.Config) {
		return zero, ErrTaskConflict
	}
	scope, _, scopeDigest, err := goalContinuationScopeV1(input)
	if err != nil {
		return zero, err
	}
	_, hash, err := scope.resolve()
	if err != nil {
		return zero, err
	}
	scan, err := service.scanGoalHandoff(ctx, scope, originalA)
	if err != nil {
		return zero, err
	}
	a, err := service.goalDeferredSource(ctx, scope, hash, scan, false)
	if err != nil {
		return zero, err
	}
	if !goalDeferredBudgetValid(a.task.WorkflowBinding.MaxModelRequests, bMax, totalMax) || next.TaskID == a.task.ID {
		return zero, ErrTaskConflict
	}
	goal, parent, goalDigest, err := service.goalDeferredParent(ctx, scope, scan.preview)
	if err != nil {
		return zero, err
	}
	var sourceCriterion, nextCriterion *contract.AcceptanceCriterion
	for i := range parent.Criteria {
		c := &parent.Criteria[i]
		if c.ID == scan.candidates[0].CriterionID {
			sourceCriterion = c
		} else if c.Required && nextCriterion == nil {
			nextCriterion = c
		}
	}
	if sourceCriterion == nil || nextCriterion == nil {
		return zero, ErrTaskConflict
	}
	aCriterion, err := goalDeferredChildCriterion(a.task, *sourceCriterion)
	if err != nil {
		return zero, err
	}
	matches, err := service.matchGoalPlans(ctx, scope, goal.ID, goal.Revision, []GoalSequenceItem{next})
	if err != nil || len(matches) != 1 || matches[0].CriterionID != nextCriterion.ID {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	manifest, err := service.BuildGoalSequence(ctx, scope, goal.ID, goal.Revision, matches)
	if err != nil || len(manifest.Candidates) != 1 {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	b, err := service.GetTask(ctx, scope, next.TaskID)
	if err != nil {
		return zero, err
	}
	bCriterion, err := goalDeferredChildCriterion(b, *nextCriterion)
	if err != nil {
		return zero, err
	}
	admission, err := service.CheckSingleTaskPlanAdmission(ctx, scope, next.TaskID, manifest.Candidates[0].Plan)
	if err != nil || admission.MaxModelRequests != bMax || admission.ConfigFingerprint != scope.Config.Fingerprint() {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	packed, err := packGoalHandoff(scan)
	if err != nil {
		return zero, err
	}
	r := GoalDeferredContinuationReviewV1{Version: 1, ReviewOnly: true, ScopeDigest: scopeDigest, OriginalA: packed, GoalDigest: goalDigest,
		SourceTaskID: a.task.ID, SourceTaskRevision: a.task.Revision, SourceWorkflowID: workflow.ID(a.task.Workflow.WorkflowID), SourceBindingDigest: a.bindingDigest,
		SourceWorkerRunID: a.worker, SourceWorkerCreationEventID: a.workerCreationID, SourceWorkerCreationEventHash: a.workerCreationHash, SourceCriterionID: aCriterion,
		SourceMaxModelRequests: a.task.WorkflowBinding.MaxModelRequests, Next: GoalDeferredContinuationTargetV1{next.TaskID, next.TaskRevision, next.DefinitionRevision},
		NextCriterionID: nextCriterion.ID, NextChildCriterionID: bCriterion, Admission: admission, TotalMaxModelRequests: totalMax}
	r.Digest, err = goalDeferredReviewDigest(r)
	if err != nil || !goalDeferredReviewValid(r) {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	_, _, freshScope, err := goalContinuationScopeV1(scope)
	if err != nil || freshScope != scopeDigest {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	return r, ctx.Err()
}

func goalDeferredReceipt[T any](base *os.Root, name string) (T, []byte, os.FileInfo, error) {
	var zero T
	info, err := base.Lstat(name)
	if err != nil {
		return zero, nil, nil, err
	}
	raw, err := hostctrl.ReadReceipt(base, name, goalDeferredReceiptLimit)
	if err != nil || len(raw) == 0 {
		return zero, nil, nil, errors.Join(ErrTaskConflict, err)
	}
	var result T
	if err = json.Unmarshal(raw, &result); err != nil {
		return zero, nil, nil, ErrTaskConflict
	}
	canonical, err := canonicaljson.Marshal(result)
	fresh, statErr := base.Lstat(name)
	if err != nil || !bytes.Equal(canonical, raw) || statErr != nil || !os.SameFile(info, fresh) {
		return zero, nil, nil, errors.Join(ErrTaskConflict, err, statErr)
	}
	return result, raw, info, nil
}
func goalDeferredReadGrant(base *os.Root, r GoalDeferredContinuationReviewV1, digest string) (goalDeferredGrantRecord, []byte, os.FileInfo, error) {
	name, _ := goalDeferredNames(r)
	record, raw, info, err := goalDeferredReceipt[goalDeferredGrantRecord](base, name)
	if err != nil {
		return goalDeferredGrantRecord{}, nil, nil, err
	}
	want, err := goalDeferredGrantDecision(r, record.Decision)
	if err != nil || want != record || record.GrantDigest != digest || !validResidentDigest(digest) {
		return goalDeferredGrantRecord{}, nil, nil, ErrTaskConflict
	}
	return record, raw, info, nil
}
func goalDeferredVerifyReceipt(base *os.Root, name string, raw []byte, info os.FileInfo) error {
	actual, err := hostctrl.ReadReceipt(base, name, goalDeferredReceiptLimit)
	fresh, se := base.Lstat(name)
	if err != nil || se != nil || info == nil || !os.SameFile(info, fresh) || !bytes.Equal(raw, actual) {
		return errors.Join(ErrTaskConflict, err, se)
	}
	return nil
}

// GrantDeferredGoalContinuationV1 持锁重新审阅 A 尚未验收且 B 未派发，写一次原授权文件。
func (service Service) GrantDeferredGoalContinuationV1(ctx context.Context, input TaskScope, r GoalDeferredContinuationReviewV1, d GoalDeferredContinuationDecisionV1) (GoalDeferredContinuationGrantV1, error) {
	var zero GoalDeferredContinuationGrantV1
	if ctx == nil || ctx.Err() != nil || !goalDeferredReviewValid(r) {
		return zero, ErrTaskConflict
	}
	record, err := goalDeferredGrantDecision(r, d)
	if err != nil || !goalDeferredFresh(d) {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	scope, control, sd, err := goalContinuationScopeV1(input)
	if err != nil || sd != r.ScopeDigest {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	_, hash, err := scope.resolve()
	if err != nil {
		return zero, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return zero, err
	}
	defer lease.Release()
	if err = rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
		return zero, err
	}
	old, err := canonicaljson.Marshal(r.OriginalA)
	if err != nil {
		return zero, err
	}
	current, err := service.ReviewDeferredGoalContinuationV1(ctx, scope, old, r.Next.item(), r.Admission.MaxModelRequests, r.TotalMaxModelRequests)
	if err != nil || !reflect.DeepEqual(current, r) || !goalDeferredFresh(d) || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, err, ctx.Err())
	}
	// 固定原控制目录，和 V1 一样同步新目录与原独占文件。
	base, err := control.OpenRuntimeHostControlBase(true)
	if err != nil {
		return zero, err
	}
	defer base.Close()
	baseInfo, err := base.Stat(".")
	if err != nil {
		return zero, err
	}
	state, err := os.Open(scope.StateDir)
	if err != nil {
		return zero, err
	}
	info, se := state.Stat()
	if se != nil || !os.SameFile(info, hostctrl.StateIdentity(control)) {
		_ = state.Close()
		return zero, errors.Join(ErrTaskConflict, se)
	}
	if err = errors.Join(state.Sync(), state.Close()); err != nil {
		return zero, err
	}
	gn, an := goalDeferredNames(r)
	for _, name := range []string{gn, an} {
		if _, e := base.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return zero, ErrTaskConflict
		}
	}
	raw, err := canonicaljson.Marshal(record)
	if err != nil || len(raw) > goalDeferredReceiptLimit {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	_, _, fresh, err := goalContinuationScopeV1(scope)
	if err != nil || fresh != sd || !goalDeferredFresh(d) || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, err, ctx.Err())
	}
	if err = writeResidentReceipt(base, gn, raw); err != nil {
		return zero, err
	}
	_, got, grantInfo, err := goalDeferredReadGrant(base, r, record.GrantDigest)
	if err != nil || !bytes.Equal(raw, got) || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, err, ctx.Err())
	}
	currentBase, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return zero, err
	}
	defer currentBase.Close()
	afterBase, err := currentBase.Stat(".")
	if err != nil || !os.SameFile(baseInfo, afterBase) {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	if err = goalDeferredVerifyReceipt(currentBase, gn, raw, grantInfo); err != nil {
		return zero, err
	}
	_, _, fresh, err = goalContinuationScopeV1(scope)
	if err != nil || fresh != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, err, ctx.Err())
	}
	return record.view(), nil
}

// goalDeferredDerive 只允许真正人工验收同一个 A 后再生成现有 V1 审阅；先前 Grant 不因此刷新。
func (service Service) goalDeferredDerive(ctx context.Context, scope TaskScope, hash string, r GoalDeferredContinuationReviewV1) (GoalContinuationReviewV1, error) {
	var zero GoalContinuationReviewV1
	if scope.Config.Fingerprint() != r.Admission.ConfigFingerprint || !goalDeferredConfigAllowed(scope.Config) {
		return zero, ErrConfigDrift
	}
	old, err := canonicaljson.Marshal(r.OriginalA)
	if err != nil {
		return zero, err
	}
	scan, err := service.scanGoalHandoff(ctx, scope, old)
	if err != nil {
		return zero, err
	}
	a, err := service.goalDeferredSource(ctx, scope, hash, scan, true)
	if err != nil {
		return zero, err
	}
	if a.task.ID != r.SourceTaskID || a.task.Revision != r.SourceTaskRevision+1 || a.task.Workflow.WorkflowID != string(r.SourceWorkflowID) || a.bindingDigest != r.SourceBindingDigest ||
		a.worker != r.SourceWorkerRunID || a.workerCreationID != r.SourceWorkerCreationEventID || a.workerCreationHash != r.SourceWorkerCreationEventHash {
		return zero, ErrTaskConflict
	}
	w := a.task.Workflow
	report := w.Verification
	evidence, err := taskWorkflowCompletion(a.task, scope.StateDir)
	if err != nil || !reflect.DeepEqual(evidence, a.task.Completion) || report == nil || report.WorkerRunID != a.worker || report.ProgramRunID == "" || report.ReviewRunID == "" ||
		report.ProgramRunID == a.worker || report.ReviewRunID == a.worker || report.ProgramRunID == report.ReviewRunID || report.ReviewRunID != evidence.RunID {
		return zero, errors.Join(ErrTaskUnverified, err)
	}
	criterion, _, err := service.ReadAcceptedTaskCriterion(ctx, scope, a.task.ID, a.task.Revision, r.SourceCriterionID)
	if err != nil || criterion.ReviewRunID != string(evidence.RunID) {
		return zero, errors.Join(ErrTaskUnverified, err)
	}
	if err = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, report); err != nil {
		return zero, err
	}
	v1, err := service.ReviewGoalContinuationV1(ctx, scope, old, r.Next.item(), r.Admission.MaxModelRequests)
	if err != nil {
		return zero, err
	}
	if v1.ScopeDigest != r.ScopeDigest || v1.GoalDigest != r.GoalDigest || v1.Accepted.Checkpoint.SequenceDigest != r.OriginalA.Checkpoint.SequenceDigest ||
		v1.Accepted.Checkpoint.AcceptedPrefix != 1 || v1.Predecessor.TaskID != a.task.ID || v1.Predecessor.RunID != evidence.RunID || v1.Predecessor.Sequence != evidence.Sequence || v1.Predecessor.EventHash != evidence.EventHash ||
		v1.Next.Checkpoint.TaskID != r.Next.TaskID || v1.Next.Checkpoint.CriterionID != r.NextCriterionID || !reflect.DeepEqual(v1.Admission, r.Admission) {
		return zero, ErrTaskConflict
	}
	return v1, ctx.Err()
}
func goalDeferredDerivedValid(r GoalDeferredContinuationReviewV1, grant string, derived goalDeferredAdvanceRecord) bool {
	v := derived.Derived
	d, err := goalContinuationReviewDigestV1(v)
	return err == nil && v.Digest == d && derived.Version == 1 && derived.GrantDigest == grant && v.Version == goalContinuationVersion && v.ScopeDigest == r.ScopeDigest &&
		v.GoalDigest == r.GoalDigest && v.Accepted.Checkpoint.SequenceDigest == r.OriginalA.Checkpoint.SequenceDigest && v.Accepted.Checkpoint.AcceptedPrefix == 1 &&
		v.Predecessor.TaskID == r.SourceTaskID && v.Next.Checkpoint.TaskID == r.Next.TaskID && v.Next.Checkpoint.CriterionID == r.NextCriterionID && reflect.DeepEqual(v.Admission, r.Admission)
}

// AdvanceDeferredGoalContinuationV1 只有原 A 实际人工验收后才消耗唯一后续槽；
// 任何未知后续结果只冷读，不在本次或下次重新派发。
func (service Service) AdvanceDeferredGoalContinuationV1(ctx context.Context, input TaskScope, r GoalDeferredContinuationReviewV1, grantDigest string, onEvent EventSink) (TaskView, error) {
	if ctx == nil || ctx.Err() != nil || !goalDeferredReviewValid(r) || !validResidentDigest(grantDigest) {
		return TaskView{}, ErrTaskConflict
	}
	scope, control, sd, err := goalContinuationScopeV1(input)
	if err != nil || sd != r.ScopeDigest {
		return TaskView{}, errors.Join(ErrTaskConflict, err)
	}
	_, hash, err := scope.resolve()
	if err != nil {
		return TaskView{}, err
	}
	lease, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		return TaskView{}, err
	}
	var grant goalDeferredGrantRecord
	var derived goalDeferredAdvanceRecord
	var grantRaw, advanceRaw []byte
	var grantInfo, advanceInfo, baseInfo os.FileInfo
	gn, an := goalDeferredNames(r)
	reserve := func() error {
		defer lease.Release()
		if err := rejectResidentMiniMaxControlV1(scope.StateDir); err != nil {
			return err
		}
		base, err := control.OpenRuntimeHostControlBase(false)
		if err != nil {
			return err
		}
		defer base.Close()
		baseInfo, err = base.Stat(".")
		if err != nil {
			return err
		}
		grant, grantRaw, grantInfo, err = goalDeferredReadGrant(base, r, grantDigest)
		if err != nil || !goalDeferredFresh(grant.Decision) {
			return errors.Join(ErrTaskConflict, err)
		}
		if _, err = base.Lstat(an); !errors.Is(err, os.ErrNotExist) {
			return ErrTaskConflict
		}
		v, err := service.goalDeferredDerive(ctx, scope, hash, r)
		if err != nil {
			return err
		}
		derived = goalDeferredAdvanceRecord{Version: 1, GrantDigest: grantDigest, Derived: v}
		if !goalDeferredDerivedValid(r, grantDigest, derived) {
			return ErrTaskConflict
		}
		advanceRaw, err = canonicaljson.Marshal(derived)
		if err != nil || len(advanceRaw) > goalDeferredReceiptLimit {
			return errors.Join(ErrTaskConflict, err)
		}
		if err = goalDeferredVerifyReceipt(base, gn, grantRaw, grantInfo); err != nil {
			return err
		}
		_, _, fresh, err := goalContinuationScopeV1(scope)
		if err != nil || fresh != sd || !goalDeferredFresh(grant.Decision) || ctx.Err() != nil {
			return errors.Join(ErrTaskConflict, err, ctx.Err())
		}
		if err = writeResidentReceipt(base, an, advanceRaw); err != nil {
			return err
		}
		_, got, info, err := goalDeferredReceipt[goalDeferredAdvanceRecord](base, an)
		if err != nil || !bytes.Equal(got, advanceRaw) {
			return errors.Join(ErrTaskConflict, err)
		}
		advanceInfo = info
		return nil
	}()
	if reserve != nil {
		return TaskView{}, reserve
	}
	// 从此即消费；原 A/B 与授权在内部 V1 领取及实际首派发之前再次复核。
	base, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return TaskView{}, err
	}
	freshBase, err := base.Stat(".")
	if err == nil && (!os.SameFile(baseInfo, freshBase)) {
		err = ErrTaskConflict
	}
	if err == nil {
		err = goalDeferredVerifyReceipt(base, gn, grantRaw, grantInfo)
	}
	if err == nil {
		err = goalDeferredVerifyReceipt(base, an, advanceRaw, advanceInfo)
	}
	err = errors.Join(err, base.Close())
	if err != nil || !goalDeferredFresh(grant.Decision) || ctx.Err() != nil {
		return TaskView{}, errors.Join(ErrTaskConflict, err, ctx.Err())
	}
	// 绝不用本次 time.Now() 刷新原授权；已有 V1 最后派发门也使用同一个 AcceptedAt。
	return service.StartReviewedGoalContinuationV1(ctx, scope, derived.Derived, GoalContinuationDecisionV1{
		ReviewDigest: derived.Derived.Digest, AcceptedAt: grant.Decision.AcceptedAt, Reason: grant.Decision.Reason}, onEvent)
}

// ReadDeferredGoalContinuationV1 冷查原授权和实际内层尝试；过期授权仍可核对，不授予新权限。
func (service Service) ReadDeferredGoalContinuationV1(ctx context.Context, input TaskScope, r GoalDeferredContinuationReviewV1, grantDigest string) (GoalDeferredContinuationObservationV1, error) {
	var zero GoalDeferredContinuationObservationV1
	if ctx == nil || ctx.Err() != nil || !goalDeferredReviewValid(r) || !validResidentDigest(grantDigest) {
		return zero, ErrTaskConflict
	}
	scope, control, sd, err := goalContinuationScopeV1(input)
	if err != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Admission.ConfigFingerprint {
		return zero, errors.Join(ErrTaskConflict, err)
	}
	base, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return zero, err
	}
	defer base.Close()
	bi, err := base.Stat(".")
	if err != nil {
		return zero, err
	}
	grant, raw, gi, err := goalDeferredReadGrant(base, r, grantDigest)
	if err != nil {
		return zero, err
	}
	gn, an := goalDeferredNames(r)
	result := GoalDeferredContinuationObservationV1{Status: "grant_recorded", ReviewDigest: r.Digest, GrantDigest: grantDigest, ExpiresAt: grant.Decision.ExpiresAt}
	// 普通 V1 同一审阅可有另一个独立明确决定；其领取不是本次预授权的证据。
	// 只有原授予时间、原理由及派生摘要的同一物理内层回执前后均成立，才可归因。
	var innerName string
	var innerRaw []byte
	var innerInfo os.FileInfo
	derived, derivedRaw, di, err := goalDeferredReceipt[goalDeferredAdvanceRecord](base, an)
	if err == nil {
		if !goalDeferredDerivedValid(r, grantDigest, derived) {
			return zero, ErrTaskConflict
		}
		result.Status = "advance_reserved"
		result.DerivedReview = &derived.Derived
		name := goalContinuationClaimNameV1(derived.Derived)
		expected, e := goalContinuationDecisionBytesV1(derived.Derived, GoalContinuationDecisionV1{
			ReviewDigest: derived.Derived.Digest, AcceptedAt: grant.Decision.AcceptedAt, Reason: grant.Decision.Reason})
		if e == nil {
			_, body, info, readErr := goalDeferredReceipt[goalContinuationReceiptV1](base, name)
			if readErr == nil && bytes.Equal(body, expected) {
				inner, readErr := service.ReadGoalContinuationV1(ctx, scope, derived.Derived)
				if readErr == nil && inner.AttemptRecorded && inner.ReviewDigest == derived.Derived.Digest && inner.Current.ID == r.Next.TaskID {
					innerName, innerRaw, innerInfo = name, body, info
					result.Status = "attempt_recorded"
					result.Current = &inner.Current
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return zero, err
	}
	fresh, err := control.OpenRuntimeHostControlBase(false)
	if err != nil {
		return zero, err
	}
	defer fresh.Close()
	fi, e := fresh.Stat(".")
	if e != nil || !os.SameFile(bi, fi) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if err = goalDeferredVerifyReceipt(fresh, gn, raw, gi); err != nil {
		return zero, err
	}
	if di != nil {
		if err = goalDeferredVerifyReceipt(fresh, an, derivedRaw, di); err != nil {
			return zero, err
		}
	} else if _, err = fresh.Lstat(an); !errors.Is(err, os.ErrNotExist) {
		return zero, ErrTaskConflict
	}
	if innerInfo != nil && goalDeferredVerifyReceipt(fresh, innerName, innerRaw, innerInfo) != nil {
		// 原 advance 已消费；不确定/不同决定只能冷核，不重新派发或暴露别的本次任务结果。
		result.Status, result.Current = "advance_reserved", nil
	}
	_, _, actual, e := goalContinuationScopeV1(scope)
	if e != nil || actual != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	return result, nil
}
