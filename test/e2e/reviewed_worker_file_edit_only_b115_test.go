//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b115Before = "delta() { printf '%s\\n' \"$(( $1 + $2 ))\"; }\n"
const b115After = "delta() { printf '%s\\n' \"$(( $1 - $2 ))\"; }\n"
const b115Goal = "只修合成 delta.sh 中加法运算符，使用文件工具，不执行任何命令；独立固定 Program 核对四个有符号差值。"
const b115Check = `#!/bin/sh
set -eu
. ./delta.sh
actual="$(delta 7 2)"
if [ "$actual" != 5 ]; then
  printf 'delta 7 2 = %s, expected 5\n' "$actual"
  exit 1
fi
[ "$(delta 2 7)" = -5 ]
[ "$(delta -3 -4)" = 1 ]
[ "$(delta 0 0)" = 0 ]
printf 'B115 signed delta verified\n'
`

// TestB115ReviewedWorkerFileEditOnlyE2E uses the real headless CLI in fresh OS
// processes and loopback TLS synthetic responses. No real model, external
// service, existing Task, project, or human approval is involved.
func TestB115ReviewedWorkerFileEditOnlyE2E(t *testing.T) {
	for _, mode := range []string{"denied-unadvertised-exec", "exact-file-delivery", "legacy-exec-ask"} {
		t.Run(mode, func(t *testing.T) { b115ReviewedWorker(t, mode) })
	}
}

