//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b206Preview(t *testing.T, f goalDAGPreviewFixtureV1) GoalDAGPreviewV1 {
	t.Helper()
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 1)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func b206Intent(t *testing.T, f goalDAGPreviewFixtureV1, p GoalDAGPreviewV1, ttl time.Duration, auth goalDAGParentActivationAuthenticateV1) (*goalDAGParentActivationV1, goalDAGParentActivationReviewV1) {
	t.Helper()
	if e := os.Chmod(f.parent.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	a, e := f.svc.newGoalDAGParentActivationV1(t.Context(), f.parent, p, f.items, ttl, auth)
	if e != nil {
		t.Fatal(e)
	}
	review, e := a.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return a, review
}
func b206Unchanged(t *testing.T, f goalDAGPreviewFixtureV1, before map[string]string) {
	t.Helper()
	if after := b198SnapshotV1(t, f.scopes()...); !reflect.DeepEqual(before, after) {
		t.Error("unexpected synthetic native state drift")
	}
}
func b206Current(t *testing.T, f goalDAGPreviewFixtureV1) TaskView {
	t.Helper()
	v, e := f.svc.GetTask(t.Context(), f.parent, f.goal.ID)
	if e != nil {
		t.Fatal(e)
	}
	return v
}

func TestGoalDAGParentActivationB206NativeFactual(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	p := b206Preview(t, f)
	trap := atomic.Int32{}
	f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("provider blocked") }
	calls := 0
	var presented goalDAGParentActivationReviewV1
	a, r := b206Intent(t, f, p, time.Hour, func(ctx context.Context, v goalDAGParentActivationReviewV1) error {
		calls++
		presented = v
		// Authentication is outside parent lock. Test-only native callback can
		// acquire/release it; no model, operation, or real human claim.
		scope, hash, e := f.parent.resolve()
		if e != nil {
			return e
		}
		l, e := lock.AcquireExisting(workspaceLockPath(scope.StateDir, hash))
		if e != nil {
			return e
		}
		return l.Release()
	})
	before := b198SnapshotV1(t, f.scopes()...)
	// Metadata supplied to the review renderer is not authority; mutate a copy.
	r.Graph.Nodes[0].TaskDigest = "sha256:" + strings.Repeat("1", 64)
	out, e := f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest)
	if e != nil || !out.Confirmed || !out.ReviewOnly || out.AttemptedRevision != f.goal.Revision+1 || calls != 1 || presented.GraphDigest != p.Digest || !reflect.DeepEqual(presented.Graph, p.Plan) {
		t.Fatal("native activation", e, out.Confirmed, calls)
	}
	v := b206Current(t, f)
	if !reflect.DeepEqual(v.Task, out.Current) || !v.HasGoalDAGParentAuthorityV1() {
		t.Fatal("actual native row not reserved")
	}
	authority, e := task.ReadGoalDAGParentCapacityV1(v.Task)
	if e != nil || authority.HeadDigest != out.AttemptedHead || authority.Sequence != 0 || authority.ActiveSlots != 0 || len(authority.Claims) != 0 || authority.ClaimedModelRequests != 0 {
		t.Fatal("unexpected claim/dispatch", e)
	}
	if v.GoalDAGParentAuthority.Mandate.GraphDigest != p.Digest || v.GoalDAGParentAuthority.Mandate.Principal != r.Principal || v.GoalDAGParentAuthority.Mandate.ApprovalReceiptDigest == "" {
		t.Fatal("native auth binding")
	}
	after := b198SnapshotV1(t, f.scopes()...)
	scope, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	db := scope.databasePath(hash)
	dir := filepath.Dir(db)
	// Only native Task database and its parent directory timestamp can change.
	delete(before, db)
	delete(after, db)
	delete(before, dir)
	delete(after, dir)
	if !reflect.DeepEqual(before, after) || trap.Load() != 0 {
		t.Fatal("non-parent effects")
	}
	before = b198SnapshotV1(t, f.scopes()...)
	if _, e = f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest); e == nil {
		t.Fatal("replayed activation")
	}
	if _, e = f.svc.PreviewTaskPlan(t.Context(), f.parent, v.ID, 0); !errors.Is(e, ErrTaskTransition) {
		t.Fatal("generic parent fence", e)
	}
	if _, e = f.svc.PreviewGoalDAGV1(t.Context(), f.parent, v.ID, v.Revision, f.items, 1); e == nil {
		t.Fatal("legacy DAG preview")
	}
	b206Unchanged(t, f, before)
}

