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
	} {
		if !credentialFreeCommand(args) {
			t.Fatal("offline project verification namespace loaded credentials")
		}
	}
	for _, args := range [][]string{
		{"workflow", "project-verify-other", "preview", "--stdin"},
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
	for _, name := range []string{"issue-plan-check", "delivery-check", "pr-snapshot-check", "pr-checkout-inspect", "issue-observe", "pr-ci-observe", "resume-goal-handoff"} {
		if !credentialFreeCommand([]string{"task", name}) {
			t.Errorf("%s loaded credentials", name)
		}
	}
	if credentialFreeCommand([]string{"task", "run"}) || credentialFreeCommand([]string{"task", "complete"}) || credentialFreeCommand([]string{"task", "resume-goal-handoff-other"}) {
		t.Fatal("task run must retain its normal credential policy")
	}
}

func TestReviewedSkillCommandsSkipAmbientCredentialPreload(t *testing.T) {
	for _, scope := range []string{"skills", "skill"} {
		for _, action := range []string{"inspect-source", "review-source", "install-reviewed", "status-reviewed", "enable-reviewed", "review-candidate", "review-candidate-source", "disable-reviewed"} {
			if !credentialFreeCommand([]string{scope, action}) {
				t.Fatalf("%s %s loaded credentials", scope, action)
			}
		}
		for _, action := range []string{"review-source-other", "review-candidate-other", "review-candidate-source-other", "disable-reviewed-other", "enable", "install", "disable"} {
			if credentialFreeCommand([]string{scope, action}) {
				t.Fatalf("%s %s changed legacy policy", scope, action)
			}
		}
	}
	if !credentialFreeCommand([]string{"task", "review-prepared-skill"}) || credentialFreeCommand([]string{"task", "start-prepared-with-skill"}) || credentialFreeCommand([]string{"task", "review-prepared-skill-other"}) {
		t.Fatal("manual skill preview and explicit execution require distinct credential policies")
	}
}
