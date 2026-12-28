package sqlite

import (
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// Coordinates are synthetic here: tests purely durable reservation and CAS,
// not whether either original Run executed. Actual CLI E2E owns that evidence.
func TestBuilderAgentParallelJoinV1SQLiteCASAndReservation(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "workflow.db")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	w, c := builderRootsSQLiteFixture(t)
	receipt, e := s.ClaimBuilderAgentParallelRootsV1(ctx, w, c, c.ReviewDigest)
	if e != nil || !receipt.Confirmed {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	j := workflow.BuilderAgentParallelJoinClaimV1{RootClaimHash: receipt.Attempted.EventHash, ContextDigest: builderRootsSQLiteSHA("context"), ContextBytes: 64, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	for i, r := range c.Claims {
		j.Roots[i] = workflow.BuilderAgentParallelAnswerProofV1{StepID: r.StepID, RunID: r.RunID, Sequence: 9, EventHash: strings.Repeat("a", 64), AnswerDigest: builderRootsSQLiteSHA(r.StepID), AnswerBytes: 8}
	}
	node := c.Draft.Nodes[2]
	j.Claims[0] = workflow.BuilderAgentParallelRootClaimV1{StepID: node.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: workflow.BuilderAgentParallelGoalDigestV1(node.Goal), Allowance: 1}
	j.ReviewDigest, _ = workflow.BuilderAgentParallelJoinReviewDigestV1(w, j)
	if _, e = s.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, j, "wrong"); e == nil {
		t.Fatal("wrong review allowed")
	}
	stores := make([]*Store, 12)
	for i := range stores {
		stores[i], e = Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer stores[i].Close()
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for _, st := range stores {
		wg.Add(1)
		go func(st *Store) {
			defer wg.Done()
			receipt, e := st.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, j, j.ReviewDigest)
			if e == nil && receipt.Confirmed {
				wins.Add(1)
			}
		}(st)
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("Join winners", wins.Load())
	}
	cold, e := s.ReadBuilderAgentParallelRootsV1(ctx, w, c.LaunchID)
	if e != nil || cold.JoinEvent == nil || cold.JoinEvent.Seq != 2 || cold.Event.EventHash != receipt.Attempted.EventHash || cold.Decision != nil {
		t.Fatal(cold, e)
	}
	for _, id := range []domain.RunID{c.Claims[0].RunID, c.Claims[1].RunID, j.Claims[0].RunID} {
		yes, e := s.HasTaskParallelRunReservationV2(ctx, w, id)
		if e != nil || !yes {
			t.Fatal(id, e)
		}
	}
	other := appendCreated(t, s, workflow.ID("join-ordinary-collision"), w)[0]
	if _, e = s.Append(ctx, 1, workflow.EventDraft{WorkflowID: other.WorkflowID, WorkspaceHash: w, Type: workflow.EventStepStarted, Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "prepare", RunID: string(j.Claims[0].RunID), CreationEventID: j.Claims[0].CreationEventID})}); e == nil {
		t.Fatal("ordinary Join takeover")
	}
	if _, e = s.Append(ctx, 2, workflow.EventDraft{WorkflowID: cold.WorkflowID, WorkspaceHash: w, Type: workflow.EventStepStarted, Payload: mustPayload(t, workflow.StepStartedPayload{StepID: node.ID})}); e == nil {
		t.Fatal("ordinary Join chain append")
	}
	at = time.Now().UTC()
	h := workflow.BuilderAgentParallelHumanDecisionV1{JoinClaimHash: cold.JoinEvent.EventHash, Join: workflow.BuilderAgentParallelAnswerProofV1{StepID: node.ID, RunID: j.Claims[0].RunID, Sequence: 8, EventHash: strings.Repeat("b", 64), AnswerDigest: builderRootsSQLiteSHA("join"), AnswerBytes: 4}, HumanStepID: c.Draft.Nodes[3].ID, Decision: "accepted", Note: "Explicit fixture review", Actor: "human", ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	h.ReviewDigest, _ = workflow.BuilderAgentParallelHumanReviewDigestV1(w, h)
	wins.Store(0)
	for _, st := range stores {
		wg.Add(1)
		go func(st *Store) {
			defer wg.Done()
			receipt, e := st.DecideBuilderAgentParallelHumanV1(ctx, w, c.LaunchID, h, h.ReviewDigest)
			if e == nil && receipt.Confirmed {
				wins.Add(1)
			}
		}(st)
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("Human winners", wins.Load())
	}
	cold, e = s.ReadBuilderAgentParallelRootsV1(ctx, w, c.LaunchID)
	if e != nil || cold.DecisionEvent == nil || cold.DecisionEvent.Seq != 3 || cold.Decision.Decision != "accepted" || cold.Join.Claims[0] != j.Claims[0] {
		t.Fatal(cold, e)
	}
	if e = s.Check(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, j, j.ReviewDigest); e == nil {
		t.Fatal("Join replay")
	}
	if _, e = s.db.ExecContext(ctx, `UPDATE workflow_events SET payload_json=? WHERE workflow_id=? AND seq=2`, []byte(`{}`), cold.WorkflowID); e != nil {
		t.Fatal(e)
	}
	for _, id := range []domain.RunID{c.Claims[0].RunID, c.Claims[1].RunID, j.Claims[0].RunID} {
		if _, e = s.HasTaskParallelRunReservationV2(ctx, w, id); e == nil {
			t.Fatal("corrupt Join made reserved ID available")
		}
	}
}
