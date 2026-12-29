package sqlite

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

func programStartedFixtureV1(t *testing.T) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, []domain.Event, []byte, []byte) {
	t.Helper()
	return programStartedFixtureV1WithPartition(t, false)
}

func programStartedFixtureV1WithPartition(t *testing.T, partitioned bool) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, []domain.Event, []byte, []byte) {
	t.Helper()
	return programStartedFixtureV1WithMutation(t, partitioned, false)
}

func programStartedFixtureV1WithMutation(t *testing.T, partitioned, patched bool) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, []domain.Event, []byte, []byte) {
	t.Helper()
	path, draft, definition, head, legacyEvents, output := workerFinishedFixtureV1WithPartition(t, partitioned)
	// The original successful Worker proof for Program must include its real
	// observed subject verification start/finish, rather than legacy no-start.
	subject := dagMarkerDigestV1("d")
	var events []domain.Event
	appendEvent := func(d domain.EventDraft) {
		prev := domain.GenesisHash
		if len(events) > 0 {
			prev = events[len(events)-1].EventHash
		}
		e, err := domain.NewEvent(d, uint64(len(events)+1), prev)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}
	for _, old := range legacyEvents {
		d := domain.EventDraft{EventID: old.EventID, RunID: old.RunID, WorkspaceHash: old.WorkspaceHash, Type: old.Type, OccurredAt: old.OccurredAt, TurnID: old.TurnID, OperationID: old.OperationID, AttemptID: old.AttemptID, Payload: old.Payload}
		if patched && old.Type == domain.EventAssistantMessageAppended {
			// Opt-in synthetic native-shaped fixture only. The default old Worker remains unchanged.
			op := domain.OperationID(domain.NewID("op"))
			fp := dagMarkerDigestV1("b")
			content := "synthetic reviewed mutation\n"
			sha := reviewDigestV1([]byte(content))
			result := contract.ToolSuccess(map[string]string{"path": "answer.txt", "before_hash": "absent", "after_hash": sha}, "updated answer.txt", int64(len(content)), sha, false)
			raw := contract.MustEncodeRedactedJSON(result)
			store := artifact.Store{Root: t.TempDir(), MaxBytes: 2 << 20}
			ref, re := store.Put(raw, "application/json")
			if re != nil {
				t.Fatal(re)
			}
			add := func(typ domain.EventType, payload any) {
				appendEvent(domain.EventDraft{RunID: old.RunID, WorkspaceHash: old.WorkspaceHash, Type: typ, OccurredAt: old.OccurredAt, TurnID: old.TurnID, OperationID: &op, Payload: mustPayload(t, payload)})
			}
			add(domain.EventToolCallProposed, map[string]any{"call_id": "patch", "tool_name": "apply_patch", "arguments": map[string]string{"path": "answer.txt"}})
			add(domain.EventPolicyDecided, map[string]string{"effect": "ask", "fingerprint": fp})
			add(domain.EventApprovalRequested, map[string]string{"fingerprint": fp, "summary": "synthetic explicit patch ask"})
			add(domain.EventApprovalGranted, map[string]string{"fingerprint": fp, "actor": "user"})
			add(domain.EventPolicyDecided, map[string]string{"effect": "allow", "rule": "approved_once", "fingerprint": fp})
			add(domain.EventOperationStarted, map[string]any{"tool_name": "apply_patch", "side_effect_class": "workspace", "planned_path": "answer.txt", "planned_before": "absent", "planned_after": sha})
			add(domain.EventOperationSucceeded, map[string]any{"tool_name": "apply_patch", "result": result, "result_ref": ref})
			add(domain.EventToolResultAppended, result)
		}
		if old.Type == domain.EventVerificationFinished {
			id := domain.NewID("verify")
			mutationSeq := uint64(0)
			if patched {
				for _, ev := range events {
					if ev.Type == domain.EventOperationStarted {
						mutationSeq = ev.Seq
					}
				}
			}
			appendEvent(domain.EventDraft{RunID: old.RunID, WorkspaceHash: old.WorkspaceHash, Type: domain.EventVerificationStarted, OccurredAt: old.OccurredAt, TurnID: old.TurnID, Payload: mustPayload(t, map[string]any{"verification_id": id, "last_mutation_seq": mutationSeq, "workspace_observation": subject})})
			d.Payload = mustPayload(t, domain.VerificationFinishedPayload{VerificationID: id, OK: false})
		}
		appendEvent(d)
	}
	var worker workflow.StepFinishedPayload
	if err := json.Unmarshal(draft.Payload, &worker); err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	worker.Terminal = &workflow.RunAnchor{Sequence: last.Seq, EventHash: last.EventHash}
	draft.Payload = mustPayload(t, worker)
	finished, err := AppendGoalDAGClaimWorkerFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, events, output)
	if err != nil {
		t.Fatal(err)
	}
	head = ColdWorkflowHeadV1{Sequence: 3, EventHash: finished.EventHash}
	chain, err := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
	if err != nil {
		t.Fatal(err)
	}
	deps, err := chain.Snapshot.Dependencies(1)
	if err != nil {
		t.Fatal(err)
	}
	var def workflow.Definition
	if err = json.Unmarshal(definition, &def); err != nil {
		t.Fatal(err)
	}
	program, err := json.Marshal(goalDAGProgramPlanEnvelopeV1{Version: 1, Kind: "workflow-verify", WorkflowID: string(draft.WorkflowID), StepID: "program", Acceptance: def.Verification, SubjectVersion: subject})
	if err != nil {
		t.Fatal(err)
	}
	// Use the same physical artifact store as the native App Program binder;
	// its JSON redaction/re-encoding, not struct declaration order, is authoritative.
	store := artifact.Store{Root: t.TempDir(), MaxBytes: 1 << 20}
	ref, err := store.Put(program, "application/json")
	if err != nil {
		t.Fatal(err)
	}
	program, err = store.OpenBounded(ref, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	sha := ref.SHA256
	started := workflow.StepStartedPayload{StepID: "program", Attempt: 1, RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), ConfigFingerprint: dagMarkerDigestV1("e"), Input: workflow.StepIO{Ref: sha, SHA: sha, Summary: "goal DAG Program plan"}, Dependencies: deps}
	draft.Type = workflow.EventStepStarted
	draft.Payload, err = canonicaljson.Marshal(started)
	if err != nil {
		t.Fatal(err)
	}
	draft.OccurredAt = finished.OccurredAt.Add(time.Second)
	return path, draft, definition, head, events, output, program
}

