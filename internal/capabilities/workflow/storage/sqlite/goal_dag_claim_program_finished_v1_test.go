package sqlite

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"path/filepath"
	"strings"

	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func TestGoalDAGProgramFinishedV1StrictDomainAndOwner(t *testing.T) {
	path, draft, definition, head, workerEvents, workerOutput, programPlan := programStartedFixtureV1(t)
	started, e := AppendGoalDAGClaimProgramStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, workerEvents, workerOutput, programPlan)
	if e != nil {
		t.Fatal(e)
	}
	chain, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 4, EventHash: started.EventHash})
	if e != nil {
		t.Fatal(e)
	}
	var p workflow.StepStartedPayload
	if e = json.Unmarshal(started.Payload, &p); e != nil {
		t.Fatal(e)
	}
	// Shape-only test does not claim execution or evidence. Storage-specific CAS
	// will independently verify actual proof; this tests strict domain/owner routing.
	payload := workflow.StepFinishedPayload{StepID: "program", Attempt: 1, State: workflow.StepSucceeded, Output: workflow.StepIO{Ref: dagMarkerDigestV1("1"), SHA: dagMarkerDigestV1("1"), Summary: "run " + p.RunID}, Terminal: &workflow.RunAnchor{Sequence: 14, EventHash: dagMarkerDigestV1("2")[7:]}}
	turn := draft
	turn.Type = workflow.EventStepFinished
	turn.OccurredAt = started.OccurredAt.Add(time.Second)
	turn.Payload, e = canonicaljson.Marshal(payload)
	if e != nil {
		t.Fatal(e)
	}
	finished, e := workflow.NewEvent(turn, 5, started.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	t.Run("failed_program_is_not_a_successful_settlement", func(t *testing.T) {
		wrong := payload
		wrong.State = workflow.StepFailed
		wrong.ErrorClass = "verification_failed"
		bad := turn
		bad.Payload, e = canonicaljson.Marshal(wrong)
		if e != nil {
			t.Fatal(e)
		}
		ev, e := workflow.NewEvent(bad, 5, started.EventHash)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = workflow.Project(append(chain.Events, ev)); e == nil {
			t.Fatal("generic failed Program shape was accepted for dedicated successful seq5")
		}
	})
	t.Run("owner_after_exact_seq5", func(t *testing.T) {
		// Insert exact canonical selected shape solely to expose previous scanner's
		// rejection of a fifth event. New CAS tests below must use actual proof.
		coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, finished.WorkflowID, finished.WorkspaceHash, finished.Seq, finished.EventID, finished.SchemaVersion, finished.OccurredAt.Format(time.RFC3339Nano), finished.Type, []byte(finished.Payload), finished.PrevHash, finished.EventHash)
		before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
		for _, id := range []domain.RunID{domain.RunID(chain.Snapshot.GoalDAGClaimIntent.WorkerRunID), domain.RunID(p.RunID)} {
			yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, id)
			if e != nil || !yes {
				t.Fatalf("exact seq5 did not preserve original owner: %v", e)
			}
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
			t.Fatal("cold owner read mutated scope")
		}
	})
}

// Real isolated SQLite and physical content-addressed fixture artifacts; Run
// chain is synthetic native-shaped evidence, not an actual process invocation.
func programFinishedFixtureV1(t *testing.T, mode string) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, GoalDAGProgramFinishedEvidenceV1) {
	t.Helper()
	return programFinishedFixtureV1WithPartition(t, mode, false)
}

func programFinishedFixtureV1WithPartition(t *testing.T, mode string, partitioned bool) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, GoalDAGProgramFinishedEvidenceV1) {
	t.Helper()
	return programFinishedFixtureV1WithMutation(t, mode, partitioned, false)
}

