//go:build e2e && (darwin || linux)

// [INPUT]: 已核验历史标准的原准备任务；真实公开首启在 Provider 组装前景失败。
// [OUTPUT]: 核对已挂接、但尚无 Worker 创建事件的原 workflow 对普通首派发的受限恢复。
// [POS]: 仅本机临时 Go/Git 工程及环回替身，不造Journal、不删锁、不使用真实模型。
package e2e_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// interruptMemoryBeforeRun 通过公开 Provider 工厂自然返回失败，不创建伪造的
// 中间Journal状态。Boot此时已取得真实排他锁，attach CAS与原workflow创建已落盘。
func interruptMemoryBeforeRun(t *testing.T, g *preparedGoalMemoryReferenceE2E, memorySelected bool) app.TaskView {
	t.Helper()
	ctx := t.Context()
	before := g.f.get(t, g.target.ID)
	if before.WorkflowBinding == nil || before.WorkflowBinding.Attached || before.Workflow != nil || before.Revision != g.loc.TaskRevision {
		t.Fatal("非原待挂接任务")
	}
	workspaceDir := filepath.Join(g.scope.StateDir, "workspaces", before.WorkspaceHash)
	workflowLock := filepath.Join(workspaceDir, "workflow-locks", strings.TrimPrefix(goalMemorySHA(g.loc.WorkflowID), "sha256:")+".lock")
	runLock := filepath.Join(workspaceDir, "run.lock")
	providerBlocked := errors.New("synthetic provider assembly interrupted before original run creation")
	constructs := 0
	failing := app.Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		constructs++
		if cfg.Provider.BaseURL != g.scope.Config.Provider.BaseURL || cfg.Provider.Model != g.scope.Config.Provider.Model {
			t.Error("原配置未保持")
		}
		// 真正检测同实例及工作区双锁，而非依赖模拟布尔值。
		for _, path := range []string{runLock, workflowLock} {
			got, err := lock.AcquireExisting(path)
			if !errors.Is(err, lock.ErrHeld) {
				t.Errorf("原Provider组装阶段未独占在场锁: %v", err)
				if got != nil {
					_ = got.Release()
				}
			}
		}
		return nil, providerBlocked
	}}
	opts := app.PreparedTaskFirstStartOptions{
		Revision: g.loc.TaskRevision, WorkflowID: app.WorkflowID(g.loc.WorkflowID), DefinitionRevision: g.loc.Plan.DefinitionRevision,
	}
	var err error
	if memorySelected {
		_, err = failing.StartGoalNextTaskWorkflowWithMemoryReference(ctx, g.scope, g.target.ID, opts, g.current, g.previous, g.loc.SequenceDigest, g.criterion, g.review.Reference.Digest)
	} else {
		_, err = failing.StartGoalNextTaskWorkflow(ctx, g.scope, g.target.ID, opts, g.current, g.loc.SequenceDigest)
	}
	if !errors.Is(err, providerBlocked) || constructs != 1 {
		t.Fatal("不能确定真实中断边界", err, constructs)
	}
	// 既有文件锁仍在原位置，正常释放，而非删除或事后模拟。
	for _, path := range []string{runLock, workflowLock} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatal("原真实锁文件不存在", err)
		}
		got, err := lock.AcquireExistingPinned(path, info)
		if err != nil {
			t.Fatal("真实中断后未释放原锁", err)
		}
		if err := got.Release(); err != nil {
			t.Fatal(err)
		}
	}
	view := g.f.get(t, g.target.ID)
	w := view.Workflow
	if view.State != task.Active || view.Revision != before.Revision+1 || view.Completion != nil ||
		view.WorkflowBinding == nil || !view.WorkflowBinding.Attached || view.WorkflowBinding.GoalSequenceDigest != g.loc.SequenceDigest ||
		view.WorkflowBinding.WorkflowID != g.loc.WorkflowID || w == nil || w.Sequence != 1 || w.ResumeIndex != 0 ||
		w.Phase != "ready" || w.Finished || w.Paused || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.Steps) != 4 {
		t.Fatal("中断后不是真实已挂接但尚未首派发的原状态", view)
	}
	for _, step := range w.Steps {
		if step.RunID != "" || len(step.Attempts) != 0 {
			t.Fatal("中断前出现原StepStarted/RunCreated", step)
		}
	}
	runs, err := (app.Service{}).ListRuns(ctx, g.scope.Workspace, g.scope.StateDir, g.scope.Config)
	if err != nil || len(runs) != 3 {
		t.Fatal("必须只有真实前驱3Run", err, len(runs))
	}
	g.assertCalls(t, 3, 2, 0, 0)
	if len(g.f.memoryObservations()) != 0 {
		t.Fatal("尚未派发却已有wire历史材料")
	}
	t.Logf("真实中断 memorySelected=%v task=%s r%d workflow=%s seq=%d phase=%s：原两把OS锁在场且保留/释放，构造失败1，B Run/HTTP/StepStarted=0", memorySelected, view.ID, view.Revision, w.WorkflowID, w.Sequence, w.Phase)
	return view
}

