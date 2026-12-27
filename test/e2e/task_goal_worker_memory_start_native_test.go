//go:build e2e && !server && (darwin || linux)

// [INPUT]: B51真实隔离Go/Git、已验收前驱与原 prepared goal child，原生桥单次显式预览/确认。
// [OUTPUT]: 同一原选择真实到待审批，证实预览只读和错误/撤回/重复不派发；不证明模型收益。
// [POS]: 临时HOME默认状态及用户配置，仅无真实凭据环回替身，不触真实用户项目、模型或远端。
package e2e_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	desktop "github.com/fxbin/yifold/studio/backend"
)

// 原生桥明确只接默认本地状态/用户配置。这里一开始就给原真实B51夹具使用
// 测试独占 HOME 下的默认根，不在旧状态已建立后搬运，也不修改工作区配置。
func nativeGoalMemoryStartFixture(t *testing.T) (*preparedGoalMemoryReferenceE2E, *desktop.Service) {
	t.Helper()
	f := newGoalMemoryReferenceFixture(t)
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		t.Fatal("测试独立HOME无法核对", err)
	}
	state := app.DefaultStateDir()
	rel, err := filepath.Rel(home, state)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		t.Fatal("默认状态目录必须在本次独立HOME")
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	userConfig, err := config.UserConfigPath()
	if err != nil || userConfig != filepath.Join(home, ".yifold", "config.yaml") {
		t.Fatal("用户配置必须在本次独立HOME", err)
	}
	if err := os.MkdirAll(filepath.Dir(userConfig), 0700); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(f.config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userConfig, original, 0600); err != nil {
		t.Fatal(err)
	}
	if config.ResolveDefaultPath(workspace) != userConfig {
		t.Fatal("本原生验收不能用工作区伪造配置或任意state")
	}
	nativeCfg, err := config.Load(userConfig, config.Overrides{})
	if err != nil || nativeCfg.Fingerprint() != f.scope.Config.Fingerprint() ||
		!strings.HasPrefix(nativeCfg.Provider.BaseURL, "http://127.0.0.1:") ||
		nativeCfg.Provider.Model != "signal-model" || nativeCfg.Provider.APIKeyEnv != "YIFOLD_E2E_SIGNAL_KEY" {
		t.Fatal("原生默认配置与本机环回合成配置不一致", err)
	}
	if _, err := os.Lstat(filepath.Join(home, ".yifold", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatal("本次独立HOME不允许真实用户规约")
	}
	f.workspace, f.state, f.config = workspace, state, userConfig
	f.scope = app.TaskScope{Workspace: workspace, StateDir: state, Config: nativeCfg}
	g := prepareGoalMemoryReferenceWithFixtureE2E(t, f)
	api := desktop.NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() {
		if err := api.Shutdown(5 * time.Second); err != nil {
			t.Error("关闭独立原生宿主", err)
		}
	})
	service := desktop.NewService(api)
	if !service.NativeGoalWorkerMemoryStartAvailable(t.Context()) {
		t.Fatal("本机原生入口不可用")
	}
	return g, service
}

func nativeGoalMemoryRequest(g *preparedGoalMemoryReferenceE2E) desktop.NativeGoalWorkerMemoryStartRequest {
	return desktop.NativeGoalWorkerMemoryStartRequest{
		Workspace: g.scope.Workspace, Handoff: string(g.current),
		PredecessorHandoff: string(g.previous), CriterionID: g.criterion,
	}
}

func nativeGoalMemoryConfirm(q desktop.NativeGoalWorkerMemoryStartRequest, p app.GoalWorkerMemoryStartReview) desktop.NativeGoalWorkerMemoryStartConfirmRequest {
	r := p.Reference
	return desktop.NativeGoalWorkerMemoryStartConfirmRequest{
		NativeGoalWorkerMemoryStartRequest: q,
		WorkspaceHash:                      p.WorkspaceHash, TaskID: string(r.TargetTaskID), WorkflowID: string(r.TargetWorkflowID),
		SequenceDigest: r.Lineage.CurrentSequenceDigest, PreparedRevision: r.TargetPreparedRevision,
		DefinitionRevision: r.TargetPlan.DefinitionRevision, ReferenceDigest: r.Digest, MaterialSHA256: p.MaterialSHA256,
		ReviewDigest: p.ReviewDigest, AllowMemorySend: true, AllowModelSend: true,
	}
}

