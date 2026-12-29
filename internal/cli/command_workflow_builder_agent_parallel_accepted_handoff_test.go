package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBuilderParallelAcceptedHandoffHumanReviewNoteArgsV1(t *testing.T) {
	dir := t.TempDir()
	base := []string{"original-launch", "--decision-head", strings.Repeat("a", 64), "--workspace", filepath.Join(dir, "workspace"), "--state-dir", filepath.Join(dir, "state"), "--json"}
	switchFlag := "--include-human-review-note"
	for _, tc := range []struct {
		name  string
		extra []string
		want  bool
	}{
		{"legacy", nil, true},
		{"explicit", []string{switchFlag}, true},
		{"duplicate", []string{switchFlag, switchFlag}, false},
		{"equals", []string{switchFlag + "=true"}, false},
		{"false", []string{switchFlag + "=false"}, false},
		{"value", []string{switchFlag, "true"}, false},
		{"short", []string{"-include-human-review-note"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if ok := acceptedHandoffExactArgsV1(append(append([]string(nil), base...), tc.extra...)); ok != tc.want {
				t.Fatalf("parse accepted=%t want=%t", ok, tc.want)
			}
		})
	}
}
