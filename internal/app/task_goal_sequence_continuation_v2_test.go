package app

import (
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func seqV2SHA(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func seqV2FixtureReview(t *testing.T) GoalSequenceContinuationReviewV2 {
	t.Helper()
	r := GoalSequenceContinuationReviewV2{Version: 2, ReviewOnly: true, ScopeDigest: seqV2SHA("a"), GoalDigest: seqV2SHA("b"), FirstMaxModelRequests: 5, TotalMaxModelRequests: 15, FirstChildCriterionID: "a"}
	r.Original.Version = goalHandoffVersion
	p := &r.Original.Checkpoint
	p.GoalTaskID = "goal_fixture"
	p.GoalRevision = 1
	p.SequenceVersion = goalSequenceVersion
	p.SequenceDigest = seqV2SHA("c")
	p.Total = 3
	p.Status = goalNextBlocked
	p.TaskID = "task_a"
	p.CriterionID = "a"
	p.ReviewOnly = true
	for _, n := range []string{"a", "b", "c"} {
		r.Original.Sequence.Candidates = append(r.Original.Sequence.Candidates, goalNextCandidate{TaskID: TaskID("task_" + n), CriterionID: n, Plan: TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: seqV2SHA(n)}})
	}
	r.First = GoalSequenceSourceAnchorV2{TaskID: "task_a", ActiveRevision: 3, WorkflowID: "wf_a", BindingDigest: seqV2SHA("d"), WorkerRunID: "run_a", WorkerCreationEventID: "event_a", WorkerCreationEventHash: strings.Repeat("e", 64)}
	for i, n := range []string{"b", "c"} {
		c := r.Original.Sequence.Candidates[i+1]
		r.Tail[i] = GoalSequenceTailItemV2{Ordinal: i + 2, TaskID: c.TaskID, CriterionID: n, ChildCriterionID: n}
		a := &r.Tail[i].Admission
		a.TaskID = c.TaskID
		a.Anchor = c.Plan
		a.MaxModelRequests = 5
		a.ConfigFingerprint = seqV2SHA("f")
	}
	var e error
	r.Digest, e = goalSequenceContinuationDigestV2(r)
	if e != nil {
		t.Fatal(e)
	}
	if !goalSequenceReviewValidV2(r) {
		t.Fatal("invalid synthetic test review")
	}
	return r
}
func TestGoalSequenceV2ExactAggregateAndOriginalDecision(t *testing.T) {
	for _, c := range []struct {
		a, b, c, total uint64
		ok             bool
	}{
		{5, 5, 5, 15, true}, {5, 5, 5, 14, false}, {5, 5, 5, 16, false}, {0, 5, 5, 10, false}, {5, 0, 5, 10, false}, {5, 5, 0, 10, false},
		{1, 1, taskDeliverySelectionMaxJSInteger - 2, taskDeliverySelectionMaxJSInteger, true},
		{1, 1, taskDeliverySelectionMaxJSInteger - 1, taskDeliverySelectionMaxJSInteger + 1, false}, {^uint64(0), 1, 1, 2, false},
	} {
		if got := goalSequenceBudgetV2(c.a, c.b, c.c, c.total); got != c.ok {
			t.Fatal("aggregate changed", c, got)
		}
	}
	r := seqV2FixtureReview(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d := GoalSequenceContinuationDecisionV2{ReviewDigest: r.Digest, AcceptedAt: at, ExpiresAt: at.Add(goalContinuationTTL), Reason: "一次原三项有限授权"}
	a, e := GoalSequenceContinuationGrantDigestV2(r, d)
	if e != nil || !validResidentDigest(a) {
		t.Fatal("historical digest", e)
	}
	if again, e := GoalSequenceContinuationGrantDigestV2(r, d); e != nil || again != a {
		t.Fatal("same historical decision changed digest", e)
	}
	for _, change := range []func(*GoalSequenceContinuationDecisionV2){
		func(x *GoalSequenceContinuationDecisionV2) { x.ExpiresAt = x.ExpiresAt.Add(time.Nanosecond) },
		func(x *GoalSequenceContinuationDecisionV2) { x.AcceptedAt = x.AcceptedAt.Add(time.Nanosecond) },
		func(x *GoalSequenceContinuationDecisionV2) { x.ReviewDigest = "other" },
	} {
		bad := d
		change(&bad)
		if _, e = GoalSequenceContinuationGrantDigestV2(r, bad); e == nil {
			t.Fatal("altered decision accepted")
		}
	}
	old, e := goalDeferredGrantDecision(GoalDeferredContinuationReviewV1{Digest: r.Digest}, d)
	if e != nil || old.GrantDigest == a {
		t.Fatal("V1/V2 grant identity accidentally interchangeable")
	}
	v1 := GoalDeferredContinuationReviewV1{}
	v1.OriginalA.Checkpoint = r.Original.Checkpoint
	gn, an := goalDeferredNames(v1)
	g2, a2 := goalSequenceGrantNamesV2(r)
	if gn != g2 || an != a2 {
		t.Fatal("original grant namespace fragmented")
	}
	for i := 1; i <= 2; i++ {
		v1r := GoalContinuationReviewV1{}
		v1r.Next.Checkpoint = r.Original.Checkpoint
		v1r.Next.Checkpoint.CriterionID = r.Tail[i-1].CriterionID
		if goalContinuationClaimNameV1(v1r) != goalSequenceClaimNameV2(r, i) {
			t.Fatal("original per-criterion claim namespace fragmented")
		}
	}
}
func TestGoalSequenceV2ClaimBindsExactOrderedPrefixAndOriginalDecision(t *testing.T) {
	r := seqV2FixtureReview(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d := GoalSequenceContinuationDecisionV2{ReviewDigest: r.Digest, AcceptedAt: at, ExpiresAt: at.Add(goalContinuationTTL), Reason: "明确有限原三阶段"}
	rec, e := goalSequenceGrantDecisionV2(r, d)
	if e != nil {
		t.Fatal(e)
	}
	pin := goalSequenceGrantPinV2{record: rec}
	proof := func(i int) goalSequenceAcceptedProofV2 {
		source := r.First
		if i == 1 {
			source = GoalSequenceSourceAnchorV2{TaskID: "task_b", ActiveRevision: 3, WorkflowID: workflow.ID("wf_b"), BindingDigest: seqV2SHA("d"), WorkerRunID: "run_b", WorkerCreationEventID: "event_b", WorkerCreationEventHash: strings.Repeat("e", 64)}
		}
		c := goalSequenceAcceptedProofV2{Source: source, ChildCriterionID: r.Original.Sequence.Candidates[i].CriterionID, TaskDigest: seqV2SHA("a"), WorkflowSequence: 10, WorkflowHead: strings.Repeat("b", 64)}
		c.Runs = [3]goalSequenceRunAnchorV2{{RunID: source.WorkerRunID, Sequence: 9, EventHash: strings.Repeat("c", 64)}, {RunID: domain.RunID("program_" + string(source.TaskID)), Sequence: 9, EventHash: strings.Repeat("d", 64)}, {RunID: domain.RunID("review_" + string(source.TaskID)), Sequence: 9, EventHash: strings.Repeat("e", 64)}}
		return c
	}
	claim := goalSequenceStageClaimV2{Version: 2, GrantDigest: rec.GrantDigest, ReviewDigest: r.Digest, Ordinal: 3, TaskID: "task_c", CriterionID: "c", Decision: d, Prefix: []goalSequenceAcceptedProofV2{proof(0), proof(1)}}
	claim.StageDigest, e = goalSequenceStageDigestV2(claim)
	if e != nil || !goalSequenceStageClaimValidV2(r, pin, 2, claim) {
		t.Fatal("valid C claim rejected", e)
	}
	for _, n := range []string{"wrong original time", "wrong reason", "missing A", "swap A B", "different worker", "different stage", "duplicate run", "wrong physical goal grant"} {
		t.Run(n, func(t *testing.T) {
			changed := claim
			changed.Prefix = append([]goalSequenceAcceptedProofV2{}, claim.Prefix...)
			switch n {
			case "wrong original time":
				changed.Decision.AcceptedAt = changed.Decision.AcceptedAt.Add(time.Nanosecond)
			case "wrong reason":
				changed.Decision.Reason = "different"
			case "missing A":
				changed.Prefix = changed.Prefix[1:]
			case "swap A B":
				changed.Prefix[0], changed.Prefix[1] = changed.Prefix[1], changed.Prefix[0]
			case "different worker":
				changed.Prefix[0].Source.WorkerRunID = "other"
			case "different stage":
				changed.Ordinal = 2
			case "duplicate run":
				changed.Prefix[1].Runs[2].RunID = changed.Prefix[1].Runs[1].RunID
			case "wrong physical goal grant":
				changed.GrantDigest = seqV2SHA("a")
			}
			var e error
			changed.StageDigest, e = goalSequenceStageDigestV2(changed)
			if e != nil || goalSequenceStageClaimValidV2(r, pin, 2, changed) {
				t.Fatal("mismatched stage claim accepted", e)
			}
		})
	}
}
