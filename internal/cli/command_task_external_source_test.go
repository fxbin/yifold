// [INPUT]: 公开命令、隔离的任务库与操作者给定的来源。
// [OUTPUT]: 验证来源持久化、旧观察命令退出和离线锚点。
// [POS]: 不启动模型或外部工具。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestTaskExternalSourceRoundTrip(t *testing.T) {
	workspace, state, _ := workflowCommandFixture(t)
	var out, stderr bytes.Buffer
	command := Command{Stdout: &out, Stderr: &stderr}
	run := func(code int, args ...string) {
		t.Helper()
		out.Reset()
		stderr.Reset()
		args = append(args, "--workspace", workspace, "--state-dir", state, "--json")
		if got := command.Run(context.Background(), args); got != code || code == ExitUsage && out.Len() != 0 {
			t.Fatalf("exit=%d want=%d stdout=%q stderr=%q", got, code, out.String(), stderr.String())
		}
	}
	rev := "sha256:" + strings.Repeat("a", 64)
	args := []string{"task", "create", "fix", "--accept", "tests pass", "--issue-repository", "acme/My_repo.v2", "--issue-repository-id", "123", "--issue", "15", "--issue-id", "321", "--issue-revision", rev}
	run(ExitUsage, append(args, "--autonomous")...)
	run(ExitUsage, append(args, "--issue", "15")...)
	run(ExitUsage, args[:len(args)-2]...)
	run(ExitOK, args...)
	var created app.Task
	if err := json.Unmarshal(out.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	run(ExitOK, "task", "get", string(created.ID))
	var view app.TaskView
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	want := app.TaskIssueSource{Repository: "acme/My_repo.v2", RepositoryID: 123, Issue: 15, IssueID: 321, IssueRevision: rev}
	if view.SchemaVersion != 2 || !view.Definition.IssueSource.Equal(&want) || view.WorkflowBinding != nil || view.Completion != nil || len(view.Assignments) != 0 {
		t.Fatalf("unexpected task: %s", out.String())
	}
	id := string(created.ID)
	run(ExitOK, "task", "plan", id)
	var plan app.TaskPlan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil || !plan.IssueSource.Equal(&want) || plan.Definition.IssueSourceDigest == "" {
		t.Fatalf("plan: %v %s", err, out.String())
	}
	run(ExitOK, "task", "save-plan", id, "--task-revision", "1", "--plan-digest", plan.Digest)
	check := append([]string{"task", "issue-plan-check", id, "--task-revision", "1", "--definition-revision", "1", "--plan-digest", plan.Digest}, args[5:]...)
	run(ExitUsage, check...)
	check = append(check, "--offline")
	run(ExitOK, check...)
	if out.String() != "{\"status\":\"offline_source_matches_plan\"}\n" {
		t.Fatal(out.String())
	}
	for i, v := range check {
		if v == "--issue-repository-id" || v == "--issue-id" {
			bad := append([]string(nil), check...)
			bad[i+1] = "111"
			run(ExitFailed, bad...)
			if out.String() != "{\"status\":\"stale\"}\n" {
				t.Fatal(out.String())
			}
		}
	}
}

func TestRetiredObserversFailClosed(t *testing.T) {
	for _, args := range [][]string{{"task", "issue-observe", "--issue", "1", "--json"}, {"task", "pr-ci-observe", "--pr", "1", "--run", "2", "--expect-head", strings.Repeat("b", 40), "--json"}} {
		var out, stderr bytes.Buffer
		cmd := Command{Stdout: &out, Stderr: &stderr}
		if code := cmd.Run(context.Background(), args); code != ExitUsage || out.Len() != 0 || !strings.Contains(stderr.String(), "gh ") {
			t.Errorf("exit=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
		}
	}
}

func TestCheckoutRequiresIndependentRepository(t *testing.T) {
	base := []string{"--pr", "5", "--run", "9", "--attempt", "1", "--expect-base", strings.Repeat("a", 40), "--expect-head", strings.Repeat("b", 40), "--expect-integration", strings.Repeat("c", 40)}
	repo := []string{"--expect-repository", "team/example"}
	combined := append(append([]string{}, repo...), "--expect-workflow", "321", "--reviewed-workflow-sha256", "sha256:"+strings.Repeat("e", 64), "--require-catalog")
	for _, extra := range [][]string{nil, {"--expect-repository", "../repo"}, append(repo, repo...), combined, append(repo, "--expect-repository-id", "123")} {
		if _, _, _, _, ok := checkoutFlags(append(base, extra...)); ok {
			t.Errorf("accepted %v", extra)
		}
	}
	a, _, _, catalog, ok := checkoutFlags(append(base, append(combined, "--expect-repository-id", "123")...))
	if !ok || !catalog || a.Repository != "team/example" || a.RepositoryID != 123 || a.WorkflowID != 321 {
		t.Fatalf("invalid anchors %#v", a)
	}
}

func TestSnapshotCannotChooseRepositoryOrDropFrozenSource(t *testing.T) {
	workspace, state, _ := workflowCommandFixture(t)
	head := strings.Repeat("a", 40)
	snapshot := pullSnapshotInput{}
	snapshot.Anchor.Repository = "acme/one"
	snapshot.Anchor.Head = head
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"task-1", "--workspace", workspace, "--state-dir", state, "--head", head, "--expect-seq", "1", "--json"}
	for _, tc := range []struct {
		repo     string
		wantRead bool
	}{
		{"", false}, {"acme/two", false}, {"acme/one", true},
	} {
		t.Run(tc.repo, func(t *testing.T) {
			var out, stderr bytes.Buffer
			cmd := Command{Stdout: &out, Stderr: &stderr}
			flags := args
			if tc.repo != "" {
				flags = append(flags, "--expect-repository", tc.repo)
			}
			read := false
			delivery := func(context.Context, app.TaskScope, app.TaskID, string, uint64) (app.TaskDeliveryCheck, error) {
				read = true
				return app.TaskDeliveryCheck{IssueSourceDigest: "sha256:" + strings.Repeat("e", 64)}, nil
			}
			code := cmd.taskPRSnapshotCheckWithEvidence(context.Background(), flags, bytes.NewReader(data), nil, delivery)
			if code != ExitUsage || out.Len() != 0 || tc.wantRead != read || read && !strings.Contains(stderr.String(), "strict mode") {
				t.Fatalf("exit=%d read=%t stderr=%s", code, read, stderr.String())
			}
		})
	}
}

func TestIssueDeliveryRejectsLegacyRemoteCheck(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	args := []string{"task", "delivery-check", "id", "--json", "--head", strings.Repeat("b", 40), "--expect-seq", "1",
		"--issue-repository", "acme/repo", "--issue", "4", "--issue-revision", digest, "--task-revision", "1", "--plan-digest", digest, "--expect-binding", digest,
		"--issue-repository-id", "42", "--issue-id", "57"}
	for _, extra := range [][]string{nil, {"--offline=false"}, {"--offline", "--offline"}, {"--offline", "--projected-base", strings.Repeat("c", 40)}} {
		var out, stderr bytes.Buffer
		cmd := Command{Stdout: &out, Stderr: &stderr}
		if code := cmd.Run(context.Background(), append(args, extra...)); code != ExitUsage || out.Len() != 0 {
			t.Errorf("extra=%v exit=%d stdout=%s stderr=%s", extra, code, out.String(), stderr.String())
		}
	}
}
