// [INPUT]: 依赖工作流事实索引、实例重放、可选模型请求限额与当前工作区。
// [OUTPUT]: 拒绝使用普通界面入口改变版本化工作流尝试。
// [POS]: UI 通过工作流入口控制绑定 Run。CLI 原运行入口与旧工作流兼容。

// 本文件区分独立 Run 和已绑定工作流的尝试。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

const workflowRunLinkMediaType = "application/vnd.yifold.workflow-run+json"

// workflowRunLink 锚定 Agent Run 的工作流身份。脚本类 Run 自带冻结计划引用。
type workflowRunLink struct {
	WorkflowID                      string                             `json:"workflow_id"`
	StepID                          string                             `json:"step_id"`
	MaxModelRequests                uint64                             `json:"max_model_requests,omitempty"`
	GoalWorkerMemoryIntent          *workflow.GoalWorkerMemoryIntentV1 `json:"goal_worker_memory_intent_v1,omitempty"`
	ManualSkillStartIntent          *workflow.ManualSkillStartIntentV1 `json:"manual_skill_start_intent_v1,omitempty"`
	ManualSkillReferenceStartIntent *workflow.ManualSkillStartIntentV1 `json:"manual_skill_reference_start_intent_v1,omitempty"`
}

func (link workflowRunLink) manualSelection() (*workflow.ManualSkillStartIntentV1, bool) {
	if link.ManualSkillStartIntent != nil && link.ManualSkillStartIntent.HasReference() || link.ManualSkillReferenceStartIntent != nil && (!link.ManualSkillReferenceStartIntent.HasReference() || link.ManualSkillStartIntent != nil) {
		return nil, false
	}
	if link.ManualSkillReferenceStartIntent != nil {
		return link.ManualSkillReferenceStartIntent, true
	}
	return link.ManualSkillStartIntent, true
}

// storeWorkflowRunLink 写入只读归属制品，保证 Journal 自身可识别新尝试。
func storeWorkflowRunLink(boot *Boot, link workflowRunLink) (contract.Ref, error) {
	if link.WorkflowID == "" || link.StepID == "" {
		return contract.Ref{}, errors.New("workflow run link requires instance and step identifiers")
	}
	ref, err := boot.Artifacts.Put(contract.MustEncodeRedactedJSON(link), "application/json")
	if err != nil {
		return contract.Ref{}, err
	}
	ref.MediaType, ref.TruncatedPreview = workflowRunLinkMediaType, ""
	return ref, nil
}

// ErrWorkflowRunControlled 表示应从对应工作流实例进行人工控制。
var ErrWorkflowRunControlled = errors.New("workflow run requires control through its workflow instance")

// RequireStandaloneRun 查找版本化实例的历史绑定，仅供表面入口分派控制。
func (Service) RequireStandaloneRun(ctx context.Context, scope WorkflowScope, runID domain.RunID) error {
	if e := checkColdNativeSelectedRunOptionsV1(ctx, scope.Workspace, scope.StateDir, scope.Config, true, runID); e != nil {
		return e
	}
	if scope.Config.Preset == config.PresetMinimal {
		return requireNotTaskParallelRunV2(ctx, scope.Workspace, scope.StateDir, scope.Config, runID)
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return err
	}
	if err := rejectTaskParallelReservationV2(ctx, scope.StateDir, hash, runID); err != nil {
		return err
	}
	owned, err := journalMarksWorkflowRun(ctx, scope.StateDir, hash, runID)
	if err != nil {
		return err
	}
	if owned {
		return ErrWorkflowRunControlled
	}
	return checkHistoricalWorkflowBinding(ctx, scope.StateDir, hash, runID)
}