func TestGoalDAGParentActivationB206RefusalAndReplay(t *testing.T) {
	for _, mode := range []string{"deny", "cancel", "expiry", "copied intent", "wrong digest", "wrong scope"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			p := b206Preview(t, f)
			calls := 0
			ttl := time.Hour
			if mode == "expiry" {
				ttl = 50 * time.Millisecond
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a, r := b206Intent(t, f, p, ttl, func(context.Context, goalDAGParentActivationReviewV1) error {
				calls++
				if mode == "deny" {
					return errors.New("synthetic auth refused")
				}
				if mode == "cancel" {
					cancel()
				}
				return nil
			})
			before := b198SnapshotV1(t, f.scopes()...)
			var out goalDAGParentActivationResultV1
			var e error
			switch mode {
			case "expiry":
				time.Sleep(time.Until(r.AuthenticationDeadline) + time.Millisecond)
			case "copied intent":
				// Shallow reconstruction from private fields cannot recover owner self.
				copy := &goalDAGParentActivationV1{self: a, review: a.review, authenticate: a.authenticate}
				out, e = f.svc.activateGoalDAGParentV1(ctx, copy, r.ChallengeID, r.GraphDigest)
			case "wrong digest":
				r.GraphDigest = "sha256:" + strings.Repeat("1", 64)
			case "wrong scope":
				g := goalDAGPreviewFixture(t, 2)
				if _, e = f.svc.newGoalDAGParentActivationV1(ctx, g.parent, p, f.items, ttl, a.authenticate); e == nil {
					t.Fatal("cross-scope review admitted")
				}
			}
			if mode != "copied intent" && mode != "wrong scope" {
				out, e = f.svc.activateGoalDAGParentV1(ctx, a, r.ChallengeID, r.GraphDigest)
			}
			if e == nil || out.Confirmed || out.AttemptedRevision != 0 {
				t.Fatal("unapproved activation", e)
			}
			if mode == "deny" || mode == "cancel" {
				if calls != 1 {
					t.Fatal("auth calls", calls)
				}
				if _, e = f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest); e == nil {
					t.Fatal("burned auth retry")
				}
			} else if calls != 0 {
				t.Fatal("unexpected callback", calls)
			}
			b206Unchanged(t, f, before)
		})
	}
}

func TestGoalDAGParentActivationB206DuringAuthDrift(t *testing.T) {
	for _, mode := range []string{"legacy grant", "orphan run", "child plan", "parent progress", "lock replaced"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			p, d := dagReciprocalPreviewV1(t, f)
			var afterMutation map[string]string
			a, r := b206Intent(t, f, p, time.Hour, func(ctx context.Context, _ goalDAGParentActivationReviewV1) error {
				switch mode {
				case "legacy grant":
					if _, e := f.svc.recordGoalDAGGrantV1(ctx, f.parent, p, f.items, d); e != nil {
						return e
					}
				case "orphan run":
					scope, hash, e := f.parent.resolve()
					if e != nil {
						return e
					}
					if e = os.WriteFile(filepath.Join(filepath.Dir(scope.databasePath(hash)), "runs.db-wal"), []byte("synthetic orphan"), 0600); e != nil {
						return e
					}
				case "child plan":
					item := f.items[0]
					next, e := f.svc.PreviewTaskPlanWithWorkerProfile(ctx, item.Scope, item.TaskID, item.Plan.DefinitionRevision, 5, WorkerCapabilityProfileFileEditOnly)
					if e != nil {
						return e
					}
					if _, e = f.svc.SaveTaskPlanWithWorkerProfile(ctx, item.Scope, item.TaskID, item.Plan.TaskRevision, item.Plan.DefinitionRevision, next.Digest, 5, WorkerCapabilityProfileFileEditOnly); e != nil {
						return e
					}
				case "parent progress":
					_, e := f.svc.UpdateTaskProgress(ctx, f.parent, f.goal.ID, f.goal.Revision, TaskProgress{Summary: "synthetic change"})
					if e != nil {
						return e
					}
				case "lock replaced":
					scope, hash, e := f.parent.resolve()
					if e != nil {
						return e
					}
					lp := workspaceLockPath(scope.StateDir, hash)
					if e = os.Rename(lp, lp+".synthetic-old"); e != nil {
						return e
					}
					if e = os.WriteFile(lp, nil, 0600); e != nil {
						return e
					}
				}
				afterMutation = b198SnapshotV1(t, f.scopes()...)
				return nil
			})
			out, e := f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest)
			if e == nil || out.Confirmed || out.AttemptedRevision != 0 || afterMutation == nil {
				t.Fatal("auth drift not rejected", e)
			}
			b206Unchanged(t, f, afterMutation)
			if b206Current(t, f).HasGoalDAGParentAuthorityV1() {
				t.Fatal("drift created reserved parent")
			}
		})
	}
}

