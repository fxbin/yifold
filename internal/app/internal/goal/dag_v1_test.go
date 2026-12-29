package goal

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app/internal/taskplan"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

func dagDigest(i int) string { return fmt.Sprintf("sha256:%064x", i) }

func dagFixture(n int) GoalDAGPlanV1 {
	p := GoalDAGPlanV1{Version: 1, GoalID: "goal", GoalRevision: 1, ParentScopeDigest: dagDigest(1), ParentTaskDigest: dagDigest(2), AcceptanceDigest: dagDigest(3), MaxParallel: 1, TotalMaxModelRequests: uint64(n) * 2}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("task-%02d", i)
		p.Nodes = append(p.Nodes, GoalDAGNodeV1{
			TaskID: task.ID(id), GoalCriterionID: fmt.Sprintf("goal-%02d", i), ChildCriterionID: "child",
			Plan:          taskplan.ReviewAnchor{TaskRevision: 1, DefinitionRevision: 2, Digest: dagDigest(100 + i)},
			Definition:    GoalDAGDefinitionRefV1{ID: "plan-" + id, Revision: 2, Artifact: contract.Ref{SHA256: dagDigest(200 + i), Bytes: 100, MediaType: "application/json"}},
			WorkspaceHash: dagDigest(300 + i), StateScopeHash: dagDigest(400 + i), PhysicalScopeDigest: dagDigest(500 + i), ConfigFingerprint: dagDigest(600 + i), TaskDigest: dagDigest(700 + i),
			MaxModelRequests: 2, DependsOn: []task.ID{},
		})
	}
	return p
}