// checkHistoricalWorkflowBinding 核对尚未带 Run 归属制品的旧版实例尝试。
func checkHistoricalWorkflowBinding(ctx context.Context, stateDir, hash string, runID domain.RunID) error {
	store, err := openWorkflowStoreReadOnly(stateDir, hash)
	if errors.Is(err, ErrWorkflowNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer store.Close()
	ids, err := store.InstancesWithRun(ctx, hash, runID)
	if err != nil {
		return err
	}
	execution := workflowExecution{store: store, workspaceHash: hash, stateDir: stateDir}
	for _, id := range ids {
		snapshot, err := execution.reload(ctx, id)
		if err != nil {
			return err
		}
		if snapshot.Definition == nil {
			continue
		}
		for _, attempts := range snapshot.Attempts {
			for _, attempt := range attempts {
				if attempt.RunID == runID {
					return fmt.Errorf("%w: %s", ErrWorkflowRunControlled, id)
				}
			}
		}
		return fmt.Errorf("%w: workflow run index mismatch", ErrStateCorrupt)
	}
	return nil
}

// journalMarksWorkflowRun 从不可变创建回执识别归属，缺失工作流库不会降级成普通批准。
func journalMarksWorkflowRun(ctx context.Context, stateDir, workspaceHash string, runID domain.RunID) (bool, error) {
	journal, err := openReadOnlyJournalContext(ctx, stateDir, workspaceHash)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer journal.Close()
	return journalMarksWorkflowRunFrom(ctx, journal, workspaceHash, runID)
}

// journalMarksWorkflowRunFrom 复用已打开的 Run Journal。最小配置不打开能力库。
func journalMarksWorkflowRunFrom(ctx context.Context, journal ports.Journal, workspaceHash string, runID domain.RunID) (bool, error) {
	events, err := journal.Load(ctx, runID)
	if err != nil || len(events) == 0 {
		return false, err
	}
	if events[0].Type != domain.EventRunCreated || events[0].WorkspaceHash != workspaceHash || events[0].RunID != runID {
		return false, fmt.Errorf("%w: invalid run creation while checking workflow ownership", ErrStateCorrupt)
	}
	if nativeSelectedRunEventsV1(events) || hasBoundedWorkflowApprovalEventV1(events) {
		return true, nil
	}
	return runCreationMarksWorkflow(events[0])
}

// runCreationMarksWorkflow 从已核验的创建事件识别工作流所有权。
func runCreationMarksWorkflow(event domain.Event) (bool, error) {
	if nativeSelectedRunEventsV1([]domain.Event{event}) {
		return true, nil
	}
	var created struct {
		TaskRef *contract.Ref `json:"task_ref"`
	}
	if err := json.Unmarshal(event.Payload, &created); err != nil {
		return false, fmt.Errorf("%w: invalid run creation: %w", ErrStateCorrupt, err)
	}
	return created.TaskRef != nil && (created.TaskRef.MediaType == workflowRunLinkMediaType || created.TaskRef.MediaType == workflowScriptPlanMediaType || builderParallelMediaV1(created.TaskRef.MediaType) || created.TaskRef.MediaType == taskParallelProgramPlanMediaTypeV2 || created.TaskRef.MediaType == taskParallelBatchRunMediaTypeV1 || created.TaskRef.MediaType == taskParallelBatchProgramMediaTypeV1 || isTaskParallelBatchSecondRunMediaV2(created.TaskRef.MediaType) || isDecisionDeliveryGenericExcludedMedia(created.TaskRef.MediaType)), nil
}

// requireStandaloneContinuation 在 Run 锁内校验普通续链的前驱归属。
func requireStandaloneContinuation(ctx context.Context, boot *Boot, options RunOptions) error {
	owned, err := journalMarksWorkflowRunFrom(ctx, boot.Journal, boot.WorkspaceHash, options.PrevRunID)
	if err != nil {
		return err
	}
	if owned {
		return ErrWorkflowRunControlled
	}
	if options.Config.Preset == config.PresetMinimal {
		return nil
	}
	stateDir := options.StateDir
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	return checkHistoricalWorkflowBinding(ctx, stateDir, boot.WorkspaceHash, options.PrevRunID)
}

// requireNotTaskParallelRunV2 在任何普通控制装配前只读识别 V2 反向归属；不恢复或改变已有运行。
func requireNotTaskParallelRunV2(ctx context.Context, workspace, stateDir string, cfg config.Config, id domain.RunID) error {
	if err := rejectResidentMiniMaxControlV1(stateDir); err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	_, hash, err := workspaceFor(workspace, cfg)
	if err != nil {
		return err
	}
	if e := checkColdNativeSelectedRunV1(ctx, stateDir, hash, id, true); e != nil {
		return e
	}
	if err := rejectTaskParallelReservationV2(ctx, stateDir, hash, id); err != nil {
		return err
	}
	j, err := openReadOnlyJournalContext(ctx, stateDir, hash)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer j.Close()
	events, err := j.Load(ctx, id)
	if err != nil {
		return err
	}
	return rejectTaskParallelControlEventsV2(stateDir, hash, events)
}

// rejectTaskParallelControlEventsV2 在锁内再次确认媒体标记及 V2 模式；旧合法媒体正文不改变。
func rejectTaskParallelControlEventsV2(stateDir, hash string, events []domain.Event) error {
	if err := rejectResidentMiniMaxControlV1(stateDir); err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}
	if nativeSelectedRunEventsV1(events) {
		return ErrWorkflowRunControlled
	}
	var created struct {
		TaskRef *contract.Ref `json:"task_ref"`
	}
	first := events[0]
	if first.Type != domain.EventRunCreated || first.WorkspaceHash != hash || json.Unmarshal(first.Payload, &created) != nil {
		return ErrStateCorrupt
	}
	if hasBoundedWorkflowApprovalEventV1(events) || created.TaskRef != nil && (builderParallelMediaV1(created.TaskRef.MediaType) || created.TaskRef.MediaType == taskParallelProgramPlanMediaTypeV2 || created.TaskRef.MediaType == taskParallelBatchRunMediaTypeV1 || created.TaskRef.MediaType == taskParallelBatchProgramMediaTypeV1 || isTaskParallelBatchSecondRunMediaV2(created.TaskRef.MediaType) || isDecisionDeliveryGenericExcludedMedia(created.TaskRef.MediaType)) {
		return ErrWorkflowRunControlled
	}
	if created.TaskRef == nil || created.TaskRef.MediaType != workflowRunLinkMediaType {
		return nil
	}
	ref := *created.TaskRef
	raw, err := (&artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}).OpenBounded(ref, 16*1024)
	if err != nil || int64(len(raw)) != ref.Bytes {
		return errors.Join(ErrStateCorrupt, err)
	}
	var marker struct {
		PlanMode   string      `json:"plan_mode"`
		WorkflowID workflow.ID `json:"workflow_id"`
	}
	if json.Unmarshal(raw, &marker) != nil {
		return ErrStateCorrupt
	}
	if marker.PlanMode == workflow.TaskParallelPlanMode || marker.PlanMode == workflow.TaskParallelBatchModeV1 || marker.PlanMode == workflow.TaskParallelBatchSecondModeV2 || marker.PlanMode == workflow.TaskParallelDecisionDeliveryModeV1 || marker.PlanMode == workflow.TaskParallelDecisionDeliveryModeV2 || marker.PlanMode == workflow.TaskParallelDecisionDeliveryModeV3 || workflow.IsTaskParallelWorkflowIDV2(marker.WorkflowID) || workflow.IsGoalDAGClaimWorkflowIDV1(marker.WorkflowID) {
		return ErrWorkflowRunControlled
	}
	return nil
}

