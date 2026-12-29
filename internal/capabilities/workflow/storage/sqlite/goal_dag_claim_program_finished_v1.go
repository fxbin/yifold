package sqlite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// ErrGoalDAGClaimProgramFinishedUnconfirmedV1 means the original seq5 may
// be committed, and the caller must inspect the exact original, never repeat.
var ErrGoalDAGClaimProgramFinishedUnconfirmedV1 = errors.New("goal DAG Program finish commit/readback unconfirmed; do not retry")

// GoalDAGProgramFinishedEvidenceV1 contains bytes independently read from the
// original pinned physical Run Journal and content-addressed artifacts by App.
// The storage writer replays/verifies them but cannot authenticate those files
// from supplied copies. No token or execution/review/accept authority is here.
type GoalDAGProgramFinishedEvidenceV1 struct {
	WorkerEvents, ProgramEvents                                                                                                           []domain.Event
	WorkerOutput, ProgramPlan, FrozenProgramConfig, PriorWorkerCard, VerificationPlan, OperationResult, AcceptanceEvidence, ProgramOutput []byte
	AskSequence                                                                                                                           uint64
	AskEventHash                                                                                                                          string
	OperationID                                                                                                                           domain.OperationID
	Fingerprint                                                                                                                           string
}

func dagProgramArtifactMatchesV1(ref *contract.Ref, raw []byte, media string, limit int) bool {
	return ref != nil && len(raw) > 0 && len(raw) <= limit && ref.MediaType == media && ref.Bytes == int64(len(raw)) && ref.SHA256 == fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

// Program-only report is the existing native report wire shape, limited to
// facts that can be derived with shared contract primitives. Review stays
// pending and evaluation unknown (no accepted task or invented findings).
func dagProgramOnlyOutputV1(workerID domain.RunID, run domain.RunProjection, acceptance contract.AcceptanceContract, subject string, evidence contract.AcceptanceEvidence, evidenceRef contract.Ref) ([]byte, error) {
	criteria := make([]string, 0, len(acceptance.Criteria))
	for _, c := range acceptance.Criteria {
		criteria = append(criteria, c.ID)
	}
	scope, e := contract.NewVerificationScope(acceptance, []contract.VerificationObject{{ID: "program", Kind: "program", Version: subject, Criteria: criteria, Ruleset: "acceptance-commands", RulesetVersion: "v1"}, {ID: "review", Kind: "review", Version: subject, Criteria: criteria, Ruleset: "independent-review", RulesetVersion: "v1"}})
	if e != nil {
		return nil, e
	}
	manifest, e := contract.NewCoverageManifest(scope)
	if e != nil {
		return nil, e
	}
	evidenceRef.TruncatedPreview = ""
	coverage, e := manifest.ApplyBound(scope, []contract.CoverageUpdate{{ObjectID: "program", Status: contract.CoveragePending}, {ObjectID: "program", Status: contract.CoverageRunning}, {ObjectID: "program", Status: contract.CoverageCompleted, EvidenceRef: &evidenceRef, SubjectVersion: subject, VerifierID: string(run.ID), RulesetVersion: "v1"}, {ObjectID: "review", Status: contract.CoveragePending}})
	if e != nil {
		return nil, e
	}
	summary, e := coverage.Summary(scope)
	if e != nil {
		return nil, e
	}
	evaluation, e := contract.EvaluateAcceptanceVerdict(contract.EvaluationInput{Acceptance: acceptance, Coverage: summary, Evidence: &evidence})
	if e != nil || summary.Complete || evaluation.Verdict != contract.VerdictUnknown {
		return nil, errors.Join(workflow.ErrConflict, e)
	}
	type findings struct {
		Confirmed    []contract.Finding `json:"confirmed"`
		Inconclusive []contract.Finding `json:"inconclusive"`
		Rejected     []contract.Finding `json:"rejected"`
		BlockingIDs  []string           `json:"blocking_ids"`
	}
	type report struct {
		WorkerRunID  domain.RunID                  `json:"worker_run_id"`
		ProgramRunID domain.RunID                  `json:"program_run_id"`
		Scope        contract.VerificationScope    `json:"scope"`
		Coverage     contract.CoverageManifest     `json:"coverage"`
		Findings     findings                      `json:"findings"`
		Evaluation   contract.AcceptanceEvaluation `json:"evaluation"`
	}
	response := run.LastAssistantMessage
	if len(response) > 32*1024 {
		response = strings.ToValidUTF8(response[:32*1024], "")
	}
	return contract.EncodeRedactedJSON(struct {
		RunID        domain.RunID `json:"run_id"`
		Response     string       `json:"response"`
		Truncated    bool         `json:"truncated,omitempty"`
		Verification report       `json:"verification"`
	}{run.ID, response, response != run.LastAssistantMessage, report{workerID, run.ID, scope, coverage, findings{BlockingIDs: slices.Clone(evaluation.BlockingFindings)}, evaluation}})
}

func verifyGoalDAGProgramTerminalProofV1(original []workflow.Event, projected *workflow.Snapshot, event workflow.Event, definitionJSON []byte, proof GoalDAGProgramFinishedEvidenceV1) error {
	if len(original) != 4 || projected == nil || projected.GoalDAGClaimIntent == nil || len(proof.ProgramEvents) != 14 || len(proof.WorkerEvents) == 0 || len(proof.WorkerEvents) > 65536 || len(proof.ProgramOutput) == 0 || len(proof.ProgramOutput) > 256*1024 {
		return workflow.ErrConflict
	}
	if e := workflow.ValidateGoalDAGClaimDefinitionV1(original[0], definitionJSON); e != nil {
		return e
	}
	if e := verifyGoalDAGWorkerFinishedRunV1(original[2], projected, definitionJSON, proof.WorkerEvents, proof.WorkerOutput); e != nil {
		return e
	}
	if e := verifyGoalDAGProgramPlanV1(original[3], definitionJSON, proof.WorkerEvents, proof.ProgramPlan); e != nil {
		return e
	}
	var def workflow.Definition
	var start workflow.StepStartedPayload
	var script goalDAGProgramPlanEnvelopeV1
	if json.Unmarshal(definitionJSON, &def) != nil || def.Verification == nil || json.Unmarshal(original[3].Payload, &start) != nil || json.Unmarshal(proof.ProgramPlan, &script) != nil {
		return workflow.ErrConflict
	}
	var frozen contract.FrozenRunConfig
	var commandPlan contract.VerificationPlanSpec
	m := projected.GoalDAGClaimIntent
	events := proof.ProgramEvents
	first, last := events[0], events[len(events)-1]
	types := []domain.EventType{domain.EventRunCreated, domain.EventRunStarted, domain.EventTurnOpened, domain.EventVerificationStarted, domain.EventVerificationCommandProposed, domain.EventPolicyDecided, domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventPolicyDecided, domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventVerificationFinished, domain.EventTurnClosed, domain.EventRunCompleted}
	for i, e := range events {
		if e.Type != types[i] || len(e.Payload) > 2<<20 || e.RunID != domain.RunID(start.RunID) || e.WorkspaceHash != event.WorkspaceHash || e.OccurredAt.IsZero() || e.OccurredAt.Location() != time.UTC || (i > 0 && e.OccurredAt.Before(events[i-1].OccurredAt)) {
			return workflow.ErrConflict
		}
	}
	if first.OccurredAt.Before(original[3].OccurredAt) || event.OccurredAt.Before(last.OccurredAt) || first.EventID != start.CreationEventID || proof.AskSequence != events[6].Seq || proof.AskEventHash != events[6].EventHash || proof.OperationID == "" || !contract.ValidEvidenceDigest(proof.Fingerprint) {
		return workflow.ErrConflict
	}
	if events[2].TurnID == nil {
		return workflow.ErrConflict
	}
	turn := *events[2].TurnID
	for _, e := range events[2:13] {
		if e.TurnID == nil || *e.TurnID != turn {
			return workflow.ErrConflict
		}
	}
	for _, e := range events[4:11] {
		if e.OperationID == nil || *e.OperationID != proof.OperationID {
			return workflow.ErrConflict
		}
	}
	worker, e := domain.Replay(proof.WorkerEvents)
	if e != nil {
		return e
	}
	run, e := domain.Replay(events)
	if e != nil || run.ID != domain.RunID(start.RunID) || run.WorkspaceHash != event.WorkspaceHash || run.Workspace != worker.Workspace || run.SessionID != projected.SessionID || run.PrevRunID != domain.RunID(m.WorkerRunID) || run.ParentRunID != "" || run.ForkSource != nil || len(run.Children) != 0 || run.ConfigFingerprint != start.ConfigFingerprint || run.State != domain.RunCompleted || !run.VerificationSucceeded || run.LastMutationSeq != 0 || run.LastVerificationSeq != events[11].Seq || run.WorkspaceObservation != script.SubjectVersion || run.PendingApproval != nil || run.PendingOperation != nil || run.CurrentTurn != nil {
		return errors.Join(workflow.ErrConflict, e)
	}
	var created struct {
		domain.RunCreatedPayload
		WorkflowMaxModelRequests uint64 `json:"workflow_max_model_requests"`
	}
	// Separate explicit tags because embedded payload uses snake_case on wire.
	var refs struct {
		TaskRef   *contract.Ref `json:"task_ref"`
		ConfigRef *contract.Ref `json:"config_ref"`
	}
	if json.Unmarshal(first.Payload, &created) != nil || json.Unmarshal(first.Payload, &refs) != nil || created.Task != "工作流固定命令：program" || created.WorkflowMaxModelRequests != 0 || !dagProgramArtifactMatchesV1(refs.TaskRef, proof.ProgramPlan, "application/vnd.yifold.goal-dag-program-plan-v1+json", 1<<20) || refs.TaskRef.SHA256 != start.Input.SHA || !dagProgramArtifactMatchesV1(refs.ConfigRef, proof.FrozenProgramConfig, "application/json", 1<<20) {
		return workflow.ErrConflict
	}
	var prior contract.Ref
	if json.Unmarshal(created.PriorContextRef, &prior) != nil || !dagProgramArtifactMatchesV1(&prior, proof.PriorWorkerCard, "text/plain", 256*1024) {
		return workflow.ErrConflict
	}
	if contract.ValidateFrozenRunConfig(events, proof.FrozenProgramConfig) != nil || json.Unmarshal(proof.FrozenProgramConfig, &frozen) != nil || frozen.Projection.Preset != "coding" || frozen.Projection.Policy.Exec != "ask" || frozen.Projection.Verification.Commands != 1 {
		return workflow.ErrConflict
	}
	var vs struct {
		VerificationID       string        `json:"verification_id"`
		LastMutationSeq      uint64        `json:"last_mutation_seq"`
		PlanRef              *contract.Ref `json:"plan_ref"`
		CommandsFingerprint  string        `json:"commands_fingerprint"`
		WorkspaceObservation string        `json:"workspace_observation"`
	}
	var proposal struct {
		VerificationID string          `json:"verification_id"`
		CommandIndex   int             `json:"command_index"`
		PlanRef        *contract.Ref   `json:"plan_ref"`
		Arguments      json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(events[3].Payload, &vs) != nil || json.Unmarshal(events[4].Payload, &proposal) != nil || vs.VerificationID == "" || vs.LastMutationSeq != 0 || vs.WorkspaceObservation != script.SubjectVersion || proposal.VerificationID != vs.VerificationID || proposal.CommandIndex != 0 || !dagProgramArtifactMatchesV1(vs.PlanRef, proof.VerificationPlan, "application/json", 1<<20) || proposal.PlanRef == nil || !(*proposal.PlanRef == *vs.PlanRef) || json.Unmarshal(proof.VerificationPlan, &commandPlan) != nil || commandPlan.Version != contract.VerificationPlanVersion || commandPlan.ConfigFingerprint != run.ConfigFingerprint || commandPlan.VerificationID != vs.VerificationID || commandPlan.LastMutationSeq != 0 || len(commandPlan.Commands) != 1 || commandPlan.Acceptance == nil || !equalProgramAcceptanceV1(*commandPlan.Acceptance, *def.Verification) {
		return workflow.ErrConflict
	}
	fp, e := contract.FingerprintVerificationCommands(commandPlan.Commands)
	if e != nil || fp != commandPlan.CommandsFingerprint || fp != vs.CommandsFingerprint || fp != frozen.Projection.Verification.Fingerprint {
		return errors.Join(workflow.ErrConflict, e)
	}
	var askPolicy, allowed struct {
		Effect      string `json:"effect"`
		Rule        string `json:"rule"`
		Fingerprint string `json:"fingerprint"`
	}
	var ask struct {
		Fingerprint string `json:"fingerprint"`
	}
	var grant struct {
		Fingerprint string                      `json:"fingerprint"`
		Actor       string                      `json:"actor"`
		Credit      *domain.ApprovalWaitGrantV1 `json:"approval_wait_credit_v1"`
	}
	if json.Unmarshal(events[5].Payload, &askPolicy) != nil || json.Unmarshal(events[6].Payload, &ask) != nil || json.Unmarshal(events[7].Payload, &grant) != nil || json.Unmarshal(events[8].Payload, &allowed) != nil || askPolicy.Effect != "ask" || askPolicy.Fingerprint != proof.Fingerprint || ask.Fingerprint != proof.Fingerprint || grant.Fingerprint != proof.Fingerprint || grant.Actor != "" || allowed.Effect != "allow" || allowed.Rule != "approved_once" || allowed.Fingerprint != proof.Fingerprint {
		return workflow.ErrConflict
	}
	if def.ApprovalWaitSeconds == 0 {
		if grant.Credit != nil {
			return workflow.ErrConflict
		}
	} else if grant.Credit == nil || grant.Credit.Validate() != nil || grant.Credit.AskSequence != events[6].Seq || grant.Credit.AskEventHash != events[6].EventHash || grant.Credit.CutoffAt.Before(events[6].OccurredAt) || grant.Credit.CutoffAt.After(events[7].OccurredAt) || grant.Credit.CutoffAt.Sub(events[6].OccurredAt) > time.Duration(def.ApprovalWaitSeconds)*time.Second {
		return workflow.ErrConflict
	}
	normalized, ne := canonicaljson.NormalizeObjectMembers(events[7].Payload)
	expectedGrant, ge := canonicaljson.Marshal(struct {
		Version     uint32                      `json:"payload_version"`
		Fingerprint string                      `json:"fingerprint"`
		Actor       string                      `json:"actor,omitempty"`
		Credit      *domain.ApprovalWaitGrantV1 `json:"approval_wait_credit_v1,omitempty"`
	}{1, grant.Fingerprint, grant.Actor, grant.Credit})
	if ne != nil || ge != nil || !bytes.Equal(normalized, expectedGrant) {
		return errors.Join(workflow.ErrConflict, errors.New("noncanonical original approval grant"), ne, ge)
	}
	var opStart struct {
		ToolName        string `json:"tool_name"`
		SideEffectClass string `json:"side_effect_class"`
		MutationBarrier bool   `json:"mutation_barrier"`
	}
	var opResult struct {
		ToolName           string              `json:"tool_name"`
		Result             contract.ToolResult `json:"result"`
		ResultRef          *contract.Ref       `json:"result_ref"`
		ResultStorageError string              `json:"result_storage_error"`
	}
	if json.Unmarshal(events[9].Payload, &opStart) != nil || opStart.ToolName != "exec_command" || opStart.SideEffectClass != "process" || opStart.MutationBarrier || json.Unmarshal(events[10].Payload, &opResult) != nil || opResult.ToolName != "exec_command" || !opResult.Result.OK || opResult.Result.Code != "ok" || opResult.Result.Truncated || opResult.ResultStorageError != "" || !dagProgramArtifactMatchesV1(opResult.ResultRef, proof.OperationResult, "application/json", 2<<20) {
		return workflow.ErrConflict
	}
	expectedResult, e := contract.EncodeRedactedJSON(opResult.Result)
	if e != nil || !bytes.Equal(expectedResult, proof.OperationResult) {
		return errors.Join(workflow.ErrConflict, e)
	}
	var args struct {
		Argv []string `json:"argv"`
		CWD  string   `json:"cwd"`
	}
	var result struct {
		Argv         []string `json:"argv"`
		CWD          string   `json:"cwd"`
		ExitCode     *int     `json:"exit_code"`
		Backend      string   `json:"backend"`
		Signal       string   `json:"signal"`
		DurationMS   *int64   `json:"duration_ms"`
		OutputCapped *bool    `json:"output_capped"`
	}
	if json.Unmarshal(commandPlan.Commands[0].Arguments, &args) != nil || json.Unmarshal(opResult.Result.Data, &result) != nil || len(args.Argv) == 0 || !slices.Equal(args.Argv, result.Argv) || result.ExitCode == nil || *result.ExitCode != 0 || result.Signal != "" || result.DurationMS == nil || *result.DurationMS < 0 || result.OutputCapped == nil || *result.OutputCapped || (result.Backend != "host" && result.Backend != "host+seatbelt" && result.Backend != "docker") {
		return workflow.ErrConflict
	}
	if args.CWD == "" {
		args.CWD = "."
	}
	if args.CWD != result.CWD {
		return workflow.ErrConflict
	}
	var finish domain.VerificationFinishedPayload
	var evidenceRef contract.Ref
	if json.Unmarshal(events[11].Payload, &finish) != nil || !finish.OK || finish.VerificationID != vs.VerificationID || finish.WorkspaceObservation != script.SubjectVersion || finish.VerifiedMutationSeq == nil || *finish.VerifiedMutationSeq != 0 || json.Unmarshal(finish.EvidenceRef, &evidenceRef) != nil || !dagProgramArtifactMatchesV1(&evidenceRef, proof.AcceptanceEvidence, "application/json", 1<<20) {
		return workflow.ErrConflict
	}
	resultProof, e := contract.ResultFromRun(events, run, contract.FreeformTaskSpec(run.Task), proof.FrozenProgramConfig, proof.VerificationPlan)
	if e != nil || !resultProof.Evidence.Trusted || resultProof.Metrics.ToolCalls != 1 {
		return errors.Join(workflow.ErrConflict, e)
	}
	var evidence contract.AcceptanceEvidence
	if json.Unmarshal(proof.AcceptanceEvidence, &evidence) != nil || evidence.Satisfies(*def.Verification, event.WorkspaceHash, script.SubjectVersion) != nil {
		return workflow.ErrConflict
	}
	criteria, coverage, conclusion := contract.EvaluateAcceptance(*def.Verification, []contract.AcceptanceCheckResult{{CheckID: commandPlan.Commands[0].ID, Executed: true, Passed: true}})
	wantEvidence := contract.AcceptanceEvidence{Version: contract.AcceptanceEvidenceVersion, RunID: string(run.ID), AcceptanceDigest: def.Verification.Digest, Subject: contract.EvidenceSubject{Kind: contract.EvidenceKindWorkspace, ID: event.WorkspaceHash, Version: script.SubjectVersion}, Producer: contract.EvidenceProducer{Kind: contract.EvidenceProducerEngine, ID: contract.EvidenceProducerID}, Source: contract.EvidenceSource{VerificationID: vs.VerificationID, PlanRef: vs.PlanRef, CommandsFingerprint: fp}, Criteria: criteria, Coverage: coverage, Conclusion: conclusion}
	expectedEvidence, e := contract.EncodeRedactedJSON(wantEvidence)
	if e != nil || !bytes.Equal(expectedEvidence, proof.AcceptanceEvidence) {
		return errors.Join(workflow.ErrConflict, e)
	}
	expectedOutput, e := dagProgramOnlyOutputV1(worker.ID, run, *def.Verification, script.SubjectVersion, evidence, evidenceRef)
	if e != nil || !bytes.Equal(expectedOutput, proof.ProgramOutput) {
		return errors.Join(workflow.ErrConflict, e)
	}
	var finished workflow.StepFinishedPayload
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(proof.ProgramOutput))
	if json.Unmarshal(event.Payload, &finished) != nil || finished.Terminal == nil || finished.Terminal.Sequence != last.Seq || finished.Terminal.EventHash != last.EventHash || finished.Output.Ref != digest || finished.Output.SHA != digest {
		return workflow.ErrConflict
	}
	return nil
}

func equalProgramAcceptanceV1(a, b contract.AcceptanceContract) bool {
	x, e := contract.EncodeRedactedJSON(a)
	y, f := contract.EncodeRedactedJSON(b)
	return e == nil && f == nil && bytes.Equal(x, y)
}

func verifyGoalDAGProgramFinishedCandidateTxV1(ctx context.Context, tx *sql.Tx, event workflow.Event, head ColdWorkflowHeadV1, definitionJSON []byte, proof GoalDAGProgramFinishedEvidenceV1) error {
	if e := verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return e
	}
	var foreign int
	if e := tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? LIMIT 1`, event.WorkspaceHash).Scan(&foreign); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, e)
	}
	var count, blobs int
	if e := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN typeof(payload_json)='blob' AND length(payload_json) BETWEEN 1 AND ? THEN 1 ELSE 0 END),0) FROM workflow_events WHERE workflow_id=?`, workflow.MaxGoalDAGClaimIntentPayloadBytesV1, event.WorkflowID).Scan(&count, &blobs); e != nil || count != 4 || blobs != 4 {
		return errors.Join(workflow.ErrConflict, e)
	}
	original, e := loadTaskParallelEventsV2(ctx, tx, event.WorkflowID)
	if e != nil || len(original) != 4 || original[3].Seq != head.Sequence || original[3].EventHash != head.EventHash {
		return errors.Join(workflow.ErrConflict, e)
	}
	m, e := validateGoalDAGOwnerMarkerV1(ctx, tx, original, event.WorkflowID, event.WorkspaceHash)
	if e != nil {
		return e
	}
	projected, e := workflow.Project(original)
	if e != nil || projected == nil {
		return errors.Join(workflow.ErrConflict, e)
	}
	after, e := workflow.Project(append(append([]workflow.Event{}, original...), event))
	if e != nil || after == nil || after.LastSeq != 5 || after.Finished {
		return errors.Join(workflow.ErrConflict, e)
	}
	if e = verifyGoalDAGProgramTerminalProofV1(original, projected, event, definitionJSON, proof); e != nil {
		return e
	}
	var program workflow.StepStartedPayload
	if json.Unmarshal(original[3].Payload, &program) != nil {
		return workflow.ErrConflict
	}
	return verifyGoalDAGProgramFinishedOwnersTxV1(ctx, tx, event.WorkspaceHash, event.WorkflowID, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID, domain.RunID(program.RunID), program.CreationEventID)
}

