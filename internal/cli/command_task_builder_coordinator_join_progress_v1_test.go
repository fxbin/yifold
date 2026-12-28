package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskBuilderJoinProgressStrictCLIArgsV1(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "synthetic-review.json")
	digest := "sha256:" + strings.Repeat("c", 64)
	scope := []string{"--workspace", filepath.Join(dir, "workspace"), "--state-dir", filepath.Join(dir, "state"), "--save-review", path, "--expect-save-review-digest", digest, "--json"}
	for _, action := range []string{taskBuilderJoinProgressReviewV1, taskBuilderJoinProgressConfirmV1, taskBuilderJoinProgressReadV1} {
		var args []string
		if action == taskBuilderJoinProgressReviewV1 {
			args = []string{"original-launch", "--decision-head", strings.Repeat("a", 64)}
		} else {
			args = []string{path, "--expect-review-digest", digest}
		}
		args = append(args, scope...)
		if action == taskBuilderJoinProgressConfirmV1 {
			if _, ok := parseTaskBuilderJoinProgressV1(action, args); ok {
				t.Fatal("missing explicit allow")
			}
			args = append(args, "--allow-progress-update")
		}
		if _, ok := parseTaskBuilderJoinProgressV1(action, args); !ok {
			t.Fatal("valid", action, args)
		}
		for _, extra := range [][]string{{"--config", path}, {"--json"}, {"--state-dir", filepath.Join(dir, "other")}, {"--allow-progress-update"}, {"--other", "x"}} {
			if _, ok := parseTaskBuilderJoinProgressV1(action, append(append([]string(nil), args...), extra...)); ok {
				t.Fatal(action, extra)
			}
		}
	}
}