type nativeGoalMemoryScopeObservation struct {
	Tasks          []app.TaskView
	Runs           []app.RunHistoryItem
	Workflows      []app.WorkflowStatusView
	Events         map[domain.RunID][]domain.Event
	StateFiles     map[string]string
	WorkspaceFiles map[string]string
	ConfigSHA      string
}

func nativeGoalMemoryObserve(t *testing.T, g *preparedGoalMemoryReferenceE2E) nativeGoalMemoryScopeObservation {
	t.Helper()
	ctx, svc := t.Context(), app.Service{}
	s, f := g.scope, g.f
	get := func(id app.TaskID) app.TaskView {
		t.Helper()
		v, err := svc.GetTask(ctx, s, id)
		if err != nil {
			t.Fatal("原Task冷读", err)
		}
		return v
	}
	out := nativeGoalMemoryScopeObservation{
		Tasks:  []app.TaskView{get(g.goal.ID), get(g.source.ID), get(g.target.ID)},
		Events: map[domain.RunID][]domain.Event{},
	}
	var err error
	out.Runs, err = svc.ListRuns(ctx, s.Workspace, s.StateDir, s.Config)
	if err != nil {
		t.Fatal(err)
	}
	out.Workflows, err = svc.WorkflowHistory(ctx, app.WorkflowScope(s))
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range out.Runs {
		v, err := svc.Inspect(ctx, s.Workspace, s.StateDir, s.Config, run.ID, true)
		if err != nil || v.Projection.ID != run.ID || len(v.Events) == 0 {
			t.Fatal("原Run冷读事件不完整", run.ID, err)
		}
		out.Events[run.ID] = v.Events
	}
	hashTree := func(root string, state bool) map[string]string {
		t.Helper()
		found := map[string]string{}
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			// SQLite共享内存/临时WAL不用于物理零写断言，原业务表与完整事件另冷核。
			if state && (strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, "-wal")) {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			found[rel] = goalMemoryRefSHA(raw)
			return nil
		})
		if err != nil || len(found) == 0 {
			t.Fatal("临时scope业务文件冻结", err)
		}
		return found
	}
	out.StateFiles = hashTree(s.StateDir, true)
	out.WorkspaceFiles = hashTree(s.Workspace, false)
	cfg, err := os.ReadFile(f.config)
	if err != nil {
		t.Fatal(err)
	}
	out.ConfigSHA = goalMemoryRefSHA(cfg)
	return out
}

// 预览严格对照当前App原事实，而不是通过浏览器mock或回执自述。
func nativeGoalMemoryPreview(t *testing.T, g *preparedGoalMemoryReferenceE2E, service *desktop.Service) (desktop.NativeGoalWorkerMemoryStartRequest, app.GoalWorkerMemoryStartReview) {
	t.Helper()
	q := nativeGoalMemoryRequest(g)
	got, err := service.PreviewGoalWorkerMemoryStartNative(t.Context(), q)
	if err != nil {
		t.Fatal("原生只读历史参考首启预览", err)
	}
	owner := g.f.get(t, g.target.ID)
	direct, err := (app.Service{}).ReviewPreparedGoalWorkerMemoryStart(t.Context(), g.scope, g.current, g.previous, g.criterion)
	if err != nil || !reflect.DeepEqual(got, direct) || !got.ReviewOnly ||
		got.WorkspaceHash != owner.WorkspaceHash || !contract.ValidEvidenceDigest(got.ReviewDigest) ||
		got.MaterialSHA256 != g.review.MaterialSHA256 || !reflect.DeepEqual(got.Reference, g.review.Reference) ||
		got.MaterialBytes <= 0 || got.MaterialBytes > 16<<10 || got.MaxModelRequests != 5 ||
		got.ProviderOrigin != g.scope.Config.Provider.BaseURL || got.ProviderModel != "signal-model" ||
		got.ProviderAdmission != "optional" || got.ProviderAdmissionStatus != "not_admitted" ||
		got.MaxInputTokens <= 0 || got.MaxOutputTokens <= 0 || got.MaxWallTime == "" ||
		!reflect.DeepEqual(got.Guidance, app.GoalMemoryGuidance{CriterionID: g.criterion, Statement: goalMemorySharedStatement, Required: true, CheckIDs: []string{goalMemorySharedCheck}}) {
		t.Fatal("预览未固定原准备、已审材料、当前预算与原真实模型画像", err)
	}
	raw, err := json.Marshal(got)
	if err != nil || !bytes.Contains(raw, []byte(goalMemorySharedStatement)) ||
		bytes.Contains(raw, []byte("Double 重构为乘法后对正数、零、负数准确返回两倍")) ||
		bytes.Contains(raw, []byte("YIFOLD_E2E_SIGNAL_KEY")) || bytes.Contains(raw, []byte("e2e-task-fixture")) {
		t.Fatal("只读预览未展示精确单条历史标准/泄露其它标准或凭据")
	}
	return q, got
}