func programFinishedFixtureV1WithMutation(t *testing.T, mode string, partitioned, patched bool) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, GoalDAGProgramFinishedEvidenceV1) {
	t.Helper()
	path, draft, definition, head, workerEvents, workerOutput, programPlan := programStartedFixtureV1WithMutation(t, partitioned, patched)
	started, e := AppendGoalDAGClaimProgramStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, workerEvents, workerOutput, programPlan)
	if e != nil {
		t.Fatal(e)
	}
	head = ColdWorkflowHeadV1{Sequence: 4, EventHash: started.EventHash}
	chain, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
	if e != nil {
		t.Fatal(e)
	}
	var step workflow.StepStartedPayload
	var def workflow.Definition
	var script goalDAGProgramPlanEnvelopeV1
	if json.Unmarshal(started.Payload, &step) != nil || json.Unmarshal(definition, &def) != nil || json.Unmarshal(programPlan, &script) != nil {
		t.Fatal("synthetic source")
	}
	store := artifact.Store{Root: t.TempDir(), MaxBytes: 2 << 20}
	put := func(v any, media string) (contract.Ref, []byte) {
		t.Helper()
		raw, e := json.Marshal(v)
		if media == "text/plain" {
			raw = []byte(v.(string))
			e = nil
		}
		if e != nil {
			t.Fatal(e)
		}
		ref, e := store.Put(raw, media)
		if e != nil {
			t.Fatal(e)
		}
		body, e := store.OpenBounded(ref, 2<<20)
		if e != nil {
			t.Fatal(e)
		}
		return ref, body
	}
	planRef, planRaw := put(script, "application/json")
	planRef.MediaType = "application/vnd.yifold.goal-dag-program-plan-v1+json"
	if planRef.SHA256 != step.Input.SHA {
		t.Fatal("program fixture artifact drift")
	}
	cmd := contract.VerificationCommandSpec{ID: "check", Arguments: json.RawMessage(`{"argv":["/usr/bin/true"],"cwd":".","timeout_ms":5000,"max_output_bytes":1024}`)}
	fp, e := contract.FingerprintVerificationCommands([]contract.VerificationCommandSpec{cmd})
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := contract.NewFrozenRunConfig(step.ConfigFingerprint, contract.FrozenConfigProjection{ConfigVersion: 2, Preset: "coding", Profile: "default", Provider: contract.FrozenProviderProjection{Kind: contract.ProviderKindOpenAICompatible, BaseURL: "https://fixture.example.invalid/v1", Model: "synthetic", ID: contract.ProviderIDCustom, Admission: "optional"}, Policy: contract.PolicyIdentity{Write: "ask", Exec: "ask"}, Verification: contract.FrozenVerificationProjection{Commands: 1, Fingerprint: fp}})
	if e != nil {
		t.Fatal(e)
	}
	cfgRef, cfgRaw := put(cfg, "application/json")
	priorRef, priorRaw := put("Synthetic prior Worker card", "text/plain")
	verificationID := domain.NewID("verify")
	verification := contract.VerificationPlanSpec{Version: contract.VerificationPlanVersion, VerificationID: verificationID, ConfigFingerprint: step.ConfigFingerprint, CommandsFingerprint: fp, Commands: []contract.VerificationCommandSpec{cmd}, Acceptance: def.Verification}
	verificationRef, verificationRaw := put(verification, "application/json")
	exit := 0
	if mode == "false exit" {
		exit = 1
	}
	args := []string{"/usr/bin/true"}
	if mode == "wrong result argv" {
		args = []string{"/usr/bin/false"}
	}
	result := contract.ToolSuccess(map[string]any{"argv": args, "backend": "host", "cwd": ".", "exit_code": exit, "duration_ms": 1, "stdout": "", "stderr": "", "output_capped": false}, "synthetic native-shaped result", 0, "", false)
	if mode == "red completed" {
		result.OK = false
		result.Code = "nonzero_exit"
	}
	opRef, opRaw := put(result, "application/json")
	criteria, coverage, conclusion := contract.EvaluateAcceptance(*def.Verification, []contract.AcceptanceCheckResult{{CheckID: cmd.ID, Executed: true, Passed: true}})
	acceptance := contract.AcceptanceEvidence{Version: contract.AcceptanceEvidenceVersion, RunID: step.RunID, AcceptanceDigest: def.Verification.Digest, Subject: contract.EvidenceSubject{Kind: contract.EvidenceKindWorkspace, ID: draft.WorkspaceHash, Version: script.SubjectVersion}, Producer: contract.EvidenceProducer{Kind: contract.EvidenceProducerEngine, ID: contract.EvidenceProducerID}, Source: contract.EvidenceSource{VerificationID: verificationID, PlanRef: &verificationRef, CommandsFingerprint: fp}, Criteria: criteria, Coverage: coverage, Conclusion: conclusion}
	if mode == "wrong acceptance subject" {
		acceptance.Subject.Version = dagMarkerDigestV1("f")
	}
	acceptanceRef, acceptanceRaw := put(acceptance, "application/json")
	var events []domain.Event
	turn := domain.TurnID(domain.NewID("turn"))
	op := domain.OperationID(domain.NewID("op"))
	fingerprint := dagMarkerDigestV1("e")
	worker, e := domain.Replay(workerEvents)
	if e != nil {
		t.Fatal(e)
	}
	add := func(d domain.EventDraft) {
		t.Helper()
		d.RunID = domain.RunID(step.RunID)
		d.WorkspaceHash = draft.WorkspaceHash
		d.OccurredAt = started.OccurredAt.Add(time.Duration(len(events)+1) * time.Millisecond)
		prev := domain.GenesisHash
		if len(events) > 0 {
			prev = events[len(events)-1].EventHash
		}
		ev, e := domain.NewEvent(d, uint64(len(events)+1), prev)
		if e != nil {
			t.Fatal(e)
		}
		events = append(events, ev)
	}
	add(domain.EventDraft{Type: domain.EventRunCreated, EventID: step.CreationEventID, Payload: mustPayload(t, map[string]any{"task": "工作流固定命令：program", "workspace": worker.Workspace, "config_fingerprint": step.ConfigFingerprint, "session_id": chain.Snapshot.SessionID, "prev_run_id": string(worker.ID), "prior_context_ref": priorRef, "config_ref": cfgRef, "task_ref": planRef})})
	add(domain.EventDraft{Type: domain.EventRunStarted})
	add(domain.EventDraft{Type: domain.EventTurnOpened, TurnID: &turn, Payload: mustPayload(t, map[string]int{"turn": 1})})
	add(domain.EventDraft{Type: domain.EventVerificationStarted, TurnID: &turn, Payload: mustPayload(t, map[string]any{"verification_id": verificationID, "last_mutation_seq": 0, "plan_ref": verificationRef, "commands_fingerprint": fp, "workspace_observation": script.SubjectVersion})})
	add(domain.EventDraft{Type: domain.EventVerificationCommandProposed, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, map[string]any{"verification_id": verificationID, "command_index": 0, "plan_ref": verificationRef, "arguments": cmd.Arguments})})
	add(domain.EventDraft{Type: domain.EventPolicyDecided, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, map[string]string{"effect": "ask", "rule": "exec_ask", "fingerprint": fingerprint})})
	add(domain.EventDraft{Type: domain.EventApprovalRequested, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, map[string]string{"fingerprint": fingerprint, "summary": "synthetic original Ask"})})
	ask := events[len(events)-1]
	grant := map[string]any{"fingerprint": fingerprint}
	if mode == "unsolicited wait credit" {
		grant["approval_wait_credit_v1"] = domain.ApprovalWaitGrantV1{AskSequence: ask.Seq, AskEventHash: ask.EventHash, CutoffAt: ask.OccurredAt}
	}
	add(domain.EventDraft{Type: domain.EventApprovalGranted, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, grant)})
	add(domain.EventDraft{Type: domain.EventPolicyDecided, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, map[string]string{"effect": "allow", "rule": "approved_once", "fingerprint": fingerprint})})
	add(domain.EventDraft{Type: domain.EventOperationStarted, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, map[string]any{"tool_name": "exec_command", "side_effect_class": "process"})})
	terminalType := domain.EventOperationSucceeded
	if mode == "red completed" {
		terminalType = domain.EventOperationFailed
	}
	add(domain.EventDraft{Type: terminalType, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, map[string]any{"tool_name": "exec_command", "result": result, "result_ref": opRef})})
	zero := uint64(0)
	vf := domain.VerificationFinishedPayload{VerificationID: verificationID, OK: mode != "red completed", VerifiedMutationSeq: &zero, WorkspaceObservation: script.SubjectVersion, EvidenceRef: mustPayload(t, acceptanceRef)}
	add(domain.EventDraft{Type: domain.EventVerificationFinished, TurnID: &turn, Payload: mustPayload(t, vf)})
	add(domain.EventDraft{Type: domain.EventTurnClosed, TurnID: &turn, Payload: mustPayload(t, domain.TurnClosedPayload{Outcome: "final"})})
	add(domain.EventDraft{Type: domain.EventRunCompleted, Payload: mustPayload(t, domain.RunCompletedPayload{FinalResponse: "synthetic native-shaped conclusion"})})
	run, e := domain.Replay(events)
	if e != nil {
		t.Fatal("fixture replay", e)
	}
	// The successful report is reconstructed by shared contract primitives. The
	// CAS independently replays events and compares this exact artifact.
	output, e := dagProgramOnlyOutputV1(worker.ID, run, *def.Verification, script.SubjectVersion, acceptance, acceptanceRef)
	if e != nil {
		t.Fatal("fixture output", e)
	}
	outRef, rawOutput := put(json.RawMessage(output), "application/json")
	terminal := events[len(events)-1]
	draft.Type = workflow.EventStepFinished
	draft.OccurredAt = terminal.OccurredAt.Add(time.Second)
	draft.Payload, e = canonicaljson.Marshal(workflow.StepFinishedPayload{StepID: "program", Attempt: 1, State: workflow.StepSucceeded, Output: workflow.StepIO{Ref: outRef.SHA256, SHA: outRef.SHA256, Summary: "run " + step.RunID}, Terminal: &workflow.RunAnchor{Sequence: terminal.Seq, EventHash: terminal.EventHash}})
	if e != nil {
		t.Fatal(e)
	}
	proof := GoalDAGProgramFinishedEvidenceV1{WorkerEvents: workerEvents, ProgramEvents: events, WorkerOutput: workerOutput, ProgramPlan: planRaw, FrozenProgramConfig: cfgRaw, PriorWorkerCard: priorRaw, VerificationPlan: verificationRaw, OperationResult: opRaw, AcceptanceEvidence: acceptanceRaw, ProgramOutput: rawOutput, AskSequence: ask.Seq, AskEventHash: ask.EventHash, OperationID: op, Fingerprint: fingerprint}
	return path, draft, definition, head, proof
}

