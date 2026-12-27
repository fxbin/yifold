package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// 纯投影合同：不代替真实中断 E2E。缺原私有选择时，即使链头仍为创建或已暂停继续，也不得降级首派发。
func TestGoalWorkerMemoryFirstDispatchIntentGuard(t *testing.T) {
	const id TaskID = "task_1_AAAAAAAAAAAAAAAAAAAAAA"
	const wid workflow.ID = "wf_1_BBBBBBBBBBBBBBBBBBBBBB"
	intent := workflow.GoalWorkerMemoryIntentV1{PreparedRevision: 2, GoalSequenceDigest: goalMemoryReceiptFixtureDigest("sequence"), ReferenceDigest: goalMemoryReceiptFixtureDigest("reference"), MaterialSHA256: goalMemoryReceiptFixtureDigest("material"), MaterialBytes: 8}
	snapshot := workflow.Snapshot{TaskID: string(id), WorkflowID: wid, LastSeq: 1, ResumeIndex: 0, Steps: []workflow.Step{{ID: taskWorkerStepID, State: workflow.StepPending}}, Attempts: map[string][]workflow.Attempt{}}
	withProof := Service{goalWorkerMemory: &goalWorkerMemoryRequest{taskID: id, workflowID: wid, intent: intent}}
	if err := (Service{}).requireGoalWorkerMemoryFirstDispatch(&snapshot); err != nil {
		t.Fatal("普通旧首派发不可受影响", err)
	}
	if err := withProof.requireGoalWorkerMemoryFirstDispatch(&snapshot); !errors.Is(err, ErrGoalWorkerMemoryFirstDispatchUnconfirmed) {
		t.Fatal("内存选择意图丢失不应首派发", err)
	}
	snapshot.GoalWorkerMemoryIntent = &intent
	if err := withProof.requireGoalWorkerMemoryFirstDispatch(&snapshot); err != nil {
		t.Fatal("原同一选择及原链头不应被拒", err)
	}
	reject := func(service Service, s workflow.Snapshot) {
		t.Helper()
		err := service.requireGoalWorkerMemoryFirstDispatch(&s)
		if !errors.Is(err, ErrGoalWorkerMemoryFirstDispatchUnconfirmed) || !errors.Is(err, ErrTaskConflict) {
			t.Fatal("应阻断普通继续且提示原首派不确定", err)
		}
	}
	reject(Service{}, snapshot)
	for _, alter := range []func(*workflow.Snapshot){
		func(s *workflow.Snapshot) { s.LastSeq = 3 },
		func(s *workflow.Snapshot) { s.Paused = true },
		func(s *workflow.Snapshot) { s.ResumeIndex = 1 },
		func(s *workflow.Snapshot) { s.TaskID = "task_2_CCCCCCCCCCCCCCCCCCCCCC" },
		func(s *workflow.Snapshot) { s.WorkflowID = "wf_2_DDDDDDDDDDDDDDDDDDDDDD" },
	} {
		changed := snapshot
		alter(&changed)
		reject(withProof, changed)
	}
	other := *withProof.goalWorkerMemory
	other.intent.MaterialBytes++
	reject(Service{goalWorkerMemory: &other}, snapshot)
	// 已领取尝试交给原绑定 Run 冷读；此函数不将尝试存在冒充 Run 创建事实或允许它重派。
	snapshot.Attempts[taskWorkerStepID] = []workflow.Attempt{{Number: 1}}
	if err := (Service{}).requireGoalWorkerMemoryFirstDispatch(&snapshot); err != nil {
		t.Fatal("已有原尝试的冷读路径不应被首派门误禁", err)
	}
}

