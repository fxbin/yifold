package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func goalMemoryReceiptFixtureDigest(seed string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(seed)))
}

// 纯结构测试只验证旧格式的摘要及解析边界；真实来源、创建和候选撤回由独立 E2E 验证。
func goalMemoryReceiptFixture(t *testing.T) (string, string, domain.RunProjection, goalWorkerMemoryMaterial) {
	t.Helper()
	stateDir := "/synthetic-state"
	hash := goalMemoryReceiptFixtureDigest("workspace")
	run := domain.RunProjection{ID: "run_1_AAAAAAAAAAAAAAAAAAAAAA", WorkspaceHash: hash, CreatedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)}
	m := goalWorkerMemoryMaterial{
		Kind: goalWorkerMemoryReceiptKind, Boundary: goalWorkerMemoryReceiptBoundary,
		Guidance: GoalMemoryGuidance{CriterionID: "shared-check", Statement: "保留固定回归通过", CheckIDs: []string{"test"}, Required: true},
		Reference: GoalWorkerMemoryReference{
			Source:      AcceptedTaskCriterion{WorkspaceHash: hash, TaskID: "task_1_BBBBBBBBBBBBBBBBBBBBBB", TaskRevision: 4, CriterionID: "shared-check", ReviewRunID: "run_1_CCCCCCCCCCCCCCCCCCCCCC", ReviewSequence: 13, ReviewEventHash: strings.TrimPrefix(goalMemoryReceiptFixtureDigest("terminal"), "sha256:"), AcceptanceDigest: goalMemoryReceiptFixtureDigest("source-contract"), EvidenceSHA256: goalMemoryReceiptFixtureDigest("source-evidence")},
			ExpiresAt:   run.CreatedAt.Add(time.Hour),
			CriterionID: "shared-check", TargetTaskID: "task_1_DDDDDDDDDDDDDDDDDDDDDD", TargetPreparedRevision: 2, TargetWorkflowID: workflow.ID("wf_1_EEEEEEEEEEEEEEEEEEEEEE"),
			TargetPlan:             TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: goalMemoryReceiptFixtureDigest("plan")},
			TargetDefinitionSHA256: goalMemoryReceiptFixtureDigest("definition"), TargetAcceptanceDigest: goalMemoryReceiptFixtureDigest("target-contract"), TargetConfigFingerprint: goalMemoryReceiptFixtureDigest("config"),
			Lineage: GoalMemoryLineage{PreviousSequenceDigest: goalMemoryReceiptFixtureDigest("previous"), CurrentSequenceDigest: goalMemoryReceiptFixtureDigest("current"), AcceptedPrefix: 1},
		},
	}
	r := &m.Reference
	r.CandidateID = memory.CandidateID(hash, r.Source.ReviewRunID)
	r.StatementSHA256 = goalMemoryReceiptFixtureDigest(m.Guidance.Statement)
	return stateDir, hash, run, m
}

