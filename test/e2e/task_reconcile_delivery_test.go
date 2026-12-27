//go:build e2e

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// 夹具真实运行不同 Go 测试。首次程序结果已在工作区外持久保存后才等待
// 旧 CLI 退出；重复派发仍独立记录，但拒绝再次执行既有程序。
const reconcileCheckSource = `package main
import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)
func publish(path string, payload []byte) {
	tmp:=fmt.Sprintf("%s.%d",path,os.Getpid())
	f,e:=os.OpenFile(tmp,os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600);if e!=nil{panic(e)}
	if _,e=f.Write(payload);e!=nil{panic(e)};if e=f.Sync();e!=nil{panic(e)};if e=f.Close();e!=nil{panic(e)}
	if e=os.Rename(tmp,path);e!=nil{panic(e)}
	d,e:=os.Open(filepath.Dir(path));if e!=nil{panic(e)};if e=d.Sync();e!=nil{panic(e)};if e=d.Close();e!=nil{panic(e)}
}
func main(){
	mode,root,goexe:=os.Args[1],os.Args[2],os.Args[3]
	dispatch:=filepath.Join(root,mode+".dispatch")
	f,e:=os.OpenFile(dispatch,os.O_CREATE|os.O_WRONLY|os.O_APPEND,0600);if e!=nil{panic(e)}
	if _,e=fmt.Fprintln(f,os.Getpid());e!=nil{panic(e)};if e=f.Sync();e!=nil{panic(e)};if e=f.Close();e!=nil{panic(e)}
	seen,e:=os.ReadFile(dispatch);if e!=nil{panic(e)}
	if strings.Count(string(seen),"\n")!=1{os.Exit(23)}
	test:="^TestDouble$";if mode=="secondary"{test="^TestDoubleBoundaries$"}
	args:=[]string{"test","./...","-run",test,"-count=1"}
	cmd:=exec.Command(goexe,args...)
	output,e:=cmd.CombinedOutput()
	fmt.Print(string(output))
	if e!=nil{fmt.Fprintln(os.Stderr,e);os.Exit(24)}
	content,e:=os.ReadFile("double.go");if e!=nil{panic(e)}
	receipt:=map[string]any{"mode":mode,"pid":os.Getpid(),"args":args,"exit_code":0,"output":string(output),"source_sha":fmt.Sprintf("sha256:%x",sha256.Sum256(content))}
	raw,e:=json.Marshal(receipt);if e!=nil{panic(e)}
	publish(filepath.Join(root,mode+".receipt"),raw)
	if mode=="primary"{
		deadline:=time.Now().Add(35*time.Second)
		for time.Now().Before(deadline){
			if _,e:=os.Stat(filepath.Join(root,"release"));e==nil{publish(filepath.Join(root,"primary.exited"),[]byte(fmt.Sprint(os.Getpid())));return}
			time.Sleep(15*time.Millisecond)
		}
		os.Exit(25)
	}
}
`

type reconcileCheckReceipt struct {
	Mode      string   `json:"mode"`
	PID       int      `json:"pid"`
	Args      []string `json:"args"`
	ExitCode  int      `json:"exit_code"`
	Output    string   `json:"output"`
	SourceSHA string   `json:"source_sha"`
}

func readReconcileCheckReceipt(t *testing.T, path, mode string) (reconcileCheckReceipt, string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var receipt reconcileCheckReceipt
	test := "^TestDouble$"
	if mode == "secondary" {
		test = "^TestDoubleBoundaries$"
	}
	want := []string{"test", "./...", "-run", test, "-count=1"}
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.Mode != mode || receipt.PID <= 1 ||
		receipt.ExitCode != 0 || strings.Join(receipt.Args, "\x00") != strings.Join(want, "\x00") ||
		!strings.Contains(receipt.Output, "ok") || receipt.SourceSHA != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(fixedDouble))) {
		t.Fatalf("实际程序收据不匹配冻结测试或源码: %+v, %v", receipt, err)
	}
	return receipt, fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}

func reconcileDispatchCount(t *testing.T, path string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(raw), "\n")
}

func waitReconcileChildExited(t *testing.T, pid int) {
	t.Helper()
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := process.Signal(syscall.Signal(0)); errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return
		}
		// 某些 Linux 容器的 PID 1 不及时回收已退出的孤儿。Z 是已终止
		// 进程，而非仍在运行，因此同时核对其真实进程状态。
		ps, err := exec.Command("/bin/ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if err == nil && strings.HasPrefix(strings.TrimSpace(string(ps)), "Z") {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("没有独立观察到原程序 PID %d 退出；不得提交成功对账", pid)
}

