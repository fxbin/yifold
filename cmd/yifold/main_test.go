package main

import "testing"

func TestCredentialFreeProjectVerificationNamespace(t *testing.T) {
	for _, args := range [][]string{
		{"workflow", "project-verify"},
		{"workflow", "project-verify", "preview", "--stdin"},
		{"workflow", "project-verify", "run", "--stdin"},
		{"workflow", "project-verify", "review", "--stdin"},
		{"workflow", "project-verify", "status", "--stdin"},
		{"workflow", "project-verify", "unknown", "--config", "outside"},
		{"workflow", "builder-agent-parallel-roots-preview"},
		{"workflow", "builder-agent-parallel-roots-status"},
		{"workflow", "builder-agent-parallel-roots-settle"},
		{"workflow", "builder-agent-parallel-auto-join-preview"},
		{"mcp", "inspect-contained-run"},
		{"workflow", "builder-agent-parallel-join-preview"},
		{"workflow", "builder-agent-parallel-join-status"},
		{"workflow", "builder-agent-parallel-human-preview"},
		{"workflow", "builder-agent-parallel-human-decide"},
		{"workflow", "builder-agent-parallel-accepted-handoff"},
	} {
		if !credentialFreeCommand(args) {
			t.Fatal("offline project verification namespace loaded credentials")
		}
	}
	for _, args := range [][]string{
		{"workflow", "project-verify-other", "preview", "--stdin"},
		{"workflow", "builder-agent-parallel-roots-start"},
		{"workflow", "builder-agent-parallel-auto-join-start"},
		{"workflow", "builder-agent-parallel-auto-join-preview-other"},
		{"workflow", "builder-agent-parallel-roots-cancel"},
		{"workflow", "builder-agent-parallel-roots-settle-other"},
		{"mcp", "inspect-contained-run-other"},
		{"mcp", "list"},
		{"mcp", "login"},
		{"workflow", "builder-agent-parallel-join-start"},
		{"workflow", "builder-agent-parallel-join-cancel"},
		{"workflow", "builder-agent-parallel-join-preview-other"},
		{"workflow", "builder-agent-parallel-human-preview-other"},
		{"workflow", "builder-agent-parallel-accepted-handoff-other"},
		{"workflow", "run"},
		{"workflow", "approve"},
		{"task", "start-goal-next-with-memory"},
	} {
		if credentialFreeCommand(args) {
			t.Fatal("ordinary namespace bypassed credentials")
		}
	}
}

func TestOfflineTaskEvidenceSkipsCredentialPreload(t *testing.T) {
	for _, name := range []string{"issue-plan-check", "delivery-check", "pr-snapshot-check", "pr-checkout-inspect", "issue-observe", "pr-ci-observe", "resume-goal-handoff", "review-goal-continuation", "read-goal-continuation", "review-deferred-goal-continuation", "grant-deferred-goal-continuation", "read-deferred-goal-continuation", "review-goal-sequence-continuation", "grant-goal-sequence-continuation", "read-goal-sequence-continuation", "review-goal-sequence-plan-repair", "review-goal-sequence-final-plan-repair", "preview-accepted-join", "create-accepted-join", "read-accepted-join", "review-goal-aggregate-acceptance", "confirm-goal-aggregate-acceptance", "read-goal-aggregate-acceptance"} {
		if !credentialFreeCommand([]string{"task", name}) {
			t.Errorf("%s loaded credentials", name)
		}
	}
	if credentialFreeCommand([]string{"task", "run"}) || credentialFreeCommand([]string{"task", "complete"}) || credentialFreeCommand([]string{"task", "resume-goal-handoff-other"}) || credentialFreeCommand([]string{"task", "start-reviewed-goal-continuation"}) || credentialFreeCommand([]string{"task", "read-goal-continuation-other"}) || credentialFreeCommand([]string{"task", "advance-deferred-goal-continuation"}) || credentialFreeCommand([]string{"task", "wait-deferred-goal-continuation"}) || credentialFreeCommand([]string{"task", "watch-goal-sequence-continuation"}) || credentialFreeCommand([]string{"task", "grant-deferred-goal-continuation-other"}) || credentialFreeCommand([]string{"task", "review-goal-sequence-final-plan-repair-other"}) {
		t.Fatal("task run must retain its normal credential policy")
	}
}