func signGoalMemoryReceiptFixture(t *testing.T, stateDir string, m *goalWorkerMemoryMaterial) {
	t.Helper()
	r := &m.Reference
	source := TaskMemoryReference{Source: r.Source, CandidateID: r.CandidateID, ExpiresAt: r.ExpiresAt}
	var err error
	r.SourceReferenceDigest, err = canonicaljson.Fingerprint("yifold.memory.task-reference.v1", struct {
		StateDir  string              `json:"state_dir"`
		Reference TaskMemoryReference `json:"reference"`
	}{stateDir, source})
	if err != nil {
		t.Fatal(err)
	}
	r.Digest = ""
	r.Digest, err = canonicaljson.Fingerprint("yifold.task.goal-worker-memory-reference.v1", struct {
		StateDir  string                    `json:"state_dir"`
		Reference GoalWorkerMemoryReference `json:"reference"`
		Guidance  GoalMemoryGuidance        `json:"guidance"`
	}{stateDir, *r, m.Guidance})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGoalWorkerMemoryReceiptMaterialContract(t *testing.T) {
	state, _, _, m := goalMemoryReceiptFixture(t)
	signGoalMemoryReceiptFixture(t, state, &m)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name               string
		raw                []byte
		applicable, reject bool
	}{
		{"原规范字节", raw, true, false},
		{"普通前情", []byte("上一轮普通摘要"), false, false},
		{"其它结构", []byte(`{"kind":"ordinary","text":"context"}`), false, false},
		{"未知参考版本", bytes.Replace(raw, []byte(goalWorkerMemoryReceiptKind), []byte("yifold.goal-worker-memory-reference.v999"), 1), false, true},
		{"错误边界", bytes.Replace(raw, []byte(goalWorkerMemoryReceiptBoundary), []byte("已经验收"), 1), false, true},
		{"非规范追加", append(bytes.Clone(raw), '\n'), false, true},
		{"未知字段", append(bytes.Clone(raw[:len(raw)-1]), []byte(`,"unknown":true}`)...), false, true},
		{"重复 kind", append(bytes.Clone(raw[:len(raw)-1]), []byte(`,"kind":"yifold.goal-worker-memory-reference.v1"}`)...), false, true},
		{"损坏参考", raw[:len(raw)-1], false, true},
		{"重复 kind 伪普通", append(bytes.Clone(raw[:len(raw)-1]), []byte(`,"kind":"ordinary"}`)...), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, applicable, err := decodeGoalWorkerMemoryReceiptMaterial(tc.raw)
			if applicable != tc.applicable || (err != nil) != tc.reject {
				t.Fatalf("解析事实不符：applicable=%v err=%v", applicable, err)
			}
		})
	}
}

func TestGoalWorkerMemoryReceiptHistoricalDigestContract(t *testing.T) {
	state, hash, run, m := goalMemoryReceiptFixture(t)
	signGoalMemoryReceiptFixture(t, state, &m)
	// 不使用当前时钟作为历史 TTL：早已过去的固定创建时间仍可核其当时有效。
	if err := validateGoalWorkerMemoryReceiptDigests(state, hash, run, m); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*goalWorkerMemoryMaterial)
		resign bool
	}{
		{"摘要变化", func(m *goalWorkerMemoryMaterial) { m.Reference.Digest = goalMemoryReceiptFixtureDigest("bad") }, false},
		{"来源摘要变化", func(m *goalWorkerMemoryMaterial) {
			m.Reference.SourceReferenceDigest = goalMemoryReceiptFixtureDigest("bad")
		}, false},
		{"原文变化", func(m *goalWorkerMemoryMaterial) { m.Guidance.Statement = "变化后的标准" }, true},
		{"跨工作区", func(m *goalWorkerMemoryMaterial) {
			m.Reference.Source.WorkspaceHash = goalMemoryReceiptFixtureDigest("other")
		}, true},
		{"候选不属于原审查", func(m *goalWorkerMemoryMaterial) { m.Reference.CandidateID = memory.CandidateID(hash, "another") }, true},
		{"目标充当来源", func(m *goalWorkerMemoryMaterial) { m.Reference.Source.TaskID = m.Reference.TargetTaskID }, true},
		{"参考本次运行", func(m *goalWorkerMemoryMaterial) {
			m.Reference.Source.ReviewRunID = string(run.ID)
			m.Reference.CandidateID = memory.CandidateID(hash, string(run.ID))
		}, true},
		{"标准不一致", func(m *goalWorkerMemoryMaterial) { m.Reference.Source.CriterionID = "different" }, true},
		{"创建时到期", func(m *goalWorkerMemoryMaterial) { m.Reference.ExpiresAt = run.CreatedAt }, true},
		{"零前缀", func(m *goalWorkerMemoryMaterial) { m.Reference.Lineage.AcceptedPrefix = 0 }, true},
		{"同源序列", func(m *goalWorkerMemoryMaterial) {
			m.Reference.Lineage.CurrentSequenceDigest = m.Reference.Lineage.PreviousSequenceDigest
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := m
			tc.mutate(&changed)
			if tc.resign {
				signGoalMemoryReceiptFixture(t, state, &changed)
			}
			if err := validateGoalWorkerMemoryReceiptDigests(state, hash, run, changed); err == nil {
				t.Fatal("被篡改的历史坐标被接受")
			}
		})
	}
	if validateGoalWorkerMemoryReceiptDigests("/other", hash, run, m) == nil {
		t.Fatal("跨状态目录接受旧审阅摘要")
	}
}

