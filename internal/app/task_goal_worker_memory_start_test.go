package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

// 结构合同：实际历史来源、原待启动 Task 和真实环回首次派发由独立 E2E 验证。
func TestGoalWorkerMemoryStartReviewDigestPinsLiteralHandoffsAndFacts(t *testing.T) {
	_, hash, _, m := goalMemoryReceiptFixture(t)
	r := GoalWorkerMemoryStartReview{ReviewOnly: true, WorkspaceHash: hash, Reference: m.Reference, MaterialSHA256: goalMemoryReceiptFixtureDigest("material"),
		MaterialBytes: 8, Guidance: m.Guidance, MaxModelRequests: 5, ProviderOrigin: "https://provider.test", ProviderModel: "fixture", ProviderProtocol: config.ProtocolOpenAIChatCompletions,
		ProviderAdmission: config.ProviderAdmissionOptional, ProviderAdmissionStatus: "not_admitted", MaxInputTokens: 100, MaxOutputTokens: 40, MaxWallTime: "1m0s"}
	seal := admissionCheckSeal{ProfileFingerprint: goalMemoryReceiptFixtureDigest("profile")}
	cur, prev := []byte(`{"current":1}`), []byte(`{"previous":1}`)
	digest, err := goalWorkerMemoryStartReviewDigest("/fixture", cur, prev, r, seal)
	if err != nil || !validIssueDigest(digest) {
		t.Fatal(digest, err)
	}
	r.ReviewDigest = digest
	same, err := goalWorkerMemoryStartReviewDigest("/fixture", cur, prev, r, seal)
	if err != nil || same != digest {
		t.Fatal("回传原摘要不能改变审阅", err)
	}
	check := func(state string, a, b []byte, x GoalWorkerMemoryStartReview, s admissionCheckSeal) {
		t.Helper()
		got, err := goalWorkerMemoryStartReviewDigest(state, a, b, x, s)
		if err != nil || got == digest {
			t.Fatal("审阅未绑定明确变更", got, err)
		}
	}
	check("/fixture", []byte(`{ "current":1}`), prev, r, seal)
	check("/fixture", cur, []byte(`{ "previous":1}`), r, seal)
	check("/fixture", prev, cur, r, seal)
	check("/other", cur, prev, r, seal)
	for _, alter := range []func(*GoalWorkerMemoryStartReview){
		func(v *GoalWorkerMemoryStartReview) { v.Reference.TargetPreparedRevision++ },
		func(v *GoalWorkerMemoryStartReview) { v.Reference.Lineage.AcceptedPrefix++ },
		func(v *GoalWorkerMemoryStartReview) { v.MaterialBytes++ },
		func(v *GoalWorkerMemoryStartReview) { v.Guidance.Statement = "其它原话" },
		func(v *GoalWorkerMemoryStartReview) { v.MaxModelRequests++ },
		func(v *GoalWorkerMemoryStartReview) { v.ProviderAdmissionStatus = "admitted" },
		func(v *GoalWorkerMemoryStartReview) { v.ProviderModel = "other" },
		func(v *GoalWorkerMemoryStartReview) { v.MaxInputTokens++ },
	} {
		changed := r
		alter(&changed)
		check("/fixture", cur, prev, changed, seal)
	}
	changedSeal := seal
	changedSeal.DecisionFingerprint = goalMemoryReceiptFixtureDigest("new-admission")
	check("/fixture", cur, prev, r, changedSeal)
}

func TestGoalWorkerMemoryStartBindingRequiresOriginalUncreatedFinitePlan(t *testing.T) {
	_, _, _, m := goalMemoryReceiptFixture(t)
	r := m.Reference
	f := PreparedTaskBindingFacts{PreparedTaskBindingAnchor: PreparedTaskBindingAnchor{TaskID: r.TargetTaskID, TaskRevision: r.TargetPreparedRevision, WorkflowID: r.TargetWorkflowID, DefinitionRevision: r.TargetPlan.DefinitionRevision},
		ReviewedTaskRevision: r.TargetPlan.TaskRevision, FrozenArtifactDigest: r.TargetDefinitionSHA256, ReviewedPlanDigest: r.TargetPlan.Digest, ConfigMatches: true, InstanceObservation: "not_observed", MaxModelRequests: 5}
	ok := PreparedTaskBindingReview{Status: "verified", Facts: &f}
	if err := matchGoalWorkerMemoryPreparedBinding(ok, r); err != nil {
		t.Fatal(err)
	}
	for _, alter := range []func(*PreparedTaskBindingReview){
		func(v *PreparedTaskBindingReview) { v.Status = "stale" },
		func(v *PreparedTaskBindingReview) { v.Facts = nil },
		func(v *PreparedTaskBindingReview) { v.Facts.InstanceObservation = "created_unattached" },
		func(v *PreparedTaskBindingReview) { v.Facts.InstanceObservation = "attached" },
		func(v *PreparedTaskBindingReview) { v.Facts.ConfigMatches = false },
		func(v *PreparedTaskBindingReview) { v.Facts.TaskRevision++ },
		func(v *PreparedTaskBindingReview) { v.Facts.DefinitionRevision++ },
		func(v *PreparedTaskBindingReview) {
			v.Facts.FrozenArtifactDigest = goalMemoryReceiptFixtureDigest("different")
		},
		func(v *PreparedTaskBindingReview) {
			v.Facts.ReviewedPlanDigest = goalMemoryReceiptFixtureDigest("different")
		},
		func(v *PreparedTaskBindingReview) { v.Facts.MaxModelRequests = 0 },
		func(v *PreparedTaskBindingReview) {
			v.Facts.MaxModelRequests = goalWorkerMemoryStartMaxExactInteger + 1
		},
	} {
		copy := *ok.Facts
		changed := PreparedTaskBindingReview{Status: ok.Status, Facts: &copy}
		alter(&changed)
		if err := matchGoalWorkerMemoryPreparedBinding(changed, r); err == nil {
			t.Fatal("原绑定、实例观察或有限预算漂移不能确认")
		}
	}
}