func TestGoalWorkerMemoryIntentCreationRefExact(t *testing.T) {
	intent := workflow.GoalWorkerMemoryIntentV1{MaterialBytes: 8, MaterialSHA256: goalMemoryReceiptFixtureDigest("material")}
	ref := contract.Ref{SHA256: intent.MaterialSHA256, Bytes: intent.MaterialBytes, MediaType: "text/plain"}
	payload := func(r *contract.Ref) []byte {
		return contract.MustEncodeRedactedJSON(struct {
			Prior *contract.Ref `json:"prior_context_ref,omitempty"`
		}{r})
	}
	if got, err := verifyGoalWorkerMemoryCreationRef(&intent, payload(&ref)); err != nil || got != ref {
		t.Fatal(got, err)
	}
	if _, err := verifyGoalWorkerMemoryCreationRef(&intent, payload(nil)); err == nil {
		t.Fatal("没有真实前情不能作为创建")
	}
	for _, alter := range []func(*contract.Ref){
		func(r *contract.Ref) { r.SHA256 = goalMemoryReceiptFixtureDigest("alternate") },
		func(r *contract.Ref) { r.Bytes++ },
		func(r *contract.Ref) { r.MediaType = "application/json" },
	} {
		changed := ref
		alter(&changed)
		if _, err := verifyGoalWorkerMemoryCreationRef(&intent, payload(&changed)); err == nil {
			t.Fatal("非原引用不应被接受")
		}
	}
}

// 原创建后尚未挂接的任务可被用户合法暂停或取消；修订推进不得破坏原创建的冷读归属。
// 这不是启动授权：实际 ensure 仍拒绝已经存在的任何标记创建。
func TestGoalWorkerMemoryOrphanCreatedHistoryAfterExplicitTaskCancellation(t *testing.T) {
	const id TaskID = "task_1_AAAAAAAAAAAAAAAAAAAAAA"
	const wid workflow.ID = "wf_1_BBBBBBBBBBBBBBBBBBBBBB"
	hash := goalMemoryReceiptFixtureDigest("workspace")
	b := &task.WorkflowBinding{WorkflowID: string(wid), DefinitionID: string(taskPlanDefinitionID(id)), DefinitionRevision: 1,
		DefinitionArtifact: contract.Ref{SHA256: goalMemoryReceiptFixtureDigest("definition"), Bytes: 7, MediaType: "application/json"},
		ConfigFingerprint:  goalMemoryReceiptFixtureDigest("config"), AuthorizedRevision: 1, ReviewedPlanDigest: goalMemoryReceiptFixtureDigest("plan")}
	current := Task{ID: id, WorkspaceHash: hash, Revision: 2, State: task.Active, WorkflowBinding: b}
	definition := taskWorkflowDefinitionRef(*b)
	intent := workflow.GoalWorkerMemoryIntentV1{PreparedRevision: 2, GoalSequenceDigest: goalMemoryReceiptFixtureDigest("sequence"), ReferenceDigest: goalMemoryReceiptFixtureDigest("reference"), MaterialSHA256: goalMemoryReceiptFixtureDigest("material"), MaterialBytes: 8}
	snap := &workflow.Snapshot{TaskID: string(id), WorkflowID: wid, WorkspaceHash: hash, ConfigFingerprint: b.ConfigFingerprint, Definition: &definition, AuthorizationSource: workflow.TaskWorkflowAuthorization, LastSeq: 1, GoalWorkerMemoryIntent: &intent}
	if err := validateTaskWorkflowSnapshot(current, snap); err != nil {
		t.Fatal("原未挂接创建历史无法核验", err)
	}
	current.State, current.Revision = task.Paused, 3
	if err := validateTaskWorkflowSnapshot(current, snap); err != nil {
		t.Fatal("用户暂停破坏历史冷读", err)
	}
	current.State, current.Revision = task.Cancelled, 4
	if err := validateTaskWorkflowSnapshot(current, snap); err != nil {
		t.Fatal("用户取消破坏历史冷读", err)
	}
	current.Revision = 1
	if err := validateTaskWorkflowSnapshot(current, snap); err == nil {
		t.Fatal("修订回退不能核对原创建")
	}
	current.Revision = 4
	b.GoalSequenceDigest = intent.GoalSequenceDigest
	if err := validateTaskWorkflowSnapshot(current, snap); err == nil {
		t.Fatal("不能伪装已有挂接")
	}
}

