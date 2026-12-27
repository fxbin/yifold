//go:build !server && (darwin || linux)

package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const nativeDeliveryMarker = "fixture-result\n"

type nativeTaskDeliveryIntegrationFixture struct {
	home, workspace, state, configPath string
	scope                              app.TaskScope
	view                               app.TaskView
	request                            NativeTaskDeliveryCheckRequest
	native                             *Service
	head, parent, tree                 string
	constructs                         *atomic.Int32
	providerCalls                      [2]*atomic.Int32
}

type nativeDeliveryFileObservation struct {
	Mode fs.FileMode
	Hash [sha256.Size]byte
}

// 仅在本测试独占的合成根内取普通文件的真实字节摘要；包括Git对象、index、
// SQLite、WAL、配置等全部存在条目。读取不依赖 Git status 的缓存。
func nativeDeliveryTree(t *testing.T, root string) map[string]nativeDeliveryFileObservation {
	t.Helper()
	out := map[string]nativeDeliveryFileObservation{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		row := nativeDeliveryFileObservation{Mode: info.Mode()}
		if !info.IsDir() {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("unexpected synthetic object %s", rel)
			}
			raw, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			row.Hash = sha256.Sum256(raw)
		}
		out[rel] = row
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func (f *nativeTaskDeliveryIntegrationFixture) sourceSnapshot(t *testing.T) map[string]nativeDeliveryFileObservation {
	t.Helper()
	return nativeDeliveryTree(t, f.workspace)
}
func (f *nativeTaskDeliveryIntegrationFixture) stateSnapshot(t *testing.T) map[string]nativeDeliveryFileObservation {
	t.Helper()
	return nativeDeliveryTree(t, f.home)
}

func nativeDeliveryGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false", "-c", "index.version=2", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=0", "GIT_ALLOW_PROTOCOL=", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_AUTHOR_DATE=2026-12-25T00:00:00Z", "GIT_COMMITTER_DATE=2026-12-25T00:00:00Z"}
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated local Git %s failed: %v: %s", args[0], err, raw)
	}
	return strings.TrimSpace(string(raw))
}

