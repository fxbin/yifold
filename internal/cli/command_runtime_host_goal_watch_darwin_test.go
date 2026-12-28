//go:build darwin

package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestGoalWatchExactArgsV1(t *testing.T) {
	p := filepath.Join(t.TempDir(), "review.json")
	a := []string{p, "--expect-review-digest", "sha256:" + strings.Repeat("a", 64), "--confirm-grant-digest", "sha256:" + strings.Repeat("b", 64), "--workspace", filepath.Dir(p), "--state-dir", filepath.Join(filepath.Dir(p), "state"), "--config", filepath.Join(filepath.Dir(p), "config.yaml"), "--json"}
	extend := func(flags ...string) []string { return append(append([]string(nil), a...), flags...) }
	d := "sha256:" + strings.Repeat("c", 64)
	for _, tc := range []struct {
		action string
		args   []string
		ok     bool
	}{
		{"goal-watch-start", extend("--allow-background-goal-watch"), true},
		{"goal-watch-start", a, false},
		{"goal-watch-start", extend("--allow-background-goal-watch", "--allow-background-goal-watch"), false},
		{"goal-watch-start", extend("--allow-background-goal-watch", "--launch-digest", d), false},
		{"goal-watch-status", a, true},
		{"goal-watch-status", extend("--launch-digest", d), true},
		{"goal-watch-status", extend("--launch-digest", "invalid"), false},
		{"goal-watch-status", extend("--allow-background-goal-watch"), false},
		{"goal-watch-stop", extend("--allow-stop-background-goal-watch"), false},
		{"goal-watch-stop", extend("--launch-digest", d), false},
		{"goal-watch-stop", extend("--launch-digest", d, "--allow-stop-background-goal-watch"), true},
		{"goal-watch-stop", extend("--launch-digest", d, "--allow-stop-background-goal-watch", "--unknown"), false},
	} {
		if _, ok := parseGoalWatchArgsV1(tc.action, tc.args); ok != tc.ok {
			t.Fatal(tc.action, ok, tc.ok)
		}
	}
}
