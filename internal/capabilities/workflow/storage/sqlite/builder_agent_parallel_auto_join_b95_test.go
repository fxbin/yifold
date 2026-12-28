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

func sqliteAutoClaimB95(t *testing.T) (string, workflow.BuilderAgentParallelRootsClaimV1) {
	t.Helper()
	w, c := builderRootsSQLiteFixture(t)
	at, e := time.Parse(time.RFC3339Nano, c.ReviewedAt)
	if e != nil {
		t.Fatal(e)
	}
	n := c.Draft.Nodes[2]
	c.AutoJoin = &workflow.BuilderAgentParallelAutoJoinPermitV1{Mode: workflow.BuilderAgentParallelAutoJoinModeV1, AllowOriginalRootAnswers: true, Deadline: at.Add(time.Duration(c.MaxWallSeconds) * time.Second).Format(time.RFC3339Nano), TotalMaxModelRequests: 5, Join: workflow.BuilderAgentParallelRootClaimV1{StepID: n.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: workflow.BuilderAgentParallelGoalDigestV1(n.Goal), Allowance: 1}}
	c.ReviewDigest, e = workflow.BuilderAgentParallelReviewDigestV1(w, c)
	if e != nil {
		t.Fatal(e)
	}
	return w, c
}
func sqliteAutoDerivedJoinB95(t *testing.T, r workflow.BuilderAgentParallelRootsReservationV1) workflow.BuilderAgentParallelJoinClaimV1 {
	t.Helper()
	j := workflow.BuilderAgentParallelJoinClaimV1{RootClaimHash: r.Event.EventHash, ContextDigest: builderRootsSQLiteSHA("context"), ContextBytes: 64, ReviewedAt: r.Claim.ReviewedAt, ValidUntil: r.Claim.ValidUntil, AutoJoinGrantDigest: r.Claim.ReviewDigest}
	for i, root := range r.Claim.Claims {
		j.Roots[i] = workflow.BuilderAgentParallelAnswerProofV1{StepID: root.StepID, RunID: root.RunID, Sequence: 9, EventHash: strings.Repeat("a", 64), AnswerDigest: builderRootsSQLiteSHA(root.StepID), AnswerBytes: 8}
	}
	j.Claims[0] = r.Claim.AutoJoin.Join
	var e error
	j.ReviewDigest, e = workflow.BuilderAgentParallelJoinReviewDigestV1(r.WorkspaceHash, j)
	if e != nil {
		t.Fatal(e)
	}
	return j
}

