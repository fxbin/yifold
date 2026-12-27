//go:build e2e

// [INPUT]: 普通目标两个顺序批次、隔离 Go/Git 工程、真实本机 HTTP 替身、精确人工选择的历史标准。
// [OUTPUT]: 复核已验收前驱记忆捕获及目标 Worker 实际前情、当前任务独立重新验证与验收。
// [POS]: 只验证现有显式引用通道；没有真实 Provider、用户工程或收益结论。
package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type preparedGoalMemoryReferenceE2E struct {
	f                         *goalMemoryReferenceFixture
	scope                     app.TaskScope
	goal, source, target      app.Task
	previous, current         []byte
	previousFile, currentFile string
	sourcePlan, targetPlan    app.TaskPlan
	loc                       app.PreparedGoalTaskLocation
	capture                   app.TaskMemoryReview
	candidate                 memory.Candidate
	review                    app.GoalWorkerMemoryApplicationReview
	criterion                 string
}

func goalMemoryRefSHA(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }
func goalMemoryNum(n uint64) string      { return strconv.FormatUint(n, 10) }

func (g *preparedGoalMemoryReferenceE2E) startReference(ctx context.Context, digest string) (app.TaskView, error) {
	return (app.Service{}).StartGoalNextTaskWorkflowWithMemoryReference(ctx, g.scope, g.target.ID, app.PreparedTaskFirstStartOptions{
		Revision: g.loc.TaskRevision, WorkflowID: app.WorkflowID(g.loc.WorkflowID), DefinitionRevision: g.loc.Plan.DefinitionRevision,
	}, g.current, g.previous, g.loc.SequenceDigest, g.criterion, digest)
}

func (g *preparedGoalMemoryReferenceE2E) assertCalls(t *testing.T, dw, dr, tw, tr int) {
	t.Helper()
	want := twoRoundProviderCounts{DoubleWorker: dw, DoubleReview: dr, TripleWorker: tw, TripleReview: tr}
	if got := g.f.counts(); got != want {
		t.Fatalf("原物理回环请求实际=%+v expected=%+v", got, want)
	}
}

