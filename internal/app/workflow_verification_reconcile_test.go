package app

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// TestServiceReconcileFrozenVerificationTurn 使用真实 App/SQLite 事件追加回调
// 在原验证命令开始已持久化、实际派发前注入中断。此用例不是进程丢失试验。
func TestServiceReconcileFrozenVerificationTurn(t *testing.T) {
	for _, verdict := range []string{"applied_success", "applied_failure", "not_applied", "abort_run"} {
		t.Run(verdict, func(t *testing.T) {
			ctx := context.Background()
			workspace, state := t.TempDir(), t.TempDir()
			cfg := withTestProvider(config.Defaults())
			cfg.Policy.Exec = "allow"
			first := "/usr/bin/true"
			if verdict == "applied_failure" {
				first = "/usr/bin/false"
			}
			cfg.Verification.Commands = []config.VerificationCommand{
				{ID: "first-proof", Argv: []string{first}},
				{ID: "second-proof", Argv: []string{"/usr/bin/printf", "second-proof"}},
			}
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				return verificationReconcileNoModel{t}, nil
			}}
			runID := domain.NewRunID()
			var originalTurn domain.TurnID
			var originalOp domain.OperationID
			var verificationID string
			interruption := new(int)
			// 回调在 Journal.Append 和投影 Apply 后同步调用。注入前不启动
			// process；正常 Go defer 释放 Boot 锁，并不宣称模拟真实 OS 退出。
			func() {
				defer func() {
					if got := recover(); got != interruption {
						t.Fatalf("预期持久化开始点中断，实际 %v", got)
					}
				}()
				_, err := service.startWorkflowVerifyRun(ctx, workflowExecution{
					workspacePath: workspace,
					stateDir:      state,
					configuration: cfg,
					onEvent: func(event domain.Event) {
						if event.Type == domain.EventVerificationCommandProposed {
							var payload struct {
								VerificationID string `json:"verification_id"`
								CommandIndex   int    `json:"command_index"`
							}
							if err := json.Unmarshal(event.Payload, &payload); err != nil || event.TurnID == nil || event.OperationID == nil || payload.VerificationID == "" || payload.CommandIndex != 0 {
								t.Fatalf("原冻结命令无正确身份：%#v %v", event, err)
							}
							originalTurn, originalOp, verificationID = *event.TurnID, *event.OperationID, payload.VerificationID
						}
						if event.Type == domain.EventOperationStarted && originalOp != "" && event.OperationID != nil && *event.OperationID == originalOp {
							panic(interruption)
						}
					},
				}, runID, workflow.ID("wf-reconcile-fixture"), "verify")
				t.Fatalf("未抵达原命令开始事件：%v", err)
			}()
			inspect := func() InspectResult {
				t.Helper()
				got, err := service.Inspect(ctx, workspace, state, cfg, runID, true)
				if err != nil {
					t.Fatalf("读取真实冻结 Journal: %v", err)
				}
				return got
			}
			prior := inspect()
			if prior.Projection.State != domain.RunRunning || prior.Projection.CurrentTurn == nil || *prior.Projection.CurrentTurn != originalTurn || prior.Projection.PendingOperation == nil || prior.Projection.PendingOperation.ID != originalOp || prior.Events[len(prior.Events)-1].Type != domain.EventOperationStarted {
				t.Fatalf("原 Journal 不在未结算验证点：%#v", prior.Projection)
			}
			q := ReconcileOptions{RunID: runID, OperationID: originalOp, Verdict: verdict, Note: "隔离夹具人工核对", Evidence: "原开始点已持久化，夹具进程未派发", Workspace: workspace, StateDir: state, Config: cfg}
			// 错判定、错操作、缺进程证据均不结算，不改变 Journal。
			bad := q
			bad.Verdict = "incorrect"
			if _, err := service.Reconcile(ctx, bad); err == nil {
				t.Fatal("无效 verdict 被接受")
			}
			bad = q
			bad.OperationID = domain.NewOperationID()
			if _, err := service.Reconcile(ctx, bad); err == nil {
				t.Fatal("错操作 ID 被接受")
			}
			bad = q
			bad.Evidence = ""
			if _, err := service.Reconcile(ctx, bad); !errors.Is(err, ErrReconcileEvidenceRequired) {
				t.Fatalf("缺少证据：%v", err)
			}
			if got := inspect(); got.Projection.LastSeq != prior.Projection.LastSeq {
				t.Fatal("无效请求改变原日志")
			}
			// 为 applied_* 提供真实独立执行的固定命令结果；由夹具模拟人
			// 工对账证据，并非声称 YiFold 已派发或证明进程恢复。
			if verdict == "applied_success" || verdict == "applied_failure" {
				cmd := exec.CommandContext(ctx, first)
				cmd.Dir = workspace
				err := cmd.Run()
				if verdict == "applied_success" && err != nil {
					t.Fatalf("独立核对成功命令失败：%v", err)
				}
				if verdict == "applied_failure" {
					var exited *exec.ExitError
					if !errors.As(err, &exited) || exited.ExitCode() != 1 {
						t.Fatalf("独立核对失败命令未真实退出1：%v", err)
					}
				}
				q.Evidence = "隔离夹具独立执行原固定命令，真实观察退出状态"
			}
			result, err := service.Reconcile(ctx, q)
			if err != nil {
				t.Fatalf("对账失败：%v", err)
			}
			got := inspect()
			if result.ID != runID {
				t.Fatalf("返回非原始运行：%s", result.ID)
			}
			starts, proposals, originalStarted, reconciled, finished, failedFeedback, beforeFinishClose := 0, 0, 0, 0, 0, 0, false
			var seenFinished bool
			var newOp domain.OperationID
			for _, event := range got.Events {
				switch event.Type {
				case domain.EventVerificationStarted:
					starts++
					if event.TurnID == nil || *event.TurnID != originalTurn {
						t.Errorf("验证被移到新轮次 seq=%d", event.Seq)
					}
				case domain.EventVerificationCommandProposed:
					proposals++
					var payload struct {
						VerificationID string `json:"verification_id"`
						CommandIndex   int    `json:"command_index"`
					}
					if err := json.Unmarshal(event.Payload, &payload); err != nil || event.TurnID == nil || *event.TurnID != originalTurn || payload.VerificationID != verificationID || event.OperationID == nil {
						t.Errorf("命令未绑定原验证/轮次 seq=%d", event.Seq)
					} else if *event.OperationID != originalOp {
						if payload.CommandIndex != 1 || newOp != "" {
							t.Errorf("重复执行/错误索引的验证命令 seq=%d index=%d", event.Seq, payload.CommandIndex)
						}
						newOp = *event.OperationID
					}
				case domain.EventOperationStarted:
					if event.OperationID != nil && *event.OperationID == originalOp {
						originalStarted++
					}
				case domain.EventOperationReconciled:
					reconciled++
					if event.OperationID == nil || *event.OperationID != originalOp || event.TurnID == nil || *event.TurnID != originalTurn {
						t.Fatal("对账未绑定原命令")
					}
				case domain.EventVerificationFinished:
					finished++
					seenFinished = true
					var payload domain.VerificationFinishedPayload
					if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.VerificationID != verificationID || event.TurnID == nil || *event.TurnID != originalTurn || payload.OK != (verdict == "applied_success") {
						t.Errorf("验证终态不是原轮次原验证预期结果：seq=%d payload=%s", event.Seq, event.Payload)
					}
				case domain.EventVerificationFeedbackAppended:
					failedFeedback++
					if event.OperationID == nil || *event.OperationID != originalOp || event.TurnID == nil || *event.TurnID != originalTurn {
						t.Error("失败反馈丢失原命令身份")
					}
				case domain.EventTurnClosed:
					if event.TurnID != nil && *event.TurnID == originalTurn && !seenFinished {
						beforeFinishClose = true
					}
				case domain.EventModelRequestStarted:
					t.Error("脚本化验证引入模型")
				}
			}
			wantProposals, wantFinished, wantFeedback := 1, 1, 0
			wantState := domain.RunCompleted
			if verdict == "applied_success" {
				wantProposals = 2
			}
			if verdict == "applied_failure" || verdict == "not_applied" {
				wantFeedback = 1
			}
			if verdict == "abort_run" {
				wantFinished, wantState = 0, domain.RunFailed
			}
			t.Logf("verdict=%s starts=%d proposals=%d originalStarted=%d reconciled=%d finished=%d feedback=%d state=%s verified=%v closedBeforeFinished=%v", verdict, starts, proposals, originalStarted, reconciled, finished, failedFeedback, got.Projection.State, got.Projection.VerificationSucceeded, beforeFinishClose)
			if starts != 1 || proposals != wantProposals || originalStarted != 1 || reconciled != 1 || finished != wantFinished || failedFeedback != wantFeedback || got.Projection.State != wantState || got.Projection.VerificationSucceeded != (verdict == "applied_success") || beforeFinishClose != (verdict == "abort_run") {
				t.Fatal("对账后必须在原验证轮次推进，不能重新执行已对账命令或伪造成功")
			}
			if verdict == "applied_success" {
				secondSuccess := 0
				for _, event := range got.Events {
					if event.Type == domain.EventOperationSucceeded && event.OperationID != nil && *event.OperationID == newOp {
						secondSuccess++
					}
				}
				if secondSuccess != 1 {
					t.Fatal("后续真实固定命令未精确一次成功")
				}
			}
			if _, err := service.Reconcile(ctx, q); err == nil {
				t.Fatal("终态允许重复对账")
			}
			if inspect().Projection.LastSeq != got.Projection.LastSeq {
				t.Fatal("重复请求改变终态")
			}
		})
	}
}

