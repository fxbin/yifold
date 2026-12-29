//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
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

type b219Fixture struct {
	f      goalDAGPreviewFixtureV1
	a      *goalDAGParentActivationV1
	g      goalDAGParentActivationResultV1
	roster task.GoalDAGParentNativeRosterV1
}

func b219New(t *testing.T) b219Fixture {
	t.Helper()
	f := goalDAGWorkerPreviewFixtureV1(t, 2)
	for _, i := range f.items {
		if e := os.Chmod(i.Scope.StateDir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	a, g := b211Activate(t, f, 2)
	m := g.Current.GoalDAGParentAuthority.Mandate
	var members []task.GoalDAGParentNativeMemberV1
	for j, n := range m.Graph.Nodes {
		var child goalDAGObservedScopeV1
		for k, it := range a.items {
			if it.TaskID == n.TaskID {
				child = a.children[k]
				break
			}
		}
		fp, manifest, e := goalDAGParentScopedWorkerCoordinatesV1(t.Context(), child, n)
		if e != nil {
			t.Fatal("worker config", e)
		}
		leaf := &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
		if j == 1 {
			raw := []byte("synthetic old\n")
			if e = os.WriteFile(filepath.Join(child.scope.Workspace, leaf.Path), raw, 0600); e != nil {
				t.Fatal(e)
			}
			leaf.Mode = "update"
			leaf.InitialPreimage = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
		}
		d, _ := n.Digest()
		members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: "worker", ConfigFingerprint: fp, ToolManifestDigest: manifest}, CreationEventID: domain.NewID("evt"), NodeDigest: d, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: n.MaxModelRequests, PatchLeaf: leaf})
	}
	roster, e := task.NewGoalDAGParentNativeRosterV1(m, members)
	if e != nil {
		t.Fatal(e)
	}
	return b219Fixture{f, a, g, roster}
}
func (b b219Fixture) intent(t *testing.T, auth goalDAGParentScopedAuthenticateV1) (*goalDAGParentScopedIntentV1, goalDAGParentScopedReviewV1) {
	t.Helper()
	i, e := b.f.svc.newGoalDAGParentScopedIntentV1(t.Context(), b.a, b.g, b.roster, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, time.Minute, auth)
	if e != nil {
		t.Fatal("scope intent", e)
	}
	r, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return i, r
}
func (b b219Fixture) childSnapshot(t *testing.T) map[string]string {
	t.Helper()
	var scopes []TaskScope
	for _, x := range b.f.items {
		scopes = append(scopes, x.Scope)
	}
	return b198SnapshotV1(t, scopes...)
}
func (b b219Fixture) current(t *testing.T) task.Task {
	t.Helper()
	r := b206Current(t, b.f).Task
	return r
}
func TestGoalDAGParentScopedPermissionB219Actual(t *testing.T) {
	b := b219New(t)
	want := b.childSnapshot(t)
	var calls int
	i, r := b.intent(t, func(_ context.Context, x goalDAGParentScopedReviewV1) error {
		calls++
		if !reflect.DeepEqual(x.Roster, b.roster) || len(x.Review.Subjects) != 2 || x.ParentMandate != b.g.AttemptedHead || x.Principal != b.g.Current.GoalDAGParentAuthority.Mandate.Principal {
			t.Fatal("wrong original review")
		}
		x.Roster.Members[0].PatchLeaf.Path = "mutated"
		x.Review.PatchRoots[0].Path = "mutated"
		return nil
	})
	// Untrusted presentation slices never mutate original intent.
	r.Roster.Members[0].PatchLeaf.Path = "untrusted"
	r.Review.Subjects[0].RunID = "untrusted"
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil)
	if e != nil || o == nil || o.self != o || calls != 1 {
		t.Fatal("actual original scope", e, calls)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(o.current)
	if e != nil || v.Sequence != 3 || len(v.Claims) != 0 || v.NativeScope == nil || v.NativeScope.Pending != nil || !reflect.DeepEqual(v.NativeScope.Selection.Roster, b.roster) || v.NativeScope.Grant.ConsentProofDigest == b.g.Current.GoalDAGParentAuthority.Mandate.ApprovalReceiptDigest {
		t.Fatal("parent durable scope mismatch", e)
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(t.Context(), i.parentPin, o.current.ID, o.current.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, o.current) {
		t.Fatal("cold parent", e)
	}
	ledger, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), i.path, o.pin, o.grant, o.head)
	if e != nil || len(ledger.Events) != 0 || ledger.Snapshot.Head != v.NativeScope.Snapshot.Head {
		t.Fatal("ledger genesis", e)
	}
	if !reflect.DeepEqual(want, b.childSnapshot(t)) {
		t.Fatal("child state mutated")
	}
	if o2, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil); e == nil || o2 != nil || calls != 1 {
		t.Fatal("same intent replay")
	}
	if _, e = b.f.svc.newGoalDAGParentScopedIntentV1(t.Context(), b.a, b.g, b.roster, r.Review.Mode, r.Review.Budget, time.Minute, func(context.Context, goalDAGParentScopedReviewV1) error { t.Fatal("cold mint callback"); return nil }); e == nil {
		t.Fatal("current bound scope reminted")
	}
}
func TestGoalDAGParentScopedPermissionB219UnknownBoundaries(t *testing.T) {
	for _, tc := range []struct {
		phase  string
		seq    uint64
		ledger bool
	}{{goalDAGParentScopedAfterDeclareV1, 1, false}, {goalDAGParentScopedAfterIssueV1, 2, false}, {goalDAGParentScopedAfterCreateV1, 2, true}, {goalDAGParentScopedAfterBindV1, 3, true}} {
		t.Run(tc.phase, func(t *testing.T) {
			b := b219New(t)
			want := b.childSnapshot(t)
			calls := 0
			i, r := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error { calls++; return nil })
			o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, func(phase string) error {
				if phase == tc.phase {
					return errors.New("synthetic lost acknowledgment")
				}
				return nil
			})
			if o != nil || !errors.Is(e, errGoalDAGParentScopedHoldV1) || calls != 1 {
				t.Fatal(o, e, calls)
			}
			cur := b.current(t)
			v, e := task.ReadGoalDAGParentCapacityV1(cur)
			if e != nil || v.Sequence != tc.seq || len(v.Claims) != 0 {
				t.Fatal("durable unknown boundary", v.Sequence, e)
			}
			_, e = os.Stat(i.path)
			if (e == nil) != tc.ledger {
				t.Fatal("wrong exact ledger state", e)
			}
			if !reflect.DeepEqual(want, b.childSnapshot(t)) {
				t.Fatal("child changed")
			}
			if o, e = b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil); e == nil || o != nil || calls != 1 {
				t.Fatal("unknown replay")
			}
			if _, e = b.f.svc.newGoalDAGParentScopedIntentV1(t.Context(), b.a, b.g, b.roster, r.Review.Mode, r.Review.Budget, time.Minute, func(context.Context, goalDAGParentScopedReviewV1) error { t.Fatal("cold mint"); return nil }); e == nil {
				t.Fatal("unknown cold mint")
			}
		})
	}
}
func TestGoalDAGParentScopedPermissionB219RefusalAndDrift(t *testing.T) {
	for _, kind := range []string{"refusal", "preexisting slot", "replace leaf", "expiry", "ledger replacement"} {
		t.Run(kind, func(t *testing.T) {
			b := b219New(t)
			calls := 0
			var i *goalDAGParentScopedIntentV1
			i, r := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error {
				calls++
				switch kind {
				case "refusal":
					return errors.New("refused")
				case "replace leaf":
					for _, m := range b.roster.Members {
						if m.PatchLeaf.Mode == "update" {
							for k, it := range b.a.items {
								if string(it.TaskID) == m.Subject.TaskID {
									p := filepath.Join(b.a.children[k].scope.Workspace, m.PatchLeaf.Path)
									if e := os.WriteFile(p, []byte("drift"), 0600); e != nil {
										t.Fatal(e)
									}
								}
							}
						}
					}
				case "expiry":
					return context.DeadlineExceeded
				}
				return nil
			})
			if kind == "preexisting slot" {
				if e := os.WriteFile(i.path, []byte("foreign"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, func(phase string) error {
				if kind == "ledger replacement" && phase == goalDAGParentScopedAfterCreateV1 {
					if e := os.Rename(i.path, i.path+".retained"); e != nil {
						return e
					}
					return os.WriteFile(i.path, []byte("foreign replacement"), 0600)
				}
				return nil
			})
			if e == nil || o != nil {
				t.Fatal("bad source obtained owner", kind)
			}
			v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
			if e != nil {
				t.Fatal(e)
			}
			seq := uint64(0)
			if kind == "ledger replacement" {
				seq = 2
			}
			if v.Sequence != seq || kind == "preexisting slot" && calls != 0 || kind != "preexisting slot" && calls != 1 {
				t.Fatal("bad stage", kind, v.Sequence, calls)
			}
		})
	}
}
func TestGoalDAGParentScopedPermissionB219TwoConcurrentIntents(t *testing.T) {
	b := b219New(t)
	var calls atomic.Int32
	auth := func(context.Context, goalDAGParentScopedReviewV1) error { calls.Add(1); return nil }
	i, r := b.intent(t, auth)
	j, q := b.intent(t, auth)
	var wg sync.WaitGroup
	var successes atomic.Int32
	for _, x := range []struct {
		i *goalDAGParentScopedIntentV1
		r goalDAGParentScopedReviewV1
	}{{i, r}, {j, q}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), x.i, x.r.ChallengeID, x.r.ReviewDigest, nil)
			if e == nil && o != nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal("one physical scope slot only", successes.Load(), calls.Load())
	}
	v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
	if e != nil || v.Sequence != 3 || len(v.Claims) != 0 {
		t.Fatal(v, e)
	}
}