// 两级独立人审不隐式进前缀。测试操作者明确提交各自原流程门和 Task evidence。
func (g *preparedGoalMemoryReferenceE2E) accept(t *testing.T, id app.TaskID, file string, raw []byte, seq, name string, prefix int) app.TaskView {
	t.Helper()
	f := g.f
	svc := app.Service{}
	v := f.get(t, id)
	w := v.Workflow
	if v.State != task.Active || v.Completion != nil || w == nil || w.Finished || w.Phase != "waiting_human" ||
		w.PendingApproval != nil || w.PendingReconcile != nil || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed ||
		w.Verification.Evaluation.AcceptanceDigest != v.Definition.AcceptanceDigest || w.Steps[3].ID != "accept" {
		t.Fatal("真实程序与独立审查未到原人工门", name, w)
	}
	r := w.Verification
	if r.WorkerRunID == "" || r.ProgramRunID == "" || r.ReviewRunID == "" ||
		r.WorkerRunID == r.ProgramRunID || r.WorkerRunID == r.ReviewRunID || r.ProgramRunID == r.ReviewRunID {
		t.Fatal("非独立三Run")
	}
	foundShared := false
	for _, c := range r.Evaluation.Criteria {
		if c.CriterionID == g.criterion && c.Verdict == contract.VerdictPassed {
			foundShared = true
		}
	}
	if !foundShared {
		t.Fatal("本次共享标准必须由真实当前验证通过")
	}
	twoRoundProgramJournal(t, f.twoRoundGoalFixture, g.scope.Config, r.ProgramRunID)
	assertPrefix := func(want int) {
		t.Helper()
		a, err := svc.ReadGoalHandoffInspection(t.Context(), g.scope, raw)
		if err != nil || a.Progress.Preview.AcceptedPrefix != want || a.Progress.Preview.SequenceDigest != seq ||
			a.Progress.Preview.GoalTaskID != g.goal.ID || a.Progress.Preview.GoalRevision != g.goal.Revision || !a.Progress.Preview.ReviewOnly {
			t.Fatal("原清单前缀错误", a, err)
		}
	}
	before := f.counts()
	assertPrefix(prefix)
	previousHead := f.git(t, "rev-parse", "HEAD")
	head := f.commitChild(t, name)
	delivery := twoRoundJSON[app.TaskDeliveryCheck](t, f.run(t, 0, "task", "delivery-check", string(id), "--head", head, "--expect-seq", goalMemoryNum(w.Sequence)))
	if delivery.TaskID != id || delivery.TaskRevision != v.Revision || delivery.WorkflowID != w.WorkflowID || delivery.Head != head || delivery.Parent != previousHead || delivery.Tree != f.git(t, "rev-parse", head+"^{tree}") || delivery.ReworkAttemptsUsed != 0 ||
		delivery.WorkerRunID != r.WorkerRunID || delivery.ProgramRunID != r.ProgramRunID || delivery.ReviewRunID != r.ReviewRunID {
		t.Fatal("候选与原实际三Run不对应", delivery)
	}
	f.run(t, cli.ExitFailed, "task", "complete", string(id), "--revision", goalMemoryNum(v.Revision), "--run", string(r.ReviewRunID), "--goal-handoff", file, "--sequence-digest", seq)
	assertPrefix(prefix)
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", goalMemoryNum(w.Sequence), "--reason", "明确核对当前独立程序和审查证据后批准")
	after := f.get(t, id)
	if after.State != task.Active || after.Revision != v.Revision || after.Completion != nil || after.Workflow == nil || !after.Workflow.Finished || after.Workflow.FinishState != "completed" ||
		after.Workflow.Verification.ReviewRunID != r.ReviewRunID {
		t.Fatal("原工作流批准不等同Task验收")
	}
	assertPrefix(prefix)
	f.run(t, cli.ExitFailed, "task", "complete", string(id), "--revision", goalMemoryNum(after.Revision), "--run", string(r.WorkerRunID), "--goal-handoff", file, "--sequence-digest", seq)
	f.run(t, 0, "task", "complete", string(id), "--revision", goalMemoryNum(after.Revision), "--run", string(r.ReviewRunID), "--goal-handoff", file, "--sequence-digest", seq)
	completed := f.get(t, id)
	if completed.State != task.Completed || completed.Revision != after.Revision+1 || completed.Completion == nil ||
		completed.Completion.RunID != r.ReviewRunID || completed.Completion.WorkflowID != w.WorkflowID || completed.Completion.EvidenceRef == nil {
		t.Fatal("Task没有独立原验收证据", completed)
	}
	assertPrefix(prefix + 1)
	if f.counts() != before {
		t.Fatal("人审或冷核触发额外模型")
	}
	t.Logf("真实批次%s Task=%s ReviewRun=%s revision=%d prefix=%d，Git=%s，当前共享标准重新通过。", name, id, r.ReviewRunID, completed.Revision, prefix+1, head)
	return completed
}

// 独立共享准备：只执行首批、真实捕获来源并将后批准备到原号；不派发后批。
// 另一测试可在该自然窗口真实撤销候选，不需要伪造数据库记录。
func prepareGoalMemoryReferenceE2E(t *testing.T) *preparedGoalMemoryReferenceE2E {
	t.Helper()
	return prepareGoalMemoryReferenceWithFixtureE2E(t, newGoalMemoryReferenceFixture(t))
}

