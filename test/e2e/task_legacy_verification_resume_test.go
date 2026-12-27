//go:build e2e

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestLegacyClosedVerificationDoesNotRedispatch(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("真实进程退出核对需要 Unix")
	}
	if err := exec.Command("/usr/bin/git", "--no-lazy-fetch", "--version").Run(); err != nil {
		t.Skip("需支持禁止延迟抓取的系统 Git")
	}
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	workspace, state, cache, control := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	release := filepath.Join(control, "release")
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })
	check := buildBinary(t, "yifold-reconcile-check", "", reconcileCheckSource)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	endpoint, calls := firstPassDeliveryProvider(t)
	configuration := baseSignalConfig(endpoint) +
		"\npolicy:\n  write: ask\n  exec: allow\n  env_allowlist: [PATH, GOCACHE, GOENV, GOPROXY, GOSUMDB, GOTOOLCHAIN, CGO_ENABLED]\nverification:\n  commands:\n"
	for _, mode := range []string{"primary", "secondary"} {
		configuration += fmt.Sprintf("    - id: %s\n      argv: [%q, %q, %q, %q]\n      env:\n        GOCACHE: %q\n        GOENV: 'off'\n        GOPROXY: 'off'\n        GOSUMDB: 'off'\n        GOTOOLCHAIN: local\n        CGO_ENABLED: '0'\n", mode, check, mode, control, goBinary, cache)
	}
	for path, body := range map[string]string{
		filepath.Join(workspace, "go.mod"): "module example.test/reconcile\n\ngo 1.24\n",
		filepath.Join(workspace, "double_test.go"): `package example
import "testing"
func TestDouble(t *testing.T) {
	if Double(3)!=6 {t.Fatal("wrong positive result")}
}
func TestDoubleBoundaries(t *testing.T) {
	if Double(0)!=0 || Double(-7)!=-14 {t.Fatal("wrong zero or negative result")}
}
`,
		configPath: configuration,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("/usr/bin/git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=local@example.invalid", "-c", "core.hooksPath=/dev/null"}, args...)...)
		cmd.Dir = workspace
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL="}
		result, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("隔离 Git %s: %v: %s", args[0], err, result)
		}
		return strings.TrimSpace(string(result))
	}
	git("init", "-q", "-b", "main")
	git("add", "go.mod", "double_test.go")
	git("commit", "-qm", "固定验收源")
	fixture := taskCLI{buildYiFoldBinary(t), workspace, state, configPath}

	var created app.TaskView
	if err := json.Unmarshal(fixture.run(t, cli.ExitApproval, "task", "create", "实现 Double 的正零负输入", "--accept", "两项固定 Go 验证", "--check", "primary,secondary", "--criterion-id", "behavior", "--autonomous", "--rework-attempts", "0"), &created); err != nil || created.ID == "" {
		t.Fatalf("任务未持久化: %v", err)
	}
	before := fixture.get(t, created.ID)
	b := before.Workflow
	if b == nil || b.PendingApproval == nil {
		t.Fatal("首次写入必须等待精确原工具审批")
	}
	if _, err := os.Stat(filepath.Join(workspace, "double.go")); !os.IsNotExist(err) {
		t.Fatal("批准前不应写入")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	approval := b.PendingApproval
	command := fixture.command(ctx, "workflow", "approve", b.WorkflowID, b.Steps[b.ResumeIndex].ID,
		"--seq", strconv.FormatUint(b.Sequence, 10), "--reason", "仅批准此隔离写入",
		"--run", string(approval.RunID), "--operation", string(approval.OperationID), "--fingerprint", approval.Fingerprint)
	var interruptedStderr bytes.Buffer
	command.Stderr = &interruptedStderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if command.ProcessState == nil {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()
	primaryReceiptPath := filepath.Join(control, "primary.receipt")
	waitForFile(t, primaryReceiptPath, "真实 Go 主检查已完成并持久化独立收据")
	receipt, receiptSHA := readReconcileCheckReceipt(t, primaryReceiptPath, "primary")
	pendingView := fixture.get(t, created.ID)
	pending := pendingView.Workflow
	if pending == nil || pending.PendingReconcile == nil || pending.ResumeIndex != 1 ||
		len(pending.Steps[0].Attempts) != 1 || len(pending.Steps[1].Attempts) != 1 || len(pending.Steps[2].Attempts) != 0 {
		t.Fatal("没有原已启动但未结算的固定程序验证")
	}
	r := pending.PendingReconcile
	if r.SideEffectClass != "process" || r.ToolName != "exec_command" || r.RunID != pending.Steps[1].Attempts[0].RunID {
		t.Fatalf("对账未绑定原程序 Run: %+v", r)
	}
	if reconcileDispatchCount(t, filepath.Join(control, "primary.dispatch")) != 1 ||
		reconcileDispatchCount(t, filepath.Join(control, "secondary.dispatch")) != 0 {
		t.Fatal("进程丢失前实际主检查必须一次，后续检查未发")
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err == nil {
		t.Fatal("旧 CLI 未发生真实进程丢失")
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	exited := filepath.Join(control, "primary.exited")
	waitForFile(t, exited, "原程序收尾退出")
	if raw, err := os.ReadFile(exited); err != nil || string(raw) != strconv.Itoa(receipt.PID) {
		t.Fatalf("原程序退出记录身份不符: %q, %v", raw, err)
	}
	waitReconcileChildExited(t, receipt.PID)
	if _, afterSHA := readReconcileCheckReceipt(t, primaryReceiptPath, "primary"); afterSHA != receiptSHA {
		t.Fatal("原持久程序收据发生漂移")
	}
	cold := fixture.get(t, created.ID)
	if cold.Workflow == nil || cold.Workflow.PendingReconcile == nil ||
		cold.Workflow.PendingReconcile.OperationID != r.OperationID || cold.Workflow.Sequence != pending.Sequence {
		t.Fatal("原已执行操作未在新 CLI 保持同一待对账身份")
	}

	// 本案真实执行、真实父进程退出及真实外部收据沿用上一批夹具。
	// 仅在测试隔离 Journal 上追加旧版 3a40fe8 的合法事件后缀；不运行
	// 旧二进制制造记录、不伪造原程序执行、也不修改生产数据。
	var old app.InspectResult
	inspect := func() app.InspectResult {
		t.Helper()
		cmd := exec.CommandContext(ctx, fixture.binary, "inspect", "--workspace", fixture.workspace,
			"--state-dir", fixture.state, "--config", fixture.config, "--events", "--json", string(r.RunID))
		cmd.Env = append(os.Environ(), "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("真实 inspect 原Run: %v", err)
		}
		var result app.InspectResult
		if err := json.Unmarshal(output, &result); err != nil || result.Projection.ID != r.RunID {
			t.Fatalf("原Run的读取不匹配: %v", err)
		}
		return result
	}
	old = inspect()
	var originalVerification, observation string
	var originalTurn domain.TurnID
	for _, event := range old.Events {
		if event.Type == domain.EventVerificationStarted {
			var payload struct {
				ID          string `json:"verification_id"`
				Observation string `json:"workspace_observation"`
			}
			if originalVerification != "" || event.TurnID == nil || json.Unmarshal(event.Payload, &payload) != nil || payload.ID == "" || payload.Observation == "" {
				t.Fatal("冻结验证轮次/观察值异常")
			}
			originalVerification, originalTurn, observation = payload.ID, *event.TurnID, payload.Observation
		}
	}
	if originalVerification == "" || old.Projection.PendingOperation == nil || old.Projection.PendingOperation.ID != r.OperationID ||
		old.Projection.CurrentTurn == nil || *old.Projection.CurrentTurn != originalTurn {
		t.Fatal("原真实程序待对账状态异常")
	}
	// 执行完成后文件未变化，已冻结的真实观察值仍是同一工作区事实。
	// 使用普通 SQLite adapter、公开状态机写入校验，非直接修改 SQL。
	projection, err := domain.Replay(old.Events)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := journalsqlite.Open(filepath.Join(state, "workspaces", projection.WorkspaceHash, "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	appendLegacy := func(typ domain.EventType, payload any) {
		t.Helper()
		draft := domain.EventDraft{RunID: r.RunID, WorkspaceHash: projection.WorkspaceHash, Type: typ, TurnID: &originalTurn, OperationID: &r.OperationID, Payload: contract.MustEncodeRedactedJSON(payload)}
		if err := projection.ValidateDraft(draft); err != nil {
			t.Fatalf("旧版后缀 %s 不可回放: %v", typ, err)
		}
		event, err := journal.Append(ctx, projection.LastSeq, draft)
		if err != nil {
			t.Fatal(err)
		}
		if err := projection.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	note := "人工核对真实旧程序已退出和独立Go收据"
	appendLegacy(domain.EventOperationReconciled, struct {
		Verdict              string `json:"verdict"`
		Actor                string `json:"actor"`
		Note                 string `json:"note"`
		Evidence             string `json:"evidence"`
		WorkspaceObservation string `json:"workspace_observation"`
	}{"applied_success", "human", note, receiptSHA, observation})
	appendLegacy(domain.EventToolResultAppended, contract.ToolResult{OK: true, Code: "reconciled_applied_success", Preview: note})
	appendLegacy(domain.EventTurnClosed, domain.TurnClosedPayload{Outcome: "continue"})
	if projection.State != domain.RunRunning || projection.CurrentTurn != nil || projection.PendingOperation != nil {
		t.Fatal("未形成旧版已对账但关闭原验证轮次的中间状态")
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	frozen := inspect()
	if len(frozen.Events) != len(old.Events)+3 {
		t.Fatal("旧版中间状态包含未授权的额外事件")
	}
	t.Logf("真实旧程序已完成、PID已退出；隔离复制旧版事件后缀: run=%s verification=%s turn=%s seq=%d receipt=%s", r.RunID, originalVerification, originalTurn, frozen.Projection.LastSeq, receiptSHA)
	runCLI := func(args ...string) (int, string) {
		t.Helper()
		cmd := fixture.command(ctx, args...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		_, err := cmd.Output()
		if err == nil {
			return 0, stderr.String()
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return exit.ExitCode(), stderr.String()
	}
	verifyNoDispatch := func(label string, expectedExtra int) {
		t.Helper()
		primary, secondary := reconcileDispatchCount(t, filepath.Join(control, "primary.dispatch")), reconcileDispatchCount(t, filepath.Join(control, "secondary.dispatch"))
		worker, review := calls()
		after := inspect()
		var start, proposal, finish, success int
		for _, event := range after.Events {
			switch event.Type {
			case domain.EventVerificationStarted:
				start++
			case domain.EventVerificationCommandProposed:
				proposal++
			case domain.EventVerificationFinished:
				finish++
			case domain.EventOperationSucceeded:
				if event.OperationID != nil && *event.OperationID == r.OperationID {
					success++
				}
			}
		}
		t.Logf("%s: primary=%d secondary=%d worker=%d review=%d starts=%d proposals=%d finished=%d original_direct_success=%d", label, primary, secondary, worker, review, start, proposal, finish, success)
		if primary != 1 || secondary != 0 || worker != 2 || review != 0 || start != 1 || proposal != 1 || finish != 0 || success != 0 {
			t.Fatal("历史原验证已关闭，禁止重派或冒充原程序成功")
		}
		if len(after.Events) != len(frozen.Events)+expectedExtra || after.Projection.LastSeq != frozen.Projection.LastSeq+uint64(expectedExtra) {
			t.Fatalf("原历史长度/head变化: %d / %d，期望仅追加 %d", len(after.Events), after.Projection.LastSeq, expectedExtra)
		}
		for i, event := range frozen.Events {
			if after.Events[i].EventHash != event.EventHash {
				t.Fatal("旧事件前缀变化")
			}
		}
		if _, afterSHA := readReconcileCheckReceipt(t, primaryReceiptPath, "primary"); afterSHA != receiptSHA {
			t.Fatal("独立收据变化")
		}
	}
	code, message := runCLI("resume", string(r.RunID))
	t.Logf("原Run明确恢复 exit=%d: %s", code, message)
	verifyNoDispatch("原Run恢复", 0)
	if code != cli.ExitFailed || !strings.Contains(message, "legacy verification") {
		t.Fatal("未明确阻断历史不完整验证")
	}
	code, message = runCLI("task", "continue", string(created.ID))
	t.Logf("原Task续跑 exit=%d: %s", code, message)
	verifyNoDispatch("原Task续跑", 0)
	if code != cli.ExitFailed || !strings.Contains(message, "legacy verification") {
		t.Fatal("原Task未明确阻断历史不完整验证")
	}
	task := fixture.get(t, created.ID)
	if task.State != "active" || task.Completion != nil || task.Workflow == nil || task.Workflow.Verification != nil && task.Workflow.Verification.Evaluation.Verdict == contract.VerdictPassed {
		t.Fatal("原Task不能产生验收或可信通过")
	}
	code, message = runCLI("resume", string(r.RunID), "--abort-run", "--reason", "人工确认原程序已退出，终止历史不完整验证")
	t.Logf("原Run明确中止 exit=%d: %s", code, message)
	verifyNoDispatch("原Run明确中止", 1)
	afterAbort := inspect()
	// CLI abort returns ExitFailed to express the original run did not complete.
	if code != cli.ExitFailed || afterAbort.Projection.State != domain.RunFailed || afterAbort.Events[len(afterAbort.Events)-1].Type != domain.EventRunFailed {
		t.Fatalf("明确中止未到达终态: %s", afterAbort.Projection.State)
	}
}
