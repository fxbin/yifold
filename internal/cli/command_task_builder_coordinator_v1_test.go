package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskBuilderCoordinatorV1ExactArgs(t *testing.T) {
	root := t.TempDir()
	base := []string{"--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--config", filepath.Join(root, "config.yaml"), "--json"}
	preview := append([]string{"task_123_abcdefghijklmnopqrstuv", "--expected-revision", "1", "--preset", "named"}, base...)
	generate := append([]string{filepath.Join(root, "original-review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--allow-task-goal-criteria-send"}, base...)
	for _, v := range []struct {
		action string
		args   []string
	}{
		{taskCoordinatorPreviewV1, preview}, {taskCoordinatorGenerateV1, generate},
	} {
		if _, ok := parseTaskCoordinatorArgsV1(v.action, v.args); !ok {
			t.Fatal("valid exact flags refused", v.action)
		}
		for _, extra := range [][]string{{"--workspace", root}, {"--config", filepath.Join(root, "other.yaml")}, {"--json"}, {"--intent", "unbound free intent"}, {"--allow-task-goal-criteria-send"}} {
			bad := append(append([]string(nil), v.args...), extra...)
			if _, ok := parseTaskCoordinatorArgsV1(v.action, bad); ok {
				t.Fatal("duplicate/unknown/foreign mode accepted", extra)
			}
		}
	}
	missing := append([]string(nil), generate[:3]...)
	missing = append(missing, generate[4:]...)
	if _, ok := parseTaskCoordinatorArgsV1(taskCoordinatorGenerateV1, missing); ok {
		t.Fatal("missing explicit consent")
	}
	for _, badRev := range []string{"0", "01", "9007199254740992"} {
		bad := append([]string(nil), preview...)
		bad[2] = badRev
		if _, ok := parseTaskCoordinatorArgsV1(taskCoordinatorPreviewV1, bad); ok {
			t.Fatal("inexact revision accepted", badRev)
		}
	}
}
