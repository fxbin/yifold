//go:build darwin || linux

package app

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

func dagDependencyFixtureB132(t *testing.T, prepared bool) (goalDAGPreviewFixtureV1, GoalDAGPreviewV1, goalDAGGrantRecordV1, string) {
	t.Helper()
	f := goalDAGPreviewFixture(t, 2)
	f.items[1].DependsOn = []TaskID{f.items[0].TaskID}
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	d := goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("a", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)}
	g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d)
	if e != nil {
		t.Fatal(e)
	}
	var claim string
	if prepared {
		pstate, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[0])
		if e != nil || !pstate.Prepared {
			t.Fatal("synthetic preparation", e)
		}
		claim = pstate.ClaimDigest
	} else {
		c, e := f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[0])
		if e != nil {
			t.Fatal(e)
		}
		claim = c.ClaimDigest
	}
	return f, p, g, claim
}

func TestGoalDAGDependencyGateB132(t *testing.T) {
	for _, prepared := range []bool{true, false} {
		name := "claimed_unknown"
		if prepared {
			name = "prepared_without_human_acceptance"
		}
		t.Run(name, func(t *testing.T) {
			f, p, g, claim := dagDependencyFixtureB132(t, prepared)
			roots := []goalDAGDependencySelectionV1{{Item: f.items[0], ClaimDigest: claim}}
			before := goalDAGSnapshotV1(t, f.scopes()...)
			out, e := f.svc.readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[1], roots)
			if e != nil || !out.ReviewOnly || out.Ready || out.GraphDigest != p.Digest || out.GrantDigest != g.GrantDigest || out.Target != f.items[1].TaskID || len(out.Blocked) != 1 || out.Blocked[0].TaskID != f.items[0].TaskID || out.Blocked[0].ClaimDigest != claim || out.Blocked[0].Status != name {
				t.Fatal("unaccepted prerequisite not held", e)
			}
			expectedRevision := f.items[0].Plan.TaskRevision
			if prepared {
				expectedRevision++
			}
			if out.Blocked[0].TaskRevision != expectedRevision {
				t.Fatal("wrong current predecessor revision")
			}
			cold, e := (Service{}).readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[1], roots)
			if e != nil || !reflect.DeepEqual(out, cold) {
				t.Fatal("cold dependency gate changed", e)
			}
			for _, tc := range []struct {
				name      string
				grant     string
				target    GoalDAGPreviewItemV1
				selection []goalDAGDependencySelectionV1
			}{
				{"missing prerequisite", g.GrantDigest, f.items[1], nil},
				{"wrong prerequisite", g.GrantDigest, f.items[1], []goalDAGDependencySelectionV1{{Item: f.items[1], ClaimDigest: claim}}},
				{"wrong claim", g.GrantDigest, f.items[1], []goalDAGDependencySelectionV1{{Item: f.items[0], ClaimDigest: "sha256:" + strings.Repeat("b", 64)}}},
				{"wrong grant", "sha256:" + strings.Repeat("c", 64), f.items[1], roots},
				{"root target", g.GrantDigest, f.items[0], roots},
			} {
				t.Run(tc.name, func(t *testing.T) {
					got, e := f.svc.readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, tc.grant, tc.target, tc.selection)
					if e == nil || !reflect.DeepEqual(got, goalDAGDependencyGateV1{}) {
						t.Fatal("false dependency proof", e)
					}
				})
			}
			bad := roots[0]
			bad.Item.Scope = f.items[1].Scope
			if _, e := f.svc.readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[1], []goalDAGDependencySelectionV1{bad}); e == nil {
				t.Fatal("aliased predecessor scope accepted")
			}
			stale := roots[0]
			stale.Item.Plan.TaskRevision++
			if _, e := f.svc.readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[1], []goalDAGDependencySelectionV1{stale}); e == nil {
				t.Fatal("stale original predecessor accepted")
			}
			if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
				t.Fatal("gate wrote claim or state")
			}
			parent, e := f.svc.PauseTask(t.Context(), f.parent, f.goal.ID, f.goal.Revision)
			if e != nil || parent.State != task.Paused {
				t.Fatal("fixture parent drift", e)
			}
			before = goalDAGSnapshotV1(t, f.scopes()...)
			got, e := f.svc.readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, g.GrantDigest, f.items[1], roots)
			if e == nil || got.Ready {
				t.Fatal("stale parent grant admitted successor")
			}
			if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
				t.Fatal("stale gate changed state")
			}
		})
	}
}

func TestGoalDAGDependencyJoinGateB132(t *testing.T) {
	f := goalDAGPreviewFixture(t, 3)
	f.items[2].DependsOn = []TaskID{f.items[0].TaskID, f.items[1].TaskID}
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	grant, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("a", 64), AcceptedAt: now, ExpiresAt: now.Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	a, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, grant.GrantDigest, f.items[0])
	if e != nil || !a.Prepared {
		t.Fatal(e)
	}
	b, e := f.svc.reserveGoalDAGRootV1(t.Context(), f.parent, p.Plan, grant.GrantDigest, f.items[1])
	if e != nil {
		t.Fatal(e)
	}
	// 调用顺序与原 DAG 的规范依赖顺序不同，仍要求每条直接前继且只观察一次。
	selections := []goalDAGDependencySelectionV1{{Item: f.items[1], ClaimDigest: b.ClaimDigest}, {Item: f.items[0], ClaimDigest: a.ClaimDigest}}
	before := goalDAGSnapshotV1(t, f.scopes()...)
	view, e := f.svc.readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, grant.GrantDigest, f.items[2], selections)
	if e != nil || view.Ready || len(view.Blocked) != 2 {
		t.Fatal("joint gate incomplete", e)
	}
	status := map[TaskID]string{}
	for _, blocked := range view.Blocked {
		status[blocked.TaskID] = blocked.Status
	}
	if status[f.items[0].TaskID] != "prepared_without_human_acceptance" || status[f.items[1].TaskID] != "claimed_unknown" {
		t.Fatal("wrong independent predecessor observation")
	}
	for _, bad := range [][]goalDAGDependencySelectionV1{selections[:1], {selections[0], selections[0]}} {
		if _, e := f.svc.readGoalDAGDependencyGateV1(t.Context(), f.parent, p.Plan, grant.GrantDigest, f.items[2], bad); e == nil {
			t.Fatal("partial or duplicate predecessor set accepted")
		}
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("joint gate wrote original state")
	}
}
