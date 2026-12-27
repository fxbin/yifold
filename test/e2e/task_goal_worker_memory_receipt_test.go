//go:build e2e

// [INPUT]: B51 真实隔离 Go/Git 两批目标及原选择的历史参考。
// [OUTPUT]: 证明待批准、当前验收后及撤回候选后均可核对同一历史首启引用，不把引用当作发送证明或新授权。
// [POS]: 仅临时合成工程、状态和无真实凭据的环回替身；人工Gate仍由独立原操作通过。
package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalWorkerMemoryHistoricalReceiptE2E(t *testing.T) {
	g := prepareGoalMemoryReferenceE2E(t)
	f, scope, ctx := g.f, g.scope, t.Context()
	svc := app.Service{}
	inspect := func(id domain.RunID) []domain.Event {
		t.Helper()
		v, err := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, id, true)
		if err != nil || v.Projection.ID != id || len(v.Events) == 0 || v.Events[0].Type != domain.EventRunCreated ||
			v.Events[0].RunID != id || v.Events[0].WorkspaceHash != v.Projection.WorkspaceHash ||
			!contract.ValidEvidenceDigest("sha256:"+v.Events[0].EventHash) {
			t.Fatal("原Run冷读无完整创建事件", id, err)
		}
		return v.Events
	}
	query := func(id domain.RunID) app.GoalWorkerMemoryReceiptQuery {
		t.Helper()
		created := inspect(id)[0]
		return app.GoalWorkerMemoryReceiptQuery{
			WorkspaceHash: created.WorkspaceHash, RunID: created.RunID,
			CreationSeq: created.Seq, CreationEventHash: created.EventHash,
		}
	}
	read := func(q app.GoalWorkerMemoryReceiptQuery) app.GoalWorkerMemoryReceipt {
		t.Helper()
		v, err := (app.Service{}).ReadGoalWorkerMemoryReceipt(ctx, scope, q)
		if err != nil || v.WorkspaceHash != q.WorkspaceHash || v.RunID != q.RunID ||
			v.CreationSeq != q.CreationSeq || v.CreationEventHash != q.CreationEventHash {
			t.Fatal("原查询回执失去精确创建身份", q, err)
		}
		return v
	}
	notApplicable := func(id domain.RunID) {
		t.Helper()
		v := read(query(id))
		if v.Status != "not_applicable" || v.Reference != nil {
			t.Fatal("未明确选择历史材料的Run误报历史引用", id, v)
		}
	}
	// 先由真实源Task的已验收三Run确认：独立Review与普通Worker无引用，
	// Program可能有同当前Worker的普通会话前情，仍不能当作跨批历史引用。
	source := f.get(t, g.source.ID)
	if source.State != task.Completed || source.Completion == nil || source.Workflow == nil || source.Workflow.Verification == nil {
		t.Fatal("缺真实已验收来源")
	}
	sourceReport := source.Workflow.Verification
	for _, id := range []domain.RunID{sourceReport.WorkerRunID, sourceReport.ProgramRunID, sourceReport.ReviewRunID} {
		notApplicable(id)
	}
	g.assertCalls(t, 3, 2, 0, 0)
	start, err := g.startReference(ctx, g.review.Reference.Digest)
	var waiting *ports.WaitingApprovalError
	if !errors.As(err, &waiting) || start.Workflow == nil || start.Workflow.PendingApproval == nil {
		t.Fatal("未达真实目标首启待批准", err)
	}
	pending := f.get(t, g.target.ID)
	if pending.State != task.Active || pending.Completion != nil || pending.Workflow == nil || pending.Workflow.PendingApproval == nil ||
		pending.Workflow.PendingApproval.RunID != waiting.RunID || pending.Workflow.WorkflowID != g.loc.WorkflowID {
		t.Fatal("原首启待批准身份变化")
	}
	worker := waiting.RunID
	q := query(worker)
	pendingEvents := inspect(worker)
	raw := g.priorArtifact(t, worker, true)
	r := g.review.Reference
	expected := app.GoalWorkerMemoryReceiptReference{
		SourceTaskID: r.Source.TaskID, SourceTaskRevision: r.Source.TaskRevision, SourceReviewRunID: domain.RunID(r.Source.ReviewRunID),
		SourceCriterionID: r.CriterionID, SourceEvidenceSHA256: r.Source.EvidenceSHA256,
		TargetTaskID: r.TargetTaskID, TargetWorkflowID: r.TargetWorkflowID, TargetPreparedRevision: r.TargetPreparedRevision,
		CandidateID: r.CandidateID, ExpiresAt: r.ExpiresAt, ReferenceDigest: r.Digest, MaterialSHA256: g.review.MaterialSHA256,
		MaterialBytes: int64(len(raw)), PreviousSequenceDigest: r.Lineage.PreviousSequenceDigest,
		CurrentSequenceDigest: r.Lineage.CurrentSequenceDigest, AcceptedPrefix: r.Lineage.AcceptedPrefix,
		StatementSHA256: r.StatementSHA256, WireProof: "not_bound_to_material",
	}
	receipt := read(q)
	if receipt.Status != "recorded" || receipt.Reference == nil || !reflect.DeepEqual(*receipt.Reference, expected) ||
		expected.SourceTaskID != source.ID || expected.SourceReviewRunID != source.Completion.RunID ||
		expected.TargetTaskID != pending.ID || expected.MaterialSHA256 != goalMemoryRefSHA(raw) || expected.AcceptedPrefix != 1 {
		t.Fatal("已批准选择的原引用与真实创建制品不一致", receipt)
	}
	// 虽然本夹具实际观察到了原HTTP的字节相等，生产新回执不具备该独立wire证明。
	// 履历只能报告已记录引用，不能回传原句或将其包装成模型实际使用/当前验收的证明。
	encoded, err := json.Marshal(receipt)
	if err != nil || bytes.Contains(encoded, []byte(goalMemorySharedStatement)) || bytes.Contains(encoded, []byte(goalMemoryBoundary)) ||
		bytes.Contains(encoded, []byte(goalMemoryKind)) || bytes.Contains(encoded, []byte(`"guidance"`)) ||
		bytes.Contains(encoded, []byte(`"statement"`)) || bytes.Contains(encoded, []byte(`"materials"`)) {
		t.Fatal("历史回执泄出原文或额外材料")
	}
	assertWire := func(want int) {
		t.Helper()
		observations := f.memoryObservations()
		if len(observations) != want {
			t.Fatal("实际物理HTTP材料数量错误", len(observations), want)
		}
		for i, item := range observations {
			if item.Ordinal != i+1 || item.Material != string(raw) || item.SHA256 != expected.MaterialSHA256 {
				t.Fatal("原Worker实际请求前情字节未固定", i+1)
			}
		}
	}
	assertWire(2)
	// 所有错误定位必须拒绝，不能回退其它Run或另用当前选择。
	reject := func(s app.TaskScope, bad app.GoalWorkerMemoryReceiptQuery) {
		t.Helper()
		result, err := (app.Service{}).ReadGoalWorkerMemoryReceipt(ctx, s, bad)
		if err == nil || !reflect.DeepEqual(result, app.GoalWorkerMemoryReceipt{}) {
			t.Fatal("错误坐标得到非零历史回执", bad)
		}
	}
	for _, alter := range []func(*app.GoalWorkerMemoryReceiptQuery){
		func(v *app.GoalWorkerMemoryReceiptQuery) {
			v.WorkspaceHash = goalMemoryRefSHA([]byte("foreign workspace"))
		},
		func(v *app.GoalWorkerMemoryReceiptQuery) { v.RunID = sourceReport.WorkerRunID },
		func(v *app.GoalWorkerMemoryReceiptQuery) { v.RunID = domain.NewRunID() },
		func(v *app.GoalWorkerMemoryReceiptQuery) { v.CreationSeq++ },
		func(v *app.GoalWorkerMemoryReceiptQuery) {
			v.CreationEventHash = strings.TrimPrefix(goalMemoryRefSHA([]byte("foreign created event")), "sha256:")
		},
		func(v *app.GoalWorkerMemoryReceiptQuery) { v.CreationEventHash = "" },
	} {
		bad := q
		alter(&bad)
		reject(scope, bad)
	}
	foreignScope := scope
	foreignScope.Workspace = t.TempDir()
	reject(foreignScope, q)
	// 冷读没有执行、批准、追加运行历史或改原源码。
	if !reflect.DeepEqual(f.get(t, pending.ID), pending) || !reflect.DeepEqual(inspect(worker), pendingEvents) ||
		!reflect.DeepEqual(read(q), receipt) {
		t.Fatal("只读查询改变了待批准任务或原创建记录")
	}
	g.assertCalls(t, 3, 2, 2, 0)
	originalTriple, err := os.ReadFile(filepath.Join(scope.Workspace, "triple", "triple.go"))
	if err != nil || string(originalTriple) != tripleBeforeSource {
		t.Fatal("原工具审批前源码发生变动", err)
	}
	// 明确批准危险边界的原操作，由另一个真实CLI进程恢复原Worker。
	f.approve(t, pending, 0)
	g.assertCalls(t, 3, 2, 3, 2)
	assertWire(3)
	target := f.get(t, g.target.ID)
	report := target.Workflow.Verification
	if report == nil || report.WorkerRunID != worker || report.ReviewRunID == sourceReport.ReviewRunID ||
		report.ProgramRunID == sourceReport.ProgramRunID || target.Completion != nil || !reflect.DeepEqual(read(q), receipt) {
		t.Fatal("当前独立执行或原历史引用丢失")
	}
	notApplicable(report.ProgramRunID)
	notApplicable(report.ReviewRunID)
	// 现有真实程序及独审两门都必须通过。本回执不能替代任何一次人工Task验收。
	completed := g.accept(t, g.target.ID, g.currentFile, g.current, g.loc.SequenceDigest, "triple", 1)
	if completed.State != task.Completed || completed.Completion == nil || completed.Completion.RunID != report.ReviewRunID ||
		!reflect.DeepEqual(read(q), receipt) {
		t.Fatal("当前Task没有独立原验收或历史回执被重写")
	}
	g.assertCalls(t, 3, 2, 3, 2)

	// 独立冻结当前任务、Goal、真实JSON事件、Git身份及所有业务文件。
	// SQLite的 -shm/-wal 为只读连接也可能存在的临时旁文件；不以它们的内存页
	// 字节证明业务写入，另直接逐事件及读回候选/审计核对。
	tasksBefore := []app.TaskView{f.get(t, g.goal.ID), f.get(t, g.source.ID), f.get(t, g.target.ID)}
	runIDs := []domain.RunID{sourceReport.WorkerRunID, sourceReport.ProgramRunID, sourceReport.ReviewRunID,
		worker, report.ProgramRunID, report.ReviewRunID}
	runsBefore := map[domain.RunID][]domain.Event{}
	for _, id := range runIDs {
		runsBefore[id] = inspect(id)
	}
	gitFacts := func() []string {
		t.Helper()
		index, err := os.ReadFile(filepath.Join(scope.Workspace, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		return []string{f.git(t, "rev-parse", "HEAD"), f.git(t, "rev-parse", "HEAD^{tree}"), f.git(t, "status", "--porcelain"), goalMemoryRefSHA(index)}
	}
	gitBefore := gitFacts()
	if gitBefore[2] != "" {
		t.Fatal("已验收Git工作树不干净")
	}
	memoryInspect := app.MemoryInspectOptions{CandidateID: g.candidate.ID, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config}
	active, err := svc.InspectMemory(ctx, memoryInspect)
	if err != nil || active.Candidate.Status != memory.StatusActive || active.Candidate.ID != r.CandidateID {
		t.Fatal("原候选未真实active", err)
	}
	revoked, err := svc.RevokeMemory(ctx, app.MemoryRevokeOptions{
		CandidateID: r.CandidateID, Reason: memory.RevokeHumanRequest, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config,
	})
	if err != nil || revoked.Status != memory.StatusRevoked || revoked.ID != r.CandidateID {
		t.Fatal("实际撤回原候选失败", err)
	}
	revokedFacts, err := svc.InspectMemory(ctx, memoryInspect)
	if err != nil || len(revokedFacts.Audit) != len(active.Audit)+1 ||
		revokedFacts.Audit[len(active.Audit)].Action != memory.AuditRevoked {
		t.Fatal("真实撤回缺独立审计", err)
	}
	// 撤回只阻止未来选择，不抹去确实记录过的历史首启；新回执无需当前候选活性。
	snapshot := func() map[string]string {
		t.Helper()
		result := map[string]string{}
		err := filepath.WalkDir(scope.StateDir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			if strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, "-wal") {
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
			rel, err := filepath.Rel(scope.StateDir, path)
			if err != nil {
				return err
			}
			result[rel] = goalMemoryRefSHA(data)
			return nil
		})
		if err != nil {
			t.Fatal("临时状态业务文件冻结", err)
		}
		if len(result) == 0 {
			t.Fatal("实际持久文件为空")
		}
		return result
	}
	stateAfterRevoke := snapshot()
	if !reflect.DeepEqual(read(q), receipt) {
		t.Fatal("撤回错误抹去历史回执")
	}
	for _, id := range []domain.RunID{sourceReport.WorkerRunID, sourceReport.ProgramRunID, sourceReport.ReviewRunID, report.ProgramRunID, report.ReviewRunID} {
		notApplicable(id)
	}
	// 普通Program确实有当前Worker的非历史前情制品；损坏该无关前情后，
	// 冷读仍返回同一个not_applicable，证明入口没有为了猜历史引用而打开它。
	programQuery := query(sourceReport.ProgramRunID)
	programReceipt := read(programQuery)
	var programCreated struct {
		PriorContextRef *contract.Ref `json:"prior_context_ref"`
	}
	if err := json.Unmarshal(runsBefore[sourceReport.ProgramRunID][0].Payload, &programCreated); err != nil ||
		programCreated.PriorContextRef == nil || programCreated.PriorContextRef.MediaType != "text/plain" ||
		!contract.ValidEvidenceDigest(programCreated.PriorContextRef.SHA256) || programCreated.PriorContextRef.SHA256 == expected.MaterialSHA256 {
		t.Fatal("缺真实无关普通Program前情")
	}
	programDigest := strings.TrimPrefix(programCreated.PriorContextRef.SHA256, "sha256:")
	programPath := filepath.Join(scope.StateDir, "workspaces", q.WorkspaceHash, "artifacts", "sha256", programDigest[:2], programDigest)
	programRaw, err := os.ReadFile(programPath)
	programInfo, programStatErr := os.Lstat(programPath)
	if err != nil || programStatErr != nil || !programInfo.Mode().IsRegular() || len(programRaw) == 0 ||
		goalMemoryRefSHA(programRaw) != programCreated.PriorContextRef.SHA256 || bytes.Contains(programRaw, []byte(goalMemoryKind)) {
		t.Fatal("普通Program前情不在本隔离临时状态或已非普通前情", err, programStatErr)
	}
	func() {
		defer func() {
			if err := os.WriteFile(programPath, programRaw, programInfo.Mode().Perm()); err != nil {
				t.Fatal("恢复普通Program临时原前情失败", err)
			}
		}()
		corrupt := bytes.Clone(programRaw)
		corrupt[len(corrupt)-1] ^= 1
		if err := os.WriteFile(programPath, corrupt, programInfo.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
		if got := read(programQuery); got.Status != "not_applicable" || got.Reference != nil || !reflect.DeepEqual(got, programReceipt) {
			t.Fatal("无关前情损坏不应诱发读取或推测历史引用")
		}
	}()
	if !reflect.DeepEqual(read(programQuery), programReceipt) {
		t.Fatal("恢复普通Program原前情后回执变化")
	}
	// 对测试自己临时状态中的一个已知制品做等长篡改，原hash不变但正文不符。
	// 独立 verify 应失败关闭，随后恢复精确原字节；不造Journal/Task证据。
	digest := strings.TrimPrefix(expected.MaterialSHA256, "sha256:")
	path := filepath.Join(scope.StateDir, "workspaces", q.WorkspaceHash, "artifacts", "sha256", digest[:2], digest)
	original, err := os.ReadFile(path)
	info, statErr := os.Lstat(path)
	if err != nil || statErr != nil || !info.Mode().IsRegular() || !bytes.Equal(original, raw) || goalMemoryRefSHA(original) != expected.MaterialSHA256 {
		t.Fatal("故障注入仅限已核对的临时目标制品", err, statErr)
	}
	func() {
		defer func() {
			if err := os.WriteFile(path, original, info.Mode().Perm()); err != nil {
				t.Fatal("恢复临时原制品失败", err)
			}
		}()
		corrupt := bytes.Clone(original)
		corrupt[len(corrupt)-1] ^= 1
		if err := os.WriteFile(path, corrupt, info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
		reject(scope, q)
	}()
	if !reflect.DeepEqual(read(q), receipt) {
		t.Fatal("精确恢复临时原制品后历史回执应恢复")
	}
	// 同原首启不再可发起，拒绝也不能修改原已验收证据。
	if _, err := g.startReference(ctx, r.Digest); err == nil {
		t.Fatal("撤回后旧历史回执未阻止重复开始")
	}
	if saved, err := svc.InspectMemory(ctx, memoryInspect); err != nil || !reflect.DeepEqual(saved, revokedFacts) {
		t.Fatal("历史查询修改了真实候选或撤回审计", err)
	}
	if got := []app.TaskView{f.get(t, g.goal.ID), f.get(t, g.source.ID), f.get(t, g.target.ID)}; !reflect.DeepEqual(got, tasksBefore) {
		t.Fatal("历史查询/拒绝改原Goal或已验收任务")
	}
	for id, before := range runsBefore {
		if after := inspect(id); !reflect.DeepEqual(after, before) {
			t.Fatal("历史查询改原Run Journal", id)
		}
	}
	if !reflect.DeepEqual(gitFacts(), gitBefore) || !reflect.DeepEqual(snapshot(), stateAfterRevoke) {
		t.Fatal("历史查询/拒绝修改Git或实际业务文件")
	}
	g.assertCalls(t, 3, 2, 3, 2)
	assertWire(3)
	t.Logf("真实历史引用 %s：pending/实测同Run批准/独立程序和审查/人工Task完成/实际撤回后完全相同；material=%s bytes=%d；5其它真实Run not_applicable；错坐标及临时制品损坏拒，原业务文件/六Run/Git冻结；10本机替身请求无新增，wire仅独立测试观察、回执标not_bound_to_material。", worker, receipt.Reference.MaterialSHA256, receipt.Reference.MaterialBytes)
}
