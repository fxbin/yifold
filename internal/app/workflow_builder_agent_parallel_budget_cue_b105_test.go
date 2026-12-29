package app

import (
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
)

func TestBuilderParallelBudgetCueBindingB105(t *testing.T) {
	permit := &workflow.BuilderAgentParallelAutoJoinPermitV1{}
	budget := &workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 6, TotalMaxModelRequests: 9}
	for _, tc := range []struct {
		name  string
		claim workflow.BuilderAgentParallelRootsClaimV1
		want  bool
	}{
		{"legacy-manual", workflow.BuilderAgentParallelRootsClaimV1{}, false},
		{"legacy-auto", workflow.BuilderAgentParallelRootsClaimV1{AutoJoin: permit}, false},
		{"b104-auto", workflow.BuilderAgentParallelRootsClaimV1{AutoJoin: permit, Budget: budget}, false},
		{"manual-invalid-cue", workflow.BuilderAgentParallelRootsClaimV1{Budget: &workflow.BuilderAgentParallelBudgetV1{CueVersion: 1}}, false},
		{"explicit-auto", workflow.BuilderAgentParallelRootsClaimV1{AutoJoin: permit, Budget: &workflow.BuilderAgentParallelBudgetV1{CueVersion: 1}}, true},
		{"unknown-auto", workflow.BuilderAgentParallelRootsClaimV1{AutoJoin: permit, Budget: &workflow.BuilderAgentParallelBudgetV1{CueVersion: 2}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if builderParallelBudgetCueEnabledV1(tc.claim) != tc.want {
				t.Fatal("wrong claim cue binding")
			}
		})
	}
	if (&builderParallelJoinPermitV1{}).budgetCueEnabled() {
		t.Fatal("Join inherited root cue")
	}
	base := config.Defaults()
	base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	base.Provider.BaseURL = "https://fixture.example/v1"
	base.Provider.Model = "fixture-model"
	base.Budget.MaxTurns = 4
	base.Budget.MaxToolCalls = 6
	before, err := builderParallelConfigWithBudgetV1(base, budget)
	if err != nil {
		t.Fatal(err)
	}
	withCue := *budget
	withCue.CueVersion = 1
	after, err := builderParallelConfigWithBudgetV1(base, &withCue)
	if err != nil || !reflect.DeepEqual(before, after) || before.Fingerprint() != after.Fingerprint() {
		t.Fatal("cue expanded execution config", err)
	}
	withCue.CueVersion = 2
	if _, err = builderParallelConfigWithBudgetV1(base, &withCue); err == nil {
		t.Fatal("unknown cue accepted")
	}
}
