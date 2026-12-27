package app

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
	"slices"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// legacyReconcileProbe 使用真实冻结验证入口；marker 位于测试专属工作区
// 明确声明的 volatile 子目录，不污染被冻结的非易失工作区观察。
type legacyReconcileProbe struct {
	ctx              context.Context
	service          Service
	cfg              config.Config
	workspace, state string
	runID            domain.RunID
	turn             domain.TurnID
	op               domain.OperationID
	verificationID   string
	observation      string
	firstArgs        []string
}

func newLegacyReconcileProbe(t *testing.T, stop domain.EventType) *legacyReconcileProbe {
	t.Helper()
	p := &legacyReconcileProbe{
		ctx: context.Background(), workspace: t.TempDir(), state: t.TempDir(),
		cfg: withTestProvider(config.Defaults()), runID: domain.NewRunID(),
		service: Service{NewProvider: func(config.Config) (ports.Provider, error) {
			return verificationReconcileNoModel{t}, nil
		}},
	}
	if err := os.Mkdir(filepath.Join(p.workspace, "probe"), 0700); err != nil {
		t.Fatal(err)
	}
	p.cfg.Policy.Exec, p.cfg.Policy.Write = "allow", "allow"
	p.cfg.Verification.VolatilePaths = []string{"probe"}
	p.cfg.Verification.Commands = []config.VerificationCommand{
		{ID: "first-marker", Argv: []string{"/bin/sh", "-c", "printf 'first\\n' >> probe/first"}},
		{ID: "second-marker", Argv: []string{"/bin/sh", "-c", "printf 'second\\n' >> probe/second"}},
	}
	interrupt := new(int)
	func() {
		defer func() {
			if recovered := recover(); recovered != interrupt {
				t.Fatalf("预期原 Journal 指定中断点 %s，实际 %v", stop, recovered)
			}
		}()
		_, err := p.service.startWorkflowVerifyRun(p.ctx, workflowExecution{
			workspacePath: p.workspace, stateDir: p.state, configuration: p.cfg,
			onEvent: func(e domain.Event) {
				switch e.Type {
				case domain.EventVerificationStarted:
					var payload struct {
						VerificationID       string `json:"verification_id"`
						WorkspaceObservation string `json:"workspace_observation"`
					}
					if json.Unmarshal(e.Payload, &payload) != nil || payload.VerificationID == "" || payload.WorkspaceObservation == "" || e.TurnID == nil {
						t.Fatal("缺原冻结验证身份/观察")
					}
					p.verificationID, p.observation, p.turn = payload.VerificationID, payload.WorkspaceObservation, *e.TurnID
				case domain.EventVerificationCommandProposed:
					var payload struct {
						VerificationID string `json:"verification_id"`
						CommandIndex   int    `json:"command_index"`
						Arguments      struct {
							Argv []string `json:"argv"`
						} `json:"arguments"`
					}
					if json.Unmarshal(e.Payload, &payload) != nil || payload.VerificationID != p.verificationID || e.OperationID == nil || e.TurnID == nil || *e.TurnID != p.turn {
						t.Fatal("命令不属于原冻结验证")
					}
					if payload.CommandIndex == 0 {
						p.op = *e.OperationID
						p.firstArgs = slices.Clone(payload.Arguments.Argv)
					}
				}
				if e.Type == stop && (stop != domain.EventOperationStarted || e.OperationID != nil && *e.OperationID == p.op) {
					panic(interrupt)
				}
			},
		}, p.runID, workflow.ID("wf-legacy-reconcile-fixture"), "verify")
		t.Fatalf("测试专属中断点未到达: %v", err)
	}()
	return p
}

func (p *legacyReconcileProbe) inspect(t *testing.T) InspectResult {
	t.Helper()
	inspected, err := p.service.Inspect(p.ctx, p.workspace, p.state, p.cfg, p.runID, true)
	if err != nil {
		t.Fatalf("读取测试专属原 Journal: %v", err)
	}
	return inspected
}

