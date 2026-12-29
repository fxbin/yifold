package sqlite

import (
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// Real SQLite shape regression; does not assert physical Reviewer execution.
func TestGoalDAGReviewFinishedV1StrictDomainAndOwner(t *testing.T) {
	path, draft, definition, head, proof, plan := reviewStartedFixtureV1(t, true)
	start, err := AppendGoalDAGClaimReviewStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, proof)
	if err != nil {
		t.Fatal(err)
	}
	head6 := ColdWorkflowHeadV1{Sequence: 6, EventHash: start.EventHash}
	chain, err := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head6)
	if err != nil {
		t.Fatal(err)
	}
	draft.Type = workflow.EventStepFinished
	draft.OccurredAt = start.OccurredAt.Add(time.Second)
	draft.Payload = mustPayload(t, workflow.StepFinishedPayload{StepID: "review", Attempt: 1, State: workflow.StepSucceeded, Output: workflow.StepIO{Ref: dagMarkerDigestV1("1"), SHA: dagMarkerDigestV1("1"), Summary: "run " + string(plan.Coordinates.ReviewRunID)}, Terminal: &workflow.RunAnchor{Sequence: 14, EventHash: dagMarkerDigestV1("2")[7:]}})
	event, err := workflow.NewEvent(draft, 7, head6.EventHash)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("exact shape", func(t *testing.T) {
		p, e := workflow.Project(append(append([]workflow.Event{}, chain.Events...), event))
		if e != nil || p == nil || p.LastSeq != 7 || p.Finished || p.Steps[3].State != workflow.StepPending {
			t.Fatal("original successful Reviewer shape rejected", e)
		}
	})
	t.Run("all original owners", func(t *testing.T) {
		coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, event.WorkflowID, event.WorkspaceHash, event.Seq, event.EventID, event.SchemaVersion, event.OccurredAt.Format(time.RFC3339Nano), event.Type, []byte(event.Payload), event.PrevHash, event.EventHash)
		before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
		for _, run := range []domain.RunID{plan.Coordinates.WorkerRunID, plan.Coordinates.ProgramRunID, plan.Coordinates.ReviewRunID} {
			yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, run)
			if e != nil || !yes {
				t.Fatal("known seq7 lost owner", e)
			}
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
			t.Fatal("cold proof wrote")
		}
	})
}

