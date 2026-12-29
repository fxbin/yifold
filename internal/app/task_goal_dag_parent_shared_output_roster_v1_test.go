//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type b217Fixture struct {
	f       goalDAGPreviewFixtureV1
	a       *goalDAGParentActivationV1
	genesis goalDAGParentActivationResultV1
	roster  task.GoalDAGParentNativeRosterV1
	limits  []goalDAGParentRosterOutputLimitV1
	intent  *goalDAGParentRosterBudgetIntentV1
	review  goalDAGParentRosterBudgetReviewV1
	calls   int
}

func b217New(t *testing.T) *b217Fixture {
	t.Helper()
	f := goalDAGPreviewFixture(t, 2)
	for _, i := range f.items {
		if e := os.Chmod(i.Scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	preview, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	a, r := b206Intent(t, f, preview, time.Hour, func(context.Context, goalDAGParentActivationReviewV1) error { return nil })
	genesis, e := f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest)
	if e != nil || !genesis.Confirmed {
		t.Fatal(e)
	}
	m := genesis.Current.GoalDAGParentAuthority.Mandate
	var members []task.GoalDAGParentNativeMemberV1
	for i, n := range m.Graph.Nodes {
		d, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		w := task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: contract.SharedModelOutputWorkerV1, ConfigFingerprint: b191Digest(string(rune('1' + i))), ToolManifestDigest: b191Digest(string(rune('3' + i)))}, CreationEventID: domain.NewID("evt"), NodeDigest: d, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: n.MaxModelRequests - 1, PatchLeaf: &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}}
		members = append(members, w)
		r := w
		r.Subject.Role = contract.SharedModelOutputReviewerV1
		r.Subject.RunID = string(domain.NewRunID())
		r.Subject.SessionID = domain.NewID("session")
		r.Subject.ConfigFingerprint = b191Digest(string(rune('5' + i)))
		r.Subject.ToolManifestDigest = b191Digest(string(rune('7' + i)))
		r.CreationEventID = domain.NewID("evt")
		r.PatchLeaf = nil
		r.MaxModelRequests = 1
		members = append(members, r)
	}
	roster, e := task.NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal(e)
	}
	b := &b217Fixture{f: f, a: a, genesis: genesis, roster: roster}
	for _, m := range roster.Members {
		d, e := m.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		b.limits = append(b.limits, goalDAGParentRosterOutputLimitV1{NativeCoordinateDigest: d, MinRequestOutput: 1, MaxRequestOutput: 32768})
	}
	b.intent, e = f.svc.newGoalDAGParentRosterBudgetIntentV1(t.Context(), a, genesis, roster, 262144, 65536, true, b.limits, 30*time.Minute, func(_ context.Context, x goalDAGParentRosterBudgetReviewV1) error {
		b.calls++
		if !reflect.DeepEqual(x.Roster, b.roster) {
			t.Fatal("auth wrong native roster")
		}
		return nil
	}, func(context.Context, task.ID) (os.FileInfo, error) { return nil, nil })
	if e != nil {
		t.Fatal(e)
	}
	b.review, e = b.intent.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func (b *b217Fixture) issue(t *testing.T) *goalDAGParentRosterBudgetOwnerV1 {
	t.Helper()
	o, e := b.f.svc.issueGoalDAGParentRosterBudgetV1(t.Context(), b.intent, b.review.Budget.Challenge, nil)
	if e != nil || o == nil || b.calls != 1 {
		t.Fatal("issue", e, b.calls)
	}
	return o
}
func (b *b217Fixture) claimIntent(t *testing.T, o *goalDAGParentRosterBudgetOwnerV1, index int, auth goalDAGParentClaimAuthenticateV1) (*goalDAGParentClaimIntentV1, goalDAGParentClaimReviewV1) {
	t.Helper()
	row := *o.budget.current.Load()
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil {
		t.Fatal(e)
	}
	i, e := b.f.svc.newGoalDAGParentClaimIntentV1(t.Context(), b.a, b.genesis, row.Revision, v.HeadDigest, b.f.items[index], auth)
	if e != nil {
		t.Fatal("native claim intent", e)
	}
	r, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return i, r
}
func TestGoalDAGParentRosterBudgetB217StaticNativeClaims(t *testing.T) {
	b := b217New(t)
	childScopes := []TaskScope{b.f.items[0].Scope, b.f.items[1].Scope}
	beforeChildren := goalDAGSnapshotV1(t, childScopes...)
	copy := b.review
	copy.Roster.Members[0].Subject.RunID = string(domain.NewRunID())
	copy.Budget.Review.Participants[0].RunID = domain.NewRunID()
	o := b.issue(t)
	row := *o.budget.current.Load()
	if b.roster.ValidateSharedOutput(row.GoalDAGParentAuthority.Mandate, o.budget.mandate) != nil {
		t.Fatal("different roster in current budget")
	}
	for n := range b.f.items {
		result, e := o.claimAndAdoptV1(t.Context(), b.f.svc, b.f.items[n], func(context.Context, goalDAGParentClaimReviewV1) error { return nil })
		if e != nil || !result.Confirmed {
			t.Fatal("native claim and exact own adoption", e)
		}
		if !reflect.DeepEqual(*o.budget.current.Load(), result.Current) {
			t.Fatal("owner current not original native row")
		}
	}
	row = *o.budget.current.Load()
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || v.ActiveSlots != 2 || len(v.Claims) != 2 || v.SharedOutput == nil || v.SharedOutput.Head.Sequence != 0 || v.SharedOutput.ReservedRequests != 0 {
		t.Fatal(v, e)
	}
	sources, e := o.budget.sources(t.Context())
	if e != nil || len(sources) != 4 {
		t.Fatal(e)
	}
	for _, s := range sources {
		if s.State != workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1 || len(s.Events) != 0 {
			t.Fatal("factual claim inferred Run")
		}
	}
	if !reflect.DeepEqual(beforeChildren, goalDAGSnapshotV1(t, childScopes...)) {
		t.Fatal("actual claim changed original child Task/Workflow/Run")
	}
}
func TestGoalDAGParentRosterBudgetB217NoFailedWitnessAdoption(t *testing.T) {
	b := b217New(t)
	o := b.issue(t)
	bad, badReview := b.claimIntent(t, o, 0, func(context.Context, goalDAGParentClaimReviewV1) error { return errors.New("synthetic deny") })
	good, goodReview := b.claimIntent(t, o, 0, func(context.Context, goalDAGParentClaimReviewV1) error { return nil })
	if r, e := b.f.svc.claimGoalDAGParentRootV1(t.Context(), bad, badReview.ChallengeID, badReview.ParentHead); e == nil || r.Confirmed {
		t.Fatal("denial became claim")
	}
	actual, e := b.f.svc.claimGoalDAGParentRootV1(t.Context(), good, goodReview.ChallengeID, goodReview.ParentHead)
	if e != nil || !actual.Confirmed {
		t.Fatal(e)
	}
	if e = o.adoptClaimV1(t.Context(), b.f.svc, &goalDAGParentRosterClaimWitnessV1{owner: o, intent: bad, result: actual}); e == nil {
		t.Fatal("failed B211 witness adopted another exact successful CAS")
	}
	if reflect.DeepEqual(*o.budget.current.Load(), actual.Current) {
		t.Fatal("unwitnessed row silently refreshed")
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(t.Context(), o.budget.parentPin, actual.Current.ID, actual.AttemptedRevision, actual.AttemptedHead)
	if e != nil || !reflect.DeepEqual(cold, actual.Current) {
		t.Fatal("actual native claim lost", e)
	}
	calls := 0
	if _, e = o.claimAndAdoptV1(t.Context(), b.f.svc, b.f.items[1], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil }); e == nil || calls != 0 {
		t.Fatal("stale owner inferred latest claim")
	}

}
func TestGoalDAGParentRosterBudgetB217StrictDerivation(t *testing.T) {
	b := b217New(t)
	m := b.genesis.Current.GoalDAGParentAuthority.Mandate
	for _, kind := range []string{"missing reviewer", "wrong reviewer coordinate", "duplicate limit", "missing limit", "invalid cap", "foreign roster"} {
		t.Run(kind, func(t *testing.T) {
			r, e := cloneGoalDAGParentNativeRosterV1(m, b.roster)
			if e != nil {
				t.Fatal(e)
			}
			limits := append([]goalDAGParentRosterOutputLimitV1(nil), b.limits...)
			switch kind {
			case "missing reviewer":
				var w []task.GoalDAGParentNativeMemberV1
				for _, x := range r.Members {
					if x.Subject.Role == contract.SharedModelOutputWorkerV1 {
						w = append(w, x)
					}
				}
				r, e = task.NewGoalDAGParentNativeRosterV1(m, w)
				if e != nil {
					t.Fatal(e)
				}
			case "wrong reviewer coordinate":
				for i, x := range r.Members {
					if x.Subject.Role == contract.SharedModelOutputReviewerV1 {
						r.Members[i].Subject.SessionID = domain.NewID("session")
						break
					}
				}
				r, e = task.NewGoalDAGParentNativeRosterV1(m, r.Members)
				if e != nil {
					t.Fatal(e)
				}
			case "duplicate limit":
				limits[1] = limits[0]
			case "missing limit":
				limits = limits[:len(limits)-1]
			case "invalid cap":
				limits[0].MinRequestOutput = 0
			case "foreign roster":
				r.ParentMandateDigest = b191Digest("f")
			}
			if _, _, e = goalDAGParentRosterSharedReviewV1(m, r, 262144, 65536, true, limits); e == nil {
				t.Fatal(kind)
			}
		})
	}
}
