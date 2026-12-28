package app

import (
	"context"
	"testing"
	"time"
)

func TestGoalAggregateDecisionBoundaryV1(t *testing.T) {
	at := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	r := GoalAggregateAcceptanceReviewV1{Version: 1, ReviewOnly: true, Children: []GoalAggregateChildEvidenceV1{{AcceptedAt: at.Add(-time.Second)}}}
	var e error
	r.Digest, e = goalAggregateReviewDigestV1(r)
	if e != nil {
		t.Fatal(e)
	}
	d := GoalAggregateAcceptanceDecisionV1{ReviewDigest: r.Digest, AcceptedAt: at, Reason: "independent human acceptance", AllowComplete: true}
	if _, e = goalAggregateDecisionDigestV1(r, d); e != nil {
		t.Fatal(e)
	}
	for _, c := range []struct {
		now  time.Time
		want bool
	}{
		{at.Add(-time.Nanosecond), false}, {at, true}, {at.Add(5*time.Minute - time.Nanosecond), true}, {at.Add(5 * time.Minute), false},
	} {
		if goalAggregateDecisionFreshV1(d, c.now) != c.want {
			t.Fatal("absolute decision boundary", c)
		}
	}
	for _, change := range []func(*GoalAggregateAcceptanceDecisionV1){
		func(x *GoalAggregateAcceptanceDecisionV1) { x.AllowComplete = false },
		func(x *GoalAggregateAcceptanceDecisionV1) { x.AcceptedAt = at.Add(-time.Second) },
		func(x *GoalAggregateAcceptanceDecisionV1) { x.Reason = " " },
		func(x *GoalAggregateAcceptanceDecisionV1) { x.Reason = "line\nother" },
		func(x *GoalAggregateAcceptanceDecisionV1) { x.ReviewDigest = "other" },
	} {
		bad := d
		change(&bad)
		if _, e = goalAggregateDecisionDigestV1(r, bad); e == nil {
			t.Fatal("invalid decision accepted", bad)
		}
	}
	// Canceled or nil public contexts fail before touching a scope.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range []context.Context{nil, ctx} {
		if _, e = (Service{}).ReviewGoalAggregateAcceptanceV1(c, TaskScope{}, nil, nil, ""); e == nil {
			t.Fatal("review invalid context")
		}
		if _, e = (Service{}).ConfirmGoalAggregateAcceptanceV1(c, TaskScope{}, r, d); e == nil {
			t.Fatal("confirm invalid context")
		}
		if _, e = (Service{}).ReadGoalAggregateAcceptanceV1(c, TaskScope{}, "", 2, r.Digest, r.Digest); e == nil {
			t.Fatal("cold invalid context")
		}
	}
}
