//go:build e2e && (darwin || linux)

package e2e_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const formalMCPGoal = "将实际已明确批准的本机 MCP fixture 查询结果写入 result.txt，固定 Program 只核本地文件，Review 独立全量读取。"
const formalMCPCriterion = "local-mcp-result"
const formalMCPStatement = "本机合成返回值原样写入 result.txt；固定独立 Program 核对本地文件字节，独立只读审查读取原文件。外部业务真实性不在验收范围。"
const formalMCPBody = b90MCPResult + "\n"
const formalMCPVerifier = `#!/bin/sh
set -eu
[ -f result.txt ] && [ ! -L result.txt ] && [ ! -x result.txt ]
[ "$(/bin/cat result.txt)" = 'SYNTHETIC_INVENTORY_RESULT' ]
[ "$(/usr/bin/wc -c < result.txt | /usr/bin/tr -d ' ')" = '27' ]
printf 'LOCAL_FIXTURE_RESULT_VERIFIED\n'
`

type formalMCPModel struct {
	t              *testing.T
	rpc            *b90MCPFixture
	mu             sync.Mutex
	worker, review int
	beforeSearch   b90MCPCounts
}

func (m *formalMCPModel) counts() (int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.worker, m.review
}
func (m *formalMCPModel) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	reject := func(v string) { m.t.Error(v); w.WriteHeader(400) }
	var x struct {
		Model    string
		Stream   bool
		Messages []ports.Message
		Tools    []struct {
			Function struct {
				Name       string
				Parameters json.RawMessage
			}
		}
	}
	if !b90MCPLocal(r) || r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&x) != nil || x.Model != "signal-model" || !x.Stream || len(x.Messages) == 0 {
		reject("bad synthetic request")
		return
	}
	role := "worker"
	goal, reviewRaw := false, ""
	for _, msg := range x.Messages {
		if msg.Role != "user" {
			continue
		}
		goal = goal || strings.Contains(msg.Content, formalMCPGoal)
		if _, tail, ok := strings.Cut(msg.Content, "冻结验证上下文：\n"); ok {
			reviewRaw, _, _ = strings.Cut(tail, "\n仅输出")
			role = "review"
		}
	}
	names := map[string]json.RawMessage{}
	var aliases []string
	for _, tool := range x.Tools {
		names[tool.Function.Name] = tool.Function.Parameters
		if strings.HasPrefix(tool.Function.Name, "mcp__") {
			aliases = append(aliases, tool.Function.Name)
		}
	}
	last := x.Messages[len(x.Messages)-1]
	var result contract.ToolResult
	if role == "review" {
		m.review++
		n := m.review
		if names["mcp_discover"] != nil || names["tool_search"] != nil || len(aliases) != 0 || names["exec_command"] != nil || names["apply_patch"] != nil || names["skill"] != nil || names["read_file"] == nil {
			reject("independent Review inherited external capability")
			return
		}
		var frozen struct {
			TargetRunID     string                         `json:"target_run_id"`
			Criteria        []contract.AcceptanceCriterion `json:"criteria"`
			ProgramCriteria []struct {
				CriterionID string `json:"criterion_id"`
				Status      string
				Checks      []struct {
					CheckID string `json:"check_id"`
					Status  string
				}
			} `json:"program_criteria"`
		}
		if json.Unmarshal([]byte(reviewRaw), &frozen) != nil || frozen.TargetRunID == "" || len(frozen.Criteria) != 1 || frozen.Criteria[0].ID != formalMCPCriterion || frozen.Criteria[0].Statement != formalMCPStatement || len(frozen.ProgramCriteria) != 1 || frozen.ProgramCriteria[0].CriterionID != formalMCPCriterion || frozen.ProgramCriteria[0].Status != "passed" || len(frozen.ProgramCriteria[0].Checks) != 1 || frozen.ProgramCriteria[0].Checks[0].CheckID != formalMCPCriterion || frozen.ProgramCriteria[0].Checks[0].Status != "passed" {
			reject("wrong frozen independent local criterion")
			return
		}
		switch n {
		case 1:
			learnSSE(w, role, n, "read_file", encode(map[string]any{"path": "result.txt", "offset": 0, "limit": 4096}), "")
		case 2:
			var data struct {
				Path, Content string
				Offset        int64
				TotalBytes    int64 `json:"total_bytes"`
			}
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || result.SHA256 != goalMemorySHA(formalMCPBody) || json.Unmarshal(result.Data, &data) != nil || data.Path != "result.txt" || data.Content != formalMCPBody || data.Offset != 0 || data.TotalBytes != int64(len(formalMCPBody)) {
				reject("independent Review lacks full local bytes")
				return
			}
			learnSSE(w, role, n, "", nil, `{"findings":[]}`)
		default:
			reject("unexpected Review request")
		}
		return
	}
	if !goal || names["mcp_discover"] == nil || names["tool_search"] == nil || names["apply_patch"] == nil {
		reject("missing Worker original configured capabilities")
		return
	}
	m.worker++
	n := m.worker
	if n <= 2 && len(aliases) != 0 || n >= 3 && !reflect.DeepEqual(aliases, []string{b90MCPAlias()}) {
		reject("unexpected Worker declared alias")
		return
	}
	if n > 1 && (last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil) {
		reject("original tool result absent")
		return
	}
	switch n {
	case 1:
		if m.rpc.snapshot() != (b90MCPCounts{}) {
			reject("implicit connection")
			return
		}
		learnSSE(w, role, n, "mcp_discover", encode(map[string]string{"server": b90MCPName}), "")
	case 2:
		var data struct {
			Server string
			Tools  int
		}
		m.beforeSearch = m.rpc.snapshot()
		if !result.OK || json.Unmarshal(result.Data, &data) != nil || data.Server != b90MCPName || data.Tools != 3 || m.beforeSearch.Business != 0 {
			reject("no original observed directory")
			return
		}
		learnSSE(w, role, n, "tool_search", encode(map[string]any{"server": b90MCPName, "query": "exact inventory", "limit": 1}), "")
	case 3:
		var data struct {
			Matches []struct{ Server, Name string }
		}
		if !result.OK || json.Unmarshal(result.Data, &data) != nil || len(data.Matches) != 1 || data.Matches[0].Server != b90MCPName || data.Matches[0].Name != b90MCPAlias() || m.rpc.snapshot() != m.beforeSearch {
			reject("pure original selection or wire drift")
			return
		}
		learnSSE(w, role, n, b90MCPAlias(), encode(map[string]string{"lookup": "synthetic-sample"}), "")
	case 4:
		if !result.OK || !strings.Contains(string(result.Data), b90MCPResult) && !strings.Contains(result.Preview, b90MCPResult) || m.rpc.snapshot().Business != 1 {
			reject("actual business result absent")
			return
		}
		learnSSE(w, role, n, "apply_patch", encode(map[string]string{"path": "result.txt", "mode": "create", "expected_sha256": "absent", "content": formalMCPBody}), "")
	case 5:
		if !result.OK || result.Truncated || result.SHA256 != goalMemorySHA(formalMCPBody) {
			reject("actual patch result absent")
			return
		}
		learnSSE(w, role, n, "", nil, "原合成结果已落盘，待本地独立验证。")
	default:
		reject("unexpected Worker model request")
	}
}

