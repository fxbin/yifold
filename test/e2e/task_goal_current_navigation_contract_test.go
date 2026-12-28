//go:build e2e

// [INPUT]: 真实普通 Goal 交接、已保存计划、复用合成 Go 项目及有界本地模型替身。
// [OUTPUT]: 核验 Studio 共用的只读 inspection 在三种当前行和明确验收后的准确定位。
// [POS]: 只验证现有合同，不赋予 UI 新运行或审批权限，不接触真实用户工程或模型。
package e2e_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestOrdinaryGoalCurrentNavigationInspectionContract(t *testing.T) {
	f := newTwoRoundGoalFixture(t)
	cfg, err := config.Load(f.config, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	scope := app.TaskScope{Workspace: f.workspace, StateDir: f.state, Config: cfg}
	svc := app.Service{}
	num := func(n uint64) string { return strconv.FormatUint(n, 10) }
	statements := []string{"Double 重构为乘法后对正数、零、负数准确返回两倍", "Triple 重构为乘法后对正数、零、负数准确返回三倍", "两个子包共同通过独立全工程检查"}
	criteria := []string{"double", "triple", "integration"}
	checks := []string{"double-test", "triple-test", "all-test"}
	goals := []string{"将 Double 原等价加法实现重构为乘法", "将 Triple 原等价加法实现重构为乘法"}
	goal := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", "重构两个 Go 数值函数并保留整体行为",
		"--accept", statements[0], "--check", checks[0], "--criterion-id", criteria[0],
		"--accept", statements[1], "--check", checks[1], "--criterion-id", criteria[1],
		"--accept", statements[2], "--check", checks[2], "--criterion-id", criteria[2]))
	var children [2]app.Task
	var plans [2]app.TaskPlan
	for i := range children {
		children[i] = twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", goals[i], "--accept", statements[i], "--check", checks[i], "--criterion-id", criteria[i]))
		id := string(children[i].ID)
		plans[i] = twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "5"))
		saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", id, "--task-revision", "1", "--expected-revision", "0", "--plan-digest", plans[i].Digest, "--max-model-requests", "5"))
		if saved.Revision != 1 || plans[i].TaskID != children[i].ID || plans[i].TaskRevision != children[i].Revision {
			t.Fatal("原子任务计划锚点")
		}
	}
	raw := f.run(t, 0, "task", "build-goal-sequence", string(goal.ID), "--task-revision", "1", "--handoff",
		"--item", criteria[0]+":"+string(children[0].ID)+":1:1", "--item", criteria[1]+":"+string(children[1].ID)+":1:1")
	original := twoRoundJSON[app.GoalHandoff](t, raw)
	digest := original.Checkpoint.SequenceDigest
	if !contract.ValidEvidenceDigest(digest) || original.Checkpoint.SequenceVersion != 1 || len(original.Sequence.Candidates) != 2 {
		t.Fatal("普通原交接")
	}
	handoffFile := filepath.Join(t.TempDir(), "goal.json")
	if err := os.WriteFile(handoffFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// 与 Studio InspectGoalHandoff 完全相同的只读 App 合同；每次都从原交接
	// 重建，独立对照 CLI 冷读的 Task/Workflow，不从上次快照推断当前行。
	inspect := func(prefix int, status, reason, workflowID, kind, step string, run domain.RunID) app.GoalHandoffInspection {
		t.Helper()
		before := f.counts()
		childBefore := f.get(t, children[prefix].ID)
		v, err := svc.ReadGoalHandoffInspection(t.Context(), scope, raw)
		if err != nil {
			t.Fatal("真实Studio共享inspection", err)
		}
		p, c := v.Progress.Preview, v.Coverage
		if !p.ReviewOnly || p.SequenceVersion != 1 || p.SequenceDigest != digest || p.GoalTaskID != goal.ID || p.GoalRevision != goal.Revision ||
			p.AcceptedPrefix != prefix || p.Total != 2 || p.Status != status || p.TaskID != children[prefix].ID || p.CriterionID != criteria[prefix] ||
			!c.ReviewOnly || c.SequenceDigest != digest || c.SequenceVersion != 1 || c.GoalTaskID != goal.ID || c.GoalRevision != goal.Revision ||
			c.UncoveredCriteria != 1 || c.UncoveredRequiredCriteria != 1 || len(c.Criteria) != 3 || len(v.Progress.Items) != 2 {
			t.Fatal("原目标与同次current/coverage锚点不一致", v)
		}
		for i, row := range v.Progress.Items {
			expect := "not_evaluated"
			if i < prefix {
				expect = "accepted"
			} else if i == prefix {
				expect = status
			}
			if row.Position != i+1 || row.TaskID != children[i].ID || row.CriterionID != criteria[i] || row.Status != expect || (i != prefix && row.Blocker != nil) {
				t.Fatal("当前/历史/后续row不能混用", row, expect)
			}
		}
		row := v.Progress.Items[prefix]
		if status == "review_required" {
			if row.Blocker != nil || childBefore.State != task.Active || childBefore.WorkflowBinding != nil || childBefore.Workflow != nil || childBefore.Completion != nil || len(childBefore.Assignments) != 0 {
				t.Fatal("未绑定计划复查却附带工作流或授权", row, childBefore.State)
			}
		} else {
			b := row.Blocker
			if b == nil || b.Reason != reason || b.TaskState != task.Active || b.WorkflowID != workflowID || b.NextReview == nil ||
				b.NextReview.Kind != kind || b.NextReview.StepID != step || b.NextReview.RunID != run || childBefore.State != task.Active ||
				childBefore.WorkflowBinding == nil || childBefore.WorkflowBinding.WorkflowID != workflowID || childBefore.Completion != nil {
				t.Fatal("真实当前复查类别/工作流/运行错绑定", row)
			}
		}
		for i, crow := range c.Criteria {
			if crow.CriterionID != criteria[i] || crow.Statement != statements[i] || !crow.Required {
				t.Fatal("原覆盖标准身份错", crow)
			}
			accepted, pending, review, blocked, notEvaluated, listed := 0, 1, 0, 0, 0, 1
			switch {
			case i == 2:
				listed, pending = 0, 0
			case i < prefix:
				accepted, pending = 1, 0
			case i == prefix && status == "review_required":
				review = 1
			case i == prefix && status == "blocked":
				blocked = 1
			default:
				notEvaluated = 1
			}
			if crow.Accepted != accepted || crow.Pending != pending || crow.ReviewNeeded != review || crow.Blocked != blocked || crow.NotEvaluated != notEvaluated ||
				crow.Listed != listed || crow.Uncovered != (listed == 0) {
				t.Fatal("覆盖计数不应授权/推断状态", crow)
			}
		}
		if f.counts() != before || !reflect.DeepEqual(childBefore, f.get(t, children[prefix].ID)) {
			t.Fatal("只读inspection改写原Task或发出模型请求")
		}
		parent := f.get(t, goal.ID)
		if parent.State != task.Active || parent.Revision != goal.Revision || parent.Completion != nil {
			t.Fatal("父Goal被隐式验收")
		}
		t.Logf("实际 inspection current=%s criterion=%s prefix=%d/2 state=%s reason=%s workflow=%s next_review=%s step=%s run=%s missing required=1", row.TaskID, row.CriterionID, prefix, status, reason, workflowID, kind, step, run)
		return v
	}
	// 同一原 Task 详情与 Studio live 目录所使用的公用 App WorkflowHistory
	// 独立冷读，验证实际可进入普通人审界面的字段，而不是仅采用阶段名。
	checkNativeDetailGate := func(current app.TaskView, finished bool) {
		t.Helper()
		before := f.counts()
		b := current.WorkflowBinding
		if b == nil || !b.Attached || b.PlanMode != "" || b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 ||
			b.GoalSequenceDigest != digest || b.PreparedGoalSequenceDigest != "" ||
			b.ReviewedPlanDigest != plans[0].Digest || b.ConfigFingerprint != cfg.Fingerprint() ||
			!contract.ValidEvidenceDigest(b.DefinitionArtifact.SHA256) || b.DefinitionRevision != 1 ||
			current.State != task.Active || current.Completion != nil || len(current.Assignments) != 0 || current.Definition.IssueSource != nil {
			t.Fatal("普通原Goal Task绑定与人审导航条件不一致", b)
		}
		history, err := svc.WorkflowHistory(t.Context(), app.WorkflowScope(scope))
		if err != nil {
			t.Fatal("真实Studio live目录的共享App读取", err)
		}
		var latest *app.WorkflowStatusView
		for i := range history {
			if history[i].WorkflowID == b.WorkflowID {
				if latest != nil {
					t.Fatal("重复原workflow")
				}
				latest = &history[i]
			}
		}
		if latest == nil || current.Workflow == nil {
			t.Fatal("原冷读/当前workflow缺失")
		}
		for _, w := range []*app.WorkflowStatusView{current.Workflow, latest} {
			if w.TaskID != string(current.ID) || w.TaskState != string(task.Active) || w.WorkspaceHash != current.WorkspaceHash ||
				w.WorkflowID != b.WorkflowID || w.Authorization != workflow.TaskWorkflowAuthorization || w.ConfigFingerprint != b.ConfigFingerprint ||
				w.Definition == nil || string(w.Definition.ID) != b.DefinitionID || w.Definition.Revision != b.DefinitionRevision || w.Definition.Artifact != b.DefinitionArtifact ||
				w.OperationLiveness != "" || w.Paused || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 ||
				w.PlanMode != "" || w.ParallelV2 != nil || w.ParallelBatchV1 != nil || w.ParallelBatchSecondV2 != nil ||
				len(w.Steps) != 4 || w.Sequence == 0 || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed ||
				w.Verification.Evaluation.AcceptanceDigest != current.Definition.AcceptanceDigest {
				t.Fatal("真实冷/现目录普通人审身份门不一致", w)
			}
			ids := []string{"worker", "program", "review"}
			kinds := []string{"execute", "verify", "review"}
			runs := []domain.RunID{w.Verification.WorkerRunID, w.Verification.ProgramRunID, w.Verification.ReviewRunID}
			if runs[0] == "" || runs[1] == "" || runs[2] == "" || runs[0] == runs[1] || runs[1] == runs[2] || runs[0] == runs[2] {
				t.Fatal("非独立三Run")
			}
			for i := range ids {
				s := w.Steps[i]
				if s.ID != ids[i] || s.Kind != kinds[i] || s.State != "succeeded" || s.RunID != runs[i] {
					t.Fatal("实际三阶段kind/run/terminal不一致", s)
				}
			}
			accept := w.Steps[3]
			if accept.ID != "accept" || accept.Kind != "accept" || w.Finished != finished {
				t.Fatal("实际人工门kind/finish不一致", accept)
			}
			if finished {
				if w.Phase != "completed" || w.FinishState != "completed" || w.ResumeIndex != -1 || accept.State != "succeeded" {
					t.Fatal("原人工门完成不等同Task验收", w)
				}
			} else if w.Phase != "waiting_human" || w.FinishState != "" || w.ResumeIndex != 3 || accept.State != "pending" || accept.RunID != "" || len(accept.Attempts) != 0 {
				t.Fatal("实际待人工门不一致", w)
			}
		}
		w := current.Workflow
		if latest.Sequence != w.Sequence || latest.Phase != w.Phase || latest.Finished != w.Finished || latest.ResumeIndex != w.ResumeIndex ||
			!reflect.DeepEqual(latest.Verification, w.Verification) || !reflect.DeepEqual(latest.Steps, w.Steps) ||
			f.counts() != before || !reflect.DeepEqual(current, f.get(t, current.ID)) {
			t.Fatal("真实普通详情/live目录证据读取不一致或有副作用")
		}
		t.Logf("实际 TaskDetail+WorkflowHistory 同原gate=%s finished=%t finish_state=%q resume_index=%d auth=%s task_state=%s op_liveness=%q workflow_seq=%d stepKinds=%s,%s,%s,%s original_goal_bound=%t review_run=%s",
			w.Phase, w.Finished, w.FinishState, w.ResumeIndex, w.Authorization, w.TaskState, w.OperationLiveness, w.Sequence, w.Steps[0].Kind, w.Steps[1].Kind, w.Steps[2].Kind, w.Steps[3].Kind, b.GoalSequenceDigest == digest, w.Verification.ReviewRunID)
	}
	inspect(0, "review_required", "", "", "", "", "")
	if out := f.run(t, cli.ExitFailed, "task", "resume-goal-handoff", handoffFile, "--complete-arguments"); len(out) != 0 {
		t.Fatal("未准备项目不得产生验收参数")
	}
	foreign := scope
	foreign.Workspace = t.TempDir()
	if _, err := svc.ReadGoalHandoffInspection(t.Context(), foreign, raw); err == nil {
		t.Fatal("真实异工作区可冒用交接")
	}
	id := string(children[0].ID)
	gate := twoRoundJSON[app.GoalNextAdmission](t, f.run(t, 0, "task", "review-goal-next", handoffFile))
	binding := twoRoundJSON[task.WorkflowBinding](t, f.run(t, 0, "task", "prepare-goal-next", handoffFile, "--task-id", id, "--sequence-digest", digest, "--plan-digest", plans[0].Digest, "--config-fingerprint", gate.Admission.ConfigFingerprint))
	inspect(0, "blocked", "workflow_not_attached", binding.WorkflowID, "locate_prepared_start", "", "")
	if out := f.run(t, cli.ExitFailed, "task", "resume-goal-handoff", handoffFile, "--complete-arguments"); len(out) != 0 {
		t.Fatal("尚未派发任务不得产生验收参数")
	}
	loc := twoRoundJSON[app.PreparedGoalTaskLocation](t, f.run(t, 0, "task", "resume-goal-handoff", handoffFile, "--locate-prepared"))
	if loc.WorkflowID != binding.WorkflowID || loc.TaskID != children[0].ID || loc.AttachedBeforeDispatch {
		t.Fatal("真实原准备坐标")
	}
	f.run(t, cli.ExitApproval, "task", "start-goal-next", id, "--goal-handoff", handoffFile, "--sequence-digest", digest, "--revision", num(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", num(loc.Plan.DefinitionRevision))
	pending := f.get(t, children[0].ID)
	if pending.Workflow == nil || pending.Workflow.PendingApproval == nil {
		t.Fatal("原工具审批缺失")
	}
	inspect(0, "blocked", "workflow_requires_follow_up", binding.WorkflowID, "inspect_pending_tool_approval", pending.Workflow.Steps[0].ID, pending.Workflow.PendingApproval.RunID)
	if out := f.run(t, cli.ExitFailed, "task", "resume-goal-handoff", handoffFile, "--complete-arguments"); len(out) != 0 {
		t.Fatal("原工具仍待批准不能产生任务验收参数")
	}
	f.approve(t, pending, 0)
	reviewed := f.get(t, children[0].ID)
	w := reviewed.Workflow
	if w == nil || w.Phase != "waiting_human" || w.Finished || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed || reviewed.Completion != nil || w.Steps[3].ID != "accept" {
		t.Fatal("真实程序/独审未到原人审门")
	}
	twoRoundProgramJournal(t, f, cfg, w.Verification.ProgramRunID)
	checkNativeDetailGate(reviewed, false)
	inspect(0, "blocked", "workflow_requires_follow_up", binding.WorkflowID, "inspect_workflow_acceptance", "accept", "")
	if out := f.run(t, cli.ExitFailed, "task", "resume-goal-handoff", handoffFile, "--complete-arguments"); len(out) != 0 {
		t.Fatal("即便程序与独审通过，未获人工工作流批准也不得产生任务验收参数")
	}
	report := w.Verification
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", num(w.Sequence), "--reason", "明确核对合成程序和独审后批准工作流")
	approved := f.get(t, children[0].ID)
	if approved.State != task.Active || approved.Completion != nil || approved.Workflow == nil || !approved.Workflow.Finished || approved.Workflow.FinishState != "completed" ||
		approved.Workflow.Verification == nil || approved.Workflow.Verification.ReviewRunID != report.ReviewRunID || approved.Workflow.Steps[2].RunID != report.ReviewRunID {
		t.Fatal("人工工作流门后原Task/Review不能偷换")
	}
	checkNativeDetailGate(approved, true)
	inspect(0, "blocked", "workflow_requires_follow_up", binding.WorkflowID, "inspect_task_acceptance", approved.Workflow.Steps[2].ID, report.ReviewRunID)
	// 人工已独立批准工作流后，冷 CLI 只读定位精确原任务验收参数。
	// 原业务文件、工作流及所有Run的完整冷证据前后不变。
	stateTree := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		err := filepath.WalkDir(f.state, func(path string, item fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if item.IsDir() || strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, "-wal") {
				return nil
			}
			info, err := item.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("unexpected fixture state object %s", path)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(f.state, path)
			if err != nil {
				return err
			}
			out[rel] = fmt.Sprintf("%x", sha256.Sum256(raw))
			return nil
		})
		if err != nil || len(out) == 0 {
			t.Fatal("original durable state snapshot", err)
		}
		return out
	}
	snapshotRuns := func() map[domain.RunID][]domain.Event {
		t.Helper()
		out := map[domain.RunID][]domain.Event{}
		for _, rid := range []domain.RunID{report.WorkerRunID, report.ProgramRunID, report.ReviewRunID} {
			v, err := svc.Inspect(t.Context(), scope.Workspace, scope.StateDir, scope.Config, rid, true)
			if err != nil || v.Projection.ID != rid || len(v.Events) == 0 {
				t.Fatal("original independent Run history", rid, err)
			}
			out[rid] = v.Events
		}
		return out
	}
	beforeRuns, beforeModel := snapshotRuns(), f.counts()
	beforeState := stateTree()
	locAccept, err := svc.LocateGoalTaskAcceptance(t.Context(), scope, raw)
	if err != nil || locAccept.TaskID != approved.ID || locAccept.TaskRevision != approved.Revision || locAccept.WorkflowID != w.WorkflowID ||
		locAccept.WorkflowSeq != approved.Workflow.Sequence || locAccept.ReviewRunID != report.ReviewRunID || locAccept.SequenceDigest != digest {
		t.Fatal("exact App locator", locAccept, err)
	}
	data := f.run(t, 0, "task", "resume-goal-handoff", handoffFile, "--complete-arguments")
	type readOnlyArgs struct {
		ReviewOnly       bool     `json:"review_only"`
		WorkingDirectory string   `json:"working_directory"`
		Argv             []string `json:"argv"`
	}
	args := twoRoundJSON[readOnlyArgs](t, data)
	cwd, err := os.Getwd()
	expected := []string{"yifold", "task", "complete", "--goal-handoff", handoffFile, "--sequence-digest", digest,
		"--revision", num(approved.Revision), "--run", string(report.ReviewRunID), "--workspace", f.workspace, "--state-dir", f.state, "--config", f.config, "--", id}
	if err != nil || !args.ReviewOnly || args.WorkingDirectory != cwd || !reflect.DeepEqual(args.Argv, expected) {
		t.Fatal("exact CLI argv", args, err)
	}
	if repeat := f.run(t, 0, "task", "resume-goal-handoff", handoffFile, "--complete-arguments"); !bytes.Equal(data, repeat) {
		t.Fatal("cold repeated pointer changed")
	}
	for _, otherMode := range []string{"--progress", "--start-arguments", "--locate-prepared", "--criteria", "--refresh-checkpoint", "--check-remaining"} {
		if out := f.run(t, cli.ExitUsage, "task", "resume-goal-handoff", handoffFile, "--complete-arguments", otherMode); len(out) != 0 {
			t.Fatal("ambiguous output mode", otherMode)
		}
	}
	if _, err := svc.LocateGoalTaskAcceptance(t.Context(), foreign, raw); err == nil {
		t.Fatal("foreign workspace accepted")
	}
	sourcePath := filepath.Join(f.workspace, "double", "double.go")
	source, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(sourcePath, append(append([]byte{}, source...), []byte("\n// fixture drift\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	if out := f.run(t, cli.ExitFailed, "task", "resume-goal-handoff", handoffFile, "--complete-arguments"); len(out) != 0 {
		t.Fatal("workspace drift emitted argv")
	}
	if err = os.WriteFile(sourcePath, source, 0600); err != nil {
		t.Fatal(err)
	}
	if restored := f.run(t, 0, "task", "resume-goal-handoff", handoffFile, "--complete-arguments"); !bytes.Equal(data, restored) {
		t.Fatal("exact original restored should recover location")
	}
	afterRuns := snapshotRuns()
	if !reflect.DeepEqual(approved, f.get(t, approved.ID)) || !reflect.DeepEqual(beforeRuns, afterRuns) || beforeModel != f.counts() ||
		!reflect.DeepEqual(beforeState, stateTree()) {
		t.Fatal("read-only locator changed actual Task/Run/state/model")
	}
	t.Logf("read-only exact task revision %d workflow sequence %d independent review %s; repeated CLI argv byte-identical, physical Task/Run/state unchanged", approved.Revision, locAccept.WorkflowSeq, locAccept.ReviewRunID)
	f.run(t, cli.ExitFailed, "task", "complete", id, "--revision", num(approved.Revision), "--run", string(report.WorkerRunID), "--goal-handoff", handoffFile, "--sequence-digest", digest)
	inspect(0, "blocked", "workflow_requires_follow_up", binding.WorkflowID, "inspect_task_acceptance", approved.Workflow.Steps[2].ID, report.ReviewRunID)
	// Explicitly execute exactly the separately reviewed argv, never from locator.
	execute := exec.CommandContext(t.Context(), f.binary, args.Argv[1:]...)
	execute.Dir = args.WorkingDirectory
	execute.Env = append(os.Environ(), "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
	if out, err := execute.CombinedOutput(); err != nil {
		t.Fatalf("explicit exact argv acceptance: %v %s", err, out)
	}
	completed := f.get(t, children[0].ID)
	if completed.State != task.Completed || completed.Completion == nil || completed.Completion.RunID != report.ReviewRunID || completed.Revision != approved.Revision+1 {
		t.Fatal("显式原Task验收未保存")
	}
	inspect(1, "review_required", "", "", "", "", "")
	if out := f.run(t, cli.ExitFailed, "task", "resume-goal-handoff", handoffFile, "--complete-arguments"); len(out) != 0 {
		t.Fatal("不能把已验收项参数借给尚未启动的下一项")
	}
	second := f.get(t, children[1].ID)
	if second.State != task.Active || second.WorkflowBinding != nil || second.Workflow != nil || second.Completion != nil || second.Revision != children[1].Revision {
		t.Fatal("后续原Task未获显式授权，不能启动")
	}
	if f.git(t, "rev-parse", "HEAD") != f.initialHead || f.git(t, "status", "--porcelain=v1") != "M double/double.go" {
		t.Fatal("本次只改变已授权合成Double源、不能创建候选")
	}
	triple, err := os.ReadFile(filepath.Join(f.workspace, "triple", "triple.go"))
	if err != nil || string(triple) != tripleBeforeSource {
		t.Fatal("未授权第二子任务源变更", err)
	}
	counts := f.counts()
	if counts.DoubleWorker != 3 || counts.DoubleReview != 2 || counts.TripleWorker != 0 || counts.TripleReview != 0 {
		t.Fatalf("物理本机替身请求越权: %+v", counts)
	}
	t.Log("真实App inspection各阶段精确current、criterion、同次coverage及next_review；只执行第一子项5物理环回请求/固定检查3次，原第二项未启动，父Goal未验收。0真实模型/外部网络。")
}