func TestGoalDAGProgramFinishedV1ExactProof(t *testing.T) {
	path, draft, def, head, proof := programFinishedFixtureV1(t, "success")
	pin := coldWorkflowInfoV1(t, path)
	finished, e := AppendGoalDAGClaimProgramFinishedV1(t.Context(), path, pin, head, draft, def, proof)
	if e != nil || finished.Seq != 5 || finished.PrevHash != head.EventHash {
		t.Fatal("exact native-shaped synthetic proof", e)
	}
	chain, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 5, EventHash: finished.EventHash})
	if e != nil || len(chain.Events) != 5 || chain.Snapshot.Steps[1].State != workflow.StepSucceeded || chain.Snapshot.Steps[2].State != workflow.StepPending || chain.Snapshot.Finished {
		t.Fatal("program-only seq5", e)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	afterHead := ColdWorkflowHeadV1{Sequence: 5, EventHash: finished.EventHash}
	if e = RequireColdGoalDAGProgramFinishedReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, afterHead, proof.WorkerEvents[0].RunID, proof.WorkerEvents[0].EventID, proof.ProgramEvents[0].RunID, proof.ProgramEvents[0].EventID); e != nil {
		t.Fatal("exact post settlement shared identity", e)
	}
	if e = RequireColdGoalDAGProgramFinishedReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, afterHead, proof.WorkerEvents[0].RunID, proof.WorkerEvents[0].EventID, proof.ProgramEvents[0].RunID, domain.NewID("evt")); e == nil {
		t.Fatal("wrong Program creation accepted")
	}
	for _, id := range []domain.RunID{proof.WorkerEvents[0].RunID, proof.ProgramEvents[0].RunID} {
		yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, id)
		if e != nil || !yes {
			t.Fatal("owner after seq5", e)
		}
	}
	if _, e := AppendGoalDAGClaimProgramFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof); e == nil {
		t.Fatal("duplicate settlement")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold replay/collision mutated")
	}
	if e = RequireColdGoalDAGProgramReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, head, proof.WorkerEvents[0].RunID, proof.WorkerEvents[0].EventID, proof.ProgramEvents[0].RunID, proof.ProgramEvents[0].EventID); e == nil {
		t.Fatal("seq4 approval resurrected after seq5")
	}
	generic, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer generic.Close()
	if _, e = generic.Append(t.Context(), 5, draft); !errors.Is(e, workflow.ErrConflict) {
		t.Fatal("generic reserved mutation", e)
	}
}
func TestGoalDAGProgramFinishedV1RejectUntrusted(t *testing.T) {
	for _, mode := range []string{"red completed", "false exit", "wrong result argv", "unsolicited wait credit", "pending ask", "unknown started", "wrong ask", "wrong config artifact", "wrong operation result artifact", "wrong evidence artifact", "wrong acceptance subject", "wrong program plan", "wrong prior card", "wrong report", "wrong terminal", "foreign marker"} {
		t.Run(mode, func(t *testing.T) {
			fixtureMode := mode
			if mode == "wrong report" || mode == "wrong evidence artifact" {
				fixtureMode = "success"
			}
			path, draft, def, head, proof := programFinishedFixtureV1(t, fixtureMode)
			switch mode {
			case "pending ask":
				proof.ProgramEvents = proof.ProgramEvents[:7]
			case "unknown started":
				proof.ProgramEvents = proof.ProgramEvents[:10]
			case "wrong ask":
				proof.AskEventHash = strings.Repeat("f", 64)
			case "wrong config artifact":
				proof.FrozenProgramConfig = append(proof.FrozenProgramConfig, ' ')
			case "wrong operation result artifact":
				proof.OperationResult = append(proof.OperationResult, ' ')
			case "wrong evidence artifact":
				proof.AcceptanceEvidence = append(proof.AcceptanceEvidence, ' ')
			case "wrong program plan":
				proof.ProgramPlan = append(proof.ProgramPlan, ' ')
			case "wrong prior card":
				proof.PriorWorkerCard = append(proof.PriorWorkerCard, ' ')
			case "wrong report":
				proof.ProgramOutput = []byte(`{"run_id":"fake","verification":{"evaluation":{"verdict":"passed"}}}`)
				var finished workflow.StepFinishedPayload
				_ = json.Unmarshal(draft.Payload, &finished)
				finished.Output.Ref = fmt.Sprintf("sha256:%x", sha256.Sum256(proof.ProgramOutput))
				finished.Output.SHA = finished.Output.Ref
				draft.Payload = mustPayload(t, finished)
			case "wrong terminal":
				var finished workflow.StepFinishedPayload
				_ = json.Unmarshal(draft.Payload, &finished)
				finished.Terminal.EventHash = strings.Repeat("f", 64)
				draft.Payload = mustPayload(t, finished)
			case "foreign marker":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) SELECT ?,workspace_hash,seq,?,?,occurred_at,?,?,prev_hash,event_hash FROM workflow_events WHERE workflow_id=? AND seq=1`, workflow.NewID(), domain.NewID("wfe"), workflow.TaskParallelDecisionDeliveryEventSchemaV3, workflow.TaskParallelDecisionDeliveryWaveClaimedV3, []byte("{"), draft.WorkflowID)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if _, e := AppendGoalDAGClaimProgramFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof); e == nil {
				t.Fatal("untrusted Program promoted to seq5", mode)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("rejected proof mutated scope")
			}
		})
	}
}
