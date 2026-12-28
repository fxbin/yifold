package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// Only History's validated proposal/success/appended-result chain may increment
// the observed reference count. Metadata advertising a reference is not its read.
type referenceDeliveryHistory struct {
	*skills.Skill
	intent         *workflow.ManualSkillStartIntentV1
	referenceReads int
}

func (h *referenceDeliveryHistory) AcceptSkillResult(name string, result contract.ToolResult) error {
	if err := h.Skill.AcceptSkillResult(name, result); err != nil {
		return err
	}
	var v skills.SkillResourceContent
	if json.Unmarshal(result.Data, &v) == nil && v.File == h.intent.ReferencePath && v.Name == h.intent.Name {
		h.referenceReads++
	}
	return nil
}

func reviewedReferenceDeliveryLoad(intent *workflow.ManualSkillStartIntentV1, events []domain.Event) (tools.ReviewedManualReferenceGitSelection, error) {
	var zero tools.ReviewedManualReferenceGitSelection
	if intent == nil || !intent.HasReference() {
		return zero, ErrTaskConflict
	}
	source := &referenceDeliveryHistory{Skill: &skills.Skill{}, intent: intent}
	pin := skills.ReviewedManualPin{Name: intent.Name, SHA256: intent.SkillSHA256, SourceDigest: intent.SourceDigest, ContentDigest: intent.ContentDigest,
		ReferencePath: intent.ReferencePath, ReferenceSHA256: intent.ReferenceSHA256, ReferenceBytes: intent.ReferenceBytes}
	if err := source.BindReviewedManualReference(pin, func(context.Context) (contract.SkillContent, error) { return contract.SkillContent{}, ErrTaskConflict },
		func(context.Context) (contract.SkillContent, string, error) {
			return contract.SkillContent{}, "", ErrTaskConflict
		}); err != nil {
		return zero, ErrStateCorrupt
	}
	history := skills.NewHistory(source)
	if err := history.BeginReplay(events); err != nil {
		return zero, errors.Join(ErrTaskUnverified, err)
	}
	for _, e := range events {
		if err := history.ReplayEvent(e); err != nil {
			return zero, errors.Join(ErrTaskUnverified, err)
		}
	}
	active := source.ActiveSkills()
	if len(active) != 1 || source.referenceReads != 1 || verifyManualSkillContent(intent, active[0]) != nil || len(active[0].Resources) != 2 {
		return zero, ErrTaskUnverified
	}
	return tools.ReviewedManualReferenceGitSelection{Main: tools.ReviewedManualGitSelection{Name: intent.Name, SkillSHA256: intent.SkillSHA256, Bytes: active[0].Resources[0].Bytes},
		PackageDigest: intent.PackageDigest, ReferencePath: intent.ReferencePath, ReferenceSHA256: intent.ReferenceSHA256, ReferenceBytes: intent.ReferenceBytes}, nil
}

func reviewedReferenceDeliverySelection(ctx context.Context, scope TaskScope, hash string, view TaskView, check TaskDeliveryCheck) (*workflow.ManualSkillStartIntentV1, tools.ReviewedManualReferenceGitSelection, error) {
	var zero tools.ReviewedManualReferenceGitSelection
	snapshot, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, hash, view.Task)
	if err != nil {
		return nil, zero, err
	}
	if snapshot.LastSeq != check.Sequence || string(snapshot.WorkflowID) != check.WorkflowID || snapshot.SessionID != view.Workflow.SessionID {
		return nil, zero, ErrTaskConflict
	}
	intent := snapshot.ManualSkillStartIntent
	if intent == nil || !intent.HasReference() || !view.Workflow.ReviewedManualReferenceSkillSelectedV1 || view.Workflow.ReviewedManualSkillSelectedV1 || view.Workflow.Phase != "waiting_human" ||
		snapshot.GoalWorkerMemoryIntent != nil || snapshot.HostLaunch != nil || check.IssueSourceDigest != "" || check.RecurringSeriesID != "" || check.ReworkAttemptsUsed != 0 {
		return nil, zero, ErrTaskConflict
	}
	opts := PreparedTaskFirstStartOptions{Revision: intent.PreparedRevision, WorkflowID: snapshot.WorkflowID, DefinitionRevision: view.WorkflowBinding.DefinitionRevision}
	if !manualSkillOrdinaryBinding(view, scope, hash, opts, true) {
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
	selection, err := reviewedReferenceDeliveryLoad(intent, events)
	if err != nil {
		return nil, zero, err
	}
	frozen := *intent
	return &frozen, selection, nil
}