// 新的原生宿主验收可在任何任务/运行前选择临时 HOME 内的默认状态根及用户配置。
// 原 B51 包装入口、准备、审批、物理请求与证据断言保持不变。
func prepareGoalMemoryReferenceWithFixtureE2E(t *testing.T, f *goalMemoryReferenceFixture) *preparedGoalMemoryReferenceE2E {
	t.Helper()
	t.Setenv("YIFOLD_E2E_SIGNAL_KEY", "e2e-task-fixture")
	g := &preparedGoalMemoryReferenceE2E{f: f, scope: f.scope, criterion: goalMemorySharedCriterionID}
	ctx := t.Context()
	svc := app.Service{}
	statements := []string{"Double 重构为乘法后对正数、零、负数准确返回两倍", "Triple 重构为乘法后对正数、零、负数准确返回三倍", "两个子包共同通过独立全工程检查"}
	goals := []string{"将 Double 原等价加法实现重构为乘法", "将 Triple 原等价加法实现重构为乘法"}
	ids := []string{"double", "triple", "integration"}
	checks := []string{"double-test", "triple-test", "all-test"}
	g.goal = twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", "重构两个独立 Go 数值函数并保持完整工程行为",
		"--accept", statements[0], "--check", checks[0], "--criterion-id", ids[0],
		"--accept", statements[1], "--check", checks[1], "--criterion-id", ids[1],
		"--accept", statements[2], "--check", checks[2], "--criterion-id", ids[2]))
	for i := 0; i < 2; i++ {
		child := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", goals[i], "--accept", statements[i], "--check", checks[i], "--criterion-id", ids[i],
			"--accept", goalMemorySharedStatement, "--check", goalMemorySharedCheck, "--criterion-id", g.criterion))
		plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(child.ID), "--expected-revision", "0", "--max-model-requests", "5"))
		saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", string(child.ID), "--task-revision", "1", "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "5"))
		if saved.Revision != 1 || plan.TaskID != child.ID || plan.TaskRevision != child.Revision || len(child.Definition.Criteria) != 2 {
			t.Fatal("精确冻结两标准子计划")
		}
		if i == 0 {
			g.source, g.sourcePlan = child, plan
		} else {
			g.target, g.targetPlan = child, plan
		}
	}
	work := t.TempDir()
	g.previousFile = filepath.Join(work, "previous.json")
	g.currentFile = filepath.Join(work, "current.json")
	g.previous = f.run(t, 0, "task", "build-goal-sequence", string(g.goal.ID), "--task-revision", "1", "--handoff", "--item", "double:"+string(g.source.ID)+":1:1")
	if err := os.WriteFile(g.previousFile, g.previous, 0600); err != nil {
		t.Fatal(err)
	}
	first := twoRoundJSON[app.GoalHandoff](t, g.previous)
	if first.Checkpoint.AcceptedPrefix != 0 || first.Checkpoint.Total != 1 || first.Checkpoint.TaskID != g.source.ID {
		t.Fatal("旧批只有首项")
	}
	if _, err := svc.PreviewTaskMemory(ctx, g.scope, app.TaskMemorySelection{TaskID: g.source.ID, Revision: g.source.Revision, CriterionID: g.criterion}); err == nil {
		t.Fatal("未验收源可以捕获")
	}
	a, err := svc.ReviewGoalNextAdmission(ctx, g.scope, g.previous)
	if err != nil || a.Admission.TaskID != g.source.ID {
		t.Fatal("原首批审阅", err)
	}
	if _, err := svc.PrepareGoalNextTask(ctx, g.scope, g.previous, app.GoalNextPreparation{TaskID: g.source.ID, SequenceDigest: first.Checkpoint.SequenceDigest, PlanDigest: g.sourcePlan.Digest, ConfigFingerprint: a.Admission.ConfigFingerprint}); err != nil {
		t.Fatal(err)
	}
	loc, err := svc.LocatePreparedGoalNext(ctx, g.scope, g.previous)
	if err != nil || loc.AttachedBeforeDispatch {
		t.Fatal("首批原准备", err)
	}
	f.run(t, cli.ExitApproval, "task", "start-goal-next", string(g.source.ID), "--goal-handoff", g.previousFile, "--sequence-digest", loc.SequenceDigest, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision))
	pending := f.get(t, g.source.ID)
	g.assertCalls(t, 2, 0, 0, 0)
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil {
		t.Fatal("首批原文件待审批")
	}
	f.approve(t, pending, 0)
	g.assertCalls(t, 3, 2, 0, 0)
	completed := g.accept(t, g.source.ID, g.previousFile, g.previous, first.Checkpoint.SequenceDigest, "double", 0)
	g.source = completed.Task
	oldDone, err := svc.RefreshGoalHandoff(ctx, g.scope, g.previous)
	if err != nil || oldDone.Checkpoint.Status != "listed_tasks_accepted" || oldDone.Checkpoint.AcceptedPrefix != 1 || oldDone.Checkpoint.SequenceDigest != first.Checkpoint.SequenceDigest {
		t.Fatal("旧批真实完整accepted prefix", err)
	}
	g.previous, err = json.Marshal(oldDone)
	if err != nil {
		t.Fatal(err)
	}
	// 单独保存旧已验收检查点，不变更原一号导出文件。
	g.previousFile = filepath.Join(work, "accepted-previous.json")
	if err := os.WriteFile(g.previousFile, g.previous, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := svc.ReadTaskMemoryStatus(ctx, g.scope, g.source.ID)
	if err != nil || s.Status != app.TaskMemoryUncaptured || s.TaskRevision != g.source.Revision {
		t.Fatal("未明示存记忆却已有资格或候选", s, err)
	}
	selection := app.TaskMemorySelection{TaskID: g.source.ID, Revision: g.source.Revision, CriterionID: g.criterion}
	expired := selection
	expired.TTL = time.Nanosecond
	expiredReview, err := svc.PreviewTaskMemory(ctx, g.scope, expired)
	if err != nil || !expiredReview.ExpiresAt.Before(time.Now()) {
		t.Fatal("真实首批终态+1ns明确到期的原预览", err)
	}
	if _, err := svc.CaptureTaskMemory(ctx, g.scope, expired, expiredReview.Digest); err == nil {
		t.Fatal("已到期捕获被接受")
	}
	g.capture, err = svc.PreviewTaskMemory(ctx, g.scope, selection)
	if err != nil || g.capture.Source.TaskID != g.source.ID || g.capture.Source.TaskRevision != g.source.Revision || g.capture.Source.CriterionID != g.criterion ||
		g.capture.Source.ReviewRunID != string(g.source.Completion.RunID) || g.capture.Source.ReviewSequence != g.source.Completion.Sequence ||
		g.capture.Source.ReviewEventHash != g.source.Completion.EventHash || g.capture.Source.EvidenceSHA256 != g.source.Completion.EvidenceRef.SHA256 ||
		!contract.ValidEvidenceDigest(g.capture.Digest) {
		t.Fatal("捕获预览非原真实独审已验收来源", err)
	}
	if _, err := svc.CaptureTaskMemory(ctx, g.scope, selection, goalMemoryRefSHA([]byte("wrong capture"))); err == nil {
		t.Fatal("错捕获确认")
	}
	s, err = svc.ReadTaskMemoryStatus(ctx, g.scope, g.source.ID)
	if err != nil || s.Status != app.TaskMemoryUncaptured {
		t.Fatal("错/过期确认已写记忆", s, err)
	}
	g.candidate, err = svc.CaptureTaskMemory(ctx, g.scope, selection, g.capture.Digest)
	if err != nil || g.candidate.ID != g.capture.CandidateID || g.candidate.RunID != g.capture.Source.ReviewRunID || g.candidate.Status != memory.StatusActive ||
		!g.candidate.ExpiresAt.Equal(g.capture.ExpiresAt) || !g.candidate.ExpiresAt.Equal(g.candidate.CreatedAt.Add(memory.DefaultTTL)) {
		t.Fatal("明确原独审捕获不符", g.candidate, err)
	}
	historical, err := svc.ReviewTaskMemoryReference(ctx, g.scope, g.source.ID, g.source.Revision, g.criterion, "", false)
	if err != nil || historical.Source != g.capture.Source || historical.CandidateID != g.candidate.ID || historical.Guidance != nil ||
		!historical.ExpiresAt.Equal(g.candidate.ExpiresAt) || !contract.ValidEvidenceDigest(historical.Digest) {
		t.Fatal("实际单条历史来源冷读不符", err)
	}
	historicalGuidance, err := svc.ReviewTaskMemoryReference(ctx, g.scope, g.source.ID, g.source.Revision, g.criterion, historical.Digest, true)
	if err != nil || historicalGuidance.Guidance == nil || historicalGuidance.Guidance.CriterionID != g.criterion ||
		historicalGuidance.Guidance.Statement != goalMemorySharedStatement || !historicalGuidance.Guidance.Required ||
		!reflect.DeepEqual(historicalGuidance.Guidance.CheckIDs, []string{goalMemorySharedCheck}) {
		t.Fatal("原独审单条标准的明确审阅", err)
	}
	t.Logf("原已验收共享标准 %s captured candidate=%s review=%s expiry=%s；原过期/错确认均拒。", g.criterion, g.candidate.ID, g.candidate.RunID, g.candidate.ExpiresAt.UTC())
	next, err := svc.ExtendAcceptedGoalSequence(ctx, g.scope, g.previous, []app.GoalSequenceItem{{TaskID: g.target.ID, CriterionID: "triple", TaskRevision: 1, DefinitionRevision: 1}})
	if err != nil || next.Checkpoint.AcceptedPrefix != 1 || next.Checkpoint.Total != 2 || next.Checkpoint.TaskID != g.target.ID || next.Checkpoint.SequenceDigest == oldDone.Checkpoint.SequenceDigest ||
		!reflect.DeepEqual(next.Sequence.Candidates[:1], oldDone.Sequence.Candidates) {
		t.Fatal("新批必须保持旧完全验收前缀", next, err)
	}
	g.current, err = json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(g.currentFile, g.current, 0600); err != nil {
		t.Fatal(err)
	}
	eval, err := svc.ReviewGoalNextMemoryFromHandoff(ctx, g.scope, g.current, g.previous, "", g.criterion, false)
	if err != nil || eval.Preview.TaskID != g.target.ID || eval.MemoryEvaluation == nil || eval.MemoryEvaluation.Status != "aligned_reference_only" ||
		eval.MemoryEvaluation.CandidateID != g.candidate.ID || len(eval.MemoryEvaluation.MatchedSources) != 1 || eval.MemoryEvaluation.MatchedSources[0] != g.capture.Source ||
		eval.MemoryEvaluation.Lineage == nil || eval.MemoryEvaluation.Lineage.PreviousSequenceDigest != oldDone.Checkpoint.SequenceDigest ||
		eval.MemoryEvaluation.Lineage.CurrentSequenceDigest != next.Checkpoint.SequenceDigest || eval.MemoryCriterion == nil || eval.MemoryCriterion.Status != "aligned_reference_only" || len(eval.MemoryGuidance) != 0 {
		t.Fatal("跨批共享标准只有一条参考", eval, err)
	}
	if _, err := svc.ReviewGoalNextMemoryFromHandoff(ctx, g.scope, g.current, g.previous, goalMemoryRefSHA([]byte("wrong reference")), g.criterion, true); err == nil {
		t.Fatal("旧错摘要可展示指导")
	}
	guidance, err := svc.ReviewGoalNextMemoryFromHandoff(ctx, g.scope, g.current, g.previous, eval.MemoryEvaluation.Digest, g.criterion, true)
	if err != nil || len(guidance.MemoryGuidance) != 1 || guidance.MemoryGuidance[0].CriterionID != g.criterion || guidance.MemoryGuidance[0].Statement != goalMemorySharedStatement ||
		!reflect.DeepEqual(guidance.MemoryGuidance[0].CheckIDs, []string{goalMemorySharedCheck}) || !guidance.MemoryGuidance[0].Required {
		t.Fatal("精确原共享指导展示不符", guidance, err)
	}
	prep := app.GoalNextPreparation{TaskID: g.target.ID, SequenceDigest: next.Checkpoint.SequenceDigest, PlanDigest: g.targetPlan.Digest, ConfigFingerprint: eval.Admission.ConfigFingerprint}
	prepared, err := svc.PrepareGoalNextTask(ctx, g.scope, g.current, prep)
	if err != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.ID != g.target.ID {
		t.Fatal("后批原号准备，不自动启动", err)
	}
	g.loc, err = svc.LocatePreparedGoalNext(ctx, g.scope, g.current)
	if err != nil || g.loc.AttachedBeforeDispatch || g.loc.TaskID != g.target.ID || g.loc.TaskRevision != prepared.Revision {
		t.Fatal("下一批原准备冷定位", err)
	}
	g.review, err = svc.ReviewPreparedGoalWorkerMemory(ctx, g.scope, g.current, g.previous, g.criterion)
	ref := g.review.Reference
	if err != nil || !contract.ValidEvidenceDigest(ref.Digest) || !contract.ValidEvidenceDigest(g.review.MaterialSHA256) ||
		ref.CandidateID != g.candidate.ID || ref.Source != g.capture.Source || ref.SourceReferenceDigest != historical.Digest || !ref.ExpiresAt.Equal(g.candidate.ExpiresAt) || ref.CriterionID != g.criterion ||
		ref.Lineage.Predecessor.TaskID != g.source.ID || ref.Lineage.Predecessor.TaskRevision != g.source.Revision ||
		ref.Lineage.Predecessor.WorkflowID != g.source.WorkflowBinding.WorkflowID || ref.Lineage.Predecessor.ReviewRunID != g.capture.Source.ReviewRunID ||
		ref.Lineage.Predecessor.ReviewSequence != g.capture.Source.ReviewSequence || ref.Lineage.Predecessor.ReviewEventHash != g.capture.Source.ReviewEventHash ||
		ref.Lineage.Predecessor.AcceptanceDigest != g.capture.Source.AcceptanceDigest || ref.Lineage.Predecessor.EvidenceSHA256 != g.capture.Source.EvidenceSHA256 ||
		ref.Lineage.PreviousSequenceDigest != oldDone.Checkpoint.SequenceDigest || ref.Lineage.AcceptedPrefix != 1 ||
		ref.TargetTaskID != g.target.ID || string(ref.TargetWorkflowID) != g.loc.WorkflowID || ref.TargetPreparedRevision != g.loc.TaskRevision || ref.TargetPlan != g.loc.Plan ||
		ref.TargetDefinitionSHA256 != prepared.WorkflowBinding.DefinitionArtifact.SHA256 || ref.TargetAcceptanceDigest != g.target.Definition.AcceptanceDigest ||
		ref.TargetConfigFingerprint != g.scope.Config.Fingerprint() || ref.Lineage.CurrentSequenceDigest != g.loc.SequenceDigest || ref.StatementSHA256 != goalMemoryRefSHA([]byte(goalMemorySharedStatement)) {
		t.Fatal("原已准备参考摘要未固定来源/目标", g.review, err)
	}
	if _, err := svc.ReviewPreparedGoalWorkerMemory(ctx, g.scope, g.current, g.current, g.criterion); err == nil {
		t.Fatal("错前驱交接被允许")
	}
	if _, err := svc.ReviewPreparedGoalWorkerMemory(ctx, g.scope, g.current, g.previous, "triple"); err == nil {
		t.Fatal("后批独有标准伪装历史")
	}
	opts := app.PreparedTaskFirstStartOptions{Revision: g.loc.TaskRevision, WorkflowID: app.WorkflowID(g.loc.WorkflowID), DefinitionRevision: g.loc.Plan.DefinitionRevision}
	if _, err := svc.StartGoalNextTaskWorkflowWithMemoryReference(ctx, g.scope, g.target.ID, opts, g.current, g.current, g.loc.SequenceDigest, g.criterion, ref.Digest); err == nil {
		t.Fatal("错误前驱的历史首启被允许")
	}
	if _, err := svc.StartGoalNextTaskWorkflowWithMemoryReference(ctx, g.scope, g.target.ID, opts, g.current, g.previous, g.loc.SequenceDigest, "triple", ref.Digest); err == nil {
		t.Fatal("错误标准的历史首启被允许")
	}
	if _, err := g.startReference(ctx, goalMemoryRefSHA([]byte("wrong prepared memory proof"))); err == nil {
		t.Fatal("错原首启参考摘要派发")
	}
	if after := f.get(t, g.target.ID); !reflect.DeepEqual(after, prepared) {
		t.Fatal("错误参考启动改写原准备")
	}
	g.assertCalls(t, 3, 2, 0, 0)
	f.expectMemory(t, g.review)
	t.Logf("跨批原准备 %s workflow=%s ref=%s material=%s；未读任何其他历史正文、无后批调用。", g.target.ID, g.loc.WorkflowID, ref.Digest, g.review.MaterialSHA256)
	return g
}

