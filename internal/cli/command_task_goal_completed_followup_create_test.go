package cli

import (
	"strings"
	"testing"
)

func TestCompletedGoalFollowupCreationCLIExactV1(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	read := []string{"/draft.json", "--expect-draft-digest", sha, "--accepted-at", "2026-12-28T15:00:00Z", "--reason", "explicit fresh ordinary creation", "--workspace", "/workspace", "--state-dir", "/state", "--config", "/config.yaml", "--json"}
	add := func(a []string, v ...string) []string { return append(append([]string(nil), a...), v...) }
	change := func(a []string, key, value string) []string {
		b := append([]string(nil), a...)
		for i, v := range b {
			if v == key {
				b[i+1] = value
				return b
			}
		}
		t.Fatal("missing flag")
		return nil
	}
	create := add(read, "--allow-create")
	for _, a := range []struct {
		action string
		args   []string
	}{{completedGoalFollowupCreateActionV1, create}, {completedGoalFollowupReadActionV1, read}} {
		if p, ok := parseCompletedGoalFollowupCreationCLIArgsV1(a.action, a.args); !ok || !p.decision.AllowCreate || p.decision.DraftDigest != sha {
			t.Fatal("strict original shape rejected")
		}
	}
	for _, c := range []struct {
		name, action string
		args         []string
	}{
		{"no consent", completedGoalFollowupCreateActionV1, read}, {"read must not consent", completedGoalFollowupReadActionV1, create},
		{"duplicate consent", completedGoalFollowupCreateActionV1, add(create, "--allow-create")},
		{"duplicate scope", completedGoalFollowupCreateActionV1, add(create, "--workspace", "/other")},
		{"duplicate reason", completedGoalFollowupCreateActionV1, add(create, "--reason", "other")},
		{"UTC canonical", completedGoalFollowupCreateActionV1, change(create, "--accepted-at", "2026-12-28T23:00:00+08:00")},
		{"control reason", completedGoalFollowupCreateActionV1, change(create, "--reason", "a\nb")},
		{"invalid utf8", completedGoalFollowupCreateActionV1, change(create, "--reason", "\xff")},
		{"relative config", completedGoalFollowupReadActionV1, change(read, "--config", "relative")},
		{"no JSON", completedGoalFollowupReadActionV1, read[:len(read)-1]},
		{"unknown launch", completedGoalFollowupCreateActionV1, add(create, "--autonomous")},
		{"new budget flag", completedGoalFollowupCreateActionV1, add(create, "--max-model-requests", "4")},
		{"old grant", completedGoalFollowupReadActionV1, add(read, "--expect-grant-digest", sha)},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, ok := parseCompletedGoalFollowupCreationCLIArgsV1(c.action, c.args); ok {
				t.Fatal("unauthorized or ambiguous shape admitted")
			}
		})
	}
}