func TestGoalDAGParentActivationB206ConcurrentOneWinner(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	p := b206Preview(t, f)
	var ready sync.WaitGroup
	ready.Add(2)
	release := make(chan struct{})
	auth := func(context.Context, goalDAGParentActivationReviewV1) error { ready.Done(); <-release; return nil }
	a, r := b206Intent(t, f, p, time.Hour, auth)
	b, q := b206Intent(t, f, p, time.Hour, auth)
	results := make(chan bool, 2)
	for _, x := range []struct {
		a *goalDAGParentActivationV1
		r goalDAGParentActivationReviewV1
	}{{a, r}, {b, q}} {
		go func(x struct {
			a *goalDAGParentActivationV1
			r goalDAGParentActivationReviewV1
		}) {
			out, e := f.svc.activateGoalDAGParentV1(t.Context(), x.a, x.r.ChallengeID, x.r.GraphDigest)
			results <- e == nil && out.Confirmed
		}(x)
	}
	ready.Wait()
	close(release)
	if first, second := <-results, <-results; first == second {
		t.Fatal("expected exactly one native parent CAS winner", first, second)
	}
	v := b206Current(t, f)
	if !v.HasGoalDAGParentAuthorityV1() || v.Revision != f.goal.Revision+1 {
		t.Fatal("unexpected native revision")
	}
}

