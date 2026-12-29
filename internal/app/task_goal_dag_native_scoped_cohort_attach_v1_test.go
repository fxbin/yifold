//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func b264BirthOwner(t *testing.T, b b219Fixture) (*goalDAGParentScopedOwnerV1, *int) {
	t.Helper()
	calls := new(int)
	i, e := b.f.svc.newGoalDAGParentScopedCohortBirthIntentV1(t.Context(), b.a, b.g, b.roster, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, 4*time.Minute, func(_ context.Context, r goalDAGParentScopedReviewV1) error {
		*calls++
		if !r.CohortBirthRequired || r.SelectionReviewDigest == "" {
			t.Fatal("missing prospective birth review")
		}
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
	if e != nil || o == nil || !o.cohortBirthReviewedV1() || *calls != 1 {
		t.Fatal("actual prospectively reviewed scoped owner", e)
	}
	return o, calls
}

func TestGoalDAGNativeScopedCohortAttachmentB264TwoOriginalAttached(t *testing.T) {
	b := b219New(t)
	o, calls := b264BirthOwner(t, b)
	var trap atomic.Int32
	b.f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("forbidden provider") }
	before := b198SnapshotV1(t, b.f.scopes()...)
	out, e := b.f.svc.claimPrepareAndAttachGoalDAGNativeScopedCohortV1(t.Context(), o)
	if e != nil || !out.ReviewOnly || !out.AllAttached || !out.Preparation.Prepared || !out.Preparation.ClaimsConfirmed || len(out.Children) != 2 || o.held.Load() || *calls != 1 {
		t.Fatalf("two original attached: %+v %v", out, e)
	}
	parent := b.current(t)
	v, e := task.ReadGoalDAGParentCapacityV1(parent)
	if e != nil || v.Sequence != 5 || len(v.Claims) != 2 || v.NativeScope == nil || !v.NativeScope.Selection.CohortBirthRequired || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != 1 {
		t.Fatal("exact original claims, owed future birth only", e)
	}
	after := b198SnapshotV1(t, b.f.scopes()...)
	b232WithoutDBs(before, after, b)
	for j, m := range b.roster.Members {
		row, c := b232Child(t, b, task.ID(m.Subject.TaskID))
		if row.WorkflowBinding == nil || !row.WorkflowBinding.Attached || row.Revision != m.Subject.TaskRevision || row.WorkflowBinding.PlanMode != task.GoalDAGNativeSelectedClaimBindingModeV1 {
			t.Fatal("original selected attachment")
		}
		r := out.Children[j]
		d, e := task.GoalDAGNativeSelectedAttachedTaskDigestV1(row)
		if e != nil || !r.WorkflowCreated || !r.AttachmentConfirmed || r.TaskID != row.ID || r.AttemptedAttachedRevision != row.Revision || r.AttemptedAttachedTaskDigest != d || r.AttemptedCreatedEventHash == "" || r.AttemptedMarkerDigest == "" {
			t.Fatal("exact actual selected attachment receipt", e)
		}
		if goalDAGAttachmentNoJournalV1(c) != nil {
			t.Fatal("unexpected original Run")
		}
		wp := workflowDBPath(c.scope.StateDir, c.hash)
		lp := workflowInstanceLockPath(c.scope.StateDir, c.hash, workflow.ID(row.WorkflowBinding.WorkflowID))
		for _, p := range []string{wp, filepath.Dir(wp), lp, filepath.Dir(lp)} {
			delete(before, p)
			delete(after, p)
		}
	}
	if trap.Load() != 0 || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) || !reflect.DeepEqual(before, after) {
		t.Fatal("outside exact Task, Workflow and lock writes")
	}
	frozen := b198SnapshotV1(t, b.f.scopes()...)
	if _, e = b.f.svc.claimPrepareAndAttachGoalDAGNativeScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(frozen, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("same owner replay")
	}
}
func TestGoalDAGNativeScopedCohortAttachmentB264NoRetrofit(t *testing.T) {
	b := b219New(t)
	o, _ := b224Issue(t, b)
	before := b198SnapshotV1(t, b.f.scopes()...)
	out, e := b.f.svc.claimPrepareAndAttachGoalDAGNativeScopedCohortV1(t.Context(), o)
	if e == nil || out.AllAttached || o.claimUsed.Load() || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("historical scope retrofitted")
	}
}
func TestGoalDAGNativeScopedCohortAttachmentB264PartialHold(t *testing.T) {
	for _, phase := range []string{"created", "attached"} {
		t.Run(phase, func(t *testing.T) {
			b := b219New(t)
			o, _ := b264BirthOwner(t, b)
			poison := errors.New("synthetic unknown after original durable write")
			callback := func(id task.ID, j int) error {
				if j != 1 || id != task.ID(b.roster.Members[0].Subject.TaskID) {
					t.Fatal("wrong original prefix")
				}
				return poison
			}
			var created, attached func(task.ID, int) error
			if phase == "created" {
				created = callback
			} else {
				attached = callback
			}
			out, e := b.f.svc.claimPrepareAndAttachGoalDAGNativeScopedCohortObservedV1(t.Context(), o, created, attached)
			if e == nil || !errors.Is(e, poison) || out.AllAttached || !out.Preparation.Prepared || !o.held.Load() || len(out.Children) != 1 || !out.Children[0].WorkflowCreated || out.Children[0].AttachmentConfirmed != (phase == "attached") {
				t.Fatalf("exact partial retained %+v %v", out, e)
			}
			for j, m := range b.roster.Members {
				row, c := b232Child(t, b, task.ID(m.Subject.TaskID))
				if row.WorkflowBinding == nil || row.WorkflowBinding.Attached != (j == 0 && phase == "attached") || goalDAGAttachmentNoJournalV1(c) != nil {
					t.Fatal("unexpected original child state")
				}
				if j == 1 && goalDAGAttachmentChildHistoryClearV1(t.Context(), c) != nil {
					t.Fatal("later original child mutated")
				}
			}
			frozen := b198SnapshotV1(t, b.f.scopes()...)
			if _, e = b.f.svc.claimPrepareAndAttachGoalDAGNativeScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(frozen, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("partial owner replay")
			}
		})
	}
}
func TestGoalDAGNativeScopedCohortAttachmentB264LinkedLockBeforeClaim(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	_, c := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
	outside := t.TempDir()
	lp := filepath.Dir(workflowInstanceLockPath(c.scope.StateDir, c.hash, workflow.NewID()))
	if e := os.Symlink(outside, lp); e != nil {
		t.Fatal(e)
	}
	prior := b.current(t)
	out, e := b.f.svc.claimPrepareAndAttachGoalDAGNativeScopedCohortV1(t.Context(), o)
	entries, ee := os.ReadDir(outside)
	if e == nil || out.AllAttached || o.claimUsed.Load() || !reflect.DeepEqual(prior, b.current(t)) || ee != nil || len(entries) != 0 {
		t.Fatal("linked lock spent original claim or escaped", e, ee)
	}
}