func TestBoundedGoalAndTaskCoordinatorCredentialScopeIsExact(t *testing.T) {
	for _, a := range []string{"builder-coordinator-preview", "builder-coordinator-save-preview", "builder-coordinator-save", "builder-coordinator-save-status", "review-goal-bounded-sequence", "grant-goal-bounded-sequence", "read-goal-bounded-sequence", "review-goal-bounded-sequence-plan-repair"} {
		if !credentialFreeCommand([]string{"task", a}) || credentialFreeCommand([]string{"task", a + "-other"}) {
			t.Fatal("unexpected credential scope", a)
		}
	}
	for _, a := range []string{"builder-coordinator-generate", "watch-goal-bounded-sequence"} {
		if credentialFreeCommand([]string{"task", a}) {
			t.Fatal("execution must retain normal credentials", a)
		}
	}
}

func TestAcceptedJoinTaskCredentialScopeIsExact(t *testing.T) {
	for _, a := range []string{"preview-accepted-join", "create-accepted-join", "read-accepted-join", "review-goal-aggregate-acceptance", "confirm-goal-aggregate-acceptance", "read-goal-aggregate-acceptance"} {
		if !credentialFreeCommand([]string{"task", a}) || credentialFreeCommand([]string{"task", a + "-other"}) {
			t.Fatal("explicit local task review/creation credential scope widened", a)
		}
	}
	if credentialFreeCommand([]string{"task", "run"}) {
		t.Fatal("ordinary task execution credential policy changed")
	}
}

func TestReviewedSkillCommandsSkipAmbientCredentialPreload(t *testing.T) {
	for _, scope := range []string{"skills", "skill"} {
		for _, action := range []string{"inspect-source", "review-source", "install-reviewed", "status-reviewed", "enable-reviewed", "review-candidate", "review-candidate-source", "review-reference-candidate-source", "disable-reviewed", "list-configured", "show-configured", "review-accepted-reuse", "review-failed-reuse", "review-failed-reference-reuse", "review-accepted-transfer", "review-accepted-author-history", "install-accepted-candidate", "install-accepted-reference-candidate", "install-accepted-transfer", "install-accepted-reference-transfer", "review-learning-opportunities", "compare-observed-reuse", "review-author-draft", "review-mcp-author-draft", "create-reviewed-author-task", "read-reviewed-author-task", "create-reviewed-mcp-author-task", "read-reviewed-mcp-author-task", "review-author-plan", "prepare-reviewed-author-plan", "read-author-plan", "review-mcp-author-plan", "prepare-reviewed-mcp-author-plan", "read-mcp-author-plan"} {
			if !credentialFreeCommand([]string{scope, action}) {
				t.Fatalf("%s %s loaded credentials", scope, action)
			}
		}
		for _, action := range []string{"review-source-other", "review-candidate-other", "review-candidate-source-other", "review-reference-candidate-source-other", "disable-reviewed-other", "list-configured-other", "show-configured-other", "review-accepted-reuse-other", "review-failed-reuse-other", "review-failed-reference-reuse-other", "review-accepted-transfer-other", "review-accepted-author-history-other", "install-accepted-candidate-other", "install-accepted-reference-candidate-other", "install-accepted-transfer-other", "install-accepted-reference-transfer-other", "review-learning-opportunities-other", "compare-observed-reuse-other", "review-author-draft-other", "review-mcp-author-draft-other", "create-reviewed-author-task-other", "read-reviewed-author-task-other", "create-reviewed-mcp-author-task-other", "read-reviewed-mcp-author-task-other", "review-author-plan-other", "prepare-reviewed-author-plan-other", "read-author-plan-other", "review-mcp-author-plan-other", "prepare-reviewed-mcp-author-plan-other", "read-mcp-author-plan-other", "enable", "install", "disable"} {
			if credentialFreeCommand([]string{scope, action}) {
				t.Fatalf("%s %s changed legacy policy", scope, action)
			}
		}
	}
	if !credentialFreeCommand([]string{"task", "review-prepared-reference-skill"}) || credentialFreeCommand([]string{"task", "start-prepared-with-reference-skill"}) || !credentialFreeCommand([]string{"task", "review-prepared-skill"}) || credentialFreeCommand([]string{"task", "start-prepared-with-skill"}) || credentialFreeCommand([]string{"task", "review-prepared-skill-other"}) {
		t.Fatal("manual skill preview and explicit execution require distinct credential policies")
	}
}

func TestResidentStatusSkipsCredentialPreload(t *testing.T) {
	if !credentialFreeCommand([]string{"runtime-host", "service", "resident-status"}) {
		t.Fatal("resident status loaded credentials")
	}
	if credentialFreeCommand([]string{"runtime-host", "service", "resident-status-other"}) || credentialFreeCommand([]string{"runtime-host", "service", "run"}) || credentialFreeCommand([]string{"runtime-host", "service", "recover"}) {
		t.Fatal("resident start or unknown command changed credential policy")
	}
}

