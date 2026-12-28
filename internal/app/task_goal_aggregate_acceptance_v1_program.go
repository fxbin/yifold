package app

import (
	"encoding/json"
	"path/filepath"
	"slices"

	verifyview "github.com/fxbin/yifold/internal/app/internal/verification"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

type GoalAggregateProgramCheckV1 struct {
	CheckID     string             `json:"check_id"`
	OperationID domain.OperationID `json:"operation_id"`
	Proposed    workflow.RunAnchor `json:"proposed"`
	Started     workflow.RunAnchor `json:"started"`
	Succeeded   workflow.RunAnchor `json:"succeeded"`
	ResultRef   contract.Ref       `json:"result_ref"`
}
type GoalAggregateProgramProofV1 struct {
	RunID                domain.RunID                  `json:"run_id"`
	VerificationID       string                        `json:"verification_id"`
	WorkspaceObservation string                        `json:"workspace_observation"`
	CommandsFingerprint  string                        `json:"commands_fingerprint"`
	PlanRef              contract.Ref                  `json:"plan_ref"`
	EvidenceRef          contract.Ref                  `json:"evidence_ref"`
	VerificationStarted  workflow.RunAnchor            `json:"verification_started"`
	VerificationFinished workflow.RunAnchor            `json:"verification_finished"`
	Checks               []GoalAggregateProgramCheckV1 `json:"checks"`
}

func goalAggregateAnchorV1(e domain.Event) workflow.RunAnchor {
	return workflow.RunAnchor{Sequence: e.Seq, EventHash: e.EventHash}
}

// The existing generic verifier permits successful human reconciliation.
// Parent aggregation intentionally requires direct actual exit receipts for
// every frozen command, including checks not named by the integration child.
func goalAggregateProgramV1(scope TaskScope, hash string, child TaskView, p goalAggregateProgramRunV1, required []string, current bool) (GoalAggregateProgramProofV1, error) {
	var zero GoalAggregateProgramProofV1
	run, events := p.run, p.events
	if run.State != domain.RunCompleted || run.LastMutationSeq != 0 || !run.VerificationSucceeded || run.LastVerificationSeq < 2 ||
		run.LastVerificationSeq >= uint64(len(events)) || child.Workflow.Verification == nil || run.ID != child.Workflow.Verification.ProgramRunID ||
		len(required) == 0 {
		return zero, ErrTaskUnverified
	}
	subject, ok := child.Workflow.Verification.Scope.Object(workflowReviewCoverageID)
	observation, e := workflowObservedRunVersion(run, events)
	if e != nil || !ok || observation != subject.Version || !contract.ValidEvidenceDigest(observation) {
		return zero, ErrTaskUnverified
	}
	finishEvent := events[run.LastVerificationSeq-1]
	var finish domain.VerificationFinishedPayload
	if finishEvent.Type != domain.EventVerificationFinished || finishEvent.TurnID == nil || json.Unmarshal(finishEvent.Payload, &finish) != nil ||
		!finish.OK || finish.VerificationID == "" || finish.VerifiedMutationSeq == nil || *finish.VerifiedMutationSeq != 0 || finish.WorkspaceObservation != observation {
		return zero, ErrTaskUnverified
	}
	start, ok := verifyview.FindStart(events, int(run.LastVerificationSeq-1), *finishEvent.TurnID, finish.VerificationID)
	if !ok || start.LastMutationSeq != 0 || start.PlanRef == nil || start.WorkspaceObservation != observation {
		return zero, ErrTaskUnverified
	}
	a := artifact.Store{Root: manifestArtifactRoot(scope.StateDir, hash)}
	raw, e := workflowReadProgramReceipt(&a, *start.PlanRef)
	var plan contract.VerificationPlanSpec
	if e != nil || json.Unmarshal(raw, &plan) != nil || plan.Acceptance == nil || plan.Acceptance.Validate() != nil ||
		plan.Acceptance.Digest != child.Definition.AcceptanceDigest || len(plan.Commands) == 0 || len(plan.Commands) > 64 ||
		!contract.VerificationCommandsSucceeded(events, contract.VerificationEvidenceSpec{Plan: raw, Commands: len(plan.Commands), Fingerprint: start.CommandsFingerprint,
			ConfigFingerprint: run.ConfigFingerprint, FinishedSeq: run.LastVerificationSeq, LastMutationSeq: 0}) {
		return zero, ErrTaskUnverified
	}
	if current {
		configured, e := verificationCommands(scope.Config.Verification)
		if e != nil || len(configured) != len(plan.Commands) {
			return zero, ErrConfigDrift
		}
		for i, c := range configured {
			if c.ID != plan.Commands[i].ID || !workflowReceiptJSONEqual(c.Arguments, plan.Commands[i].Arguments) {
				return zero, ErrConfigDrift
			}
		}
	}
	acceptance, _, e := child.Definition.Contract()
	if e != nil {
		return zero, e
	}
	evidence, e := acceptanceEvidenceFromRun(events, run.LastVerificationSeq, scope.StateDir, hash, acceptance)
	var evidenceRef contract.Ref
	if e != nil || evidence == nil || json.Unmarshal(finish.EvidenceRef, &evidenceRef) != nil {
		return zero, ErrTaskUnverified
	}
	evidenceRef.TruncatedPreview = ""
	planRef := *start.PlanRef
	planRef.TruncatedPreview = ""
	proof := GoalAggregateProgramProofV1{RunID: run.ID, VerificationID: finish.VerificationID, WorkspaceObservation: observation,
		CommandsFingerprint: start.CommandsFingerprint, PlanRef: planRef, EvidenceRef: evidenceRef,
		VerificationFinished: goalAggregateAnchorV1(finishEvent), Checks: make([]GoalAggregateProgramCheckV1, 0, len(plan.Commands))}
	seen := map[string]bool{}
	for _, c := range plan.Commands {
		if !contract.ValidAcceptanceIdentifier(c.ID) || seen[c.ID] {
			return zero, ErrTaskUnverified
		}
		seen[c.ID] = true
	}
	for _, id := range required {
		if !seen[id] {
			return zero, ErrTaskUnverified
		}
	}
	ops := map[domain.OperationID]int{}
	starts, finishes := 0, 0
	for _, ev := range events {
		switch ev.Type {
		case domain.EventVerificationStarted:
			starts++
			if starts != 1 || ev.TurnID == nil || *ev.TurnID != *finishEvent.TurnID {
				return zero, ErrTaskUnverified
			}
			proof.VerificationStarted = goalAggregateAnchorV1(ev)
		case domain.EventVerificationFinished:
			finishes++
			if finishes != 1 || ev.Seq != finishEvent.Seq {
				return zero, ErrTaskUnverified
			}
		case domain.EventModelRequestStarted, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
			return zero, ErrTaskUnverified
		case domain.EventVerificationCommandProposed:
			i := len(proof.Checks)
			if ev.OperationID == nil || i >= len(plan.Commands) || starts != 1 || finishes != 0 {
				return zero, ErrTaskUnverified
			}
			if _, exists := ops[*ev.OperationID]; exists {
				return zero, ErrTaskUnverified
			}
			ops[*ev.OperationID] = i
			proof.Checks = append(proof.Checks, GoalAggregateProgramCheckV1{CheckID: plan.Commands[i].ID, OperationID: *ev.OperationID, Proposed: goalAggregateAnchorV1(ev)})
		case domain.EventOperationStarted, domain.EventOperationSucceeded:
			if ev.OperationID == nil || finishes != 0 {
				return zero, ErrTaskUnverified
			}
			i, ok := ops[*ev.OperationID]
			if !ok {
				return zero, ErrTaskUnverified
			}
			c := &proof.Checks[i]
			if ev.Type == domain.EventOperationStarted {
				if c.Started.Sequence != 0 {
					return zero, ErrTaskUnverified
				}
				c.Started = goalAggregateAnchorV1(ev)
				continue
			}
			if c.Started.Sequence == 0 || c.Succeeded.Sequence != 0 {
				return zero, ErrTaskUnverified
			}
			ref, e := goalAggregateSuccessfulProgramReceiptV1(&a, ev, plan.Commands[i])
			if e != nil {
				return zero, e
			}
			c.Succeeded = goalAggregateAnchorV1(ev)
			c.ResultRef = ref
		}
	}
	if starts != 1 || finishes != 1 || len(proof.Checks) != len(plan.Commands) {
		return zero, ErrTaskUnverified
	}
	for _, c := range proof.Checks {
		if c.Succeeded.Sequence == 0 {
			return zero, ErrTaskUnverified
		}
	}
	return proof, nil
}

func goalAggregateSuccessfulProgramReceiptV1(a *artifact.Store, event domain.Event, check contract.VerificationCommandSpec) (contract.Ref, error) {
	var zero contract.Ref
	var op struct {
		ToolName  string          `json:"tool_name"`
		Result    json.RawMessage `json:"result"`
		ResultRef *contract.Ref   `json:"result_ref"`
	}
	var result contract.ToolResult
	var exit struct {
		Argv         []string          `json:"argv"`
		CWD          string            `json:"cwd"`
		ExitCode     *int              `json:"exit_code"`
		Backend      tools.ExecBackend `json:"backend"`
		Signal       string            `json:"signal"`
		Stderr       string            `json:"stderr"`
		OutputCapped bool              `json:"output_capped"`
	}
	arguments, e := contract.ParseExecArguments(check.Arguments)
	if e != nil || event.Type != domain.EventOperationSucceeded || json.Unmarshal(event.Payload, &op) != nil || op.ToolName != "exec_command" || op.ResultRef == nil ||
		json.Unmarshal(op.Result, &result) != nil || !result.OK || result.Code != "ok" || result.Truncated ||
		json.Unmarshal(result.Data, &exit) != nil || exit.ExitCode == nil || *exit.ExitCode != 0 || exit.Signal != "" || exit.OutputCapped ||
		!workflowCheckReachedExit(exit.Backend, exit.Stderr) || !slices.Equal(exit.Argv, arguments.Argv) || exit.CWD != filepath.ToSlash(arguments.CWD) {
		return zero, ErrTaskUnverified
	}
	content, e := workflowReadProgramReceipt(a, *op.ResultRef)
	if e != nil || !workflowReceiptJSONEqual(content, op.Result) {
		return zero, ErrStateCorrupt
	}
	ref := *op.ResultRef
	ref.TruncatedPreview = ""
	return ref, nil
}