// All Run Events are synthetic native-shaped evidence; actual SQLite, artifact
// storage, and strict CAS are exercised, never a model or executable.
func reviewFinishedFixtureV1(t *testing.T, patched bool, mode string) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, GoalDAGReviewFinishedEvidenceV1, GoalDAGReviewPlanV1) {
	t.Helper()
	path, draft, def, head, prior, plan := reviewStartedFixtureV1WithMutation(t, true, patched)
	seq6, e := AppendGoalDAGClaimReviewStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, prior)
	if e != nil {
		t.Fatal(e)
	}
	head = ColdWorkflowHeadV1{Sequence: 6, EventHash: seq6.EventHash}
	store := artifact.Store{Root: t.TempDir(), MaxBytes: 2 << 20}
	put := func(raw []byte, media string) (contract.Ref, []byte) {
		t.Helper()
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
	worker, e := domain.Replay(prior.Program.WorkerEvents)
	if e != nil {
		t.Fatal(e)
	}
	workerResults := map[domain.OperationID][]byte{}
	for _, ev := range prior.Program.WorkerEvents {
		if ev.Type == domain.EventOperationSucceeded {
			var v dagReviewToolResultV1
			if json.Unmarshal(ev.Payload, &v) != nil || ev.OperationID == nil {
				t.Fatal("worker patch fixture")
			}
			raw := contract.MustEncodeRedactedJSON(v.Result)
			_, raw = put(raw, "application/json")
			workerResults[*ev.OperationID] = raw
		}
	}
	var definition workflow.Definition
	if json.Unmarshal(def, &definition) != nil {
		t.Fatal("definition")
	}
	var events []domain.Event
	add := func(typ domain.EventType, id string, turn *domain.TurnID, attempt *domain.AttemptID, op *domain.OperationID, payload any) {
		t.Helper()
		prev := domain.GenesisHash
		if len(events) > 0 {
			prev = events[len(events)-1].EventHash
		}
		ev, e := domain.NewEvent(domain.EventDraft{Type: typ, EventID: id, RunID: plan.Coordinates.ReviewRunID, WorkspaceHash: draft.WorkspaceHash, OccurredAt: seq6.OccurredAt.Add(time.Duration(len(events)+1) * time.Millisecond), TurnID: turn, AttemptID: attempt, OperationID: op, Payload: mustPayload(t, payload)}, uint64(len(events)+1), prev)
		if e != nil {
			t.Fatal(e)
		}
		events = append(events, ev)
	}
	cfgRef, _ := put(prior.FrozenReviewerConfig, "application/json")
	planRef, _ := put(prior.ReviewPlan, "application/json")
	planRef.MediaType = "application/vnd.yifold.goal-dag-review-plan-v1+json"
	add(domain.EventRunCreated, plan.Coordinates.ReviewCreationEventID, nil, nil, nil, map[string]any{"task": string(prior.ReviewPrompt), "workspace": worker.Workspace, "config_fingerprint": plan.ReviewerConfigFingerprint, "workflow_max_model_requests": definition.MaxModelRequests, "config_ref": cfgRef, "task_ref": planRef})
	add(domain.EventRunStarted, "", nil, nil, nil, map[string]any{})
	turn := domain.TurnID(domain.NewID("turn"))
	attempt := domain.AttemptID(domain.NewID("attempt"))
	op := domain.OperationID(domain.NewID("op"))
	args := map[string]any{"path": "answer.txt"}
	add(domain.EventTurnOpened, "", &turn, nil, nil, map[string]int{"turn": 1})
	add(domain.EventModelRequestStarted, "", &turn, &attempt, nil, map[string]any{"provider": "openai-compatible", "model": "synthetic"})
	add(domain.EventModelResponseFinished, "", &turn, &attempt, nil, map[string]any{"text": "", "tool_calls": []any{map[string]any{"id": "read", "name": "read_file", "arguments": args}}})
	callID := "read"
	if mode == "foreign call" {
		callID = "other"
	}
	add(domain.EventToolCallProposed, "", &turn, nil, &op, map[string]any{"call_id": callID, "tool_name": "read_file", "arguments": args})
	add(domain.EventPolicyDecided, "", &turn, nil, &op, map[string]string{"effect": "allow", "fingerprint": dagMarkerDigestV1("a")})
	add(domain.EventOperationStarted, "", &turn, nil, &op, map[string]any{"tool_name": "read_file", "side_effect_class": "none"})
	content := "synthetic reviewed mutation\n"
	selected := content
	offset := 0
	truncated := false
	sha := reviewDigestV1([]byte(content))
	readPath := "answer.txt"
	switch mode {
	case "partial":
		selected = content[:4]
		truncated = true
	case "offset":
		selected = content[1:]
		offset = 1
	case "wrong digest":
		sha = dagMarkerDigestV1("8")
	case "wrong path":
		readPath = "other.txt"
	case "wrong content":
		selected = "forged"
	}
	result := contract.ToolSuccess(map[string]any{"path": readPath, "content": selected, "total_bytes": len(content), "offset": offset, "limit": len(content)}, "synthetic read", int64(len(content)), sha, truncated)
	ref, raw := put(contract.MustEncodeRedactedJSON(result), "application/json")
	add(domain.EventOperationSucceeded, "", &turn, nil, &op, map[string]any{"tool_name": "read_file", "result": result, "result_ref": ref})
	appended := result
	if mode == "different appended result" {
		appended.Preview = "different model receipt"
	}
	add(domain.EventToolResultAppended, "", &turn, nil, &op, appended)
	add(domain.EventTurnClosed, "", &turn, nil, nil, map[string]string{"outcome": "continue"})
	turn2 := domain.TurnID(domain.NewID("turn"))
	attempt2 := domain.AttemptID(domain.NewID("attempt"))
	final := `{"findings":[]}`
	if mode == "findings" {
		final = `{"findings":[{"id":"unresolved"}]}`
	}
	if mode == "missing findings" {
		final = `{"findings":null}`
	}
	add(domain.EventTurnOpened, "", &turn2, nil, nil, map[string]int{"turn": 2})
	add(domain.EventModelRequestStarted, "", &turn2, &attempt2, nil, map[string]any{"provider": "openai-compatible", "model": "synthetic"})
	modelText := final
	if mode == "different final model" {
		modelText = "another response"
	}
	add(domain.EventModelResponseFinished, "", &turn2, &attempt2, nil, map[string]string{"text": modelText})
	add(domain.EventAssistantMessageAppended, "", &turn2, nil, nil, map[string]string{"text": final})
	verificationID := domain.NewID("verify")
	subject := plan.SubjectVersion
	if mode == "wrong subject" {
		subject = dagMarkerDigestV1("8")
	}
	add(domain.EventVerificationStarted, "", &turn2, nil, nil, map[string]any{"verification_id": verificationID, "last_mutation_seq": 0, "workspace_observation": subject})
	add(domain.EventVerificationFinished, "", &turn2, nil, nil, domain.VerificationFinishedPayload{VerificationID: verificationID, OK: false})
	add(domain.EventTurnClosed, "", &turn2, nil, nil, map[string]string{"outcome": "final"})
	add(domain.EventRunCompleted, "", nil, nil, nil, domain.RunCompletedPayload{FinalResponse: final})
	run, e := domain.Replay(events)
	if e != nil {
		t.Fatal("review fixture replay", e)
	}
	terminal := events[len(events)-1]
	anchor := workflow.RunAnchor{Sequence: terminal.Seq, EventHash: terminal.EventHash}
	receipt := contract.MustEncodeRedactedJSON(struct {
		RunID          domain.RunID            `json:"run_id"`
		Terminal       workflow.RunAnchor      `json:"terminal"`
		SubjectVersion string                  `json:"subject_version"`
		Findings       dagReviewZeroFindingsV1 `json:"findings"`
	}{run.ID, anchor, plan.SubjectVersion, dagReviewZeroFindingsV1{BlockingIDs: []string{}}})
	reviewRef, receipt := put(receipt, "application/json")
	var acceptance contract.AcceptanceEvidence
	var pf domain.VerificationFinishedPayload
	var programRef contract.Ref
	if json.Unmarshal(prior.Program.AcceptanceEvidence, &acceptance) != nil || json.Unmarshal(prior.Program.ProgramEvents[11].Payload, &pf) != nil || json.Unmarshal(pf.EvidenceRef, &programRef) != nil {
		t.Fatal("program proof")
	}
	output, e := dagReviewZeroOutputV1(plan, run, *definition.Verification, acceptance, programRef, reviewRef)
	if e != nil {
		t.Fatal(e)
	}
	outputRef, output := put(output, "application/json")
	draft.Type = workflow.EventStepFinished
	draft.OccurredAt = terminal.OccurredAt.Add(time.Second)
	draft.Payload = mustPayload(t, workflow.StepFinishedPayload{StepID: "review", Attempt: 1, State: workflow.StepSucceeded, Output: workflow.StepIO{Ref: outputRef.SHA256, SHA: outputRef.SHA256, Summary: "run " + string(run.ID)}, Terminal: &anchor})
	proof := GoalDAGReviewFinishedEvidenceV1{Prior: prior, ReviewEvents: events, WorkerPatchResults: workerResults, ReviewToolResults: map[domain.OperationID][]byte{op: raw}, ReviewReceipt: receipt, ReviewOutput: output}
	return path, draft, def, head, proof, plan
}