func nativeDeliveryHash(raw []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

func nativeDeliveryReadMatches(raw string) bool {
	var result contract.ToolResult
	var data struct {
		Path, Content string
		Offset, Limit int64
		TotalBytes    int64 `json:"total_bytes"`
		Truncated     bool
	}
	return json.Unmarshal([]byte(raw), &result) == nil && json.Unmarshal(result.Data, &data) == nil && result.OK && result.Code == "ok" &&
		!result.Truncated && result.Bytes == int64(len(nativeDeliveryMarker)) && result.SHA256 == nativeDeliveryHash([]byte(nativeDeliveryMarker)) &&
		data.Path == "answer.txt" && data.Content == nativeDeliveryMarker && data.Offset == 0 && data.Limit >= data.TotalBytes && data.TotalBytes == int64(len(nativeDeliveryMarker)) && !data.Truncated
}

func nativeDeliveryPatchMatches(raw string) bool {
	var result contract.ToolResult
	var data struct {
		Path   string `json:"path"`
		Before string `json:"before_hash"`
		After  string `json:"after_hash"`
	}
	sha := nativeDeliveryHash([]byte(nativeDeliveryMarker))
	return json.Unmarshal([]byte(raw), &result) == nil && json.Unmarshal(result.Data, &data) == nil && result.OK && result.Code == "ok" && !result.Truncated &&
		result.Bytes == int64(len(nativeDeliveryMarker)) && result.SHA256 == sha && data.Path == "answer.txt" && data.Before == "absent" && data.After == sha
}

// 合成端口只提供确定性的原始工具提议；实际 App 运行负责写入/审批/固定程序/独审。
// 冷查使用另一个 Service，若试图构造端口，立即失败。
func newNativeTaskDeliveryIntegrationFixture(t *testing.T) *nativeTaskDeliveryIntegrationFixture {
	t.Helper()
	if !nativeAttentionEnabled {
		t.Skip("仅本机原生模式")
	}
	if err := exec.Command("/usr/bin/git", "--no-lazy-fetch", "--version").Run(); err != nil {
		t.Skip("需支持禁止延迟抓取的系统Git")
	}
	reviewHome(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	t.Setenv("YIFOLD_NATIVE_TASK_DELIVERY_FIXTURE_KEY", "")
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := app.DefaultStateDir()
	if !filepath.IsAbs(state) || !strings.HasPrefix(state, home+string(filepath.Separator)) {
		t.Fatal("fixture must not use real state")
	}
	configPath, err := config.UserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		t.Fatal(err)
	}
	const cfgText = `version: 2
provider:
  id: custom
  admission: optional
  base_url: https://synthetic-delivery.invalid/v1
  model: synthetic-delivery
  api_key_env: YIFOLD_NATIVE_TASK_DELIVERY_FIXTURE_KEY
  capability:
    tool_calls: true
    streaming_usage: true
policy:
  write: ask
  exec: allow
verification:
  commands:
    - id: check
      argv: ["/usr/bin/grep", "-x", "fixture-result", "answer.txt"]
      cwd: "."
      timeout: "10s"
      max_output_bytes: 1024
`
	if err := os.WriteFile(configPath, []byte(cfgText), 0600); err != nil {
		t.Fatal(err)
	}
	if config.ResolveDefaultPath(workspace) != configPath {
		t.Fatal("native fixture must consume isolated user configuration")
	}
	cfg, err := loadConfiguration(workspace, state)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider.BaseURL != "https://synthetic-delivery.invalid/v1" || cfg.Policy.Write != "ask" || cfg.Policy.Exec != "allow" {
		t.Fatal("fixture configuration drift")
	}
	if _, err := os.Lstat(config.DefaultPath(workspace)); !os.IsNotExist(err) {
		t.Fatal("configuration must not be inside Git candidate")
	}
	if err := os.WriteFile(filepath.Join(workspace, "source.txt"), []byte("synthetic immutable source\n"), 0644); err != nil {
		t.Fatal(err)
	}
	nativeDeliveryGit(t, workspace, "init", "-q", "-b", "main", "--object-format=sha1")
	nativeDeliveryGit(t, workspace, "add", "--", "source.txt")
	nativeDeliveryGit(t, workspace, "commit", "-qm", "synthetic local baseline")
	parent := nativeDeliveryGit(t, workspace, "rev-parse", "HEAD")
	if nativeDeliveryGit(t, workspace, "status", "--porcelain=v1", "--untracked-files=all") != "" || nativeDeliveryGit(t, workspace, "remote") != "" {
		t.Fatal("unexpected synthetic source state")
	}
	f := &nativeTaskDeliveryIntegrationFixture{home: home, workspace: workspace, state: state, configPath: configPath, scope: app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, parent: parent,
		constructs: &atomic.Int32{}, providerCalls: [2]*atomic.Int32{&atomic.Int32{}, &atomic.Int32{}}}
	warm := app.Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		review := c.Tools.VerificationFilesOnly
		if c.Provider.BaseURL != cfg.Provider.BaseURL || c.Provider.Model != cfg.Provider.Model {
			return nil, errors.New("unexpected provider configuration")
		}
		return reviewProvider(func(_ context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			role := 0
			if review {
				role = 1
			}
			ordinal := f.providerCalls[role].Add(1)
			if ordinal < 1 || ordinal > 2 || r.Model != cfg.Provider.Model || len(r.Messages) == 0 {
				return errors.New("synthetic stream count/model mismatch")
			}
			if review {
				allowed := map[string]bool{}
				for _, tool := range r.Tools {
					if tool.Name != "read_file" && tool.Name != "list_files" && tool.Name != "search_text" {
						return errors.New("non-read-only review tool")
					}
					allowed[tool.Name] = true
				}
				if len(allowed) != 3 {
					return errors.New("incomplete read-only review contract")
				}
				var matched bool
				for _, m := range r.Messages {
					if m.Role != "user" {
						continue
					}
					_, fragment, ok := strings.Cut(m.Content, "冻结验证上下文：\n")
					if !ok {
						continue
					}
					raw, _, ok := strings.Cut(fragment, "\n仅输出")
					var frozen struct {
						TargetRunID      string                         `json:"target_run_id"`
						TerminalSequence uint64                         `json:"terminal_sequence"`
						AcceptanceDigest string                         `json:"acceptance_digest"`
						Criteria         []contract.AcceptanceCriterion `json:"criteria"`
						ProgramCriteria  []contract.CriterionEvidence   `json:"program_criteria"`
						Artifacts        []struct {
							Path string `json:"path"`
						} `json:"artifacts"`
					}
					if !ok || json.Unmarshal([]byte(raw), &frozen) != nil || frozen.TargetRunID == "" || frozen.TerminalSequence == 0 || frozen.AcceptanceDigest == "" ||
						len(frozen.Criteria) != 1 || frozen.Criteria[0].ID != "criterion" || len(frozen.Criteria[0].Checks) != 1 || frozen.Criteria[0].Checks[0] != "check" ||
						len(frozen.ProgramCriteria) != 1 || frozen.ProgramCriteria[0].Status != "passed" {
						return errors.New("missing exact real program/review input")
					}
					for _, artifact := range frozen.Artifacts {
						if artifact.Path == "answer.txt" {
							matched = true
						}
					}
				}
				if !matched {
					return errors.New("review target artifact absent")
				}
			}
			last := r.Messages[len(r.Messages)-1]
			callID := fmt.Sprintf("native-delivery-fixture-%d", role)
			if ordinal == 1 {
				if last.Role == "tool" {
					return errors.New("unexpected first tool result")
				}
				if !review {
					if _, err := os.Lstat(filepath.Join(workspace, "answer.txt")); !os.IsNotExist(err) {
						return errors.New("writer create target already exists")
					}
				}
				name, args := "apply_patch", fmt.Sprintf(`{"path":"answer.txt","mode":"create","expected_sha256":"absent","content":%q}`, nativeDeliveryMarker)
				if review {
					name, args = "read_file", `{"path":"answer.txt"}`
				}
				if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: callID, Name: name, Arguments: json.RawMessage(args)}}); err != nil {
					return err
				}
			} else {
				if last.Role != "tool" || last.ToolCallID != callID {
					return errors.New("wrong original tool receipt")
				}
				actual, err := os.ReadFile(filepath.Join(workspace, "answer.txt"))
				if err != nil || string(actual) != nativeDeliveryMarker {
					return errors.New("actual marker byte mismatch")
				}
				answer := "已创建合成标记。"
				if review {
					if !nativeDeliveryReadMatches(last.Content) {
						return errors.New("review read not exact")
					}
					answer = `{"findings":[]}`
				} else if !nativeDeliveryPatchMatches(last.Content) {
					return errors.New("writer patch not exact")
				}
				if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer}); err != nil {
					return err
				}
			}
			if err := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); err != nil {
				return err
			}
			return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
		}), nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	created, err := warm.CreateTask(ctx, f.scope, app.TaskDefinition{Goal: "创建一个独立合成本地标记供固定程序验证", Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Statement: "固定标记通过检查", Required: true, Checks: []string{"check"}}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = warm.StartTaskWorkflow(ctx, f.scope, created.ID, app.TaskWorkflowOptions{Revision: created.Revision, ReworkAttempts: 0})
	var waiting *ports.WaitingApprovalError
	if !errors.As(err, &waiting) {
		t.Fatalf("原Worker须等待明确审批: %v", err)
	}
	pending, err := warm.GetTask(ctx, f.scope, created.ID)
	if err != nil || pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.Workflow.PendingApproval.RunID != waiting.RunID ||
		pending.Workflow.PendingApproval.OperationID != waiting.OperationID || pending.Workflow.PendingApproval.Fingerprint != waiting.Fingerprint ||
		f.providerCalls[0].Load() != 1 || f.providerCalls[1].Load() != 0 {
		t.Fatalf("真实待批坐标不匹配: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(workspace, "answer.txt")); !os.IsNotExist(err) {
		t.Fatal("原文件在审批前发生变化")
	}
	w := pending.Workflow
	_, err = warm.ApproveStep(ctx, app.WorkflowDecisionOptions{Scope: app.WorkflowScope(f.scope), WorkflowID: workflow.ID(w.WorkflowID), Sequence: w.Sequence, StepID: w.Steps[w.ResumeIndex].ID,
		RunID: waiting.RunID, OperationID: waiting.OperationID, Fingerprint: waiting.Fingerprint, Reason: "仅批准此隔离合成原标记创建"})
	if err != nil {
		t.Fatalf("明确原写入/实际程序/独立审查: %v", err)
	}
	f.view, err = warm.GetTask(ctx, f.scope, created.ID)
	if err != nil || f.view.State != "active" || f.view.Completion != nil || f.view.Workflow == nil || !f.view.Workflow.Finished || f.view.Workflow.Verification == nil || f.view.Workflow.Verification.Evaluation.Verdict != contract.VerdictPassed ||
		len(f.view.Workflow.Steps) != 3 || f.providerCalls[0].Load() != 2 || f.providerCalls[1].Load() != 2 {
		t.Fatalf("实际独审后应待原Task人工验收: %v", err)
	}
	report := f.view.Workflow.Verification
	if report.WorkerRunID != waiting.RunID || report.ProgramRunID == "" || report.ReviewRunID == "" || report.WorkerRunID == report.ProgramRunID || report.WorkerRunID == report.ReviewRunID || report.ProgramRunID == report.ReviewRunID {
		t.Fatal("原Worker/Program/Review身份不独立")
	}
	actual, err := os.ReadFile(filepath.Join(workspace, "answer.txt"))
	if err != nil || string(actual) != nativeDeliveryMarker {
		t.Fatal("真实原标记不匹配")
	}
	if nativeDeliveryGit(t, workspace, "status", "--porcelain=v1", "--untracked-files=all") != "?? answer.txt" {
		t.Fatal("unexpected fixture changes before candidate commit")
	}
	nativeDeliveryGit(t, workspace, "add", "--", "answer.txt")
	nativeDeliveryGit(t, workspace, "commit", "-qm", "synthetic reviewed candidate")
	f.head = nativeDeliveryGit(t, workspace, "rev-parse", "HEAD")
	f.tree = nativeDeliveryGit(t, workspace, "rev-parse", "HEAD^{tree}")
	if len(f.head) != 40 || f.head == f.parent || nativeDeliveryGit(t, workspace, "rev-parse", "HEAD^") != f.parent || nativeDeliveryGit(t, workspace, "status", "--porcelain=v1", "--untracked-files=all") != "" {
		t.Fatal("actual candidate/parent mismatch")
	}
	api := NewAPI(app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		f.constructs.Add(1)
		return nil, errors.New("cold delivery must not construct a model")
	}}, nil, nil)
	t.Cleanup(func() { api.controller.Shutdown(time.Second) })
	f.native = NewService(api)
	f.request = NativeTaskDeliveryCheckRequest{Workspace: workspace, WorkspaceHash: f.view.WorkspaceHash, TaskID: string(created.ID), TaskRevision: f.view.Revision, WorkflowID: f.view.Workflow.WorkflowID, Sequence: f.view.Workflow.Sequence, Head: f.head}
	return f
}

