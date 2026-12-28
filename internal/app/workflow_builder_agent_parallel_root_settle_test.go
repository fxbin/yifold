package app

import (
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

func TestBuilderRootSettlementDeadlineV1(t *testing.T) {
	start := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	cfg := config.Defaults()
	cfg.Budget.MaxWallTime = "12s"
	for _, tc := range []struct {
		wall                time.Duration
		valid, created, now time.Duration
		allow               bool
		want                time.Duration
	}{
		{10 * time.Second, 20 * time.Second, time.Second, 9 * time.Second, true, 10 * time.Second},
		{10 * time.Second, 20 * time.Second, time.Second, 10 * time.Second, false, 0},
		{20 * time.Second, 8 * time.Second, time.Second, 7 * time.Second, true, 8 * time.Second},
		{20 * time.Second, 20 * time.Second, time.Second, 13 * time.Second, false, 0},
		{20 * time.Second, 20 * time.Second, time.Second, 0, false, 0},
	} {
		r := workflow.BuilderAgentParallelRootsReservationV1{Event: workflow.Event{OccurredAt: start}, Claim: workflow.BuilderAgentParallelRootsClaimV1{ValidUntil: start.Add(tc.valid).Format(time.RFC3339Nano), MaxWallSeconds: int(tc.wall / time.Second)}}
		p := domain.RunProjection{CreatedAt: start.Add(tc.created), UpdatedAt: start.Add(tc.created)}
		end, e := builderRootSettlementDeadlineV1(r, p, cfg, start.Add(tc.now))
		if tc.allow {
			if e != nil || !end.Equal(start.Add(tc.want)) {
				t.Fatal(tc, end, e)
			}
		} else if e == nil {
			t.Fatal("stale or expired settled", tc)
		}
	}
}

// Marker presence alone excludes cold settlement; no interpretation of
// deadline or future Join identity can convert the original live grant.
func TestBuilderRootSettlementManualOnlyV1(t *testing.T) {
	r := workflow.BuilderAgentParallelRootsReservationV1{}
	if !builderRootManualSettlementAllowedV1(r) {
		t.Fatal("manual marker absent")
	}
	for _, permit := range []*workflow.BuilderAgentParallelAutoJoinPermitV1{
		{},
		{Mode: workflow.BuilderAgentParallelAutoJoinModeV1, AllowOriginalRootAnswers: true, Deadline: "2026-12-28T01:00:00Z"},
		{Mode: workflow.BuilderAgentParallelAutoJoinModeV1, AllowOriginalRootAnswers: true, Deadline: "2030-12-28T01:00:00Z"},
	} {
		r.Claim.AutoJoin = permit
		if builderRootManualSettlementAllowedV1(r) {
			t.Fatal("auto marker survives manual cold gate")
		}
	}
}