// 独立读原Run创建的内容寻址前情，核验真实摘要和完整选中材料，不接纳模型自报。
func (g *preparedGoalMemoryReferenceE2E) priorArtifact(t *testing.T, id domain.RunID, want bool) []byte {
	t.Helper()
	actual, err := (app.Service{}).Inspect(t.Context(), g.scope.Workspace, g.scope.StateDir, g.scope.Config, id, true)
	if err != nil || len(actual.Events) == 0 || actual.Events[0].Type != domain.EventRunCreated {
		t.Fatal("原Run冷Journal", id, err)
	}
	var p struct {
		PriorContextRef *contract.Ref `json:"prior_context_ref"`
	}
	if json.Unmarshal(actual.Events[0].Payload, &p) != nil {
		t.Fatal("原Run创建无法解析")
	}
	ref := p.PriorContextRef
	if !want && ref == nil {
		return nil
	}
	if ref == nil || !contract.ValidEvidenceDigest(ref.SHA256) || ref.MediaType != "text/plain" || ref.Bytes <= 0 || ref.Bytes > 16<<10 {
		t.Fatal("真实前情制品格式不符", id, ref)
	}
	digest := strings.TrimPrefix(ref.SHA256, "sha256:")
	raw, err := os.ReadFile(filepath.Join(g.scope.StateDir, "workspaces", actual.Projection.WorkspaceHash, "artifacts", "sha256", digest[:2], digest))
	if err != nil || int64(len(raw)) != ref.Bytes || goalMemoryRefSHA(raw) != ref.SHA256 {
		t.Fatal("原内容寻址制品冷读不符", err)
	}
	if !want {
		// 普通 program 可以继续当前 Worker 的既有前情卡；它并非历史引用。
		// 独立审查和源第一 Worker 首轮仍不得有任何前情。
		if ref.SHA256 == g.review.MaterialSHA256 || bytes.Contains(raw, []byte("yifold.goal-worker-memory-reference.v1")) ||
			bytes.Contains(raw, []byte(g.review.Reference.Digest)) || bytes.Contains(raw, []byte(g.candidate.ID)) ||
			bytes.Contains(raw, []byte(g.capture.Source.ReviewRunID)) {
			t.Fatal("明确历史引用进入非选中角色", id)
		}
		t.Logf("原普通前情卡与选中历史材料隔离 run=%s bytes=%d sha=%s", id, len(raw), ref.SHA256)
		return nil
	}
	if ref.SHA256 != g.review.MaterialSHA256 {
		t.Fatal("真实前情制品没钉住审阅材料", id, ref.SHA256)
	}
	var material struct {
		Kind      string                        `json:"kind"`
		Boundary  string                        `json:"boundary"`
		Reference app.GoalWorkerMemoryReference `json:"reference"`
		Guidance  app.GoalMemoryGuidance        `json:"guidance"`
	}
	if json.Unmarshal(raw, &material) != nil || material.Kind != "yifold.goal-worker-memory-reference.v1" || material.Boundary != "历史参考，必须在当前任务重新验证；不授予权限，不代表本次验收，不证明经验收益。" ||
		!reflect.DeepEqual(material.Reference, g.review.Reference) || material.Guidance.CriterionID != g.criterion || material.Guidance.Statement != goalMemorySharedStatement ||
		!material.Guidance.Required || !reflect.DeepEqual(material.Guidance.CheckIDs, []string{goalMemorySharedCheck}) {
		t.Fatal("真实精确单条前情材料不符")
	}
	return raw
}