func TestRepairedTailCredentialScopeIsExact(t *testing.T) {
	for _, a := range []string{"grant-goal-repaired-tail", "read-goal-repaired-tail"} {
		if !credentialFreeCommand([]string{"task", a}) || credentialFreeCommand([]string{"task", a + "-other"}) {
			t.Fatal("wrong repaired tail credential scope", a)
		}
	}
	if credentialFreeCommand([]string{"task", "watch-goal-repaired-tail"}) {
		t.Fatal("real watch must retain execution credentials policy")
	}
}
func TestPreparedSkillOptionCredentialScopeIsExact(t *testing.T) {
	if !credentialFreeCommand([]string{"task", "review-prepared-skill-option"}) || credentialFreeCommand([]string{"task", "review-prepared-skill-option-other"}) || credentialFreeCommand([]string{"task", "start-prepared-with-skill"}) {
		t.Fatal("prepared skill option credential or execution boundary changed")
	}
}

func TestGoalWatchCredentialScopeIsExact(t *testing.T) {
	for _, a := range []string{"goal-watch-start", "goal-watch-status", "goal-watch-stop", "goal-watch-takeover", "goal-watch-child-v1"} {
		if !credentialFreeCommand([]string{"runtime-host", "service", a}) || credentialFreeCommand([]string{"runtime-host", "service", a + "-other"}) {
			t.Fatal("wrong goal watch credential scope", a)
		}
	}
}

func TestBuilderAutoJoinResidentCredentialScopeIsExactB111(t *testing.T) {
	for _, action := range []string{"builder-auto-join-start", "builder-auto-join-status", "builder-auto-join-child-v1"} {
		if !credentialFreeCommand([]string{"runtime-host", "service", action}) {
			t.Errorf("original validated service %s must not ambient-load credentials", action)
		}
		for _, args := range [][]string{
			{"runtime-host", "service", action + "-other"},
			{"runtime-host", "recovery", action},
			{"runtime-host", action},
			{"workflow", action},
		} {
			if credentialFreeCommand(args) {
				t.Errorf("unrelated route changed policy: %v", args)
			}
		}
	}
	for _, args := range [][]string{
		{"runtime-host", "service", "builder-auto-join-child"},
		{"runtime-host", "service", "builder-auto-join-child-v2"},
		{"runtime-host", "service", "builder-auto-join"},
		{"runtime-host", "service"},
		{"workflow", "builder-agent-parallel-auto-join-start"},
	} {
		if credentialFreeCommand(args) {
			t.Errorf("ordinary or unknown route changed policy: %v", args)
		}
	}
}

func TestB112EvidenceRouteCredentialBoundary(t *testing.T) {
	if !credentialFreeCommand([]string{"workflow", "builder-agent-parallel-evidence"}) {
		t.Fatal("original team evidence cold-read must not preload credentials")
	}
	for _, args := range [][]string{
		{"workflow", "builder-agent-parallel-evidence-other"},
		{"workflow", "builder-agent-parallel-evidences"},
		{"workflow", "builder-agent-parallel-evidenc"},
		{"task", "builder-agent-parallel-evidence"},
		{"runtime-host", "service", "builder-agent-parallel-evidence"},
		{"workflow", "builder-agent-parallel-auto-join-start"},
	} {
		if credentialFreeCommand(args) {
			t.Fatalf("unexpected credential-free route: %v", args)
		}
	}
}

func TestB113SingleRouteCredentialBoundary(t *testing.T) {
	for _, action := range []string{"preview", "run", "review", "status"} {
		if !credentialFreeCommand([]string{"workflow", "project-verify-single", action, "--stdin"}) {
			t.Fatal("single independent verification must not preload credentials")
		}
	}
	for _, args := range [][]string{
		{"workflow", "project-verify-single-other"},
		{"workflow", "project-verify-singles"},
		{"task", "project-verify-single"},
		{"runtime-host", "service", "project-verify-single"},
		{"workflow", "builder-agent-parallel-auto-join-start"},
	} {
		if credentialFreeCommand(args) {
			t.Fatalf("unexpected credential-free route: %v", args)
		}
	}
}

func TestGoalDAGPreviewCredentialFreeB118(t *testing.T) {
	if !credentialFreeCommand([]string{"task", "goal-dag-preview", "goal", "manifest.json", "--json"}) {
		t.Fatal("DAG read-only preview would preload credentials")
	}
	for _, args := range [][]string{
		{"task", "goal-dag-preview-other"}, {"task", "goal-dag-execute"}, {"task", "goal-dag-status"}, {"task", "goal-dag-preview-run"}, {"task", "run"}, {"workflow", "goal-dag-preview"}, {"goal-dag-preview"},
	} {
		if credentialFreeCommand(args) {
			t.Fatalf("unrelated route skipped credentials: %v", args)
		}
	}
}
