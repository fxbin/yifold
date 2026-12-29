//go:build darwin || linux

package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b232WrongCap(t *testing.T) b219Fixture {
	t.Helper()
	b := b219New(t)
	members := append([]task.GoalDAGParentNativeMemberV1(nil), b.roster.Members...)
	members[0].MaxModelRequests--
	roster, e := task.NewGoalDAGParentNativeRosterV1(b.g.Current.GoalDAGParentAuthority.Mandate, members)
	if e != nil {
		t.Fatal(e)
	}
	b.roster = roster
	return b
}

func TestGoalDAGNativeScopedCohortB232WrongStageCapBeforeClaim(t *testing.T) {
	b := b232WrongCap(t)
	o, _ := b224Issue(t, b)
	before := b198SnapshotV1(t, b.f.scopes()...)
	cohort, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortV1(t.Context(), o)
	v, ve := task.ReadGoalDAGParentCapacityV1(b.current(t))
	if e == nil || cohort.ClaimsConfirmed || ve != nil || len(v.Claims) != 0 || v.Sequence != 3 {
		t.Errorf("old cohort spent original claim on invalid stage cap: confirmed=%v claims=%d seq=%d", cohort.ClaimsConfirmed, len(v.Claims), v.Sequence)
	}
	if !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Error("unsupported reviewed Worker cap changed original state")
	}
}

func b232Child(t *testing.T, b b219Fixture, id task.ID) (task.Task, goalDAGObservedScopeV1) {
	t.Helper()
	for j, item := range b.a.items {
		if item.TaskID == id {
			c := b.a.children[j]
			row, assign, e := tasksqlite.ReadColdTask(t.Context(), c.scope.databasePath(c.hash), id)
			if e != nil || len(assign) != 0 {
				t.Fatal("original child", e)
			}
			return row, c
		}
	}
	t.Fatal("missing original selected child")
	return task.Task{}, goalDAGObservedScopeV1{}
}
func b232WithoutDBs(before, after map[string]string, b b219Fixture) {
	scopes := append([]goalDAGObservedScopeV1{b.a.parent}, b.a.children...)
	for _, c := range scopes {
		path := c.scope.databasePath(c.hash)
		delete(before, path)
		delete(after, path)
		delete(before, filepath.Dir(path))
		delete(after, filepath.Dir(path))
	}
}
func TestGoalDAGNativeScopedCohortB232ActualAllOriginal(t *testing.T) {
	b := b219New(t)
	o, calls := b224Issue(t, b)
	var trap atomic.Int32
	b.f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("provider forbidden") }
	before := b198SnapshotV1(t, b.f.scopes()...)
	out, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortV1(t.Context(), o)
	if e != nil || !out.ReviewOnly || !out.ClaimsConfirmed || !out.Prepared || len(out.Children) != 2 || o.held.Load() || *calls != 1 {
		t.Fatalf("complete selected prepared result %+v: %v", out, e)
	}
	parent := b.current(t)
	v, e := task.ReadGoalDAGParentCapacityV1(parent)
	if e != nil || len(v.Claims) != 2 || v.Sequence != 5 || parent.Revision != out.ParentRevision || v.HeadDigest != out.ParentHead {
		t.Fatal("exact parent claims", e)
	}
	for j, m := range b.roster.Members {
		row, c := b232Child(t, b, task.ID(m.Subject.TaskID))
		if row.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || row.Revision+1 != m.Subject.TaskRevision || row.WorkflowBinding == nil || row.WorkflowBinding.Attached || row.WorkflowBinding.PlanMode != task.GoalDAGNativeSelectedClaimBindingModeV1 {
			t.Fatal("original selected child", row.ID)
		}
		a := row.WorkflowBinding.GoalDAGClaim.NativeParent
		if a == nil || a.SelectedMode != task.GoalDAGNativeScopedOnlyV1 || a.ScopedGrantDigest != o.pin.GrantDigest || a.ObservedParentHead != out.ParentHead || a.ObservedParentRevision != out.ParentRevision || a.Worker.RunID != m.Subject.RunID || a.Worker.SessionID != m.Subject.SessionID || a.Worker.CreationEventID != m.CreationEventID || a.Worker.ConfigFingerprint != m.Subject.ConfigFingerprint || a.Worker.ToolManifestDigest != m.Subject.ToolManifestDigest || a.Worker.MaxModelRequests != m.MaxModelRequests || a.RosterDigest != b.roster.Digest {
			t.Fatal("selected native coordinates changed")
		}
		claim, ce := b.roster.CurrentWorkerClaim(parent, m.Subject)
		d, de := task.GoalDAGPreparedTaskDigestV1(row)
		bd, be := task.GoalDAGPreparedBindingDigestV1(*row.WorkflowBinding)
		r := out.Children[j]
		if ce != nil || de != nil || be != nil || row.WorkflowBinding.GoalDAGClaim.ClaimDigest != claim.ClaimDigest || r.TaskID != row.ID || r.AttemptedRevision != row.Revision || r.PreparedTaskDigest != d || r.PreparedBindingDigest != bd || !r.StorageConfirmed {
			t.Fatal("exact selected receipt", ce, de, be)
		}
		if goalDAGAttachmentChildHistoryClearV1(t.Context(), c) != nil || goalDAGAttachmentNoJournalV1(c) != nil {
			t.Fatal("unexpected child execution")
		}
	}
	after := b198SnapshotV1(t, b.f.scopes()...)
	b232WithoutDBs(before, after, b)
	if !reflect.DeepEqual(before, after) || trap.Load() != 0 || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("selected prepare changed non-Task records")
	}
	frozen := b198SnapshotV1(t, b.f.scopes()...)
	if _, e = b.f.svc.claimAndPrepareGoalDAGParentScopedCohortV1(t.Context(), o); e == nil {
		t.Fatal("same live owner reused")
	}
	for _, m := range b.roster.Members {
		row, c := b232Child(t, b, task.ID(m.Subject.TaskID))
		if _, e = b.f.svc.StartTaskWorkflow(t.Context(), c.scope, row.ID, TaskWorkflowOptions{Revision: row.Revision}); e == nil {
			t.Fatal("generic start selected prepared child")
		}
	}
	if !reflect.DeepEqual(frozen, b198SnapshotV1(t, b.f.scopes()...)) || trap.Load() != 0 {
		t.Fatal("generic/replay changed state")
	}
}