func (p *legacyReconcileProbe) marker(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.workspace, "probe", name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// appendLegacyReconciliation 仅在测试专属 SQLite 上复现旧 3a40fe8
// Service.Reconcile 写入序列；每条 Draft 先过真实 reducer，再由 Journal
// 生成合法原哈希链。本夹具不绕过当前生产 mutation gate、不修写既有事件。
func (p *legacyReconcileProbe) appendLegacyReconciliation(t *testing.T, withResume bool) {
	t.Helper()
	previous := p.inspect(t)
	if previous.Projection.State != domain.RunRunning || previous.Projection.CurrentTurn == nil || *previous.Projection.CurrentTurn != p.turn || previous.Projection.PendingOperation == nil || previous.Projection.PendingOperation.ID != p.op || previous.Events[len(previous.Events)-1].Type != domain.EventOperationStarted || len(p.marker(t, "first")) != 0 || len(p.marker(t, "second")) != 0 {
		t.Fatal("原固定命令开始已持久化但未派发的中断点不成立")
	}
	if !slices.Equal(p.firstArgs, p.cfg.Verification.Commands[0].Argv) {
		t.Fatal("未取得原精确命令冻结 argv")
	}
	// 人工独立核对同一固定命令：真实进程退出0与实际marker作证；
	// 不把人工对账事件冒充机器 operation_succeeded。
	cmd := exec.CommandContext(p.ctx, p.firstArgs[0], p.firstArgs[1:]...)
	cmd.Dir = p.workspace
	if err := cmd.Run(); err != nil {
		t.Fatalf("人工独立固定命令失败: %v", err)
	}
	marker := p.marker(t, "first")
	if !bytes.Equal(marker, []byte("first\n")) || len(p.marker(t, "second")) != 0 {
		t.Fatal("人工独立原命令没有精确执行一次")
	}
	ws, hash, err := workspaceFor(p.workspace, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	observation, err := ws.ObservationView(p.cfg.Verification.VolatilePaths).Observation()
	if err != nil || observation != p.observation {
		t.Fatalf("volatile 证据改变了冻结工作区观察: %s %v", observation, err)
	}
	journal, err := openJournal(p.state, hash)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := journal.Close(); err != nil {
			t.Error(err)
		}
	}()
	proj := previous.Projection
	appendEvent := func(d domain.EventDraft) {
		t.Helper()
		d.RunID, d.WorkspaceHash = p.runID, hash
		if err := proj.ValidateDraft(d); err != nil {
			t.Fatalf("旧合法事件无法投影 %s: %v", d.Type, err)
		}
		e, err := journal.Append(p.ctx, proj.LastSeq, d)
		if err != nil {
			t.Fatal(err)
		}
		if err := proj.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	note := "人工独立执行原固定命令，观察真实退出0"
	evidence := fmt.Sprintf("隔离marker sha256:%x", sha256.Sum256(marker))
	appendEvent(domain.EventDraft{Type: domain.EventOperationReconciled, TurnID: &p.turn, OperationID: &p.op, Payload: contract.MustEncodeRedactedJSON(struct {
		Verdict              string `json:"verdict"`
		Actor                string `json:"actor"`
		Note                 string `json:"note"`
		Evidence             string `json:"evidence"`
		WorkspaceObservation string `json:"workspace_observation"`
	}{"applied_success", "human", note, evidence, observation})})
	appendEvent(domain.EventDraft{Type: domain.EventToolResultAppended, TurnID: &p.turn, OperationID: &p.op, Payload: contract.MustEncodeRedactedJSON(contract.ToolResult{OK: true, Code: "reconciled_applied_success", Preview: note})})
	// 3a40fe8 原 non-abort 路径错误先关闭验证轮次。
	appendEvent(domain.EventDraft{Type: domain.EventTurnClosed, TurnID: &p.turn, OperationID: &p.op, Payload: contract.MustEncodeRedactedJSON(domain.TurnClosedPayload{Outcome: "continue"})})
	if withResume {
		appendEvent(domain.EventDraft{Type: domain.EventRunResumed, Payload: contract.MustEncodeRedactedJSON(struct {
			Invocation           string `json:"invocation"`
			FromSeq              uint64 `json:"from_seq"`
			WorkspaceObservation string `json:"workspace_observation"`
		}{domain.NewID("invoke"), proj.LastSeq, observation})})
	}
	if proj.State != domain.RunRunning || proj.CurrentTurn != nil || proj.PendingOperation != nil || proj.VerificationSucceeded {
		t.Fatal("未结算验证的旧合法关闭尾不成立")
	}
}

// TestServiceResumeLegacyReconciledVerificationClosedTurn 核验历史遗留
// 已对账、原验证尚无终态的合法 Journal，冷恢复不得重新派发原命令。
func TestServiceResumeLegacyReconciledVerificationClosedTurn(t *testing.T) {
	for _, withResume := range []bool{false, true} {
		t.Run(fmt.Sprintf("run_resumed=%v", withResume), func(t *testing.T) {
			p := newLegacyReconcileProbe(t, domain.EventOperationStarted)
			p.appendLegacyReconciliation(t, withResume)
			before := p.inspect(t)
			last := before.Events[len(before.Events)-1]
			if withResume && last.Type != domain.EventRunResumed || !withResume && last.Type != domain.EventTurnClosed {
				t.Fatalf("测试期望旧关轮中断窗口，实际 %s", last.Type)
			}
			result, err := p.service.Resume(p.ctx, ResumeOptions{RunID: p.runID, Workspace: p.workspace, StateDir: p.state, Config: p.cfg})
			after := p.inspect(t)
			first, second := p.marker(t, "first"), p.marker(t, "second")
			t.Logf("旧合法尾=%s resumeErr=%v journalHeadBefore=%d after=%d firstMarker=%q secondMarker=%q verified=%v state=%s", last.Type, err, last.Seq, after.Projection.LastSeq, first, second, after.Projection.VerificationSucceeded, after.Projection.State)
			if !errors.Is(err, ErrLegacyVerificationUnfinished) || errors.Is(err, ErrStateCorrupt) || !bytes.Equal(first, []byte("first\n")) || len(second) != 0 || after.Projection.LastSeq != last.Seq || after.Events[len(after.Events)-1].EventHash != last.EventHash || after.Projection.VerificationSucceeded || after.Projection.State != domain.RunRunning || result.ID != "" && result.ID != p.runID {
				t.Fatal("对历史合法旧尾必须拒绝恢复，保留原Journal与原物理副作用")
			}
			// 冷恢复阻断本身不结束旧运行；此处是独立、明确的原号人工终止，
			// 不伪造验证终态，也不重新派发命令。
			aborted, abortErr := p.service.Abort(p.ctx, AbortOptions{
				RunID: p.runID, Reason: "夹具明确放弃旧未结算验证",
				Workspace: p.workspace, StateDir: p.state, Config: p.cfg,
			})
			if abortErr != nil || aborted.ID != p.runID {
				t.Fatalf("原号明确终止应保留既有恢复出口: %v", abortErr)
			}
			terminal := p.inspect(t)
			if terminal.Projection.State != domain.RunFailed || terminal.Projection.VerificationSucceeded || terminal.Projection.LastSeq != last.Seq+1 || terminal.Events[len(terminal.Events)-1].Type != domain.EventRunFailed || terminal.Events[len(terminal.Events)-1].PrevHash != last.EventHash || !bytes.Equal(p.marker(t, "first"), []byte("first\n")) || len(p.marker(t, "second")) != 0 {
				t.Fatal("明确终止应仅追加原运行失败终态，原证据和物理副作用不变")
			}
			t.Logf("明确原号终止只加 run_failed：seq %d→%d，物理marker1/0", last.Seq, terminal.Projection.LastSeq)
		})
	}
}

// TestServiceResumeFinishedClosedVerificationMissingTerminal 区分真实已验证
// 并关闭 final 轮但缺 RunCompleted 的正常中断尾，允许只补原终态。
func TestServiceResumeFinishedClosedVerificationMissingTerminal(t *testing.T) {
	p := newLegacyReconcileProbe(t, domain.EventTurnClosed)
	before := p.inspect(t)
	last := before.Events[len(before.Events)-1]
	var payload domain.TurnClosedPayload
	if json.Unmarshal(last.Payload, &payload) != nil || last.Type != domain.EventTurnClosed || payload.Outcome != "final" || before.Projection.State != domain.RunRunning || !before.Projection.VerificationSucceeded || !bytes.Equal(p.marker(t, "first"), []byte("first\n")) || !bytes.Equal(p.marker(t, "second"), []byte("second\n")) {
		t.Fatalf("正常已验证关闭但未终态化的原尾未到达")
	}
	result, err := p.service.Resume(p.ctx, ResumeOptions{RunID: p.runID, Workspace: p.workspace, StateDir: p.state, Config: p.cfg})
	if err != nil || result.ID != p.runID {
		t.Fatalf("正常合法尾无法补终态: %v", err)
	}
	after := p.inspect(t)
	if after.Projection.State != domain.RunCompleted || !after.Projection.VerificationSucceeded || after.Projection.LastSeq != last.Seq+1 || after.Events[len(after.Events)-1].Type != domain.EventRunCompleted || after.Events[len(after.Events)-1].PrevHash != last.EventHash || !bytes.Equal(p.marker(t, "first"), []byte("first\n")) || !bytes.Equal(p.marker(t, "second"), []byte("second\n")) {
		t.Fatal("正常终态修复应只补1个原RunCompleted且不重复命令")
	}
	t.Logf("正常合法尾只补 run_completed：seq %d→%d 两实际marker仍各1", last.Seq, after.Projection.LastSeq)
}
