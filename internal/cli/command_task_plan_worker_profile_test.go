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

// TestTaskWorkerProfileCLI 通过公开 CLI 验证可选档位的审阅锚点、重复确认及旧入口。
func TestTaskWorkerProfileCLI(t *testing.T) {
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
	run := func(code int, args ...string) []byte {
		t.Helper()
		out.Reset()
		stderr.Reset()
		args = append(args, "--workspace", workspace, "--state-dir", state, "--config", cfg, "--json")
		if got := command.Run(context.Background(), args); got != code {
			t.Fatalf("args=%v exit=%d want=%d stdout=%s stderr=%s", args, got, code, out.String(), stderr.String())
		}
		if code != ExitOK {
			if out.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("failure stdout=%s stderr=%s", out.String(), stderr.String())
			}
			return nil
		}
		if bytes.Count(out.Bytes(), []byte("\n")) != 1 || stderr.Len() != 0 {
			t.Fatalf("success did not return exact single NDJSON line: stdout=%q stderr=%q", out.String(), stderr.String())
		}
		return bytes.Clone(out.Bytes())
	}
	var task app.Task
	if err := json.Unmarshal(run(ExitOK, "task", "create", "edit the fixture", "--accept", "fixed check passes", "--criterion-id", "fixed", "--check", "verification-1"), &task); err != nil {
		t.Fatal(err)
	}
	id := string(task.ID)
	legacy := run(ExitOK, "task", "plan", id, "--max-model-requests", "5")
	if bytes.Contains(legacy, []byte("capability_profile")) || !bytes.Equal(legacy, run(ExitOK, "task", "plan", id, "--max-model-requests", "5")) {
		t.Fatal("legacy plan acquired a new field or its bytes drifted")
	}
	var old app.TaskPlan
	if err := json.Unmarshal(legacy, &old); err != nil {
		t.Fatal(err)
	}
	saveOld := run(ExitOK, "task", "save-plan", id, "--task-revision", "1", "--plan-digest", old.Digest, "--max-model-requests", "5")
	wantOld, err := json.Marshal(old.Definition)
	if err != nil || !bytes.Equal(bytes.TrimSpace(saveOld), wantOld) {
		t.Fatalf("legacy exact reviewed definition mismatch: %v", err)
	}
	run(ExitOK, "task", "plan-ready", id, "--task-revision", "1", "--definition-revision", "1", "--plan-digest", old.Digest)
	base := []string{"task", "plan", id, "--expected-revision", "1", "--max-model-requests", "5"}
	add := func(prefix, suffix []string) []string { return append(append([]string{}, prefix...), suffix...) }
	for _, extra := range [][]string{
		{"--worker-profile", ""},
		{"--worker-profile", "file_edit_only"},
		{"--worker-profile", "File-edit-only"},
		{"--worker-profile", "file-edit-only "},
		{"--worker-profile", "file-edit-only", "--worker-profile", "file-edit-only"},
		{"--worker-profile=file-edit-only", "--worker-profile=file-edit-only"},
		{"--worker-profile", "file-edit-only", "--projected-base", strings.Repeat("a", 40)},
	} {
		run(ExitUsage, add(base, extra)...)
	}
	run(ExitUsage, "task", "plan", id, "--worker-profile", "file-edit-only")
	broad := run(ExitOK, base...)
	profileArgs := []string{"--worker-profile", "file-edit-only"}
	restricted := run(ExitOK, add(base, profileArgs)...)
	var broadPlan app.TaskPlan
	var profilePlan app.TaskPlan
	if err := json.Unmarshal(broad, &broadPlan); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(restricted, &profilePlan); err != nil {
		t.Fatal(err)
	}
	if profilePlan.Digest == broadPlan.Digest || len(profilePlan.Definition.Nodes) != 4 || bytes.Count(restricted, []byte(`"capability_profile":"file_edit_only"`)) != 1 {
		t.Fatalf("profile does not bind exact four-stage plan: %s", restricted)
	}
	if !bytes.Equal(restricted, run(ExitOK, add(base, []string{"--worker-profile=file-edit-only"})...)) {
		t.Fatal("equivalent explicit flag did not produce identical plan bytes")
	}
	save := []string{"task", "save-plan", id, "--task-revision", "1", "--expected-revision", "1", "--plan-digest", profilePlan.Digest, "--max-model-requests", "5"}
	run(ExitFailed, save...)
	for _, extra := range [][]string{
		{"--worker-profile", "file_edit_only"},
		{"--worker-profile", "file-edit-only", "--worker-profile", "file-edit-only"},
		{"--worker-profile", "file-edit-only", "--projected-base", strings.Repeat("a", 40)},
	} {
		run(ExitUsage, add(save, extra)...)
	}
	bad := append([]string{}, save...)
	bad[8] = broadPlan.Digest
	run(ExitFailed, add(bad, profileArgs)...)
	saved := run(ExitOK, add(save, profileArgs)...)
	want, err := json.Marshal(profilePlan.Definition)
	if err != nil || !bytes.Equal(bytes.TrimSpace(saved), want) {
		t.Fatalf("saved restricted definition differs from reviewed plan: %v", err)
	}
	ready := run(ExitOK, "task", "plan-ready", id, "--task-revision", "1", "--definition-revision", "2", "--plan-digest", profilePlan.Digest)
	if !bytes.Contains(ready, []byte(`"worker_capability_profile":"file_edit_only"`)) {
		t.Fatalf("readiness dropped selected profile: %s", ready)
	}
	// 已冻结受限计划后，新一轮计划/保存均必须显式重述档位，不允许隐式扩大能力。
	run(ExitFailed, "task", "plan", id, "--expected-revision", "2", "--max-model-requests", "5")
	var next app.TaskPlan
	if err := json.Unmarshal(run(ExitOK, "task", "plan", id, "--expected-revision", "2", "--max-model-requests", "5", "--worker-profile", "file-edit-only"), &next); err != nil {
		t.Fatal(err)
	}
	run(ExitFailed, "task", "save-plan", id, "--task-revision", "1", "--expected-revision", "2", "--plan-digest", next.Digest, "--max-model-requests", "5")
	if !bytes.Equal(ready, run(ExitOK, "task", "plan-ready", id, "--task-revision", "1", "--definition-revision", "2", "--plan-digest", profilePlan.Digest)) {
		t.Fatal("rejected downgrade violated the original reviewed revision")
	}
	// 最终投影不得附着工作流或产生模型运行；无真实用户文件或模型凭据。
	var after app.TaskView
	if err := json.Unmarshal(run(ExitOK, "task", "get", id), &after); err != nil || after.WorkflowBinding != nil || after.Workflow != nil || after.Completion != nil || len(after.Assignments) != 0 {
		t.Fatalf("plan commands changed task execution state: %v %s", err, out.Bytes())
	}
	if matches, err := filepath.Glob(filepath.Join(state, "workspaces", "*", "runs.db")); err != nil || len(matches) != 0 {
		t.Fatalf("unexpected run journal: %v %v", matches, err)
	}
}

// TestTaskWorkerProfileCLIHelp 锁定唯一公开拼写和两处命令帮助。
func TestTaskWorkerProfileCLIHelp(t *testing.T) {
	var out, stderr bytes.Buffer
	command := Command{Stdout: &out, Stderr: &stderr}
	for _, subcommand := range []string{"plan", "save-plan"} {
		out.Reset()
		stderr.Reset()
		code := command.Run(context.Background(), []string{"task", subcommand, "--help"})
		if code != ExitUsage || out.Len() != 0 || !strings.Contains(stderr.String(), "--worker-profile file-edit-only") {
			t.Fatalf("%s help: code=%d stdout=%q stderr=%q", subcommand, code, out.String(), stderr.String())
		}
	}
	out.Reset()
	stderr.Reset()
	command.Run(context.Background(), []string{"--help"})
	if strings.Count(stderr.String(), "--worker-profile file-edit-only") != 2 {
		t.Fatalf("root usage must list both reviewed-plan routes: %s", stderr.String())
	}
}