func TestGoalDAGParentActivationB206PriorHistory(t *testing.T) {
	for _, mode := range []string{"nonprivate root", "old grant", "legacy marker", "foreign control", "orphan Workflow", "orphan Run", "missing lock"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			p, d := dagReciprocalPreviewV1(t, f)
			if e := os.Chmod(f.parent.StateDir, 0700); e != nil {
				t.Fatal(e)
			}
			scope, hash, e := f.parent.resolve()
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "nonprivate root":
				if e = os.Chmod(f.parent.StateDir, 0755); e != nil {
					t.Fatal(e)
				}
			case "old grant":
				if _, e = f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d); e != nil {
					t.Fatal(e)
				}
			case "legacy marker", "foreign control":
				_, control, _, e := goalContinuationScopeV1(f.parent)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(true)
				if e != nil {
					t.Fatal(e)
				}
				name := "synthetic-foreign-control"
				if mode == "legacy marker" {
					name = goalLegacyModeNameV1(f.goal.ID, f.goal.Revision)
				}
				if e = writeResidentReceipt(base, name, []byte("synthetic unknown control")); e != nil {
					base.Close()
					t.Fatal(e)
				}
				if e = base.Close(); e != nil {
					t.Fatal(e)
				}
			case "orphan Workflow":
				store, e := workflowsqlite.Open(workflowDBPath(scope.StateDir, hash))
				if e != nil {
					t.Fatal(e)
				}
				_, e = store.Append(t.Context(), 0, workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: hash, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "fixture", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: hash, ConfigFingerprint: hash, AuthorizationSource: "synthetic-fixture-only"})})
				ce := store.Close()
				if e != nil || ce != nil {
					t.Fatal(e, ce)
				}
			case "orphan Run":
				if e = os.WriteFile(filepath.Join(filepath.Dir(scope.databasePath(hash)), "runs.db"), []byte("synthetic orphan"), 0600); e != nil {
					t.Fatal(e)
				}
			case "missing lock":
				if e = os.Remove(workspaceLockPath(scope.StateDir, hash)); e != nil {
					t.Fatal(e)
				}
			}
			before := b198SnapshotV1(t, f.scopes()...)
			called := 0
			if a, e := f.svc.newGoalDAGParentActivationV1(t.Context(), f.parent, p, f.items, time.Hour, func(context.Context, goalDAGParentActivationReviewV1) error { called++; return nil }); e == nil || a != nil {
				t.Fatal("unproven pristine review", e)
			}
			if called != 0 {
				t.Fatal("callback on blocked history")
			}
			b206Unchanged(t, f, before)
			if b206Current(t, f).HasGoalDAGParentAuthorityV1() {
				t.Fatal("reserved parent from historical ambiguity")
			}
		})
	}
}
func TestGoalDAGParentActivationB206SavedDefinitionOnly(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	p, e := f.svc.PreviewTaskPlan(t.Context(), f.parent, f.goal.ID, 0)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.svc.SaveTaskPlan(t.Context(), f.parent, f.goal.ID, f.goal.Revision, 0, p.Digest); e != nil {
		t.Fatal(e)
	}
	preview := b206Preview(t, f)
	a, r := b206Intent(t, f, preview, time.Hour, func(context.Context, goalDAGParentActivationReviewV1) error { return nil })
	before := b198SnapshotV1(t, f.scopes()...)
	out, e := f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest)
	if e != nil || !out.Confirmed {
		t.Fatal("saved definition-only history should not imply execution", e)
	}
	after := b198SnapshotV1(t, f.scopes()...)
	scope, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	db := scope.databasePath(hash)
	dir := filepath.Dir(db)
	delete(before, db)
	delete(after, db)
	delete(before, dir)
	delete(after, dir)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("saved definition history changed")
	}
}

func TestGoalDAGParentActivationB206PostCommitHold(t *testing.T) {
	// Real native storage CAS using only a synthetic trusted fixture, then an
	// independently inserted orphan before the exact production confirmation.
	f := goalDAGPreviewFixture(t, 2)
	p := b206Preview(t, f)
	a, r := b206Intent(t, f, p, time.Hour, func(context.Context, goalDAGParentActivationReviewV1) error {
		t.Error("must not reauthenticate after committed HOLD")
		return nil
	})
	a.used.Store(true)
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	mandate, e := task.NewGoalDAGParentCapacityMandateV1(p.Plan, r.Principal, "sha256:"+strings.Repeat("9", 64), now, now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	next, e := task.ActivateGoalDAGParentCapacityV1(a.origin, mandate, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	committed, e := tasksqlite.CommitGoalDAGParentCapacityV1(t.Context(), pin, a.origin, next)
	if e != nil || !committed.Confirmed {
		t.Fatal("actual fixture CAS", e)
	}
	if e = os.WriteFile(goalDAGWorkerJournalPathV1(a.parent)+"-wal", []byte("synthetic postcommit orphan"), 0600); e != nil {
		t.Fatal(e)
	}
	before := b198SnapshotV1(t, f.scopes()...)
	hold, e := f.svc.confirmGoalDAGParentActivationV1(t.Context(), a, lease, pin, next, committed, nil)
	if !errors.Is(e, tasksqlite.ErrGoalDAGParentCapacityCommitUnconfirmedV1) || hold.Confirmed || hold.AttemptedHead != committed.AttemptedHead || hold.AttemptedRevision != next.Revision || hold.Current.ID != "" {
		t.Fatal("postcommit unknown not HOLD", e)
	}
	if _, e = f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest); e == nil {
		t.Fatal("committed intent retried")
	}
	if !reflect.DeepEqual(b206Current(t, f).Task, next) {
		t.Fatal("committed native row was erased")
	}
	b206Unchanged(t, f, before)
}