func TestGoalDAGProgramStartedV1ExactOnce(t *testing.T) {
	path, draft, definition, head, events, output, program := programStartedFixtureV1(t)
	e, err := AppendGoalDAGClaimProgramStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, events, output, program)
	if err != nil || e.Seq != 4 || e.PrevHash != head.EventHash {
		t.Fatal(e, err)
	}
	pin := coldWorkflowInfoV1(t, path)
	chain, err := ReadColdWorkflowChainV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 4, EventHash: e.EventHash})
	if err != nil || len(chain.Events) != 4 || chain.Snapshot.Steps[0].State != workflow.StepSucceeded || chain.Snapshot.Steps[1].State != workflow.StepRunning || chain.Snapshot.Steps[2].State != workflow.StepPending || chain.Snapshot.Finished {
		t.Fatal(chain, err)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if _, err := AppendGoalDAGClaimProgramStartedV1(t.Context(), path, pin, head, draft, definition, events, output, program); err == nil {
		t.Fatal("duplicate Program start")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("replay mutated scope")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Append(t.Context(), 4, draft); !errors.Is(err, workflow.ErrConflict) {
		t.Fatal("generic reserved update accepted", err)
	}
}

func TestGoalDAGProgramStartedV1InvalidNoWrite(t *testing.T) {
	for _, name := range []string{"wrong head", "wrong step", "wrong attempt", "worker run reuse", "worker creation reuse", "worker config reuse", "malformed run", "malformed creation", "wrong dependency", "wrong Input SHA", "wrong Input summary", "missing Input", "extra authorization", "extra body", "wrong script kind", "wrong script Workflow", "wrong subject", "wrong acceptance", "script argv", "script extra field", "declaration order", "wrong artifact bytes", "missing worker chain", "damaged worker chain", "wrong worker output", "earlier start", "existing legacy run", "existing legacy creation"} {
		t.Run(name, func(t *testing.T) {
			path, draft, definition, head, events, output, program := programStartedFixtureV1(t)
			pin := coldWorkflowInfoV1(t, path)
			chain, err := ReadColdWorkflowChainV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, &head)
			if err != nil {
				t.Fatal(err)
			}
			m := chain.Snapshot.GoalDAGClaimIntent
			var p workflow.StepStartedPayload
			var plan goalDAGProgramPlanEnvelopeV1
			if err = json.Unmarshal(draft.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(program, &plan); err != nil {
				t.Fatal(err)
			}
			redoPlan := false
			switch name {
			case "wrong head":
				head.EventHash = strings.Repeat("f", 64)
			case "wrong step":
				p.StepID = "review"
			case "wrong attempt":
				p.Attempt = 2
			case "worker run reuse":
				p.RunID = m.WorkerRunID
			case "worker creation reuse":
				p.CreationEventID = m.WorkerCreationEventID
			case "worker config reuse":
				p.ConfigFingerprint = m.WorkerConfigFingerprint
			case "malformed run":
				p.RunID = "wrong"
			case "malformed creation":
				p.CreationEventID = "wrong"
			case "wrong dependency":
				p.Dependencies[0].Output.Ref = dagMarkerDigestV1("f")
			case "wrong Input SHA":
				p.Input.SHA = dagMarkerDigestV1("f")
			case "wrong Input summary":
				p.Input.Summary = "unreviewed"
			case "missing Input":
				p.Input = workflow.StepIO{}
			case "extra authorization":
				p.AuthorizationSource = "unreviewed"
			case "wrong script kind":
				plan.Kind = "workflow-script"
				redoPlan = true
			case "wrong script Workflow":
				plan.WorkflowID = string(workflow.NewID())
				redoPlan = true
			case "wrong subject":
				plan.SubjectVersion = dagMarkerDigestV1("f")
				redoPlan = true
			case "wrong acceptance":
				plan.Acceptance.Digest = dagMarkerDigestV1("f")
				redoPlan = true
			case "script argv", "script extra field":
				suffix := `,"unreviewed":true}`
				if name == "script argv" {
					suffix = `,"argv":["/bin/false"]}`
				}
				program = append(program[:len(program)-1], []byte(suffix)...)
				p.Input.Ref = fmt.Sprintf("sha256:%x", sha256.Sum256(program))
				p.Input.SHA = p.Input.Ref
			case "declaration order":
				program, err = json.Marshal(plan)
				if err != nil {
					t.Fatal(err)
				}
				p.Input.Ref = fmt.Sprintf("sha256:%x", sha256.Sum256(program))
				p.Input.SHA = p.Input.Ref
			case "wrong artifact bytes":
				program = append(program, ' ')
			case "missing worker chain":
				events = nil
			case "damaged worker chain":
				events[1].EventHash = strings.Repeat("f", 64)
			case "wrong worker output":
				output = append(output, ' ')
			case "earlier start":
				draft.OccurredAt = chain.Events[2].OccurredAt.Add(-time.Millisecond)
			case "existing legacy run", "existing legacy creation":
				legacy := workflow.StepStartedPayload{StepID: "prepare", RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), Attempt: 1, ConfigFingerprint: dagMarkerDigestV1("d")}
				if name == "existing legacy run" {
					legacy.RunID = p.RunID
				} else {
					legacy.CreationEventID = p.CreationEventID
				}
				e, err := workflow.NewEvent(workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: draft.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: draft.OccurredAt, Payload: mustPayload(t, legacy)}, 2, strings.Repeat("d", 64))
				if err != nil {
					t.Fatal(err)
				}
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, e.WorkflowID, e.WorkspaceHash, e.Seq, e.EventID, e.SchemaVersion, e.OccurredAt.Format(time.RFC3339Nano), e.Type, []byte(e.Payload), e.PrevHash, e.EventHash)
				pin = coldWorkflowInfoV1(t, path)
			}
			if redoPlan {
				program, err = contract.EncodeRedactedJSON(plan)
				if err != nil {
					t.Fatal(err)
				}
				p.Input.Ref = fmt.Sprintf("sha256:%x", sha256.Sum256(program))
				p.Input.SHA = p.Input.Ref
			}
			draft.Payload, err = canonicaljson.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if name == "extra body" {
				draft.Payload = append(draft.Payload[:len(draft.Payload)-1], []byte(`,"unreviewed":true}`)...)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			e, err := AppendGoalDAGClaimProgramStartedV1(t.Context(), path, pin, head, draft, definition, events, output, program)
			if err == nil || e.EventID != "" {
				t.Fatal("invalid Program binding accepted", e.EventID, err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("invalid binding mutated scope")
			}
		})
	}
}

