package cli

import (
	"bytes"
	"context"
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

func TestTaskBuilderJoinProgressHumanReviewNotePreviewOnlyV1(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "synthetic-review.json")
	digest := "sha256:" + strings.Repeat("c", 64)
	scope := []string{"--workspace", filepath.Join(dir, "workspace"), "--state-dir", filepath.Join(dir, "state"), "--save-review", path, "--expect-save-review-digest", digest, "--json"}
	preview := append([]string{"original-launch", "--decision-head", strings.Repeat("a", 64)}, scope...)
	switchFlag := "--include-human-review-note"
	for _, tc := range []struct {
		name   string
		action string
		args   []string
		want   bool
	}{
		{"legacy", taskBuilderJoinProgressReviewV1, preview, true},
		{"explicit", taskBuilderJoinProgressReviewV1, append(append([]string(nil), preview...), switchFlag), true},
		{"duplicate", taskBuilderJoinProgressReviewV1, append(append([]string(nil), preview...), switchFlag, switchFlag), false},
		{"equals", taskBuilderJoinProgressReviewV1, append(append([]string(nil), preview...), switchFlag+"=true"), false},
		{"value", taskBuilderJoinProgressReviewV1, append(append([]string(nil), preview...), switchFlag, "true"), false},
		{"confirm", taskBuilderJoinProgressConfirmV1, append(append([]string{path, "--expect-review-digest", digest, "--allow-progress-update"}, scope...), switchFlag), false},
		{"read", taskBuilderJoinProgressReadV1, append(append([]string{path, "--expect-review-digest", digest}, scope...), switchFlag), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, ok := parseTaskBuilderJoinProgressV1(tc.action, tc.args)
			if ok != tc.want {
				t.Fatalf("parse accepted=%t want=%t", ok, tc.want)
			}
			if ok && parsed.includeHumanReviewNote != (tc.name == "explicit") {
				t.Fatal("wrong review-note mode")
			}
		})
	}
}

func TestBuilderAcceptedJoinHumanReviewNotePublicHelpV1(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), []string{"help"}, &out, &errOut); code != ExitOK || out.Len() != 0 {
		t.Fatal("global help unavailable")
	}
	flag := "[--include-human-review-note]"
	lines := strings.Split(errOut.String(), "\n")
	count := 0
	for _, line := range lines {
		if !strings.Contains(line, flag) {
			continue
		}
		count++
		if !strings.HasPrefix(line, "  yifold task review-builder-join-progress ") && !strings.HasPrefix(line, "  yifold workflow builder-agent-parallel-accepted-handoff ") {
			t.Fatal("review-note flag advertised outside allowed commands")
		}
	}
	if count != 2 {
		t.Fatalf("wanted two explicit review-note help entries, got %d", count)
	}
	for _, action := range []string{taskBuilderJoinProgressReviewV1, taskBuilderJoinProgressConfirmV1, taskBuilderJoinProgressReadV1} {
		out.Reset()
		errOut.Reset()
		if code := Run(context.Background(), []string{"task", action, "--help"}, &out, &errOut); code != ExitOK || errOut.Len() != 0 || strings.Contains(out.String(), flag) != (action == taskBuilderJoinProgressReviewV1) {
			t.Fatalf("incorrect review-note help scope for %s", action)
		}
	}
}
