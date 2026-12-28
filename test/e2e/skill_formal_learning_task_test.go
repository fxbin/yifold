//go:build e2e && (darwin || linux)

// [INPUT]: 独立 Git 工作区、真实外部 CLI 候选、固定验收命令和环回模型替身。
// [OUTPUT]: 一次正式已审 Task 的原审批、程序/独审、候选提交与两级人工验收证据。
// [POS]: B58 测试专用；不创建产品授权入口，不把替身结果当真实模型学习质量。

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
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// acceptFormalLearningCandidate 只批准测试操作者逐项观察的原工具，然后独立完成原工作流、原任务。
func acceptFormalLearningCandidate(t *testing.T, fixture taskCLI, parent, goal string, expectedDraft func() string, explicit ...formalAuthorPreparedInput) app.TaskView {
	return acceptFormalLearningVariant(t, fixture, parent, goal, expectedDraft, nil, explicit...)
}

func acceptFormalLearningVariant(t *testing.T, fixture taskCLI, parent, goal string, expectedDraft func() string, variant *formalLearningVariant, explicit ...formalAuthorPreparedInput) app.TaskView {
	spec := variant.value()
	t.Helper()
	ctx := t.Context()
	svc := app.Service{}
	cfg, err := config.Load(fixture.config, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	scope := app.TaskScope{Workspace: fixture.workspace, StateDir: fixture.state, Config: cfg}
	candidate := filepath.Join(fixture.workspace, filepath.FromSlash(spec.Relative()))
	number := func(v uint64) string { return strconv.FormatUint(v, 10) }
	if strings.TrimSpace(goal) == "" || !strings.Contains(goal, "run_") || !strings.Contains(goal, "--canonical-") {
		t.Fatal("formal author task must explicitly receive prior exploration run identifier and learned mode")
	}
	var created app.Task
	if len(explicit) == 1 {
		original, e := svc.GetTask(ctx, scope, explicit[0].Created.ID)
		if e != nil || !reflect.DeepEqual(original.Task, explicit[0].Prepared) || len(original.Assignments) != 0 || original.WorkflowBinding == nil || original.WorkflowBinding.Attached || original.Completion != nil {
			t.Fatal("original explicit author plan is not the persisted prepared task", e)
		}
		created = explicit[0].Created
	} else if len(explicit) == 0 {
		created = twoRoundJSON[app.Task](t, fixture.run(t, 0, "task", "create", goal, "--accept", formalLearningCriterionStatement, "--criterion-id", formalLearningCriterionID, "--check", formalLearningCriterionID))
	} else {
		t.Fatal("one original author task required")
	}
	if created.ID == "" || created.Revision != 1 || created.State != task.Active || created.WorkflowBinding != nil || created.Completion != nil || created.Definition.Goal != goal || len(created.Definition.Criteria) != 1 {
		t.Fatal("formal candidate task not independently created", created)
	}
	id := string(created.ID)
	var plan app.TaskPlan
	var saved app.WorkflowDefinition
	if len(explicit) == 1 {
		plan = explicit[0].Plan
		saved = plan.Definition
	} else {
		plan = twoRoundJSON[app.TaskPlan](t, fixture.run(t, 0, "task", "plan", id, "--expected-revision", "0", "--max-model-requests", "4"))
		saved = twoRoundJSON[app.WorkflowDefinition](t, fixture.run(t, 0, "task", "save-plan", id, "--task-revision", number(created.Revision), "--expected-revision", "0", "--plan-digest", plan.Digest, "--max-model-requests", "4"))
	}
	if plan.TaskID != created.ID || plan.TaskRevision != created.Revision || plan.ExpectedDefinitionRevision != 0 || plan.Definition.MaxModelRequests != 4 || len(plan.Definition.Nodes) != 4 || !contract.ValidEvidenceDigest(plan.Digest) {
		t.Fatal("formal task not reviewed four-step bounded plan", plan)
	}
	if saved.ID != plan.Definition.ID || saved.Revision != 1 || saved.MaxModelRequests != 4 {
		t.Fatal("saved candidate plan drift", saved)
	}
	anchor := []string{id, "--task-revision", number(created.Revision), "--definition-revision", number(saved.Revision), "--plan-digest", plan.Digest}
	if len(explicit) == 1 {
		b := explicit[0].Prepared.WorkflowBinding
		if b == nil || !contract.ValidEvidenceDigest(b.ConfigFingerprint) || b.ReviewedPlanDigest != plan.Digest || b.MaxModelRequests != 4 {
			t.Fatal("explicit author plan admission not bound")
		}
		anchor = append(anchor, "--config-fingerprint", b.ConfigFingerprint)
	} else {
		admission := twoRoundJSON[app.ReviewedTaskExecutionAdmission](t, fixture.run(t, 0, append([]string{"task", "plan-admission"}, anchor...)...))
		if !contract.ValidEvidenceDigest(admission.ConfigFingerprint) || admission.MaxModelRequests != 4 {
			t.Fatal("candidate execution admission not bound", admission)
		}
		anchor = append(anchor, "--config-fingerprint", admission.ConfigFingerprint)
		fixture.run(t, 0, append([]string{"task", "prepare-reviewed-plan"}, anchor...)...)
	}
	prepared := fixture.get(t, created.ID)
	if prepared.State != task.Active || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Completion != nil {
		t.Fatal("preparation advanced candidate", prepared)
	}
	fixture.run(t, cli.ExitApproval, append([]string{"task", "run-reviewed-plan"}, anchor...)...)
	var workerRun, programRun domain.RunID
	ops := map[domain.OperationID]bool{}
	var workerOps, programOps []domain.OperationID
	inspect := func(id domain.RunID) app.InspectResult {
		t.Helper()
		view, err := svc.Inspect(ctx, fixture.workspace, fixture.state, cfg, id, true)
		if err != nil || view.Projection.ID != id {
			t.Fatalf("cannot cold inspect original run: %s %v", id, err)
		}
		return view
	}
	requireAbsent := func() {
		t.Helper()
		if _, err := os.Lstat(candidate); !os.IsNotExist(err) {
			t.Fatal("candidate wrote before its original approval", err)
		}
	}
	// 原作者 Worker 只创建候选（探索命令在之前独立 Run）；Program 单独批准固定命令。
	for index := 0; index < 2; index++ {
		pending := fixture.get(t, created.ID)
		w := pending.Workflow
		if pending.State != task.Active || pending.Completion != nil || pending.WorkflowBinding == nil || !pending.WorkflowBinding.Attached || w == nil || w.PendingApproval == nil || len(w.Steps) != 4 {
			t.Fatalf("missing original approval %d: %+v", index, pending)
		}
		p := w.PendingApproval
		stage := 0
		if index == 1 {
			stage = 1
		}
		if w.ResumeIndex != stage || w.Steps[stage].RunID != p.RunID || p.OperationID == "" || p.Fingerprint == "" || ops[p.OperationID] {
			t.Fatal("approval no longer binds original attempt", index, p)
		}
		ops[p.OperationID] = true
		if stage == 0 {
			if workerRun == "" {
				workerRun = p.RunID
			}
			if p.RunID != workerRun {
				t.Fatal("new worker substituted original task")
			}
			workerOps = append(workerOps, p.OperationID)
			requireAbsent()
		} else {
			programRun = p.RunID
			if programRun == workerRun {
				t.Fatal("program did not use independent run")
			}
			programOps = append(programOps, p.OperationID)
			got, err := os.ReadFile(candidate)
			if err != nil || string(got) != expectedDraft() {
				t.Fatal("program approval did not bind actual candidate")
			}
		}
		run := inspect(p.RunID)
		var raw json.RawMessage
		var toolName string
		proposals, asked, started := 0, 0, 0
		for _, event := range run.Events {
			if event.OperationID == nil || *event.OperationID != p.OperationID {
				continue
			}
			switch event.Type {
			case domain.EventToolCallProposed:
				var x struct {
					ToolName  string          `json:"tool_name"`
					Arguments json.RawMessage `json:"arguments"`
				}
				if json.Unmarshal(event.Payload, &x) != nil {
					t.Fatal("invalid original proposal")
				}
				toolName, raw = x.ToolName, x.Arguments
				proposals++
			case domain.EventVerificationCommandProposed:
				var x struct {
					CommandIndex int             `json:"command_index"`
					Arguments    json.RawMessage `json:"arguments"`
				}
				if json.Unmarshal(event.Payload, &x) != nil || x.CommandIndex != 0 {
					t.Fatal("invalid fixed verification proposal")
				}
				toolName, raw = "exec_command", x.Arguments
				proposals++
			case domain.EventApprovalRequested:
				asked++
			case domain.EventOperationStarted:
				started++
			}
		}
		if proposals != 1 || asked != 1 || started != 0 {
			t.Fatalf("original proposal/ask/start boundaries: %d/%d/%d", proposals, asked, started)
		}
		if index == 0 {
			var x struct {
				Path           string `json:"path"`
				Mode           string `json:"mode"`
				ExpectedSHA256 string `json:"expected_sha256"`
				Content        string `json:"content"`
			}
			if toolName != "apply_patch" || json.Unmarshal(raw, &x) != nil {
				t.Fatal("expected exact candidate create")
			}
			if x.Path != spec.Relative() || x.Mode != "create" || x.ExpectedSHA256 != "absent" || x.Content == "" || x.Content != expectedDraft() {
				t.Fatal("wrong candidate approval content or precondition")
			}
		} else {
			var cmd tools.ExecArguments
			argv := []string{"./verify-candidate"}
			if toolName != "exec_command" || json.Unmarshal(raw, &cmd) != nil || !reflect.DeepEqual(cmd.Argv, argv) || cmd.CWD != "." || len(cmd.Env) != 0 || len(cmd.EnvRefs) != 0 {
				t.Fatalf("wrong exact exec approval %d: %+v", index, cmd)
			}
		}
		if index == 0 {
			fixture.run(t, cli.ExitFailed, "workflow", "approve", w.WorkflowID, w.Steps[stage].ID, "--seq", number(w.Sequence+1), "--reason", "拒绝错误原审批序号测试", "--run", string(p.RunID), "--operation", string(p.OperationID), "--fingerprint", p.Fingerprint)
			again := fixture.get(t, created.ID)
			if again.Workflow == nil || again.Workflow.Sequence != w.Sequence || !reflect.DeepEqual(again.Workflow.PendingApproval, p) {
				t.Fatal("stale approval touched original state")
			}
		}
		expectedExit := cli.ExitApproval
		if index == 1 {
			expectedExit = cli.ExitOK
		}
		fixture.approve(t, pending, expectedExit)
	}
	reviewed := fixture.get(t, created.ID)
	w := reviewed.Workflow
	if reviewed.State != task.Active || reviewed.Completion != nil || w == nil || w.Finished || w.Phase != "waiting_human" || w.PendingApproval != nil || w.PendingReconcile != nil || w.ResumeIndex != 3 || len(w.Steps) != 4 || w.Steps[3].ID != "accept" || len(w.Steps[3].Attempts) != 0 || w.LastRetry != nil || w.Verification == nil || w.Verification.Evaluation.Verdict != contract.VerdictPassed || w.Verification.Evaluation.AcceptanceDigest != created.Definition.AcceptanceDigest {
		// 仅失败时记录本合成夹具的真实投影和原程序/独审事件，不凭指针猜测失败原因。
		diagnostic, _ := json.MarshalIndent(reviewed, "", "  ")
		t.Logf("formal task actual gate projection: %s", diagnostic)
		if w != nil {
			for _, step := range w.Steps {
				if step.RunID == "" {
					continue
				}
				actual, observeErr := svc.Inspect(ctx, fixture.workspace, fixture.state, cfg, step.RunID, true)
				if observeErr != nil {
					t.Logf("formal run diagnostic %s: %v", step.ID, observeErr)
					continue
				}
				t.Logf("formal run diagnostic %s state=%s verification=%t", step.ID, actual.Projection.State, actual.Projection.VerificationSucceeded)
				for _, event := range actual.Events {
					switch event.Type {
					case domain.EventVerificationCommandProposed, domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventVerificationFinished, domain.EventRunCompleted, domain.EventRunFailed, domain.EventModelResponseFinished:
						t.Logf("formal run diagnostic %s seq=%d type=%s payload=%s", step.ID, event.Seq, event.Type, event.Payload)
					}
				}
			}
		}
		t.Fatal("formal task not stopped at original acceptance")
	}
	report := w.Verification
	if report.WorkerRunID != workerRun || report.ProgramRunID != programRun || report.ReviewRunID == "" || report.ReviewRunID == workerRun || report.ReviewRunID == programRun {
		t.Fatal("independent three-run witness missing", report)
	}
	for i, runID := range []domain.RunID{workerRun, programRun, report.ReviewRunID} {
		step := w.Steps[i]
		if step.RunID != runID || step.State != "succeeded" || len(step.Attempts) != 1 || step.Attempts[0].RunID != runID || step.Attempts[0].Terminal == nil {
			t.Fatal("unexpected original attempt", step)
		}
	}
	if len(report.Evaluation.Criteria) != 1 || report.Evaluation.Criteria[0].CriterionID != formalLearningCriterionID || report.Evaluation.Criteria[0].Verdict != contract.VerdictPassed {
		t.Fatal("selected criterion not proved", report)
	}
	draft := expectedDraft()
	raw, err := os.ReadFile(candidate)
	if err != nil || string(raw) != draft || draft == "" {
		t.Fatal("actual learned candidate drift", err)
	}
	learnedMode, validMode := learnModeFromSkill(draft)
	if !validMode || !strings.Contains(created.Definition.Goal, learnedMode) {
		t.Fatal("formal candidate does not reflect the explicit prior learned fact")
	}
	draftSHA := goalMemoryRefSHA(raw)
	// Worker 原输出与独立审查 read_file 都必须绑定实际原候选字节。
	worker := inspect(workerRun)
	review := inspect(report.ReviewRunID)
	if worker.Projection.State != domain.RunCompleted || review.Projection.State != domain.RunCompleted {
		t.Fatal("original worker/reviewer not complete")
	}
	patchMatches, readMatches, workerModel, reviewModel := 0, 0, 0, 0
	for _, event := range worker.Events {
		if event.Type == domain.EventModelRequestStarted {
			workerModel++
		}
		if event.Type == domain.EventOperationStarted {
			var effect struct {
				ToolName        string `json:"tool_name"`
				SideEffectClass string `json:"side_effect_class"`
			}
			if json.Unmarshal(event.Payload, &effect) != nil || effect.ToolName != "apply_patch" || effect.SideEffectClass != "workspace" || event.OperationID == nil || *event.OperationID != workerOps[0] {
				t.Fatal("formal author dispatched unexpected opaque side effect")
			}
		}
		if event.Type != domain.EventOperationSucceeded || event.OperationID == nil || *event.OperationID != workerOps[0] {
			continue
		}
		var x struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		var data struct {
			Path       string `json:"path"`
			BeforeHash string `json:"before_hash"`
			AfterHash  string `json:"after_hash"`
		}
		if json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "apply_patch" || !x.Result.OK || json.Unmarshal(x.Result.Data, &data) != nil || data.Path != spec.Relative() || data.BeforeHash != "absent" || data.AfterHash != draftSHA || x.Result.SHA256 != draftSHA {
			t.Fatal("worker original patch did not produce exact candidate")
		}
		patchMatches++
	}
	for _, event := range review.Events {
		if event.Type == domain.EventModelRequestStarted {
			reviewModel++
		}
		if event.Type != domain.EventOperationSucceeded {
			continue
		}
		var x struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		var data struct {
			Path       string `json:"path"`
			Content    string `json:"content"`
			Offset     int64  `json:"offset"`
			Limit      int64  `json:"limit"`
			TotalBytes int64  `json:"total_bytes"`
		}
		if json.Unmarshal(event.Payload, &x) != nil {
			t.Fatal("review operation malformed")
		}
		if x.ToolName != "read_file" {
			continue
		}
		if !x.Result.OK || x.Result.Truncated || x.Result.SHA256 != draftSHA || json.Unmarshal(x.Result.Data, &data) != nil || data.Path != spec.Relative() || data.Content != draft || x.Result.Bytes != int64(len(raw)) || data.Offset != 0 || data.Limit < data.TotalBytes || data.TotalBytes != int64(len(raw)) {
			t.Fatal("review did not actually read the exact candidate")
		}
		readMatches++
	}
	if patchMatches != 1 || readMatches != 1 || workerModel != 2 || reviewModel != 2 {
		t.Fatalf("original candidate model/read witness: %d/%d/%d/%d", patchMatches, readMatches, workerModel, reviewModel)
	}
	// 固定 Program 自己真实读取候选并独立执行新样本与坏输入；不接受模型自述。
	program := inspect(programRun)
	if program.Projection.State != domain.RunCompleted || !program.Projection.VerificationSucceeded || program.Projection.LastMutationSeq != 0 {
		t.Fatal("program not an independent successful fixed check")
	}
	outputExpected := "CANDIDATE_SHA256=" + draftSHA + "\n" + spec.CheckOutputLine + "\nINVALID_EXIT=5\nCANDIDATE_UNINSTALLED=true\n"
	outputMatches, finished, programStarts := 0, 0, 0
	for _, event := range program.Events {
		switch event.Type {
		case domain.EventModelRequestStarted:
			t.Fatal("fixed Program requested model")
		case domain.EventOperationStarted:
			if event.OperationID != nil && *event.OperationID == programOps[0] {
				programStarts++
			}
		case domain.EventOperationSucceeded:
			if event.OperationID == nil || *event.OperationID != programOps[0] {
				t.Fatal("Program succeeded unrelated operation")
			}
			var x struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			var data learnExecResult
			if json.Unmarshal(event.Payload, &x) != nil || x.ToolName != "exec_command" || !x.Result.OK || x.Result.Truncated || json.Unmarshal(x.Result.Data, &data) != nil || data.ExitCode != 0 || data.OutputCapped || !reflect.DeepEqual(data.Argv, []string{"./verify-candidate"}) || data.Stdout != outputExpected {
				t.Fatalf("original Program output mismatch: %+v", data)
			}
			outputMatches++
		case domain.EventVerificationFinished:
			var x domain.VerificationFinishedPayload
			if json.Unmarshal(event.Payload, &x) != nil || !x.OK {
				t.Fatal("fixed acceptance failed")
			}
			finished++
		case domain.EventOperationFailed, domain.EventOperationCancelled:
			t.Fatal("unexpected fixed Program operation failure")
		}
	}
	if outputMatches != 1 || finished != 1 || programStarts != 1 {
		t.Fatal("Program one-shot independent evidence missing")
	}
	// 测试操作者明确制作同一候选提交；产品交付检查无 Git 写权限。
	if status := formalLearningGit(t, fixture.workspace, "status", "--short", "--untracked-files=all"); status != "?? "+spec.Relative() {
		t.Fatalf("unexpected candidate changes: %q", status)
	}
	formalLearningGit(t, fixture.workspace, "add", "--", spec.Relative())
	formalLearningGit(t, fixture.workspace, "commit", "-qm", "formal learning candidate")
	head := formalLearningGit(t, fixture.workspace, "rev-parse", "HEAD")
	tree := formalLearningGit(t, fixture.workspace, "rev-parse", "HEAD^{tree}")
	if formalLearningGit(t, fixture.workspace, "rev-parse", "HEAD^") != parent {
		t.Fatal("candidate parent drift")
	}
	if blob := []byte(formalLearningGit(t, fixture.workspace, "show", "HEAD:"+spec.Relative())); string(blob) != draft || goalMemoryRefSHA(blob) != draftSHA {
		t.Fatal("Git blob not exactly reviewed candidate")
	}
	check := func(expected int, h string, seq uint64) []byte {
		return fixture.run(t, expected, "task", "delivery-check", id, "--head", h, "--expect-seq", number(seq))
	}
	delivery := twoRoundJSON[app.TaskDeliveryCheck](t, check(0, head, w.Sequence))
	if delivery.Head != head || delivery.Tree != tree || delivery.Parent != parent || delivery.TaskID != created.ID || delivery.TaskRevision != reviewed.Revision || delivery.WorkflowID != w.WorkflowID || delivery.Sequence != w.Sequence || delivery.Phase != "waiting_human" || delivery.WorkerRunID != workerRun || delivery.ProgramRunID != programRun || delivery.ReviewRunID != report.ReviewRunID || delivery.ReviewedPlanDigest != plan.Digest || delivery.ReworkAttemptsUsed != 0 || !contract.ValidEvidenceDigest(delivery.ProgramEvidenceSHA256) || !contract.ValidEvidenceDigest(delivery.ReviewEvidenceSHA256) || !contract.ValidEvidenceDigest(delivery.VerificationDigest) {
		t.Fatal("candidate Git delivery not bound to formal Task", delivery)
	}
	check(cli.ExitFailed, parent, w.Sequence)
	check(cli.ExitFailed, head, w.Sequence+1)
	if again := twoRoundJSON[app.TaskDeliveryCheck](t, check(0, head, w.Sequence)); again != delivery {
		t.Fatal("read-only candidate evidence drift")
	}
	complete := func(expected int, rev uint64, run domain.RunID) []byte {
		return fixture.run(t, expected, "task", "complete", id, "--revision", number(rev), "--run", string(run))
	}
	complete(cli.ExitFailed, reviewed.Revision, report.ReviewRunID)
	if _, _, err := svc.ReadAcceptedTaskCriterion(ctx, scope, created.ID, reviewed.Revision, formalLearningCriterionID); err == nil {
		t.Fatal("unaccepted Task became a verified learning source")
	}
	if actual := fixture.get(t, created.ID); actual.Revision != reviewed.Revision || actual.Workflow.Sequence != w.Sequence || actual.Completion != nil {
		t.Fatal("candidate checks implicitly accepted Task")
	}
	fixture.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", number(w.Sequence), "--reason", "测试操作者核对固定程序、独审、原候选提交后明确批准工作流")
	approved := fixture.get(t, created.ID)
	if approved.State != task.Active || approved.Completion != nil || approved.Revision != reviewed.Revision || approved.Workflow == nil || !approved.Workflow.Finished || approved.Workflow.FinishState != "completed" || approved.Workflow.Sequence <= w.Sequence {
		t.Fatal("workflow acceptance implicitly completed Task")
	}
	complete(cli.ExitFailed, approved.Revision, programRun)
	complete(cli.ExitFailed, approved.Revision+1, report.ReviewRunID)
	complete(0, approved.Revision, report.ReviewRunID)
	accepted := fixture.get(t, created.ID)
	if accepted.State != task.Completed || accepted.Revision != approved.Revision+1 || accepted.Completion == nil || accepted.Completion.RunID != report.ReviewRunID || accepted.Completion.WorkflowID != w.WorkflowID || accepted.Completion.EvidenceRef == nil {
		t.Fatal("no explicit accepted Task source", accepted)
	}
	source, definition, err := svc.ReadAcceptedTaskCriterion(ctx, scope, created.ID, accepted.Revision, formalLearningCriterionID)
	if err != nil || source.TaskID != created.ID || source.TaskRevision != accepted.Revision || source.WorkspaceHash != accepted.WorkspaceHash || source.CriterionID != formalLearningCriterionID || source.ReviewRunID != string(report.ReviewRunID) || source.ReviewSequence != accepted.Completion.Sequence || source.ReviewEventHash != accepted.Completion.EventHash || source.AcceptanceDigest != accepted.Completion.AcceptanceDigest || source.EvidenceSHA256 != accepted.Completion.EvidenceRef.SHA256 || !reflect.DeepEqual(definition, accepted.Definition) {
		t.Fatal("exact accepted Task criterion source not proved", source, err)
	}
	if _, _, err := svc.ReadAcceptedTaskCriterion(ctx, scope, created.ID, approved.Revision, formalLearningCriterionID); err == nil {
		t.Fatal("stale accepted rev unexpectedly read")
	}
	if last := formalLearningGit(t, fixture.workspace, "status", "--short", "--untracked-files=all"); strings.TrimSpace(last) != "" {
		t.Fatalf("candidate Git changed outside formal Task: %q", last)
	}
	cold := inspect(report.ReviewRunID)
	if !reflect.DeepEqual(cold.Events, review.Events) {
		t.Fatal("explicit acceptance rewrote original Review journal")
	}
	t.Logf("正式 Task %s revision %d, worker=%s program=%s review=%s; 2 exact tool asks, fixed Program 1; formal physical surrogate requests 2+2 (prior discovery separate); candidate raw SHA=%s Git HEAD=%s; Program output and independent Review matched candidate; two explicit human gates, source evidence=%s. No actual model or quality claim.", id, accepted.Revision, workerRun, programRun, report.ReviewRunID, draftSHA, head, source.EvidenceSHA256)
	return accepted
}