// rejectTaskParallelReservationV2 拒绝普通入口占用已持久领取但可能尚无 Journal 的 V2 Run 身份。
func rejectTaskParallelReservationV2(ctx context.Context, stateDir, workspaceHash string, id domain.RunID) error {
	if id == "" {
		return nil
	}
	reserved, err := workflowsqlite.HasTaskParallelRunReservationColdFirstV1(ctx, workflowDBPath(stateDir, workspaceHash), workspaceHash, id)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if reserved {
		return ErrWorkflowRunControlled
	}
	return nil
}

// isDecisionDeliveryGenericExcludedWorkflowV1 只识别专属保留实例前缀；即使身份不完整，也不能回退旧通用入口。
func isDecisionDeliveryGenericExcludedWorkflowV1(id workflow.ID) bool {
	return strings.HasPrefix(string(id), workflow.TaskParallelDecisionDeliveryWorkflowIDPrefixV1) || workflow.IsTaskParallelDecisionDeliveryWorkflowIDV2(id) || workflow.IsTaskParallelDecisionDeliveryWorkflowIDV3(id)
}

// isDecisionDeliveryGenericExcludedMedia 只识别专属创建标记，既不解引用也不授予权限。
const goalDAGProgramPlanMediaTypeV1 = "application/vnd.yifold.goal-dag-program-plan-v1+json"

func isDecisionDeliveryGenericExcludedMedia(media string) bool {
	return media == goalDAGProgramPlanMediaTypeV1 || media == taskParallelDecisionDeliveryRunMediaTypeV1 || media == taskParallelDecisionThroughReviewRunMediaTypeV2 || media == taskParallelDecisionThroughReviewProgramMediaTypeV2 ||
		media == taskParallelDecisionThroughReviewBoundedRunMediaTypeV3 || media == taskParallelDecisionThroughReviewBoundedProgramMediaTypeV3
}

// hasBoundedWorkflowApprovalEventV1 即使创建媒体缺损或错误，已存在的新授权事件也不是普通运行依据。
// 仅作拒绝标记，不解码授权正文，不赋予控制、来源或记忆资格。
func hasBoundedWorkflowApprovalEventV1(events []domain.Event) bool {
	for _, event := range events {
		if event.Type == domain.EventApprovalGrantedBoundedV1 {
			return true
		}
	}
	return false
}

// rejectTaskParallelDecisionDeliveryMediaV1 是专属来源的负向检查。不解引用提示制品，不推断执行权。
func rejectTaskParallelDecisionDeliveryMediaV1(events []domain.Event) error {
	if len(events) == 0 {
		return nil // 各来源调用方仍须独立拒绝缺失 Journal。
	}
	if nativeSelectedRunEventsV1(events) {
		return ErrWorkflowRunControlled
	}
	var created struct {
		TaskRef *contract.Ref `json:"task_ref"`
	}
	if events[0].Type != domain.EventRunCreated || json.Unmarshal(events[0].Payload, &created) != nil {
		return ErrStateCorrupt
	}
	if hasBoundedWorkflowApprovalEventV1(events) || created.TaskRef != nil && isDecisionDeliveryGenericExcludedMedia(created.TaskRef.MediaType) {
		return ErrWorkflowRunControlled
	}
	return nil
}