func TestGoalDAGV1CanonicalAndBounds(t *testing.T) {
	p := dagFixture(4)
	p.MaxParallel = 2
	p.Nodes[2].DependsOn = []task.ID{p.Nodes[1].TaskID, p.Nodes[0].TaskID}
	d, err := p.Digest()
	if err != nil {
		t.Fatal(err)
	}
	copy, err := p.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	if copy.Nodes[2].DependsOn[0] == p.Nodes[2].DependsOn[0] {
		t.Fatal("dependencies not sorted")
	}
	copy.Nodes[0], copy.Nodes[3] = copy.Nodes[3], copy.Nodes[0]
	if d2, err := copy.Digest(); err != nil || d2 != d {
		t.Fatalf("presentation changed digest: %s %v", d2, err)
	}
	copy.MaxParallel = 3
	if d2, err := copy.Digest(); err != nil || d2 == d {
		t.Fatalf("parallel cap not bound: %s %v", d2, err)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeGoalDAGPlanV1(raw)
	if err != nil {
		t.Fatal(err)
	}
	normalized, _ := p.Normalize()
	if !reflect.DeepEqual(decoded, normalized) {
		t.Fatal("strict decode lost graph")
	}
	full := dagFixture(32)
	full.MaxParallel = 16
	for i := range full.Nodes {
		for j := 0; j < i; j++ {
			full.Nodes[i].DependsOn = append(full.Nodes[i].DependsOn, full.Nodes[j].TaskID)
		}
	}
	raw, _ = json.Marshal(full)
	if _, err = DecodeGoalDAGPlanV1(raw); err != nil {
		t.Fatalf("bounded 32-node full DAG: %v", err)
	}
	if err := dagFixture(1).Validate(); err != nil {
		t.Fatal("singleton", err)
	}
}

func TestGoalDAGV1RejectsMalformed(t *testing.T) {
	cases := map[string]func(*GoalDAGPlanV1){
		"version":                  func(p *GoalDAGPlanV1) { p.Version = 2 },
		"parent-id":                func(p *GoalDAGPlanV1) { p.GoalID = "goal?" },
		"parent-identity":          func(p *GoalDAGPlanV1) { p.ParentScopeDigest = "not digest" },
		"parent-revision":          func(p *GoalDAGPlanV1) { p.GoalRevision = 0 },
		"parent-as-child":          func(p *GoalDAGPlanV1) { p.Nodes[0].TaskID = p.GoalID },
		"duplicate-task":           func(p *GoalDAGPlanV1) { p.Nodes[0].TaskID = p.Nodes[1].TaskID },
		"duplicate-goal-criterion": func(p *GoalDAGPlanV1) { p.Nodes[0].GoalCriterionID = p.Nodes[1].GoalCriterionID },
		"child-criterion":          func(p *GoalDAGPlanV1) { p.Nodes[0].ChildCriterionID = "" },
		"plan":                     func(p *GoalDAGPlanV1) { p.Nodes[0].Plan.Digest = "invalid" },
		"definition-drift":         func(p *GoalDAGPlanV1) { p.Nodes[0].Definition.Revision++ },
		"definition-preview":       func(p *GoalDAGPlanV1) { p.Nodes[0].Definition.Artifact.TruncatedPreview = "unexpected" },
		"state":                    func(p *GoalDAGPlanV1) { p.Nodes[0].StateScopeHash = "" },
		"config":                   func(p *GoalDAGPlanV1) { p.Nodes[0].ConfigFingerprint = "" },
		"task-digest":              func(p *GoalDAGPlanV1) { p.Nodes[0].TaskDigest = "" },
		"zero-cap":                 func(p *GoalDAGPlanV1) { p.Nodes[0].MaxModelRequests = 0 },
		"over-cap":                 func(p *GoalDAGPlanV1) { p.TotalMaxModelRequests++ },
		"overflow":                 func(p *GoalDAGPlanV1) { p.Nodes[0].MaxModelRequests = ^uint64(0); p.TotalMaxModelRequests = ^uint64(0) },
		"parallel-zero":            func(p *GoalDAGPlanV1) { p.MaxParallel = 0 },
		"parallel-count":           func(p *GoalDAGPlanV1) { p.MaxParallel = 5 },
		"missing-edge":             func(p *GoalDAGPlanV1) { p.Nodes[0].DependsOn = []task.ID{"missing"} },
		"self-edge":                func(p *GoalDAGPlanV1) { p.Nodes[0].DependsOn = []task.ID{p.Nodes[0].TaskID} },
		"cycle": func(p *GoalDAGPlanV1) {
			p.Nodes[0].DependsOn = []task.ID{p.Nodes[1].TaskID}
			p.Nodes[1].DependsOn = []task.ID{p.Nodes[0].TaskID}
		},
		"duplicate-edge":      func(p *GoalDAGPlanV1) { p.Nodes[0].DependsOn = []task.ID{p.Nodes[1].TaskID, p.Nodes[1].TaskID} },
		"same-workspace-only": func(p *GoalDAGPlanV1) { p.Nodes[0].WorkspaceHash = p.Nodes[1].WorkspaceHash },
		"same-state-only":     func(p *GoalDAGPlanV1) { p.Nodes[0].StateScopeHash = p.Nodes[1].StateScopeHash },
		"ambiguous-physical":  func(p *GoalDAGPlanV1) { p.Nodes[0].PhysicalScopeDigest = p.Nodes[1].PhysicalScopeDigest },
		"shared-independent": func(p *GoalDAGPlanV1) {
			p.Nodes[0].PhysicalScopeDigest = p.Nodes[1].PhysicalScopeDigest
			p.Nodes[0].StateScopeHash = p.Nodes[1].StateScopeHash
			p.Nodes[0].WorkspaceHash = p.Nodes[1].WorkspaceHash
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			p := dagFixture(4)
			mutate(&p)
			if err := p.Validate(); !errors.Is(err, task.ErrConflict) {
				t.Fatalf("invalid graph accepted: %v", err)
			}
		})
	}
	for _, n := range []int{0, 33} {
		if err := dagFixture(n).Validate(); err == nil {
			t.Fatalf("node bound %d allowed", n)
		}
	}
	p := dagFixture(32)
	p.MaxParallel = 17
	if err := p.Validate(); err == nil {
		t.Fatal("parallel upper limit absent")
	}
	p = dagFixture(3)
	p.Nodes[2].WorkspaceHash = p.Nodes[0].WorkspaceHash
	p.Nodes[2].StateScopeHash = p.Nodes[0].StateScopeHash
	p.Nodes[2].PhysicalScopeDigest = p.Nodes[0].PhysicalScopeDigest
	p.Nodes[2].DependsOn = []task.ID{p.Nodes[1].TaskID}
	p.Nodes[1].DependsOn = []task.ID{p.Nodes[0].TaskID}
	if err := p.Validate(); err != nil {
		t.Fatalf("transitively ordered resource reuse: %v", err)
	}
	raw, _ := json.Marshal(dagFixture(1))
	for name, body := range map[string]string{
		"duplicate":        strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1),
		"unknown":          strings.Replace(string(raw), `"version":1`, `"version":1,"grant":true`, 1),
		"case-alias":       strings.Replace(string(raw), `"version":1`, `"Version":1`, 1),
		"null-edge":        strings.Replace(string(raw), `"depends_on":[]`, `"depends_on":null`, 1),
		"missing-edge":     strings.Replace(string(raw), `,"depends_on":[]`, ` `, 1),
		"nested-duplicate": strings.Replace(string(raw), `"task_revision":1`, `"task_revision":1,"task_revision":1`, 1),
		"noninteger":       strings.Replace(string(raw), `"version":1`, `"version":1.0`, 1),
		"trailing":         string(raw) + "{}",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeGoalDAGPlanV1([]byte(body)); err == nil {
				t.Fatal("malformed manifest accepted")
			}
		})
	}
}

func dagObserve(t *testing.T, p GoalDAGPlanV1, i int, status string) GoalDAGObservationV1 {
	t.Helper()
	d, err := p.Digest()
	if err != nil {
		t.Fatal(err)
	}
	n := p.Nodes[i]
	nd, err := n.Digest()
	if err != nil {
		t.Fatal(err)
	}
	o := GoalDAGObservationV1{TaskID: n.TaskID, GraphDigest: d, NodeDigest: nd, Status: status}
	if status == GoalDAGObservedAccepted {
		o.AcceptedProof = &GoalDAGAcceptedProofV1{TaskRevision: 4, CriterionID: n.ChildCriterionID, ProofDigest: dagDigest(900 + i)}
	}
	return o
}