func TestNativeTaskDeliveryActualGitIntegration(t *testing.T) {
	f := newNativeTaskDeliveryIntegrationFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !f.native.NativeTaskDeliveryCheckAvailable(ctx) {
		t.Fatal("native delivery not available")
	}
	sourceBefore, stateBefore := f.sourceSnapshot(t), f.stateSnapshot(t)
	original, err := (app.Service{}).CheckTaskDelivery(ctx, f.scope, f.view.ID, f.head, f.request.Sequence)
	if err != nil {
		t.Fatalf("actual original App delivery: %v", err)
	}
	got, err := f.native.CheckTaskDeliveryNative(ctx, f.request)
	if err != nil || !reflect.DeepEqual(got, original) {
		t.Fatalf("native result must equal each original App field: %v", err)
	}
	if got.Head != f.head || got.Parent != f.parent || got.Tree != f.tree || got.TaskID != f.view.ID || got.TaskRevision != f.request.TaskRevision ||
		got.WorkflowID != f.request.WorkflowID || got.Sequence != f.request.Sequence || got.WorkspaceHash != f.request.WorkspaceHash ||
		got.WorkerRunID != f.view.Workflow.Verification.WorkerRunID || got.ProgramRunID != f.view.Workflow.Verification.ProgramRunID ||
		got.ReviewRunID != f.view.Workflow.Verification.ReviewRunID || got.ReworkAttemptsUsed != 0 || !contract.ValidEvidenceDigest(got.VerificationDigest) {
		t.Fatal("exact native candidate/evidence binding mismatch")
	}
	wire, err := json.Marshal(got)
	if err != nil || bytes.Contains(wire, []byte(f.workspace)) || bytes.Contains(wire, []byte(f.home)) || bytes.Contains(wire, []byte(nativeDeliveryMarker)) || bytes.Contains(wire, []byte("YIFOLD_NATIVE_TASK_DELIVERY_FIXTURE_KEY")) {
		t.Fatal("native return exposed raw fixture source/location/credential reference")
	}
	// 错 HEAD 和之后人为修改的源文件只由本测试构造；native 必须拒绝，不修改现场。
	wrong := f.request
	wrong.Head = f.parent
	if _, err := f.native.CheckTaskDeliveryNative(ctx, wrong); err == nil {
		t.Fatal("wrong actual Git HEAD accepted")
	}
	if !reflect.DeepEqual(sourceBefore, f.sourceSnapshot(t)) || !reflect.DeepEqual(stateBefore, f.stateSnapshot(t)) {
		t.Fatal("positive/wrong HEAD native cold reads changed source/Git/state/config")
	}
	target := filepath.Join(f.workspace, "answer.txt")
	if err := os.WriteFile(target, []byte("isolated-drift\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dirty := f.sourceSnapshot(t)
	if _, err := f.native.CheckTaskDeliveryNative(ctx, f.request); err == nil {
		t.Fatal("dirty worktree accepted")
	}
	if !reflect.DeepEqual(dirty, f.sourceSnapshot(t)) || !reflect.DeepEqual(stateBefore, f.stateSnapshot(t)) {
		t.Fatal("cold rejection mutated dirty source/Git/state")
	}
	if err := os.WriteFile(target, []byte(nativeDeliveryMarker), 0600); err != nil {
		t.Fatal(err)
	}
	cold, err := f.native.CheckTaskDeliveryNative(ctx, f.request)
	if err != nil || !reflect.DeepEqual(cold, original) || !reflect.DeepEqual(sourceBefore, f.sourceSnapshot(t)) || !reflect.DeepEqual(stateBefore, f.stateSnapshot(t)) {
		t.Fatalf("exact restored candidate failed or native read wrote state: %v", err)
	}
	after, err := (app.Service{}).GetTask(ctx, f.scope, f.view.ID)
	if err != nil || after.State != "active" || after.Completion != nil || after.Revision != f.view.Revision || after.Workflow.Sequence != f.request.Sequence || f.constructs.Load() != 0 || f.providerCalls[0].Load() != 2 || f.providerCalls[1].Load() != 2 {
		t.Fatalf("candidate review changed task/constructed model: %v", err)
	}
	t.Logf("真实隔离Git候选: HEAD=%s parent=%s tree=%s; worker/program/review各原Run，exact native==App, wrongHEAD/dirty拒, 全源码/Git/index/状态/config哈希不变，冷查模型0，原Task尚待验收", f.head, f.parent, f.tree)
}
