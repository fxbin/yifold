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
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b117Active = 5 * time.Second

// 每个用例新建完全独立的工作区/Run，真实 CLI 跨进程，模型仅本机 TLS 合成。
// 不重发 B116 已终态原操作，也不批准任何用户任务。
func TestB117ReviewedApprovalWaitE2E(t *testing.T) {
	for _, m := range []string{"legacy-wall-expires", "wait-cap-expires", "delayed-both-gates", "active-budget-not-refilled"} {
		t.Run(m, func(t *testing.T) { b117ApprovalWait(t, m) })
	}
}

func b117ApprovalWait(t *testing.T, mode string) {
	t.Helper()
	legacy := mode == "legacy-wall-expires"
	expired := mode == "wait-cap-expires"
	spent := mode == "active-budget-not-refilled"
	capSeconds := 30
	if legacy {
		capSeconds = 0
	}
	if expired {
		capSeconds = 1
	}
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	workspace, home, tmp := physical(), physical(), physical()
	state := filepath.Join(physical(), "private")
	if e := os.Mkdir(state, 0700); e != nil {
		t.Fatal(e)
	}
	for name, data := range map[string]string{"delta.sh": b115Before, "test_delta.sh": b115Check} {
		if e := os.WriteFile(filepath.Join(workspace, name), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	checkFiles := func(want string) {
		t.Helper()
		files, e := os.ReadDir(workspace)
		if e != nil || len(files) != 2 || files[0].Name() != "delta.sh" || files[1].Name() != "test_delta.sh" || !files[0].Type().IsRegular() || !files[1].Type().IsRegular() {
			t.Fatal("合成工作区出现额外文件", e)
		}
		for name, text := range map[string]string{"delta.sh": want, "test_delta.sh": b115Check} {
			b, e := os.ReadFile(filepath.Join(workspace, name))
			if e != nil || string(b) != text {
				t.Fatal("未授权文件变化", name, e)
			}
		}
	}
	for k, v := range map[string]string{"HOME": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_PROVIDER": "", "AGENT_PROFILE": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", b87KeyEnv: ""} {
		t.Setenv(k, v)
	}
	var mu sync.Mutex
	var calls []string
	var pc, wc, rc int
	count := func(want ...string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if !reflect.DeepEqual(calls, want) {
			t.Fatal("物理模型请求次数不符", calls, want)
		}
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reject := func(msg string) { t.Error(msg); w.WriteHeader(400) }
		var req b87BuilderWire
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req) != nil || req.Model != b87Model || len(req.Messages) == 0 {
			reject("非法模型请求")
			return
		}
		var names []string
		for _, x := range req.Tools {
			names = append(names, x.Function.Name)
		}
		slices.Sort(names)
		last := req.Messages[len(req.Messages)-1]
		if slices.Equal(names, []string{"contract_probe"}) {
			pc++
			calls = append(calls, fmt.Sprintf("probe:%d", pc))
			if pc == 1 && last.Role == "user" {
				b87Stream(w, &ports.ToolCall{ID: "b117-probe", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}, "")
			} else if pc == 2 && last.Role == "tool" && last.Content == `{"value":7}` {
				b87Stream(w, nil, "ok")
			} else {
				reject("非法准入重放")
			}
			return
		}
		review := false
		goal := false
		for _, m := range req.Messages {
			review = review || strings.Contains(m.Content, "冻结验证上下文：\n")
			goal = goal || m.Role == "user" && strings.Contains(m.Content, b115Goal)
		}
		readActual := func(want string) bool {
			var tr contract.ToolResult
			var body struct {
				Path, Content string
				Offset        int64
				TotalBytes    int64 `json:"total_bytes"`
			}
			return last.Role == "tool" && json.Unmarshal([]byte(last.Content), &tr) == nil && tr.OK && !tr.Truncated && tr.SHA256 == b91SHA(want) && tr.Bytes == int64(len(want)) && json.Unmarshal(tr.Data, &body) == nil && body.Path == "delta.sh" && body.Content == want && body.Offset == 0 && body.TotalBytes == int64(len(want))
		}
		if review {
			rc++
			calls = append(calls, fmt.Sprintf("review:%d", rc))
			if mode != "delayed-both-gates" || !slices.Equal(names, []string{"list_files", "read_file", "search_text"}) {
				reject("非预期 Review 或工具面扩大")
				return
			}
			if rc == 1 && last.Role == "user" {
				b87Stream(w, &ports.ToolCall{ID: "b117-review-read", Name: "read_file", Arguments: json.RawMessage(`{"path":"delta.sh"}`)}, "")
			} else if rc == 2 && readActual(b115After) {
				b87Stream(w, nil, `{"findings":[]}`)
			} else {
				reject("独立 Review 未真实读取文件")
			}
			return
		}
		if !goal || !slices.Equal(names, []string{"apply_patch", "list_files", "read_file", "search_text"}) {
			reject("未使用原受限 Worker")
			return
		}
		wc++
		calls = append(calls, fmt.Sprintf("worker:%d", wc))
		switch wc {
		case 1:
			if spent {
				time.Sleep(3 * time.Second)
			}
			b87Stream(w, &ports.ToolCall{ID: "b117-read", Name: "read_file", Arguments: json.RawMessage(`{"path":"delta.sh"}`)}, "")
		case 2:
			if !readActual(b115Before) {
				reject("Worker 未真实读取原文件")
				return
			}
			patch, _ := json.Marshal(map[string]any{"path": "delta.sh", "mode": "update", "expected_sha256": b91SHA(b115Before), "replacements": []map[string]string{{"old": "$1 + $2", "new": "$1 - $2"}}})
			b87Stream(w, &ports.ToolCall{ID: "b117-patch", Name: "apply_patch", Arguments: patch}, "")
		case 3:
			if legacy || expired {
				reject("过期审批不应发出新模型请求")
				return
			}
			var tr contract.ToolResult
			var patch struct {
				Path   string
				Before string `json:"before_hash"`
				After  string `json:"after_hash"`
			}
			if last.Role != "tool" || json.Unmarshal([]byte(last.Content), &tr) != nil || !tr.OK || tr.SHA256 != b91SHA(b115After) || json.Unmarshal(tr.Data, &patch) != nil || patch.Path != "delta.sh" || patch.Before != b91SHA(b115Before) || patch.After != b91SHA(b115After) {
				reject("非确切原补丁回执")
				return
			}
			if spent {
				// 每个处理段本身短于五秒，但两段累计超过原五秒预算。
				select {
				case <-r.Context().Done():
					return
				case <-time.After(3 * time.Second):
				}
			}
			b87Stream(w, nil, "确切文件修改完成，等待独立固定程序。")
		default:
			reject("重复模型调用")
		}
	}))
	defer server.Close()
	cert := filepath.Join(tmp, "cert.pem")
	if e := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b117-local\n  presets:\n    b117-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 10s\nbudget:\n  max_turns: 8\n  max_input_tokens: 24000\n  max_output_tokens: 4000\n  max_wall_time: 5s\npolicy:\n  write: ask\n  exec: ask\n  protected_paths: [test_delta.sh]\n  env_allowlist: []\nverification:\n  auto_after_patch: false\n  commands:\n    - id: delta-test\n      argv: [/bin/sh, test_delta.sh]\n      cwd: .\n      timeout: 10s\n      max_output_bytes: 8192\n", server.URL, b87Model, b87KeyEnv)
	if e := os.WriteFile(cfgPath, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	factory, e := b87BuilderProvider(server.URL, cert)
	if e != nil {
		t.Fatal(e)
	}
	svc := app.Service{NewProvider: factory}
	ctx := t.Context()
	probe, e := svc.CheckProvider(ctx, app.CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if e != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK || !probe.UsageStreamed {
		t.Fatal("独立合成准入失败", e)
	}
	if _, e = svc.ConfirmProviderAdmission(ctx, app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "B117 synthetic only"}); e != nil {
		t.Fatal(e)
	}
	binary, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	invoke := func(args ...string) (int, []byte, string) {
		t.Helper()
		call, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		params := append(append([]string{}, args...), "--workspace", workspace, "--state-dir", state, "--config", cfgPath, "--json")
		cmd := exec.CommandContext(call, binary, append([]string{"-test.run=^TestB87DynamicBuilderCLIChild$", "--"}, params...)...)
		cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TMPDIR=" + tmp, "YIFOLD_B87_CHILD=1", "YIFOLD_B87_ENDPOINT=" + server.URL, "YIFOLD_B87_CA=" + cert}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, e := cmd.Output()
		exit := 0
		if e != nil {
			if xe, ok := e.(*exec.ExitError); ok {
				exit = xe.ExitCode()
			} else {
				t.Fatal(e)
			}
		}
		return exit, raw, stderr.String()
	}
	run := func(want int, args ...string) []byte {
		t.Helper()
		n, raw, err := invoke(args...)
		if n != want {
			t.Fatalf("CLI %v exit=%d want=%d stderr=%s raw=%s", args[:2], n, want, err, raw)
		}
		return raw
	}
	created := twoRoundJSON[app.Task](t, run(0, "task", "create", b115Goal, "--accept", "保持固定验证器字节不变且四个差值检查通过", "--criterion-id", "delta", "--check", "delta-test"))
	id := string(created.ID)
	num := func(n uint64) string { return strconv.FormatUint(n, 10) }
	get := func() app.TaskView { return twoRoundJSON[app.TaskView](t, run(0, "task", "get", id)) }
	options := []string{"--worker-profile", "file-edit-only"}
	basePlanArgs := []string{"task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"}
	old := twoRoundJSON[app.TaskPlan](t, run(0, append(append([]string{}, basePlanArgs...), options...)...))
	plan := old
	if !legacy {
		options = append(options, "--approval-wait-seconds", strconv.Itoa(capSeconds))
		plan = twoRoundJSON[app.TaskPlan](t, run(0, append(basePlanArgs, options...)...))
		if plan.Digest == old.Digest || plan.Definition.ApprovalWaitSeconds != uint64(capSeconds) {
			t.Fatal("审批等待额度未绑定原定义摘要")
		}
	}
	saved := twoRoundJSON[app.WorkflowDefinition](t, run(0, append([]string{"task", "save-plan", id, "--task-revision", num(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"}, options...)...))
	if !reflect.DeepEqual(saved, plan.Definition) {
		t.Fatal("保存篡改原审阅定义")
	}
	anchor := []string{id, "--task-revision", num(created.Revision), "--definition-revision", num(saved.Revision), "--plan-digest", plan.Digest}
	admission := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, run(0, append([]string{"task", "plan-admission"}, anchor...)...))
	if admission.ApprovalWaitSeconds != uint64(capSeconds) || admission.MaxModelRequests != 5 || admission.ConfigFingerprint != cfg.Fingerprint() {
		t.Fatal("冷读准入不是原冻结范围")
	}
	anchor = append(anchor, "--config-fingerprint", admission.ConfigFingerprint)
	run(0, append([]string{"task", "prepare-reviewed-plan"}, anchor...)...)
	prepared := get()
	if prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.Completion != nil {
		t.Fatal("准备阶段越权执行")
	}
	count("probe:1", "probe:2")
	run(cli.ExitApproval, append([]string{"task", "run-reviewed-plan"}, anchor...)...)
	pending := get()
	inspect := func(rid domain.RunID) app.InspectResult {
		t.Helper()
		x, e := svc.Inspect(ctx, workspace, state, cfg, rid, true)
		if e != nil {
			t.Fatal(e)
		}
		return x
	}
	pendingAsk := func(v app.TaskView, index int) (domain.Event, app.InspectResult) {
		t.Helper()
		w := v.Workflow
		if w == nil || w.PendingApproval == nil || w.ResumeIndex != index || w.WorkflowID != prepared.WorkflowBinding.WorkflowID || len(w.Steps[index].Attempts) != 1 || w.Steps[index].RunID != w.PendingApproval.RunID || v.Completion != nil {
			t.Fatal("未保留原独立 Run Ask")
		}
		in := inspect(w.PendingApproval.RunID)
		if in.Projection.PendingApproval == nil || in.Projection.PendingApproval.Fingerprint != w.PendingApproval.Fingerprint || in.Projection.PendingApproval.OperationID != w.PendingApproval.OperationID {
			t.Fatal("原审批冷读身份不符")
		}
		var ask domain.Event
		for _, ev := range in.Events {
			if ev.OperationID == nil || *ev.OperationID != w.PendingApproval.OperationID {
				continue
			}
			switch ev.Type {
			case domain.EventApprovalRequested:
				if ask.Seq != 0 {
					t.Fatal("同一操作重复 Ask")
				}
				ask = ev
			case domain.EventOperationStarted, domain.EventApprovalGranted:
				t.Fatal("审批前已执行")
			}
		}
		if ask.Seq == 0 {
			t.Fatal("未发现原持久 Ask")
		}
		return ask, in
	}
	ask, wi := pendingAsk(pending, 0)
	workerID := wi.Projection.ID
	checkFiles(b115Before)
	count("probe:1", "probe:2", "worker:1", "worker:2")
	approve := func(v app.TaskView) []string {
		w := v.Workflow
		p := w.PendingApproval
		return []string{"workflow", "approve", w.WorkflowID, w.Steps[w.ResumeIndex].ID, "--seq", num(w.Sequence), "--reason", "explicit isolated synthetic B117 approval", "--run", string(p.RunID), "--operation", string(p.OperationID), "--fingerprint", p.Fingerprint}
	}
	waitPast := func(target time.Time) {
		if d := time.Until(target.Add(250 * time.Millisecond)); d > 0 {
			time.Sleep(d)
		}
		if !time.Now().After(target) {
			t.Fatal("未跨过指定真实时间边界")
		}
	}
	if expired {
		waitPast(ask.OccurredAt.Add(time.Second))
	} else {
		waitPast(wi.Events[0].OccurredAt.Add(b117Active))
	}
	if legacy || expired {
		// 旧入口以 Workflow 已收尾且无内部错误返回 0；它不是审批成功。显式等待上限则返回 4 并保留原 Ask。
		code, _, err := invoke(approve(pending)...)
		want := cli.ExitFailed
		if legacy {
			want = cli.ExitOK
		}
		if code != want {
			t.Fatal("过期审批返回码变化", code, want, err)
		}
		observed := inspect(workerID)
		checkFiles(b115Before)
		for _, ev := range observed.Events {
			if ev.Seq <= ask.Seq {
				continue
			}
			switch ev.Type {
			case domain.EventApprovalGranted, domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventModelRequestStarted:
				t.Fatal("过期审批产生副作用或新模型请求", ev.Type)
			}
		}
		now := get()
		if legacy {
			var denied, failed int
			for _, ev := range observed.Events {
				if ev.Type == domain.EventApprovalDenied && ev.OperationID != nil && ask.OperationID != nil && *ev.OperationID == *ask.OperationID {
					var q struct {
						Actor     string
						StopCause string `json:"stop_cause"`
					}
					if json.Unmarshal(ev.Payload, &q) != nil || q.Actor != "system" || q.StopCause != "budget_exhausted" {
						t.Fatal("旧墙钟未由系统拒绝原审批")
					}
					denied++
				}
				if ev.Type == domain.EventRunFailed && strings.Contains(string(ev.Payload), "wall_time") {
					failed++
				}
			}
			if denied != 1 || failed != 1 || observed.Projection.State != domain.RunFailed || now.Workflow == nil || !now.Workflow.Finished || now.Workflow.FinishState != "failed" {
				t.Fatal("旧墙钟到期未保留失败终态", denied, failed)
			}
		} else if now.Workflow == nil || !reflect.DeepEqual(observed.Events, wi.Events) || !reflect.DeepEqual(now.Workflow.PendingApproval, pending.Workflow.PendingApproval) || now.Workflow.Sequence != pending.Workflow.Sequence {
			t.Fatal("超等待上限应保留原 Ask 及 Run 事件")
		}
		if now.Workflow == nil || now.Workflow.Steps[0].RunID != workerID || now.Workflow.Steps[1].RunID != "" || now.Workflow.Steps[2].RunID != "" || now.Completion != nil {
			t.Fatal("过期重新派发或推进任务")
		}
		runs, e := svc.ListRuns(ctx, workspace, state, cfg)
		if e != nil || len(runs) != 1 {
			t.Fatal("过期产生额外 Run", e)
		}
		count("probe:1", "probe:2", "worker:1", "worker:2")
		t.Logf("真实等待边界 %s：exit=%d，原 Run %s，审批无启动/授权/修改，后续 Program/Review 未开始", mode, code, workerID)
		return
	}
	// 不匹配的原指纹不能消耗或扩大任何等待额度。
	wrong := approve(pending)
	wrong[len(wrong)-1] = "sha256:" + strings.Repeat("0", 64)
	run(cli.ExitFailed, wrong...)
	same := inspect(workerID)
	if !reflect.DeepEqual(same.Events, wi.Events) || !reflect.DeepEqual(get().Workflow.PendingApproval, pending.Workflow.PendingApproval) {
		t.Fatal("错误审批修改原事件或等待额度")
	}
	checkFiles(b115Before)
	count("probe:1", "probe:2", "worker:1", "worker:2")
	credit := func(r app.InspectResult, ask domain.Event) {
		t.Helper()
		var found int
		for _, ev := range r.Events {
			if ev.Type != domain.EventApprovalGranted || ev.OperationID == nil || ask.OperationID == nil || *ev.OperationID != *ask.OperationID {
				continue
			}
			var p struct {
				Credit *struct {
					AskSequence uint64    `json:"ask_sequence"`
					AskHash     string    `json:"ask_event_hash"`
					CutoffAt    time.Time `json:"cutoff_at"`
				} `json:"approval_wait_credit_v1"`
			}
			if json.Unmarshal(ev.Payload, &p) != nil || p.Credit == nil || p.Credit.AskSequence != ask.Seq || p.Credit.AskHash != ask.EventHash || !p.Credit.CutoffAt.After(ask.OccurredAt) || p.Credit.CutoffAt.After(ev.OccurredAt) || p.Credit.CutoffAt.Sub(ask.OccurredAt) > time.Duration(capSeconds)*time.Second {
				t.Fatalf("等待抵扣未绑定原 Ask 和有界 UTC 截止: %s", ev.Payload)
			}
			found++
		}
		if found != 1 {
			t.Fatal("缺少或重复原等待抵扣", found)
		}
		starts := 0
		for _, ev := range r.Events {
			if ev.Type == domain.EventOperationStarted && ev.OperationID != nil && ask.OperationID != nil && *ev.OperationID == *ask.OperationID {
				starts++
			}
		}
		if starts != 1 {
			t.Fatal("等待抵扣后原批准操作不是恰好一次", starts)
		}
	}
	if spent {
		// 原已用活动时间不被等待抵扣重置；允许原 patch 一次，但续接模型累计耗尽。
		code, _, err := invoke(approve(pending)...)
		if code != cli.ExitOK {
			t.Fatal("已收尾 Workflow 的旧返回码变化", code, err)
		}
		after := inspect(workerID)
		credit(after, ask)
		checkFiles(b115After)
		failed := false
		starts := 0
		for _, ev := range after.Events {
			if ev.Type == domain.EventRunFailed && strings.Contains(string(ev.Payload), "wall_time") {
				failed = true
			}
			if ev.Type == domain.EventOperationStarted && ev.OperationID != nil && ask.OperationID != nil && *ev.OperationID == *ask.OperationID {
				starts++
			}
		}
		v := get()
		if !failed || starts != 1 || after.Projection.State != domain.RunFailed || v.Workflow == nil || !v.Workflow.Finished || v.Workflow.FinishState != "failed" || v.Workflow.Steps[1].RunID != "" || v.Workflow.Steps[2].RunID != "" || v.Completion != nil {
			t.Fatal("未保留实际活动预算耗尽边界", failed, starts)
		}
		count("probe:1", "probe:2", "worker:1", "worker:2", "worker:3")
		t.Logf("前后两段真实活动各约3s，原5s活动预算不充值；原 Run %s 单次 patch 后墙钟耗尽，无 Program/Review", workerID)
		return
	}
	run(cli.ExitApproval, approve(pending)...)
	program := get()
	programAsk, pi := pendingAsk(program, 1)
	programID := pi.Projection.ID
	if program.Workflow.Steps[0].RunID != workerID {
		t.Fatal("Worker 重派")
	}
	credit(inspect(workerID), ask)
	checkFiles(b115After)
	count("probe:1", "probe:2", "worker:1", "worker:2", "worker:3")
	waitPast(pi.Events[0].OccurredAt.Add(b117Active))
	checkFiles(b115After)
	run(0, approve(program)...)
	gate := get()
	w := gate.Workflow
	if w == nil || w.Phase != "waiting_human" || w.Finished || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed || w.Verification.WorkerRunID != workerID || w.Verification.ProgramRunID != programID || gate.State != task.Active || gate.Completion != nil || w.WorkflowID != pending.Workflow.WorkflowID {
		t.Fatal("原延迟双审批未停在独立人工验收")
	}
	checkFiles(b115After)
	count("probe:1", "probe:2", "worker:1", "worker:2", "worker:3", "review:1", "review:2")
	results, e := svc.ListRuns(ctx, workspace, state, cfg)
	if e != nil || len(results) != 3 {
		t.Fatal("延时恢复重新派发 Run", e)
	}
	seen := map[domain.RunID]bool{}
	for i, rid := range []domain.RunID{workerID, programID, w.Verification.ReviewRunID} {
		if rid == "" || seen[rid] || w.Steps[i].RunID != rid || len(w.Steps[i].Attempts) != 1 {
			t.Fatal("重复/替换原阶段 Run")
		}
		seen[rid] = true
		in := inspect(rid)
		if in.Projection.State != domain.RunCompleted {
			t.Fatal("原阶段未完成", rid)
		}
		if i == 1 {
			credit(in, programAsk)
			proposed, starts, success, finish := 0, 0, 0, 0
			for _, ev := range in.Events {
				switch ev.Type {
				case domain.EventModelRequestStarted:
					t.Fatal("固定 Program 发出模型请求")
				case domain.EventVerificationCommandProposed:
					var p struct{ Arguments contract.ExecArguments }
					if json.Unmarshal(ev.Payload, &p) != nil || !slices.Equal(p.Arguments.Argv, []string{"/bin/sh", "test_delta.sh"}) || p.Arguments.CWD != "." || len(p.Arguments.Env) != 0 || len(p.Arguments.EnvRefs) != 0 {
						t.Fatal("固定 Program 非原命令")
					}
					proposed++
				case domain.EventOperationStarted:
					starts++
				case domain.EventOperationSucceeded:
					success++
				case domain.EventVerificationFinished:
					var q domain.VerificationFinishedPayload
					if json.Unmarshal(ev.Payload, &q) != nil || !q.OK {
						t.Fatal("固定 Program 实际未通过")
					}
					finish++
				}
			}
			if proposed != 1 || starts != 1 || success != 1 || finish != 1 || !in.Projection.VerificationSucceeded || in.Projection.LastMutationSeq != 0 {
				t.Fatal("固定 Program 非恰好一次")
			}
		}
	}
	t.Logf("真实双门各等待超出旧5s cutoff，分别抵扣原 Ask，Worker %s、Program %s、Review %s，未完成 Task", workerID, programID, w.Verification.ReviewRunID)
}
