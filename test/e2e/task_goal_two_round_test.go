//go:build e2e

// [INPUT]: 真实 CLI 进程、同一个隔离 Git/Go 工作区、两个独立子任务及有界环回模型替身。
// [OUTPUT]: 核验原交接冷定位、逐项程序验证/独立审查/Git 交付及两级人工验收，不把未列标准当成目标通过。
// [POS]: 仅 e2e 标签下使用临时合成工程；不连接真实模型、真实仓库或外部服务。
package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// twoRoundProgramJournal 独立冷读程序 Run 的全部固定命令，不把报告通过标志当作命令证明。
func twoRoundProgramJournal(t *testing.T, f *twoRoundGoalFixture, cfg config.Config, runID domain.RunID) {
	t.Helper()
	refactorProgramJournal(t, f, cfg, runID, []string{"./double", "./triple", "./..."})
}
func refactorProgramJournal(t *testing.T, f *twoRoundGoalFixture, cfg config.Config, runID domain.RunID, targets []string) {
	t.Helper()
	inspected, err := (app.Service{}).Inspect(t.Context(), f.workspace, f.state, cfg, runID, true)
	if err != nil || inspected.Projection.ID != runID || inspected.Projection.State != domain.RunCompleted ||
		!inspected.Projection.VerificationSucceeded || inspected.Projection.LastMutationSeq != 0 {
		t.Fatal("原程序Run未核实成功", runID, err)
	}
	indices := map[domain.OperationID]int{}
	succeeded := map[domain.OperationID]bool{}
	finished := 0
	for _, event := range inspected.Events {
		switch event.Type {
		case domain.EventModelRequestStarted:
			t.Fatal("固定程序阶段不应有模型请求", event.Seq)
		case domain.EventVerificationCommandProposed:
			var proposed struct {
				CommandIndex int `json:"command_index"`
				Arguments    struct {
					Argv []string `json:"argv"`
				} `json:"arguments"`
			}
			i := len(indices)
			if json.Unmarshal(event.Payload, &proposed) != nil || i >= len(targets) ||
				proposed.CommandIndex != i || event.OperationID == nil || len(proposed.Arguments.Argv) != 3 ||
				filepath.Base(proposed.Arguments.Argv[0]) != "go" || proposed.Arguments.Argv[1] != "test" ||
				proposed.Arguments.Argv[2] != targets[i] {
				t.Fatal("程序命令与冻结原三项检查不符", event.Seq, proposed)
			}
			if _, seen := indices[*event.OperationID]; seen {
				t.Fatal("固定检查原操作重复")
			}
			indices[*event.OperationID] = i
			t.Logf("program=%s fixed_check[%d]=go test %s proposed_seq=%d", runID, i, targets[i], event.Seq)
		case domain.EventOperationSucceeded:
			if event.OperationID == nil {
				t.Fatal("程序成功缺原操作ID")
			}
			index, found := indices[*event.OperationID]
			if !found || succeeded[*event.OperationID] {
				t.Fatal("程序成功没有唯一原命令", event.Seq)
			}
			succeeded[*event.OperationID] = true
			t.Logf("program=%s fixed_check[%d]=go test %s succeeded_seq=%d", runID, index, targets[index], event.Seq)
		case domain.EventOperationFailed, domain.EventOperationCancelled:
			t.Fatal("真实程序检查出现失败或取消", event.Seq)
		case domain.EventVerificationFinished:
			var result domain.VerificationFinishedPayload
			if json.Unmarshal(event.Payload, &result) != nil || !result.OK {
				t.Fatal("程序没有真实成功验证终态", event.Seq)
			}
			finished++
		}
	}
	if len(indices) != len(targets) || len(succeeded) != len(targets) || finished != 1 {
		t.Fatal("三条固定命令证据不完整", indices, succeeded, finished)
	}
}

func twoRoundJSON[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("无法读取原 CLI JSON: %v", err)
	}
	return value
}

