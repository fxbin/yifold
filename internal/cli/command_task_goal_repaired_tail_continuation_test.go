package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestGoalRepairedTailCLIExactFlagsV1(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	base := []string{"/original.json", "--expect-original-review-digest", sha, "--expect-original-grant-digest", sha, "--repair", "/repair.json", "--expect-repair-digest", sha, "--workspace", "/workspace", "--state-dir", "/state", "--json"}
	add := func(a []string, more ...string) []string { return append(append([]string{}, a...), more...) }
	grant := add(base, "--tail-max-model-requests", "10", "--accepted-at", "2026-01-01T00:00:00Z", "--expires-at", "2026-01-01T00:15:00Z", "--reason", "new separate decision")
	read := add(base, "--expect-tail-grant-digest", sha)
	for _, v := range []struct {
		action string
		a      []string
	}{{goalRepairedTailGrantActionV1, grant}, {goalRepairedTailReadActionV1, grant}, {goalRepairedTailReadActionV1, read}, {goalRepairedTailWatchActionV1, read}} {
		p, ok := parseGoalRepairedTailCLIArgsV1(v.action, v.a)
		if !ok || p.oldReview != sha || p.oldGrant != sha || p.repairFile != "/repair.json" || p.decision.ReviewDigest != sha {
			t.Fatal("valid exact shape", p)
		}
	}
	for _, v := range []struct {
		action string
		a      []string
	}{{goalRepairedTailGrantActionV1, read}, {goalRepairedTailReadActionV1, add(grant, "--expect-tail-grant-digest", sha)}, {goalRepairedTailReadActionV1, add(read, "--tail-max-model-requests", "10")}, {goalRepairedTailWatchActionV1, grant}, {goalRepairedTailWatchActionV1, base}, {goalRepairedTailGrantActionV1, add(grant, "--expect-tail-grant-digest", sha)}, {goalRepairedTailGrantActionV1, add(grant, "--tail-max-model-requests", "10")}, {goalRepairedTailReadActionV1, add(read, "--expect-review-digest", sha)}, {goalRepairedTailReadActionV1, add(read, "--repair", "/other")}, {goalRepairedTailWatchActionV1, add(read, "--allow-model")}, {goalRepairedTailGrantActionV1, add(grant, "--accepted-prefix", "2")}} {
		var out, err bytes.Buffer
		c := Command{Stdout: &out, Stderr: &err}
		if code := c.taskGoalRepairedTailContinuationV1(t.Context(), v.action, v.a); code != ExitUsage || out.Len() != 0 || !strings.Contains(err.String(), v.action) {
			t.Fatal("malformed route", v.action, code)
		}
	}
}