func TestGoalDAGReviewFinishedV1ExactProof(t *testing.T) {
	path, draft, def, head, proof, plan := reviewFinishedFixtureV1(t, true, "success")
	ev, e := AppendGoalDAGClaimReviewFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof)
	if e != nil || ev.Seq != 7 || ev.PrevHash != head.EventHash {
		t.Fatal("original synthetic review success", e)
	}
	head7 := ColdWorkflowHeadV1{Sequence: 7, EventHash: ev.EventHash}
	ch, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head7)
	if e != nil || ch.Snapshot.Finished || ch.Snapshot.Steps[2].State != workflow.StepSucceeded || ch.Snapshot.Steps[3].State != workflow.StepPending {
		t.Fatal("review complete, accept still pending", e)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if e = RequireColdGoalDAGReviewFinishedReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, head7, plan.Coordinates); e != nil {
		t.Fatal(e)
	}
	if e = RequireColdGoalDAGReviewReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, head, plan.Coordinates); e == nil {
		t.Fatal("old seq6 authority revived")
	}
	if _, e = AppendGoalDAGClaimReviewFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof); e == nil {
		t.Fatal("duplicate settlement")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold read/repeat mutated")
	}
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if _, e = store.Append(t.Context(), 7, draft); !errors.Is(e, workflow.ErrConflict) {
		t.Fatal("generic bypass", e)
	}
}