// 本机无准入决定的临时空根；只核模型标签、原配置摘要与预算，不接触用户凭据或真实模型。
func TestGoalWorkerMemoryStartProviderReviewReadOnly(t *testing.T) {
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.BaseURL = "https://fixture.test/private-path/v1"
	scope := TaskScope{Config: cfg, StateDir: t.TempDir()}
	hash := goalMemoryReceiptFixtureDigest("workspace")
	d := WorkflowDefinition{Nodes: []WorkflowNode{
		{ID: taskWorkerStepID, Kind: workflow.StepKindExecute},
		{ID: taskProgramStepID, Kind: workflow.StepKindVerify},
		{ID: taskReviewStepID, Kind: workflow.StepKindReview},
		{ID: "accept", Kind: workflow.StepKindAccept},
	}}
	before := followupStateSnapshot(t, scope.StateDir)
	out := GoalWorkerMemoryStartReview{}
	seal, err := reviewGoalWorkerMemoryStartProvider(scope, hash, d, &out)
	if err != nil || out.ProviderOrigin != "https://fixture.test" || out.ProviderModel != cfg.Provider.Model ||
		out.ProviderAdmission != config.ProviderAdmissionOptional || out.ProviderAdmissionStatus != "not_admitted" ||
		out.MaxInputTokens != cfg.Budget.MaxInputTokens || out.MaxOutputTokens != cfg.Budget.MaxOutputTokens ||
		seal.ProfileFingerprint == "" || seal.DecisionFingerprint != "" || seal.EvidenceFingerprint != "" {
		t.Fatal("仅原本机配置和缺决定事实应通过只读审阅", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*TaskScope, *WorkflowDefinition)
	}{
		{"required缺决定", func(s *TaskScope, _ *WorkflowDefinition) {
			s.Config.Provider.Admission = config.ProviderAdmissionRequired
		}},
		{"异构Worker模型", func(_ *TaskScope, w *WorkflowDefinition) { w.Nodes[0].Model = "other-model" }},
		{"异步委派", func(s *TaskScope, _ *WorkflowDefinition) { s.Config.Tools.DelegateAsync = true }},
		{"hook", func(s *TaskScope, _ *WorkflowDefinition) { s.Config.Hooks = []config.HookConfig{{}} }},
		{"不安全连接userinfo", func(s *TaskScope, _ *WorkflowDefinition) {
			s.Config.Provider.BaseURL = "https://user:token@fixture.test/v1"
		}},
		{"不安全连接query", func(s *TaskScope, _ *WorkflowDefinition) {
			s.Config.Provider.BaseURL = "https://fixture.test/v1?api_key=dummy"
		}},
		{"非loopback明文", func(s *TaskScope, _ *WorkflowDefinition) { s.Config.Provider.BaseURL = "http://fixture.test/v1" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, w := scope, d
			w.Nodes = append([]WorkflowNode(nil), d.Nodes...)
			tc.change(&s, &w)
			var blocked GoalWorkerMemoryStartReview
			if _, err := reviewGoalWorkerMemoryStartProvider(s, hash, w, &blocked); err == nil {
				t.Fatal("不得核为可首启")
			}
		})
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
		t.Fatal("本机预览不得创建准入或其他状态")
	}
}

