//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

type goalDAGInitialFixtureV1 struct {
	f       goalDAGPreviewFixtureV1
	preview GoalDAGPreviewV1
	grant   goalDAGGrantRecordV1
}

func newGoalDAGInitialFixtureV1(t *testing.T, n, cap int, dependency bool) goalDAGInitialFixtureV1 {
	t.Helper()
	f := goalDAGWorkerPreviewFixtureV1(t, n)
	if dependency {
		f.items[n-1].DependsOn = []TaskID{f.items[0].TaskID}
	}
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, cap)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	return goalDAGInitialFixtureV1{f, p, g}
}
func (x goalDAGInitialFixtureV1) item(id TaskID) GoalDAGPreviewItemV1 {
	for _, it := range x.f.items {
		if it.TaskID == id {
			return it
		}
	}
	return GoalDAGPreviewItemV1{}
}
func initialResultV1(t *testing.T, out []goalDAGInitialRootOutcomeV1, id TaskID) goalDAGInitialRootOutcomeV1 {
	t.Helper()
	for _, o := range out {
		if o.TaskID == id {
			return o
		}
	}
	t.Fatal("missing initial node")
	return goalDAGInitialRootOutcomeV1{}
}

func TestGoalDAGInitialRootsV1TwoDisjointOverlap(t *testing.T) {
	x := newGoalDAGInitialFixtureV1(t, 3, 2, true)
	svc := x.f.svc
	parentBefore := goalDAGSnapshotV1(t, x.f.parent)
	dep := x.f.items[2]
	depBefore := goalDAGSnapshotV1(t, dep.Scope)
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	defer closeOnceTestV1(release)
	var sends, factories atomic.Int32
	svc.NewProvider = func(config.Config) (ports.Provider, error) {
		factories.Add(1)
		return goalDAGWorkerFakeV1{check: func(ctx context.Context, _ ports.ModelRequest) error {
			sends.Add(1)
			entered <- struct{}{}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}}, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	type result struct {
		out []goalDAGInitialRootOutcomeV1
		err error
	}
	done := make(chan result, 1)
	items := slices.Clone(x.f.items)
	slices.Reverse(items)
	go func() {
		o, e := svc.runGoalDAGInitialRootsV1(ctx, x.f.parent, x.preview.Plan, x.grant.GrantDigest, items, nil)
		done <- result{o, e}
	}()
	for range 2 {
		select {
		case <-entered:
		case r := <-done:
			t.Fatalf("serial/parallel scheduler ended before both native sends: %+v %v", r.out, r.err)
		case <-ctx.Done():
			t.Fatal("native sends did not overlap", ctx.Err())
		}
	}
	// Both real child attachment rows and native first Workflows exist before
	// either synthetic Provider is released. Parent remains unaccepted.
	a, b := dagPrepareColdTaskV1(t, x.f.items[0]), dagPrepareColdTaskV1(t, x.f.items[1])
	if a.WorkflowBinding == nil || b.WorkflowBinding == nil || !a.WorkflowBinding.Attached || !b.WorkflowBinding.Attached || a.WorkflowBinding.WorkflowID == b.WorkflowBinding.WorkflowID || a.WorkflowBinding.GoalDAGClaim.Attachment.WorkerRunID == b.WorkflowBinding.GoalDAGClaim.Attachment.WorkerRunID {
		t.Fatal("distinct attachments not observed before parallel send")
	}
	closeOnceTestV1(release)
	var r result
	select {
	case r = <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if r.err != nil || len(r.out) != 3 || sends.Load() != 2 || factories.Load() != 2 {
		t.Fatal("initial roots result", r.err, sends.Load(), factories.Load())
	}
	for i, n := range x.preview.Plan.Nodes {
		if r.out[i].TaskID != n.TaskID {
			t.Fatal("not canonical result order")
		}
		o := r.out[i]
		if len(n.DependsOn) == 0 {
			if o.Err != nil || o.Outcome.Phase != "worker_observed" || !o.Outcome.Worker.RunObserved || !o.Outcome.Worker.AttemptRecorded || o.Outcome.Worker.RunPhase != "completed" {
				t.Fatal("native worker outcome", o.Err)
			}
		} else if o.Outcome.Phase != "dependency_blocked" || o.Outcome.ClaimRecorded || o.Outcome.Worker.AttemptRecorded {
			t.Fatal("dependent node admitted")
		}
	}
	if !reflect.DeepEqual(depBefore, goalDAGSnapshotV1(t, dep.Scope)) {
		t.Fatal("dependent source/state changed")
	}
	_, hash, e := x.f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	if parentBefore[x.f.parent.databasePath(hash)] != goalDAGSnapshotV1(t, x.f.parent)[x.f.parent.databasePath(hash)] {
		t.Fatal("parent Task acceptance mutated")
	}
}
func closeOnceTestV1(ch chan struct{}) {
	select {
	case <-ch:
	default:
		close(ch)
	}
}

func TestGoalDAGInitialRootsV1CapAndNoRefill(t *testing.T) {
	for _, failed := range []bool{false, true} {
		name := "cap1"
		if failed {
			name = "first selected root lock HOLD"
		}
		t.Run(name, func(t *testing.T) {
			cap := 1
			if failed {
				cap = 2
			}
			x := newGoalDAGInitialFixtureV1(t, 3, cap, false)
			svc := x.f.svc
			var sends atomic.Int32
			svc.NewProvider = func(config.Config) (ports.Provider, error) {
				return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { sends.Add(1); return nil }}, nil
			}
			ordered := x.preview.Plan.Nodes
			deferred := x.item(ordered[len(ordered)-1].TaskID)
			deferredBefore := goalDAGSnapshotV1(t, deferred.Scope)
			if failed {
				first := x.item(ordered[0].TaskID)
				sc, hash, e := first.Scope.resolve()
				if e != nil {
					t.Fatal(e)
				}
				lease, e := acquireWorkspaceLock(sc.StateDir, hash)
				if e != nil {
					t.Fatal(e)
				}
				defer lease.Release()
			}
			out, e := svc.runGoalDAGInitialRootsV1(t.Context(), x.f.parent, x.preview.Plan, x.grant.GrantDigest, x.f.items, nil)
			if len(out) != 3 || sends.Load() != 1 {
				t.Fatal("reviewed cap not enforced", e, sends.Load())
			}
			if failed {
				if e == nil || out[0].Err == nil || !out[0].Outcome.ClaimRecorded || out[0].Outcome.Worker.AttemptRecorded || out[1].Outcome.Phase != "worker_observed" {
					t.Fatal("failed root not retained or independent root did not complete", e)
				}
			} else {
				if e != nil || out[0].Outcome.Phase != "worker_observed" || out[1].Outcome.Phase != "capacity_deferred" {
					t.Fatal("cap1 selection", e)
				}
			}
			if out[2].Outcome.Phase != "capacity_deferred" || out[2].Outcome.ClaimRecorded || !reflect.DeepEqual(deferredBefore, goalDAGSnapshotV1(t, deferred.Scope)) {
				t.Fatal("unexpected capacity refill")
			}
			if _, e = svc.runGoalDAGInitialRootsV1(t.Context(), x.f.parent, x.preview.Plan, x.grant.GrantDigest, x.f.items, nil); e == nil || sends.Load() != 1 {
				t.Fatal("initial rerun accepted")
			}
		})
	}
}

func TestGoalDAGInitialRootsV1PreflightHolds(t *testing.T) {
	for _, name := range []string{"parent lock", "missing original lock", "old claim-only", "duplicate input", "omitted dependency"} {
		t.Run(name, func(t *testing.T) {
			x := newGoalDAGInitialFixtureV1(t, 3, 2, true)
			svc := x.f.svc
			var factories atomic.Int32
			svc.NewProvider = func(config.Config) (ports.Provider, error) { factories.Add(1); return nil, errors.New("provider trap") }
			items := slices.Clone(x.f.items)
			switch name {
			case "parent lock":
				sc, hash, e := x.f.parent.resolve()
				if e != nil {
					t.Fatal(e)
				}
				lease, e := acquireWorkspaceLock(sc.StateDir, hash)
				if e != nil {
					t.Fatal(e)
				}
				defer lease.Release()
			case "missing original lock":
				sc, hash, e := x.f.parent.resolve()
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Remove(workspaceLockPath(sc.StateDir, hash)); e != nil {
					t.Fatal(e)
				}
			case "old claim-only":
				if _, e := svc.reserveGoalDAGRootWithWitnessV1(t.Context(), x.f.parent, x.preview.Plan, x.grant.GrantDigest, x.f.items[0]); e != nil {
					t.Fatal(e)
				}
			case "duplicate input":
				items[1] = items[0]
			case "omitted dependency":
				items[2].DependsOn = nil
			}
			before := goalDAGSnapshotV1(t, x.f.scopes()...)
			if out, e := svc.runGoalDAGInitialRootsV1(t.Context(), x.f.parent, x.preview.Plan, x.grant.GrantDigest, items, nil); e == nil || len(out) != 0 || factories.Load() != 0 {
				t.Fatal("invalid initial input dispatched", e)
			}
			if after := goalDAGSnapshotV1(t, x.f.scopes()...); !reflect.DeepEqual(before, after) {
				t.Fatal("preflight HOLD changed state")
			}
		})
	}
}
