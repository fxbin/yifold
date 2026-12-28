package app

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestCompletedGoalFollowupDraftProjectionV1(t *testing.T) {
	digest := func(ch string) string { return "sha256:" + strings.Repeat(ch, 64) }
	q := CompletedGoalFollowupQueryV1{SourceParentTaskID: "task-fixture", ResultRevision: 2, ReviewDigest: digest("a"), DecisionDigest: digest("b"), CriterionIDs: []string{"criterion-b", "criterion-a"}, Purpose: "New independent regression check", ProposedMaxModelRequests: 4, ProposedTotalModelRequests: 8}
	frozen, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{
		{ID: "criterion-a", Statement: "Original A criterion", Required: true, Checks: []string{"a"}},
		{ID: "criterion-b", Statement: "Original B criterion", Required: true, Checks: []string{"b", "all"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := GoalAggregateAcceptanceReceiptV1{DecisionDigest: q.DecisionDigest, Review: GoalAggregateAcceptanceReviewV1{ParentTaskID: q.SourceParentTaskID, ParentTaskRevision: 1, Digest: q.ReviewDigest, ParentAcceptanceDigest: frozen.Digest, ScopeDigest: digest("c"), WorkspaceHash: digest("d")}}
	for i, criterion := range frozen.Criteria {
		id := TaskID("child-" + criterion.ID)
		run := domain.RunID("run-" + criterion.ID)
		hash := strings.Repeat("e", 64)
		r.Review.Children = append(r.Review.Children, GoalAggregateChildEvidenceV1{
			Position: i + 1, Pin: task.GoalAggregateChildPinV1{TaskID: id, TaskRevision: 5, CriterionID: criterion.ID},
			// 原父 criterion 与真实子 criterion ID 可不同，不能伪造旧子身份。
			AcceptedCriterion: AcceptedTaskCriterion{WorkspaceHash: r.Review.WorkspaceHash, TaskID: id, TaskRevision: 5, CriterionID: "child-" + criterion.ID, ReviewRunID: string(run), ReviewSequence: 9, ReviewEventHash: hash, AcceptanceDigest: digest("f"), EvidenceSHA256: digest("1")},
			Review:            GoalAggregateRunAnchorV1{RunID: run, Terminal: workflow.RunAnchor{Sequence: 9, EventHash: hash}},
		})
	}
	view, err := projectCompletedGoalFollowupDraftV1(q, frozen, r, digest("2"), map[string]bool{"a": true, "all": true})
	if err != nil || !view.ReviewOnly || view.Status != "checks_missing" || !reflect.DeepEqual(view.CandidateAcceptance, frozen) || len(view.Items) != 2 || view.Items[0].Criterion.ID != "criterion-a" || !reflect.DeepEqual(view.Items[1].MissingChecks, []string{"b"}) || view.Items[0].Source.CriterionID != "child-criterion-a" || view.Items[0].Source.TaskID != r.Review.Children[0].Pin.TaskID {
		t.Fatal("projection mismatch", view, err)
	}
	encoded := view
	encoded.Digest = ""
	want, err := canonicaljson.Fingerprint("yifold.goal.completed-followup-draft.v1", encoded)
	if err != nil || want != view.Digest {
		t.Fatal("draft identity", err)
	}
	sub := q
	sub.CriterionIDs = []string{"criterion-b"}
	sub.ProposedTotalModelRequests = 4
	selected, err := projectCompletedGoalFollowupDraftV1(sub, frozen, r, digest("2"), map[string]bool{"b": true, "all": true})
	if err != nil || selected.Status != "drafted" || len(selected.Items) != 1 || selected.Items[0].Source != r.Review.Children[1].AcceptedCriterion || len(selected.CandidateAcceptance.Criteria) != 1 || selected.Digest == view.Digest {
		t.Fatal("selected subset mismatch", err)
	}
	for _, change := range []func(*CompletedGoalFollowupQueryV1){
		func(x *CompletedGoalFollowupQueryV1) { x.CriterionIDs = []string{"criterion-a", "criterion-a"} },
		func(x *CompletedGoalFollowupQueryV1) { x.CriterionIDs = []string{"criterion-a", "unknown"} },
		func(x *CompletedGoalFollowupQueryV1) { x.ProposedTotalModelRequests = 9 },
		func(x *CompletedGoalFollowupQueryV1) {
			x.ProposedMaxModelRequests = ^uint64(0)
			x.ProposedTotalModelRequests = ^uint64(0) - 1
		},
		func(x *CompletedGoalFollowupQueryV1) { x.Purpose = "\xff" },
		func(x *CompletedGoalFollowupQueryV1) { x.Purpose = "new\nother" },
		func(x *CompletedGoalFollowupQueryV1) { x.Purpose = strings.Repeat("x", 513) },
		func(x *CompletedGoalFollowupQueryV1) { x.Purpose = " " },
		func(x *CompletedGoalFollowupQueryV1) { x.DecisionDigest = digest("3") },
		func(x *CompletedGoalFollowupQueryV1) { x.ResultRevision = 1 },
	} {
		bad := q
		change(&bad)
		zero, e := projectCompletedGoalFollowupDraftV1(bad, frozen, r, digest("2"), nil)
		if e == nil || !reflect.DeepEqual(zero, CompletedGoalFollowupDraftV1{}) {
			t.Fatal("invalid query returned proposal", bad)
		}
	}
	broken := r
	broken.Review.Children = append([]GoalAggregateChildEvidenceV1(nil), r.Review.Children...)
	broken.Review.Children[0].AcceptedCriterion.ReviewEventHash = strings.Repeat("0", 64)
	if _, e := projectCompletedGoalFollowupDraftV1(q, frozen, broken, digest("2"), nil); e == nil {
		t.Fatal("forged source admitted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range []context.Context{nil, ctx} {
		if _, e := (Service{}).ReviewCompletedGoalFollowupDraftV1(c, TaskScope{}, q); e == nil {
			t.Fatal("invalid context")
		}
	}
}