func (service Service) reviewedReferenceDeliveryCurrent(ctx context.Context, scope TaskScope, intent *workflow.ManualSkillStartIntentV1, selection tools.ReviewedManualReferenceGitSelection) (reviewedWorkspaceSkillSelection, error) {
	var zero reviewedWorkspaceSkillSelection
	if intent == nil || !intent.HasReference() {
		return zero, ErrTaskConflict
	}
	selected, err := service.reviewedExistingWorkspaceSkill(scope.Workspace, intent.Name)
	if err != nil {
		return zero, err
	}
	report, content, err := service.recheckPreparedManualSkillMode(ctx, scope, intent.Name, intent.PackageDigest, true, nil)
	if err != nil {
		return zero, err
	}
	if report.Name != selection.Main.Name || report.PackageDigest != selection.PackageDigest || report.PackageFiles != 2 ||
		report.PackageBytes != selection.Main.Bytes+selection.ReferenceBytes || verifyManualSkillContent(intent, content) != nil ||
		len(content.Resources) != 2 || content.Resources[0].SHA256 != selection.Main.SkillSHA256 || content.Resources[0].Bytes != selection.Main.Bytes ||
		content.Resources[1].Path != selection.ReferencePath || content.Resources[1].SHA256 != selection.ReferenceSHA256 || content.Resources[1].Bytes != selection.ReferenceBytes ||
		!reviewedSkillSameDirectory(selected.workspace, selected.workspaceInfo) || !reviewedSkillSameDirectory(selected.packagePath, selected.packageInfo) {
		return zero, ErrTaskConflict
	}
	return selected, nil
}

// CheckTaskDeliveryWithReviewedReferenceSkill checks the original formal
// schema11 Worker, actual two-document history and candidate at the human gate.
// It is a read-only, independently explicit path, never a fallback.
func (service Service) CheckTaskDeliveryWithReviewedReferenceSkill(ctx context.Context, scope TaskScope, id TaskID, head string, sequence uint64) (TaskDeliveryCheck, error) {
	var empty, first TaskDeliveryCheck
	if ctx == nil || !taskDeliverySelectionOIDOK(head) || sequence == 0 {
		return empty, ErrTaskConflict
	}
	scope, hash, err := scope.resolve()
	if err != nil {
		return empty, err
	}
	ws, _, err := workspaceFor(scope.Workspace, scope.Config)
	if err != nil {
		return empty, err
	}
	ws = ws.ObservationView(scope.Config.Verification.VolatilePaths)
	var firstIntent *workflow.ManualSkillStartIntentV1
	var firstSelection tools.ReviewedManualReferenceGitSelection
	var firstManaged tools.ReviewedManualReferenceGitObservation
	var firstSelected reviewedWorkspaceSkillSelection
	for pass := 0; pass < 2; pass++ {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		view, err := service.GetTask(ctx, scope, id)
		if err != nil {
			return empty, err
		}
		check, err := deliveryEvidence(ctx, scope, hash, view, sequence)
		if err != nil {
			return empty, err
		}
		intent, selection, err := reviewedReferenceDeliverySelection(ctx, scope, hash, view, check)
		if err != nil {
			return empty, err
		}
		if pass > 0 && (!sameManualSkillStartIntent(firstIntent, intent) || firstSelection != selection) {
			return empty, ErrTaskConflict
		}
		before, err := service.reviewedReferenceDeliveryCurrent(ctx, scope, intent, selection)
		if err != nil {
			return empty, err
		}
		candidate, managed, err := ws.CheckGitDeliveryWithReviewedManualReferenceSkill(ctx, head, selection)
		if err != nil {
			return empty, err
		}
		after, err := service.reviewedReferenceDeliveryCurrent(ctx, scope, intent, selection)
		if err != nil {
			return empty, err
		}
		if !sameReviewedManualDeliverySelection(before, after) || !managed.MatchesWorkspacePackage(before.workspaceInfo, before.packageInfo) || !managed.MatchesWorkspacePackage(after.workspaceInfo, after.packageInfo) ||
			(pass > 0 && (!firstManaged.Same(managed) || !sameReviewedManualDeliverySelection(firstSelected, after))) {
			return empty, ErrTaskConflict
		}
		if candidate.Observation != check.Observation || candidate.Projection != "reviewed_manual_reference_skill_v1" || candidate.ManagedSkillCount != 1 || !contract.ValidEvidenceDigest(candidate.ManagedSkillSetDigest) || candidate.Omitted != 0 {
			return empty, ErrVerifierTarget
		}
		check.LocalGitDelivery = candidate
		if pass > 0 && first != check {
			return empty, ErrTaskConflict
		}
		first, firstIntent, firstSelection, firstManaged, firstSelected = check, intent, selection, managed, after
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	return first, nil
}
