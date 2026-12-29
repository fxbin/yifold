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
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type b243Fixture struct {
	f       goalDAGPreviewFixtureV1
	a       *goalDAGParentActivationV1
	genesis goalDAGParentActivationResultV1
	roster  task.GoalDAGParentNativeRosterV1
	owner   *goalDAGParentNativeBudgetOwnerV1
	calls   int
}

func b243New(t *testing.T, kind string, ttl time.Duration) *b243Fixture {
	t.Helper()
	f := goalDAGWorkerPreviewFixtureV1(t, 2)
	for j := range f.items {
		i := &f.items[j]
		if e := os.Chmod(i.Scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
		total := uint64(j + 4)
		split := TaskStageModelBudgetsV1{Worker: total - 1, Review: 1}
		p, e := f.svc.PreviewTaskPlanWithStageModelBudgets(t.Context(), i.Scope, i.TaskID, i.Plan.DefinitionRevision, total, WorkerCapabilityProfileFileEditOnly, 0, split)
		if e != nil {
			t.Fatal("actual partition preview", e)
		}
		saved, e := f.svc.SaveTaskPlanWithStageModelBudgets(t.Context(), i.Scope, i.TaskID, i.Plan.TaskRevision, i.Plan.DefinitionRevision, p.Digest, total, WorkerCapabilityProfileFileEditOnly, 0, split)
		if e != nil {
			t.Fatal("actual partition save", e)
		}
		i.Plan.DefinitionRevision, i.Plan.Digest = saved.Revision, p.Digest
	}
	a, g := b211Activate(t, f, 2)
	m := g.Current.GoalDAGParentAuthority.Mandate
	var members []task.GoalDAGParentNativeMemberV1
	for j, n := range m.Graph.Nodes {
		child := a.children[0]
		for k, it := range a.items {
			if it.TaskID == n.TaskID {
				child = a.children[k]
				break
			}
		}
		facts, e := goalDAGNativeBudgetRoleCoordinatesV1(t.Context(), child, n)
		if e != nil {
			t.Fatal("actual role facts", e)
		}
		nd, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for _, role := range []string{contract.SharedModelOutputWorkerV1, contract.SharedModelOutputReviewerV1} {
			fp, manifest, cap := facts.workerConfig, facts.workerManifest, facts.workerCap
			var leaf *task.GoalDAGReviewedPatchLeafV1
			if role == contract.SharedModelOutputWorkerV1 {
				leaf = &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
			} else {
				fp, manifest, cap = facts.reviewConfig, facts.reviewManifest, facts.reviewCap
			}
			if j == 0 {
				switch kind {
				case "wrong_reviewer_config":
					if role == contract.SharedModelOutputReviewerV1 {
						fp = b211Digest(24301)
					}
				case "wrong_reviewer_manifest":
					if role == contract.SharedModelOutputReviewerV1 {
						manifest = b211Digest(24302)
					}
				case "wrong_roles_cap":
					if role == contract.SharedModelOutputReviewerV1 {
						cap++
					} else {
						cap--
					}
				case "wrong_worker_config":
					if role == contract.SharedModelOutputWorkerV1 {
						fp = b211Digest(24303)
					}
				}
			}
			members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: role, ConfigFingerprint: fp, ToolManifestDigest: manifest}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: cap, PatchLeaf: leaf})
		}
	}
	roster, e := task.NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal("reviewed paired roster", e)
	}
	var limits []goalDAGParentRosterOutputLimitV1
	for _, member := range roster.Members {
		d, e := member.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		limits = append(limits, goalDAGParentRosterOutputLimitV1{NativeCoordinateDigest: d, MinRequestOutput: 1, MaxRequestOutput: 32768})
	}
	b := &b243Fixture{f: f, a: a, genesis: g, roster: roster}
	i, e := f.svc.newGoalDAGParentNativeBudgetIntentV1(t.Context(), a, g, roster, 262144, 65536, true, limits, ttl, func(_ context.Context, r goalDAGParentNativeBudgetReviewV1) error {
		b.calls++
		if !reflect.DeepEqual(r.Selection.Roster, roster) || !r.Selection.SharedOutput || r.Selection.ScopedPermission {
			t.Fatal("wrong original budget review")
		}
		return nil
	}, func(context.Context, task.ID) (os.FileInfo, error) { return nil, nil })
	if e != nil {
		t.Fatal("native budget intent", e)
	}
	r, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	b.owner, e = f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, r.Budget.Challenge, nil)
	if e != nil || b.owner == nil || b.calls != 1 {
		t.Fatal("actual bound budget owner", e)
	}
	return b
}
func (b *b243Fixture) parent(t *testing.T) (task.Task, task.GoalDAGParentCapacityViewV1) {
	t.Helper()
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(b.a.parent.scope.databasePath(b.a.parent.hash), b.a.parent.databaseFiles[0])
	if e != nil {
		t.Fatal(e)
	}
	row, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(t.Context(), pin, b.genesis.Current.ID, 0, "")
	if e != nil {
		t.Fatal(e)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil {
		t.Fatal(e)
	}
	return row, v
}
func (b *b243Fixture) children(t *testing.T) map[string]string {
	t.Helper()
	var scopes []TaskScope
	for _, i := range b.f.items {
		scopes = append(scopes, i.Scope)
	}
	return b198SnapshotV1(t, scopes...)
}
func TestNativeBudgetCohortB243Actual(t *testing.T) {
	b := b243New(t, "", 30*time.Minute)
	before := b.children(t)
	bytes := b225Read(t, b.owner.budget.identity.LedgerPath)
	var seen []task.ID
	c, e := b.f.svc.claimGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner, func(id task.ID, ordinal int) error {
		seen = append(seen, id)
		_, v := b.parent(t)
		if v.Sequence != uint64(3+ordinal) || len(v.Claims) != ordinal || v.SharedOutput.Head.Sequence != 0 {
			t.Fatal("actual claim not durable", v)
		}
		return nil
	})
	if e != nil || c == nil || c.self != c || len(c.claims) != 2 || len(c.children) != 2 || len(seen) != 2 || b.calls != 1 {
		t.Fatal("actual cohort", e, seen, b.calls)
	}
	row, v := b.parent(t)
	if v.Sequence != 5 || v.ActiveSlots != 2 || !reflect.DeepEqual(row, c.current) || !reflect.DeepEqual(row, *b.owner.budget.current.Load()) || v.SharedOutput.Head.Sequence != 0 || v.SharedOutput.ReservedRequests != 0 || !reflect.DeepEqual(before, b.children(t)) || !reflect.DeepEqual(bytes, b225Read(t, b.owner.budget.identity.LedgerPath)) {
		t.Fatal("cohort unexpected state", v)
	}
	for _, child := range c.children {
		if child.child.original.WorkflowBinding != nil || child.reviewer.Subject.Role != contract.SharedModelOutputReviewerV1 || child.reviewer.MaxModelRequests == 0 {
			t.Fatal("reviewer or child was not original")
		}
		claim, e := b.roster.CurrentWorkerClaim(row, child.child.member.Subject)
		if e != nil || claim.TaskID != child.child.original.ID {
			t.Fatal("wrong actual claim", e)
		}
	}
	if _, e = b.f.svc.claimGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner, nil); e == nil {
		t.Fatal("cohort repeated")
	}
}
func TestNativeBudgetCohortB243ActualRoleMismatch(t *testing.T) {
	for _, kind := range []string{"wrong_reviewer_config", "wrong_reviewer_manifest", "wrong_roles_cap", "wrong_worker_config"} {
		t.Run(kind, func(t *testing.T) {
			b := b243New(t, kind, 30*time.Minute)
			row, _ := b.parent(t)
			children := b.children(t)
			c, e := b.f.svc.claimGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner, nil)
			after, v := b.parent(t)
			if e == nil || c != nil || !b.owner.budget.held.Load() || v.Sequence != 3 || !reflect.DeepEqual(row, after) || !reflect.DeepEqual(children, b.children(t)) {
				t.Fatal("invalid actual role/cap admitted", e, v)
			}
		})
	}
}
func TestNativeBudgetCohortB243OldUnpartitionedHolds(t *testing.T) {
	b := b217New(t)
	i, r, e := b223Intent(t, b, func(context.Context, goalDAGParentNativeBudgetReviewV1) error { return nil })
	if e != nil {
		t.Fatal(e)
	}
	o, e := b.f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, r.Budget.Challenge, nil)
	if e != nil {
		t.Fatal(e)
	}
	row, _ := b223Row(t, b)
	c, e := b.f.svc.claimGoalDAGParentNativeBudgetCohortV1(t.Context(), o, nil)
	after, v := b223Row(t, b)
	if e == nil || c != nil || v.Sequence != 3 || !reflect.DeepEqual(row, after) {
		t.Fatal("unpartitioned static budget became native claim", e, v)
	}
}
func TestNativeBudgetCohortB243PartialUnknown(t *testing.T) {
	for _, n := range []int{1, 2} {
		t.Run(string(rune('0'+n)), func(t *testing.T) {
			b := b243New(t, "", 30*time.Minute)
			children := b.children(t)
			c, e := b.f.svc.claimGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner, func(_ task.ID, ordinal int) error {
				if ordinal == n {
					return errors.New("synthetic lost actual parent CAS acknowledgement")
				}
				return nil
			})
			row, v := b.parent(t)
			if e == nil || c != nil || !b.owner.budget.held.Load() || v.Sequence != uint64(3+n) || len(v.Claims) != n || v.SharedOutput.Head.Sequence != 0 || !reflect.DeepEqual(children, b.children(t)) {
				t.Fatal("partial outcome not retained", e, v)
			}
			if c, e = b.f.svc.claimGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner, nil); e == nil || c != nil {
				t.Fatal("unknown claim retried")
			}
			got, _ := b.parent(t)
			if !reflect.DeepEqual(row, got) {
				t.Fatal("unknown parent changed")
			}
		})
	}
}
func TestNativeBudgetCohortB243OppositeAndMissingLedger(t *testing.T) {
	for _, kind := range []string{"opposite", "missing"} {
		t.Run(kind, func(t *testing.T) {
			b := b243New(t, "", 30*time.Minute)
			before, _ := b.parent(t)
			if kind == "opposite" {
				_ = b225CreateOppositeScope(t, &b217Fixture{a: b.a, genesis: b.genesis, roster: b.roster})
			} else if e := os.Remove(b.owner.budget.identity.LedgerPath); e != nil {
				t.Fatal(e)
			}
			c, e := b.f.svc.claimGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner, nil)
			row, v := b.parent(t)
			if e == nil || c != nil || v.Sequence != 3 || !reflect.DeepEqual(row, before) || !b.owner.budget.held.Load() {
				t.Fatal("unproved selected ledger admitted claim", e, v)
			}
		})
	}
}
func TestNativeBudgetCohortB243MonotonicExpiry(t *testing.T) {
	b := b243New(t, "", 15*time.Second)
	deadline, e := b.owner.budgetCohortDeadlineV1()
	if e != nil {
		t.Fatal(e)
	}
	if !deadline.UTC().Equal(b.owner.budget.mandate.ExpiresAt) || deadline == deadline.Round(0) {
		t.Fatal("original monotonic anchor lost")
	}
	time.Sleep(time.Until(deadline) + 20*time.Millisecond)
	row, _ := b.parent(t)
	c, e := b.f.svc.claimGoalDAGParentNativeBudgetCohortV1(t.Context(), b.owner, nil)
	after, v := b.parent(t)
	if e == nil || c != nil || v.Sequence != 3 || !reflect.DeepEqual(row, after) {
		t.Fatal("expired original owner admitted claim", e, v)
	}
}
