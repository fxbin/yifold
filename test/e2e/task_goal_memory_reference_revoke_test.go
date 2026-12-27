//go:build e2e

// [INPUT]: 实际已验收来源、已捕获候选、已准备但未派发的下一批及已审参考。
// [OUTPUT]: 撤回后旧参考不得创建任何目标运行或推进交接；原已验收事实不撤销。
// [POS]: 仅隔离真实 Go/Git/本机 HTTP 替身与公开 App 入口；不使用外部模型。
package e2e_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
)

func TestGoalMemoryReferenceRevokedBeforeExplicitStart(t *testing.T) {
	p := prepareGoalMemoryReferenceE2E(t)
	ctx := t.Context()
	scope := p.scope
	service := app.Service{}
	counts := p.f.counts()
	if counts.DoubleWorker != 3 || counts.DoubleReview != 2 ||
		counts.TripleWorker != 0 || counts.TripleReview != 0 || len(p.f.memoryObservations()) != 0 {
		t.Fatalf("原A运行/独审及B尚未派发预条件不成立: %+v", counts)
	}

	// 从真正读回的原交接、任务与运行记录确认 A 成功验收，B 只准备原实例。
	get := func(id app.TaskID) app.TaskView {
		t.Helper()
		v, err := (app.Service{}).GetTask(ctx, scope, id)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	goal, source, target := get(p.goal.ID), get(p.source.ID), get(p.target.ID)
	if goal.State != task.Active || goal.Completion != nil ||
		source.State != task.Completed || source.Completion == nil ||
		target.State != task.Active || target.Revision != p.loc.TaskRevision ||
		target.WorkflowBinding == nil || target.WorkflowBinding.Attached ||
		target.WorkflowBinding.WorkflowID != p.loc.WorkflowID || target.Workflow != nil ||
		len(target.Assignments) != 0 || p.loc.AttachedBeforeDispatch || target.Completion != nil {
		t.Fatal("源任务未人工验收或目标并非同一已准备未挂接实例")
	}
	resume := func(raw []byte) app.GoalNextTaskPreview {
		t.Helper()
		v, err := (app.Service{}).ResumeGoalHandoff(ctx, scope, raw)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	oldProgress, nextProgress := resume(p.previous), resume(p.current)
	if oldProgress.Status != "listed_tasks_accepted" || oldProgress.AcceptedPrefix != 1 || oldProgress.Total != 1 ||
		nextProgress.Status != "blocked" || nextProgress.AcceptedPrefix != 1 ||
		nextProgress.Total != 2 || nextProgress.TaskID != target.ID || nextProgress.SequenceDigest != p.loc.SequenceDigest {
		t.Fatal("原批次边界或当前待启动子项不成立")
	}
	if p.review.Reference.CandidateID != p.candidate.ID || p.review.Reference.Source.TaskID != source.ID ||
		p.review.Reference.Source.ReviewRunID != string(source.Completion.RunID) ||
		p.review.Reference.TargetTaskID != target.ID || string(p.review.Reference.TargetWorkflowID) != p.loc.WorkflowID ||
		p.review.Reference.TargetPreparedRevision != p.loc.TaskRevision {
		t.Fatal("引用并非原验收任务和原已准备目标")
	}

	runHistory := func() []app.RunHistoryItem {
		t.Helper()
		v, err := (app.Service{}).ListRuns(ctx, scope.Workspace, scope.StateDir, scope.Config)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	workflowHistory := func() []app.WorkflowStatusView {
		t.Helper()
		v, err := (app.Service{}).WorkflowHistory(ctx, app.WorkflowScope(scope))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	runs, workflows := runHistory(), workflowHistory()
	if len(runs) != 3 || len(workflows) != 1 {
		t.Fatalf("应仅有历史 A 的三个独立 Run/一个 Workflow；got %d/%d", len(runs), len(workflows))
	}
	journalEvents := func(history []app.RunHistoryItem) map[domain.RunID][]domain.Event {
		t.Helper()
		out := make(map[domain.RunID][]domain.Event, len(history))
		for _, run := range history {
			result, err := (app.Service{}).Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, run.ID, true)
			if err != nil || result.Projection.ID != run.ID || result.Projection.State != domain.RunCompleted || len(result.Events) == 0 {
				t.Fatalf("原run %s冷读证据不完整: %v", run.ID, err)
			}
			out[run.ID] = result.Events
		}
		return out
	}
	originalEvents := journalEvents(runs)

	readSource := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(scope.Workspace, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	originalA, originalB := readSource("double/double.go"), readSource("triple/triple.go")
	if originalA != doubleSource || originalB != tripleBeforeSource {
		t.Fatal("真实A源码已重构且B源码仍原版的独立事实缺失")
	}
	// 独立 Git HEAD/status 和源码内容证明工程保持不变；不将索引文件时间视为源码内容。
	head := p.f.git(t, "rev-parse", "HEAD")
	if head == p.f.initialHead || p.f.git(t, "status", "--porcelain") != "" {
		t.Fatal("原已验收候选未独立提交或工作区非干净")
	}

	inspectOptions := app.MemoryInspectOptions{CandidateID: p.candidate.ID, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config}
	inspect := func() memory.InspectResult {
		t.Helper()
		result, err := (app.Service{}).InspectMemory(ctx, inspectOptions)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	active := inspect()
	if active.Candidate.Status != memory.StatusActive || active.Candidate.ID != p.candidate.ID ||
		len(active.Audit) != 1 || active.Audit[0].Action != memory.AuditCaptured {
		t.Fatal("原候选未实际形成且仅有捕获审计")
	}
	revoked, err := service.RevokeMemory(ctx, app.MemoryRevokeOptions{
		CandidateID: p.candidate.ID, Reason: memory.RevokeHumanRequest,
		Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config,
	})
	if err != nil || revoked.Status != memory.StatusRevoked || revoked.ID != active.Candidate.ID {
		t.Fatalf("撤销原候选失败: %v", err)
	}
	after := inspect()
	expected := active.Candidate
	expected.Status = memory.StatusRevoked
	if !reflect.DeepEqual(after.Candidate, expected) || !reflect.DeepEqual(revoked, expected) ||
		len(after.Audit) != len(active.Audit)+1 || !reflect.DeepEqual(after.Audit[:len(active.Audit)], active.Audit) ||
		after.Audit[1].CandidateID != expected.ID || after.Audit[1].Action != memory.AuditRevoked ||
		after.Audit[1].Reason != memory.RevokeHumanRequest || after.Audit[1].OccurredAt.Before(active.Audit[0].OccurredAt) {
		t.Fatal("撤回必须保留候选身份/原证据/期限及捕获审计，追加唯一实际撤回记录")
	}
	status, err := (app.Service{}).ReadTaskMemoryStatus(ctx, scope, source.ID)
	if err != nil || status.Status != memory.StatusRevoked || status.CandidateID != expected.ID ||
		status.TaskID != source.ID || status.TaskRevision != source.Revision || status.ReviewRunID != source.Completion.RunID ||
		status.ExpiresAt == nil || !status.ExpiresAt.Equal(expected.ExpiresAt) {
		t.Fatalf("从原已验收任务冷读撤销状态不准确: %v", err)
	}
	// 与旧捕获语义一致：同源同TTL的重试返回原 revoked 候选，不会复活或延长。
	retrySelection := app.TaskMemorySelection{TaskID: source.ID, Revision: source.Revision, CriterionID: p.capture.Source.CriterionID,
		TTL: expected.ExpiresAt.Sub(expected.CreatedAt)}
	retry, err := (app.Service{}).CaptureTaskMemory(ctx, scope, retrySelection, p.capture.Digest)
	if err != nil || !reflect.DeepEqual(retry, expected) || !reflect.DeepEqual(inspect(), after) {
		t.Fatalf("原捕获回放不得复活、续期或增加审计: %v", err)
	}
	if _, err := (app.Service{}).ReviewPreparedGoalWorkerMemory(ctx, scope, p.current, p.previous, p.criterion); !errors.Is(err, app.ErrTaskConflict) {
		t.Fatalf("撤回后不再可新审同一历史参考: %v", err)
	}

	// 调用真实公开首启入口：仅旧审阅引用失效，其余原ID/修订/序列/配置未变。
	// 不应把“无法派发”错误当作成功；不得以普通Run或新ID重试。
	for i := 0; i < 2; i++ {
		if _, err := p.startReference(ctx, p.review.Reference.Digest); !errors.Is(err, app.ErrTaskConflict) {
			t.Fatalf("旧参考首启尝试 %d 未明确拒绝: %v", i+1, err)
		}
	}
	if !reflect.DeepEqual(p.f.counts(), counts) || len(p.f.memoryObservations()) != 0 {
		t.Fatal("旧引用发送了额外物理请求或向模型注入材料")
	}
	if !reflect.DeepEqual(get(goal.ID), goal) || !reflect.DeepEqual(get(source.ID), source) ||
		!reflect.DeepEqual(get(target.ID), target) {
		t.Fatal("撤销记忆/拒绝首启改变了原Goal或任务事实/修订/绑定")
	}
	loc, err := (app.Service{}).LocatePreparedGoalNext(ctx, scope, p.current)
	if err != nil || loc != p.loc || !reflect.DeepEqual(resume(p.previous), oldProgress) ||
		!reflect.DeepEqual(resume(p.current), nextProgress) {
		t.Fatalf("原已准备目标和已验收前缀不应因记忆撤销推进或丢失: %v", err)
	}
	if freshRuns, freshWorkflows := runHistory(), workflowHistory(); !reflect.DeepEqual(freshRuns, runs) ||
		!reflect.DeepEqual(freshWorkflows, workflows) || !reflect.DeepEqual(journalEvents(freshRuns), originalEvents) {
		t.Fatal("旧参考导致新 Run/StepStarted/挂接或改写原历史记录")
	}
	if !reflect.DeepEqual(inspect(), after) || p.f.git(t, "rev-parse", "HEAD") != head ||
		p.f.git(t, "status", "--porcelain") != "" || readSource("double/double.go") != originalA ||
		readSource("triple/triple.go") != originalB {
		t.Fatal("旧参考失败后原撤回证据、Git候选或文件不再一致")
	}
	t.Logf("real source accepted=%s candidate=%s audit=capture+revoke; target prepared=%s prefix=1/2; rejected old reference x2; physical Worker/Review A=3/2 B=0/0; workflow/run histories=1/3 unchanged",
		source.ID, expected.ID, target.ID)
}