func TestGoalDAGNativeScopedCohortAttachmentB264UnrelatedHistoryHold(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	var inserted workflow.Event
	out, e := b.f.svc.claimPrepareAndAttachGoalDAGNativeScopedCohortObservedV1(t.Context(), o, nil, func(id task.ID, j int) error {
		if j != 1 {
			t.Fatal("later original was prematurely attached")
		}
		_, c := b232Child(t, b, id)
		store, e := workflowsqlite.Open(workflowDBPath(c.scope.StateDir, c.hash))
		if e != nil {
			panic(e)
		}
		raw, e := canonicaljson.Marshal(workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "ordinary", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: "legacy-plan", ConfigFingerprint: "legacy-config", AuthorizationSource: "user-explicit"})
		if e != nil {
			panic(e)
		}
		inserted, e = store.Append(t.Context(), 0, workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: c.hash, Type: workflow.EventRunCreated, Payload: raw})
		if e != nil {
			t.Fatal("actual unrelated synthetic Workflow fixture", e)
		}
		return store.Close()
	})
	if e == nil || inserted.Seq != 1 || out.AllAttached || !o.held.Load() || len(out.Children) != 1 || !out.Children[0].AttachmentConfirmed {
		t.Fatalf("unrelated Workflow history not held %+v %v", out, e)
	}
	row, c := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
	if row.WorkflowBinding == nil || row.WorkflowBinding.Attached || goalDAGAttachmentChildHistoryClearV1(t.Context(), c) != nil || goalDAGAttachmentNoJournalV1(c) != nil {
		t.Fatal("later original was changed")
	}
}