func TestGoalDAGParentScopedPermissionB219ActualAuthenticationDeadline(t *testing.T) {
	b := b219New(t)
	var called bool
	i, e := b.f.svc.newGoalDAGParentScopedIntentV1(t.Context(), b.a, b.g, b.roster, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, 2*time.Second, func(ctx context.Context, _ goalDAGParentScopedReviewV1) error {
		called = true
		<-ctx.Done()
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatal("actual auth deadline", ctx.Err())
		}
		// Even a callback incorrectly returning success after expiry cannot authorize.
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	r, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil)
	if e == nil || o != nil || !called {
		t.Fatal("expired review authorized")
	}
	v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
	if e != nil || v.Sequence != 0 || !i.absent() {
		t.Fatal("expired review mutated")
	}
}

func TestGoalDAGParentScopedPermissionB219StrictPreflight(t *testing.T) {
	for _, kind := range []string{"wrong manifest", "wrong config", "wrong hash", "hard link", "symlink", "case alias", "child journal sidecar"} {
		t.Run(kind, func(t *testing.T) {
			b := b219New(t)
			m := b.g.Current.GoalDAGParentAuthority.Mandate
			members := b.roster.Members
			var creation, update string
			for _, x := range members {
				for j, it := range b.a.items {
					if string(it.TaskID) == x.Subject.TaskID {
						p := filepath.Join(b.a.children[j].scope.Workspace, x.PatchLeaf.Path)
						if x.PatchLeaf.Mode == "create" {
							creation = p
						} else {
							update = p
						}
					}
				}
			}
			switch kind {
			case "wrong manifest":
				members[0].Subject.ToolManifestDigest = m.GraphDigest
			case "wrong config":
				members[0].Subject.ConfigFingerprint = m.GraphDigest
			case "wrong hash":
				for j := range members {
					if members[j].PatchLeaf.Mode == "update" {
						members[j].PatchLeaf.InitialPreimage = m.GraphDigest
					}
				}
			case "hard link":
				if e := os.Link(update, update+".alias"); e != nil {
					t.Fatal(e)
				}
			case "symlink":
				if e := os.Symlink(update, creation); e != nil {
					t.Fatal(e)
				}
			case "case alias":
				if e := os.WriteFile(filepath.Join(filepath.Dir(creation), "FIXTURE.TXT"), []byte("external"), 0600); e != nil {
					t.Fatal(e)
				}
			case "child journal sidecar":
				if e := os.WriteFile(goalDAGWorkerJournalPathV1(b.a.children[0])+"-wal", []byte("unknown"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			r, e := task.NewGoalDAGParentNativeRosterV1(m, members)
			if e != nil {
				t.Fatal(e)
			}
			i, e := b.f.svc.newGoalDAGParentScopedIntentV1(t.Context(), b.a, b.g, r, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, time.Minute, func(context.Context, goalDAGParentScopedReviewV1) error {
				t.Fatal("invalid source authenticated")
				return nil
			})
			if e == nil || i != nil {
				t.Fatal("invalid original source approved", kind)
			}
			v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
			if e != nil || v.Sequence != 0 {
				t.Fatal("bad source mutated parent")
			}
		})
	}
}