func TestOrdinaryFormalMCPTaskProgramIsolation(t *testing.T) {
	binary := buildYiFoldBinary(t)
	proveOrdinaryFormalMCPTask(t, binary, binary, false)
}

// Same helper can be used by the local DevProof old-binary→new-binary fixture
// without embedding old code/build paths in the committed test.
func proveOrdinaryFormalMCPTask(t *testing.T, startBinary, resumeBinary string, legacyProgram bool) {
	t.Helper()
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	home, workspace, state := physical(), physical(), physical()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
		t.Setenv(k, v)
	}
	rpc := &b90MCPFixture{t: t}
	peer := httptest.NewServer(http.HandlerFunc(rpc.serve))
	defer peer.Close()
	model := &formalMCPModel{t: t, rpc: rpc}
	server := httptest.NewServer(http.HandlerFunc(model.serve))
	defer server.Close()
	cfgPath := filepath.Join(home, "config.yaml")
	cfgRaw := baseSignalConfig(server.URL) + "\npolicy:\n  write: ask\n  exec: ask\nverification:\n  commands:\n    - id: " + formalMCPCriterion + "\n      argv: [./verify-result]\n      cwd: .\nmcp:\n  max_search_results: 1\n  servers:\n    - name: " + b90MCPName + "\n      transport: streamable-http\n      url: " + peer.URL + "\n      description: exact inventory fixture catalog\n      exposure: deferred\n      connect_policy: ask\n      call_policy: ask\n      deny_tools: [denied_inventory]\n      tool_exposure:\n        hidden_inventory: hidden\n"
	if e := os.WriteFile(cfgPath, []byte(cfgRaw), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(workspace, "verify-result"), []byte(formalMCPVerifier), 0700); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	worker := cfg
	worker.Verification.Commands = nil
	worker.Verification.AutoAfterPatch = false
	program := cfg
	if !legacyProgram {
		program.MCP = nil
	}
	review := cfg
	review.Verification.Commands = nil
	review.Verification.AutoAfterPatch = false
	review.Tools = config.ToolsConfig{VerificationFilesOnly: true}
	review.Hooks = nil
	review.Skills = nil
	review.MCP = nil
	review.Workspace.Ignore = append(append([]string(nil), cfg.Workspace.Ignore...), cfg.Verification.VolatilePaths...)
	if e = config.ApplyPreset(&review, config.PresetReadOnly); e != nil {
		t.Fatal(e)
	}
	f := taskCLI{startBinary, workspace, state, cfgPath}
	svc := app.Service{}
	num := func(n uint64) string { return strconv.FormatUint(n, 10) }
	created := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", formalMCPGoal, "--accept", formalMCPStatement, "--criterion-id", formalMCPCriterion, "--check", formalMCPCriterion))
	id := string(created.ID)
	plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "7"))
	saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "7"))
	if !reflect.DeepEqual(saved, plan.Definition) {
		t.Fatal("plan changed")
	}
	anchor := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
	ad := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, f.run(t, 0, append([]string{"task", "plan-admission"}, anchor...)...))
	if ad.ConfigFingerprint != cfg.Fingerprint() || ad.MaxModelRequests != 7 {
		t.Fatal("wrong original admission")
	}
	anchor = append(anchor, "--config-fingerprint", ad.ConfigFingerprint)
	f.run(t, 0, append([]string{"task", "prepare-reviewed-plan"}, anchor...)...)
	if v := f.get(t, created.ID); v.WorkflowBinding == nil || v.WorkflowBinding.Attached || v.Workflow != nil {
		t.Fatal("prepare dispatched")
	}
	if w, r := model.counts(); w != 0 || r != 0 || rpc.snapshot() != (b90MCPCounts{}) {
		t.Fatal("review/prepare connected")
	}
	f.run(t, cli.ExitApproval, append([]string{"task", "run-reviewed-plan"}, anchor...)...)
	var workerRun, programRun domain.RunID
	verifyPending := func(index int, name, fp string) app.TaskView {
		t.Helper()
		v := f.get(t, created.ID)
		if v.Workflow == nil || v.Workflow.PendingApproval == nil || v.Workflow.ResumeIndex != index || len(v.Workflow.Steps[index].Attempts) != 1 {
			t.Fatal("original pending absent")
		}
		p := v.Workflow.PendingApproval
		a := v.Workflow.Steps[index].Attempts[0]
		if a.RunID != p.RunID || a.ConfigFingerprint != fp {
			t.Fatalf("fixed Program/Worker original config mismatch index=%d got=%s expected=%s", index, a.ConfigFingerprint, fp)
		}
		cold, e := svc.Inspect(t.Context(), workspace, state, cfg, p.RunID, true)
		if e != nil || cold.Projection.ConfigFingerprint != fp || cold.Projection.PendingApproval == nil || cold.Projection.PendingApproval.OperationID != p.OperationID || cold.Projection.PendingApproval.Fingerprint != p.Fingerprint {
			t.Fatal("original pending Run mismatch", e)
		}
		found := 0
		for _, ev := range cold.Events {
			if ev.OperationID == nil || *ev.OperationID != p.OperationID {
				continue
			}
			if ev.Type == domain.EventOperationStarted || ev.Type == domain.EventApprovalGranted {
				t.Fatal("operation dispatched before grant")
			}
			if ev.Type == domain.EventToolCallProposed || ev.Type == domain.EventVerificationCommandProposed {
				var q struct {
					ToolName     string `json:"tool_name"`
					CommandIndex *int   `json:"command_index"`
					Arguments    json.RawMessage
				}
				if json.Unmarshal(ev.Payload, &q) != nil || (index == 0 && (ev.Type != domain.EventToolCallProposed || q.ToolName != name)) || (index == 1 && (ev.Type != domain.EventVerificationCommandProposed || q.CommandIndex == nil || *q.CommandIndex != 0)) {
					t.Fatal("wrong original proposal", ev.Type, q.ToolName, q.CommandIndex)
				}
				if index == 1 {
					var a contract.ExecArguments
					if json.Unmarshal(q.Arguments, &a) != nil || !reflect.DeepEqual(a.Argv, []string{"./verify-result"}) || a.CWD != "." || len(a.Env) != 0 || len(a.EnvRefs) != 0 {
						t.Fatal("wrong fixed local Program")
					}
				}
				found++
			}
		}
		if found != 1 {
			t.Fatal("ambiguous original pending")
		}
		return v
	}
	first := verifyPending(0, "mcp_discover", worker.Fingerprint())
	workerRun = first.Workflow.PendingApproval.RunID
	if w, r := model.counts(); w != 1 || r != 0 || rpc.snapshot() != (b90MCPCounts{}) {
		t.Fatal("before actual discover approval")
	}
	f.approve(t, first, cli.ExitApproval)
	second := verifyPending(0, b90MCPAlias(), worker.Fingerprint())
	if second.Workflow.PendingApproval.RunID != workerRun || second.Workflow.PendingApproval.OperationID == first.Workflow.PendingApproval.OperationID || rpc.snapshot().Business != 0 {
		t.Fatal("business before separate approval")
	}
	f.approve(t, second, cli.ExitApproval)
	third := verifyPending(0, "apply_patch", worker.Fingerprint())
	if third.Workflow.PendingApproval.RunID != workerRun || rpc.snapshot().Business != 1 {
		t.Fatal("wrong actual Worker business evidence")
	}
	if _, e := os.Lstat(filepath.Join(workspace, "result.txt")); !os.IsNotExist(e) {
		t.Fatal("patch before approval")
	}
	f.approve(t, third, cli.ExitApproval)
	fixed := verifyPending(1, "exec_command", program.Fingerprint())
	programRun = fixed.Workflow.PendingApproval.RunID
	if programRun == workerRun {
		t.Fatal("not independent Program")
	}
	before := rpc.snapshot()
	if w, r := model.counts(); w != 5 || r != 0 || before.Business != 1 {
		t.Fatal("Program dispatched external/model request")
	}
	// Switch only the test-owned CLI executable after the original old Program Ask.
	f.binary = resumeBinary
	badCfg := filepath.Join(home, "drift.yaml")
	if e := os.WriteFile(badCfg, []byte(strings.Replace(cfgRaw, "exact inventory fixture catalog", "different configured description", 1)), 0600); e != nil {
		t.Fatal(e)
	}
	other := f
	other.config = badCfg
	other.approve(t, fixed, cli.ExitUsage)
	if rpc.snapshot() != before || !reflect.DeepEqual(f.get(t, created.ID), fixed) {
		t.Fatal("changed original base cfg dispatched")
	}
	f.approve(t, fixed, cli.ExitOK)
	gate := f.get(t, created.ID)
	// Opaque MCP process effects are intentionally not accepted by the existing
	// independent Review coverage rule, even after the fixed local Program passes
	// and the Review reads the exact file. Do not infer complete effects or accept.
	if gate.Workflow == nil || gate.Workflow.Phase != "failed" || !gate.Workflow.Finished || gate.State != task.Active || gate.Completion != nil || gate.Workflow.Verification == nil || gate.Workflow.Verification.Evaluation.Verdict == contract.VerdictPassed || len(gate.Workflow.Steps) != 4 || gate.Workflow.Steps[0].State != "succeeded" || gate.Workflow.Steps[1].State != "succeeded" || gate.Workflow.Steps[2].State != "failed" || gate.Workflow.Steps[2].ErrorClass != "verification_review_invalid" || gate.Workflow.Steps[3].State != "pending" || rpc.snapshot() != before {
		t.Fatalf("opaque process effects must fail the unchanged independent review: workflow=%+v task=%s completion=%+v mcp_before=%+v mcp_after=%+v", gate.Workflow, gate.State, gate.Completion, before, rpc.snapshot())
	}
	if w, r := model.counts(); w != 5 || r != 2 {
		t.Fatal("physical Worker/Review count differs")
	}
	report := gate.Workflow.Verification
	if report.WorkerRunID != workerRun || report.ProgramRunID != programRun || report.ReviewRunID == workerRun || report.ReviewRunID == programRun {
		t.Fatal("original three Run ids differ")
	}
	for i, row := range []struct {
		id     domain.RunID
		fp     string
		models int
	}{{workerRun, worker.Fingerprint(), 5}, {programRun, program.Fingerprint(), 0}, {report.ReviewRunID, review.Fingerprint(), 2}} {
		cold, e := svc.Inspect(t.Context(), workspace, state, cfg, row.id, true)
		if e != nil || cold.Projection.State != domain.RunCompleted || cold.Projection.ConfigFingerprint != row.fp || gate.Workflow.Steps[i].Attempts[0].ConfigFingerprint != row.fp {
			t.Fatal("original role config/journal mismatch", i, e)
		}
		models := 0
		localProof := 0
		opaque := 0
		fullReads := 0
		for _, ev := range cold.Events {
			if ev.Type == domain.EventModelRequestStarted {
				models++
			}
			if i > 0 && (ev.Type == domain.EventToolCallProposed || ev.Type == domain.EventOperationStarted) {
				var q struct {
					ToolName string `json:"tool_name"`
				}
				if json.Unmarshal(ev.Payload, &q) != nil || q.ToolName == "mcp_discover" || q.ToolName == "tool_search" || strings.HasPrefix(q.ToolName, "mcp__") {
					t.Fatal("Program/Review observed unexpected MCP operation")
				}
			}
			if i == 0 && ev.Type == domain.EventOperationStarted {
				var q struct {
					ToolName        string `json:"tool_name"`
					SideEffectClass string `json:"side_effect_class"`
					MutationBarrier bool   `json:"mutation_barrier"`
					PlannedPath     string `json:"planned_path"`
					PlannedAfter    string `json:"planned_after"`
				}
				if json.Unmarshal(ev.Payload, &q) != nil {
					t.Fatal("invalid original Worker start")
				}
				if q.ToolName == "mcp_discover" || q.ToolName == b90MCPAlias() {
					if q.SideEffectClass != "process" || !q.MutationBarrier || q.PlannedPath != "" || q.PlannedAfter != "" {
						t.Fatal("opaque original MCP effects lost safety barrier")
					}
					opaque++
				}
			}
			if i == 2 && ev.Type == domain.EventOperationSucceeded {
				var q struct {
					ToolName string              `json:"tool_name"`
					Result   contract.ToolResult `json:"result"`
				}
				var data struct {
					Path, Content string
					Offset        int64
					TotalBytes    int64 `json:"total_bytes"`
				}
				if json.Unmarshal(ev.Payload, &q) != nil {
					t.Fatal("invalid original Review read")
				}
				if q.ToolName == "read_file" && q.Result.OK && !q.Result.Truncated && q.Result.SHA256 == goalMemorySHA(formalMCPBody) && json.Unmarshal(q.Result.Data, &data) == nil && data.Path == "result.txt" && data.Content == formalMCPBody && data.Offset == 0 && data.TotalBytes == int64(len(formalMCPBody)) {
					fullReads++
				}
			}
			if i == 1 && ev.Type == domain.EventOperationSucceeded {
				var q struct {
					ToolName string `json:"tool_name"`
					Result   contract.ToolResult
				}
				var execResult learnExecResult
				if json.Unmarshal(ev.Payload, &q) != nil || q.ToolName != "exec_command" || !q.Result.OK || json.Unmarshal(q.Result.Data, &execResult) != nil || execResult.ExitCode != 0 || execResult.Stdout != "LOCAL_FIXTURE_RESULT_VERIFIED\n" {
					t.Fatal("actual local Program evidence absent")
				}
				localProof++
			}
		}
		if models != row.models || i == 0 && opaque != 2 || i == 1 && localProof != 1 || i == 2 && fullReads != 1 {
			t.Fatal("role request/local witness count", i, models, localProof, opaque, fullReads)
		}
	}
	f.run(t, cli.ExitFailed, "task", "complete", id, "--revision", num(gate.Revision), "--run", string(report.ReviewRunID))
	f.run(t, cli.ExitFailed, "workflow", "approve", gate.Workflow.WorkflowID, "accept", "--seq", num(gate.Workflow.Sequence), "--reason", "attempted acceptance cannot override opaque process effects")
	unchanged := f.get(t, created.ID)
	if !reflect.DeepEqual(unchanged, gate) {
		t.Fatal("failed acceptance changed original Task/Workflow")
	}
	if _, _, e := svc.ReadAcceptedTaskCriterion(t.Context(), app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, created.ID, unchanged.Revision, formalMCPCriterion); e == nil {
		t.Fatal("blocked criterion falsely accepted")
	}
	if rpc.snapshot() != before {
		t.Fatal("local human acceptance touched MCP")
	}
	if got, e := os.ReadFile(filepath.Join(workspace, "result.txt")); e != nil || string(got) != formalMCPBody {
		t.Fatal("local artifact wrong", e)
	}
	t.Logf("ordinary formal MCP legacy_program=%t: original Worker=%s Program=%s Review=%s exact role configs, local fixture business=1 / Worker 5 Review 2 synthetic requests, 2 separate MCP asks and separate local patch/Program approval; independent Review complete local read but opaque process effects safely block workflow/task acceptance; no Program/Review MCP operation or real remote correctness claim", legacyProgram, workerRun, programRun, report.ReviewRunID)
}