func TestGoalTwoReviewedCodingRoundsAcrossCLI(t *testing.T) {
	f := newTwoRoundGoalFixture(t)
	cfg, err := config.Load(f.config, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	number := func(value uint64) string { return strconv.FormatUint(value, 10) }
	assertCalls := func(dw, dr, tw, tr int) {
		t.Helper()
		c := f.counts()
		if c.DoubleWorker != dw || c.DoubleReview != dr || c.TripleWorker != tw || c.TripleReview != tr {
			t.Fatalf("环回物理请求不符合原授权: %+v, want [%d,%d,%d,%d]", c, dw, dr, tw, tr)
		}
	}
	type child struct {
		name, goal, statement, check, criterion, beforeSource, source string
		task                                                          app.Task
		plan                                                          app.TaskPlan
		saved                                                         app.WorkflowDefinition
		accepted                                                      app.TaskView
		candidate                                                     string
	}
	children := []child{
		{name: "double", goal: "将 Double 原等价加法实现重构为乘法", statement: "Double 重构为乘法后对正数、零、负数准确返回两倍", check: "double-test", criterion: "double", beforeSource: doubleBeforeSource, source: doubleSource},
		{name: "triple", goal: "将 Triple 原等价加法实现重构为乘法", statement: "Triple 重构为乘法后对正数、零、负数准确返回三倍", check: "triple-test", criterion: "triple", beforeSource: tripleBeforeSource, source: tripleSource},
	}
	goal := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", "重构两个独立 Go 数值函数并保持完整工程行为",
		"--accept", children[0].statement, "--check", children[0].check, "--criterion-id", children[0].criterion,
		"--accept", children[1].statement, "--check", children[1].check, "--criterion-id", children[1].criterion,
		"--accept", "两个子包共同通过独立全工程检查", "--check", "all-test", "--criterion-id", "integration"))
	if goal.ID == "" || goal.Revision != 1 || goal.State != task.Active || goal.WorkflowBinding != nil ||
		goal.Completion != nil || len(goal.Definition.Criteria) != 3 {
		t.Fatal("原目标未冻结", goal)
	}
	for i := range children {
		c := &children[i]
		c.task = twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", c.goal, "--accept", c.statement, "--check", c.check, "--criterion-id", c.criterion))
		if c.task.ID == "" || c.task.ID == goal.ID || c.task.Revision != 1 || c.task.State != task.Active ||
			c.task.WorkspaceHash != goal.WorkspaceHash || c.task.WorkflowBinding != nil || c.task.Completion != nil {
			t.Fatal("错误子任务身份或非独立未启动任务", c.task)
		}
		c.plan = twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(c.task.ID),
			"--expected-revision", "0", "--max-model-requests", "5"))
		if c.plan.TaskID != c.task.ID || c.plan.TaskRevision != 1 || c.plan.ExpectedDefinitionRevision != 0 ||
			!contract.ValidEvidenceDigest(c.plan.Digest) || c.plan.Definition.MaxModelRequests != 5 || len(c.plan.Definition.Nodes) != 4 {
			t.Fatal("子任务审阅计划未绑定原身份/四阶段/预算", c.plan)
		}
		c.saved = twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", string(c.task.ID),
			"--task-revision", "1", "--expected-revision", "0", "--plan-digest", c.plan.Digest, "--max-model-requests", "5"))
		if c.saved.Revision != 1 || c.saved.ID != c.plan.Definition.ID || c.saved.MaxModelRequests != 5 {
			t.Fatal("保存计划 drift", c.saved)
		}
	}
	if children[0].task.ID == children[1].task.ID || children[0].plan.Digest == children[1].plan.Digest {
		t.Fatal("两个独立子任务/原计划不可混同")
	}
	assertCalls(0, 0, 0, 0)

	// 仅 CLI stdout 导出原交接，测试操作者保存独立临时 JSON。
	// 第三个必需验收标准有固定配置，但明确未列入本次两项清单。
	args := []string{"task", "build-goal-sequence", string(goal.ID), "--task-revision", "1", "--handoff"}
	for _, c := range children {
		args = append(args, "--item", c.criterion+":"+string(c.task.ID)+":1:1")
	}
	raw := f.run(t, 0, args...)
	initial := twoRoundJSON[app.GoalHandoff](t, raw)
	digest := initial.Checkpoint.SequenceDigest
	if initial.Checkpoint.Status != "review_required" || initial.Checkpoint.TaskID != children[0].task.ID ||
		initial.Checkpoint.AcceptedPrefix != 0 || initial.Checkpoint.Total != 2 ||
		initial.Checkpoint.GoalTaskID != goal.ID || initial.Checkpoint.GoalRevision != 1 ||
		!contract.ValidEvidenceDigest(digest) || len(initial.Sequence.Candidates) != 2 {
		t.Fatal("首次只读交接不是原清单当前首项", initial)
	}
	for i, entry := range initial.Sequence.Candidates {
		c := children[i]
		if entry.TaskID != c.task.ID || entry.CriterionID != c.criterion || entry.Plan.Digest != c.plan.Digest ||
			entry.Plan.TaskRevision != 1 || entry.Plan.DefinitionRevision != 1 {
			t.Fatal("交接不匹配原已审任务/计划", entry)
		}
	}
	handoffs := t.TempDir()
	originalFile := filepath.Join(handoffs, "initial.json")
	if err := os.WriteFile(originalFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	handoffFile := originalFile
	assertProgress := func(prefix int, status string, selected app.TaskID) app.GoalProgressView {
		t.Helper()
		p := twoRoundJSON[app.GoalProgressView](t, f.run(t, 0, "task", "resume-goal-handoff", handoffFile, "--progress"))
		if !p.Preview.ReviewOnly || p.Preview.Status != status || p.Preview.GoalTaskID != goal.ID ||
			p.Preview.GoalRevision != goal.Revision || p.Preview.SequenceDigest != digest ||
			p.Preview.AcceptedPrefix != prefix || p.Preview.Total != 2 || p.Preview.TaskID != selected || len(p.Items) != 2 {
			t.Fatal("当前目标前缀或原位置不正确", p)
		}
		for i, item := range p.Items {
			want := "not_evaluated"
			if i < prefix {
				want = "accepted"
			} else if i == prefix {
				want = status
			}
			if item.TaskID != children[i].task.ID || item.CriterionID != children[i].criterion ||
				item.Position != i+1 || item.Status != want {
				t.Fatal("错误清单项状态/身份", item, want)
			}
		}
		return p
	}
	checkUnstarted := func(id app.TaskID) {
		t.Helper()
		v := f.get(t, id)
		if v.State != task.Active || v.Revision != 1 || v.WorkflowBinding != nil ||
			v.Workflow != nil || v.Completion != nil || len(v.Assignments) != 0 {
			t.Fatal("未明确准备/启动的任务被提前推进", v)
		}
		for _, c := range children {
			if c.task.ID == id {
				got, err := os.ReadFile(filepath.Join(f.workspace, c.name, c.name+".go"))
				if err != nil || string(got) != c.beforeSource {
					t.Fatal("未启动子任务原源码提前变化", c.name, err, string(got))
				}
			}
		}
	}
	// 另一个同配置、同状态根但不同类型/位置的真实工作区必须拒旧交接。
	foreign := f.taskCLI
	foreign.workspace = t.TempDir()
	foreign.run(t, cli.ExitFailed, "task", "resume-goal-handoff", originalFile, "--progress")
	assertProgress(0, "review_required", children[0].task.ID)
	checkUnstarted(children[0].task.ID)
	checkUnstarted(children[1].task.ID)
	assertCalls(0, 0, 0, 0)

	parentHead := f.initialHead
	runs := map[domain.RunID]bool{}
	for i := range children {
		c := &children[i]
		id := string(c.task.ID)
		before := f.counts()
		gate := twoRoundJSON[app.GoalNextAdmission](t, f.run(t, 0, "task", "review-goal-next", handoffFile))
		if gate.Preview.Status != "review_required" || gate.Preview.TaskID != c.task.ID || gate.Preview.AcceptedPrefix != i ||
			gate.Preview.SequenceDigest != digest || gate.Admission.TaskID != c.task.ID ||
			gate.Admission.Anchor.Digest != c.plan.Digest || gate.Admission.Anchor.TaskRevision != 1 ||
			gate.Admission.Anchor.DefinitionRevision != 1 || gate.Admission.MaxModelRequests != 5 || gate.Admission.ConfigFingerprint == "" {
			t.Fatal("只读准入不是本次原任务/计划/额度", gate)
		}
		prepareArgs := func(selected string) []string {
			return []string{"task", "prepare-goal-next", handoffFile, "--task-id", selected, "--sequence-digest", digest,
				"--plan-digest", c.plan.Digest, "--config-fingerprint", gate.Admission.ConfigFingerprint}
		}
		f.run(t, cli.ExitFailed, prepareArgs(string(children[1-i].task.ID))...)
		binding := twoRoundJSON[task.WorkflowBinding](t, f.run(t, 0, prepareArgs(id)...))
		if binding.WorkflowID == "" || binding.Attached || binding.AuthorizedRevision != 1 ||
			binding.DefinitionRevision != 1 || binding.ReviewedPlanDigest != c.plan.Digest ||
			binding.ConfigFingerprint != gate.Admission.ConfigFingerprint || binding.MaxModelRequests != 5 {
			t.Fatal("准备回执不是原冻结的一次性绑定", binding)
		}
		prepared := f.get(t, c.task.ID)
		if prepared.Revision != 2 || prepared.Workflow != nil || prepared.WorkflowBinding == nil ||
			prepared.State != task.Active || prepared.Completion != nil || prepared.WorkflowBinding.Attached {
			t.Fatal("准备阶段误创建运行", prepared)
		}
		assertProgress(i, "blocked", c.task.ID)
		// 新 CLI 进程只凭原交接找回固定首启参数，不使用当前较新修订替换。
		loc := twoRoundJSON[app.PreparedGoalTaskLocation](t, f.run(t, 0, "task", "resume-goal-handoff", handoffFile, "--locate-prepared"))
		if loc.TaskID != c.task.ID || loc.TaskRevision != prepared.Revision || loc.WorkflowID != binding.WorkflowID ||
			loc.SequenceDigest != digest || loc.Plan != gate.Admission.Anchor ||
			loc.ConfigFingerprint != binding.ConfigFingerprint || !loc.ReviewOnly || loc.AttachedBeforeDispatch {
			t.Fatal("冷定位的首启锚点漂移", loc)
		}
		if f.counts() != before {
			t.Fatal("准备/准入/冷定位调用了模型")
		}
		startArgs := func(selected, seq string) []string {
			return []string{"task", "start-goal-next", selected, "--goal-handoff", handoffFile, "--sequence-digest", seq,
				"--revision", number(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", number(loc.Plan.DefinitionRevision)}
		}
		wrongDigest := "sha256:" + strings.Repeat("e", 64)
		if wrongDigest == digest {
			t.Fatal("测试错误摘要冲突")
		}
		f.run(t, cli.ExitFailed, startArgs(id, wrongDigest)...)
		f.run(t, cli.ExitFailed, startArgs(string(children[1-i].task.ID), digest)...)
		if f.counts() != before {
			t.Fatal("错误首启派发模型")
		}
		started := twoRoundJSON[app.TaskView](t, f.run(t, cli.ExitApproval, startArgs(id, digest)...))
		if started.ID != c.task.ID || started.Workflow == nil || started.Workflow.PendingApproval == nil {
			t.Fatal("首轮 Worker 未停在原明确文件审批", started)
		}
		pending := f.get(t, c.task.ID)
		w := pending.Workflow
		if pending.Revision != 3 || pending.WorkflowBinding == nil || !pending.WorkflowBinding.Attached ||
			pending.WorkflowBinding.GoalSequenceDigest != digest ||
			w == nil || w.WorkflowID != loc.WorkflowID || w.Sequence == 0 || w.PendingApproval == nil ||
			w.ResumeIndex != 0 || w.Steps[0].RunID != w.PendingApproval.RunID ||
			w.PendingApproval.OperationID == "" || w.PendingApproval.Fingerprint == "" || pending.Completion != nil {
			t.Fatal("退出原 CLI 后未冷读到真实同一工具审批", pending)
		}
		target := filepath.Join(f.workspace, c.name, c.name+".go")
		if got, err := os.ReadFile(target); err != nil || string(got) != c.beforeSource {
			t.Fatal("未经审批已改变原源文件", err, string(got))
		}
		if i == 0 {
			assertCalls(2, 0, 0, 0)
			checkUnstarted(children[1].task.ID)
		} else {
			assertCalls(3, 2, 2, 0)
		}
		// 原首启已消费，错误序号审批不可改变原链；等操作者核对实际锚点。
		f.run(t, cli.ExitFailed, startArgs(id, digest)...)
		pendingApproval := w.PendingApproval
		f.run(t, cli.ExitFailed, "workflow", "approve", w.WorkflowID, w.Steps[0].ID,
			"--seq", number(w.Sequence+1), "--reason", "拒绝错误序号的工具确认测试",
			"--run", string(pendingApproval.RunID), "--operation", string(pendingApproval.OperationID), "--fingerprint", pendingApproval.Fingerprint)
		again := f.get(t, c.task.ID)
		if again.Workflow == nil || again.Workflow.Sequence != w.Sequence || !reflect.DeepEqual(again.Workflow.PendingApproval, pendingApproval) {
			t.Fatal("拒绝错误审批改变原事实", again)
		}
		// 这是唯一原工具授权；程序运行固定 Go 命令，独审模型只能读。
		f.approve(t, pending, 0)
		reviewed := f.get(t, c.task.ID)
		w = reviewed.Workflow
		if reviewed.State != task.Active || reviewed.Revision != pending.Revision || reviewed.Completion != nil ||
			w == nil || w.WorkflowID != loc.WorkflowID || w.Finished || w.Phase != "waiting_human" ||
			w.PendingApproval != nil || w.PendingReconcile != nil || w.ResumeIndex != 3 || len(w.Steps) != 4 ||
			w.Steps[3].ID != "accept" || len(w.Steps[3].Attempts) != 0 || w.LastRetry != nil ||
			w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed ||
			w.Verification.Evaluation.AcceptanceDigest != c.task.Definition.AcceptanceDigest {
			if w != nil && len(w.Steps) > 1 && w.Steps[1].RunID != "" {
				cfg, cfgErr := config.Load(f.config, config.Overrides{})
				if cfgErr == nil {
					inspection, inspectErr := (app.Service{}).Inspect(t.Context(), f.workspace, f.state, cfg, w.Steps[1].RunID, true)
					if inspectErr == nil {
						for _, event := range inspection.Events {
							if strings.Contains(string(event.Type), "verification_command_") || event.Type == domain.EventVerificationFinished {
								t.Logf("原程序 Journal %s seq=%d %s", event.Type, event.Seq, event.Payload)
							}
						}
					} else {
						t.Logf("原程序 Journal诊断失败: %v", inspectErr)
					}
				} else {
					t.Logf("合成配置诊断失败: %v", cfgErr)
				}
			}
			rawDiagnostic, _ := json.MarshalIndent(reviewed, "", "  ")
			t.Fatalf("真实程序与独审未停在明确人工验收门: %s", rawDiagnostic)
		}
		report := w.Verification
		twoRoundProgramJournal(t, f, cfg, report.ProgramRunID)
		expectedRunIDs := []domain.RunID{report.WorkerRunID, report.ProgramRunID, report.ReviewRunID}
		for j, runID := range expectedRunIDs {
			node := w.Steps[j]
			if runID == "" || runs[runID] || node.RunID != runID || node.State != "succeeded" ||
				len(node.Attempts) != 1 || node.Attempts[0].RunID != runID || node.Attempts[0].Terminal == nil {
				t.Fatal("实际三阶段Run必须独立且各自仅一次可信尝试", node, runID)
			}
			runs[runID] = true
		}
		if got, err := os.ReadFile(target); err != nil || string(got) != c.source {
			t.Fatal("真实已授权代码文件不符", err, string(got))
		}
		if i == 0 {
			assertCalls(3, 2, 0, 0)
			checkUnstarted(children[1].task.ID)
		} else {
			assertCalls(3, 2, 3, 2)
		}
		atGate := f.counts()
		assertProgress(i, "blocked", c.task.ID)

		// 真实程序和独审已过，但没有人工决定；另一个 CLI 显式续查原
		// 工作流只到同一人工门，不重发模型/工具，也不跳进下一个子任务。
		f.run(t, 0, "task", "continue", id, "--goal-handoff", handoffFile, "--sequence-digest", digest)
		if latest := f.get(t, c.task.ID); latest.Workflow == nil || latest.Workflow.Sequence != w.Sequence ||
			latest.Workflow.Phase != "waiting_human" || latest.Revision != reviewed.Revision {
			t.Fatal("冷继续越过人工门或重复执行", latest)
		}
		// 临时测试repo由测试操作者制作真实候选；交付核对无 Git 写权。
		head := f.commitChild(t, c.name)
		c.candidate = head
		check := func(expected int, candidate, seq string) []byte {
			return f.run(t, expected, "task", "delivery-check", id, "--head", candidate, "--expect-seq", seq)
		}
		delivery := twoRoundJSON[app.TaskDeliveryCheck](t, check(0, head, number(w.Sequence)))
		if delivery.TaskID != c.task.ID || delivery.TaskRevision != reviewed.Revision ||
			delivery.WorkflowID != w.WorkflowID || delivery.Sequence != w.Sequence || delivery.Phase != "waiting_human" ||
			delivery.Head != head || delivery.Parent != parentHead || delivery.Tree != f.git(t, "rev-parse", head+"^{tree}") ||
			delivery.WorkerRunID != report.WorkerRunID || delivery.ProgramRunID != report.ProgramRunID || delivery.ReviewRunID != report.ReviewRunID ||
			delivery.ReviewedPlanDigest != c.plan.Digest || delivery.ReworkAttemptsUsed != 0 ||
			!contract.ValidEvidenceDigest(delivery.ProgramEvidenceSHA256) || !contract.ValidEvidenceDigest(delivery.ReviewEvidenceSHA256) ||
			!contract.ValidEvidenceDigest(delivery.VerificationDigest) {
			t.Fatal("真实候选与原程序/独审/计划证据不一致", delivery)
		}
		check(cli.ExitFailed, parentHead, number(w.Sequence))
		check(cli.ExitFailed, head, number(w.Sequence+1))
		if again := twoRoundJSON[app.TaskDeliveryCheck](t, check(0, head, number(w.Sequence))); again != delivery {
			t.Fatal("只读再次核验不复现原交付", again, delivery)
		}
		if v := f.get(t, c.task.ID); v.State != task.Active || v.Revision != reviewed.Revision ||
			v.Workflow == nil || v.Workflow.Sequence != w.Sequence || v.Completion != nil {
			t.Fatal("交付检查隐式验收/推进", v)
		}
		parentHead = head
		complete := func(expected int, rev uint64, run domain.RunID) []byte {
			return f.run(t, expected, "task", "complete", id, "--revision", number(rev),
				"--run", string(run), "--goal-handoff", handoffFile, "--sequence-digest", digest)
		}
		complete(cli.ExitFailed, reviewed.Revision, report.ReviewRunID)
		assertProgress(i, "blocked", c.task.ID)
		// 独立人工工作流终审（不再使用工具审批指纹），仍非 Task 验收。
		f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", number(w.Sequence), "--reason", "独立程序与审查证据通过，明确批准本次工作流")
		approved := f.get(t, c.task.ID)
		if approved.State != task.Active || approved.Completion != nil || approved.Revision != reviewed.Revision ||
			approved.Workflow == nil || !approved.Workflow.Finished || approved.Workflow.FinishState != "completed" ||
			approved.Workflow.Sequence <= w.Sequence {
			t.Fatal("工作流人工批准不应自动完成 Task", approved)
		}
		assertProgress(i, "blocked", c.task.ID)
		if i == 0 {
			checkUnstarted(children[1].task.ID)
		}
		complete(cli.ExitFailed, approved.Revision, report.ProgramRunID)
		if i > 0 {
			complete(cli.ExitFailed, approved.Revision, children[0].accepted.Completion.RunID)
		}
		complete(cli.ExitFailed, approved.Revision+1, report.ReviewRunID)
		if f.counts() != atGate {
			t.Fatal("只读/人工门/错误操作调用了模型")
		}
		// 这一显式Task验收是唯一推进原有序前缀的操作。
		result := twoRoundJSON[app.Task](t, complete(0, approved.Revision, report.ReviewRunID))
		c.accepted = f.get(t, c.task.ID)
		if c.accepted.State != task.Completed || c.accepted.Revision != approved.Revision+1 ||
			!reflect.DeepEqual(result, c.accepted.Task) || c.accepted.Completion == nil ||
			c.accepted.Completion.RunID != report.ReviewRunID || c.accepted.Completion.WorkflowID != w.WorkflowID ||
			c.accepted.Completion.EvidenceRef == nil || !contract.ValidEvidenceDigest(c.accepted.Completion.EvidenceRef.SHA256) ||
			c.accepted.Workflow == nil || c.accepted.Workflow.Sequence != approved.Workflow.Sequence ||
			len(c.accepted.Progress.Remaining) != 0 {
			t.Fatal("明确验收未消费准确独审 evidence 或改变工作流", c.accepted)
		}
		if f.counts() != atGate {
			t.Fatal("显式验收触发自动后续模型")
		}
		t.Logf("child=%s workflow=%s worker=%s program=%s review=%s delivery=%s head=%s accepted_rev=%d",
			c.task.ID, w.WorkflowID, report.WorkerRunID, report.ProgramRunID, report.ReviewRunID, delivery.VerificationDigest, head, c.accepted.Revision)
		if i == 0 {
			assertProgress(1, "review_required", children[1].task.ID)
			checkUnstarted(children[1].task.ID)
			assertCalls(3, 2, 0, 0)
			// 保留原始交接，另存本次已重核前缀的检查点，以新进程
			// 携带原有计划锚点继续第二项；不是新授权或替换清单。
			refreshedRaw := f.run(t, 0, "task", "resume-goal-handoff", handoffFile, "--refresh-checkpoint")
			refreshed := twoRoundJSON[app.GoalHandoff](t, refreshedRaw)
			if refreshed.Checkpoint.AcceptedPrefix != 1 || refreshed.Checkpoint.SequenceDigest != digest ||
				!reflect.DeepEqual(refreshed.Sequence, initial.Sequence) || refreshed.Checkpoint.TaskID != children[1].task.ID {
				t.Fatal("新交接检查点未保留原清单和真实验收前缀", refreshed)
			}
			handoffFile = filepath.Join(handoffs, "accepted-first.json")
			if err := os.WriteFile(handoffFile, refreshedRaw, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	assertProgress(2, "listed_tasks_accepted", "")
	// 最初保存的交接也必须从事实恢复同一已验收前缀，不能凭旧0/2回退。
	handoffFile = originalFile
	finalProgress := assertProgress(2, "listed_tasks_accepted", "")
	coverage := twoRoundJSON[app.GoalCriteriaView](t, f.run(t, cli.ExitFailed, "task", "resume-goal-handoff", handoffFile, "--criteria", "--require-covered"))
	if coverage.GoalTaskID != goal.ID || coverage.GoalRevision != 1 || coverage.SequenceDigest != digest ||
		!coverage.ReviewOnly || coverage.UncoveredRequiredCriteria != 1 || coverage.UncoveredCriteria != 1 || len(coverage.Criteria) != 3 {
		t.Fatal("未列第三标准不能被两子项通过吞掉", coverage)
	}
	for i, row := range coverage.Criteria {
		if i == 2 {
			if row.CriterionID != "integration" || !row.Required || !row.Uncovered || row.Listed != 0 || row.Accepted != 0 {
				t.Fatal("第三必需验收仍未覆盖", row)
			}
		} else if row.CriterionID != children[i].criterion || row.Listed != 1 || row.Accepted != 1 || row.Pending != 0 || row.Uncovered {
			t.Fatal("已通过的子任务标准计数错误", row)
		}
	}
	// Studio 与 CLI 共用这一 Go 只读入口。显式使用测试 scope，不触发默认个人状态或真实Studio。
	actualInspection, err := (app.Service{}).ReadGoalHandoffInspection(t.Context(), app.TaskScope{Workspace: f.workspace, StateDir: f.state, Config: cfg}, raw)
	if err != nil || !reflect.DeepEqual(actualInspection.Progress, finalProgress) || !reflect.DeepEqual(actualInspection.Coverage, coverage) {
		t.Fatal("同源Go目标检查投影与CLI不一致", actualInspection, err)
	}
	finalGoal := f.get(t, goal.ID)
	if !reflect.DeepEqual(finalGoal.Task, goal) || finalGoal.Workflow != nil || len(finalGoal.Assignments) != 0 ||
		finalGoal.State != task.Active || finalGoal.Completion != nil {
		t.Fatal("仅清单通过不得完成父 Goal", finalGoal)
	}
	for _, c := range children {
		if got := f.get(t, c.task.ID); !reflect.DeepEqual(got.Task, c.accepted.Task) || got.Workflow == nil ||
			got.Workflow.Sequence != c.accepted.Workflow.Sequence {
			t.Fatal("后续子任务/交接冷读改写前次验收", got)
		}
		if got, err := os.ReadFile(filepath.Join(f.workspace, c.name, c.name+".go")); err != nil || string(got) != c.source {
			t.Fatal("后续任务漂移原受审源码", c.name, err)
		}
	}
	if f.git(t, "rev-parse", "HEAD") != children[1].candidate ||
		f.git(t, "rev-parse", children[1].candidate+"^") != children[0].candidate ||
		f.git(t, "status", "--porcelain") != "" || len(runs) != 6 {
		t.Fatal("两个真实本机交付候选的代码/提交/独立Run链异常")
	}
	assertCalls(3, 2, 3, 2)
	t.Log("两个真实Go子任务：程序2、独审2、文件审批2、人工工作流批准2、Task明确验收2；真实环回物理请求10（每项Worker3/独审2），0真实模型/公网；父Goal仍active，前缀2/2，第三必需标准未列")
}
