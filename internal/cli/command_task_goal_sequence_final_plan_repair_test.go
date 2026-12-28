package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestGoalSequenceFinalPlanRepairCLIExactFlagsV1(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	root := []string{"/original-review.json", "--expect-review-digest", sha, "--workspace", "/workspace", "--state-dir", "/state", "--json"}
	add := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }
	grant := add(root, "--expect-grant-digest", sha)
	at := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	decision := add(root, "--accepted-at", at.Format(time.RFC3339Nano), "--expires-at", at.Add(15*time.Minute).Format(time.RFC3339Nano), "--reason", "original historical grant")
	for _, args := range [][]string{grant, decision} {
		if p, ok := parseGoalSequenceCLIArgsV2(goalSequenceReadActionV2, args); !ok || p.file != "/original-review.json" || p.decision.ReviewDigest != sha {
			t.Fatal("valid exact shape", p)
		}
	}
	for _, c := range []struct {
		name string
		args []string
	}{
		{"no original grant or decision", root},
		{"both historical identities", add(decision, "--expect-grant-digest", sha)},
		{"repeat scope", add(grant, "--workspace", "/other")},
		{"repeat grant", add(grant, "--expect-grant-digest", sha)},
		{"new maximum forbidden", add(grant, "--max-model-requests", "6")},
		{"new target forbidden", add(grant, "--next-task", "task_other")},
		{"new expiry forbidden", add(grant, "--expires-at", at.Format(time.RFC3339Nano))},
		{"write consent forbidden", add(grant, "--allow-complete")},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			command := Command{Stdout: &stdout, Stderr: &stderr}
			if code := command.taskGoalSequenceFinalPlanRepairV1(t.Context(), c.args); code != ExitUsage || stdout.Len() != 0 ||
				!strings.Contains(stderr.String(), goalSequenceFinalPlanRepairActionV1) {
				t.Fatal("invalid route shape returned usable stdout", code, stdout.String())
			}
		})
	}
}