// Synthetic coordinates are only durable reservations, not evidence of actual
// worker effects or human reviewed future answer. Real CLI E2E owns that.
func TestBuilderAgentParallelAutoJoinB95SQLiteOwnReservation(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "workflow.db")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	w, c := sqliteAutoClaimB95(t)
	stores := make([]*Store, 12)
	for i := range stores {
		stores[i], e = Open(path)
		if e != nil {
			t.Fatal(e)
		}
		defer stores[i].Close()
	}
	var wg sync.WaitGroup
	var wins atomic.Int32
	start := make(chan struct{})
	for _, st := range stores {
		wg.Add(1)
		go func(st *Store) {
			defer wg.Done()
			<-start
			r, e := st.ClaimBuilderAgentParallelRootsV1(ctx, w, c, c.ReviewDigest)
			if e == nil && r.Confirmed {
				wins.Add(1)
			}
		}(st)
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("root claim winners", wins.Load())
	}
	r, e := s.ReadBuilderAgentParallelRootsV1(ctx, w, c.LaunchID)
	if e != nil || r.Join != nil || r.Claim.AutoJoin == nil || r.Claim.AutoJoin.Join != c.AutoJoin.Join {
		t.Fatal(e)
	}
	ids := builderParallelReservedIdentitiesV1(r.Claim, r.Join)
	if len(ids) != 3 {
		t.Fatal("expected original three reservations")
	}
	future := c.AutoJoin.Join
	for _, id := range ids {
		yes, e := s.HasTaskParallelRunReservationV2(ctx, w, id.RunID)
		if e != nil || !yes {
			t.Fatal(id, e)
		}
	}
	// Actual legacy ordinary StepStarted cannot borrow future Run or creation ID.
	for i := 0; i < 2; i++ {
		other := appendCreated(t, s, workflow.ID("auto-future-ordinary-"+string(rune('a'+i))), w)[0]
		run, creation := domain.NewRunID(), domain.NewID("evt")
		if i == 0 {
			run = future.RunID
		} else {
			creation = future.CreationEventID
		}
		if _, e = s.Append(ctx, 1, workflow.EventDraft{WorkflowID: other.WorkflowID, WorkspaceHash: w, Type: workflow.EventStepStarted, Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "prepare", RunID: string(run), CreationEventID: creation})}); e == nil {
			t.Fatal("ordinary takeover future identity")
		}
	}
	// Reverse collision: pre-existing legitimate ordinary StepStarted then
	// newer auto future tuple tries to consume one of its two identity fields.
	legacy := appendCreated(t, s, workflow.ID("auto-existing-ordinary"), w)[0]
	legacyRun, legacyCreation := domain.NewRunID(), domain.NewID("evt")
	if _, e = s.Append(ctx, 1, workflow.EventDraft{WorkflowID: legacy.WorkflowID, WorkspaceHash: w, Type: workflow.EventStepStarted, Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "prepare", RunID: string(legacyRun), CreationEventID: legacyCreation})}); e != nil {
		t.Fatal("fixture legacy reservation", e)
	}
	for i := 0; i < 2; i++ {
		_, other := sqliteAutoClaimB95(t)
		other.LaunchID = "auto-over-legacy-" + string(rune('a'+i))
		if i == 0 {
			other.AutoJoin.Join.RunID = legacyRun
		} else {
			other.AutoJoin.Join.CreationEventID = legacyCreation
		}
		other.ReviewDigest, _ = workflow.BuilderAgentParallelReviewDigestV1(w, other)
		if _, e = s.ClaimBuilderAgentParallelRootsV1(ctx, w, other, other.ReviewDigest); e == nil {
			t.Fatal("auto took existing ordinary identity")
		}
	}
	for i := 0; i < 2; i++ {
		_, other := sqliteAutoClaimB95(t)
		other.LaunchID = "auto-future-other-" + string(rune('a'+i))
		if i == 0 {
			other.AutoJoin.Join.RunID = future.RunID
		} else {
			other.AutoJoin.Join.CreationEventID = future.CreationEventID
		}
		other.ReviewDigest, _ = workflow.BuilderAgentParallelReviewDigestV1(w, other)
		if _, e = s.ClaimBuilderAgentParallelRootsV1(ctx, w, other, other.ReviewDigest); e == nil {
			t.Fatal("other auto claim took original future identity")
		}
	}
	j := sqliteAutoDerivedJoinB95(t, r)
	bad := j
	bad.AutoJoinGrantDigest = ""
	bad.ReviewDigest, _ = workflow.BuilderAgentParallelJoinReviewDigestV1(w, bad)
	if _, e = s.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, bad, bad.ReviewDigest); e == nil {
		t.Fatal("manual join on auto root")
	}
	bad = j
	bad.Claims[0].RunID = domain.NewRunID()
	bad.ReviewDigest, _ = workflow.BuilderAgentParallelJoinReviewDigestV1(w, bad)
	if _, e = s.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, bad, bad.ReviewDigest); e == nil {
		t.Fatal("different Join identity")
	}
	wins.Store(0)
	start = make(chan struct{})
	for _, st := range stores {
		wg.Add(1)
		go func(st *Store) {
			defer wg.Done()
			<-start
			r, e := st.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, j, j.ReviewDigest)
			if e == nil && r.Confirmed {
				wins.Add(1)
			}
		}(st)
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("own consumption winners", wins.Load())
	}
	cold, e := s.ReadBuilderAgentParallelRootsV1(ctx, w, c.LaunchID)
	if e != nil || cold.Join == nil || cold.JoinEvent.Seq != 2 || cold.Join.Claims[0] != future {
		t.Fatal(e)
	}
	if len(builderParallelReservedIdentitiesV1(cold.Claim, cold.Join)) != 3 {
		t.Fatal("future counted twice")
	}
	for _, id := range ids {
		yes, e := s.HasTaskParallelRunReservationV2(ctx, w, id.RunID)
		if e != nil || !yes {
			t.Fatal(id, e)
		}
	}
	if _, e = s.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, j, j.ReviewDigest); e == nil {
		t.Fatal("repeated Join consumption")
	}
	if e = s.Check(ctx); e != nil {
		t.Fatal(e)
	}
}
