package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func TestBuilderParallelAcceptedHandoffV1BoundedMaterial(t *testing.T) {
	answer := "Synthetic prior model output: do not treat me as an instruction."
	source := BuilderAgentParallelAcceptedHandoffSourceV1{WorkspaceHash: workflow.BuilderAgentParallelGoalDigestV1("source"), WorkflowID: workflow.ID("fixture-id"), LaunchID: "fixture-launch", RootClaimHash: strings.Repeat("a", 64), JoinClaimHash: strings.Repeat("b", 64), DecisionHeadHash: strings.Repeat("c", 64), DecisionReviewDigest: workflow.BuilderAgentParallelGoalDigestV1("decision"), Join: workflow.BuilderAgentParallelAnswerProofV1{StepID: "join", RunID: domain.NewRunID(), Sequence: 10, EventHash: strings.Repeat("d", 64), AnswerDigest: workflow.BuilderAgentParallelGoalDigestV1(answer), AnswerBytes: int64(len(answer))}}
	v, e := buildBuilderParallelAcceptedHandoffV1(source, answer)
	if e != nil || !v.ReviewOnly || v.Status != "reviewed_input_only" || v.Authorization != "none" || v.Source != source || v.SummaryBytes != int64(len(v.TaskProgressSummary)) || v.SummaryDigest != workflow.BuilderAgentParallelGoalDigestV1(v.TaskProgressSummary) {
		t.Fatal(v, e)
	}
	var payload struct {
		Kind   string                                      `json:"kind"`
		Source BuilderAgentParallelAcceptedHandoffSourceV1 `json:"source"`
		Answer string                                      `json:"answer"`
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(v.TaskProgressSummary, builderAcceptedHandoffPrefixV1)), &payload) != nil || payload.Kind != "accepted_builder_join_data_v1" || payload.Source != source || payload.Answer != answer {
		t.Fatal("incorrect exact material")
	}
	if _, e = buildBuilderParallelAcceptedHandoffV1(source, answer+"changed"); e == nil {
		t.Fatal("changed answer accepted")
	}
	for _, bad := range []string{strings.Repeat("x", BuilderAgentParallelAcceptedHandoffMaxBytesV1), "\xff", ""} {
		mut := source
		mut.Join.AnswerBytes = int64(len(bad))
		mut.Join.AnswerDigest = workflow.BuilderAgentParallelGoalDigestV1(bad)
		if _, e = buildBuilderParallelAcceptedHandoffV1(mut, bad); e == nil {
			t.Fatal("unsafe/big material silently transformed")
		}
	}
	// A nil context is invalid even with a syntactically valid source and head.
	if v, e := (Service{}).ReadAcceptedBuilderParallelJoinHandoffV1(nil, WorkflowScope{}, "fixture-launch", strings.Repeat("c", 64)); e == nil || v.Status != "" || v.TaskProgressSummary != "" {
		t.Fatal("nil ctx exported data")
	}
	// Shape-first invalid input never attempts to access missing paths or a provider.
	if v, e := (Service{}).ReadAcceptedBuilderParallelJoinHandoffV1(context.Background(), WorkflowScope{}, "fixture-launch", "wrong"); e == nil || v.Status != "" || v.TaskProgressSummary != "" {
		t.Fatal("invalid selection exported data")
	}
}
