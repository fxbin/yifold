package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

// TestTaskApprovalWaitCLI 通过公开入口核对显式审批等待预算和全部审阅锚点。
func TestTaskApprovalWaitCLI(t *testing.T) {
	workspace, state, _ := workflowCommandFixture(t)
	cfg := config.DefaultPath(workspace)
	body, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	body = bytes.ReplaceAll(body, []byte("write: allow"), []byte("write: ask"))
	body = bytes.ReplaceAll(body, []byte("exec: allow"), []byte("exec: ask"))
	if err := os.WriteFile(cfg, body, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	command := Command{Stdout: &out, Stderr: &stderr, Service: app.Service{
		NewProvider: func(config.Config) (ports.Provider, error) {
			t.Fatal("仅审阅计划不得启动模型")
			return nil, nil
		},
	}}
	run := func(code int, jsonOutput bool, args ...string) []byte {
		t.Helper()
		out.Reset()
		stderr.Reset()
		args = append(args, "--workspace", workspace, "--state-dir", state, "--config", cfg)
		if jsonOutput {
			args = append(args, "--json")
		}
		if got := command.Run(context.Background(), args); got != code {
			t.Fatalf("args=%v exit=%d want=%d stdout=%s stderr=%s", args, got, code, out.String(), stderr.String())
		}
		if code != ExitOK {
			if out.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("failed command: stdout=%q stderr=%q", out.String(), stderr.String())
			}
			return nil
		}
		if stderr.Len() != 0 || jsonOutput && bytes.Count(out.Bytes(), []byte("\n")) != 1 {
			t.Fatalf("success output: stdout=%q stderr=%q", out.String(), stderr.String())
		}
		return bytes.Clone(out.Bytes())
	}
	add := func(prefix []string, suffix ...string) []string {
		return append(append([]string{}, prefix...), suffix...)
	}
	decode := func(raw []byte) app.TaskPlan {
		t.Helper()
		var v app.TaskPlan
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	var task app.Task
	if err := json.Unmarshal(run(ExitOK, true, "task", "create", "edit the fixture", "--accept", "fixed check passes", "--criterion-id", "fixed", "--check", "verification-1"), &task); err != nil {
		t.Fatal(err)
	}
	id := string(task.ID)
	base := []string{"task", "plan", id, "--max-model-requests", "5", "--worker-profile", "file-edit-only"}
	legacy := run(ExitOK, true, base...)
	if bytes.Contains(legacy, []byte("approval_wait_seconds")) || !bytes.Equal(legacy, run(ExitOK, true, base...)) {
		t.Fatal("omitted approval wait changed historical bytes")
	}
	// 正式计划仍可保存历史 Worker 档位；没有扩大旧审批等待权限。
	old := decode(legacy)
	oldSaved := run(ExitOK, true, "task", "save-plan", id, "--task-revision", "1", "--plan-digest", old.Digest, "--max-model-requests", "5", "--worker-profile", "file-edit-only")
	oldWant, err := json.Marshal(old.Definition)
	if err != nil || !bytes.Equal(bytes.TrimSpace(oldSaved), oldWant) {
		t.Fatalf("historical save differs from reviewed definition: %v", err)
	}
	base = add(base, "--expected-revision", "1")
	for _, value := range []string{"", "0", "86401", "-1", "+1", "1.0", "1e3", " 1", "1 ", "01", "18446744073709551616"} {
		run(ExitUsage, true, add(base, "--approval-wait-seconds="+value)...)
	}
	run(ExitUsage, true, add(base, "--approval-wait-seconds", "1", "--approval-wait-seconds=1")...)
	run(ExitUsage, true, "task", "plan", id, "--max-model-requests", "5", "--approval-wait-seconds", "1")
	run(ExitUsage, true, "task", "plan", id, "--worker-profile", "file-edit-only", "--approval-wait-seconds", "1")
	run(ExitUsage, true, "task", "plan", id, "--max-model-requests", "5", "--projected-base", strings.Repeat("a", 40), "--approval-wait-seconds", "1")
	run(ExitUsage, true, add(base, "--projected-base", strings.Repeat("a", 40), "--approval-wait-seconds", "1")...)
	broad := decode(run(ExitOK, true, base...))
	minimumRaw := run(ExitOK, true, add(base, "--approval-wait-seconds", "1")...)
	minimum := decode(minimumRaw)
	maximumRaw := run(ExitOK, true, add(base, "--approval-wait-seconds=86400")...)
	maximum := decode(maximumRaw)
	if !bytes.Contains(minimumRaw, []byte(`"approval_wait_seconds":1,`)) ||
		!bytes.Contains(maximumRaw, []byte(`"approval_wait_seconds":86400,`)) ||
		maximum.Digest == broad.Digest || maximum.Digest == minimum.Digest ||
		!bytes.Equal(maximumRaw, run(ExitOK, true, add(base, "--approval-wait-seconds", "86400")...)) {
		t.Fatal("exact approval waiting bounds were not frozen into the reviewed plan")
	}
	save := []string{"task", "save-plan", id, "--task-revision", "1", "--expected-revision", "1", "--plan-digest", maximum.Digest, "--max-model-requests", "5", "--worker-profile", "file-edit-only"}
	run(ExitFailed, true, save...)
	run(ExitFailed, true, add(save, "--approval-wait-seconds", "1")...)
	for _, value := range []string{"", "0", "86401", "-1", "+86400", "086400", "1e4"} {
		run(ExitUsage, true, add(save, "--approval-wait-seconds="+value)...)
	}
	run(ExitUsage, true, add(save, "--approval-wait-seconds=86400", "--approval-wait-seconds", "86400")...)
	run(ExitUsage, true, add(save, "--approval-wait-seconds", "86400", "--projected-base", strings.Repeat("a", 40))...)
	run(ExitUsage, true, "task", "save-plan", id, "--task-revision", "1", "--plan-digest", maximum.Digest, "--max-model-requests", "5", "--approval-wait-seconds", "86400")
	run(ExitUsage, true, "task", "save-plan", id, "--task-revision", "1", "--plan-digest", maximum.Digest, "--worker-profile", "file-edit-only", "--approval-wait-seconds", "86400")
	saved := run(ExitOK, true, add(save, "--approval-wait-seconds", "86400")...)
	want, err := json.Marshal(maximum.Definition)
	if err != nil || !bytes.Equal(bytes.TrimSpace(saved), want) {
		t.Fatalf("explicit saved budget differs from reviewed definition: %v", err)
	}
	readyArgs := []string{"task", "plan-ready", id, "--task-revision", "1", "--definition-revision", "2", "--plan-digest", maximum.Digest}
	run(ExitUsage, true, add(readyArgs, "--approval-wait-seconds", "1")...)
	ready := run(ExitOK, true, readyArgs...)
	if !bytes.Contains(ready, []byte(`"approval_wait_seconds":86400`)) {
		t.Fatalf("readiness dropped frozen budget: %s", ready)
	}
	text := run(ExitOK, false, readyArgs...)
	if !bytes.Contains(text, []byte("86400 秒")) || !bytes.Contains(text, []byte("Worker")) || !bytes.Contains(text, []byte("Program")) {
		t.Fatalf("text readiness dropped explicit waiting scope: %s", text)
	}
	// 不能隐式退回历史等待行为；新的正值必须另行预览并重复确认。
	next := []string{"task", "plan", id, "--expected-revision", "2", "--max-model-requests", "5", "--worker-profile", "file-edit-only"}
	run(ExitFailed, true, next...)
	changed := decode(run(ExitOK, true, add(next, "--approval-wait-seconds", "1")...))
	nextSave := []string{"task", "save-plan", id, "--task-revision", "1", "--expected-revision", "2", "--plan-digest", changed.Digest, "--max-model-requests", "5", "--worker-profile", "file-edit-only"}
	run(ExitFailed, true, nextSave...)
	run(ExitFailed, true, add(nextSave, "--approval-wait-seconds", "86400")...)
	if !bytes.Equal(ready, run(ExitOK, true, readyArgs...)) {
		t.Fatal("rejected budget mutation changed original reviewed revision")
	}
	if got := run(ExitOK, false, add(nextSave, "--approval-wait-seconds", "1")...); !bytes.Contains(got, []byte("1 秒")) {
		t.Fatalf("text save dropped explicit wait budget: %s", got)
	}
	var after app.TaskView
	if err := json.Unmarshal(run(ExitOK, true, "task", "get", id), &after); err != nil || after.WorkflowBinding != nil || after.Workflow != nil || after.Completion != nil || len(after.Assignments) != 0 {
		t.Fatalf("plan commands dispatched or changed task execution state: %v %s", err, out.Bytes())
	}
	if matches, err := filepath.Glob(filepath.Join(state, "workspaces", "*", "runs.db")); err != nil || len(matches) != 0 {
		t.Fatalf("unexpected run journal: %v %v", matches, err)
	}
}

func TestTaskApprovalWaitCLIHelp(t *testing.T) {
	var out, stderr bytes.Buffer
	command := Command{Stdout: &out, Stderr: &stderr}
	for _, subcommand := range []string{"plan", "save-plan"} {
		out.Reset()
		stderr.Reset()
		if code := command.Run(context.Background(), []string{"task", subcommand, "--help"}); code != ExitUsage || out.Len() != 0 ||
			!strings.Contains(stderr.String(), "--approval-wait-seconds") || !strings.Contains(stderr.String(), "86400") {
			t.Fatalf("%s help: code=%d stdout=%q stderr=%q", subcommand, code, out.String(), stderr.String())
		}
	}
	stderr.Reset()
	command.Run(context.Background(), []string{"--help"})
	if strings.Count(stderr.String(), "--approval-wait-seconds") != 2 {
		t.Fatal("root usage must show the option on both task plan and save-plan only")
	}
}