func TestGoalDAGNativeScopedCohortB232BeforeClaimDrift(t *testing.T) {
	for _, kind := range []string{"held child lock", "leaf drift", "counterpart", "copied owner"} {
		t.Run(kind, func(t *testing.T) {
			b := b219New(t)
			o, _ := b224Issue(t, b)
			m := b.roster.Members[0]
			_, c := b232Child(t, b, task.ID(m.Subject.TaskID))
			var held *lock.Lock
			switch kind {
			case "held child lock":
				lp := workspaceLockPath(c.scope.StateDir, c.hash)
				pin, e := scopedPermissionExistingLockV1(lp)
				if e != nil {
					t.Fatal(e)
				}
				held, e = lock.AcquireExistingPinned(lp, pin)
				if e != nil {
					t.Fatal(e)
				}
				defer held.Release()
			case "leaf drift":
				if e := os.WriteFile(filepath.Join(c.scope.Workspace, m.PatchLeaf.Path), []byte("drift"), 0600); e != nil {
					t.Fatal(e)
				}
			case "counterpart":
				if e := os.WriteFile(b224Counterpart(t, o)+"-wal", []byte("foreign"), 0600); e != nil {
					t.Fatal(e)
				}
			case "copied owner":
				o = &goalDAGParentScopedOwnerV1{self: o, intent: o.intent, current: o.current, grant: o.grant, pin: o.pin, head: o.head}
			}
			before := b198SnapshotV1(t, b.f.scopes()...)
			out, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortV1(t.Context(), o)
			v, ve := task.ReadGoalDAGParentCapacityV1(b.current(t))
			if e == nil || out.ClaimsConfirmed || out.Prepared || ve != nil || len(v.Claims) != 0 || v.Sequence != 3 || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("preflight drift spent claims or changed source", e)
			}
		})
	}
}