type verificationReconcileNoModel struct{ t *testing.T }

func (p verificationReconcileNoModel) Stream(_ context.Context, _ ports.ModelRequest, _ func(ports.ModelEvent) error) error {
	p.t.Error("不应请求模型")
	return errors.New("unexpected model call")
}

// TestServiceReconcileOrdinaryScriptToolTurn 确保原验证轮次窄修不扩大
// 到同一个脚本化运行入口中的普通 exec_command 调用。
func TestServiceReconcileOrdinaryScriptToolTurn(t *testing.T) {
	ctx := context.Background()
	workspace, state := t.TempDir(), t.TempDir()
	cfg := withTestProvider(config.Defaults())
	cfg.Policy.Exec = "allow"
	cfg.Verification.Commands = []config.VerificationCommand{
		{ID: "post-script-check", Argv: []string{"/usr/bin/printf", "verified"}},
	}
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		return verificationReconcileNoModel{t}, nil
	}}
	runID := domain.NewRunID()
	var op domain.OperationID
	var turn domain.TurnID
	interrupt := new(int)
	func() {
		defer func() {
			if recovered := recover(); recovered != interrupt {
				t.Fatalf("普通脚本未抵达开始点：%v", recovered)
			}
		}()
		_, err := svc.runWithWorkflowScript(ctx, RunOptions{
			Task: "隔离普通脚本", Workspace: workspace, StateDir: state, Config: cfg, PreassignedRunID: runID,
			OnEvent: func(event domain.Event) {
				if event.Type == domain.EventToolCallProposed {
					if event.OperationID == nil || event.TurnID == nil {
						t.Fatal("普通 tool proposal 缺少身份")
					}
					op, turn = *event.OperationID, *event.TurnID
				}
				if event.Type == domain.EventOperationStarted && event.OperationID != nil && *event.OperationID == op {
					panic(interrupt)
				}
			},
		}, func(*Boot, *domain.EventDraft) error { return nil }, workflowScriptPlan{
			Version: workflowScriptPlanVersion, Kind: workflowScriptPlanKind,
			WorkflowID: "wf-ordinary-script-fixture", StepID: "script",
			Argv: []string{"/usr/bin/true"},
		})
		t.Fatalf("普通脚本未同步中断：%v", err)
	}()
	before, err := svc.Inspect(ctx, workspace, state, cfg, runID, true)
	if err != nil || before.Projection.PendingOperation == nil || before.Projection.PendingOperation.ID != op {
		t.Fatalf("普通脚本未等待原过程核对：%v", err)
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/true")
	cmd.Dir = workspace
	if err := cmd.Run(); err != nil {
		t.Fatalf("夹具独立执行原固定普通命令失败：%v", err)
	}
	_, err = svc.Reconcile(ctx, ReconcileOptions{
		RunID: runID, OperationID: op, Verdict: "applied_success",
		Note: "普通脚本隔离核对", Evidence: "夹具独立执行真实退出0",
		Workspace: workspace, StateDir: state, Config: cfg,
	})
	if err != nil {
		t.Fatalf("普通脚本原有对账失败：%v", err)
	}
	got, err := svc.Inspect(ctx, workspace, state, cfg, runID, true)
	if err != nil || got.Projection.State != domain.RunCompleted || !got.Projection.VerificationSucceeded {
		t.Fatalf("普通脚本未保持原成功语义：%v", err)
	}
	var resultSeq, closeSeq, resumeSeq, verifySeq uint64
	starts, proposals, reconciles, toolResults := 0, 0, 0, 0
	for _, e := range got.Events {
		switch e.Type {
		case domain.EventToolCallProposed:
			proposals++
		case domain.EventOperationStarted:
			if e.OperationID != nil && *e.OperationID == op {
				starts++
			}
		case domain.EventOperationReconciled:
			if e.OperationID != nil && *e.OperationID == op {
				reconciles++
			}
		case domain.EventToolResultAppended:
			if e.OperationID != nil && *e.OperationID == op {
				toolResults++
				resultSeq = e.Seq
			}
		case domain.EventTurnClosed:
			if e.TurnID != nil && *e.TurnID == turn {
				var p domain.TurnClosedPayload
				if err := json.Unmarshal(e.Payload, &p); err != nil || p.Outcome != "continue" {
					t.Fatalf("普通脚本原轮关闭不再是 continue：%s %v", e.Payload, err)
				}
				closeSeq = e.Seq
			}
		case domain.EventRunResumed:
			resumeSeq = e.Seq
		case domain.EventVerificationStarted:
			if verifySeq != 0 || e.TurnID == nil || *e.TurnID == turn {
				t.Fatal("普通脚本验证未在新的正常轮次开始")
			}
			verifySeq = e.Seq
		}
	}
	if starts != 1 || proposals != 1 || reconciles != 1 || toolResults != 1 || resultSeq == 0 || closeSeq <= resultSeq || resumeSeq <= closeSeq || verifySeq <= resumeSeq {
		t.Fatalf("普通脚本原结果/关轮/恢复/验证次序不符：%d/%d/%d/%d seq=%d/%d/%d/%d",
			starts, proposals, reconciles, toolResults, resultSeq, closeSeq, resumeSeq, verifySeq)
	}
	t.Logf("ordinary_script originalStarted=%d result=%d close=%d resume=%d newVerification=%d", starts, resultSeq, closeSeq, resumeSeq, verifySeq)
}

