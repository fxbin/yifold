//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type publicParallelV2E2EFixture struct {
	service                Service
	scope                  TaskScope
	goal, task             Task
	definition             WorkflowDefinition
	prepared               TaskView
	handoff                []byte
	sequenceDigest, hostID string
	host                   *os.Root
	options                PreparedTaskFirstStartOptions
	http                   *publicParallelV2HTTPFixture
	home, head, tree       string
	index                  []byte
}

func (f *publicParallelV2E2EFixture) git(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"-c", "commit.gpgSign=false", "-c", "index.version=2", "-c", "core.hooksPath=" + f.home}, args...)...)
	cmd.Dir = f.scope.Workspace
	cmd.Env = []string{"HOME=" + f.home, "PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=0", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_AUTHOR_NAME=Synthetic Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Synthetic Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid", "GIT_AUTHOR_DATE=2026-12-25T00:00:00Z", "GIT_COMMITTER_DATE=2026-12-25T00:00:00Z"}
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("隔离 Git %s: %v: %s", args[0], err, raw)
	}
	return strings.TrimSpace(string(raw))
}

func newPublicParallelV2E2EFixture(t *testing.T) *publicParallelV2E2EFixture {
	t.Helper()
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(parent, ".agents", "evidence", "task-parallel-v2-proof", "public-e2e")
	f := &publicParallelV2E2EFixture{scope: TaskScope{Workspace: filepath.Join(base, "workspace"), StateDir: filepath.Join(base, "state")}, home: filepath.Join(parent, "empty-home")}
	for _, p := range []string{f.scope.Workspace, f.scope.StateDir, f.home} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	f.http = newPublicParallelV2HTTPFixture(t, f.scope.Workspace)
	f.http.writeSource(t)
	f.git(t, "init", "-q")
	f.git(t, "add", "--", f.http.sourcePaths[0], f.http.sourcePaths[1])
	f.git(t, "commit", "-q", "-m", "synthetic independent facts")
	f.head, f.tree = f.git(t, "rev-parse", "HEAD"), f.git(t, "rev-parse", "HEAD^{tree}")
	f.index, err = os.ReadFile(filepath.Join(f.scope.Workspace, ".git", "index"))
	if err != nil || f.git(t, "status", "--porcelain=v1", "--untracked-files=all") != "" || f.git(t, "remote") != "" {
		t.Fatal("隔离 Git 初始证据", err)
	}
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL = f.http.endpoint
	cfg.Provider.Model = f.http.model
	cfg.Provider.Admission = config.ProviderAdmissionRequired
	cfg.Provider.APIKeyEnv = taskParallelNoCredentialV2
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.Capability.StopReasons = []string{"stop", "tool_calls"}
	cfg.Policy.EnvAllow = nil
	cfg.Verification.VolatilePaths = nil
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	f.scope.Config = cfg
	if _, _, err := taskParallelExecutionScopeV2(f.scope); err != nil {
		t.Fatal("固定隔离scope", err)
	}
	def := TaskDefinition{Goal: "Synthetic fixture: research independently; create and verify the fixed answer marker", Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Statement: "Create answer.txt containing the fixture-result marker verified by the frozen check", Required: true, Checks: []string{"check"}}}}
	if f.goal, err = f.service.CreateTask(ctx, f.scope, def); err != nil {
		t.Fatal("goal", err)
	}
	if f.task, err = f.service.CreateTask(ctx, f.scope, def); err != nil {
		t.Fatal("child", err)
	}
	budgets := workflow.TaskParallelBudgetsV2{ResearchA: 2, ResearchB: 2, Worker: 2, Review: 2}
	plan, err := f.service.PreviewTaskParallelPlanV2(ctx, f.scope, f.task.ID, 0, budgets)
	if err != nil {
		t.Fatal("plan", err)
	}
	if f.definition, err = f.service.SaveTaskParallelPlanV2(ctx, f.scope, f.task.ID, f.task.Revision, 0, plan.Digest, budgets); err != nil {
		t.Fatal("save", err)
	}
	f.http.admit(t, f.scope, f.definition)
	manifest, err := f.service.BuildGoalSequenceParallelV2(ctx, f.scope, f.goal.ID, f.goal.Revision, []GoalSequenceItem{{TaskID: f.task.ID, CriterionID: "criterion", TaskRevision: f.task.Revision, DefinitionRevision: f.definition.Revision}})
	if err != nil {
		t.Fatal("sequence", err)
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	handoff, err := f.service.ExportGoalHandoffParallelV2(ctx, f.scope, f.goal.ID, f.goal.Revision, raw)
	if err != nil {
		t.Fatal("handoff", err)
	}
	f.sequenceDigest = handoff.Checkpoint.SequenceDigest
	f.handoff, err = json.Marshal(handoff)
	if err != nil {
		t.Fatal(err)
	}
	f.assertPrefix(t, 0)
	f.prepared, err = f.service.PrepareGoalNextTaskParallelV2(ctx, f.scope, f.handoff, GoalNextPreparation{TaskID: f.task.ID, SequenceDigest: f.sequenceDigest, PlanDigest: plan.Digest, ConfigFingerprint: cfg.Fingerprint()})
	if err != nil || f.prepared.WorkflowBinding == nil {
		t.Fatal("prepare", err)
	}
	wid := workflow.ID(f.prepared.WorkflowBinding.WorkflowID)
	f.options = PreparedTaskFirstStartOptions{Revision: f.prepared.Revision, WorkflowID: wid, DefinitionRevision: f.definition.Revision}
	control, err := ResolveRuntimeHostControlScope(f.scope.Workspace, f.scope.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	hostBase, err := control.OpenRuntimeHostControlBase(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hostBase.Close() })
	f.hostID = "11111111111111111111111111111111"
	if err := hostBase.Mkdir(f.hostID, 0700); err != nil {
		t.Fatal(err)
	}
	f.host, _, err = OpenRuntimeHostPrivateDirectory(hostBase, f.hostID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.host.Close() })
	if err := WriteRuntimeHostSelection(f.host, f.hostID, RuntimeHostSelectedTask{Task: f.task.ID, Revision: f.prepared.Revision, Workflow: string(wid), DefinitionRevision: f.definition.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRuntimeHostMarker(f.host, HostControlDispatchLock); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *publicParallelV2E2EFixture) assertPrefix(t *testing.T, want int) {
	t.Helper()
	p, err := (Service{}).ReadGoalHandoffProgressParallelV2(context.Background(), f.scope, f.handoff)
	if err != nil || p.Preview.AcceptedPrefix != want || p.Preview.Total != 1 || !p.Preview.ReviewOnly || p.Preview.SequenceDigest != f.sequenceDigest ||
		p.Preview.GoalTaskID != f.goal.ID || p.Preview.GoalRevision != f.goal.Revision || len(p.Items) != 1 || p.Items[0].TaskID != f.task.ID || p.Items[0].CriterionID != "criterion" {
		t.Fatalf("原目标精确进度 want=%d actual=%+v err=%v", want, p, err)
	}
	if want == 1 && (p.Preview.Status != "listed_tasks_accepted" || p.Items[0].Status != "accepted") {
		t.Fatal("清单未明确验收", p)
	}
	goal, err := (Service{}).GetTask(context.Background(), f.scope, f.goal.ID)
	if err != nil || goal.State != task.Active || goal.Revision != f.goal.Revision || goal.Completion != nil {
		t.Fatal("父目标不应自动完成", goal.State, err)
	}
	t.Logf("原Goal=%s prefix=%d/1 status=%s parent active rev=%d", f.goal.ID, want, p.Preview.Status, goal.Revision)
}

func (f *publicParallelV2E2EFixture) start(ctx context.Context, approve TaskParallelToolApproverV2) (TaskView, error) {
	return f.service.StartManualHostPreparedGoalTaskParallelV2ThroughReview(ctx, f.scope, f.task.ID, f.options, f.handoff, f.sequenceDigest, f.hostID, f.host, approve)
}

// 审批选择以当前独立冷Journal的原提议为权威；回调不写任何结果或放宽Policy。
func (f *publicParallelV2E2EFixture) checkApproval(t *testing.T, ctx context.Context, r TaskParallelToolApprovalRequestV2) {
	t.Helper()
	cold, err := (Service{}).Inspect(ctx, f.scope.Workspace, f.scope.StateDir, f.scope.Config, r.RunID, true)
	if err != nil {
		t.Fatal("原待审批Journal", err)
	}
	p := cold.Projection
	if p.PendingApproval == nil || p.PendingOperation != nil || p.PendingApproval.OperationID != r.OperationID ||
		p.PendingApproval.Fingerprint != r.Fingerprint || p.PendingApproval.Summary != r.Summary || len(cold.Events) == 0 ||
		cold.Events[len(cold.Events)-1].Type != domain.EventApprovalRequested {
		t.Fatal("实际待审批身份未绑定", r)
	}
	proposed := 0
	marker := filepath.Join(f.scope.Workspace, "answer.txt")
	for _, e := range cold.Events {
		if e.OperationID == nil || *e.OperationID != r.OperationID {
			continue
		}
		if e.Type == domain.EventOperationStarted {
			t.Fatal("不允许实际操作先于人工审批", r)
		}
		if e.Type != domain.EventToolCallProposed && e.Type != domain.EventVerificationCommandProposed {
			continue
		}
		var b struct {
			ToolName  string          `json:"tool_name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(e.Payload, &b) != nil || publicParallelV2SHA(b.Arguments) != r.ArgumentsSHA256 {
			t.Fatal("原参数摘要不符", r)
		}
		switch r.StepID {
		case "worker":
			var patch struct{ Path, Mode, ExpectedSHA256, Content string }
			var args struct {
				Path           string `json:"path"`
				Mode           string `json:"mode"`
				ExpectedSHA256 string `json:"expected_sha256"`
				Content        string `json:"content"`
			}
			if json.Unmarshal(b.Arguments, &args) != nil {
				t.Fatal("patch args")
			}
			patch.Path, patch.Mode, patch.ExpectedSHA256, patch.Content = args.Path, args.Mode, args.ExpectedSHA256, args.Content
			if b.ToolName != "apply_patch" || r.ToolName != "apply_patch" || e.Type != domain.EventToolCallProposed ||
				patch.Path != "answer.txt" || patch.Mode != "create" || patch.ExpectedSHA256 != "absent" || patch.Content != string(f.http.answerBytes) {
				t.Fatal("唯一固定写入合同不符", r)
			}
			if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("审批前marker须缺失", err)
			}
		case "program":
			a, err := contract.ParseExecArguments(b.Arguments)
			if err != nil || r.ToolName != "exec_command" || e.Type != domain.EventVerificationCommandProposed ||
				!slices.Equal(a.Argv, []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}) || (a.CWD != "" && a.CWD != ".") || len(a.Env) != 0 || len(a.EnvRefs) != 0 {
				t.Fatal("唯一固定程序合同不符", r, err)
			}
			raw, err := os.ReadFile(marker)
			if err != nil || !bytes.Equal(raw, f.http.answerBytes) {
				t.Fatal("程序审批前原worker写入未完成", err)
			}
		default:
			t.Fatal("不允许额外角色审批", r)
		}
		proposed++
	}
	if proposed != 1 {
		t.Fatal("原审批须绑定唯一提议", proposed)
	}
	t.Logf("实际明确审批 role=%s run=%s op=%s fingerprint=%s args=%s predispatch_seq=%d", r.StepID, r.RunID, r.OperationID, r.Fingerprint, r.ArgumentsSHA256, p.LastSeq)
}

func (f *publicParallelV2E2EFixture) assertGit(t *testing.T, marker bool) {
	t.Helper()
	expected := ""
	if marker {
		expected = "?? answer.txt"
	}
	if f.git(t, "rev-parse", "HEAD") != f.head || f.git(t, "rev-parse", "HEAD^{tree}") != f.tree || f.git(t, "remote") != "" || f.git(t, "status", "--porcelain=v1", "--untracked-files=all") != expected {
		t.Fatal("原隔离Git出现非唯一标记变更")
	}
	raw, err := os.ReadFile(filepath.Join(f.scope.Workspace, ".git", "index"))
	if err != nil || !bytes.Equal(raw, f.index) {
		t.Fatal("原Git index变动", err)
	}
	for i, path := range f.http.sourcePaths {
		raw, err := os.ReadFile(filepath.Join(f.scope.Workspace, path))
		if err != nil || !bytes.Equal(raw, f.http.sourceBytes[i]) {
			t.Fatal("原研究文件变动", path, err)
		}
	}
	path := filepath.Join(f.scope.Workspace, "answer.txt")
	if marker {
		raw, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(raw, f.http.answerBytes) {
			t.Fatal("唯一marker不符", err)
		}
	} else if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("意外marker", err)
	}
}

func TestPublicGoalTaskParallelV2ThroughReviewE2E(t *testing.T) {
	f := newPublicParallelV2E2EFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := f.service.PreviewManualHostPreparedGoalParallelV2ThroughReview(ctx, f.scope, f.task.ID, f.options, f.handoff, f.sequenceDigest); err != nil {
		t.Fatal("公开实际准入预览", err)
	}
	f.assertPrefix(t, 0)
	f.assertGit(t, false)
	if s := f.http.stats(); s.Probe != 2 || s.ResearchA+s.ResearchB+s.Writer+s.Review+s.Rejected != 0 {
		t.Fatal("预览或准备提前请求模型", s)
	}
	var approvals []TaskParallelToolApprovalRequestV2
	view, err := f.start(ctx, func(ctx context.Context, r TaskParallelToolApprovalRequestV2) (TaskParallelToolApprovalDecisionV2, error) {
		if len(approvals) >= 2 || r.StepID != []string{"worker", "program"}[len(approvals)] {
			t.Fatal("审批额外或错序", r)
		}
		f.checkApproval(t, ctx, r)
		approvals = append(approvals, r)
		return TaskParallelToolApprovalDecisionV2{RunID: r.RunID, OperationID: r.OperationID, Fingerprint: r.Fingerprint, Approve: true, Reason: "合成夹具：只确认本次精确操作"}, nil
	})
	if err != nil {
		t.Fatalf("公开实际目标并行整链：%v", err)
	}
	if len(approvals) != 2 || view.State != task.Active || view.Completion != nil || view.Workflow == nil || view.Workflow.ParallelV2 == nil || view.Workflow.Finished || view.Workflow.Phase != "waiting_human" || view.Workflow.Verification == nil {
		t.Fatalf("应明确等待人工验收: %+v", view.Workflow)
	}
	// 现场结束后独立冷读取，不用启动回执自证持久结果。
	if err := WriteRuntimeHostMarker(f.host, RuntimeHostClosedMarker); err != nil {
		t.Fatal(err)
	}
	cold, err := (Service{}).GetTask(ctx, f.scope, f.task.ID)
	if err != nil || !reflect.DeepEqual(view.Workflow, cold.Workflow) || cold.Revision != view.Revision {
		t.Fatal("原Task/Workflow冷读不符", err)
	}
	f.assertPrefix(t, 0)
	f.assertGit(t, true)
	stats := f.http.stats()
	if stats.Probe != 2 || stats.ResearchA != 2 || stats.ResearchB != 2 || stats.Writer != 2 || stats.Review != 2 || stats.Rejected != 0 || !stats.RootOverlap || !stats.RootReturned[0] || !stats.RootReturned[1] {
		t.Fatalf("真实本机HTTP回环 2+2+2+2+2 不符: %+v", stats)
	}
	overlapStart, overlapEnd := stats.RootEntered[0], stats.RootLeft[0]
	if stats.RootEntered[1].After(overlapStart) {
		overlapStart = stats.RootEntered[1]
	}
	if stats.RootLeft[1].Before(overlapEnd) {
		overlapEnd = stats.RootLeft[1]
	}
	if !overlapEnd.After(overlapStart) {
		t.Fatal("真实两根HTTP物理重叠必须严格为正")
	}
	t.Logf("实际两根并发同步屏障重叠=%s", overlapEnd.Sub(overlapStart))
	report := cold.Workflow.Verification
	provenance := report.ResearchProvenance
	if provenance == nil || len(provenance.Roots) != 2 || provenance.JoinRunID != report.WorkerRunID || provenance.TaskID != string(cold.ID) || provenance.WorkflowID != f.options.WorkflowID || provenance.GoalSequenceDigest != f.sequenceDigest || report.Evaluation.Verdict != contract.VerdictPassed {
		t.Fatal("原双根汇合/独审报告未完整绑定", report)
	}
	// 独立从每个真实 Run 的持久 Journal 核对终态/调用/原工具事实。
	expectedIDs := []string{"research-a", "research-b", "worker", "program", "review", "accept"}
	if len(cold.Workflow.ParallelV2.Nodes) != 6 {
		t.Fatal("专属图节点数量")
	}
	runs := map[domain.RunID]bool{}
	sessions := map[string]bool{}
	for i, n := range cold.Workflow.ParallelV2.Nodes {
		if n.StepID != expectedIDs[i] {
			t.Fatal("节点顺序错误", n.StepID)
		}
		if i == 5 {
			if n.RunID != "" {
				t.Fatal("人工门不能是模型Run")
			}
			break
		}
		if n.RunID == "" || runs[n.RunID] || (i < 4 && (n.SessionID == "" || sessions[n.SessionID])) || (i == 4 && n.SessionID != "") || n.RunHead == nil || n.CreationAnchor == nil || n.Output == nil || n.State != workflow.TaskParallelSucceededV2 {
			t.Fatal("独立原Run及终态锚点不足", n)
		}
		runs[n.RunID] = true
		if n.SessionID != "" {
			sessions[n.SessionID] = true
		}
		d, err := (Service{}).Inspect(ctx, f.scope.Workspace, f.scope.StateDir, f.scope.Config, n.RunID, true)
		if err != nil || len(d.Events) == 0 {
			t.Fatal("独立冷读原Run", n.StepID, err)
		}
		p := d.Projection
		last := d.Events[len(d.Events)-1]
		if p.ID != n.RunID || p.SessionID != n.SessionID || p.State != domain.RunCompleted || p.LastSeq != n.RunHead.Sequence || last.EventHash != n.RunHead.EventHash ||
			p.PendingApproval != nil || p.PendingOperation != nil || p.ParentRunID != "" {
			t.Fatal("实际Run终态/锚点不同", n.StepID)
		}
		model, started, succeeded, granted, verify := 0, 0, 0, 0, 0
		var finalResult contract.ToolResult
		var op domain.OperationID
		var askSeq, grantSeq, startedSeq, succeededSeq uint64
		for _, e := range d.Events {
			switch e.Type {
			case domain.EventModelRequestStarted:
				model++
			case domain.EventApprovalRequested:
				if i != 2 && i != 3 {
					t.Fatal("只读角色出现审批")
				}
				a := approvals[i-2]
				var b struct {
					Fingerprint string `json:"fingerprint"`
				}
				if a.RunID != n.RunID || e.OperationID == nil || *e.OperationID != a.OperationID || json.Unmarshal(e.Payload, &b) != nil || b.Fingerprint != a.Fingerprint || askSeq != 0 {
					t.Fatal("原真实Ask与批准坐标不一致", n.StepID)
				}
				askSeq = e.Seq
			case domain.EventOperationStarted:
				started++
				if e.OperationID == nil || op != "" {
					t.Fatal("原操作必须唯一开始")
				}
				op = *e.OperationID
				startedSeq = e.Seq
			case domain.EventOperationSucceeded:
				succeeded++
				if e.OperationID == nil || *e.OperationID != op || e.Seq <= startedSeq {
					t.Fatal("原操作未准确结算")
				}
				succeededSeq = e.Seq
				var a struct {
					Result contract.ToolResult `json:"result"`
				}
				if json.Unmarshal(e.Payload, &a) != nil {
					t.Fatal("原工具回执无法解码")
				}
				finalResult = a.Result
			case domain.EventApprovalGranted:
				granted++
				if i != 2 && i != 3 {
					t.Fatal("只读角色出现授权")
				}
				a := approvals[i-2]
				var b struct {
					Fingerprint string `json:"fingerprint"`
				}
				if a.RunID != n.RunID || e.OperationID == nil || *e.OperationID != a.OperationID || json.Unmarshal(e.Payload, &b) != nil || b.Fingerprint != a.Fingerprint || grantSeq != 0 {
					t.Fatal("真实Grant与原选择不一致", n.StepID)
				}
				grantSeq = e.Seq
			case domain.EventVerificationFinished:
				var a domain.VerificationFinishedPayload
				if json.Unmarshal(e.Payload, &a) != nil || (i == 3 && !a.OK) || (i != 3 && a.OK) {
					t.Fatal("原角色验证事件与固定程序角色契约不符", n.StepID, string(e.Payload))
				}
				if a.OK {
					verify++
				}
			}
		}
		if model != int(n.ModelRequests) || started != 1 || succeeded != 1 || !finalResult.OK {
			t.Fatal("原物理工具/模型次数不符", n.StepID, model, started, succeeded)
		}
		if i == 2 || i == 3 {
			a := approvals[i-2]
			if op != a.OperationID || !(askSeq > 0 && askSeq < grantSeq && grantSeq < startedSeq && startedSeq < succeededSeq) {
				t.Fatal("原明确Ask→Grant→Started→Succeeded顺序错误", n.StepID)
			}
			t.Logf("原%s审批授权及操作身份=%s ask=%d grant=%d started=%d succeeded=%d", n.StepID, op, askSeq, grantSeq, startedSeq, succeededSeq)
		}
		switch i {
		case 0, 1:
			src := provenance.Roots[i]
			if model != 2 || granted != 0 || p.LastMutationSeq != 0 || p.LastAssistantMessage != f.http.rootAnswers[i] || src.StepID != n.StepID || src.RunID != n.RunID || src.SessionID != n.SessionID || src.TerminalAnchor != *n.RunHead ||
				stats.ReadSHAs[i] != publicParallelV2SHA(f.http.sourceBytes[i]) || finalResult.SHA256 != stats.ReadSHAs[i] {
				t.Fatal("真实研究结果/工具/原来源不符", n.StepID)
			}
		case 2:
			if model != 2 || n.RunID != report.WorkerRunID || p.LastMutationSeq == 0 || granted != 1 || !strings.Contains(p.Task, f.http.rootAnswers[0]) || !strings.Contains(p.Task, f.http.rootAnswers[1]) || publicParallelV2SHA([]byte(p.Task)) != provenance.JoinPromptSHA256 {
				t.Fatal("真实Writer未使用确切双根结果", p.Task)
			}
		case 3:
			if model != 0 || n.RunID != report.ProgramRunID || granted != 1 || verify != 1 || !p.VerificationSucceeded || p.LastMutationSeq != 0 {
				t.Fatal("固定程序没有真实独立通过", n.StepID)
			}
		case 4:
			if model != 2 || n.RunID != report.ReviewRunID || granted != 0 || p.LastMutationSeq != 0 || finalResult.SHA256 != publicParallelV2SHA(f.http.answerBytes) {
				t.Fatal("独立审查没有实际只读新marker")
			}
		}
		t.Logf("角色=%s run=%s session=%s seq=%d model=%d tool=%d approval=%d verified=%d", n.StepID, n.RunID, n.SessionID, n.RunHead.Sequence, model, succeeded, granted, verify)
	}
	rd, err := taskParallelResearchDigestV2(report)
	if err != nil {
		t.Fatal(err)
	}
	vd, err := workflowVerificationDigest(report)
	if err != nil {
		t.Fatal(err)
	}
	subject, ok := report.Scope.Object(workflowReviewCoverageID)
	if !ok {
		t.Fatal("独立审查缺原候选版本")
	}
	decision := TaskParallelGateDecisionV2{WorkflowID: f.options.WorkflowID, Sequence: cold.Workflow.Sequence, HeadHash: cold.Workflow.ParallelV2.HeadHash, VerificationDigest: vd, ResearchProvenanceDigest: rd, WorkspaceObservation: subject.Version, Decision: workflow.GateApproved, Reason: "合成夹具：核对真实双根、唯一写、固定程序及独审后明确批准"}
	wrong := []TaskParallelGateDecisionV2{decision, decision, decision, decision, decision}
	wrong[0].Sequence++
	wrong[1].HeadHash = fmt.Sprintf("%064x", 1)
	wrong[2].VerificationDigest = publicParallelV2SHA([]byte("wrong report"))
	wrong[3].ResearchProvenanceDigest = publicParallelV2SHA([]byte("wrong roots"))
	wrong[4].WorkspaceObservation = publicParallelV2SHA([]byte("wrong observation"))
	for _, bad := range wrong {
		if _, err := f.service.DecideTaskParallelGateV2(ctx, f.scope, f.task.ID, cold.Revision, f.handoff, f.sequenceDigest, bad); err == nil {
			t.Fatal("错人审选择被接受", bad)
		}
	}
	unchanged, err := (Service{}).GetTask(ctx, f.scope, f.task.ID)
	if err != nil || unchanged.Revision != cold.Revision || !reflect.DeepEqual(unchanged.Workflow, cold.Workflow) {
		t.Fatal("错误人审更改原链", err)
	}
	if _, err := f.service.ReviewGoalTaskParallelCompletionV2(ctx, f.scope, f.task.ID, f.handoff, f.sequenceDigest); err == nil {
		t.Fatal("人工流程门前不得Task验收")
	}
	accepted, err := f.service.DecideTaskParallelGateV2(ctx, f.scope, f.task.ID, cold.Revision, f.handoff, f.sequenceDigest, decision)
	if err != nil || accepted.Workflow == nil || !accepted.Workflow.Finished || accepted.Workflow.FinishState != workflow.RunStateCompleted || accepted.State != task.Active || accepted.Completion != nil {
		t.Fatal("明确流程门不应替代Task完成", err)
	}
	if _, err := f.service.DecideTaskParallelGateV2(ctx, f.scope, f.task.ID, cold.Revision, f.handoff, f.sequenceDigest, decision); err == nil {
		t.Fatal("旧人审决定重放")
	}
	gateCold, err := (Service{}).GetTask(ctx, f.scope, f.task.ID)
	if err != nil || !reflect.DeepEqual(gateCold.Workflow, accepted.Workflow) || gateCold.Revision != accepted.Revision {
		t.Fatal("旧人审重放更改原持久结果", err)
	}
	f.assertPrefix(t, 0)
	choice, err := f.service.ReviewGoalTaskParallelCompletionV2(ctx, f.scope, f.task.ID, f.handoff, f.sequenceDigest)
	if err != nil || !choice.ReviewOnly || choice.ReviewRunID != report.ReviewRunID || choice.TaskRevision != accepted.Revision || choice.GoalTaskID != f.goal.ID || choice.ResearchProvenanceDigest != rd || choice.VerificationDigest != vd {
		t.Fatal("实际Task验收审阅不符", choice, err)
	}
	wrongChoice := []GoalParallelTaskCompletionV2{choice, choice, choice}
	wrongChoice[0].TaskRevision++
	wrongChoice[1].ReviewRunID = report.WorkerRunID
	wrongChoice[2].EvidenceSHA256 = publicParallelV2SHA([]byte("wrong evidence"))
	for _, bad := range wrongChoice {
		if _, err := f.service.CompleteGoalTaskParallelV2(ctx, f.scope, f.handoff, bad); err == nil {
			t.Fatal("错Task验收被接受", bad)
		}
	}
	f.assertPrefix(t, 0)
	completed, err := f.service.CompleteGoalTaskParallelV2(ctx, f.scope, f.handoff, choice)
	if err != nil || completed.State != task.Completed || completed.Completion == nil || completed.Completion.RunID != report.ReviewRunID {
		t.Fatal("实际Task验收失败", err)
	}
	f.assertPrefix(t, 1)
	if _, err := f.service.CompleteGoalTaskParallelV2(ctx, f.scope, f.handoff, choice); err == nil {
		t.Fatal("旧Task验收回执重放")
	}
	if _, err := f.start(ctx, func(context.Context, TaskParallelToolApprovalRequestV2) (TaskParallelToolApprovalDecisionV2, error) {
		t.Fatal("已结束原链重派")
		return TaskParallelToolApprovalDecisionV2{}, errors.New("unexpected")
	}); err == nil {
		t.Fatal("旧首启重放")
	}
	final, err := (Service{}).GetTask(ctx, f.scope, f.task.ID)
	wantFinalWorkflow := *accepted.Workflow
	wantFinalWorkflow.TaskState = string(task.Completed)
	if err != nil || final.State != task.Completed || final.Revision != completed.Revision || final.Completion == nil || final.Completion.RunID != report.ReviewRunID || !reflect.DeepEqual(final.Workflow, &wantFinalWorkflow) {
		t.Fatal("终态原证据冷读或重放副作用", err)
	}
	f.assertGit(t, true)
	if !reflect.DeepEqual(stats, f.http.stats()) {
		t.Fatal("人工门、冷读或重放发生额外HTTP")
	}
	t.Logf("实际公开V2固定合成标记整链：物理本机HTTP10 (probe2、双根4、writer2、review2)，真实程序1、明确操作审批2/流程人审1/Task验收1；原Git HEAD/tree/index/研究文件不变，唯一answer.txt未跟踪。0外部/真实LLM。")
}
