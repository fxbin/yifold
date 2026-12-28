package main

import (
	"strings"
	"testing"
)

func TestB102ExactCredentialFreeRoutes(t *testing.T) {
	for _, route := range [][]string{
		{"skills", "review-accepted-reference-reuse"},
		{"task", "review-builder-join-progress"}, {"task", "confirm-builder-join-progress"}, {"task", "read-builder-join-progress"},
		{"task", "create-reviewed-completed-goal-followup"}, {"task", "read-completed-goal-followup-creation"},
		{"runtime-host", "service", "supervisor-witness"},
	} {
		if !credentialFreeCommand(route) {
			t.Fatal("missing exact route", route)
		}
		bad := append([]string(nil), route...)
		bad[len(bad)-1] += "-other"
		if credentialFreeCommand(bad) {
			t.Fatal("adjacent route exempt", bad)
		}
	}
	exact := []string{"inspect", "--skill-stage-publication", "--workspace", "/physical/workspace", "--state-dir", "/physical/state", "--config", "/physical/config.yaml", "--operation-id", "op_1_" + strings.Repeat("a", 22), "--started-event-hash", strings.Repeat("a", 64), "--json", "run_1_" + strings.Repeat("b", 22)}
	if !credentialFreeCommand(exact) {
		t.Fatal("exact inspection not exempt")
	}
	for _, bad := range [][]string{exact[:len(exact)-1], append(append([]string(nil), exact...), "--trial-activation"), append(append([]string(nil), exact...), "--skill-stage-publication"), {"inspect", "--skill-stage-publication-other"}, {"inspect", "--json", "run_1_" + strings.Repeat("a", 22)}} {
		if credentialFreeCommand(bad) {
			t.Fatal("malformed inspection exempt", bad)
		}
	}
}