// 真实临时制品与恢复入口的双锚合同。这里构造的是合成已创建事件/投影，
// 实际B51/B52和首派中断 E2E另核真实状态链及HTTP；本例不发送模型或创建伪证业务记录。
func TestGoalWorkerMemoryDirectResumeDualAnchorAndLegacyDetached(t *testing.T) {
	ctx := t.Context()
	_, hash, run, m := goalMemoryReceiptFixture(t)
	state := t.TempDir()
	signGoalMemoryReceiptFixture(t, state, &m)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	store, err := openArtifactStore(state, hash, config.Defaults().Output)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := store.Put(raw, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	r := m.Reference
	intent := workflow.GoalWorkerMemoryIntentV1{PreparedRevision: r.TargetPreparedRevision, GoalSequenceDigest: r.Lineage.CurrentSequenceDigest, ReferenceDigest: r.Digest, MaterialSHA256: prior.SHA256, MaterialBytes: prior.Bytes}
	link := workflowRunLink{WorkflowID: string(r.TargetWorkflowID), StepID: taskWorkerStepID, GoalWorkerMemoryIntent: &intent}
	artifactRef := func(link workflowRunLink) contract.Ref {
		t.Helper()
		ref, err := store.Put(contract.MustEncodeRedactedJSON(link), workflowRunLinkMediaType)
		if err != nil {
			t.Fatal(err)
		}
		ref.TruncatedPreview = ""
		return ref
	}
	makePayload := func(link workflowRunLink, prior *contract.Ref) []byte {
		return contract.MustEncodeRedactedJSON(struct {
			TaskRef  contract.Ref  `json:"task_ref"`
			PriorRef *contract.Ref `json:"prior_context_ref,omitempty"`
		}{artifactRef(link), prior})
	}
	first := domain.Event{Type: domain.EventRunCreated, RunID: run.ID, Seq: 1, WorkspaceHash: hash, EventID: "created-original", Payload: makePayload(link, &prior)}
	attempt := workflow.Attempt{Number: 1, RunID: run.ID, CreationEventID: first.EventID}
	snapshot := &workflow.Snapshot{TaskID: string(r.TargetTaskID), WorkflowID: r.TargetWorkflowID, GoalWorkerMemoryIntent: &intent,
		Attempts: map[string][]workflow.Attempt{taskWorkerStepID: {attempt}}, StepRuns: map[string]string{taskWorkerStepID: string(run.ID)}}
	if err := verifyGoalWorkerMemoryResumeBinding(state, hash, snapshot, first, link); err != nil {
		t.Fatal("原精确双锚应核验", err)
	}
	reject := func(e domain.Event, l workflowRunLink, s *workflow.Snapshot) {
		t.Helper()
		if err := verifyGoalWorkerMemoryResumeBinding(state, hash, s, e, l); err == nil {
			t.Fatal("direct 恢复不应接受错误标记/创建事件")
		}
	}
	bad := first
	bad.Payload = makePayload(link, nil)
	reject(bad, link, snapshot)
	bad = first
	forged := prior
	forged.Bytes++
	bad.Payload = makePayload(link, &forged)
	reject(bad, link, snapshot)
	bad = first
	old := link
	old.GoalWorkerMemoryIntent = nil
	bad.Payload = makePayload(old, &prior)
	reject(bad, link, snapshot)
	reject(first, old, snapshot)
	changed := intent
	changed.ReferenceDigest = goalMemoryReceiptFixtureDigest("different")
	wrong := link
	wrong.GoalWorkerMemoryIntent = &changed
	reject(first, wrong, snapshot)
	missing := *snapshot
	missing.GoalWorkerMemoryIntent = nil
	reject(first, link, &missing)
	bad = first
	bad.EventID = "other-created"
	reject(bad, link, snapshot)
	// 零额度旧 nil link 必须保留原精确序列化与 detached 旧入口；不存在 workflow DB 时
	// 新 marked link 则必须拒绝而不静默退回普通恢复。
	oldBytes, err := contract.EncodeRedactedJSON(old)
	if err != nil || !bytes.Equal(oldBytes, contract.MustEncodeRedactedJSON(struct {
		WorkflowID string `json:"workflow_id"`
		StepID     string `json:"step_id"`
	}{old.WorkflowID, old.StepID})) {
		t.Fatal("旧零额度归属字节被改变", err)
	}
	boot := &Boot{Artifacts: store, WorkspaceHash: hash}
	detached := first
	detached.Payload = makePayload(old, &prior)
	if calls, scripted, err := restoreWorkflowRun(ctx, state, detached, boot, true); err != nil || scripted || calls != nil {
		t.Fatal("旧detached无标记恢复门不应被改变", err)
	}
	if _, _, err := restoreWorkflowRun(ctx, state, first, boot, true); err == nil {
		t.Fatal("新marked缺原工作流库不允许恢复")
	}
}