func TestNativeGoalWorkerMemoryStartActualAskE2E(t *testing.T) {
	g, service := nativeGoalMemoryStartFixture(t)
	f, svc := g.f, app.Service{}
	before := nativeGoalMemoryObserve(t, g)
	q, preview := nativeGoalMemoryPreview(t, g, service)
	if repeat, err := service.PreviewGoalWorkerMemoryStartNative(t.Context(), q); err != nil || !reflect.DeepEqual(repeat, preview) {
		t.Fatal("此原只读复核不应改变参考、材料或凭据摘要", err)
	}
	// 仅改变当前/前驱原始文件空白，即使语义仍相同，也不能复用另一份原文的确认。
	for _, alter := range []func(*desktop.NativeGoalWorkerMemoryStartRequest){
		func(v *desktop.NativeGoalWorkerMemoryStartRequest) { v.Handoff += "\n" },
		func(v *desktop.NativeGoalWorkerMemoryStartRequest) { v.PredecessorHandoff += "\n" },
	} {
		changed := q
		alter(&changed)
		other, err := service.PreviewGoalWorkerMemoryStartNative(t.Context(), changed)
		if err == nil && other.ReviewDigest == preview.ReviewDigest {
			t.Fatal("文件原始字节变化未进入精确预览摘要")
		}
	}
	if !reflect.DeepEqual(nativeGoalMemoryObserve(t, g), before) {
		t.Fatal("预览/重复预览写了原Task、Run或实际持久字节")
	}
	g.assertCalls(t, 3, 2, 0, 0)
	confirm := nativeGoalMemoryConfirm(q, preview)
	// 所有确认负例必须在任何挂接/Provider启动之前拒绝，不尝试备用普通首启。
	for _, alter := range []func(*desktop.NativeGoalWorkerMemoryStartConfirmRequest){
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.AllowMemorySend = false },
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.AllowModelSend = false },
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) {
			v.ReviewDigest = goalMemoryRefSHA([]byte("wrong native reviewed proof"))
		},
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) {
			v.ReferenceDigest = goalMemoryRefSHA([]byte("wrong selected ref"))
		},
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) {
			v.MaterialSHA256 = goalMemoryRefSHA([]byte("wrong selected material"))
		},
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.Handoff += "\n" },
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.PredecessorHandoff += "\n" },
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.CriterionID = "triple" },
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.TaskID = string(g.source.ID) },
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.PreparedRevision++ },
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.DefinitionRevision++ },
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) {
			v.WorkspaceHash = goalMemoryRefSHA([]byte("wrong workspace"))
		},
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) {
			v.SequenceDigest = goalMemoryRefSHA([]byte("wrong sequence"))
		},
		func(v *desktop.NativeGoalWorkerMemoryStartConfirmRequest) { v.Workspace = t.TempDir() },
	} {
		bad := confirm
		alter(&bad)
		ack, err := service.ConfirmGoalWorkerMemoryStartNative(t.Context(), bad)
		if err == nil || !reflect.DeepEqual(ack, desktop.NativeGoalWorkerMemoryStartAck{}) {
			t.Fatal("错误或未同意的原生确认没有在领取前明确拒绝", ack.Status)
		}
		g.assertCalls(t, 3, 2, 0, 0)
		if !reflect.DeepEqual(nativeGoalMemoryObserve(t, g), before) {
			t.Fatal("错误确认改变原未首派发的准备或业务文件")
		}
	}
	// 此时只有一个精确、明确的确认才进入真实首派发。
	ack, err := service.ConfirmGoalWorkerMemoryStartNative(t.Context(), confirm)
	if err != nil || ack.Status != "returned" || ack.ErrorCode != "waiting_approval" ||
		ack.WorkspaceHash != preview.WorkspaceHash || ack.TaskID != confirm.TaskID ||
		ack.WorkflowID != confirm.WorkflowID || ack.SequenceDigest != confirm.SequenceDigest ||
		ack.PreparedRevision != confirm.PreparedRevision || ack.DefinitionRevision != confirm.DefinitionRevision ||
		ack.ReferenceDigest != confirm.ReferenceDigest || ack.MaterialSHA256 != confirm.MaterialSHA256 || ack.ReviewDigest != confirm.ReviewDigest {
		t.Fatal("原生首启调用回执不固定原选择", err)
	}
	pending := f.get(t, g.target.ID)
	if pending.State != task.Active || pending.Completion != nil || pending.Revision != g.loc.TaskRevision+1 ||
		pending.WorkflowBinding == nil || !pending.WorkflowBinding.Attached || pending.WorkflowBinding.GoalSequenceDigest != g.loc.SequenceDigest ||
		pending.Workflow == nil || pending.Workflow.WorkflowID != g.loc.WorkflowID || pending.Workflow.PendingApproval == nil ||
		pending.Workflow.PendingReconcile != nil || pending.Workflow.Finished || pending.Workflow.Verification != nil {
		t.Fatal("实际首启必须只到原唯一Worker工具审批，不批准/验收", pending)
	}
	g.assertCalls(t, 3, 2, 2, 0)
	run := pending.Workflow.PendingApproval.RunID
	wire := f.memoryObservations()
	material := g.priorArtifact(t, run, true)
	if len(wire) != 2 || pending.Workflow.Steps[0].RunID != run || len(pending.Workflow.Steps[0].Attempts) != 1 ||
		goalMemoryRefSHA(material) != preview.MaterialSHA256 {
		t.Fatal("真实首次Worker前情/物理请求身份不符")
	}
	for i, item := range wire {
		if item.Ordinal != i+1 || item.SHA256 != preview.MaterialSHA256 || item.Material != string(material) ||
			item.Block != agent.SessionContextBlock(string(material)) {
			t.Fatal("真实原生首启发送材料与明确预览不同", i)
		}
	}
	v, err := svc.Inspect(t.Context(), g.scope.Workspace, g.scope.StateDir, g.scope.Config, run, true)
	if err != nil || len(v.Events) == 0 || v.Events[0].Type != domain.EventRunCreated {
		t.Fatal("原真实首启创建事件", err)
	}
	receipt, err := svc.ReadGoalWorkerMemoryReceipt(t.Context(), g.scope, app.GoalWorkerMemoryReceiptQuery{
		WorkspaceHash: v.Events[0].WorkspaceHash, RunID: run, CreationSeq: v.Events[0].Seq, CreationEventHash: v.Events[0].EventHash,
	})
	if err != nil || receipt.Status != "recorded" || receipt.Reference == nil ||
		receipt.Reference.MaterialSHA256 != preview.MaterialSHA256 || receipt.Reference.WireProof != "not_bound_to_material" {
		t.Fatal("B53已记录原意图与B52历史回执断开", err)
	}
	after := nativeGoalMemoryObserve(t, g)
	// 重复同确认（含未知传输结果后用户重开）不是唯一新首启授权；只认原状态。
	for i := 0; i < 2; i++ {
		again, err := service.ConfirmGoalWorkerMemoryStartNative(t.Context(), confirm)
		if err == nil && again.Status != "unconfirmed" {
			t.Fatal("重复原确认不应作为新的首启回执", again.Status)
		}
		if !reflect.DeepEqual(nativeGoalMemoryObserve(t, g), after) {
			t.Fatal("重复确认改变原审批/工作流/Run或实际持久字节")
		}
	}
	if _, err := service.PreviewGoalWorkerMemoryStartNative(t.Context(), q); err == nil {
		t.Fatal("原已挂接任务不应重新获得未消费首启预览")
	}
	g.assertCalls(t, 3, 2, 2, 0)
	if !reflect.DeepEqual(before.Tasks[:2], after.Tasks[:2]) || !reflect.DeepEqual(after.WorkspaceFiles, before.WorkspaceFiles) ||
		after.ConfigSHA != before.ConfigSHA || !reflect.DeepEqual(nativeGoalMemoryObserve(t, g), after) ||
		len(after.Runs) != len(before.Runs)+1 {
		t.Fatal("原生首启越出真实目标Ask、改源/原前驱/Goal或生成额外Run")
	}
	t.Logf("真实原生预览0HTTP/0持久变化；14个错scope/修订/正文/未同意拒；明确一次confirm→原Worker=%s、B2 HTTP 含原审阅材料、真实Ask未写；重复2次与旧preview拒，7本机HTTP合成总数，无真实模型。", run)
}

