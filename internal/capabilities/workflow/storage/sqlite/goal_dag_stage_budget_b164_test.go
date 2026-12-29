package sqlite

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

// Persist the real reserved DAG workflow against an explicitly reviewed partition.
// Only the independent synthetic definition index is replaced before creation.
func b164StoragePartitionFixture(t *testing.T) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, string) {
	t.Helper()
	path, draft, raw := dagMarkerFixtureV1(t)
	var definition workflow.Definition
	if err := json.Unmarshal(raw, &definition); err != nil {
		t.Fatal(err)
	}
	definition.Nodes[0].CapabilityProfile = workflow.CapabilityProfileFileEditOnly
	definition.StageModelBudgets = &workflow.TaskStageModelBudgetsV1{Worker: 1, Review: 3}
	if err := definition.Validate(); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(definition)
	if err != nil {
		t.Fatal(err)
	}
	raw = contract.RedactJSON(encoded)
	var p workflow.RunCreatedPayload
	if err := json.Unmarshal(draft.Payload, &p); err != nil {
		t.Fatal(err)
	}
	p.Definition.Artifact.SHA256 = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	p.Definition.Artifact.Bytes = int64(len(raw))
	p.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
	coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, "UPDATE workflow_definitions SET artifact_sha256=?,artifact_bytes=?", p.Definition.Artifact.SHA256, p.Definition.Artifact.Bytes)
	draft.Payload = mustPayload(t, p)
	created, err := AppendGoalDAGClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft, raw)
	if err != nil {
		t.Fatal("create partitioned DAG", err)
	}
	m := p.GoalDAGClaimIntent
	draft.Type = workflow.EventStepStarted
	draft.Payload = mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint})
	draft.OccurredAt = created.OccurredAt.Add(time.Second)
	started, err := AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, coldWorkflowInfoV1(t, path), ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash}, draft, raw)
	if err != nil {
		t.Fatal("start partitioned DAG", err)
	}
	return path, draft, raw, ColdWorkflowHeadV1{Sequence: 2, EventHash: started.EventHash}, p.SessionID
}

func TestB164GoalDAGStorageWorkerStageLimit(t *testing.T) {
	path, start, raw, head, session := b164StoragePartitionFixture(t)
	pin := coldWorkflowInfoV1(t, path)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	for _, requests := range []int{2, 1} {
		events, output := workerFinishedRunFixtureV1(t, start, session, 4, requests, "completed")
		last := events[len(events)-1]
		dig := fmt.Sprintf("sha256:%x", sha256.Sum256(output))
		draft := start
		draft.Type = workflow.EventStepFinished
		draft.OccurredAt = last.OccurredAt.Add(time.Second)
		var err error
		draft.Payload, err = canonicaljson.Marshal(workflow.StepFinishedPayload{StepID: "worker", Attempt: 1, State: workflow.StepSucceeded, Output: workflow.StepIO{Ref: dig, SHA: dig, Summary: "run " + string(events[0].RunID)}, Terminal: &workflow.RunAnchor{Sequence: last.Seq, EventHash: last.EventHash}})
		if err != nil {
			t.Fatal(err)
		}
		e, err := AppendGoalDAGClaimWorkerFinishedV1(t.Context(), path, pin, head, draft, raw, events, output)
		if requests == 2 {
			if err == nil {
				t.Fatal("Worker borrowed Reviewer reservation under shared total4")
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("rejected over-cap settlement mutated scope")
			}
		} else {
			if err != nil || e.Seq != 3 || e.PrevHash != head.EventHash {
				t.Fatal("valid Worker settlement", e, err)
			}
			chain, err := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 3, EventHash: e.EventHash})
			if err != nil || chain.Snapshot.Steps[0].State != workflow.StepSucceeded || chain.Snapshot.Steps[1].State != workflow.StepPending || chain.Snapshot.Finished {
				t.Fatal("settlement must not start Program or accept", chain, err)
			}
		}
	}
}

func TestB164GoalDAGStorageRawStageBudget(t *testing.T) {
	_, _, raw, _, _ := b164StoragePartitionFixture(t)
	if cap, err := exactGoalDAGWorkerStageLimitV164(raw, 4); err != nil || cap != 1 {
		t.Fatal(cap, err)
	}
	s := string(raw)
	valid := `"stage_model_budgets":` + string(contract.MustEncodeRedactedJSON(workflow.TaskStageModelBudgetsV1{Worker: 1, Review: 3}))
	if !strings.Contains(s, valid) {
		t.Fatal("fixture missing exact typed member")
	}
	for _, replacement := range []string{
		`"stage_model_budgets":null`,
		`"Stage_Model_Budgets":{"worker":1,"review":3}`,
		valid + `,"stage_model_budgets":null`,
		`"stage_model_budgets":{"worker":1,"worker":1,"review":3}`,
	} {
		if _, err := exactGoalDAGWorkerStageLimitV164([]byte(strings.Replace(s, valid, replacement, 1)), 4); err == nil {
			t.Fatal("malformed partition accepted")
		}
	}
	_, _, legacy := dagMarkerFixtureV1(t)
	if cap, err := exactGoalDAGWorkerStageLimitV164(legacy, 4); err != nil || cap != 4 {
		t.Fatal("legacy omitted field changed", cap, err)
	}
}
