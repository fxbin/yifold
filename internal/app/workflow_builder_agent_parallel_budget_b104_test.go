package app

import (
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
)

func TestBuilderParallelBudgetB104Derivation(t *testing.T) {
	base := config.Defaults()
	base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	base.Provider.BaseURL = "https://fixture.example/v1"
	base.Provider.Model = "fixture-model"
	base.Provider.Admission = config.ProviderAdmissionRequired
	base.Budget.MaxTurns = 4
	base.Budget.MaxToolCalls = 6
	frozen := base.Fingerprint()
	// Reconstruct the old derivation independently, including its exact config identity.
	old, err := builderAgentConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	old.Budget.MaxTurns = 2
	old.Budget.MaxToolCalls = 2
	old.Budget.MaxWallTime = "3m0s"
	old.Context.AutoCompact = false
	legacy, err := builderParallelConfigWithBudgetV1(base, nil)
	if err != nil || !reflect.DeepEqual(old, legacy) || old.Fingerprint() != legacy.Fingerprint() {
		t.Fatal("legacy derivation changed", err)
	}

	expanded := &workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 6, TotalMaxModelRequests: 9}
	next, err := builderParallelConfigWithBudgetV1(base, expanded)
	if err != nil {
		t.Fatal(err)
	}
	if next.Budget.MaxTurns != 4 || next.Budget.MaxToolCalls != 6 || next.Fingerprint() == legacy.Fingerprint() {
		t.Fatal("explicit budget not reflected in frozen configuration")
	}
	want := legacy
	want.Budget.MaxTurns, want.Budget.MaxToolCalls = 4, 6
	if !reflect.DeepEqual(next, want) || next.Policy.Write != "deny" || next.Policy.Exec != "deny" ||
		next.Tools != (config.ToolsConfig{VerificationFilesOnly: true}) || base.Fingerprint() != frozen {
		t.Fatal("budget change expanded capability or mutated base config")
	}

	for _, tc := range []struct {
		name                 string
		budget               workflow.BuilderAgentParallelBudgetV1
		baseTurns, baseTools int
	}{
		{"base-turn-cap", *expanded, 3, 6},
		{"base-tool-cap", *expanded, 4, 5},
		{"aggregate-under-reservation", workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 6, TotalMaxModelRequests: 6}, 4, 6},
		{"aggregate-over-maximum", workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 6, TotalMaxModelRequests: 10}, 4, 6},
		{"turn-over-maximum", workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 5, RootMaxToolCalls: 6, TotalMaxModelRequests: 9}, 10, 10},
		{"tool-over-maximum", workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 7, TotalMaxModelRequests: 9}, 10, 10},
		{"zero-turns", workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 0, RootMaxToolCalls: 6, TotalMaxModelRequests: 9}, 4, 6},
		{"zero-tools", workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 0, TotalMaxModelRequests: 9}, 4, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			cfg.Budget.MaxTurns, cfg.Budget.MaxToolCalls = tc.baseTurns, tc.baseTools
			if _, e := builderParallelConfigWithBudgetV1(cfg, &tc.budget); e == nil {
				t.Fatal("unreviewable or widened budget accepted")
			}
		})
	}
}