func TestGoalDAGNativeScopedCohortB232PartialUnknown(t *testing.T) {
	for _, stop := range []int{1, 2} {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			b := b219New(t)
			o, _ := b224Issue(t, b)
			before := b198SnapshotV1(t, b.f.scopes()...)
			out, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortObservedV1(t.Context(), o, nil, func(_ task.ID, n int) error {
				if n == stop {
					return errors.New("synthetic lost child acknowledgement")
				}
				return nil
			})
			if !errors.Is(e, errGoalDAGScopedCohortPrepareHoldV1) || !out.ClaimsConfirmed || out.Prepared || !o.held.Load() || len(out.Children) != stop {
				t.Fatal("unknown child commit not HOLD", e, out)
			}
			v, ve := task.ReadGoalDAGParentCapacityV1(b.current(t))
			if ve != nil || v.HeadDigest != out.ParentHead || len(v.Claims) != 2 {
				t.Fatal("parent claim state lost", ve)
			}
			for j, m := range b.roster.Members {
				row, _ := b232Child(t, b, task.ID(m.Subject.TaskID))
				if j < stop {
					if row.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || row.Revision != out.Children[j].AttemptedRevision || row.WorkflowBinding.Attached {
						t.Fatal("consumed original child receipt missing")
					}
				} else if row.WorkflowBinding != nil || row.Revision+2 != m.Subject.TaskRevision {
					t.Fatal("unattempted child changed")
				}
			}
			after := b198SnapshotV1(t, b.f.scopes()...)
			b232WithoutDBs(before, after, b)
			if !reflect.DeepEqual(before, after) || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
				t.Fatal("unknown wrote non-Task state")
			}
			frozen := b198SnapshotV1(t, b.f.scopes()...)
			if _, e = b.f.svc.claimAndPrepareGoalDAGParentScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(frozen, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("unknown replayed")
			}
		})
	}
}

func TestGoalDAGNativeScopedCohortB232PostClaimDrift(t *testing.T) {
	for _, kind := range []string{"ledger replaced", "new counterpart", "parent head pending revoke", "child preimage drift", "child lock replaced"} {
		t.Run(kind, func(t *testing.T) {
			b := b219New(t)
			o, _ := b224Issue(t, b)
			var driftPath string
			injected := false
			inject := func() error {
				m := b.roster.Members[0]
				_, c := b232Child(t, b, task.ID(m.Subject.TaskID))
				switch kind {
				case "ledger replaced":
					return os.Rename(o.intent.path, o.intent.path+".retained")
				case "new counterpart":
					return os.WriteFile(b224Counterpart(t, o)+"-journal", []byte("foreign"), 0600)
				case "parent head pending revoke":
					row := b.current(t)
					v, e := task.ReadGoalDAGParentCapacityV1(row)
					if e != nil {
						return e
					}
					rev := contract.ScopedPermissionRevocationV1{PrincipalDigest: o.grant.PrincipalDigest, ConsentID: domain.NewID("consent"), ConsentProofDigest: b191Digest("f")}
					ev, e := contract.NewScopedPermissionLedgerEventV1(o.grant, o.head, time.Now().UTC(), nil, &rev)
					if e != nil {
						return e
					}
					h := contract.ScopedPermissionHeadV1{Sequence: ev.Sequence, Hash: ev.EventHash}
					next, e := task.AdvanceGoalDAGParentScopedPermissionV1(row, v.HeadDigest, task.GoalDAGParentScopedPermissionIntentV1, task.GoalDAGParentScopedPermissionEvidenceV1{Head: &h, LedgerEvent: &ev}, time.Now().UTC())
					if e != nil {
						return e
					}
					res, e := tasksqlite.CommitGoalDAGParentCapacityV1(t.Context(), o.intent.parentPin, row, next)
					if !res.Confirmed || e != nil {
						return errors.Join(errors.New("synthetic parent mutation"), e)
					}
					return nil
				case "child preimage drift":
					driftPath = filepath.Join(c.scope.Workspace, m.PatchLeaf.Path)
					return os.WriteFile(driftPath, []byte("changed"), 0600)
				case "child lock replaced":
					driftPath = workspaceLockPath(c.scope.StateDir, c.hash)
					if e := os.Rename(driftPath, driftPath+".retained"); e != nil {
						return e
					}
					return os.WriteFile(driftPath, []byte{}, 0600)
				}
				return errors.New("unexpected synthetic fault")
			}
			out, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortObservedV1(t.Context(), o, func() error {
				err := inject()
				injected = err == nil
				return err
			}, nil)
			if !injected || !errors.Is(e, errGoalDAGScopedCohortPrepareHoldV1) || !out.ClaimsConfirmed || out.Prepared || !o.held.Load() || len(out.Children) != 0 {
				t.Fatal("post-claim drift admitted child", e, out)
			}
			for _, m := range b.roster.Members {
				row, _ := b232Child(t, b, task.ID(m.Subject.TaskID))
				if row.WorkflowBinding != nil || row.Revision+2 != m.Subject.TaskRevision {
					t.Fatal("post-claim drift mutated child")
				}
			}
		})
	}
}

