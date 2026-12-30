//go:build darwin || linux

package app

import (
	"context"
	"reflect"
	"slices"
	"testing"
)

func TestGoalDAGDependencyPreviewB419ActualIndependentBranches(t *testing.T) {
	f := goalDAGPreviewFixture(t, 4)
	f.items[2].DependsOn = []TaskID{f.items[0].TaskID}
	f.items[3].DependsOn = []TaskID{f.items[1].TaskID}
	before := goalDAGSnapshotV1(t, f.scopes()...)
	for _, cap := range []int{1, 2} {
		// 单并行名额不改变两个根的依赖层就绪状态；不把它解释为两个运行名额。
		original, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, cap)
		if e != nil {
			t.Fatal(e)
		}
		result, e := f.svc.PreviewGoalDAGDependencyProgressV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, cap)
		if e != nil || !result.ReviewOnly || result.Basis != "initial_verified_unbound_graph" ||
			result.ReadinessScope != "dependency_only" || result.Capacity != "not_evaluated" ||
			result.DispatchAuthorized || !reflect.DeepEqual(original, result.Preview) ||
			!result.Progress.ReviewOnly || result.Progress.GraphDigest != original.Digest ||
			result.Progress.MaxParallel != cap || result.Progress.AllListedAccepted || len(result.Progress.Items) != 4 {
			t.Fatalf("exact initial review projection mismatch: %+v %v", result, e)
		}
		for i, originalNode := range f.items {
			found := false
			for _, item := range result.Progress.Items {
				if item.TaskID != originalNode.TaskID {
					continue
				}
				found = true
				expected := "ready"
				var blocked []TaskID
				if i >= 2 {
					expected = "dependency_blocked"
					blocked = []TaskID{f.items[i-2].TaskID}
				}
				if item.GoalCriterionID != originalNode.GoalCriterionID || item.ObservedStatus != "admitted" ||
					item.Status != expected || !slices.Equal(item.BlockedBy, blocked) {
					t.Fatalf("wrong independent dependency for item %d: %+v", i, item)
				}
			}
			if !found {
				t.Fatal("original child missing")
			}
		}
		reordered := slices.Clone(f.items)
		slices.Reverse(reordered)
		cold, e := (Service{NewProvider: f.svc.NewProvider}).PreviewGoalDAGDependencyProgressV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, reordered, cap)
		if e != nil || !reflect.DeepEqual(result, cold) {
			t.Fatal("reordered cold review differs", e)
		}
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("initial dependency preview wrote local state")
	}
}

func TestGoalDAGDependencyPreviewB419RejectsUnverifiedState(t *testing.T) {
	f := goalDAGPreviewFixture(t, 4)
	f.items[2].DependsOn = []TaskID{f.items[0].TaskID}
	f.items[3].DependsOn = []TaskID{f.items[1].TaskID}
	before := goalDAGSnapshotV1(t, f.scopes()...)
	for _, c := range []struct {
		name string
		edit func([]GoalDAGPreviewItemV1)
	}{
		{"cycle", func(items []GoalDAGPreviewItemV1) { items[0].DependsOn = []TaskID{items[2].TaskID} }},
		{"stale_anchor", func(items []GoalDAGPreviewItemV1) { items[0].Plan.TaskRevision++ }},
		{"scope_alias", func(items []GoalDAGPreviewItemV1) { items[1].Scope = items[0].Scope }},
		{"no_frozen_check", func(items []GoalDAGPreviewItemV1) { items[0].Scope.Config.Verification.Commands = nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			items := slices.Clone(f.items)
			c.edit(items)
			got, e := f.svc.PreviewGoalDAGDependencyProgressV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, items, 2)
			if e == nil || !reflect.DeepEqual(got, GoalDAGDependencyPreviewV1{}) {
				t.Fatal("unverified state produced readiness", e, got)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, e := f.svc.PreviewGoalDAGDependencyProgressV1(ctx, f.parent, f.goal.ID, f.goal.Revision, f.items, 2); e == nil || !reflect.DeepEqual(got, GoalDAGDependencyPreviewV1{}) {
		t.Fatal("cancelled input produced readiness")
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("rejected dependency preview wrote local state")
	}
	// 仅暂停合成 Task，检查旧、新修订都不会把它当成初始已审阅节点。
	paused, e := f.svc.PauseTask(t.Context(), f.items[0].Scope, f.items[0].TaskID, f.items[0].Plan.TaskRevision)
	if e != nil {
		t.Fatal(e)
	}
	before = goalDAGSnapshotV1(t, f.scopes()...)
	for _, revision := range []uint64{f.items[0].Plan.TaskRevision, paused.Revision} {
		items := slices.Clone(f.items)
		items[0].Plan.TaskRevision = revision
		got, e := f.svc.PreviewGoalDAGDependencyProgressV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, items, 2)
		if e == nil || !reflect.DeepEqual(got, GoalDAGDependencyPreviewV1{}) {
			t.Fatal("paused original task yielded readiness", e)
		}
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("paused dependency preview wrote local state")
	}
}