// 独立合成 Journal 负例不生成模型请求；前情实体故意不存在。若误打开无关前情，查询会失败而非返回不适用。
func TestGoalWorkerMemoryReceiptUnrelatedContextNotOpened(t *testing.T) {
	ctx := t.Context()
	cfg := withTestProvider(config.Defaults())
	scope, hash, err := (TaskScope{Workspace: t.TempDir(), StateDir: t.TempDir(), Config: cfg}).resolve()
	if err != nil {
		t.Fatal(err)
	}
	store, err := openArtifactStore(scope.StateDir, hash, cfg.Output)
	if err != nil {
		t.Fatal(err)
	}
	j, err := openJournal(scope.StateDir, hash)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	missing := contract.Ref{SHA256: goalMemoryReceiptFixtureDigest("not present"), Bytes: 45, MediaType: "text/plain"}
	makeLink := func(step string) *contract.Ref {
		ref, er := store.Put(contract.MustEncodeRedactedJSON(workflowRunLink{WorkflowID: "wf_1_BBBBBBBBBBBBBBBBBBBBBB", StepID: step}), workflowRunLinkMediaType)
		if er != nil {
			t.Fatal(er)
		}
		ref.TruncatedPreview = ""
		return &ref
	}
	for _, tc := range []struct {
		name   string
		link   *contract.Ref
		reject bool
	}{
		{"独立 Run", nil, false},
		{"独立脚本", &contract.Ref{SHA256: goalMemoryReceiptFixtureDigest("script"), Bytes: 45, MediaType: workflowScriptPlanMediaType}, false},
		{"独立审查", makeLink("review"), false},
		{"普通 Worker 找不到原实例", makeLink("worker"), true},
		{"损坏普通链接", &contract.Ref{SHA256: goalMemoryReceiptFixtureDigest("bad link"), Bytes: 45, MediaType: workflowRunLinkMediaType}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := domain.NewRunID()
			created, er := j.Append(ctx, 0, domain.EventDraft{RunID: id, WorkspaceHash: hash, Type: domain.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(struct {
				domain.RunCreatedPayload
				TaskRef  *contract.Ref `json:"task_ref,omitempty"`
				PriorRef *contract.Ref `json:"prior_context_ref,omitempty"`
			}{RunCreatedPayload: domain.RunCreatedPayload{Task: "固定虚构问题", Workspace: scope.Workspace, ConfigFingerprint: cfg.Fingerprint()}, TaskRef: tc.link, PriorRef: &missing})})
			if er != nil {
				t.Fatal(er)
			}
			q := GoalWorkerMemoryReceiptQuery{WorkspaceHash: hash, RunID: id, CreationSeq: created.Seq, CreationEventHash: created.EventHash}
			got, er := (Service{}).ReadGoalWorkerMemoryReceipt(ctx, scope, q)
			if tc.reject {
				if er == nil || got != (GoalWorkerMemoryReceipt{}) {
					t.Fatal("未核原归属被接受", got, er)
				}
				return
			}
			if er != nil || got != (GoalWorkerMemoryReceipt{Status: "not_applicable", GoalWorkerMemoryReceiptQuery: q}) {
				t.Fatal("无关前情不应打开", got, er)
			}
		})
	}
}
