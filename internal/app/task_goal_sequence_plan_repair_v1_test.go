package app

import (
	"slices"
	"testing"
)

func TestGoalSequenceRepairDefinitionOnlyReducedCapV1(t *testing.T) {
	base := WorkflowDefinition{Revision: 1, MaxModelRequests: 5, Name: "原计划", Nodes: []WorkflowNode{{ID: "worker", Prompt: "原冻结正文", MaxAttempts: 1}}}
	for _, tc := range []struct {
		name   string
		change func(*WorkflowDefinition)
		cap    uint64
		want   bool
	}{
		{"unchanged", func(*WorkflowDefinition) {}, 5, true},
		{"later same cap", func(d *WorkflowDefinition) { d.Revision++ }, 5, true},
		{"later lower cap", func(d *WorkflowDefinition) { d.Revision++; d.MaxModelRequests = 4 }, 5, true},
		{"same revision lower", func(d *WorkflowDefinition) { d.MaxModelRequests = 4 }, 5, false},
		{"higher cap", func(d *WorkflowDefinition) { d.Revision++; d.MaxModelRequests = 6 }, 5, false},
		{"unlimited", func(d *WorkflowDefinition) { d.Revision++; d.MaxModelRequests = 0 }, 5, false},
		{"stale revision", func(d *WorkflowDefinition) { d.Revision = 0 }, 5, false},
		{"wrong original cap", func(d *WorkflowDefinition) { d.Revision++ }, 6, false},
		{"changed prompt", func(d *WorkflowDefinition) { d.Revision++; d.Nodes[0].Prompt = "不同正文" }, 5, false},
		{"changed kind", func(d *WorkflowDefinition) { d.Revision++; d.Nodes[0].Kind = "verify" }, 5, false},
		{"changed root", func(d *WorkflowDefinition) { d.Revision++; d.WorkspaceHash = "other" }, 5, false},
		{"new retry", func(d *WorkflowDefinition) { d.Revision++; d.Nodes[0].MaxAttempts = 2 }, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := base
			d.Nodes = slices.Clone(base.Nodes)
			tc.change(&d)
			if got := goalSequenceRepairEqualDefinitionV1(base, d, tc.cap); got != tc.want {
				t.Fatal(got, tc.want)
			}
		})
	}
}