func b115ReviewedWorker(t *testing.T, mode string) {
	t.Helper()
	legacy := mode == "legacy-exec-ask"
	negative := mode == "denied-unadvertised-exec"
	ctx := t.Context()
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	workspace, home, tmp := physical(), physical(), physical()
	state := filepath.Join(physical(), "private-state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"delta.sh": b115Before, "test_delta.sh": b115Check} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	readFile := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(workspace, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	checkFiles := func(want string) {
		t.Helper()
		files, err := os.ReadDir(workspace)
		if err != nil || len(files) != 2 || files[0].Name() != "delta.sh" || files[1].Name() != "test_delta.sh" ||
			!files[0].Type().IsRegular() || !files[1].Type().IsRegular() ||
			readFile("delta.sh") != want || readFile("test_delta.sh") != b115Check {
			t.Fatal("原合成文件或不可变验证脚本发生非预期变更", err)
		}
	}
	for key, value := range map[string]string{
		"HOME": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"),
		"XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_CACHE_HOME": filepath.Join(home, "cache"),
		"XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"),
		"AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_PROVIDER": "", "AGENT_PROFILE": "",
		"HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", b87KeyEnv: "",
	} {
		t.Setenv(key, value)
	}
	if !legacy && !negative {
		base := exec.CommandContext(ctx, "/bin/sh", "test_delta.sh")
		base.Dir = workspace
		base.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + tmp}
		out, err := base.CombinedOutput()
		if err == nil || string(out) != "delta 7 2 = 9, expected 5\n" {
			t.Fatal("未复现固定独立验证的已知 RED", err, string(out))
		}
	}
	checkFiles(b115Before)

	var mu sync.Mutex
	var calls []string
	worker, review, probe := 0, 0, 0
	snapshot := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reject := func(msg string) { t.Error(msg); w.WriteHeader(http.StatusBadRequest) }
		var req b87BuilderWire
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" ||
			json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req) != nil ||
			req.Model != b87Model || len(req.Messages) == 0 {
			reject("外部或无效模型请求")
			return
		}
		var names []string
		for _, item := range req.Tools {
			names = append(names, item.Function.Name)
		}
		slices.Sort(names)
		last := req.Messages[len(req.Messages)-1]
		if slices.Equal(names, []string{"contract_probe"}) {
			probe++
			calls = append(calls, fmt.Sprintf("probe:%d", probe))
			switch {
			case probe == 1 && last.Role == "user":
				b87Stream(w, &ports.ToolCall{ID: "b115-probe", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}, "")
			case probe == 2 && last.Role == "tool" && last.Content == `{"value":7}`:
				b87Stream(w, nil, "ok")
			default:
				reject("重复准入或非预期准入响应")
			}
			return
		}
		isReview := false
		hasGoal := false
		for _, msg := range req.Messages {
			isReview = isReview || strings.Contains(msg.Content, "冻结验证上下文：\n")
			hasGoal = hasGoal || (msg.Role == "user" && strings.Contains(msg.Content, b115Goal))
		}
		if !isReview && !hasGoal {
			reject("Worker 丢失原任务目标")
			return
		}
		readActual := func(want string) (contract.ToolResult, bool) {
			var tr contract.ToolResult
			var raw struct {
				Path, Content string
				Offset        int64
				TotalBytes    int64 `json:"total_bytes"`
			}
			ok := last.Role == "tool" && json.Unmarshal([]byte(last.Content), &tr) == nil && tr.OK && tr.Code == "ok" && !tr.Truncated &&
				tr.SHA256 == b91SHA(want) && tr.Bytes == int64(len(want)) && json.Unmarshal(tr.Data, &raw) == nil &&
				raw.Path == "delta.sh" && raw.Content == want && raw.Offset == 0 && raw.TotalBytes == int64(len(want))
			return tr, ok
		}
		if isReview {
			review++
			calls = append(calls, fmt.Sprintf("review:%d", review))
			if negative || legacy || !slices.Equal(names, []string{"list_files", "read_file", "search_text"}) {
				reject("独立 Review 工具面不是严格三项只读工具")
				return
			}
			if review == 1 && last.Role == "user" {
				b87Stream(w, &ports.ToolCall{ID: "b115-review-read", Name: "read_file", Arguments: json.RawMessage(`{"path":"delta.sh"}`)}, "")
			} else if review == 2 {
				if _, ok := readActual(b115After); !ok {
					reject("Review 未实际读取已修改文件")
					return
				}
				b87Stream(w, nil, `{"findings":[]}`)
			} else {
				reject("超出独立 Review 请求")
			}
			return
		}
		worker++
		calls = append(calls, fmt.Sprintf("worker:%d", worker))
		if legacy {
			if worker != 1 || !slices.Contains(names, "exec_command") {
				reject("旧默认 Coding 工具面发生变化")
				return
			}
			b87Stream(w, &ports.ToolCall{ID: "b115-legacy-exec", Name: "exec_command", Arguments: json.RawMessage(`{"argv":["ls","-la"]}`)}, "")
			return
		}
		if !slices.Equal(names, []string{"apply_patch", "list_files", "read_file", "search_text"}) {
			reject(fmt.Sprintf("受限 Worker 工具面不是精确四项：%v", names))
			return
		}
		if negative {
			switch worker {
			case 1:
				// 故意模拟模型越过 advertised tools 的恶意提议；不可启动进程或要求审批。
				b87Stream(w, &ports.ToolCall{ID: "b115-forbidden-exec", Name: "exec_command", Arguments: json.RawMessage(`{"argv":["ls","-la"]}`)}, "")
			case 2:
				var result contract.ToolResult
				if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || result.OK || result.Code != "policy_denied" {
					reject("未向模型返回可审计的命令禁止结果")
					return
				}
				// 独立测试控制器主动结束本负向运行；不以假成功进入后续 Program。
				w.WriteHeader(http.StatusBadRequest)
			default:
				reject("负向 fixture 非预期重试")
			}
			return
		}
		switch worker {
		case 1:
			b87Stream(w, &ports.ToolCall{ID: "b115-worker-read", Name: "read_file", Arguments: json.RawMessage(`{"path":"delta.sh"}`)}, "")
		case 2:
			tr, ok := readActual(b115Before)
			if !ok {
				reject("Worker 未读到原文件")
				return
			}
			raw, _ := json.Marshal(map[string]any{"path": "delta.sh", "mode": "update", "expected_sha256": tr.SHA256, "replacements": []map[string]string{{"old": "$1 + $2", "new": "$1 - $2"}}})
			b87Stream(w, &ports.ToolCall{ID: "b115-worker-patch", Name: "apply_patch", Arguments: raw}, "")
		case 3:
			var tr contract.ToolResult
			var patch struct {
				Path   string
				Before string `json:"before_hash"`
				After  string `json:"after_hash"`
			}
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &tr) != nil || !tr.OK || tr.SHA256 != b91SHA(b115After) ||
				json.Unmarshal(tr.Data, &patch) != nil || patch.Path != "delta.sh" || patch.Before != b91SHA(b115Before) || patch.After != b91SHA(b115After) {
				reject("未收到审批后实际精准补丁回执")
				return
			}
			b87Stream(w, nil, "已修改单个运算符，等待独立固定验证。")
		default:
			reject("超出冻结 Worker 请求")
		}
	}))
	defer server.Close()
	cert := filepath.Join(tmp, "fixture-ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(tmp, "fixture.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b115-local\n  presets:\n    b115-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 10s\nbudget:\n  max_turns: 8\n  max_input_tokens: 24000\n  max_output_tokens: 4000\npolicy:\n  write: ask\n  exec: ask\n  protected_paths: [test_delta.sh]\n  env_allowlist: []\nverification:\n  auto_after_patch: false\n  commands:\n    - id: delta-test\n      argv: [/bin/sh, test_delta.sh]\n      cwd: .\n      timeout: 15s\n      max_output_bytes: 8192\n", server.URL, b87Model, b87KeyEnv)
	if err := os.WriteFile(cfgPath, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	baseFingerprint := cfg.Fingerprint()
	factory, err := b87BuilderProvider(server.URL, cert)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.Service{NewProvider: factory}
	probeResult, err := svc.CheckProvider(ctx, app.CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if err != nil || probeResult.Result != app.ProviderProbePass || probeResult.ToolRoundtrip != app.ToolRoundtripOK || !probeResult.UsageStreamed {
		t.Fatal("本机合成准入失败", err)
	}
	if _, err = svc.ConfirmProviderAdmission(ctx, app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probeResult.ConfigFingerprint, RequestProfileFingerprint: probeResult.RequestProfileFingerprint, EvidenceFingerprint: probeResult.EvidenceFingerprint, Reason: "独立 B115 合成准入"}); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(want int, args ...string) []byte {
		t.Helper()
		call, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		params := append(append([]string{}, args...), "--workspace", workspace, "--state-dir", state, "--config", cfgPath, "--json")
		cmd := exec.CommandContext(call, binary, append([]string{"-test.run=^TestB87DynamicBuilderCLIChild$", "--"}, params...)...)
		cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TMPDIR=" + tmp, "YIFOLD_B87_CHILD=1", "YIFOLD_B87_ENDPOINT=" + server.URL, "YIFOLD_B87_CA=" + cert}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, e := cmd.Output()
		got := 0
		if e != nil {
			if x, ok := e.(*exec.ExitError); ok {
				got = x.ExitCode()
			} else {
				t.Fatal(e)
			}
		}
		if got != want {
			t.Fatalf("CLI %v exit=%d want=%d stderr=%s, output=%s", args[:2], got, want, stderr.String(), raw)
		}
		return raw
	}
	num115 := func(n uint64) string { return strconv.FormatUint(n, 10) }
	count := func(want ...string) {
		t.Helper()
		if got := snapshot(); !reflect.DeepEqual(got, want) {
			t.Fatal("实际本机模型请求不匹配", got, want)
		}
	}
	created := twoRoundJSON[app.Task](t, run(0, "task", "create", b115Goal, "--accept", "保持固定验证器字节不变且四个差值检查通过", "--criterion-id", "delta", "--check", "delta-test"))
	id := string(created.ID)
	get := func() app.TaskView { return twoRoundJSON[app.TaskView](t, run(0, "task", "get", id)) }
	ordinary := twoRoundJSON[app.TaskPlan](t, run(0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
	if ordinary.Definition.Nodes[0].CapabilityProfile != "" {
		t.Fatal("旧默认计划被隐式收窄")
	}
	opts := []string{}
	plan := ordinary
	if !legacy {
		opts = []string{"--worker-profile", "file-edit-only"}
		plan = twoRoundJSON[app.TaskPlan](t, run(0, append([]string{"task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"}, opts...)...))
		if plan.Digest == ordinary.Digest || !contract.ValidEvidenceDigest(plan.Digest) || plan.Definition.Nodes[0].CapabilityProfile != workflow.CapabilityProfileFileEditOnly {
			t.Fatal("Worker profile 未绑定审阅摘要")
		}
	}
	if len(plan.Definition.Nodes) != 4 || plan.Definition.MaxModelRequests != 5 {
		t.Fatal("冻结四阶段或请求约束不匹配")
	}
	save := []string{"task", "save-plan", id, "--task-revision", num115(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"}
	saved := twoRoundJSON[app.WorkflowDefinition](t, run(0, append(save, opts...)...))
	if !reflect.DeepEqual(saved, plan.Definition) {
		t.Fatal("保存改变审阅冻结计划")
	}
	cold, ref, err := svc.ReadWorkflowDefinitionSnapshot(ctx, app.WorkflowScope{Workspace: workspace, StateDir: state, Config: cfg}, saved.ID, saved.Revision)
	if err != nil || !reflect.DeepEqual(cold, saved) || ref.Revision != saved.Revision {
		t.Fatal("冷读定义与审阅不符", err)
	}
	anchor := []string{id, "--task-revision", num115(created.Revision), "--definition-revision", num115(saved.Revision), "--plan-digest", plan.Digest}
	ad := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, run(0, append([]string{"task", "plan-admission"}, anchor...)...))
	if ad.ConfigFingerprint != baseFingerprint || ad.MaxModelRequests != 5 {
		t.Fatal("基线配置或预算漂移")
	}
	anchor = append(anchor, "--config-fingerprint", ad.ConfigFingerprint)
	run(0, append([]string{"task", "prepare-reviewed-plan"}, anchor...)...)
	prepared := get()
	if prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.Completion != nil {
		t.Fatal("准备阶段越权运行")
	}
	count("probe:1", "probe:2")
	start := append([]string{"task", "run-reviewed-plan"}, anchor...)
	inspect := func(rid domain.RunID) app.InspectResult {
		t.Helper()
		v, e := svc.Inspect(ctx, workspace, state, cfg, rid, true)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	if negative {
		run(cli.ExitFailed, start...)
		failed := get()
		if failed.Workflow == nil || failed.Workflow.PendingApproval != nil || failed.WorkflowBinding == nil ||
			failed.WorkflowBinding.WorkflowID != prepared.WorkflowBinding.WorkflowID || failed.Workflow.Steps[0].RunID == "" ||
			failed.Workflow.Steps[1].RunID != "" || failed.Workflow.Steps[2].RunID != "" || failed.Completion != nil {
			t.Fatal("负向运行进入审批、后续阶段或验收", failed)
		}
		observed := inspect(failed.Workflow.Steps[0].RunID)
		var proposed, denied, failedOp int
		var operation domain.OperationID
		for _, ev := range observed.Events {
			switch ev.Type {
			case domain.EventToolCallProposed:
				var q struct {
					Tool      string `json:"tool_name"`
					Arguments struct {
						Argv []string `json:"argv"`
					}
				}
				if json.Unmarshal(ev.Payload, &q) != nil || q.Tool != "exec_command" || !slices.Equal(q.Arguments.Argv, []string{"ls", "-la"}) || ev.OperationID == nil {
					t.Fatal("非预期负向提议")
				}
				operation = *ev.OperationID
				proposed++
			case domain.EventPolicyDecided:
				var q struct{ Effect string }
				if json.Unmarshal(ev.Payload, &q) != nil || q.Effect != "deny" || ev.OperationID == nil || *ev.OperationID != operation {
					t.Fatal("命令未被明确拒绝")
				}
				denied++
			case domain.EventOperationFailed:
				if ev.OperationID == nil || *ev.OperationID != operation {
					t.Fatal("原禁止操作丢失")
				}
				failedOp++
			case domain.EventOperationStarted, domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventOperationSucceeded, domain.EventVerificationCommandProposed:
				t.Fatal("负向命令未启动/授权边界被破坏", ev.Type)
			}
		}
		if proposed != 1 || denied != 1 || failedOp != 1 {
			t.Fatal("缺少原拒绝证据", proposed, denied, failedOp)
		}
		runs, e := svc.ListRuns(ctx, workspace, state, cfg)
		if e != nil || len(runs) != 1 {
			t.Fatal("负向生成其他 Run", e, len(runs))
		}
		checkFiles(b115Before)
		count("probe:1", "probe:2", "worker:1", "worker:2")
		t.Logf("未广告 exec_command 确切被拒，原 Run %s 无启动、审批或实际进程，独立负向 fixture 主动停止", failed.Workflow.Steps[0].RunID)
		return
	}
	run(cli.ExitApproval, start...)
	pending := get()
	p := pending.Workflow
	if p == nil || p.PendingApproval == nil || p.ResumeIndex != 0 || len(p.Steps[0].Attempts) != 1 || pending.WorkflowBinding == nil ||
		pending.WorkflowBinding.WorkflowID != prepared.WorkflowBinding.WorkflowID || p.Steps[0].RunID != p.PendingApproval.RunID {
		t.Fatal("缺少原 Worker Ask")
	}
	beforeRun := inspect(p.PendingApproval.RunID)
	if beforeRun.Projection.PendingApproval == nil || beforeRun.Projection.PendingApproval.OperationID != p.PendingApproval.OperationID ||
		beforeRun.Projection.PendingApproval.Fingerprint != p.PendingApproval.Fingerprint {
		t.Fatal("冷读原审批不一致")
	}
	checkPending := func(view app.TaskView, name string, program bool) {
		t.Helper()
		q := view.Workflow.PendingApproval
		r := inspect(q.RunID)
		proposals := 0
		for _, ev := range r.Events {
			if ev.OperationID == nil || *ev.OperationID != q.OperationID {
				continue
			}
			if ev.Type == domain.EventOperationStarted || ev.Type == domain.EventApprovalGranted {
				t.Fatal("审批前原操作已启动")
			}
			if ev.Type == domain.EventToolCallProposed || ev.Type == domain.EventVerificationCommandProposed {
				var pr struct {
					Tool      string `json:"tool_name"`
					Arguments json.RawMessage
				}
				if json.Unmarshal(ev.Payload, &pr) != nil {
					t.Fatal("无效原审批提议")
				}
				if program {
					var a contract.ExecArguments
					if ev.Type != domain.EventVerificationCommandProposed || json.Unmarshal(pr.Arguments, &a) != nil || !slices.Equal(a.Argv, []string{"/bin/sh", "test_delta.sh"}) || a.CWD != "." || len(a.Env) != 0 || len(a.EnvRefs) != 0 {
						t.Fatal("独立 Program 不是固定命令")
					}
				} else if ev.Type != domain.EventToolCallProposed || pr.Tool != name {
					t.Fatal("错误的原 Worker 提议")
				} else if name == "apply_patch" {
					var patch struct {
						Path         string
						Mode         string
						ExpectedSHA  string `json:"expected_sha256"`
						Replacements []struct{ Old, New string }
					}
					if json.Unmarshal(pr.Arguments, &patch) != nil || patch.Path != "delta.sh" || patch.Mode != "update" || patch.ExpectedSHA != b91SHA(b115Before) || len(patch.Replacements) != 1 || patch.Replacements[0].Old != "$1 + $2" || patch.Replacements[0].New != "$1 - $2" {
						t.Fatal("补丁审批并非确切单个运算符")
					}
				} else {
					var a contract.ExecArguments
					if json.Unmarshal(pr.Arguments, &a) != nil || !slices.Equal(a.Argv, []string{"ls", "-la"}) {
						t.Fatal("旧默认命令审批不是确切 ls 请求")
					}
				}
				proposals++
			}
		}
		if proposals != 1 {
			t.Fatal("原审批提议不唯一")
		}
	}
	checkFiles(b115Before)
	legacyWorker := cfg
	legacyWorker.Verification.Commands = nil
	legacyWorker.Verification.AutoAfterPatch = false
	if legacy {
		checkPending(pending, "exec_command", false)
		count("probe:1", "probe:2", "worker:1")
		if p.Steps[0].Attempts[0].ConfigFingerprint != legacyWorker.Fingerprint() {
			t.Fatal("旧默认 Worker 配置被改变")
		}
		t.Logf("旧 Coding 工具面继续保留 exec_command，原 Ask 未批准，无实际执行")
		return
	}
	checkPending(pending, "apply_patch", false)
	workerID := p.PendingApproval.RunID
	workerFingerprint := p.Steps[0].Attempts[0].ConfigFingerprint
	restrictedWorker := legacyWorker
	restrictedWorker.Policy.Exec = "deny"
	restrictedWorker.Policy.EnvAllow = nil
	restrictedWorker.Tools = config.ToolsConfig{FileEditOnly: true}
	if workerFingerprint == legacyWorker.Fingerprint() || workerFingerprint != restrictedWorker.Fingerprint() || workerFingerprint != beforeRun.Projection.ConfigFingerprint {
		t.Fatal("Worker 冻结配置没有单独绑定权限")
	}
	count("probe:1", "probe:2", "worker:1", "worker:2")
	approve := func(v app.TaskView) []string {
		q := v.Workflow.PendingApproval
		return []string{"workflow", "approve", v.Workflow.WorkflowID, v.Workflow.Steps[v.Workflow.ResumeIndex].ID, "--seq", num115(v.Workflow.Sequence), "--reason", "仅批准 B115 合成 fixture 的确切操作", "--run", string(q.RunID), "--operation", string(q.OperationID), "--fingerprint", q.Fingerprint}
	}
	wrong := approve(pending)
	wrong[5] = num115(p.Sequence + 1)
	run(cli.ExitFailed, wrong...)
	if !reflect.DeepEqual(get().Workflow.PendingApproval, p.PendingApproval) {
		t.Fatal("过期审批改变原等待状态")
	}
	checkFiles(b115Before)
	run(cli.ExitApproval, approve(pending)...)
	program := get()
	if program.Workflow == nil || program.Workflow.PendingApproval == nil || program.Workflow.ResumeIndex != 1 ||
		program.Workflow.WorkflowID != p.WorkflowID || program.Workflow.Steps[0].RunID != workerID ||
		program.Workflow.Steps[0].Attempts[0].ConfigFingerprint != workerFingerprint {
		t.Fatal("冷续接没有保留原 Worker/Workflow")
	}
	checkFiles(b115After)
	checkPending(program, "", true)
	programID := program.Workflow.PendingApproval.RunID
	if len(program.Workflow.Steps[1].Attempts) != 1 || program.Workflow.Steps[1].Attempts[0].ConfigFingerprint != baseFingerprint {
		t.Fatal("固定 Program 未保留原基线配置")
	}
	count("probe:1", "probe:2", "worker:1", "worker:2", "worker:3")
	run(0, approve(program)...)
	gate := get()
	end := gate.Workflow
	if end == nil || end.Verification == nil || end.Verification.Evaluation.Verdict != contract.VerdictPassed ||
		end.Phase != "waiting_human" || end.Finished || gate.State != task.Active || gate.Completion != nil ||
		end.WorkflowID != p.WorkflowID || end.Verification.WorkerRunID != workerID || end.Verification.ProgramRunID != programID {
		t.Fatal("独立三阶段未达到待人工验收")
	}
	count("probe:1", "probe:2", "worker:1", "worker:2", "worker:3", "review:1", "review:2")
	checkFiles(b115After)
	runs, e := svc.ListRuns(ctx, workspace, state, cfg)
	if e != nil || len(runs) != 3 {
		t.Fatal("不应出现额外 Run", e, len(runs))
	}
	seen := map[domain.RunID]bool{}
	for i, rid := range []domain.RunID{workerID, programID, end.Verification.ReviewRunID} {
		if rid == "" || seen[rid] || end.Steps[i].RunID != rid || len(end.Steps[i].Attempts) != 1 {
			t.Fatal("阶段未绑定确切独立 Run")
		}
		seen[rid] = true
		v := inspect(rid)
		if v.Projection.State != domain.RunCompleted {
			t.Fatal("阶段未完成", rid)
		}
		if i == 1 {
			if !v.Projection.VerificationSucceeded || v.Projection.LastMutationSeq != 0 {
				t.Fatal("独立 Program 未真实成功")
			}
			proposed, started, succeeded, finished := 0, 0, 0, 0
			for _, ev := range v.Events {
				switch ev.Type {
				case domain.EventModelRequestStarted:
					t.Fatal("Program 不应调用模型")
				case domain.EventVerificationCommandProposed:
					proposed++
				case domain.EventOperationStarted:
					started++
				case domain.EventOperationSucceeded:
					succeeded++
				case domain.EventVerificationFinished:
					var q domain.VerificationFinishedPayload
					if json.Unmarshal(ev.Payload, &q) != nil || !q.OK {
						t.Fatal("真实 Program 未通过")
					}
					finished++
				}
			}
			if proposed != 1 || started != 1 || succeeded != 1 || finished != 1 {
				t.Fatal("固定 Program 不是恰好一次", proposed, started, succeeded, finished)
			}
		}
	}
	if cfg.Fingerprint() != baseFingerprint {
		t.Fatal("原始配置泄露派生权限")
	}
	t.Logf("真实本机合成 CLI：Worker %s 原补丁 Ask 冷续接、Program %s 独立 Ask、Review %s，仅待人工验收", workerID, programID, end.Verification.ReviewRunID)
}