// TestPendingWorkflowVerificationCommandRejectsOtherTurn 仅核私有原操作分类器。
// 不把这里故意不一致的事件形状当成通过真实 Journal 回放的运行事实。
func TestPendingWorkflowVerificationCommandRejectsOtherTurn(t *testing.T) {
	turn, other := domain.TurnID("turn_current"), domain.TurnID("turn_other")
	operation := domain.OperationID("op_original")
	pending := domain.PendingOperation{ID: operation, ToolName: "exec_command", SideEffectClass: "process", StartedEventHash: "original-hash"}
	events := []domain.Event{
		{Seq: 1, Type: domain.EventVerificationStarted, TurnID: &turn, Payload: json.RawMessage(`{"verification_id":"verify_original"}`)},
		{Seq: 2, Type: domain.EventVerificationCommandProposed, TurnID: &turn, OperationID: &operation, Payload: json.RawMessage(`{"verification_id":"verify_original"}`)},
		{Seq: 3, Type: domain.EventOperationStarted, TurnID: &turn, OperationID: &operation, EventHash: "original-hash"},
	}
	if got, err := pendingWorkflowVerificationCommand(events, turn, pending); err != nil || !got {
		t.Fatalf("原未结束验证的确切操作应保留轮次: %v %v", got, err)
	}
	wrong := append([]domain.Event(nil), events...)
	wrong[1].TurnID = &other
	if got, err := pendingWorkflowVerificationCommand(wrong, turn, pending); got || !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("原验证提议属于其他轮次必须拒绝而非回退普通操作: %v %v", got, err)
	}
	badStart := pending
	badStart.StartedEventHash = "different-hash"
	if got, err := pendingWorkflowVerificationCommand(events, turn, badStart); got || !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("错误原开始哈希必须拒绝: %v %v", got, err)
	}
	ordinary := append([]domain.Event(nil), events...)
	ordinary[1].Type = domain.EventToolCallProposed
	if got, err := pendingWorkflowVerificationCommand(ordinary, turn, pending); err != nil || got {
		t.Fatalf("普通 exec 工具不属于固定验证轮次: %v %v", got, err)
	}
}
