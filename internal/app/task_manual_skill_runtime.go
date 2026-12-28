// [INPUT]: 原已审技能首启意图、当前工作流及真实 Run 创建制品。
// [OUTPUT]: 仅原首 Worker 的选择和可冷核的运行归属；原技能内容通过既有加载回执提供。
// [POS]: 未记录原 Run 不自动补派，历史记录不读现有技能，实际新加载复核当前包。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

func sameManualSkillStartIntent(a, b *workflow.ManualSkillStartIntentV1) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// requireManualSkillFirstDispatch distinguishes a persistent selection from the
// private, single-use request that is allowed to perform its original dispatch.
func (service Service) requireManualSkillFirstDispatch(snapshot *workflow.Snapshot) error {
	if snapshot == nil {
		return ErrStateCorrupt
	}
	intent := snapshot.ManualSkillStartIntent
	if len(snapshot.Attempts[taskWorkerStepID]) != 0 {
		return nil
	}
	request := service.manualSkillStart
	if intent == nil && request == nil {
		return nil
	}
	if intent == nil || request == nil || snapshot.GoalWorkerMemoryIntent != nil || request.intent != *intent || request.taskID != TaskID(snapshot.TaskID) || request.workflowID != snapshot.WorkflowID || snapshot.LastSeq != firstDispatchSequence || snapshot.ResumeIndex != 0 || snapshot.Paused || snapshot.Finished || len(snapshot.Steps) == 0 || snapshot.Steps[0].ID != taskWorkerStepID || snapshot.Steps[0].State != workflow.StepPending {
		return fmt.Errorf("%w: %w", ErrTaskConflict, ErrManualSkillFirstDispatchUnconfirmed)
	}
	return nil
}

func verifyManualSkillContent(intent *workflow.ManualSkillStartIntentV1, content contract.SkillContent) error {
	if intent == nil || content.Name != intent.Name || content.Scope != "workspace" || content.SHA256 != intent.SkillSHA256 || content.SourceDigest != intent.SourceDigest {
		return ErrTaskConflict
	}
	digest, err := skills.ReviewedManualContentDigest(content)
	if intent.HasReference() {
		if len(content.Resources) != 2 || content.Resources[1] != (contract.SkillResource{Path: intent.ReferencePath, SHA256: intent.ReferenceSHA256, Bytes: intent.ReferenceBytes}) {
			return ErrTaskConflict
		}
		digest, err = skills.ReviewedManualReferenceContentDigest(content)
	}
	if err != nil || digest != intent.ContentDigest {
		return ErrTaskConflict
	}
	return nil
}

// bindManualSkillPin only configures the already assembled Worker skill tool.
// The closure is called at each new load, never during historical replay.
func bindManualSkillPin(boot *Boot, scope TaskScope, intent *workflow.ManualSkillStartIntentV1) error {
	if boot == nil || boot.Skill == nil || intent == nil {
		return ErrTaskConflict
	}
	frozen := *intent
	pin := skills.ReviewedManualPin{Name: frozen.Name, SHA256: frozen.SkillSHA256, SourceDigest: frozen.SourceDigest, ContentDigest: frozen.ContentDigest, ReferencePath: frozen.ReferencePath, ReferenceSHA256: frozen.ReferenceSHA256, ReferenceBytes: frozen.ReferenceBytes}
	load := func(ctx context.Context) (contract.SkillContent, string, error) {
		var raw string
		report, content, err := (Service{}).recheckPreparedManualSkillMode(ctx, scope, frozen.Name, frozen.PackageDigest, frozen.HasReference(), &raw)
		if err != nil {
			return contract.SkillContent{}, "", err
		}
		if report.Name != frozen.Name || report.PackageDigest != frozen.PackageDigest || report.PackageFiles != 1 && !frozen.HasReference() || report.PackageFiles != 2 && frozen.HasReference() {
			return contract.SkillContent{}, "", ErrTaskConflict
		}
		if err := verifyManualSkillContent(&frozen, content); err != nil {
			return contract.SkillContent{}, "", err
		}
		return content, raw, nil
	}
	loader := func(ctx context.Context) (contract.SkillContent, error) { c, _, e := load(ctx); return c, e }
	if frozen.HasReference() {
		return boot.Skill.BindReviewedManualReference(pin, loader, load)
	}
	return boot.Skill.BindReviewedManual(pin, loader)
}