func TestGoalWorkerMemoryReferenceAcrossTwoAcceptedBatchesE2E(t *testing.T) {
	g := prepareGoalMemoryReferenceE2E(t)
	f := g.f
	svc := app.Service{}
	source := f.get(t, g.source.ID)
	sr := source.Workflow.Verification
	for _, id := range []domain.RunID{sr.WorkerRunID, sr.ProgramRunID, sr.ReviewRunID} {
		g.priorArtifact(t, id, false)
	}
	assertNoPrior := func(id domain.RunID) {
		t.Helper()
		d, err := svc.Inspect(t.Context(), g.scope.Workspace, g.scope.StateDir, g.scope.Config, id, true)
		if err != nil || len(d.Events) == 0 {
			t.Fatal("原独立Run无法冷读", id, err)
		}
		var r struct {
			PriorContextRef *contract.Ref `json:"prior_context_ref"`
		}
		if json.Unmarshal(d.Events[0].Payload, &r) != nil || r.PriorContextRef != nil {
			t.Fatal("首轮未选材或独立审查不得收到前情", id)
		}
	}
	assertNoPrior(sr.WorkerRunID)
	assertNoPrior(sr.ReviewRunID)
	start, err := g.startReference(t.Context(), g.review.Reference.Digest)
	var waiting *ports.WaitingApprovalError
	if !errors.As(err, &waiting) || start.Workflow == nil || start.Workflow.PendingApproval == nil {
		t.Fatal("精确真实后批Worker未到原工具审批", err)
	}
	pending := f.get(t, g.target.ID)
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.WorkflowBinding == nil || !pending.WorkflowBinding.Attached ||
		pending.WorkflowBinding.GoalSequenceDigest != g.loc.SequenceDigest || pending.Workflow.WorkflowID != g.loc.WorkflowID || pending.Workflow.PendingApproval.RunID != waiting.RunID {
		t.Fatal("原后批持久审批错身份")
	}
	g.assertCalls(t, 3, 2, 2, 0)
	marker, err := os.ReadFile(filepath.Join(f.workspace, "triple", "triple.go"))
	if err != nil || string(marker) != tripleBeforeSource {
		t.Fatal("原审批前后批源码不能改变", err)
	}
	runID := pending.Workflow.PendingApproval.RunID
	raw := g.priorArtifact(t, runID, true)
	for _, o := range f.memoryObservations() {
		if o.SHA256 != g.review.MaterialSHA256 || o.Material != string(raw) || o.Block != agent.SessionContextBlock(string(raw)) {
			t.Fatal("实际 HTTP 历史材料不是审阅原字节", o.Ordinal)
		}
	}
	if len(f.memoryObservations()) != 2 {
		t.Fatal("初次与真实read_file之后的物理请求应都带同一明确引用")
	}
	if _, err := g.startReference(t.Context(), g.review.Reference.Digest); err == nil {
		t.Fatal("同一后批首启重复引用")
	}
	if again := f.get(t, g.target.ID); !reflect.DeepEqual(again, pending) {
		t.Fatal("重复原首启变更已挂接任务")
	}
	// 跨真实 CLI 进程使用原 pending coordinates 明确批准；同一 Worker 恢复其
	// 持久前情，而不是从现在的记忆再选一次或向其他角色继承。
	f.approve(t, pending, 0)
	g.assertCalls(t, 3, 2, 3, 2)
	observed := f.memoryObservations()
	if len(observed) != 3 {
		t.Fatal("明确引用只属于同原Worker三次物理请求", len(observed))
	}
	for i, o := range observed {
		if o.Ordinal != i+1 || o.SHA256 != g.review.MaterialSHA256 || o.Material != string(raw) || o.Block != agent.SessionContextBlock(string(raw)) {
			t.Fatal("冷恢复未保持同一原前情字节", o.Ordinal)
		}
	}
	after := f.get(t, g.target.ID)
	r := after.Workflow.Verification
	if r == nil || r.WorkerRunID != runID || r.ProgramRunID == sr.ProgramRunID || r.ReviewRunID == sr.ReviewRunID || !bytes.Equal(g.priorArtifact(t, runID, true), raw) {
		t.Fatal("当前验证不得借旧Run或改写原参考")
	}
	for _, id := range []domain.RunID{r.ProgramRunID, r.ReviewRunID} {
		g.priorArtifact(t, id, false)
	}
	assertNoPrior(r.ReviewRunID)
	accepted := g.accept(t, g.target.ID, g.currentFile, g.current, g.loc.SequenceDigest, "triple", 1)
	if accepted.Completion.RunID != r.ReviewRunID {
		t.Fatal("下一Task未用本次独审")
	}
	if _, err := g.startReference(t.Context(), g.review.Reference.Digest); err == nil {
		t.Fatal("旧后批引用重复派发")
	}
	sourceAfter := f.get(t, g.source.ID)
	if !reflect.DeepEqual(sourceAfter, source) {
		t.Fatal("后批不能重写已验收前驱")
	}
	status, err := svc.ReadTaskMemoryStatus(t.Context(), g.scope, g.source.ID)
	if err != nil || status.Status != memory.StatusActive || status.CandidateID != g.candidate.ID || status.ExpiresAt == nil || !status.ExpiresAt.Equal(g.candidate.ExpiresAt) {
		t.Fatal("历史参考不修改原候选或续期", status, err)
	}
	stored, err := svc.InspectMemory(t.Context(), app.MemoryInspectOptions{Workspace: g.scope.Workspace, StateDir: g.scope.StateDir, Config: g.scope.Config, CandidateID: g.candidate.ID})
	if err != nil || !reflect.DeepEqual(stored.Candidate, g.candidate) {
		t.Fatal("明确历史参考不得改动原候选字段/证据", err)
	}
	final, err := svc.ReadGoalHandoffInspection(t.Context(), g.scope, g.current)
	if err != nil || final.Progress.Preview.AcceptedPrefix != 2 || final.Progress.Preview.Status != "listed_tasks_accepted" || final.Coverage.UncoveredRequiredCriteria != 1 {
		t.Fatal("两轮独立验收后的清单/目标差异", final, err)
	}
	goal := f.get(t, g.goal.ID)
	if goal.State != task.Active || goal.Revision != g.goal.Revision || goal.Completion != nil {
		t.Fatal("目标不可自动验收")
	}
	g.assertCalls(t, 3, 2, 3, 2)
	t.Logf("实际旧批→新批：唯一明确共享参考 %s materialSHA=%s bytes=%d，后批原Worker三次本机HTTP同一原文；两程序/独审均当前重新验证，两个明确Task验收，prefix2/2仍父目标active；10物理loopback替身，0真实LLM/外网、不声称收益。", g.criterion, g.review.MaterialSHA256, len(raw))
}
