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
)

func workerFinishedRunFixtureV1(t *testing.T, draft workflow.EventDraft, session string, cap uint64, requests int, terminal string) ([]domain.Event, []byte) {
	t.Helper()
	var p workflow.StepStartedPayload
	if err := json.Unmarshal(draft.Payload, &p); err != nil {
		t.Fatal(err)
	}
	var events []domain.Event
	add := func(d domain.EventDraft) {
		d.RunID = domain.RunID(p.RunID)
		d.WorkspaceHash = draft.WorkspaceHash
		d.OccurredAt = draft.OccurredAt.Add(time.Duration(len(events)+1) * time.Millisecond)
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
	raw := mustPayload(t, map[string]any{"task": "synthetic Worker", "workspace": "/synthetic/isolated", "session_id": session, "config_fingerprint": p.ConfigFingerprint, "workflow_max_model_requests": cap, "task_ref": contract.Ref{SHA256: dagMarkerDigestV1("1"), Bytes: 32, MediaType: "application/json"}})
	add(domain.EventDraft{Type: domain.EventRunCreated, EventID: p.CreationEventID, Payload: raw})
	add(domain.EventDraft{Type: domain.EventRunStarted})
	turn := domain.TurnID(domain.NewID("turn"))
	add(domain.EventDraft{Type: domain.EventTurnOpened, TurnID: &turn})
	for i := 0; i < requests; i++ {
		aid := domain.AttemptID(domain.NewID("attempt"))
		add(domain.EventDraft{Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &aid, Payload: json.RawMessage(`{"provider":"fixture","model":"synthetic"}`)})
		if terminal != "unpaired" || i+1 < requests {
			add(domain.EventDraft{Type: domain.EventModelResponseFinished, TurnID: &turn, AttemptID: &aid, Payload: json.RawMessage(`{"text":"done"}`)})
		}
	}
	add(domain.EventDraft{Type: domain.EventAssistantMessageAppended, TurnID: &turn, Payload: json.RawMessage(`{"text":"done"}`)})
	if terminal == "pending ask" || terminal == "in-flight operation" {
		op := domain.OperationID(domain.NewID("op"))
		add(domain.EventDraft{Type: domain.EventToolCallProposed, TurnID: &turn, OperationID: &op, Payload: json.RawMessage(`{"call_id":"patch","tool_name":"apply_patch","arguments":{}}`)})
		effect := "ask"
		if terminal == "in-flight operation" {
			effect = "allow"
		}
		add(domain.EventDraft{Type: domain.EventPolicyDecided, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, map[string]string{"effect": effect, "fingerprint": dagMarkerDigestV1("b")})})
		if terminal == "pending ask" {
			add(domain.EventDraft{Type: domain.EventApprovalRequested, TurnID: &turn, OperationID: &op, Payload: mustPayload(t, map[string]string{"fingerprint": dagMarkerDigestV1("b"), "summary": "fixture ask"})})
		} else {
			add(domain.EventDraft{Type: domain.EventOperationStarted, TurnID: &turn, OperationID: &op, Payload: json.RawMessage(`{"tool_name":"apply_patch","side_effect_class":"workspace"}`)})
		}
	}
	if terminal == "running" || terminal == "pending ask" || terminal == "in-flight operation" {
		r, err := domain.Replay(events)
		if err != nil || r.Terminal() {
			t.Fatal("invalid active fixture", err)
		}
		return events, contract.MustEncodeRedactedJSON(map[string]any{"run_id": p.RunID, "response": "done"})
	}
	add(domain.EventDraft{Type: domain.EventVerificationFinished, TurnID: &turn, Payload: json.RawMessage(`{"ok":true}`)})
	add(domain.EventDraft{Type: domain.EventTurnClosed, TurnID: &turn, Payload: json.RawMessage(`{"outcome":"final"}`)})
	if terminal == "failed" {
		add(domain.EventDraft{Type: domain.EventRunFailed, Payload: json.RawMessage(`{"error":"fixture failure"}`)})
	} else {
		add(domain.EventDraft{Type: domain.EventRunCompleted, Payload: json.RawMessage(`{"final_response":"done"}`)})
	}
	if _, err := domain.Replay(events); err != nil {
		t.Fatal(err)
	}
	output := contract.MustEncodeRedactedJSON(map[string]any{"run_id": p.RunID, "response": "done"})
	return events, output
}

func workerFinishedFixtureV1(t *testing.T) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, []domain.Event, []byte) {
	t.Helper()
	return workerFinishedFixtureV1WithPartition(t, false)
}