// verifyManualSkillCreationLink binds the workflow's selection to the immutable
// original Run ownership artifact; no current package is read for this check.
func verifyManualSkillCreationLink(store *artifact.Store, intent *workflow.ManualSkillStartIntentV1, wid workflow.ID, payload json.RawMessage) error {
	var created struct {
		TaskRef          *contract.Ref `json:"task_ref"`
		MaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	if intent == nil || json.Unmarshal(payload, &created) != nil || created.MaxModelRequests == 0 || created.TaskRef == nil || created.TaskRef.MediaType != workflowRunLinkMediaType || created.TaskRef.TruncatedPreview != "" {
		return ErrStateCorrupt
	}
	raw, err := readGoalWorkerMemoryReceiptArtifact(store, *created.TaskRef, 16*1024)
	if err != nil {
		return err
	}
	var link workflowRunLink
	if json.Unmarshal(raw, &link) != nil || link.WorkflowID != string(wid) || link.StepID != taskWorkerStepID || link.MaxModelRequests != created.MaxModelRequests || link.GoalWorkerMemoryIntent != nil {
		return ErrStateCorrupt
	}
	selected, ok := link.manualSelection()
	if !ok || !sameManualSkillStartIntent(selected, intent) {
		return ErrStateCorrupt
	}
	canonical, err := contract.EncodeRedactedJSON(link)
	if err != nil || !bytes.Equal(canonical, raw) {
		return ErrStateCorrupt
	}
	return nil
}

func verifyManualSkillRecordedAttempt(stateDir, hash string, snapshot *workflow.Snapshot, stepID string, attempt workflow.Attempt, events []domain.Event) error {
	intent := snapshot.ManualSkillStartIntent
	if intent == nil || stepID != taskWorkerStepID {
		return nil
	}
	if attempt.Number != 1 || len(events) == 0 || events[0].Type != domain.EventRunCreated || events[0].RunID != attempt.RunID || events[0].EventID != attempt.CreationEventID || events[0].WorkspaceHash != hash {
		return ErrStateCorrupt
	}
	store := &artifact.Store{Root: manifestArtifactRoot(stateDir, hash)}
	return verifyManualSkillCreationLink(store, intent, snapshot.WorkflowID, events[0].Payload)
}

// restoreManualSkillResumeBinding never creates a new selected Worker or reads
// its current body; only the real original Run can restore the same pin. Skill
// history accepts the persisted content, while a later fresh load revalidates.
func restoreManualSkillResumeBinding(stateDir string, boot *Boot, snapshot *workflow.Snapshot, first domain.Event, link workflowRunLink) error {
	selected, ok := link.manualSelection()
	if !ok {
		return ErrStateCorrupt
	}
	if link.StepID != taskWorkerStepID {
		if selected != nil {
			return ErrStateCorrupt
		}
		return nil
	}
	if !sameManualSkillStartIntent(snapshot.ManualSkillStartIntent, selected) {
		return ErrStateCorrupt
	}
	intent := snapshot.ManualSkillStartIntent
	if intent == nil {
		return nil
	}
	attempts := snapshot.Attempts[taskWorkerStepID]
	if len(attempts) != 1 || attempts[0].RunID != first.RunID || attempts[0].CreationEventID != first.EventID || attempts[0].Terminal != nil || snapshot.StepRuns[taskWorkerStepID] != string(first.RunID) {
		return ErrStateCorrupt
	}
	if err := verifyManualSkillRecordedAttempt(stateDir, boot.WorkspaceHash, snapshot, taskWorkerStepID, attempts[0], []domain.Event{first}); err != nil {
		return err
	}
	return bindManualSkillPin(boot, TaskScope{Workspace: boot.Workspace.Root, StateDir: stateDir, Config: boot.Config}, intent)
}