func TestGoalDAGProgramStartedV1DomainProjection(t *testing.T) {
	path, draft, _, head, _, _, _ := programStartedFixtureV1(t)
	chain, err := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"exact", "pause", "wrong step", "empty Input", "worker identity", "wrong dependency", "extra field"} {
		t.Run(name, func(t *testing.T) {
			candidate := draft
			var p workflow.StepStartedPayload
			if err := json.Unmarshal(draft.Payload, &p); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "wrong step":
				p.StepID = "review"
			case "empty Input":
				p.Input = workflow.StepIO{}
			case "worker identity":
				p.RunID = chain.Snapshot.GoalDAGClaimIntent.WorkerRunID
			case "wrong dependency":
				p.Dependencies[0].Output.Ref = dagMarkerDigestV1("f")
			}
			candidate.Payload, err = canonicaljson.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if name == "pause" {
				candidate.Type = workflow.EventWorkflowPaused
				candidate.Payload = json.RawMessage(`{"reason":"fixture pause"}`)
			}
			if name == "extra field" {
				candidate.Payload = append(candidate.Payload[:len(candidate.Payload)-1], []byte(`,"unreviewed":true}`)...)
			}
			e, err := workflow.NewEvent(candidate, 4, head.EventHash)
			if err != nil {
				t.Fatal(err)
			}
			_, err = workflow.Project(append(append([]workflow.Event{}, chain.Events...), e))
			if (name == "exact") != (err == nil) {
				t.Fatal("unexpected pure projection", err)
			}
		})
	}
}
