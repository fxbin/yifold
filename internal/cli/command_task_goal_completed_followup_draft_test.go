package cli

import (
	"strings"
	"testing"
)

func TestCompletedGoalFollowupCLIExactFlagsV1(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	good := []string{"task_1_AAAAAAAAAAAAAAAAAAAAAA", "--result-revision", "2", "--expect-review-digest", sha, "--expect-decision-digest", sha, "--criterion", "a", "--criterion", "b", "--purpose", "new explicit purpose", "--max-model-requests", "4", "--total-model-requests", "8", "--workspace", "/workspace", "--state-dir", "/state", "--config", "/config.yaml", "--json"}
	if p, ok := parseCompletedGoalFollowupCLIArgsV1(good); !ok || p.query.ProposedMaxModelRequests != 4 || p.query.ProposedTotalModelRequests != 8 || len(p.query.CriterionIDs) != 2 {
		t.Fatal("exact new route refused")
	}
	change := func(key, value string) []string {
		a := append([]string(nil), good...)
		for i, v := range a {
			if v == key {
				a[i+1] = value
				return a
			}
		}
		t.Fatal("test flag absent", key)
		return nil
	}
	add := func(v ...string) []string { return append(append([]string(nil), good...), v...) }
	for _, c := range []struct {
		name string
		args []string
	}{
		{"no JSON", good[:len(good)-1]},
		{"duplicate json", add("--json")},
		{"repeat criterion", add("--criterion", "b")},
		{"explicit approval forbidden", add("--allow-complete")},
		{"old grant forbidden", add("--expect-grant-digest", sha)},
		{"implicit execution forbidden", add("--autonomous")},
		{"duplicate scope", add("--workspace", "/another")},
		{"alias shape", change("--workspace", "/workspace/../other")},
		{"wrong revision", change("--result-revision", "1")},
		{"wrong budget", change("--total-model-requests", "7")},
		{"overflow", change("--max-model-requests", "18446744073709551615")},
		{"padding budget", change("--max-model-requests", "04")},
		{"control purpose", change("--purpose", "user\ntext")},
		{"invalid utf8", change("--purpose", "\xff")},
		{"empty purpose", change("--purpose", " ")},
		{"invalid id", change("--criterion", "../a")},
		{"too many", add("--criterion", "c", "--criterion", "d", "--criterion", "e", "--criterion", "f", "--criterion", "g", "--criterion", "h", "--criterion", "i")},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, ok := parseCompletedGoalFollowupCLIArgsV1(c.args); ok {
				t.Fatal("unsafe shape admitted")
			}
		})
	}
}