// rejectTaskParallelDecisionDeliveryReservationV1 保留旧模式来源语义，只禁止专属领取（包括尚未有 Journal 或错误旧媒体的领取）。
func rejectTaskParallelDecisionDeliveryReservationV1(ctx context.Context, stateDir, workspaceHash string, id domain.RunID) error {
	if id == "" {
		return nil
	}
	store, err := openWorkflowStoreReadOnly(stateDir, workspaceHash)
	if errors.Is(err, ErrWorkflowNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer store.Close()
	reserved, err := store.HasTaskParallelDecisionDeliveryRunReservationV1(ctx, workspaceHash, id)
	if err != nil {
		return err
	}
	if reserved {
		return ErrWorkflowRunControlled
	}
	reserved, err = store.HasTaskParallelDecisionDeliveryRunReservationV2(ctx, workspaceHash, id)
	if err != nil {
		return err
	}
	if reserved {
		return ErrWorkflowRunControlled
	}
	reserved, err = store.HasTaskParallelDecisionDeliveryRunReservationV3(ctx, workspaceHash, id)
	if err != nil {
		return err
	}
	if reserved {
		return ErrWorkflowRunControlled
	}
	return nil
}

// rejectTaskParallelDecisionDeliverySourceV1 同时检查 Journal 媒体与专属领取，避免将历史来源误认成普通会话或记忆。
func rejectTaskParallelDecisionDeliverySourceV1(ctx context.Context, stateDir, workspaceHash string, id domain.RunID, events []domain.Event) error {
	if err := rejectTaskParallelDecisionDeliveryMediaV1(events); err != nil {
		return err
	}
	return rejectTaskParallelDecisionDeliveryReservationV1(ctx, stateDir, workspaceHash, id)
}

func requireNotTaskParallelOwnedLegacyRunV1(ctx context.Context, stateDir, hash string, id domain.RunID, events []domain.Event) error {
	if id == "" || len(events) < 2 || events[0].RunID != id || nativeSelectedRunEventsV1(events) {
		return ErrWorkflowRunControlled
	}
	if e := rejectTaskParallelReservationV2(ctx, stateDir, hash, id); e != nil {
		return e
	}
	return rejectTaskParallelControlEventsV2(stateDir, hash, events)
}

type legacyResidentActionV1 struct {
	verificationSubject                string
	approvalWaitAt                     time.Time
	kind                               string
	runID, nextID                      domain.RunID
	stepID                             string
	operationID                        domain.OperationID
	approval                           ports.Approval
	verdict, note, evidence, startHash string
	script                             *workflowScriptPlan
}

func legacyResidentResumeActionV1(o ResumeOptions) legacyResidentActionV1 {
	return legacyResidentActionV1{kind: "resume", runID: o.RunID, operationID: o.ExpectedApprovalOperationID, approval: o.Approval, verificationSubject: o.verificationSubject, approvalWaitAt: o.approvalWaitAt.UTC()}
}
func legacyResidentReconcileActionV1(o ReconcileOptions) legacyResidentActionV1 {
	return legacyResidentActionV1{kind: "reconcile", runID: o.RunID, operationID: o.OperationID, verdict: o.Verdict, note: o.Note, evidence: o.Evidence, startHash: o.ExpectedStartedEventHash}
}
func legacyResidentProgramActionV1(o RunOptions) legacyResidentActionV1 {
	var plan *workflowScriptPlan
	if o.workflowScript != nil {
		copyPlan := *o.workflowScript
		copyPlan.Argv = slices.Clone(copyPlan.Argv)
		if copyPlan.Acceptance != nil {
			a := copyPlan.Acceptance.Clone()
			copyPlan.Acceptance = &a
		}
		plan = &copyPlan
	}
	return legacyResidentActionV1{kind: "program", runID: o.PrevRunID, nextID: o.PreassignedRunID, stepID: taskProgramStepID, script: plan}
}
func legacyResidentAbortActionV1(o AbortOptions) legacyResidentActionV1 {
	return legacyResidentActionV1{kind: "abort", runID: o.RunID, note: o.Reason}
}

type legacyResidentRecoveryGuardV1 func(context.Context, []domain.Event, domain.RunProjection) error

type legacyResidentPinnedJournalV1 interface {
	RequireCurrentV1() error
	RequireExactOriginalRunV1(context.Context, string, []domain.Event) error
	JournalV1() *journalsqlite.Journal
	Close() error
}
type legacyResidentOpenV1 func(context.Context, string, []domain.Event, func() error) (legacyResidentPinnedJournalV1, error)
type legacyResidentOriginalObservationV1 struct {
	runID      domain.RunID
	head       string
	open       legacyResidentOpenV1
	requirePin func() error
}

// Observe physical facts before the actual original RO read. Never mint a
// replacement hot pin after the original bytes have been observed.
func (e workflowExecution) loadLegacyResidentStepRunV1(ctx context.Context, s *workflow.Snapshot, session string, a workflow.Attempt) (domain.RunProjection, []domain.Event, *legacyResidentOriginalObservationV1, error) {
	if s == nil || s.HostLaunch == nil {
		run, events, err := e.loadVersionedStepRun(ctx, session, a)
		return run, events, nil, err
	}
	fail := func(err error) (domain.RunProjection, []domain.Event, *legacyResidentOriginalObservationV1, error) {
		return domain.RunProjection{}, nil, nil, err
	}
	obs := &legacyResidentOriginalObservationV1{runID: a.RunID}
	if err := checkColdNativeSelectedRunV1(ctx, e.stateDir, e.workspaceHash, a.RunID, true); err != nil {
		if errors.Is(err, ErrWorkflowRunControlled) {
			return fail(err)
		}
		root, err := canonicalLegacyStateRootV1(e.stateDir)
		if err != nil {
			return fail(err)
		}
		obs.open, obs.requirePin, err = legacyResidentHotObserveV1(filepath.Join(filepath.Dir(workspaceLockPath(root, e.workspaceHash)), "runs.db"))
		if err != nil {
			return fail(errors.Join(ErrWorkflowRunControlled, err))
		}
	}
	run, events, err := e.loadVersionedStepRun(ctx, session, a)
	if err != nil || len(events) == 0 || obs.open != nil && len(events) < 2 {
		return fail(errors.Join(ErrWorkflowRunControlled, err))
	}
	if obs.open != nil {
		if obs.requirePin == nil {
			return fail(ErrWorkflowRunControlled)
		}
		if err = obs.requirePin(); err != nil {
			return fail(errors.Join(ErrWorkflowRunControlled, err))
		}
	} else if err = checkColdNativeSelectedRunV1(ctx, e.stateDir, e.workspaceHash, a.RunID, true); err != nil {
		return fail(err)
	}
	obs.head = events[len(events)-1].EventHash
	return run, events, obs, nil
}

type legacyResidentWorkflowRunOwnerV1 struct {
	residentGuard                               legacyResidentRecoveryGuardV1
	self                                        *legacyResidentWorkflowRunOwnerV1
	ctx                                         context.Context
	execution                                   workflowExecution
	workflowID                                  workflow.ID
	workflowHead                                string
	workflowSeq                                 uint64
	task                                        Task
	attempt                                     workflow.Attempt
	session, configFingerprint                  string
	action                                      legacyResidentActionV1
	events                                      []domain.Event
	lockPath, workspaceLockPath, canonicalState string
	lockPin, workspaceLockPin                   os.FileInfo
	open                                        legacyResidentOpenV1
	requirePin                                  func() error
	used, bootUsed, ready                       atomic.Bool
}

// This is not a generic hot-reader fallback. The only callers are the original
// versioned resident Workflow executor, inside its actual instance lease,
// after exact Task/attempt checks; a cold-nil Service remains unchanged.
func (e workflowExecution) legacyResidentControlServiceV1(ctx context.Context, s *workflow.Snapshot, a workflow.Attempt, events []domain.Event, observation *legacyResidentOriginalObservationV1, cfg config.Config, act legacyResidentActionV1, residentGuard legacyResidentRecoveryGuardV1) (Service, error) {
	if s == nil || s.HostLaunch == nil {
		return e.service, nil
	}
	if e.service.legacyResidentWorkflowOwner != nil || e.service.goalDAGProgramBoot != nil || e.service.goalDAGProgramApprovalBoot != nil || e.service.legacyFamilyChild != nil || e.service.legacyFamilyRoot || e.service.resourceStageRun || e.service.resourceStageResumeOwner != nil || resourceStagingRequested(cfg) {
		return Service{}, ErrWorkflowRunControlled
	}
	// The observation was bound to the actual original physical namespace
	// before the first RO read, not minted after loading identical bytes.
	if observation == nil || observation.runID != a.RunID || len(events) == 0 || observation.head != events[len(events)-1].EventHash {
		return Service{}, ErrWorkflowRunControlled
	}
	if observation.open == nil {
		if err := checkColdNativeSelectedRunV1(ctx, e.stateDir, e.workspaceHash, a.RunID, true); err != nil {
			return Service{}, err
		}
		return e.service, nil
	}
	if observation.requirePin == nil || observation.requirePin() != nil {
		return Service{}, ErrWorkflowRunControlled
	}
	if ctx.Err() != nil || e.lease == nil || e.definition == nil || s.Definition == nil || s.TaskID == "" || s.GoalWorkerMemoryIntent != nil || s.ManualSkillStartIntent != nil || isGoalDAGGenericExcludedSnapshotV1(s) || workflow.IsTaskParallelWorkflowIDV2(s.WorkflowID) || act.runID != a.RunID || len(events) < 2 || nativeSelectedRunEventsV1(events) {
		return Service{}, ErrWorkflowRunControlled
	}
	root, err := canonicalLegacyStateRootV1(e.stateDir)
	if err != nil {
		return Service{}, err
	}
	p := workflowInstanceLockPath(root, e.workspaceHash, s.WorkflowID)
	wp := workspaceLockPath(root, e.workspaceHash)
	lp, err := os.Lstat(p)
	if err != nil {
		return Service{}, err
	}
	if err = e.lease.RequireExistingPinned(p, lp); err != nil {
		return Service{}, err
	}
	wlp, err := os.Lstat(wp)
	if err != nil {
		return Service{}, err
	}
	fresh, history, err := e.reloadHistory(ctx, s.WorkflowID)
	if err != nil || len(history) == 0 || !reflect.DeepEqual(fresh, s) {
		return Service{}, errors.Join(ErrWorkflowRunControlled, err)
	}
	current, err := e.taskWorkflowOwner(ctx, fresh, e.definition)
	if err != nil || current.State != task.Active || current.WorkflowBinding == nil || !current.WorkflowBinding.Attached {
		return Service{}, errors.Join(ErrWorkflowRunControlled, err)
	}
	found := false
	for _, aa := range fresh.Attempts {
		for _, candidate := range aa {
			if reflect.DeepEqual(candidate, a) {
				found = true
			}
		}
	}
	if !found {
		return Service{}, ErrWorkflowRunControlled
	}
	projection, err := domain.Replay(events)
	if err != nil {
		return Service{}, err
	}
	if err = validateWorkflowAttemptRun(e.workspaceHash, s.SessionID, a, projection, events); err != nil {
		return Service{}, err
	}
	if act.kind == "program" {
		if act.nextID == "" || act.nextID == a.RunID || act.script == nil || act.script.Kind != workflowVerifyPlanKind || act.script.WorkflowID != string(s.WorkflowID) || act.script.StepID != taskProgramStepID || s.ResumeIndex != 1 || len(s.Steps) < 2 || s.Steps[1].ID != taskProgramStepID || a.Terminal == nil || !projection.Terminal() || a.State != workflow.StepSucceeded || lastWorkflowAttemptRun(s) != a.RunID {
			return Service{}, ErrWorkflowRunControlled
		}
	} else {
		if fresh.ResumeIndex < 0 || fresh.ResumeIndex >= len(fresh.Steps) {
			return Service{}, ErrWorkflowRunControlled
		}
		_, currentAttempt, er := e.workflowActionAttempt(fresh, fresh.Steps[fresh.ResumeIndex].ID)
		if er != nil || !reflect.DeepEqual(currentAttempt, a) {
			return Service{}, errors.Join(ErrWorkflowRunControlled, er)
		}
		if cfg.Fingerprint() != a.ConfigFingerprint || act.kind != "abort" && projection.State != domain.RunRunning {
			return Service{}, ErrWorkflowRunControlled
		}
		switch act.kind {
		case "resume":
			if act.operationID != "" && (projection.PendingApproval == nil || projection.PendingApproval.OperationID != act.operationID || projection.PendingApproval.Fingerprint != act.approval.Fingerprint) {
				return Service{}, ErrWorkflowRunControlled
			}
		case "abort":
			if (projection.State != domain.RunRunning && projection.State != domain.RunCancelling) || projection.PendingOperation != nil || strings.TrimSpace(act.note) == "" {
				return Service{}, ErrWorkflowRunControlled
			}
		case "reconcile":
			if projection.PendingOperation == nil || projection.PendingOperation.ID != act.operationID {
				return Service{}, ErrWorkflowRunControlled
			}
		default:
			return Service{}, ErrWorkflowRunControlled
		}
	}
	if err = observation.requirePin(); err != nil {
		return Service{}, errors.Join(ErrWorkflowRunControlled, err)
	}
	o := &legacyResidentWorkflowRunOwnerV1{residentGuard: residentGuard, execution: e, workflowID: s.WorkflowID, workflowHead: history[len(history)-1].EventHash, workflowSeq: s.LastSeq, task: current, attempt: a, session: s.SessionID, configFingerprint: cfg.Fingerprint(), action: act, events: events, lockPath: p, workspaceLockPath: wp, canonicalState: root, lockPin: lp, workspaceLockPin: wlp, open: observation.open, requirePin: observation.requirePin}
	o.self = o
	result := e.service
	result.legacyResidentWorkflowOwner = o
	return result, nil
}

// Before the ordinary actual resident Program's verification-source reader,
// retain the same original physical observation. An earlier explicitly
// recovered resident original must not be replaced by a newly minted pin.
func (e *workflowExecution) prepareLegacyResidentProgramVerificationV1(ctx context.Context, s *workflow.Snapshot, node WorkflowNode, prior domain.RunID) error {
	if s == nil || s.HostLaunch == nil || node.ID != taskProgramStepID || prior == "" {
		return nil
	}
	attempts := s.Attempts[taskWorkerStepID]
	if len(attempts) == 0 || attempts[len(attempts)-1].RunID != prior {
		return ErrWorkflowRunControlled
	}
	if e.residentOriginalObservation != nil {
		o := e.residentOriginalObservation
		if o.runID != prior {
			return ErrWorkflowRunControlled
		}
		if o.open != nil {
			if o.requirePin == nil {
				return ErrWorkflowRunControlled
			}
			return o.requirePin()
		}
		return checkColdNativeSelectedRunV1(ctx, e.stateDir, e.workspaceHash, prior, true)
	}
	_, _, obs, err := e.loadLegacyResidentStepRunV1(ctx, s, s.SessionID, attempts[len(attempts)-1])
	if err != nil || obs == nil {
		return errors.Join(ErrWorkflowRunControlled, err)
	}
	e.residentOriginalObservation = obs
	return nil
}

func (e workflowExecution) verifyLegacyResidentProgramVerificationV1(ctx context.Context, s *workflow.Snapshot, node WorkflowNode, prior domain.RunID, events []domain.Event) error {
	if s == nil || s.HostLaunch == nil || node.ID != taskProgramStepID || prior == "" {
		return nil
	}
	o := e.residentOriginalObservation
	if o == nil || o.runID != prior || len(events) < 2 || events[0].RunID != prior || events[len(events)-1].EventHash != o.head || nativeSelectedRunEventsV1(events) {
		return ErrWorkflowRunControlled
	}
	if o.open != nil {
		if o.requirePin == nil {
			return ErrWorkflowRunControlled
		}
		return o.requirePin()
	}
	return checkColdNativeSelectedRunV1(ctx, e.stateDir, e.workspaceHash, prior, true)
}

func (e workflowExecution) legacyResidentProgramServiceV1(ctx context.Context, s *workflow.Snapshot, input RunOptions, plan workflowScriptPlan) (Service, error) {
	if s == nil || s.HostLaunch == nil || input.PrevRunID == "" || plan.Kind != workflowVerifyPlanKind || plan.StepID != taskProgramStepID {
		return e.service, nil
	}
	attempts := s.Attempts[taskWorkerStepID]
	if len(attempts) == 0 || attempts[len(attempts)-1].RunID != input.PrevRunID {
		return Service{}, ErrWorkflowRunControlled
	}
	a := attempts[len(attempts)-1]
	var events []domain.Event
	var obs *legacyResidentOriginalObservationV1
	var err error
	if e.residentOriginalObservation != nil {
		obs = e.residentOriginalObservation
		if obs.runID != a.RunID {
			return Service{}, ErrWorkflowRunControlled
		}
		if obs.open != nil {
			if obs.requirePin == nil || obs.requirePin() != nil {
				return Service{}, ErrWorkflowRunControlled
			}
		} else if err = checkColdNativeSelectedRunV1(ctx, e.stateDir, e.workspaceHash, a.RunID, true); err != nil {
			return Service{}, err
		}
		_, events, err = e.loadVersionedStepRun(ctx, s.SessionID, a)
		if err != nil || len(events) < 2 || events[len(events)-1].EventHash != obs.head {
			return Service{}, errors.Join(ErrWorkflowRunControlled, err)
		}
		if obs.open != nil && obs.requirePin() != nil {
			return Service{}, ErrWorkflowRunControlled
		}
	} else {
		_, events, obs, err = e.loadLegacyResidentStepRunV1(ctx, s, s.SessionID, a)
		if err != nil {
			return Service{}, err
		}
	}
	input.workflowScript = &plan
	return e.legacyResidentControlServiceV1(ctx, s, a, events, obs, input.Config, legacyResidentProgramActionV1(input), nil)
}

func (o *legacyResidentWorkflowRunOwnerV1) exactWorkflow(ctx context.Context) error {
	if o == nil || o.self != o || ctx.Err() != nil || o.execution.lease == nil || o.execution.lease.RequireExistingPinned(o.lockPath, o.lockPin) != nil {
		return ErrWorkflowRunControlled
	}
	fresh, history, err := o.execution.reloadHistory(ctx, o.workflowID)
	if err != nil || len(history) == 0 || fresh.LastSeq != o.workflowSeq || history[len(history)-1].EventHash != o.workflowHead || fresh.SessionID != o.session {
		return errors.Join(ErrWorkflowRunControlled, err)
	}
	current, err := o.execution.taskWorkflowOwner(ctx, fresh, o.execution.definition)
	if err != nil || !reflect.DeepEqual(current, o.task) {
		return errors.Join(ErrWorkflowRunControlled, err)
	}
	return o.execution.lease.RequireExistingPinned(o.lockPath, o.lockPin)
}

func (o *legacyResidentWorkflowRunOwnerV1) begin(ctx context.Context, workspace, state string, cfg config.Config, act legacyResidentActionV1) error {
	if o == nil || o.self != o || !o.used.CompareAndSwap(false, true) {
		return ErrWorkflowRunControlled
	}
	o.ctx = ctx
	root, err := canonicalLegacyStateRootV1(state)
	if err != nil || root != o.canonicalState || workspace != o.execution.workspacePath || cfg.Fingerprint() != o.configFingerprint || !reflect.DeepEqual(act, o.action) {
		return errors.Join(ErrWorkflowRunControlled, err)
	}
	if err = o.exactWorkflow(ctx); err != nil {
		return err
	}
	if o.requirePin == nil || o.requirePin() != nil {
		return ErrWorkflowRunControlled
	}
	if err = requireNotTaskParallelOwnedLegacyRunV1(ctx, root, o.execution.workspaceHash, o.action.runID, o.events); err != nil {
		return err
	}
	o.ready.Store(true)
	return nil
}

// openBoot transfers one existing-only connector and workspace lease to Boot.
// The retained Workflow lease remains owned by the original outer invocation.
func (o *legacyResidentWorkflowRunOwnerV1) openBoot(b *Boot, state string, cfg config.Config) (retErr error) {
	if o == nil || o.self != o || !o.bootUsed.CompareAndSwap(false, true) || !o.ready.Load() || b == nil || b.WorkspaceHash != o.execution.workspaceHash || b.Workspace.Root != o.execution.workspacePath || cfg.Fingerprint() != o.configFingerprint {
		return ErrWorkflowRunControlled
	}
	ctx := o.ctx
	if ctx == nil || ctx.Err() != nil || o.requirePin == nil || o.requirePin() != nil {
		return ErrWorkflowRunControlled
	}
	root, err := canonicalLegacyStateRootV1(state)
	if err != nil || root != o.canonicalState {
		return errors.Join(ErrWorkflowRunControlled, err)
	}
	if err = o.exactWorkflow(ctx); err != nil {
		return err
	}
	lease, err := lock.AcquireExistingPinned(o.workspaceLockPath, o.workspaceLockPin)
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, lease.Release())
		}
	}()
	requireLease := func() error {
		if o.execution.lease.RequireExistingPinned(o.lockPath, o.lockPin) != nil {
			return ErrWorkflowRunControlled
		}
		return lease.RequireExistingPinned(o.workspaceLockPath, o.workspaceLockPin)
	}
	if err = o.exactWorkflow(ctx); err != nil {
		return err
	}
	if err = requireLease(); err != nil {
		return err
	}
	if err = o.requirePin(); err != nil {
		return err
	}
	pinned, err := o.open(ctx, o.execution.workspaceHash, o.events, requireLease)
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, pinned.Close())
		}
	}()
	if err = o.exactWorkflow(ctx); err != nil {
		return err
	}
	if err = pinned.RequireExactOriginalRunV1(ctx, o.execution.workspaceHash, o.events); err != nil {
		return err
	}
	j := pinned.JournalV1()
	if j == nil {
		return ErrWorkflowRunControlled
	}
	if err = requireNotTaskParallelOwnedLegacyRunV1(ctx, root, o.execution.workspaceHash, o.action.runID, o.events); err != nil {
		return err
	}
	if o.action.nextID != "" {
		if err = rejectTaskParallelReservationV2(ctx, root, o.execution.workspaceHash, o.action.nextID); err != nil {
			return err
		}
		ev, er := j.Load(ctx, o.action.nextID)
		if er != nil || len(ev) != 0 {
			return errors.Join(ErrWorkflowRunControlled, er)
		}
	}
	if err = pinned.RequireCurrentV1(); err != nil {
		return err
	}
	b.Journal = j
	b.closeJournal = pinned.Close
	b.workspaceLock = lease
	b.releaseLock = lease.Release
	return nil
}
