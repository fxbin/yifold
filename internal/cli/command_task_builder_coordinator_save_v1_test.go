package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskBuilderCoordinatorSaveV1ExactArgs(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "review.json")
	digest := "sha256:" + strings.Repeat("a", 64)
	base := []string{"--workspace", filepath.Join(root, "w"), "--state-dir", filepath.Join(root, "s"), "--json"}
	for _, action := range []string{taskCoordinatorSavePreviewV1, taskCoordinatorSaveV1, taskCoordinatorSaveStatusV1} {
		args := []string{path, "--confirm-digest", digest}
		if action == taskCoordinatorSavePreviewV1 {
			args = []string{path, "--candidate-digest", digest, "--draft-id", "new"}
		}
		args = append(args, base...)
		if _, ok := parseTaskCoordinatorSaveArgsV1(action, args); !ok {
			t.Fatal("valid exact flags refused", action)
		}
		for _, extra := range [][]string{{"--workspace", root}, {"--state-dir", root}, {"--json"}, {"--config", filepath.Join(root, "config.yaml")}, {"--intent", "free"}, {"--allow-task-goal-criteria-send"}, {"--start"}, {"--draft-id", "other"}, {"--confirm-digest", digest}, {"--candidate-digest", digest}} {
			bad := append(append([]string(nil), args...), extra...)
			if _, ok := parseTaskCoordinatorSaveArgsV1(action, bad); ok {
				t.Fatal("duplicate, unknown or authority accepted", action, extra)
			}
		}
		bad := append([]string(nil), args...)
		bad[2] = "sha256:" + strings.Repeat("0", 64)
		if _, ok := parseTaskCoordinatorSaveArgsV1(action, bad); ok {
			t.Fatal("zero digest accepted")
		}
		bad = append([]string(nil), args...)
		bad[0] = "relative.json"
		if _, ok := parseTaskCoordinatorSaveArgsV1(action, bad); ok {
			t.Fatal("relative source accepted")
		}
		if _, ok := parseTaskCoordinatorSaveArgsV1(action, args[:len(args)-1]); ok {
			t.Fatal("missing JSON flag accepted")
		}
	}
}
