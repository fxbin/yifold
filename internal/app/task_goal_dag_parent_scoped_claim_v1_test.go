//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b224Issue(t *testing.T, b b219Fixture) (*goalDAGParentScopedOwnerV1, *int) {
	t.Helper()
	calls := new(int)
	i, r := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error { *calls++; return nil })
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil)
	if e != nil || o == nil || *calls != 1 {
		t.Fatal("scope issuance", e)
	}
	return o, calls
}
func b224Counterpart(t *testing.T, o *goalDAGParentScopedOwnerV1) string {
	t.Helper()
	name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(o.current.ID), o.intent.activation.parent.physical)
	if e != nil {
		t.Fatal(e)
	}
	return filepath.Join(filepath.Dir(o.intent.path), name)
}
func TestGoalDAGParentScopedCohortB224Actual(t *testing.T) {
	b := b219New(t)
	want := b.childSnapshot(t)
	o, calls := b224Issue(t, b)
	cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil)
	if e != nil || cohort == nil || cohort.self != cohort || cohort.owner != o || *calls != 1 || len(cohort.claims) != 2 || o.held.Load() {
		t.Fatal("original scope cohort", e, *calls)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(cohort.current)
	if e != nil || v.Sequence != 5 || len(v.Claims) != 2 || v.ActiveSlots != 2 || v.NativeScope == nil || v.NativeScope.Snapshot.Head != o.head || v.NativeScope.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) {
		t.Fatal("complete exact original claims", e, v)
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(t.Context(), o.intent.parentPin, cohort.current.ID, cohort.current.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, cohort.current) {
		t.Fatal("cold parent", e)
	}
	for _, m := range b.roster.Members {
		if c, e := b.roster.CurrentWorkerClaim(cold, m.Subject); e != nil || c.Parked || c.LastAsk != nil {
			t.Fatal("wrong member claim", e)
		}
	}
	if !reflect.DeepEqual(want, b.childSnapshot(t)) {
		t.Fatal("child changed")
	}
	if !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("scope ledger changed")
	}
	if other, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil); e == nil || other != nil || *calls != 1 {
		t.Fatal("repeat claim")
	}
}
func TestGoalDAGParentScopedCohortB224PartialUnknown(t *testing.T) {
	for _, stop := range []int{1, 2} {
		t.Run(string(rune('0'+stop)), func(t *testing.T) {
			b := b219New(t)
			o, calls := b224Issue(t, b)
			child := b.childSnapshot(t)
			cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, func(_ task.ID, n int) error {
				if n == stop {
					return errors.New("synthetic lost claim acknowledgement")
				}
				return nil
			})
			if cohort != nil || !errors.Is(e, errGoalDAGParentScopedHoldV1) || !o.held.Load() || *calls != 1 {
				t.Fatal(cohort, e)
			}
			cur := b.current(t)
			v, e := task.ReadGoalDAGParentCapacityV1(cur)
			if e != nil || v.Sequence != uint64(3+stop) || len(v.Claims) != stop || !reflect.DeepEqual(child, b.childSnapshot(t)) {
				t.Fatal("partial facts", v, e)
			}
			if next, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil); e == nil || next != nil {
				t.Fatal("unknown retries")
			}
			if !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
				t.Fatal("claim unknown changed ledger")
			}
		})
	}
}
func TestGoalDAGParentScopedCohortB224UnselectedCounterpart(t *testing.T) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		t.Run("preexisting"+suffix, func(t *testing.T) {
			b := b219New(t)
			o, _ := b224Issue(t, b)
			child := b.childSnapshot(t)
			path := b224Counterpart(t, o) + suffix
			raw := []byte("unselected synthetic slot")
			if e := os.WriteFile(path, raw, 0600); e != nil {
				t.Fatal(e)
			}
			cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil)
			if e == nil || cohort != nil || !o.held.Load() {
				t.Fatal("unselected counterpart admitted")
			}
			v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
			if e != nil || v.Sequence != 3 || len(v.Claims) != 0 || !reflect.DeepEqual(child, b.childSnapshot(t)) {
				t.Fatal("invalid claim changed state", e)
			}
			got, e := os.ReadFile(path)
			if e != nil || !reflect.DeepEqual(got, raw) {
				t.Fatal("counterpart changed", e)
			}
		})
	}
	t.Run("appears after first", func(t *testing.T) {
		b := b219New(t)
		o, _ := b224Issue(t, b)
		child := b.childSnapshot(t)
		path := b224Counterpart(t, o) + "-wal"
		cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, func(_ task.ID, n int) error {
			if n == 1 {
				return os.WriteFile(path, []byte("new ambiguous counterpart"), 0600)
			}
			return nil
		})
		if e == nil || cohort != nil || !o.held.Load() {
			t.Fatal("late unselected sidecar admitted")
		}
		v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
		if e != nil || v.Sequence != 4 || len(v.Claims) != 1 || !reflect.DeepEqual(child, b.childSnapshot(t)) {
			t.Fatal(v, e)
		}
	})
}
func TestGoalDAGParentScopedCohortB224ForeignOrRevokedLedger(t *testing.T) {
	for _, kind := range []string{"missing", "replaced", "revoked exact native parent"} {
		t.Run(kind, func(t *testing.T) {
			b := b219New(t)
			o, _ := b224Issue(t, b)
			child := b.childSnapshot(t)
			seq := uint64(3)
			if kind == "revoked exact native parent" {
				// Synthetic durable revocation facts, not a live human auth or production route.
				revoke := contract.ScopedPermissionRevocationV1{PrincipalDigest: o.grant.PrincipalDigest, ConsentID: domain.NewID("consent"), ConsentProofDigest: b191Digest("f")}
				ev, e := contract.NewScopedPermissionLedgerEventV1(o.grant, o.head, time.Now().UTC(), nil, &revoke)
				if e != nil {
					t.Fatal(e)
				}
				h := contract.ScopedPermissionHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
				evidence := task.GoalDAGParentScopedPermissionEvidenceV1{Head: &h, LedgerEvent: &ev}
				v, _ := task.ReadGoalDAGParentCapacityV1(o.current)
				pending, e := task.AdvanceGoalDAGParentScopedPermissionV1(o.current, v.HeadDigest, task.GoalDAGParentScopedPermissionIntentV1, evidence, time.Now().UTC())
				if e != nil {
					t.Fatal(e)
				}
				p, e := tasksqlite.CommitGoalDAGParentCapacityV1(t.Context(), o.intent.parentPin, o.current, pending)
				if e != nil || !p.Confirmed {
					t.Fatal(e)
				}
				rc, e := workflowsqlite.AppendScopedPermissionLedgerPreparedV1(t.Context(), o.intent.path, o.pin, o.grant, o.head, ev)
				if e != nil || !rc.Confirmed {
					t.Fatal(e)
				}
				v, _ = task.ReadGoalDAGParentCapacityV1(pending)
				revoked, e := task.AdvanceGoalDAGParentScopedPermissionV1(pending, v.HeadDigest, task.GoalDAGParentScopedPermissionPublishV1, evidence, time.Now().UTC())
				if e != nil {
					t.Fatal(e)
				}
				p, e = tasksqlite.CommitGoalDAGParentCapacityV1(t.Context(), o.intent.parentPin, pending, revoked)
				if e != nil || !p.Confirmed {
					t.Fatal(e)
				}
				seq = 5
			} else {
				if e := os.Rename(o.intent.path, o.intent.path+".retained"); e != nil {
					t.Fatal(e)
				}
				if kind == "replaced" {
					if e := os.WriteFile(o.intent.path, []byte("foreign replacement"), 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
			cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil)
			if e == nil || cohort != nil || !o.held.Load() {
				t.Fatal("drift/revoke admitted")
			}
			v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
			if e != nil || v.Sequence != seq || len(v.Claims) != 0 || !reflect.DeepEqual(child, b.childSnapshot(t)) {
				t.Fatal(v, e)
			}
		})
	}
}
func TestGoalDAGParentScopedCohortB224OneUseConcurrent(t *testing.T) {
	b := b219New(t)
	o, calls := b224Issue(t, b)
	child := b.childSnapshot(t)
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil)
			if e == nil && cohort != nil {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 || *calls != 1 || o.held.Load() {
		t.Fatal(wins.Load(), *calls)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
	if e != nil || v.Sequence != 5 || len(v.Claims) != 2 || !reflect.DeepEqual(child, b.childSnapshot(t)) {
		t.Fatal(v, e)
	}
}
func TestGoalDAGParentScopedCohortB224ActualExpiry(t *testing.T) {
	b := b219New(t)
	i, e := b.f.svc.newGoalDAGParentScopedIntentV1(t.Context(), b.a, b.g, b.roster, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, 8*time.Second, func(context.Context, goalDAGParentScopedReviewV1) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	r, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil)
	if e != nil {
		t.Fatal(e)
	}
	deadline, e := o.cohortDeadlineV1()
	if e != nil {
		t.Fatal(e)
	}
	time.Sleep(time.Until(deadline) + time.Millisecond)
	cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil)
	if e == nil || cohort != nil || !o.held.Load() {
		t.Fatal("expired original owner admitted")
	}
	v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
	if e != nil || v.Sequence != 3 || len(v.Claims) != 0 {
		t.Fatal(v, e)
	}
}
