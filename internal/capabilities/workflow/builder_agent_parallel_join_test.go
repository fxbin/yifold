package workflow

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
)

func builderParallelJoinFixtureV1(t *testing.T, r BuilderAgentParallelRootsReservationV1, at time.Time) BuilderAgentParallelJoinClaimV1 {
	t.Helper()
	node := r.Claim.Draft.Nodes[2]
	c := BuilderAgentParallelJoinClaimV1{RootClaimHash: r.Event.EventHash, ContextDigest: builderParallelDigestV1("exact context"), ContextBytes: 64, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	for i, root := range r.Claim.Claims {
		c.Roots[i] = BuilderAgentParallelAnswerProofV1{StepID: root.StepID, RunID: root.RunID, Sequence: 9, EventHash: strings.Repeat("a", 64), AnswerDigest: builderParallelDigestV1(root.StepID), AnswerBytes: 8}
	}
	c.Claims[0] = BuilderAgentParallelRootClaimV1{StepID: node.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: builderParallelDigestV1(node.Goal), Allowance: 1}
	var e error
	c.ReviewDigest, e = BuilderAgentParallelJoinReviewDigestV1(r.WorkspaceHash, c)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestBuilderAgentParallelJoinV1PureChain(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelClaimFixture(t, at)
	first, e := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if e != nil {
		t.Fatal(e)
	}
	r, e := ProjectBuilderAgentParallelRootsV1([]Event{first})
	if e != nil || r.Join != nil || r.Decision != nil {
		t.Fatal(e)
	}
	j := builderParallelJoinFixtureV1(t, r, at.Add(time.Second))
	second, e := NewBuilderAgentParallelJoinEventV1(r, j, at.Add(time.Second))
	if e != nil {
		t.Fatal(e)
	}
	r2, e := ProjectBuilderAgentParallelRootsV1([]Event{first, second})
	if e != nil || r2.Join == nil || !reflect.DeepEqual(*r2.Join, j) || r2.Decision != nil || r2.Event.EventHash != first.EventHash {
		t.Fatal(e)
	}
	h := BuilderAgentParallelHumanDecisionV1{JoinClaimHash: second.EventHash, Join: BuilderAgentParallelAnswerProofV1{StepID: j.Claims[0].StepID, RunID: j.Claims[0].RunID, Sequence: 8, EventHash: strings.Repeat("b", 64), AnswerDigest: builderParallelDigestV1("join"), AnswerBytes: 4}, HumanStepID: c.Draft.Nodes[3].ID, Decision: "accepted", Note: "Explicit reviewed fixture", Actor: "human", ReviewedAt: at.Add(2 * time.Second).Format(time.RFC3339Nano), ValidUntil: at.Add(2*time.Second + 5*time.Minute).Format(time.RFC3339Nano)}
	h.ReviewDigest, _ = BuilderAgentParallelHumanReviewDigestV1(w, h)
	third, e := NewBuilderAgentParallelHumanEventV1(r2, h, at.Add(2*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	r3, e := ProjectBuilderAgentParallelRootsV1([]Event{first, second, third})
	if e != nil || r3.Decision == nil || !reflect.DeepEqual(*r3.Decision, h) {
		t.Fatal(e)
	}
	for _, chain := range [][]Event{{first, third}, {first, second, second}, {first, second, third, third}, {second}, {first, first}} {
		if _, e := ProjectBuilderAgentParallelRootsV1(chain); e == nil {
			t.Fatal("impossible chain accepted")
		}
	}
	if _, e := Project([]Event{first, second, third}); e == nil {
		t.Fatal("ordinary projection accepted new chain")
	}
	for _, mutate := range []func(*BuilderAgentParallelJoinClaimV1){func(c *BuilderAgentParallelJoinClaimV1) { c.Roots[0], c.Roots[1] = c.Roots[1], c.Roots[0] }, func(c *BuilderAgentParallelJoinClaimV1) { c.Claims[0].RunID = c.Roots[0].RunID }, func(c *BuilderAgentParallelJoinClaimV1) { c.Claims[0].Allowance = 2 }, func(c *BuilderAgentParallelJoinClaimV1) { c.ContextBytes = 1 }, func(c *BuilderAgentParallelJoinClaimV1) { c.RootClaimHash = strings.Repeat("f", 64) }} {
		bad := j
		mutate(&bad)
		bad.ReviewDigest, _ = BuilderAgentParallelJoinReviewDigestV1(w, bad)
		if _, e := NewBuilderAgentParallelJoinEventV1(r, bad, at.Add(time.Second)); e == nil {
			t.Fatal("invalid binding accepted")
		}
	}
	for _, mutate := range []func(*BuilderAgentParallelHumanDecisionV1){func(c *BuilderAgentParallelHumanDecisionV1) { c.Join.RunID = j.Roots[0].RunID }, func(c *BuilderAgentParallelHumanDecisionV1) { c.Actor = "machine" }, func(c *BuilderAgentParallelHumanDecisionV1) { c.Decision = "task_complete" }, func(c *BuilderAgentParallelHumanDecisionV1) { c.Note = "unsafe\nline" }} {
		bad := h
		mutate(&bad)
		bad.ReviewDigest, _ = BuilderAgentParallelHumanReviewDigestV1(w, bad)
		if _, e := NewBuilderAgentParallelHumanEventV1(r2, bad, at.Add(2*time.Second)); e == nil {
			t.Fatal("invalid human decision accepted")
		}
	}
	for _, bad := range []Event{second, third} {
		m := bad
		m.Payload = bytes.Replace(m.Payload, []byte(`"review_digest":`), []byte(`"Review_digest":`), 1)
		m.EventHash, _ = ComputeEventHash(m)
		if ValidateBuilderAgentParallelEventV1(m) == nil {
			t.Fatal("case alias accepted")
		}
	}
	if _, e := NewBuilderAgentParallelJoinEventV1(r, j, at.Add(time.Second+5*time.Minute)); e == nil {
		t.Fatal("expired join claim accepted")
	}
	if _, e := NewBuilderAgentParallelHumanEventV1(r2, h, at.Add(2*time.Second+5*time.Minute)); e == nil {
		t.Fatal("expired decision accepted")
	}
}