func workerFinishedFixtureV1WithPartition(t *testing.T, partitioned bool) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, []domain.Event, []byte) {
	t.Helper()
	path, draft, definition, head := firstWorkerFixtureV1WithPartition(t, partitioned)
	started, err := AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition)
	if err != nil {
		t.Fatal(err)
	}
	head = ColdWorkflowHeadV1{Sequence: 2, EventHash: started.EventHash}
	chain, err := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
	if err != nil {
		t.Fatal(err)
	}
	events, output := workerFinishedRunFixtureV1(t, draft, chain.Snapshot.SessionID, chain.Snapshot.GoalDAGClaimIntent.MaxModelRequests, 1, "completed")
	last := events[len(events)-1]
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(output))
	finished := workflow.StepFinishedPayload{StepID: "worker", Attempt: 1, State: workflow.StepSucceeded, Output: workflow.StepIO{Ref: digest, SHA: digest, Summary: "run " + string(events[0].RunID)}, Terminal: &workflow.RunAnchor{Sequence: last.Seq, EventHash: last.EventHash}}
	draft.Type = workflow.EventStepFinished
	draft.OccurredAt = last.OccurredAt.Add(time.Second)
	draft.Payload, err = canonicaljson.Marshal(finished)
	if err != nil {
		t.Fatal(err)
	}
	return path, draft, definition, head, events, output
}

