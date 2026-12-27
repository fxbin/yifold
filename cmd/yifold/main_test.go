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
	for _, name := range []string{"issue-plan-check", "delivery-check", "pr-snapshot-check", "pr-checkout-inspect", "issue-observe", "pr-ci-observe"} {
		if !credentialFreeCommand([]string{"task", name}) {
			t.Errorf("%s loaded credentials", name)
		}
	}
	if credentialFreeCommand([]string{"task", "run"}) {
		t.Fatal("task run must retain its normal credential policy")
	}
}