func resumeInterruptedGoal(ctx context.Context, g *preparedGoalMemoryReferenceE2E) error {
	_, err := (app.Service{}).WorkflowResume(ctx, app.WorkflowResumeOptions{
		WorkflowID: app.WorkflowID(g.loc.WorkflowID), Workspace: g.scope.Workspace, StateDir: g.scope.StateDir,
		Config: g.scope.Config, Sequence: 1,
	})
	return err
}

func TestGoalWorkerMemoryInterruptedBeforeCreationBlocksGenericDispatch(t *testing.T) {
	g := prepareGoalMemoryReferenceE2E(t)
	g.f.mu.Lock()
	g.f.observeMissingMemory = true
	g.f.mu.Unlock()
	attached := interruptMemoryBeforeRun(t, g, true)
	f, svc, ctx := g.f, app.Service{}, t.Context()
	runsBefore, err := svc.ListRuns(ctx, g.scope.Workspace, g.scope.StateDir, g.scope.Config)
	if err != nil {
		t.Fatal(err)
	}
	goalBefore, sourceBefore := f.get(t, g.goal.ID), f.get(t, g.source.ID)
	// 独立核对原完整Journal以及实际持久文件，不以只读视图代替原历史。
	readEvents := func() map[domain.RunID][]domain.Event {
		t.Helper()
		out := map[domain.RunID][]domain.Event{}
		for _, item := range runsBefore {
			v, err := svc.Inspect(ctx, g.scope.Workspace, g.scope.StateDir, g.scope.Config, item.ID, true)
			if err != nil || v.Projection.ID != item.ID || len(v.Events) == 0 {
				t.Fatal("原前驱Journal冷读失败", err)
			}
			out[item.ID] = v.Events
		}
		return out
	}
	stateFiles := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		err := filepath.WalkDir(g.scope.StateDir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			// SQLite transient共享页/旁文件不充当业务证据，另逐原Journal校验。
			if entry.IsDir() || strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(g.scope.StateDir, path)
			if err != nil {
				return err
			}
			out[rel] = goalMemoryRefSHA(data)
			return nil
		})
		if err != nil || len(out) == 0 {
			t.Fatal("独立临时状态业务文件冻结", err)
		}
		return out
	}
	eventBefore := readEvents()
	stateBefore := stateFiles()
	headBefore := f.git(t, "rev-parse", "HEAD")
	sourceBytes := func() string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(g.scope.Workspace, "triple", "triple.go"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if sourceBytes() != tripleBeforeSource || f.git(t, "status", "--porcelain") != "" {
		t.Fatal("真实待首派发前目标源码已经变化")
	}
	assertUnchanged := func(label string, callErr error) {
		t.Helper()
		after := f.get(t, g.target.ID)
		runs, err := svc.ListRuns(ctx, g.scope.Workspace, g.scope.StateDir, g.scope.Config)
		if err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		missing := append([]int(nil), f.missingMemoryOrdinals...)
		f.mu.Unlock()
		counts := f.counts()
		if len(missing) != 0 {
			t.Logf("实测旧路 %s: B无明确历史块物理HTTP=%v，实际calls=%+v, workflow seq=%d, Run数=%d；HTTP400在任何工具返回前拒", label, missing, counts, after.Workflow.Sequence, len(runs))
		}
		if sourceBytes() != tripleBeforeSource || f.git(t, "rev-parse", "HEAD") != headBefore || f.git(t, "status", "--porcelain") != "" {
			t.Fatal("普通未授权续跑造成真实测试工作区副作用", label)
		}
		if callErr == nil || counts.TripleWorker != 0 || counts.TripleReview != 0 || len(missing) != 0 ||
			!reflect.DeepEqual(after, attached) || !reflect.DeepEqual(runs, runsBefore) || !reflect.DeepEqual(f.get(t, g.goal.ID), goalBefore) ||
			!reflect.DeepEqual(f.get(t, g.source.ID), sourceBefore) || !reflect.DeepEqual(readEvents(), eventBefore) || !reflect.DeepEqual(stateFiles(), stateBefore) {
			t.Fatalf("%s 必须拒无引用首派发且0新Run/原Task和workflow不变: err=%v, counts=%+v, seq=%d, runs=%d", label, callErr, counts, after.Workflow.Sequence, len(runs))
		}
		t.Logf("%s 拒绝且0额外HTTP/Run/Task变更", label)
	}
	// 第一条真实RED：旧普通WorkflowResume会在seq1重新生成失去原明确参考的Worker。
	// 替身只记录并HTTP400拒，绝不返回工具。若旧路真实发送，立即停本场不再测试其他路径。
	assertUnchanged("WorkflowResume exact seq1", resumeInterruptedGoal(ctx, g))
	_, err = svc.ContinueTaskWorkflow(ctx, g.scope, g.target.ID, nil)
	assertUnchanged("ContinueTaskWorkflow original task", err)
	opts := app.PreparedTaskFirstStartOptions{Revision: g.loc.TaskRevision, WorkflowID: app.WorkflowID(g.loc.WorkflowID), DefinitionRevision: g.loc.Plan.DefinitionRevision}
	_, err = svc.StartGoalNextTaskWorkflow(ctx, g.scope, g.target.ID, opts, g.current, g.loc.SequenceDigest)
	assertUnchanged("ordinary StartGoalNextTaskWorkflow", err)
	_, err = g.startReference(ctx, g.review.Reference.Digest)
	assertUnchanged("repeat selected special Start", err)
	if len(f.memoryObservations()) != 0 {
		t.Fatal("被阻断请求错误写入wire历史参考")
	}
	// 显式暂停是合法的状态变化，但不能借 seq 变化绕过丢失参考的首派发守卫。
	_, err = svc.PauseWorkflow(ctx, app.WorkflowControlOptions{
		Scope: app.WorkflowScope(g.scope), WorkflowID: app.WorkflowID(g.loc.WorkflowID), Sequence: 1,
		Reason: "明确暂停原未首派发实例",
	})
	paused := f.get(t, g.target.ID)
	if err != nil || paused.Workflow == nil || !paused.Workflow.Paused || paused.Workflow.Sequence != 2 ||
		paused.State != task.Active || paused.Completion != nil || !reflect.DeepEqual(paused.WorkflowBinding, attached.WorkflowBinding) {
		t.Fatal("原实例暂停没有正确保留历史参考选择", err, paused)
	}
	pausedFiles := stateFiles()
	_, err = svc.ResumeWorkflow(ctx, app.WorkflowControlOptions{
		Scope: app.WorkflowScope(g.scope), WorkflowID: app.WorkflowID(g.loc.WorkflowID), Sequence: 2,
		Reason: "普通恢复暂停原实例，不是重新选择历史",
	})
	if err == nil || !reflect.DeepEqual(f.get(t, g.target.ID), paused) || !reflect.DeepEqual(stateFiles(), pausedFiles) ||
		!reflect.DeepEqual(readEvents(), eventBefore) {
		t.Fatal("丢失明确参考的普通暂停恢复不能续更链头或派发", err)
	}
	g.assertCalls(t, 3, 2, 0, 0)
	t.Log("明确Pause seq1→2，普通Resume在原seq2拒，原暂停/链头/业务字节不变")
	// 失败关闭仍应保留明确终止原未起Worker实例的出口，而不是许可其重派。
	_, err = svc.CancelWorkflow(ctx, app.WorkflowControlOptions{
		Scope: app.WorkflowScope(g.scope), WorkflowID: app.WorkflowID(g.loc.WorkflowID), Sequence: 2,
		Reason: "明确终止本次尚未创建Runner的原隔离首启，不重发",
	})
	cancelled := f.get(t, g.target.ID)
	version := cancelled.Workflow
	if err != nil || version == nil || !version.Finished || version.FinishState != "cancelled" ||
		version.WorkflowID != attached.Workflow.WorkflowID || version.Sequence != 3 ||
		cancelled.State != task.Active || cancelled.Completion != nil ||
		!reflect.DeepEqual(cancelled.WorkflowBinding, attached.WorkflowBinding) {
		t.Fatal("明确终止原未派发工作流不应执行或验收任务", err, cancelled)
	}
	for _, step := range version.Steps {
		if step.RunID != "" || len(step.Attempts) != 0 {
			t.Fatal("取消原未启动实例不应写Worker尝试", step)
		}
	}
	runsAfterCancel, err := svc.ListRuns(ctx, g.scope.Workspace, g.scope.StateDir, g.scope.Config)
	if err != nil || !reflect.DeepEqual(runsAfterCancel, runsBefore) || !reflect.DeepEqual(readEvents(), eventBefore) ||
		!reflect.DeepEqual(f.get(t, g.source.ID), sourceBefore) || !reflect.DeepEqual(f.get(t, g.goal.ID), goalBefore) ||
		sourceBytes() != tripleBeforeSource || f.git(t, "rev-parse", "HEAD") != headBefore {
		t.Fatal("明确取消改原前驱/Goal/源码或创建新Run", err)
	}
	g.assertCalls(t, 3, 2, 0, 0)
	t.Log("明确Cancel原暂停workflow seq2→3 terminal cancelled，原Task仍active/no completion；0 B调用/Run/StepStarted/源码修改")
}

