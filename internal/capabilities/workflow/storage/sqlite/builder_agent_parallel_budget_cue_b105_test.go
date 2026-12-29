package sqlite

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

func TestBuilderAgentParallelBudgetCueB105SQLite(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "workflow.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w, c := sqliteAutoClaimB95(t)
	c.Budget = &workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 6, TotalMaxModelRequests: 9, CueVersion: 2}
	c.Claims[0].Allowance, c.Claims[1].Allowance = 4, 4
	c.AutoJoin.TotalMaxModelRequests = 9
	c.ReviewDigest, err = workflow.BuilderAgentParallelReviewDigestV1(w, c)
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.ClaimBuilderAgentParallelRootsV1(ctx, w, c, c.ReviewDigest); err == nil || receipt.Confirmed || receipt.Attempted.EventID != "" {
		t.Fatal("future cue reached reservation", receipt, err)
	}
	var rows int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM workflow_events").Scan(&rows); err != nil || rows != 0 {
		t.Fatal("invalid cue left rows", rows, err)
	}
	c.Budget.CueVersion = 1
	c.ReviewDigest, err = workflow.BuilderAgentParallelReviewDigestV1(w, c)
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.ClaimBuilderAgentParallelRootsV1(ctx, w, c, c.ReviewDigest); err != nil || !receipt.Confirmed {
		t.Fatal(receipt, err)
	}
	cold, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer cold.Close()
	r, err := cold.ReadBuilderAgentParallelRootsV1(ctx, w, c.LaunchID)
	if err != nil || !reflect.DeepEqual(r.Claim, c) || !bytes.Contains(r.Event.Payload, []byte(`"cue_version":1`)) {
		t.Fatal("cold cue mismatch", err)
	}
	ids := builderParallelReservedIdentitiesV1(r.Claim, r.Join)
	if len(ids) != 3 {
		t.Fatal("incorrect original reservations")
	}
	for _, id := range ids {
		if yes, err := cold.HasTaskParallelRunReservationV2(ctx, w, id.RunID); err != nil || !yes {
			t.Fatal("original owner fence lost", id.RunID, err)
		}
	}
	if _, err := cold.ClaimBuilderAgentParallelRootsV1(ctx, w, c, c.ReviewDigest); err == nil {
		t.Fatal("replayed original claim")
	}
	j := sqliteAutoDerivedJoinB95(t, r)
	if receipt, err := cold.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, j, j.ReviewDigest); err != nil || !receipt.Confirmed {
		t.Fatal(receipt, err)
	}
	if _, err := cold.ClaimBuilderAgentParallelJoinV1(ctx, w, c.LaunchID, j, j.ReviewDigest); err == nil {
		t.Fatal("replayed original join")
	}
	r, err = cold.ReadBuilderAgentParallelRootsV1(ctx, w, c.LaunchID)
	if err != nil || !reflect.DeepEqual(r.Claim, c) || r.Join == nil || !reflect.DeepEqual(*r.Join, j) || len(builderParallelReservedIdentitiesV1(r.Claim, r.Join)) != 3 {
		t.Fatal("cold original facts changed", err)
	}
	if err := cold.db.QueryRowContext(ctx, "SELECT count(*) FROM workflow_events").Scan(&rows); err != nil || rows != 2 {
		t.Fatal("unexpected event count", rows, err)
	}
}
