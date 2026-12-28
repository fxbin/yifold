package task

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

func TestGoalAggregateDedicatedSchemaV1(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	parent, e := New(sha, Definition{Goal: "parent", Criteria: []contract.AcceptanceCriterion{{ID: "a", Statement: "check A", Required: true, Checks: []string{"a-test"}}, {ID: "integration", Statement: "check integrated", Required: true, Checks: []string{"all-test"}}}}, time.Unix(10, 0).UTC())
	if e != nil {
		t.Fatal(e)
	}
	digest, e := GoalAggregateTaskDigestV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	r := GoalAggregateAcceptanceV1{Version: 1, ParentTaskID: parent.ID, ParentTaskRevision: 1, WorkspaceHash: sha, StateScopeHash: sha,
		PriorTaskDigest: digest, PriorTaskUpdatedAt: parent.UpdatedAt, ParentAcceptanceDigest: parent.Definition.AcceptanceDigest,
		SequenceDigest: sha, WorkspaceObservation: sha, IntegrationTaskID: "task_integration", IntegrationTaskRevision: 4,
		ReviewDigest: sha, DecisionDigest: sha, AcceptedAt: time.Unix(20, 0).UTC(),
		ReceiptRef: contract.Ref{SHA256: sha, Bytes: 100, MediaType: "application/json"},
		Children:   []GoalAggregateChildPinV1{{TaskID: "task_a", TaskRevision: 4, TaskDigest: sha, CriterionID: "a"}, {TaskID: "task_integration", TaskRevision: 4, TaskDigest: sha, CriterionID: "integration"}}}
	next := parent
	if e = next.CompleteGoalAggregateV1(r); e != nil || next.ValidateSchema() != nil || next.State != Completed || next.Revision != 2 || next.Completion != nil || next.WorkflowBinding != nil {
		t.Fatal("dedicated variant", next, e)
	}
	original, e := GoalAggregatePriorTaskV1(next)
	if e != nil || !reflect.DeepEqual(original, parent) {
		t.Fatal("prior exact", original, e)
	}
	if next.RecordProgress(Progress{}) == nil || next.Transition(Active, nil) == nil || next.PrepareWorkflow(WorkflowBinding{}) == nil || next.AttachWorkflow() == nil ||
		ValidateGoalParallelBatchTransitionV1(parent, next, false) == nil || ValidateGoalParallelBatchTransitionV1(next, next, false) == nil {
		t.Fatal("ordinary transition admitted aggregate")
	}
	for _, c := range []struct {
		name string
		edit func(*Task)
	}{
		{"missing variant", func(v *Task) { v.GoalAggregateAcceptance = nil }},
		{"legacy marker", func(v *Task) { v.SchemaVersion = 1 }},
		{"fake parent Run", func(v *Task) { v.Completion = &Evidence{RunID: "run_fake", Sequence: 1, EventHash: "fake"} }},
		{"old parent rev", func(v *Task) { v.Revision = 1 }},
		{"wrong original parent digest", func(v *Task) { v.GoalAggregateAcceptance.PriorTaskDigest = sha }},
		{"duplicate child", func(v *Task) {
			v.GoalAggregateAcceptance.Children[1].TaskID = v.GoalAggregateAcceptance.Children[0].TaskID
		}},
		{"wrong criterion", func(v *Task) { v.GoalAggregateAcceptance.Children[0].CriterionID = "integration" }},
		{"wrong integration", func(v *Task) { v.GoalAggregateAcceptance.IntegrationTaskID = "task_other" }},
		{"wrong decision instant", func(v *Task) { v.GoalAggregateAcceptance.AcceptedAt = parent.UpdatedAt }},
		{"extra workflow", func(v *Task) { v.WorkflowBinding = &WorkflowBinding{} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			invalid := next
			rr := *next.GoalAggregateAcceptance
			rr.Children = append([]GoalAggregateChildPinV1(nil), rr.Children...)
			invalid.GoalAggregateAcceptance = &rr
			c.edit(&invalid)
			if invalid.ValidateSchema() == nil {
				t.Fatal("invalid aggregate admitted", c.name)
			}
		})
	}
	r.Children[0].TaskID = "task_mutated"
	if next.ValidateSchema() != nil || next.GoalAggregateAcceptance.Children[0].TaskID != "task_a" {
		t.Fatal("caller alias mutated durable variant")
	}
}