func TestOrdinaryGoalInterruptedBeforeCreationCanResumeWithoutMemory(t *testing.T) {
	g := prepareGoalMemoryReferenceE2E(t)
	// 独立测试明确选用普通无参考首启。仅替身预言机不要求选中材料，
	// 原已保存候选仍存在，不能自动进入普通首启/恢复。
	g.f.mu.Lock()
	g.f.expected = nil
	g.f.mu.Unlock()
	attached := interruptMemoryBeforeRun(t, g, false)
	err := resumeInterruptedGoal(t.Context(), g)
	var pending *ports.WaitingApprovalError
	if !errors.As(err, &pending) {
		t.Fatal("普通无历史的原有恢复应到原文件审批", err)
	}
	view := g.f.get(t, g.target.ID)
	if view.Revision != attached.Revision || view.Workflow == nil || view.Workflow.PendingApproval == nil ||
		view.Workflow.PendingApproval.RunID != pending.RunID || view.Workflow.WorkflowID != attached.Workflow.WorkflowID ||
		view.Workflow.Steps[0].RunID != pending.RunID || len(view.Workflow.Steps[0].Attempts) != 1 || view.Completion != nil {
		t.Fatal("普通恢复不是原实例的唯一首次Worker待审批", view)
	}
	g.assertCalls(t, 3, 2, 2, 0)
	if len(g.f.memoryObservations()) != 0 {
		t.Fatal("普通恢复隐式携带原候选")
	}
	g.priorArtifact(t, pending.RunID, false)
	data, err := os.ReadFile(filepath.Join(g.scope.Workspace, "triple", "triple.go"))
	if err != nil || string(data) != tripleBeforeSource {
		t.Fatal("普通控制只到审批不能写目标源码", err)
	}
	t.Logf("普通无历史中断恢复：原workflow=%s，单Worker=%s，精确2物理HTTP至真实Ask，无历史引用/无写", view.Workflow.WorkflowID, pending.RunID)
}