func TestNativeGoalWorkerMemoryStartRevokedBeforeConfirmE2E(t *testing.T) {
	g, service := nativeGoalMemoryStartFixture(t)
	svc := app.Service{}
	q, preview := nativeGoalMemoryPreview(t, g, service)
	confirm := nativeGoalMemoryConfirm(q, preview)
	before := nativeGoalMemoryObserve(t, g)
	g.assertCalls(t, 3, 2, 0, 0)
	revoked, err := svc.RevokeMemory(t.Context(), app.MemoryRevokeOptions{
		CandidateID: g.candidate.ID, Reason: memory.RevokeHumanRequest, Workspace: g.scope.Workspace, StateDir: g.scope.StateDir, Config: g.scope.Config,
	})
	if err != nil || revoked.ID != g.candidate.ID || revoked.Status != memory.StatusRevoked {
		t.Fatal("显式撤回原历史候选失败", err)
	}
	afterRevoke := nativeGoalMemoryObserve(t, g)
	if !reflect.DeepEqual(before.Tasks, afterRevoke.Tasks) || !reflect.DeepEqual(before.Runs, afterRevoke.Runs) ||
		!reflect.DeepEqual(before.Events, afterRevoke.Events) || !reflect.DeepEqual(before.WorkspaceFiles, afterRevoke.WorkspaceFiles) {
		t.Fatal("真实撤回已验收来源改变原任务或Run")
	}
	for i := 0; i < 2; i++ {
		ack, err := service.ConfirmGoalWorkerMemoryStartNative(t.Context(), confirm)
		if err == nil || !reflect.DeepEqual(ack, desktop.NativeGoalWorkerMemoryStartAck{}) {
			t.Fatal("撤回后旧预览未在领取前拒绝", ack)
		}
		if !reflect.DeepEqual(nativeGoalMemoryObserve(t, g), afterRevoke) {
			t.Fatal("撤回后旧确认改变了原准备或原审计")
		}
	}
	if _, err := service.PreviewGoalWorkerMemoryStartNative(t.Context(), q); err == nil {
		t.Fatal("撤回后不应重签同历史材料")
	}
	g.assertCalls(t, 3, 2, 0, 0)
	if len(g.f.memoryObservations()) != 0 {
		t.Fatal("撤回后未授权历史发送")
	}
	t.Log("真实旧预览后撤回同候选，旧确认2次及重新预览均拒；B0物理HTTP/Run/挂接；原Goal/Task/Run/业务字节保持")
}