func TestGoalDAGV1ReadinessIndependentAndTransitive(t *testing.T) {
	p := dagFixture(5)
	p.MaxParallel = 2
	p.Nodes[2].DependsOn = []task.ID{p.Nodes[1].TaskID}
	p.Nodes[3].DependsOn = []task.ID{p.Nodes[0].TaskID, p.Nodes[1].TaskID}
	p.Nodes[4].DependsOn = []task.ID{p.Nodes[3].TaskID}
	o := []GoalDAGObservationV1{dagObserve(t, p, 0, GoalDAGObservedWaitingApproval), dagObserve(t, p, 1, GoalDAGObservedAdmitted), dagObserve(t, p, 2, GoalDAGObservedAdmitted), dagObserve(t, p, 3, GoalDAGObservedAdmitted), dagObserve(t, p, 4, GoalDAGObservedAccepted)}
	check := func(expected ...string) {
		t.Helper()
		got, err := ProjectGoalDAGV1(p, o)
		if err != nil {
			t.Fatal(err)
		}
		if !got.ReviewOnly || got.MaxParallel != 2 {
			t.Fatal("lost projection boundary")
		}
		for i, want := range expected {
			if got.Items[i].Status != want {
				t.Fatalf("node %d: got %s want %s", i, got.Items[i].Status, want)
			}
		}
		if got.Items[4].ObservedStatus != GoalDAGObservedAccepted {
			t.Fatal("historical observation discarded")
		}
		if got.AllListedAccepted {
			t.Fatal("premature aggregate")
		}
	}
	check(GoalDAGObservedWaitingApproval, GoalDAGReady, GoalDAGDependencyBlocked, GoalDAGDependencyBlocked, GoalDAGDependencyBlocked)
	o[1] = dagObserve(t, p, 1, GoalDAGObservedAccepted)
	check(GoalDAGObservedWaitingApproval, GoalDAGObservedAccepted, GoalDAGReady, GoalDAGDependencyBlocked, GoalDAGDependencyBlocked)
	o[0] = dagObserve(t, p, 0, GoalDAGObservedFailed)
	check(GoalDAGObservedFailed, GoalDAGObservedAccepted, GoalDAGReady, GoalDAGDependencyBlocked, GoalDAGDependencyBlocked)
	empty, err := ProjectGoalDAGV1(p, nil)
	if err != nil || empty.Items[0].Status != GoalDAGObservedUnknown || empty.Items[1].Status != GoalDAGObservedUnknown {
		t.Fatalf("missing observations produced readiness: %+v %v", empty, err)
	}
	for i := range o {
		o[i] = dagObserve(t, p, i, GoalDAGObservedAccepted)
	}
	final, err := ProjectGoalDAGV1(p, o)
	if err != nil || !final.AllListedAccepted || !final.ReviewOnly {
		t.Fatalf("exact listed completion not projected: %+v %v", final, err)
	}
}

func TestGoalDAGV1RejectsObservationDrift(t *testing.T) {
	p := dagFixture(2)
	for name, mutate := range map[string]func(*GoalDAGObservationV1){
		"wrong graph":          func(o *GoalDAGObservationV1) { o.GraphDigest = dagDigest(9999) },
		"wrong node":           func(o *GoalDAGObservationV1) { o.NodeDigest = dagDigest(9999) },
		"wrong task":           func(o *GoalDAGObservationV1) { o.TaskID = "unknown" },
		"missing proof":        func(o *GoalDAGObservationV1) { o.AcceptedProof = nil },
		"wrong criterion":      func(o *GoalDAGObservationV1) { o.AcceptedProof.CriterionID = "other" },
		"wrong revision":       func(o *GoalDAGObservationV1) { o.AcceptedProof.TaskRevision = 1 },
		"bad proof":            func(o *GoalDAGObservationV1) { o.AcceptedProof.ProofDigest = "fake" },
		"claim grants":         func(o *GoalDAGObservationV1) { o.Status = "authorized" },
		"proof on nonaccepted": func(o *GoalDAGObservationV1) { o.Status = GoalDAGObservedRunning },
	} {
		t.Run(name, func(t *testing.T) {
			o := dagObserve(t, p, 0, GoalDAGObservedAccepted)
			mutate(&o)
			if _, err := ProjectGoalDAGV1(p, []GoalDAGObservationV1{o}); !errors.Is(err, task.ErrConflict) {
				t.Fatalf("bad observation accepted %v", err)
			}
		})
	}
	a, b := dagObserve(t, p, 0, GoalDAGObservedAccepted), dagObserve(t, p, 1, GoalDAGObservedAccepted)
	if _, err := ProjectGoalDAGV1(p, []GoalDAGObservationV1{a, a}); err == nil {
		t.Fatal("duplicate accepted node")
	}
	b.AcceptedProof.ProofDigest = a.AcceptedProof.ProofDigest
	if _, err := ProjectGoalDAGV1(p, []GoalDAGObservationV1{a, b}); err == nil {
		t.Fatal("accepted proof replay")
	}
}