func TestGoalDAGNativeScopedCohortB232PreparedPrefixAndRemainder(t *testing.T) {
	for _, kind := range []string{"replace prepared DB inode", "drift remaining leaf", "duplicate live invocation"} {
		t.Run(kind, func(t *testing.T) {
			b := b219New(t)
			o, _ := b224Issue(t, b)
			injected := false
			out, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortObservedV1(t.Context(), o, nil, func(id task.ID, j int) error {
				if j != 1 {
					return nil
				}
				switch kind {
				case "replace prepared DB inode":
					_, c := b232Child(t, b, id)
					path := c.scope.databasePath(c.hash)
					body, e := os.ReadFile(path)
					if e != nil {
						return e
					}
					mode, e := os.Stat(path)
					if e != nil {
						return e
					}
					if e = os.Rename(path, path+".retained"); e != nil {
						return e
					}
					if e = os.WriteFile(path, body, mode.Mode().Perm()); e != nil {
						return e
					}
				case "drift remaining leaf":
					member := b.roster.Members[1]
					_, c := b232Child(t, b, task.ID(member.Subject.TaskID))
					if e := os.WriteFile(filepath.Join(c.scope.Workspace, member.PatchLeaf.Path), []byte("late drift"), 0600); e != nil {
						return e
					}
				case "duplicate live invocation":
					second, e := b.f.svc.claimAndPrepareGoalDAGParentScopedCohortV1(t.Context(), o)
					if e == nil || second.ClaimsConfirmed || second.Prepared {
						return errors.New("duplicate owner unexpectedly prepared")
					}
				}
				injected = true
				return nil
			})
			if !injected {
				t.Fatal("synthetic fault not performed", e)
			}
			if kind == "duplicate live invocation" {
				if e != nil || !out.Prepared || len(out.Children) != 2 || o.held.Load() {
					t.Fatal("duplicate disrupted original invocation", e)
				}
			} else {
				if !errors.Is(e, errGoalDAGScopedCohortPrepareHoldV1) || out.Prepared || !out.ClaimsConfirmed || len(out.Children) != 1 || !o.held.Load() {
					t.Fatal("drifted prefix/remainder advanced", e, out)
				}
				m := b.roster.Members[1]
				row, _ := b232Child(t, b, task.ID(m.Subject.TaskID))
				if row.WorkflowBinding != nil || row.Revision+2 != m.Subject.TaskRevision {
					t.Fatal("unattempted child mutated")
				}
			}
		})
	}
}
