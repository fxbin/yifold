//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

func b258Intent(t *testing.T, b b219Fixture, auth goalDAGParentScopedAuthenticateV1) (*goalDAGParentScopedIntentV1, goalDAGParentScopedReviewV1) {
	t.Helper()
	i, e := b.f.svc.newGoalDAGParentScopedCohortBirthIntentV1(t.Context(), b.a, b.g, b.roster, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, time.Minute, auth)
	if e != nil {
		t.Fatal(e)
	}
	r, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return i, r
}
func TestNativeScopeBirthReviewB258Actual(t *testing.T) {
	b := b219New(t)
	before := b.childSnapshot(t)
	calls := 0
	i, r := b258Intent(t, b, func(_ context.Context, x goalDAGParentScopedReviewV1) error {
		calls++
		if !x.CohortBirthRequired || x.SelectionReviewDigest == "" || x.SelectionReviewDigest == x.ReviewDigest || !reflect.DeepEqual(x.Roster, b.roster) {
			t.Fatal("wrong review")
		}
		x.CohortBirthRequired = false
		x.SelectionReviewDigest = "untrusted"
		x.Roster.Members[0].PatchLeaf.Path = "untrusted"
		return nil
	})
	if !r.CohortBirthRequired || r.SelectionReviewDigest == "" || r.SelectionReviewDigest == r.ReviewDigest {
		t.Fatal("selection not distinct")
	}
	if o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil); e == nil || o != nil || calls != 0 || !i.absent() || !reflect.DeepEqual(b.current(t), b.g.Current) {
		t.Fatal("old digest accepted")
	}
	r.CohortBirthRequired = false
	r.Roster.Members[0].PatchLeaf.Path = "presentation drift"
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.SelectionReviewDigest, nil)
	if e != nil || o == nil || calls != 1 || !o.cohortBirthReviewedV1() {
		t.Fatal("actual native new issuance", e, calls)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(o.current)
	if e != nil || v.Sequence != 3 || len(v.Claims) != 0 || v.NativeScope == nil || !v.NativeScope.Selection.CohortBirthRequired || v.NativeScope.OwedBirthSlots != 1 || v.NativeScope.Birth != nil || o.grant.ReviewDigest != r.ReviewDigest {
		t.Fatal("durable selected reserve", e)
	}
	if !reflect.DeepEqual(o.current, b.current(t)) || !reflect.DeepEqual(before, b.childSnapshot(t)) {
		t.Fatal("original changed")
	}
	ledger, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), i.path, o.pin, o.grant, o.head)
	if e != nil || len(ledger.Events) != 0 || ledger.Snapshot.Head != o.head {
		t.Fatal("original genesis", e)
	}
	if o2, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.SelectionReviewDigest, nil); e == nil || o2 != nil || calls != 1 {
		t.Fatal("reissued")
	}
}
func TestNativeScopeBirthReviewB258OldUndecorated(t *testing.T) {
	b := b219New(t)
	i, r := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error { return nil })
	type oldReview struct {
		Roster                                                                                             task.GoalDAGParentNativeRosterV1
		Review                                                                                             contract.ScopedPermissionReviewV1
		ReviewDigest, ChallengeID, ParentHead, ParentMandate, Principal, OwnerScopeDigest, PrincipalDigest string
		ParentRevision                                                                                     uint64
		AuthDeadline                                                                                       time.Time
	}
	old := oldReview{r.Roster, r.Review, r.ReviewDigest, r.ChallengeID, r.ParentHead, r.ParentMandate, r.Principal, r.OwnerScopeDigest, r.PrincipalDigest, r.ParentRevision, r.AuthDeadline}
	a, _ := json.Marshal(r)
	x, _ := json.Marshal(old)
	if string(a) != string(x) {
		t.Fatal("old review wire changed")
	}
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil)
	if e != nil || o == nil || o.cohortBirthReviewedV1() {
		t.Fatal("old scope retrofitted", e)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(o.current)
	if e != nil || v.NativeScope.Selection.CohortBirthRequired || v.NativeScope.OwedBirthSlots != 0 {
		t.Fatal("old reserve changed", e)
	}
}
func TestNativeScopeBirthReviewB258Unknown(t *testing.T) {
	for _, tc := range []struct {
		phase  string
		seq    uint64
		ledger bool
	}{{goalDAGParentScopedAfterDeclareV1, 1, false}, {goalDAGParentScopedAfterIssueV1, 2, false}, {goalDAGParentScopedAfterCreateV1, 2, true}, {goalDAGParentScopedAfterBindV1, 3, true}} {
		t.Run(tc.phase, func(t *testing.T) {
			b := b219New(t)
			before := b.childSnapshot(t)
			calls := 0
			i, r := b258Intent(t, b, func(context.Context, goalDAGParentScopedReviewV1) error { calls++; return nil })
			o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.SelectionReviewDigest, func(phase string) error {
				if phase == tc.phase {
					return errors.New("unknown receipt")
				}
				return nil
			})
			if e == nil || o != nil || calls != 1 || i.absent() == tc.ledger {
				t.Fatal("unknown converted to owner", e, calls)
			}
			v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
			if e != nil || v.Sequence != tc.seq || v.NativeScope == nil || !v.NativeScope.Selection.CohortBirthRequired || v.NativeScope.OwedBirthSlots != 1 || len(v.Claims) != 0 {
				t.Fatal("wrong retained original row", e)
			}
			if !reflect.DeepEqual(before, b.childSnapshot(t)) {
				t.Fatal("child changed")
			}
			if o, e = b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.SelectionReviewDigest, nil); e == nil || o != nil || calls != 1 {
				t.Fatal("retry")
			}
		})
	}
}
func TestNativeScopeBirthReviewB258ExpiryAndRefusal(t *testing.T) {
	for _, kind := range []string{"expired", "refusal", "review_drift"} {
		t.Run(kind, func(t *testing.T) {
			b := b219New(t)
			calls := 0
			i, r := b258Intent(t, b, func(context.Context, goalDAGParentScopedReviewV1) error { calls++; return errors.New("refused") })
			if kind == "expired" {
				i.review.AuthDeadline = time.Now().Add(-time.Second)
				i.review.SelectionReviewDigest, _ = i.review.selectionDigestV1()
				r.SelectionReviewDigest = i.review.SelectionReviewDigest
			}
			if kind == "review_drift" {
				i.review.CohortBirthRequired = false
			}
			o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.SelectionReviewDigest, nil)
			expected := 0
			if kind == "refusal" {
				expected = 1
			}
			if e == nil || o != nil || calls != expected || !i.absent() || !reflect.DeepEqual(b.current(t), b.g.Current) {
				t.Fatal("expired/refused/drift effect", e, calls)
			}
		})
	}
}

func TestNativeScopeBirthReviewB258ActualAuthDeadline(t *testing.T) {
	b := b219New(t)
	calls := 0
	i, e := b.f.svc.newGoalDAGParentScopedCohortBirthIntentV1(t.Context(), b.a, b.g, b.roster, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, 2*time.Second, func(ctx context.Context, r goalDAGParentScopedReviewV1) error {
		calls++
		if !r.CohortBirthRequired {
			t.Fatal("wrong selection")
		}
		<-ctx.Done()
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	r, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.SelectionReviewDigest, nil)
	if e == nil || o != nil || calls != 1 || !i.absent() || !reflect.DeepEqual(b.current(t), b.g.Current) {
		t.Fatal("late callback acquired scope", e, calls)
	}
}