func TestGoalWorkerMemoryStartRejectsInvalidBeforeProvider(t *testing.T) {
	calls := 0
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		calls++
		return nil, errors.New("must not construct provider")
	}}
	if got, err := s.StartPreparedGoalWorkerMemory(context.Background(), TaskScope{}, []byte("{}"), []byte("{}"), "shared", "bad", nil); err == nil || got.ID != "" || calls != 0 {
		t.Fatal("错误审阅必须在任何模型装配前拒绝")
	}
	if got, err := s.ReviewPreparedGoalWorkerMemoryStart(context.Background(), TaskScope{}, []byte("{}"), []byte("{}"), "shared"); err == nil || got.ReviewDigest != "" || calls != 0 {
		t.Fatal("预览无原真实范围必须拒绝")
	}
}

// 真实临时准入库和既有两类锁的并发边界：维护者能在工作区锁仍被占有时
// 更改在档决定；原B54同一次首派重核必须拒绝不同的封印，而非只比较 optional/required。
func TestGoalWorkerMemoryStartAdmissionSealRejectsDecisionChangeWhileRunLocked(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	scope := TaskScope{Workspace: t.TempDir(), StateDir: t.TempDir(), Config: cfg}
	hash, err := WorkspaceHash(scope.Workspace, cfg)
	if err != nil {
		t.Fatal(err)
	}
	definition := WorkflowDefinition{Nodes: []WorkflowNode{
		{ID: taskWorkerStepID, Kind: workflow.StepKindExecute}, {ID: taskProgramStepID, Kind: workflow.StepKindVerify},
		{ID: taskReviewStepID, Kind: workflow.StepKindReview}, {ID: "accept", Kind: workflow.StepKindAccept},
	}}
	var initial GoalWorkerMemoryStartReview
	seal, err := reviewGoalWorkerMemoryStartProvider(scope, hash, definition, &initial)
	if err != nil || initial.ProviderAdmissionStatus != "not_admitted" {
		t.Fatal(err)
	}
	guard := goalWorkerMemoryStartAdmissionGuard{seal: seal, mode: initial.ProviderAdmission, status: initial.ProviderAdmissionStatus}
	if err := guard.verify(scope, hash, definition); err != nil {
		t.Fatal(err)
	}
	// 明确虚构的本机证据，仅用于真正状态库/并发判定，不发探测请求。
	profile, fp, err := admissionProfile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	es, err := provider.OpenEvidenceStore(scope.StateDir, hash)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second).Add(-10 * time.Second)
	ev, err := es.Append(&provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion,
		Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved},
		Outcome:      provider.EvidenceOutcomeCompleted, ProbedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	lock, err := acquireWorkspaceLock(scope.StateDir, hash)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	appendDecision := func(action, previous string, offset time.Duration) string {
		t.Helper()
		type outcome struct {
			id  string
			err error
		}
		answer := make(chan outcome, 1)
		go func() {
			d := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: ev, Binding: provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: cfg.Fingerprint()},
				Decision: action, DecidedAt: at.Add(offset), Authority: provider.AuthorityMaintainer, Reason: "synthetic local admission change", SupersedesDecisionFingerprint: previous}
			id, err := RecordMaintainerProviderAdmission(ctx, scope.StateDir, hash, d, profile.Selection)
			answer <- outcome{id, err}
		}()
		select {
		case got := <-answer:
			if got.err != nil || !validIssueDigest(got.id) {
				t.Fatal("真实维护者准入CAS应独立运行锁", got)
			}
			return got.id
		case <-ctx.Done():
			t.Fatal("维护者状态更新未完成", ctx.Err())
			return ""
		}
	}
	first := appendDecision(provider.DecisionAdmitted, "", time.Second)
	if err := guard.verify(scope, hash, definition); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("原optional无决定封印不能在后来获准后静默沿用", err)
	}
	var admitted GoalWorkerMemoryStartReview
	seal, err = reviewGoalWorkerMemoryStartProvider(scope, hash, definition, &admitted)
	if err != nil || admitted.ProviderAdmissionStatus != "admitted" || seal.DecisionFingerprint != first {
		t.Fatal(err)
	}
	guard = goalWorkerMemoryStartAdmissionGuard{seal: seal, mode: admitted.ProviderAdmission, status: admitted.ProviderAdmissionStatus}
	if err := guard.verify(scope, hash, definition); err != nil {
		t.Fatal("原同一在档决定应可核对", err)
	}
	second := appendDecision(provider.DecisionAdmitted, first, 2*time.Second)
	if err := guard.verify(scope, hash, definition); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("仍admitted但不同决定摘要不可静默沿用", err)
	}
	appendDecision(provider.DecisionRejected, second, 3*time.Second)
	if err := guard.verify(scope, hash, definition); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("真实明确拒绝必须阻止旧选择", err)
	}
	if _, err := reviewGoalWorkerMemoryStartProvider(scope, hash, definition, &GoalWorkerMemoryStartReview{}); err == nil {
		t.Fatal("optional明确拒绝不得生成新原生首启审阅")
	}
}
