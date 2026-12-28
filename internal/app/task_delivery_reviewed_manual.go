// [INPUT]: 原普通工作流选择事件、首 Worker 的技能历史和当前本机受审包。
// [OUTPUT]: 仅在原选择已实际成功加载且当前内容仍一致时，核对含唯一管理目录的 Git 候选。
// [POS]: 不重放工具、不配置新授权、不改变原程序与独立审查证据。
package app

import (
	"context"
	"errors"
	"os"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// reviewedManualDeliveryLoad uses the same successful-result history contract as
// the original Worker. The loader can never execute here: replay only reads the
// persisted proposal/success/appended-result chain, not the selected source.
func reviewedManualDeliveryLoad(intent *workflow.ManualSkillStartIntentV1, events []domain.Event) (int64, error) {
	return reviewedManualDeliveryLoadWithCompanions(intent, events, nil)
}

func reviewedManualDeliveryLoadWithCompanions(intent *workflow.ManualSkillStartIntentV1, events []domain.Event, companions []TaskDeliveryManagedSkillCompanion) (int64, error) {
	if intent == nil || intent.HasReference() {
		return 0, ErrStateCorrupt
	}
	source := &skills.Skill{}
	pin := skills.ReviewedManualPin{Name: intent.Name, SHA256: intent.SkillSHA256, SourceDigest: intent.SourceDigest, ContentDigest: intent.ContentDigest}
	if err := source.BindReviewedManual(pin, func(context.Context) (contract.SkillContent, error) {
		return contract.SkillContent{}, ErrTaskConflict
	}); err != nil {
		return 0, ErrStateCorrupt
	}
	history := skills.NewHistory(source)
	if err := history.BeginReplay(events); err != nil {
		return 0, errors.Join(ErrTaskUnverified, err)
	}
	for _, event := range events {
		if err := history.ReplayEvent(event); err != nil {
			return 0, errors.Join(ErrTaskUnverified, err)
		}
	}
	var selectedBytes int64
	for _, content := range source.ActiveSkills() {
		// 附带管理包不是本任务的选用材料。仅v2保守拒绝实际原Worker加载过的附带同名技能。
		for _, companion := range companions {
			if content.Name == companion.Name {
				return 0, ErrTaskUnverified
			}
		}
		if content.Name == intent.Name {
			if err := verifyManualSkillContent(intent, content); err != nil {
				return 0, err
			}
			if len(companions) == 0 {
				return content.Resources[0].Bytes, nil
			}
			selectedBytes = content.Resources[0].Bytes
		}
	}
	if selectedBytes > 0 {
		return selectedBytes, nil
	}
	return 0, ErrTaskUnverified
}

// reviewedManualDeliverySelection derives the only possible exception from the
// authoritative original workflow and its first Worker, never from a caller's
// filename or the current catalog. All old nil-marker workflows remain strict.
func reviewedManualDeliverySelection(ctx context.Context, scope TaskScope, hash string, view TaskView, check TaskDeliveryCheck, base string, issue *TaskIssueAnchor) (*workflow.ManualSkillStartIntentV1, tools.ReviewedManualGitSelection, error) {
	return reviewedManualDeliverySelectionWithCompanions(ctx, scope, hash, view, check, base, issue, nil)
}

func reviewedManualDeliverySelectionWithCompanions(ctx context.Context, scope TaskScope, hash string, view TaskView, check TaskDeliveryCheck, base string, issue *TaskIssueAnchor, companions []TaskDeliveryManagedSkillCompanion) (*workflow.ManualSkillStartIntentV1, tools.ReviewedManualGitSelection, error) {
	var zero tools.ReviewedManualGitSelection
	snapshot, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, hash, view.Task)
	if err != nil {
		return nil, zero, err
	}
	if snapshot.LastSeq != check.Sequence || string(snapshot.WorkflowID) != check.WorkflowID || snapshot.SessionID != view.Workflow.SessionID {
		return nil, zero, ErrTaskConflict
	}
	intent := snapshot.ManualSkillStartIntent
	if intent == nil {
		if len(companions) != 0 {
			return nil, zero, ErrTaskConflict
		}
		return nil, zero, nil
	}
	if intent.HasReference() {
		return nil, zero, ErrTaskConflict
	}
	if len(companions) != 0 && !managedCompanionsExcludeSelected(intent.Name, companions) {
		return nil, zero, ErrTaskConflict
	}
	opts := PreparedTaskFirstStartOptions{Revision: intent.PreparedRevision, WorkflowID: snapshot.WorkflowID, DefinitionRevision: view.WorkflowBinding.DefinitionRevision}
	if base != "" || issue != nil || snapshot.GoalWorkerMemoryIntent != nil || snapshot.HostLaunch != nil || !manualSkillOrdinaryBinding(view, scope, hash, opts, true) {
		return nil, zero, ErrTaskConflict
	}
	attempts := snapshot.Attempts[taskWorkerStepID]
	if len(attempts) != 1 || attempts[0].Number != 1 || attempts[0].RunID != check.WorkerRunID || attempts[0].State != workflow.StepSucceeded || attempts[0].Terminal == nil {
		return nil, zero, ErrTaskUnverified
	}
	journal, err := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if err != nil {
		return nil, zero, err
	}
	defer journal.Close()
	_, events, err := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(snapshot.SessionID, snapshot.Kinds[taskWorkerStepID]), attempts[0])
	if err != nil {
		return nil, zero, err
	}
	if err := verifyManualSkillRecordedAttempt(scope.StateDir, hash, snapshot, taskWorkerStepID, attempts[0], events); err != nil {
		return nil, zero, err
	}
	rawBytes, err := reviewedManualDeliveryLoadWithCompanions(intent, events, companions)
	if err != nil || rawBytes <= 0 {
		return nil, zero, errors.Join(ErrTaskUnverified, err)
	}
	frozen := *intent
	return &frozen, tools.ReviewedManualGitSelection{Name: intent.Name, SkillSHA256: intent.SkillSHA256, Bytes: rawBytes}, nil
}

