package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestGoalBoundedPlanRepairCLIExactFlagsV1(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	root := []string{"/original-review.json", "--expect-review-digest", sha, "--workspace", "/workspace", "--state-dir", "/state", "--json"}
	add := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }
	grant := add(root, "--expect-grant-digest", sha)
	at := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	decision := add(root, "--accepted-at", at.Format(time.RFC3339Nano), "--expires-at", at.Add(15*time.Minute).Format(time.RFC3339Nano), "--reason", "original historical grant")
	for _, args := range [][]string{grant, decision} {
		if p, ok := parseGoalSequenceCLIArgsV3(goalSequenceReadActionV3, args); !ok || p.file != "/original-review.json" || p.decision.ReviewDigest != sha {
			t.Fatal("valid exact shape", p)
		}
	}
	for _, c := range []struct {
		name string
		args []string
	}{
		{"no-original", root}, {"both-original-identities", add(decision, "--expect-grant-digest", sha)}, {"repeat-scope", add(grant, "--workspace", "/other")}, {"repeat-grant", add(grant, "--expect-grant-digest", sha)}, {"new-cap", add(grant, "--max-model-requests", "6")}, {"next-task", add(grant, "--next-task", "task_other")}, {"new-expiry", add(grant, "--expires-at", at.Format(time.RFC3339Nano))}, {"execution-consent", add(grant, "--allow-model")}, {"selected-prefix", add(grant, "--accepted-prefix", "2")},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, err bytes.Buffer
			command := Command{Stdout: &out, Stderr: &err}
			if code := command.taskGoalBoundedSequencePlanRepairV1(t.Context(), c.args); code != ExitUsage || out.Len() != 0 || !strings.Contains(err.String(), goalBoundedSequencePlanRepairActionV1) {
				t.Fatal("invalid route output", code, out.String())
			}
		})
	}
}
