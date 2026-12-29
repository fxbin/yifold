//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// Explicit 10-minute synthetic original consent for the intentionally expensive
// whole-cohort race rechecks. No test bypass of the actual monotonic expiry.
func b312Owner(t *testing.T, b b219Fixture) (*goalDAGParentScopedOwnerV1, *int) {
	t.Helper()
	calls := new(int)
	i, e := b.f.svc.newGoalDAGParentScopedCohortBirthIntentV1(t.Context(), b.a, b.g, b.roster, contract.ScopedPermissionSmartV1, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}, 10*time.Minute, func(_ context.Context, r goalDAGParentScopedReviewV1) error {
		*calls++
		if !r.CohortBirthRequired || r.SelectionReviewDigest == "" {
			t.Fatal("missing original explicit birth review")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	review, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, review.ChallengeID, review.SelectionReviewDigest, nil)
	if e != nil || o == nil || !o.cohortBirthReviewedV1() || *calls != 1 {
		t.Fatal("original review", e)
	}
	return o, calls
}
func b312Parent(t *testing.T, b b219Fixture) (task.Task, task.GoalDAGParentCapacityViewV1) {
	t.Helper()
	row := b206Current(t, b.f).Task
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil || v.NativeScope == nil {
		t.Fatal(e)
	}
	return row, v
}
func b312CheckActual(t *testing.T, b b219Fixture, o *goalDAGParentScopedOwnerV1, out goalDAGScopedBirthPublishResultV1) {
	t.Helper()
	row, v := b312Parent(t, b)
	if v.Sequence != 6 || v.NativeScope.Birth == nil || v.NativeScope.OwedBirthSlots != 0 || v.ActiveSlots != 2 || len(v.Claims) != 2 || v.NativeScope.Pending != nil || v.NativeScope.Snapshot.Usage != (contract.ScopedPermissionUsageV1{}) || v.NativeScope.Snapshot.Head != o.head || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("actual exact parent birth/genesis")
	}
	proof := v.NativeScope.Birth
	last := row.GoalDAGParentAuthority.Events[len(row.GoalDAGParentAuthority.Events)-1]
	if last.Kind != task.GoalDAGParentNativeCohortBirthConfirmedV1 || last.Sequence != 6 || row.Revision != out.AttemptedParentRevision || v.HeadDigest != out.AttemptedParentHead || proof.Digest != out.BirthDigest || proof.PriorParentSequence != 5 || proof.PriorParentRevision+1 != row.Revision || proof.PriorParentHead != last.PreviousHash || len(proof.Children) != 2 {
		t.Fatal("actual single parent event anchor")
	}
	if digest, e := proof.ExpectedDigest(); e != nil || digest != proof.Digest {
		t.Fatal("proof digest", e)
	}
	for j, c := range proof.Children {
		original := out.Pairs.Children[j]
		f := out.Pairs.Artifacts.Draft.Children[j]
		attached, scope := b232Child(t, b, c.TaskID)
		td, e := task.GoalDAGNativeSelectedAttachedTaskDigestV1(attached)
		bd, be := canonicaljson.Fingerprint("yifold.goal-dag.native-selected-attached-binding.v1", *attached.WorkflowBinding)
		if e != nil || be != nil || td != c.AttachedTaskDigest || bd != c.AttachedBindingDigest || attached.Revision != c.AttachedRevision || !attached.WorkflowBinding.Attached {
			t.Fatal("actual attached digest", e, be)
		}
		path := b287OriginalJournal(t, b, j)
		pin, e := os.Lstat(path)
		dir, de := os.Lstat(filepath.Dir(path))
		if e != nil || de != nil {
			t.Fatal(e, de)
		}
		actual, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), path, journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: pin, Directory: dir}, original.Attempted, f.Route)
		if e != nil || c.RunID != string(actual[0].RunID) || c.CreationEventID != actual[0].EventID || c.RunCreatedHash != "sha256:"+actual[0].EventHash || c.RunStartedHash != "sha256:"+actual[1].EventHash || c.SessionID != f.Route.SessionID {
			t.Fatal("actual exact pair digest", e)
		}
		rd, e := f.Route.Digest()
		if e != nil || rd != c.PermissionRouteDigest {
			t.Fatal("actual route digest", e)
		}
		wfPath := workflowDBPath(scope.scope.StateDir, scope.hash)
		wp, e := os.Lstat(wfPath)
		if e != nil {
			t.Fatal(e)
		}
		chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), wfPath, wp, scope.hash, workflow.ID(c.WorkflowID), &workflowsqlite.ColdWorkflowHeadV1{Sequence: 2, EventHash: f.Route.WorkerStartedHash[len("sha256:"):]})
		if e != nil || len(chain.Events) != 2 || c.WorkflowCreatedHash != "sha256:"+chain.Events[0].EventHash || c.WorkflowStartedHash != "sha256:"+chain.Events[1].EventHash {
			t.Fatal("actual workflow proof", e)
		}
		for _, x := range []struct {
			ref contract.Ref
			raw []byte
		}{{f.ConfigRef, f.ConfigJSON}, {f.TaskRef, f.TaskJSON}} {
			p := b286ArtifactPath(t, b, c.TaskID, x.ref)
			raw, e := os.ReadFile(p)
			if e != nil || !bytes.Equal(raw, x.raw) {
				t.Fatal("actual artifact changed", e)
			}
		}
	}
}
func TestGoalDAGNativeParentBirthPublishB312Actual(t *testing.T) {
	b := b219New(t)
	o, calls := b312Owner(t, b)
	var trap atomic.Int32
	b.f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("no provider") }
	var before map[string]string
	var prev task.Task
	var beforeDir os.FileInfo
	out, e := b.f.svc.claimPrepareAttachBindBirthPublishNativeScopedCohortObservedV1(t.Context(), o, func(stage string) error {
		if stage == "before_parent_birth" {
			prev, _ = b312Parent(t, b)
			before = b198SnapshotV1(t, b.f.scopes()...)
			var e error
			beforeDir, e = os.Lstat(filepath.Dir(b.a.parent.scope.databasePath(b.a.parent.hash)))
			return e
		}
		return nil
	})
	if e != nil || !out.ReviewOnly || !out.Pairs.AllPairsBorn || !out.ParentConfirmed || o.held.Load() || *calls != 1 || trap.Load() != 0 {
		t.Fatalf("actual parent birth confirmed=%v pair=%v: %v", out.ParentConfirmed, out.Pairs.AllPairsBorn, e)
	}
	b312CheckActual(t, b, o, out)
	row, _ := b312Parent(t, b)
	if row.Revision != prev.Revision+1 || task.ValidateGoalDAGParentCapacityTransitionV1(prev, row, false) != nil {
		t.Fatal("not one actual CAS")
	}
	after := b198SnapshotV1(t, b.f.scopes()...)
	path := b.a.parent.scope.databasePath(b.a.parent.hash)
	dir := filepath.Dir(path)
	afterDir, e := os.Lstat(dir)
	if e != nil || beforeDir == nil || !os.SameFile(beforeDir, afterDir) || beforeDir.Mode() != afterDir.Mode() {
		t.Fatal("parent directory identity", e)
	}
	delete(before, path)
	delete(after, path)
	delete(before, dir)
	delete(after, dir)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("parent write changed non-parent facts")
	}
	snap := b198SnapshotV1(t, b.f.scopes()...)
	if _, e = b.f.svc.claimPrepareAttachBindBirthPublishNativeScopedCohortV1(t.Context(), o); e == nil || trap.Load() != 0 || !reflect.DeepEqual(snap, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("replay")
	}
}
func b312ConfigPath(t *testing.T, b b219Fixture, id task.ID) string {
	t.Helper()
	_, c := b232Child(t, b, id)
	node, ok := goalDAGFindNodeV1(b.a.review.Graph, id)
	if !ok {
		t.Fatal("missing child")
	}
	ref, e := workflowsqlite.ReadColdDefinition(t.Context(), workflowDBPath(c.scope.StateDir, c.hash), c.hash, workflow.DefinitionID(node.Definition.ID))
	if e != nil {
		t.Fatal(e)
	}
	def, e := readWorkflowDefinitionArtifact(c.scope.StateDir, c.hash, ref)
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := workflowConfiguredNode(c.scope.Config, &def, def.Nodes[0])
	if e != nil {
		t.Fatal(e)
	}
	raw, e := marshalFrozenRunConfig(cfg, cfg.Fingerprint())
	if e != nil {
		t.Fatal(e)
	}
	return b286ArtifactPath(t, b, id, goalDAGScopedBirthExpectedRefV1(contract.RedactJSON(raw), "application/json"))
}
func TestGoalDAGNativeParentBirthPublishB312PreCommitDrift(t *testing.T) {
	for _, mode := range []string{"artifact-inode", "journal-inode", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			b := b219New(t)
			o, _ := b312Owner(t, b)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var prev task.Task
			var changed string
			out, e := b.f.svc.claimPrepareAttachBindBirthPublishNativeScopedCohortObservedV1(ctx, o, func(stage string) error {
				if stage != "before_parent_birth" {
					return nil
				}
				prev, _ = b312Parent(t, b)
				if mode == "cancel" {
					cancel()
					return nil
				}
				if mode == "artifact-inode" {
					changed = b312ConfigPath(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
				} else {
					changed = b287OriginalJournal(t, b, 1)
				}
				raw, e := os.ReadFile(changed)
				if e != nil {
					return e
				}
				if e = os.Rename(changed, changed+".original"); e != nil {
					return e
				}
				return os.WriteFile(changed, raw, 0600)
			})
			if e == nil || out.ParentConfirmed || !out.Pairs.AllPairsBorn || !o.held.Load() || out.AttemptedParentRevision != 0 || out.BirthDigest != "" {
				t.Fatal("pre-CAS drift allowed", e, out.ParentConfirmed)
			}
			row, v := b312Parent(t, b)
			if !reflect.DeepEqual(row, prev) || v.Sequence != 5 || v.NativeScope.Birth != nil || v.NativeScope.OwedBirthSlots != 1 || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
				t.Fatal("drift changed original parent")
			}
			if changed != "" {
				before, e := os.ReadFile(changed + ".original")
				after, ae := os.ReadFile(changed)
				if e != nil || ae != nil || !bytes.Equal(before, after) {
					t.Fatal("drift fixture content altered", e, ae)
				}
			}
			snap := b198SnapshotV1(t, b.f.scopes()...)
			if _, e = b.f.svc.claimPrepareAttachBindBirthPublishNativeScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(snap, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("precommit hold replay")
			}
		})
	}
}
func TestGoalDAGNativeParentBirthPublishB312UnknownAfterCommit(t *testing.T) {
	for _, mode := range []string{"lost_ack", "sibling_sidecar"} {
		t.Run(mode, func(t *testing.T) {
			b := b219New(t)
			o, _ := b312Owner(t, b)
			out, e := b.f.svc.claimPrepareAttachBindBirthPublishNativeScopedCohortObservedV1(t.Context(), o, func(stage string) error {
				if stage != "after_parent_birth" {
					return nil
				}
				if mode == "lost_ack" {
					return errors.New("synthetic lost parent ack")
				}
				return os.WriteFile(b287OriginalJournal(t, b, 1)+"-journal", []byte("foreign retained"), 0600)
			})
			if e == nil || !errors.Is(e, errGoalDAGNativeParentBirthPublishHoldV1) || out.ParentConfirmed || !out.Pairs.AllPairsBorn || !o.held.Load() || out.AttemptedParentRevision == 0 || out.AttemptedParentHead == "" || out.BirthDigest == "" {
				t.Fatal("unknown parent ack promoted", e)
			}
			row, v := b312Parent(t, b)
			if row.Revision != out.AttemptedParentRevision || v.HeadDigest != out.AttemptedParentHead || v.Sequence != 6 || v.NativeScope.Birth == nil || v.NativeScope.Birth.Digest != out.BirthDigest || v.NativeScope.OwedBirthSlots != 0 || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
				t.Fatal("durable unknown parent fact not retained")
			}
			if mode == "lost_ack" {
				b312CheckActual(t, b, o, out)
			} else {
				raw, e := os.ReadFile(b287OriginalJournal(t, b, 1) + "-journal")
				if e != nil || string(raw) != "foreign retained" {
					t.Fatal("foreign sidecar altered", e)
				}
			}
			snap := b198SnapshotV1(t, b.f.scopes()...)
			if _, e = b.f.svc.claimPrepareAttachBindBirthPublishNativeScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(snap, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("unknown retry")
			}
		})
	}
}