func verifyGoalDAGProgramFinishedOwnersTxV1(ctx context.Context, tx *sql.Tx, workspace string, id workflow.ID, workerRun domain.RunID, workerCreation string, programRun domain.RunID, programCreation string) error {
	for _, q := range []struct {
		run      domain.RunID
		creation string
	}{{run: workerRun}, {creation: workerCreation}, {run: programRun}, {creation: programCreation}} {
		owners, e := taskParallelOwnerIDsV2(ctx, tx, workspace, q.run, q.creation, true)
		if e != nil || len(owners) != 1 || owners[0] != id {
			return errors.Join(workflow.ErrConflict, e)
		}
	}
	return nil
}

// RequireColdGoalDAGProgramFinishedReservationV1 proves only the exact original
// successful seq5 and all four current identities. The seq4 approval proof is
// not reusable after settlement; no command or Reviewer start is authorized.
func RequireColdGoalDAGProgramFinishedReservationV1(ctx context.Context, path string, expected os.FileInfo, workspace string, id workflow.ID, head ColdWorkflowHeadV1, workerRun domain.RunID, workerCreation string, programRun domain.RunID, programCreation string) (err error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || workspace == "" || !workflow.IsGoalDAGClaimWorkflowIDV1(id) || head.Sequence != 5 || !validColdWorkflowHeadV1(head) || workerRun == "" || programRun == "" || workerRun == programRun || workerCreation == "" || programCreation == "" || workerCreation == programCreation {
		return workflow.ErrConflict
	}
	before, e := observeColdWorkflowFilesV1(path)
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) {
		return errors.Join(workflow.ErrConflict, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		closeErr := db.Close()
		after, e := observeColdWorkflowFilesV1(path)
		if closeErr != nil || e != nil || !before.same(after) || ctx.Err() != nil {
			err = errors.Join(err, workflow.ErrConflict, closeErr, e, ctx.Err())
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
	var foreign int
	if e = tx.QueryRowContext(ctx, `SELECT 1 FROM workflow_events WHERE workspace_hash<>? LIMIT 1`, workspace).Scan(&foreign); !errors.Is(e, sql.ErrNoRows) {
		return errors.Join(workflow.ErrConflict, e)
	}
	events, e := loadTaskParallelEventsV2(ctx, tx, id)
	if e != nil || len(events) != 5 || events[4].EventHash != head.EventHash {
		return errors.Join(workflow.ErrConflict, e)
	}
	m, e := validateGoalDAGOwnerMarkerV1(ctx, tx, events, id, workspace)
	if e != nil || m.WorkerRunID != string(workerRun) || m.WorkerCreationEventID != workerCreation {
		return errors.Join(workflow.ErrConflict, e)
	}
	var p workflow.StepStartedPayload
	if json.Unmarshal(events[3].Payload, &p) != nil || p.RunID != string(programRun) || p.CreationEventID != programCreation {
		return workflow.ErrConflict
	}
	if e = verifyGoalDAGProgramFinishedOwnersTxV1(ctx, tx, workspace, id, workerRun, workerCreation, programRun, programCreation); e != nil {
		return e
	}
	return tx.Rollback()
}

// AppendGoalDAGClaimProgramFinishedV1 appends only the original Program
// successful result. The caller must independently read the actual pinned original
// Run journal, artifacts, and attached Task under its locks. Supplied event bytes
// are replayed here; this helper cannot authenticate their physical source.
// No Program execution, Reviewer dispatch, Run creation, retry, or Task acceptance is authorized.
func AppendGoalDAGClaimProgramFinishedV1(ctx context.Context, path string, expected os.FileInfo, head ColdWorkflowHeadV1, draft workflow.EventDraft, definitionJSON []byte, proof GoalDAGProgramFinishedEvidenceV1) (workflow.Event, error) {
	var zero workflow.Event
	if ctx == nil || ctx.Err() != nil || expected == nil || head.Sequence != 4 || !validColdWorkflowHeadV1(head) || draft.Type != workflow.EventStepFinished || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || !workflow.IsGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || len(draft.Payload) > workflow.MaxGoalDAGClaimIntentPayloadBytesV1 {
		return zero, workflow.ErrConflict
	}
	var finished workflow.StepFinishedPayload
	if json.Unmarshal(draft.Payload, &finished) != nil {
		return zero, workflow.ErrConflict
	}
	event, err := workflow.NewEvent(draft, 5, head.EventHash)
	if err != nil || event.SchemaVersion != workflow.SchemaVersion {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	before, err := observeColdWorkflowFilesV1(path)
	if err != nil || !sameColdWorkflowFileV1(before.database, expected) || before.wal != nil || before.shm != nil {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	// Strict schema preflight itself is immutable and cannot initialize sidecars.
	ro, err := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if err != nil {
		return zero, err
	}
	ro.SetMaxOpenConns(1)
	pre, err := ro.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, errors.Join(err, ro.Close())
	}
	err = verifyGoalDAGProgramFinishedCandidateTxV1(ctx, pre, event, head, definitionJSON, proof)
	err = errors.Join(err, pre.Rollback(), ro.Close())
	after, obsErr := observeColdWorkflowFilesV1(path)
	if err != nil || obsErr != nil || !before.same(after) {
		return zero, errors.Join(workflow.ErrConflict, err, obsErr)
	}
	// Use the original WAL database in rw (not rwc) and FULL synchronization;
	// no schema/DDL migration path, only exact successful Program settlement within one write transaction.
	db, err := sql.Open("sqlite", sqliteDSN(path, "mode=rw&_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"))
	if err != nil {
		return zero, err
	}
	db.SetMaxOpenConns(1)
	closed := false
	defer func() {
		if !closed {
			_ = db.Close()
		}
	}()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	current, e := taskParallelDecisionDeliveryFileV1(path, before.database)
	if e != nil || !sameColdWorkflowFileV1(current, before.database) || verifyGoalDAGWritePathV1(path, before) != nil {
		return zero, errors.Join(workflow.ErrConflict, e)
	}
	if err = verifyTaskParallelDecisionDeliveryDurabilityV1(ctx, tx); err != nil {
		return zero, err
	}
	if err = verifyGoalDAGProgramFinishedCandidateTxV1(ctx, tx, event, head, definitionJSON, proof); err != nil {
		return zero, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
	if err != nil {
		return zero, err
	}
	if err = verifyGoalDAGWritePathV1(path, before); err != nil {
		return zero, err
	}
	// Re-scan in the same transaction after the insert; a seq5 must not cause
	// either original Run/creation to disappear or acquire a second owner.
	if err = verifyGoalDAGProgramFinishedOwnersTxV1(ctx, tx, draft.WorkspaceHash, draft.WorkflowID, proof.WorkerEvents[0].RunID, proof.WorkerEvents[0].EventID, proof.ProgramEvents[0].RunID, proof.ProgramEvents[0].EventID); err != nil {
		return zero, errors.Join(errors.New("post-insert Program owner proof"), err)
	}
	if err = tx.Commit(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimProgramFinishedUnconfirmedV1, err)
	}
	if err = db.Close(); err != nil {
		return event, errors.Join(ErrGoalDAGClaimProgramFinishedUnconfirmedV1, err)
	}
	closed = true
	final, e := observeColdWorkflowFilesV1(path)
	if e != nil || !os.SameFile(before.database, final.database) || !os.SameFile(before.directory, final.directory) {
		return event, errors.Join(ErrGoalDAGClaimProgramFinishedUnconfirmedV1, e)
	}
	readback, e := ReadColdWorkflowChainV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, &ColdWorkflowHeadV1{Sequence: 5, EventHash: event.EventHash})
	if e != nil || len(readback.Events) != 5 || readback.Events[3].EventHash != head.EventHash || readback.Events[4].EventID != event.EventID || readback.Snapshot.GoalDAGClaimIntent == nil {
		return event, errors.Join(ErrGoalDAGClaimProgramFinishedUnconfirmedV1, e)
	}
	if e = RequireColdGoalDAGProgramFinishedReservationV1(ctx, path, final.database, event.WorkspaceHash, event.WorkflowID, ColdWorkflowHeadV1{Sequence: 5, EventHash: event.EventHash}, proof.WorkerEvents[0].RunID, proof.WorkerEvents[0].EventID, proof.ProgramEvents[0].RunID, proof.ProgramEvents[0].EventID); e != nil {
		return event, errors.Join(ErrGoalDAGClaimProgramFinishedUnconfirmedV1, e)
	}
	return event, nil
}
