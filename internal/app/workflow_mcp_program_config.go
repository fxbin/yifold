package app

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

// Only an ordinary finite reviewed four-stage Task gets the new Program
// isolation. Existing generic/parallel/Issue/projected and other execution
// families retain their original contracts.
func isolateOrdinaryMCPProgram(def *WorkflowDefinition, node WorkflowNode) bool {
	if def == nil || def.PlanMode != "" || def.ParallelBudgets != nil || def.ProjectedBaseline != nil || def.IssueSourceDigest != "" || def.MaxModelRequests == 0 || len(def.Nodes) != 4 || def.Verification == nil || node.ID != taskProgramStepID || node.Kind != workflow.StepKindVerify {
		return false
	}
	id, ok := strings.CutPrefix(string(def.ID), taskPlanDefinitionPrefix)
	if !ok || !taskDeliverySelectionTaskID.MatchString(id) {
		return false
	}
	ids := [...]string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := [...]string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	for i, n := range def.Nodes {
		if n.ID != ids[i] || n.Kind != kinds[i] || n.MaxAttempts != 1 || n.RetryFrom != "" {
			return false
		}
	}
	return reflect.DeepEqual(node, def.Nodes[1])
}

// Existing attempts retain their original exact frozen configuration. This is
// deliberately unavailable to a new start, and only to a fully proven original
// fixed Program; a historical Program never gains dynamic MCP permission.
func (execution workflowExecution) existingWorkflowMCPProgramConfig(ctx context.Context, snapshot *workflow.Snapshot, node WorkflowNode, attempt workflow.Attempt, run domain.RunProjection, events []domain.Event) (config.Config, error) {
	derived, e := workflowConfiguredNode(execution.configuration, execution.definition, node)
	if e != nil {
		return derived, e
	}
	if node.CapabilityProfile == workflow.CapabilityProfileFileEditOnly {
		if e := requireFileEditOnlyWorkerAttempt(derived, attempt, events); e != nil {
			return config.Config{}, e
		}
		return derived, nil
	}
	if !isolateOrdinaryMCPProgram(execution.definition, node) || execution.configuration.MCP == nil || derived.Fingerprint() == attempt.ConfigFingerprint {
		return derived, nil
	}
	var z config.Config
	legacy, e := workflowNodeConfig(execution.configuration, node)
	if e != nil || legacy.Fingerprint() != attempt.ConfigFingerprint {
		return z, ErrConfigDrift
	}
	// Existing original Workflow/Run ownership is required before using the old
	// fingerprint: this helper cannot be used during the first dispatch.
	if snapshot == nil || snapshot.ConfigFingerprint != execution.configuration.Fingerprint() || snapshot.TaskID == "" || execution.definition.ID != taskPlanDefinitionID(TaskID(snapshot.TaskID)) || snapshot.ResumeIndex != workflowVerificationProgram || len(snapshot.Attempts[node.ID]) != 1 || !reflect.DeepEqual(snapshot.Attempts[node.ID][0], attempt) || attempt.Number != 1 || attempt.RunID == "" || attempt.CreationEventID == "" || len(events) == 0 || events[0].Type != domain.EventRunCreated || validateWorkflowAttemptRun(execution.workspaceHash, workflowAttemptSession(snapshot.SessionID, node.Kind), attempt, run, events) != nil || requireMatchingConfig(events, legacy) != nil {
		return z, ErrConfigDrift
	}
	if checkFrozenRunContract(events, execution.stateDir, execution.workspaceHash) != nil {
		return z, ErrStateCorrupt
	}
	var created struct {
		TaskRef                  *contract.Ref `json:"task_ref"`
		WorkflowMaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}
	if json.Unmarshal(events[0].Payload, &created) != nil || created.WorkflowMaxModelRequests != 0 || created.TaskRef == nil || created.TaskRef.MediaType != workflowScriptPlanMediaType || !contract.ValidEvidenceDigest(created.TaskRef.SHA256) {
		return z, ErrStateCorrupt
	}
	refs := artifact.Store{Root: manifestArtifactRoot(execution.stateDir, execution.workspaceHash)}
	raw, e := refs.OpenBounded(*created.TaskRef, workflowScriptPlanMaxBytes)
	if e != nil || int64(len(raw)) != created.TaskRef.Bytes {
		return z, ErrStateCorrupt
	}
	var plan workflowScriptPlan
	if contract.DecodeToolArguments(raw, &plan) != nil {
		return z, ErrStateCorrupt
	}
	worker, we, e := execution.workflowVerificationSource(ctx, snapshot, workflowVerificationWorker)
	if e != nil {
		return z, e
	}
	subject, e := workflowObservedRunVersion(worker, we)
	if e != nil || !legacyMCPProgramPlanMatches(plan, execution.definition, snapshot.WorkflowID, node, subject) {
		return z, fmt.Errorf("%w: legacy Program fixed plan or subject differs", ErrVerifierTarget)
	}
	if !legacyMCPProgramHistoryFixed(events) {
		return z, ErrStateCorrupt
	}
	return legacy, nil
}

func legacyMCPProgramPlanMatches(plan workflowScriptPlan, definition *WorkflowDefinition, id workflow.ID, node WorkflowNode, subject string) bool {
	if !isolateOrdinaryMCPProgram(definition, node) || plan.Kind != workflowVerifyPlanKind || plan.WorkflowID != string(id) || plan.StepID != node.ID || plan.Acceptance == nil || !reflect.DeepEqual(*plan.Acceptance, *definition.Verification) || subject == "" || plan.SubjectVersion != subject {
		return false
	}
	calls, e := plan.calls()
	return e == nil && len(calls) == 0
}

// Old Program history can contain fixed exec/reconciliation but no model or
// dynamic tool call. Existing exact approval/reconcile gates remain authoritative.
func legacyMCPProgramHistoryFixed(events []domain.Event) bool {
	for _, event := range events {
		switch event.Type {
		case domain.EventModelRequestStarted, domain.EventModelResponseFinished, domain.EventModelRequestFailed, domain.EventToolCallProposed:
			return false
		case domain.EventOperationStarted:
			var p struct {
				ToolName string `json:"tool_name"`
			}
			if json.Unmarshal(event.Payload, &p) != nil || p.ToolName != "exec_command" {
				return false
			}
		}
	}
	return true
}
