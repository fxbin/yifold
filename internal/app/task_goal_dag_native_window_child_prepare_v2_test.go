//go:build darwin || linux

package app

import (
	"bytes"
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
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b404Rows(t *testing.T, b b381Fixture) map[task.ID]task.Task {
	t.Helper()
	rows := map[task.ID]task.Task{}
	for j, it := range b.a.items {
		c := b.a.children[j]
		row, assign, e := tasksqlite.ReadColdTask(t.Context(), c.scope.databasePath(c.hash), it.TaskID)
		if e != nil || len(assign) != 0 {
			t.Fatal("original rows", e)
		}
		rows[row.ID] = row
	}
	return rows
}
func TestB404SameInvocationWindowPrepare(t *testing.T) {
	for _, mode := range []string{"positive", "after_a_unknown", "before_b_hold", "sibling_lock_drift", "last_release_prior_lock_drift"} {
		t.Run(mode, func(t *testing.T) {
			b := b381New(t, "")
			original := b404Rows(t, b)
			calls := 0
			i, e := b.f.svc.newGoalDAGNativeWindowScopeIntentV2(t.Context(), b.a, b.genesis, b.current, b381Budget(), task.GoalDAGParentCapacityMaxActivationDelayV1, func(context.Context, goalDAGNativeWindowScopeReviewV2) error { calls++; return nil })
			if e != nil {
				t.Fatal(e)
			}
			view, e := task.ReadGoalDAGParentCapacityV1(i.prior)
			if e != nil || len(view.WindowSelectionV2.Nodes) != 2 {
				t.Fatal(e)
			}
			first, second := view.WindowSelectionV2.Nodes[0].TaskID, view.WindowSelectionV2.Nodes[1].TaskID
			review, e := i.presentation()
			if e != nil {
				t.Fatal(e)
			}
			seen := []task.ID{}
			checkpoint := func(phase string, id task.ID) error {
				if phase == goalDAGWindowBeforeChildPrepareV2 {
					seen = append(seen, id)
					// Parent FD was already released; callback only observes
					// native exclusive acquisition/release on this fixture.
					l, e := lock.AcquireExistingPinned(workspaceLockPath(b.a.parent.scope.StateDir, b.a.parent.hash), b.a.locker)
					if e != nil {
						return e
					}
					if e = l.Release(); e != nil {
						return e
					}
				}
				if mode == "after_a_unknown" && phase == goalDAGWindowAfterChildCommitV2 && id == first {
					return errors.New("synthetic lost child observation")
				}
				if mode == "before_b_hold" && phase == goalDAGWindowBeforeChildPrepareV2 && id == second {
					return errors.New("synthetic stop before sibling")
				}
				t.Logf("checkpoint phase=%s member=%d elapsed=%s", phase, map[task.ID]int{first: 1, second: 2}[id], time.Since(review.Review.IssuedAt))
				var driftTarget task.ID
				if mode == "sibling_lock_drift" && phase == goalDAGWindowAfterChildReleaseV2 && id == first {
					driftTarget = second
				}
				if mode == "last_release_prior_lock_drift" && phase == goalDAGWindowAfterChildReleaseV2 && id == second {
					driftTarget = first
				}
				if driftTarget != "" {
					for j, item := range b.a.items {
						if item.TaskID == driftTarget {
							c := b.a.children[j]
							lp := workspaceLockPath(c.scope.StateDir, c.hash)
							raw, e := os.ReadFile(lp)
							if e != nil {
								return e
							}
							if e = os.Rename(lp, lp+".synthetic-original"); e != nil {
								return e
							}
							return os.WriteFile(lp, raw, 0600)
						}
					}
					return errors.New("missing synthetic sibling lock")
				}
				return nil
			}
			// Capture original physical genesis while the original scope is
			// durably bound; this is test-only observation, not authority.
			var originalLedger []byte
			var originalLedgerPin os.FileInfo
			scopeCheckpoint := func(phase string) error {
				if phase != goalDAGWindowAfterBindV2 {
					return nil
				}
				var err error
				originalLedgerPin, err = os.Lstat(i.path)
				if err != nil || !originalLedgerPin.Mode().IsRegular() {
					return errors.Join(err, errors.New("original ledger pin unavailable"))
				}
				originalLedger, err = os.ReadFile(i.path)
				return err
			}
			out, e := b.f.svc.issueAndPrepareGoalDAGNativeWindowScopeV2(t.Context(), i, review.ChallengeID, review.PresentationDigest, scopeCheckpoint, checkpoint)
			observedAt := time.Now().UTC()
			status := make([]bool, 0, len(out.Members))
			for _, member := range out.Members {
				status = append(status, member.Confirmed)
			}
			t.Logf("original deadline=%s observed=%s elapsed=%s active=%t scope_complete=%t prepare_complete=%t confirmed=%v err=%v", i.deadline.UTC(), observedAt, observedAt.Sub(review.Review.IssuedAt), observedAt.Before(i.deadline), out.Scope.Complete, out.Complete, status, e)
			// Record whether the original live invocation actually completed
			// before its original deadline, separately from historical evidence.
			if mode == "positive" && (e != nil || !out.Complete || len(status) != 2 || !status[0] || !status[1] || !observedAt.Before(i.deadline)) {
				t.Errorf("original live A/B confirmation not established within the original deadline: %v", e)
			}
			if !out.Scope.Complete || calls != 1 {
				t.Fatal("scope original bind6", e)
			}
			b.coldCurrent(t, out.Scope.Current)
			bound, be := task.ReadGoalDAGParentCapacityV1(out.Scope.Current)
			if be != nil || bound.Sequence != 6 || bound.WindowScopeIssueV2 == nil {
				t.Fatal("bound6", be)
			}
			// Historical immutable read: no active-authority predicate or new lease.
			// This may establish unchanged facts even if the grant has expired.
			grant := bound.WindowScopeIssueV2.Issue.Grant
			ledger, le := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), i.path, out.Scope.LedgerPin, grant, out.Scope.LedgerHead)
			afterPin, pe := os.Lstat(i.path)
			afterLedger, re := os.ReadFile(i.path)
			if le != nil || pe != nil || re != nil || originalLedgerPin == nil || !os.SameFile(originalLedgerPin, afterPin) || originalLedgerPin.Mode() != afterPin.Mode() || originalLedgerPin.Size() != afterPin.Size() || !originalLedgerPin.ModTime().Equal(afterPin.ModTime()) || len(originalLedger) == 0 || !bytes.Equal(originalLedger, afterLedger) || !reflect.DeepEqual(ledger.Grant, grant) || len(ledger.Events) != 0 || ledger.Snapshot.Head != out.Scope.LedgerHead || ledger.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || out.Scope.LedgerHead.Sequence != 0 {
				t.Fatal("historical original ledger genesis proof unavailable", le, pe, re)
			}
			t.Log("historical original ledger main bytes, inode, mode, mtime, grant, genesis/head and zero usage unchanged")
			after := b404Rows(t, b)
			for id, row := range after {
				if id != first && id != second && !reflect.DeepEqual(row, original[id]) {
					t.Fatal("dependent source changed")
				}
			}
			if mode == "positive" {
				if e != nil || !out.Complete || len(out.Members) != 2 || !reflect.DeepEqual(seen, []task.ID{first, second}) {
					t.Fatal("original two prepares", e)
				}
				for _, m := range out.Members {
					if !m.Confirmed || m.AttemptedRevision != original[m.TaskID].Revision+1 || !reflect.DeepEqual(m.Current, after[m.TaskID]) || m.Current.WorkflowBinding.Attached || task.ValidateGoalDAGNativeWindowPreparedFromParentV2(out.Scope.Current, bound.HeadDigest, original[m.TaskID], m.Current, observedAt) != nil {
						t.Fatal("factual original prepare")
					}
				}
			} else if mode == "last_release_prior_lock_drift" {
				if !errors.Is(e, errGoalDAGNativeWindowPrepareHoldV2) || out.Complete || len(out.Members) != 2 || !out.Members[0].Confirmed || out.Members[1].Confirmed || !reflect.DeepEqual(seen, []task.ID{first, second}) || !reflect.DeepEqual(out.Members[0].Current, after[first]) || out.Members[1].AttemptedRevision != original[second].Revision+1 || !reflect.DeepEqual(out.Members[1].Current, task.Task{}) {
					t.Fatal("loss of exact prior lock at final post-release observation must HOLD", e)
				}
				for _, id := range []task.ID{first, second} {
					row := after[id]
					if row.Revision != original[id].Revision+1 || row.WorkflowBinding == nil || row.WorkflowBinding.Attached || task.ValidateGoalDAGNativeWindowPreparedFromParentV2(out.Scope.Current, bound.HeadDigest, original[id], row, observedAt) != nil {
						t.Fatal("physical original prepared rows not preserved")
					}
				}
			} else {
				if !errors.Is(e, errGoalDAGNativeWindowPrepareHoldV2) || out.Complete || len(out.Members) != 1 || after[first].Revision != original[first].Revision+1 || !reflect.DeepEqual(after[second], original[second]) {
					t.Fatal("unknown original prefix", e)
				}
				if (mode == "after_a_unknown" || mode == "sibling_lock_drift") && (out.Members[0].Confirmed || !reflect.DeepEqual(seen, []task.ID{first})) {
					t.Fatal("uncertain child promoted")
				}
				if mode == "before_b_hold" && (!out.Members[0].Confirmed || !reflect.DeepEqual(seen, []task.ID{first, second})) {
					t.Fatal("confirmed prefix lost")
				}
			}
			for _, c := range b.a.children {
				if goalDAGAttachmentChildHistoryClearV1(t.Context(), c) != nil || goalDAGAttachmentNoJournalV1(c) != nil {
					t.Fatal("unexpected execution state")
				}
			}
			if _, e = b.f.svc.issueAndPrepareGoalDAGNativeWindowScopeV2(t.Context(), i, review.ChallengeID, review.PresentationDigest, nil, nil); e == nil || calls != 1 || !reflect.DeepEqual(after, b404Rows(t, b)) {
				t.Fatal("reused original owner")
			}
		})
	}
}

func TestB404OldScopeCannotArmLatePrepare(t *testing.T) {
	b := b381New(t, "")
	original := b404Rows(t, b)
	i, e := b.f.svc.newGoalDAGNativeWindowScopeIntentV2(t.Context(), b.a, b.genesis, b.current, b381Budget(), 4*time.Minute, func(context.Context, goalDAGNativeWindowScopeReviewV2) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	var out goalDAGNativeWindowPrepareOutcomeV2
	r, e := b.f.svc.newGoalDAGNativeWindowPrepareRequestV2(t.Context(), i, &out, nil)
	if e != nil {
		t.Fatal(e)
	}
	review, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	scope, e := b.f.svc.issueGoalDAGNativeWindowScopeV2(t.Context(), i, review.ChallengeID, review.PresentationDigest, nil)
	if e != nil || !scope.Complete {
		t.Fatal("old scope bound6", e)
	}
	if !errors.Is(b.f.svc.prepareLiveGoalDAGNativeWindowChildrenV2(t.Context(), i, r), errGoalDAGNativeWindowPrepareHoldV2) || !reflect.DeepEqual(original, b404Rows(t, b)) || len(out.Members) != 0 {
		t.Fatal("detached factual scope armed late preparation")
	}
}