func TestAutonomousReconciledProgramLocalGitDelivery(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("真实进程退出核对夹具依赖 Unix 进程观察")
	}
	for _, drift := range []bool{false, true} {
		t.Run(map[bool]string{false: "same_original", true: "workspace_drift"}[drift], func(t *testing.T) {
			testAutonomousReconciledProgramLocalGitDelivery(t, drift)
		})
	}
}

func testAutonomousReconciledProgramLocalGitDelivery(t *testing.T, drift bool) {
	t.Helper()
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
	parent := git("rev-parse", "HEAD")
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
	for range 2 {
		fixture.run(t, cli.ExitReconcile, "task", "continue", string(created.ID))
	}
	// 原待对账事实不变，但 continue 可持久化一次 uncertain 状态投影。
	// 人工对账必须绑定当前新读取的精确 workflow 序号。
	refreshed := fixture.get(t, created.ID)
	if refreshed.Workflow == nil || refreshed.Workflow.PendingReconcile == nil ||
		refreshed.Workflow.PendingReconcile.OperationID != r.OperationID || refreshed.Workflow.PendingReconcile.RunID != r.RunID ||
		len(refreshed.Workflow.Steps[0].Attempts) != 1 || len(refreshed.Workflow.Steps[1].Attempts) != 1 || len(refreshed.Workflow.Steps[2].Attempts) != 0 {
		t.Fatal("续跑阻断后原待对账身份或尝试数变化")
	}
	pending = refreshed.Workflow
	inspectProgram := func() []domain.Event {
		t.Helper()
		var result app.InspectResult
		// inspect 使用标准 Go FlagSet；必须将 scope flags 放在唯一 RunID 之前。
		cmd := exec.CommandContext(ctx, fixture.binary, "inspect", "--workspace", fixture.workspace,
			"--state-dir", fixture.state, "--config", fixture.config, "--events", "--json", string(r.RunID))
		cmd.Env = append(os.Environ(), "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("真实 inspect 原验证 Run: %v, %s", err, stderr.String())
		}
		if err := json.Unmarshal(output, &result); err != nil {
			t.Fatal(err)
		}
		if result.Projection.ID != r.RunID || len(result.Events) == 0 {
			t.Fatal("无法读取原验证 Run 的 Journal")
		}
		return result.Events
	}
	var originalVerification string
	var originalTurn domain.TurnID
	var originalStartedHash string
	for _, event := range inspectProgram() {
		if event.Type == domain.EventVerificationStarted {
			var payload struct {
				VerificationID string `json:"verification_id"`
			}
			if originalVerification != "" || event.TurnID == nil || json.Unmarshal(event.Payload, &payload) != nil || payload.VerificationID == "" {
				t.Fatal("原验证未保持单一冻结计划及轮次")
			}
			originalVerification, originalTurn = payload.VerificationID, *event.TurnID
		}
		if event.Type == domain.EventOperationStarted && event.OperationID != nil && *event.OperationID == r.OperationID {
			if originalStartedHash != "" || event.TurnID == nil || *event.TurnID != originalTurn {
				t.Fatal("原程序启动事件身份不唯一")
			}
			originalStartedHash = event.EventHash
		}
	}
	if originalVerification == "" || originalStartedHash == "" {
		t.Fatal("原已执行程序缺少冻结验证和启动事件")
	}
	t.Logf("真实旧进程丢失且外部原Go检查已执行: workflow=%s program=%s operation=%s seq=%d receipt=%s", pending.WorkflowID, r.RunID, r.OperationID, pending.Sequence, receiptSHA)
	if reconcileDispatchCount(t, filepath.Join(control, "primary.dispatch")) != 1 {
		t.Fatal("未提交人工对账前已经发生重派")
	}

	reconcile := func(sequence uint64, run, operation, evidence string) (int, string) {
		t.Helper()
		args := []string{"workflow", "reconcile", pending.WorkflowID, pending.Steps[pending.ResumeIndex].ID,
			"--seq", strconv.FormatUint(sequence, 10), "--run", run, "--operation", operation,
			"--verdict", "applied_success", "--reason", "人工核对独立进程已退出及固定 Go 程序成功收据"}
		if evidence != "" {
			args = append(args, "--evidence", evidence)
		}
		child := fixture.command(ctx, args...)
		var stderr bytes.Buffer
		child.Stderr = &stderr
		_, err := child.Output()
		if err == nil {
			return 0, stderr.String()
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("启动对账 CLI: %v", err)
		}
		return exit.ExitCode(), stderr.String()
	}
	for _, bad := range []struct {
		seq   uint64
		run   string
		op    string
		proof string
		want  int
	}{
		{pending.Sequence + 1, string(r.RunID), string(r.OperationID), receiptSHA, cli.ExitFailed},
		{pending.Sequence, string(b.PendingApproval.RunID), string(r.OperationID), receiptSHA, cli.ExitReconcile},
		{pending.Sequence, string(r.RunID), string(b.PendingApproval.OperationID), receiptSHA, cli.ExitReconcile},
		{pending.Sequence, string(r.RunID), string(r.OperationID), "", cli.ExitReconcile},
	} {
		if code, message := reconcile(bad.seq, bad.run, bad.op, bad.proof); code != bad.want {
			t.Fatalf("不匹配对账没有明确拒绝: code=%d, want=%d, %s", code, bad.want, message)
		}
		unchanged := fixture.get(t, created.ID)
		if unchanged.Workflow == nil || unchanged.Workflow.PendingReconcile == nil ||
			unchanged.Workflow.PendingReconcile.OperationID != r.OperationID || unchanged.Workflow.Sequence != pending.Sequence ||
			reconcileDispatchCount(t, filepath.Join(control, "primary.dispatch")) != 1 ||
			reconcileDispatchCount(t, filepath.Join(control, "secondary.dispatch")) != 0 {
			t.Fatal("拒绝错误或缺证据对账不应改变原事实或派发程序")
		}
	}
	if drift {
		if err := os.WriteFile(filepath.Join(workspace, "double.go"), []byte(brokenDouble), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, message := reconcile(pending.Sequence, string(r.RunID), string(r.OperationID), receiptSHA)
	primary := reconcileDispatchCount(t, filepath.Join(control, "primary.dispatch"))
	secondary := reconcileDispatchCount(t, filepath.Join(control, "secondary.dispatch"))
	workerCalls, reviewCalls := calls()
	t.Logf("对账结果 exit=%d, 主程序实际派发=%d, 次验证实际派发=%d, 替身 Worker=%d Review=%d, stderr=%s", code, primary, secondary, workerCalls, reviewCalls, message)
	// 只核验真实 Journal 记载的人工观察，不把外部收据摘要说成应用自动认证。
	var starts, proposals, reconciled, originalSucceeded, successFinished, secondarySucceeded int
	var secondaryOperation domain.OperationID
	for _, event := range inspectProgram() {
		switch event.Type {
		case domain.EventVerificationStarted:
			starts++
			if event.TurnID == nil || *event.TurnID != originalTurn {
				t.Errorf("原验证轮次被替换: %v", event.TurnID)
			}
		case domain.EventVerificationCommandProposed:
			proposals++
			var p struct {
				VerificationID string `json:"verification_id"`
				CommandIndex   int    `json:"command_index"`
			}
			if event.TurnID == nil || *event.TurnID != originalTurn || event.OperationID == nil ||
				json.Unmarshal(event.Payload, &p) != nil || p.VerificationID != originalVerification {
				t.Error("程序提议不属于原验证标识和轮次")
			} else if p.CommandIndex == 0 && *event.OperationID != r.OperationID {
				t.Error("原主程序被再次提议")
			} else if p.CommandIndex == 1 {
				secondaryOperation = *event.OperationID
			}
		case domain.EventOperationReconciled:
			var p struct {
				Actor    string `json:"actor"`
				Verdict  string `json:"verdict"`
				Evidence string `json:"evidence"`
			}
			if event.OperationID == nil || *event.OperationID != r.OperationID || event.TurnID == nil || *event.TurnID != originalTurn ||
				json.Unmarshal(event.Payload, &p) != nil || p.Actor != "human" || p.Verdict != "applied_success" || p.Evidence != receiptSHA {
				t.Error("对账事件没有准确记录原操作与人工外部收据")
			}
			reconciled++
		case domain.EventOperationSucceeded:
			if event.OperationID != nil && *event.OperationID == r.OperationID {
				originalSucceeded++
			}
			if event.OperationID != nil && *event.OperationID == secondaryOperation {
				secondarySucceeded++
			}
		case domain.EventVerificationFinished:
			var p domain.VerificationFinishedPayload
			if json.Unmarshal(event.Payload, &p) == nil && p.OK {
				successFinished++
				if event.TurnID == nil || *event.TurnID != originalTurn || p.VerificationID != originalVerification {
					t.Error("验证通过不属于原冻结验证轮次")
				}
			}
		}
	}
	t.Logf("原Journal verification=%s started_hash=%s starts=%d proposals=%d human_reconciled=%d original_direct_success=%d secondary_success=%d finished_ok=%d", originalVerification, originalStartedHash, starts, proposals, reconciled, originalSucceeded, secondarySucceeded, successFinished)
	if starts != 1 || originalSucceeded != 0 || reconciled > 1 {
		t.Error("原验证被复制，或人工对账被伪装为原程序直接成功")
	}
	if !drift && (proposals != 2 || reconciled != 1 || secondaryOperation == "" || secondaryOperation == r.OperationID || secondarySucceeded != 1 || successFinished != 1) {
		t.Error("原人工对账未精确续成唯一后续验证")
	}
	if drift && (proposals != 1 || secondarySucceeded != 0 || successFinished != 0) {
		t.Error("漂移后 Journal 不能新增冻结验证提议或可信通过")
	}
	if drift {
		if primary != 1 || secondary != 0 || reviewCalls != 0 {
			t.Fatalf("工作区变更后不得派发旧冻结验证或独立审查: primary=%d secondary=%d review=%d", primary, secondary, reviewCalls)
		}
		after := fixture.get(t, created.ID)
		if after.State != "active" || after.Completion != nil || after.Workflow == nil ||
			(after.Workflow.Verification != nil && after.Workflow.Verification.Evaluation.Verdict == contract.VerdictPassed) {
			t.Fatal("工作区漂移不能产生可信验收或已通过报告")
		}
		return
	}
	if code != 0 || primary != 1 || secondary != 1 || workerCalls != 2 || reviewCalls != 2 {
		t.Fatalf("应沿原验证只结算一次主程序、派发一次次程序及独立审查: exit=%d primary=%d secondary=%d worker=%d review=%d", code, primary, secondary, workerCalls, reviewCalls)
	}
	readReconcileCheckReceipt(t, filepath.Join(control, "secondary.receipt"), "secondary")
	reviewed := fixture.get(t, created.ID)
	w := reviewed.Workflow
	if reviewed.State != "active" || reviewed.Completion != nil || w == nil || w.PendingReconcile != nil || w.LastRetry != nil ||
		w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed ||
		w.WorkflowID != pending.WorkflowID || w.Verification.ProgramRunID != r.RunID ||
		len(w.Steps[0].Attempts) != 1 || len(w.Steps[1].Attempts) != 1 || len(w.Steps[2].Attempts) != 1 ||
		w.Verification.WorkerRunID != pending.Steps[0].Attempts[0].RunID {
		t.Fatalf("未沿原 Task/Worker/Program Run 到达可信独立审查: %+v", w)
	}
	git("add", "double.go")
	git("commit", "-qm", "原对账确认并完成独立审查候选")
	head := git("rev-parse", "HEAD")
	var delivery app.TaskDeliveryCheck
	if err := json.Unmarshal(fixture.run(t, 0, "task", "delivery-check", string(created.ID), "--head", head,
		"--expect-seq", strconv.FormatUint(w.Sequence, 10)), &delivery); err != nil {
		t.Fatal(err)
	}
	if delivery.Head != head || delivery.Parent != parent || delivery.Tree != git("rev-parse", "HEAD^{tree}") ||
		delivery.WorkerRunID != w.Verification.WorkerRunID || delivery.ProgramRunID != r.RunID ||
		delivery.ReviewRunID != w.Verification.ReviewRunID || delivery.ReworkAttemptsUsed != 0 ||
		!contract.ValidEvidenceDigest(delivery.VerificationDigest) {
		t.Fatalf("原对账后的候选与真实审查证据未精确绑定: %+v", delivery)
	}
	if fixture.get(t, created.ID).Completion != nil {
		t.Fatal("交付核对不得自动人工验收")
	}
	fixture.run(t, 0, "task", "complete", string(created.ID), "--revision", strconv.FormatUint(reviewed.Revision, 10), "--run", string(w.Verification.ReviewRunID))
	if completed := fixture.get(t, created.ID); completed.State != "completed" || completed.Completion == nil || completed.Completion.RunID != w.Verification.ReviewRunID {
		t.Fatal("用户明确验收没有绑定原独立审查证据")
	}
}