func TestGoalDAGReviewFinishedV1HoldNoWrite(t *testing.T) {
	for _, mode := range []string{"no mutation", "partial", "offset", "wrong digest", "wrong path", "wrong content", "foreign call", "different appended result", "different final model", "findings", "missing findings", "wrong subject", "no review events", "missing patch result", "missing read result", "forged receipt", "forged report", "wrong head", "wrong terminal", "failed step", "foreign marker"} {
		t.Run(mode, func(t *testing.T) {
			path, draft, def, head, proof, plan := reviewFinishedFixtureV1(t, mode != "no mutation", mode)
			switch mode {
			case "no review events":
				proof.ReviewEvents = nil
			case "missing patch result":
				proof.WorkerPatchResults = nil
			case "missing read result":
				proof.ReviewToolResults = nil
			case "forged receipt":
				proof.ReviewReceipt = []byte("{}")
			case "forged report":
				proof.ReviewOutput = []byte("{}")
			case "wrong head":
				head.EventHash = dagMarkerDigestV1("8")[7:]
			case "wrong terminal", "failed step":
				var f workflow.StepFinishedPayload
				_ = json.Unmarshal(draft.Payload, &f)
				if mode == "wrong terminal" {
					f.Terminal.EventHash = dagMarkerDigestV1("8")[7:]
				} else {
					f.State = workflow.StepFailed
					f.ErrorClass = "review_failed"
				}
				draft.Payload = mustPayload(t, f)
			case "foreign marker":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE workflow_events SET workspace_hash='foreign' WHERE workflow_id=? AND seq=1`, draft.WorkflowID)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if _, e := AppendGoalDAGClaimReviewFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof); e == nil {
				t.Fatal("untrusted review settled", plan.Coordinates.ReviewRunID)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("untrusted wrote")
			}
		})
	}
}

// The native ValidateVerifierFindings uses BlockingFindingIDs with a nonnil
// empty slice, and BuildReport clones the evaluator's nonnil empty slice.
// Assert the wire independently of the shared synthetic report constructor.
func TestGoalDAGReviewFinishedV1NativeEmptyBlockingWire(t *testing.T) {
	_, _, _, _, proof, _ := reviewFinishedFixtureV1(t, true, "success")
	for _, name := range []string{"receipt", "report"} {
		t.Run(name, func(t *testing.T) {
			var v struct {
				Findings struct {
					BlockingIDs json.RawMessage `json:"blocking_ids"`
				} `json:"findings"`
				Verification struct {
					Findings struct {
						BlockingIDs json.RawMessage `json:"blocking_ids"`
					} `json:"findings"`
				} `json:"verification"`
			}
			raw := proof.ReviewReceipt
			if name == "report" {
				raw = proof.ReviewOutput
			}
			if json.Unmarshal(raw, &v) != nil {
				t.Fatal("wire decode")
			}
			actual := v.Findings.BlockingIDs
			if name == "report" {
				actual = v.Verification.Findings.BlockingIDs
			}
			if string(actual) != `[]` {
				t.Fatalf("native empty blocking_ids must be [] not %s", actual)
			}
		})
	}
}