func TestGoalDAGWorkerFinishedV1ExactOnce(t *testing.T) {
	path, draft, definition, head, events, output := workerFinishedFixtureV1(t)
	event, err := AppendGoalDAGClaimWorkerFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, events, output)
	if err != nil || event.Seq != 3 || event.PrevHash != head.EventHash {
		t.Fatal(event, err)
	}
	pin := coldWorkflowInfoV1(t, path)
	cold, err := ReadColdWorkflowChainV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 3, EventHash: event.EventHash})
	if err != nil || len(cold.Events) != 3 || cold.Snapshot.Steps[0].State != workflow.StepSucceeded || cold.Snapshot.Steps[1].State != workflow.StepPending || cold.Snapshot.Finished {
		t.Fatal(cold, err)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if _, err := AppendGoalDAGClaimWorkerFinishedV1(t.Context(), path, pin, head, draft, definition, events, output); err == nil {
		t.Fatal("duplicate settlement")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("replay mutated scope")
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Append(t.Context(), 3, draft); !errors.Is(err, workflow.ErrConflict) {
		t.Fatal("generic update accepted", err)
	}
}

func TestGoalDAGWorkerFinishedV1InvalidNoWrite(t *testing.T) {
	for _, name := range []string{"wrong head", "wrong terminal hash", "wrong terminal seq", "failed state", "uncertain state", "wrong step", "wrong attempt", "wrong output SHA", "wrong output summary", "extra body member", "other output bytes", "missing Run", "damaged Run", "running Run", "pending Ask", "in-flight operation", "failed Run", "unpaired request", "zero requests", "cap exceeded", "wrong cap", "wrong session", "wrong Run", "wrong creation", "wrong config", "earlier finish", "pause instead"} {
		t.Run(name, func(t *testing.T) {
			path, draft, definition, head, events, output := workerFinishedFixtureV1(t)
			pin := coldWorkflowInfoV1(t, path)
			original, err := ReadColdWorkflowChainV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, &head)
			if err != nil {
				t.Fatal(err)
			}
			var f workflow.StepFinishedPayload
			if err = json.Unmarshal(draft.Payload, &f); err != nil {
				t.Fatal(err)
			}
			var started workflow.StepStartedPayload
			if err = json.Unmarshal(original.Events[1].Payload, &started); err != nil {
				t.Fatal(err)
			}
			rebuild := func(requests int, terminal string, cap uint64, session string) {
				d := draft
				d.Payload = mustPayload(t, started)
				d.OccurredAt = original.Events[1].OccurredAt
				events, output = workerFinishedRunFixtureV1(t, d, session, cap, requests, terminal)
				last := events[len(events)-1]
				f.Terminal = &workflow.RunAnchor{Sequence: last.Seq, EventHash: last.EventHash}
				digest := fmt.Sprintf("sha256:%x", sha256.Sum256(output))
				f.Output = workflow.StepIO{Ref: digest, SHA: digest, Summary: "run " + string(events[0].RunID)}
			}
			session := original.Snapshot.SessionID
			cap := original.Snapshot.GoalDAGClaimIntent.MaxModelRequests
			switch name {
			case "wrong head":
				head.EventHash = strings.Repeat("e", 64)
			case "wrong terminal hash":
				f.Terminal.EventHash = strings.Repeat("e", 64)
			case "wrong terminal seq":
				f.Terminal.Sequence--
			case "failed state":
				f.State = workflow.StepFailed
			case "uncertain state":
				f.State = workflow.StepUncertain
			case "wrong step":
				f.StepID = "program"
			case "wrong attempt":
				f.Attempt = 2
			case "wrong output SHA":
				f.Output.SHA = dagMarkerDigestV1("f")
			case "wrong output summary":
				f.Output.Summary = "forged"
			case "other output bytes":
				output = contract.MustEncodeRedactedJSON(map[string]any{"run_id": started.RunID, "response": "forged"})
				f.Output.Ref = fmt.Sprintf("sha256:%x", sha256.Sum256(output))
				f.Output.SHA = f.Output.Ref
			case "missing Run":
				events = nil
			case "damaged Run":
				events[1].EventHash = strings.Repeat("e", 64)
			case "running Run":
				rebuild(1, "running", cap, session)
			case "pending Ask":
				rebuild(1, "pending ask", cap, session)
			case "in-flight operation":
				rebuild(1, "in-flight operation", cap, session)
			case "failed Run":
				rebuild(1, "failed", cap, session)
			case "unpaired request":
				rebuild(1, "unpaired", cap, session)
			case "zero requests":
				rebuild(0, "completed", cap, session)
			case "cap exceeded":
				rebuild(int(cap)+1, "completed", cap, session)
			case "wrong cap":
				rebuild(1, "completed", cap+1, session)
			case "wrong session":
				rebuild(1, "completed", cap, domain.NewID("session"))
			case "wrong Run":
				started.RunID = string(domain.NewRunID())
				rebuild(1, "completed", cap, session)
			case "wrong creation":
				started.CreationEventID = domain.NewID("evt")
				rebuild(1, "completed", cap, session)
			case "wrong config":
				started.ConfigFingerprint = dagMarkerDigestV1("e")
				rebuild(1, "completed", cap, session)
			case "earlier finish":
				draft.OccurredAt = events[len(events)-1].OccurredAt.Add(-time.Millisecond)
			}
			draft.Payload, err = canonicaljson.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			if name == "extra body member" {
				draft.Payload = append(draft.Payload[:len(draft.Payload)-1], []byte(`,"unreviewed":true}`)...)
			}
			if name == "pause instead" {
				draft.Type = workflow.EventWorkflowPaused
				draft.Payload = json.RawMessage(`{"reason":"fixture pause"}`)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			e, err := AppendGoalDAGClaimWorkerFinishedV1(t.Context(), path, pin, head, draft, definition, events, output)
			if err == nil || e.EventID != "" {
				t.Fatal("invalid settlement accepted", e.EventID, err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("invalid settlement mutated scope")
			}
		})
	}
}

func TestGoalDAGWorkerFinishedV1DomainProjection(t *testing.T) {
	path, draft, _, head, _, _ := workerFinishedFixtureV1(t)
	original, err := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"exact", "pause", "failed", "uncertain", "wrong terminal digest", "extra body"} {
		t.Run(name, func(t *testing.T) {
			candidate := draft
			var f workflow.StepFinishedPayload
			if err := json.Unmarshal(draft.Payload, &f); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "failed":
				f.State = workflow.StepFailed
				f.ErrorClass = "failure"
			case "uncertain":
				f.State = workflow.StepUncertain
				f.Terminal = nil
				f.Output = workflow.StepIO{}
				f.ErrorClass = "waiting_reconcile"
			case "wrong terminal digest":
				f.Terminal.EventHash = "invalid"
			}
			candidate.Payload, err = canonicaljson.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			if name == "extra body" {
				candidate.Payload = append(candidate.Payload[:len(candidate.Payload)-1], []byte(`,"unreviewed":true}`)...)
			}
			if name == "pause" {
				candidate.Type = workflow.EventWorkflowPaused
				candidate.Payload = json.RawMessage(`{"reason":"fixture pause"}`)
			}
			e, err := workflow.NewEvent(candidate, 3, head.EventHash)
			if err != nil {
				t.Fatal(err)
			}
			_, err = workflow.Project(append(append([]workflow.Event{}, original.Events...), e))
			if (name == "exact") != (err == nil) {
				t.Fatal("unexpected pure projection", err)
			}
		})
	}
}