// reviewedManualDeliveryCurrent independently rechecks enabled selected content
// and all configured discovery roots under the existing noncreating skill lock.
// The returned physical anchors are sampled again after Git and across passes;
// neither current package contents nor identities become a new permission.
func (service Service) reviewedManualDeliveryCurrent(ctx context.Context, scope TaskScope, intent *workflow.ManualSkillStartIntentV1, selection tools.ReviewedManualGitSelection) (reviewedWorkspaceSkillSelection, error) {
	var zero reviewedWorkspaceSkillSelection
	if intent == nil || intent.HasReference() {
		return zero, ErrTaskConflict
	}
	selected, err := service.reviewedExistingWorkspaceSkill(scope.Workspace, intent.Name)
	if err != nil {
		return zero, err
	}
	report, content, err := service.recheckPreparedManualSkill(ctx, scope, intent.Name, intent.PackageDigest)
	if err != nil {
		return zero, err
	}
	if report.Name != selection.Name || report.PackageDigest != intent.PackageDigest || report.PackageFiles != 1 || report.PackageBytes != selection.Bytes || content.SHA256 != selection.SkillSHA256 || verifyManualSkillContent(intent, content) != nil ||
		!reviewedSkillSameDirectory(selected.workspace, selected.workspaceInfo) || !reviewedSkillSameDirectory(selected.packagePath, selected.packageInfo) {
		return zero, ErrTaskConflict
	}
	return selected, nil
}

func sameReviewedManualDeliverySelection(a, b reviewedWorkspaceSkillSelection) bool {
	return a.workspace == b.workspace && a.packagePath == b.packagePath &&
		a.workspaceInfo != nil && b.workspaceInfo != nil && a.packageInfo != nil && b.packageInfo != nil &&
		os.SameFile(a.workspaceInfo, b.workspaceInfo) && os.SameFile(a.packageInfo, b.packageInfo)
}
