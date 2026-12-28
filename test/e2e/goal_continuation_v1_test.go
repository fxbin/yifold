//go:build e2e && (darwin || linux)

// [INPUT]: 已验收的独立首批、同一目标下一未覆盖标准和人工明确的有限首启决定。
// [OUTPUT]: 真实原两批 Git/Go 证据、唯一次领取、冷读及不重复派发。
// [POS]: 现有 App API 实际隔离验收；仅环回替身，无真实模型、凭据或项目。
package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 两个独立子任务共用既有 B42 的真实 HTTP、Git 和三个固定 Go 检查；
// 本试验只将隔离配置的一项 exec 权限从 allow 收紧至 ask，绝不跳过人工审批。
type goalContinuationFixture struct {
	f                 *twoRoundGoalFixture
	scope             app.TaskScope
	goal, a, b        app.Task
	aPlan, bPlan      app.TaskPlan
	old               []byte
	accepted          app.TaskView
	initialSourceRuns map[domain.RunID][]domain.Event
}

func newGoalRefactorScope(t *testing.T, includeQuad bool, optionalIntegration ...bool) *goalContinuationFixture {
	t.Helper()
	cache := exec.Command("go", "env", "GOMODCACHE", "GOCACHE")
	cache.Env = append(os.Environ(), "GOENV=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOWORK=off")
	raw, err := cache.Output()
	paths := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if err != nil || len(paths) != 2 || !filepath.IsAbs(paths[0]) || !filepath.IsAbs(paths[1]) {
		t.Fatal("离线 Go 缓存定位失败", err)
	}
	canonical := func(path string) string {
		t.Helper()
		p, e := filepath.EvalSymlinks(path)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	home := canonical(t.TempDir())
	for k, v := range map[string]string{
		"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"),
		"XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_CACHE_HOME": filepath.Join(home, "cache"),
		"GOMODCACHE": paths[0], "GOCACHE": paths[1], "GOPATH": filepath.Join(home, "go"), "GOENV": "off", "GOWORK": "off", "GOTOOLCHAIN": "local", "GOPROXY": "off", "GOSUMDB": "off", "GOPRIVATE": "", "GONOPROXY": "none", "GONOSUMDB": "", "GOINSECURE": "", "GOFLAGS": "",
		"HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "NO_PROXY": "127.0.0.1,localhost", "no_proxy": "127.0.0.1,localhost",
		"AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "AGENT_MAX_TURNS": "", "AGENT_MAX_TOOL_CALLS": "", "AGENT_MAX_INPUT_TOKENS": "", "AGENT_MAX_OUTPUT_TOKENS": "", "AGENT_MAX_WALL_TIME": "", "AGENT_MAX_COST_USD": "",
		"YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture",
	} {
		t.Setenv(k, v)
	}
	f := newGoalRefactorFixture(t, includeQuad, optionalIntegration...)
	f.workspace, f.state, f.config = canonical(f.workspace), canonical(f.state), canonical(f.config)
	// 真实二进制已经构建；后续 CLI 进程的 cwd 也是空临时根，
	// 避免普通入口的凭据预加载访问项目或用户实际凭据路径。
	t.Chdir(home)
	cfgRaw, err := os.ReadFile(f.config)
	if err != nil || bytes.Count(cfgRaw, []byte("  exec: allow\n")) != 1 {
		t.Fatal("原隔离配置不符", err)
	}
	if err = os.WriteFile(f.config, bytes.Replace(cfgRaw, []byte("  exec: allow\n"), []byte("  exec: ask\n"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(f.config, config.Overrides{})
	if err != nil || cfg.Policy.Exec != "ask" || cfg.Policy.Write != "ask" || !strings.HasPrefix(cfg.Provider.BaseURL, "http://127.0.0.1:") || cfg.Provider.APIKeyEnv != "YIFOLD_E2E_SIGNAL_KEY" || cfg.Provider.Model != "signal-model" {
		t.Fatal("有限审批及本机替身配置未固定", err)
	}
	g := &goalContinuationFixture{f: f, scope: app.TaskScope{Workspace: f.workspace, StateDir: f.state, Config: cfg}}
	return g
}
func newPendingGoalContinuationFixture(t *testing.T) (*goalContinuationFixture, string) {
	t.Helper()
	g := newGoalRefactorScope(t, false)
	f := g.f
	const statementA = "Double 重构为乘法后对正数、零、负数准确返回两倍"
	const statementB = "Triple 重构为乘法后对正数、零、负数准确返回三倍"
	g.goal = twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", "重构两独立 Go 函数并保留完整工程行为",
		"--accept", statementA, "--check", "double-test", "--criterion-id", "double",
		"--accept", statementB, "--check", "triple-test", "--criterion-id", "triple",
		"--accept", "两个子包共同通过独立全工程检查", "--check", "all-test", "--criterion-id", "integration"))
	save := func(goal, statement, check, criterion string) (app.Task, app.TaskPlan) {
		t.Helper()
		c := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", goal, "--accept", statement, "--check", check, "--criterion-id", criterion))
		p := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(c.ID), "--expected-revision", "0", "--max-model-requests", "5"))
		d := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", string(c.ID), "--task-revision", "1", "--expected-revision", "0", "--plan-digest", p.Digest, "--max-model-requests", "5"))
		if c.Revision != 1 || c.State != task.Active || c.WorkflowBinding != nil || p.TaskID != c.ID || p.Definition.MaxModelRequests != 5 || d.Revision != 1 || d.MaxModelRequests != 5 {
			t.Fatal("未冻结同一有限子计划")
		}
		return c, p
	}
	g.a, g.aPlan = save("将 Double 原等价加法实现重构为乘法", statementA, "double-test", "double")
	g.b, g.bPlan = save("将 Triple 原等价加法实现重构为乘法", statementB, "triple-test", "triple")
	if g.goal.ID == g.a.ID || g.a.ID == g.b.ID || g.aPlan.Digest == g.bPlan.Digest {
		t.Fatal("原两个独立子计划不唯一")
	}
	g.assertCalls(t, 0, 0, 0, 0)
	g.old = f.run(t, 0, "task", "build-goal-sequence", string(g.goal.ID), "--task-revision", "1", "--handoff", "--item", "double:"+string(g.a.ID)+":1:1")
	old := twoRoundJSON[app.GoalHandoff](t, g.old)
	if old.Checkpoint.AcceptedPrefix != 0 || old.Checkpoint.Total != 1 || old.Checkpoint.TaskID != g.a.ID {
		t.Fatal("第一批不是唯一原任务")
	}
	svc := app.Service{}
	ad, err := svc.ReviewGoalNextAdmission(t.Context(), g.scope, g.old)
	if err != nil || ad.Admission.Anchor.Digest != g.aPlan.Digest {
		t.Fatal("第一批审阅", err)
	}
	if _, err = svc.ReviewGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 5); err == nil {
		t.Fatal("前驱尚未验收却可领取下一批")
	}
	if _, err = svc.PrepareGoalNextTask(t.Context(), g.scope, g.old, app.GoalNextPreparation{TaskID: g.a.ID, SequenceDigest: old.Checkpoint.SequenceDigest, PlanDigest: g.aPlan.Digest, ConfigFingerprint: ad.Admission.ConfigFingerprint}); err != nil {
		t.Fatal(err)
	}
	loc, err := svc.LocatePreparedGoalNext(t.Context(), g.scope, g.old)
	if err != nil || loc.AttachedBeforeDispatch {
		t.Fatal("第一批原准备", err)
	}
	path := filepath.Join(t.TempDir(), "first.json")
	if err = os.WriteFile(path, g.old, 0600); err != nil {
		t.Fatal(err)
	}
	f.run(t, cli.ExitApproval, "task", "start-goal-next", string(g.a.ID), "--goal-handoff", path, "--sequence-digest", loc.SequenceDigest, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision))
	g.assertCalls(t, 2, 0, 0, 0)
	return g, path
}

func newGoalContinuationFixture(t *testing.T) *goalContinuationFixture {
	t.Helper()
	g, path := newPendingGoalContinuationFixture(t)
	f, svc := g.f, app.Service{}
	g.accept(t, g.a.ID, g.old, path, "double", 0)
	g.accepted = f.get(t, g.a.ID)
	first, err := svc.RefreshGoalHandoff(t.Context(), g.scope, g.old)
	if err != nil || first.Checkpoint.AcceptedPrefix != 1 || first.Checkpoint.Total != 1 || first.Checkpoint.Status != "listed_tasks_accepted" {
		t.Fatal("原首批未实际验收", err)
	}
	g.old, err = json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	g.assertCalls(t, 3, 2, 0, 0)
	g.initialSourceRuns = g.journals(t, 3)
	if !reflect.DeepEqual(f.get(t, g.b.ID).Task, g.b) || !reflect.DeepEqual(f.get(t, g.goal.ID).Task, g.goal) {
		t.Fatal("原后批或父目标提前变化")
	}
	return g
}
func (g *goalContinuationFixture) next() app.GoalSequenceItem {
	return app.GoalSequenceItem{TaskID: g.b.ID, TaskRevision: g.b.Revision, DefinitionRevision: 1}
}
func (g *goalContinuationFixture) assertCalls(t *testing.T, dw, dr, tw, tr int) {
	t.Helper()
	want := twoRoundProviderCounts{DoubleWorker: dw, DoubleReview: dr, TripleWorker: tw, TripleReview: tr}
	if got := g.f.counts(); got != want {
		t.Fatalf("物理 HTTP=%+v want=%+v", got, want)
	}
}
func (g *goalContinuationFixture) journals(t *testing.T, n int) map[domain.RunID][]domain.Event {
	t.Helper()
	svc := app.Service{}
	runs, e := svc.ListRuns(t.Context(), g.scope.Workspace, g.scope.StateDir, g.scope.Config)
	if e != nil || len(runs) != n {
		t.Fatalf("原 Run 数 %d want %d: %v", len(runs), n, e)
	}
	out := map[domain.RunID][]domain.Event{}
	for _, r := range runs {
		v, err := svc.Inspect(t.Context(), g.scope.Workspace, g.scope.StateDir, g.scope.Config, r.ID, true)
		if err != nil || v.Projection.ID != r.ID || len(v.Events) == 0 {
			t.Fatal("原 Journal 无法核验", err)
		}
		out[r.ID] = v.Events
	}
	return out
}
func (g *goalContinuationFixture) unchangedSource(t *testing.T, n int) {
	t.Helper()
	if !reflect.DeepEqual(g.f.get(t, g.a.ID), g.accepted) || !reflect.DeepEqual(g.f.get(t, g.goal.ID).Task, g.goal) {
		t.Fatal("原 A 验收或父目标被改变")
	}
	for id, old := range g.initialSourceRuns {
		if !reflect.DeepEqual(g.journals(t, n)[id], old) {
			t.Fatal("原 A 的确切 Journal 改变", id)
		}
	}
}
func (g *goalContinuationFixture) accept(t *testing.T, id app.TaskID, raw []byte, file, name string, prefix int, afterWorkflowApproval ...func()) {
	t.Helper()
	g.acceptWithTargets(t, id, raw, file, name, prefix, []string{"./double", "./triple", "./..."}, afterWorkflowApproval...)
}
func (g *goalContinuationFixture) acceptWithTargets(t *testing.T, id app.TaskID, raw []byte, file, name string, prefix int, targets []string, afterWorkflowApproval ...func()) {
	t.Helper()
	f := g.f
	assertBeforePatch := func() {
		if name == "integration" {
			if _, e := os.Lstat(filepath.Join(f.workspace, "integration_test.go")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("integration candidate existed before explicit patch approval", e)
			}
		} else {
			pre := doubleBeforeSource
			if name == "triple" {
				pre = tripleBeforeSource
			}
			if name == "quad" {
				pre = quadBeforeSource
			}
			b, e := os.ReadFile(filepath.Join(f.workspace, name, name+".go"))
			if e != nil || string(b) != pre {
				t.Fatal("原写入审批前文件变化", e)
			}
		}
	}
	g.acceptWithCandidate(t, id, raw, file, name, prefix, targets, assertBeforePatch, func() string { return f.commitChild(t, name) }, afterWorkflowApproval...)
}

// Candidate-specific callbacks only change isolated file/commit expectations; all original approval, delivery and independent acceptance oracles remain shared.
func (g *goalContinuationFixture) acceptWithCandidate(t *testing.T, id app.TaskID, raw []byte, file, name string, prefix int, targets []string, assertBeforePatch func(), commitCandidate func() string, afterWorkflowApproval ...func()) {
	t.Helper()
	f := g.f
	svc := app.Service{}
	original := twoRoundJSON[app.GoalHandoff](t, raw)
	seq := original.Checkpoint.SequenceDigest
	ops := map[domain.OperationID]bool{}
	var worker, program domain.RunID
	for i := 0; i < 1+len(targets); i++ {
		v := f.get(t, id)
		w := v.Workflow
		if w == nil || w.PendingApproval == nil || w.WorkflowID == "" || v.State != task.Active || v.Completion != nil {
			t.Fatalf("批准前缺原工具门 %d: %+v", i, v)
		}
		p := w.PendingApproval
		stage := 1
		if i == 0 {
			stage = 0
			worker = p.RunID
		} else if i == 1 {
			program = p.RunID
		}
		if p.RunID == "" || p.OperationID == "" || p.Fingerprint == "" || ops[p.OperationID] || w.ResumeIndex != stage || w.Steps[stage].RunID != p.RunID || (i > 0 && (p.RunID != program || program == worker)) {
			t.Fatal("原独立审批身份不符", i, p)
		}
		ops[p.OperationID] = true
		inspection, e := svc.Inspect(t.Context(), g.scope.Workspace, g.scope.StateDir, g.scope.Config, p.RunID, true)
		if e != nil {
			t.Fatal(e)
		}
		started, requested, proposed := 0, 0, 0
		for _, event := range inspection.Events {
			if event.OperationID == nil || *event.OperationID != p.OperationID {
				continue
			}
			switch event.Type {
			case domain.EventApprovalRequested:
				requested++
			case domain.EventOperationStarted:
				started++
			case domain.EventVerificationCommandProposed:
				var proposal struct {
					CommandIndex int `json:"command_index"`
					Arguments    struct {
						Argv []string `json:"argv"`
					} `json:"arguments"`
				}
				if i < 1 || json.Unmarshal(event.Payload, &proposal) != nil || len(proposal.Arguments.Argv) != 3 || filepath.Base(proposal.Arguments.Argv[0]) != "go" || proposal.Arguments.Argv[1] != "test" || proposal.Arguments.Argv[2] != targets[i-1] || proposal.CommandIndex != i-1 {
					t.Fatal("固定检查的真实待批参数不符", proposal)
				}
				proposed++
			}
		}
		if requested != 1 || started != 0 || (i > 0 && proposed != 1) {
			t.Fatal("未明确批准却已派发或重复批准", i, requested, started, proposed)
		}
		if i == 0 {
			assertBeforePatch()
		}
		expect := cli.ExitApproval
		if i == len(targets) {
			expect = cli.ExitOK
		}
		f.approve(t, v, expect)
	}
	v := f.get(t, id)
	w := v.Workflow
	if v.State != task.Active || v.Completion != nil || w == nil || w.Finished || w.Phase != "waiting_human" || w.PendingApproval != nil || w.PendingReconcile != nil || w.Verification == nil || w.Verification.WorkerRunID != worker || w.Verification.ProgramRunID != program || w.Verification.ReviewRunID == worker || w.Verification.ReviewRunID == program || w.Verification.Evaluation.Verdict != contract.VerdictPassed {
		t.Fatalf("原独立三角色未到人工验收门: %+v", v)
	}
	r := w.Verification
	refactorProgramJournal(t, f, g.scope.Config, program, targets)
	head := commitCandidate()
	d := twoRoundJSON[app.TaskDeliveryCheck](t, f.run(t, 0, "task", "delivery-check", string(id), "--head", head, "--expect-seq", goalMemoryNum(w.Sequence)))
	if d.TaskID != id || d.TaskRevision != v.Revision || d.WorkflowID != w.WorkflowID || d.Head != head || d.Tree != f.git(t, "rev-parse", head+"^{tree}") || d.WorkerRunID != worker || d.ProgramRunID != program || d.ReviewRunID != r.ReviewRunID || d.ReworkAttemptsUsed != 0 {
		t.Fatal("真实当前候选交付证据不符", d)
	}
	assertPrefix := func(n int) {
		t.Helper()
		p, e := svc.ReadGoalHandoffProgress(t.Context(), g.scope, raw)
		if e != nil || p.Preview.AcceptedPrefix != n || p.Preview.SequenceDigest != seq {
			t.Fatal("原前缀变化", p, e)
		}
	}
	assertPrefix(prefix)
	f.run(t, cli.ExitFailed, "task", "complete", string(id), "--revision", goalMemoryNum(v.Revision), "--run", string(r.ReviewRunID), "--goal-handoff", file, "--sequence-digest", seq)
	f.run(t, 0, "workflow", "approve", w.WorkflowID, "accept", "--seq", goalMemoryNum(w.Sequence), "--reason", "明确审阅本轮原固定检查与独立审查")
	assertPrefix(prefix)
	after := f.get(t, id)
	if after.State != task.Active || after.Revision != v.Revision || after.Completion != nil || after.Workflow == nil || !after.Workflow.Finished {
		t.Fatal("工作流批准错误推进 Task")
	}
	for _, check := range afterWorkflowApproval {
		check()
	}
	f.run(t, cli.ExitFailed, "task", "complete", string(id), "--revision", goalMemoryNum(v.Revision), "--run", string(worker), "--goal-handoff", file, "--sequence-digest", seq)
	f.run(t, 0, "task", "complete", string(id), "--revision", goalMemoryNum(v.Revision), "--run", string(r.ReviewRunID), "--goal-handoff", file, "--sequence-digest", seq)
	assertPrefix(prefix + 1)
	c := f.get(t, id)
	if c.State != task.Completed || c.Revision != v.Revision+1 || c.Completion == nil || c.Completion.RunID != r.ReviewRunID || c.Completion.EvidenceRef == nil || c.Completion.WorkflowID != w.WorkflowID {
		t.Fatal("原 Task 未独立验收")
	}
	t.Logf("批 %s 真实%d次工具审批+独立workflow/task gates；worker=%s program=%s review=%s local Git=%s", name, 1+len(targets), worker, program, r.ReviewRunID, head)
}
func (g *goalContinuationFixture) claims(t *testing.T) []string {
	t.Helper()
	paths, e := filepath.Glob(filepath.Join(g.scope.StateDir, "runtime-host-*", "goal-continuation-*.v1"))
	if e != nil {
		t.Fatal(e)
	}
	return paths
}
func (g *goalContinuationFixture) review(t *testing.T) app.GoalContinuationReviewV1 {
	t.Helper()
	svc := app.Service{}
	r, e := svc.ReviewGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 5)
	if e != nil {
		t.Fatal("实际既有续批审阅失败", e)
	}
	p := r.Next.Checkpoint
	if r.Version != 1 || !contract.ValidEvidenceDigest(r.Digest) || !contract.ValidEvidenceDigest(r.ScopeDigest) || r.Accepted.Checkpoint.AcceptedPrefix != 1 || p.AcceptedPrefix != 1 || p.Total != 2 || p.TaskID != g.b.ID || p.CriterionID != "triple" || p.Status != "review_required" || r.Admission.TaskID != g.b.ID || r.Admission.Anchor.Digest != g.bPlan.Digest || r.Admission.ConfigFingerprint != g.scope.Config.Fingerprint() || r.Admission.MaxModelRequests != 5 || r.Predecessor.TaskID != g.a.ID || r.Predecessor.RunID != g.accepted.Completion.RunID || r.Predecessor.Sequence != g.accepted.Completion.Sequence || r.Predecessor.EventHash != g.accepted.Completion.EventHash || !reflect.DeepEqual(r.Accepted.Sequence.Candidates, r.Next.Sequence.Candidates[:1]) {
		t.Fatal("续批原审阅绑定错误", r)
	}
	acceptedFile := filepath.Join(t.TempDir(), "accepted.json")
	if e = os.WriteFile(acceptedFile, g.old, 0600); e != nil {
		t.Fatal(e)
	}
	acceptedFile, e = filepath.EvalSymlinks(acceptedFile)
	if e != nil {
		t.Fatal(e)
	}
	observed := twoRoundJSON[app.GoalContinuationReviewV1](t, g.f.run(t, cli.ExitOK, "task", "review-goal-continuation", acceptedFile,
		"--next-task", string(g.b.ID), "--task-revision", goalMemoryNum(g.b.Revision), "--definition-revision", "1", "--max-model-requests", "5"))
	if !reflect.DeepEqual(r, observed) {
		t.Fatal("真实CLI审阅与原App身份不同")
	}
	again, e := svc.ReviewGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 5)
	if e != nil || !reflect.DeepEqual(r, again) || len(g.claims(t)) != 0 {
		t.Fatal("只读续批审阅不稳定或已领取", e)
	}
	d := app.GoalContinuationDecisionV1{ReviewDigest: r.Digest, AcceptedAt: time.Now().UTC(), Reason: "明确只启动当前已审的下一项"}
	before := g.f.get(t, g.b.ID)
	for _, budget := range []uint64{0, 4, 6} {
		if _, err := svc.ReviewGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), budget); err == nil {
			t.Fatal("错误独立预算被接受", budget)
		}
	}
	bad := r
	bad.Digest = goalMemoryRefSHA([]byte("wrong"))
	if _, e = svc.StartReviewedGoalContinuationV1(t.Context(), g.scope, bad, d, nil); e == nil {
		t.Fatal("错误审阅可启动")
	}
	changed := r
	changed.Admission.MaxModelRequests++
	if _, e = svc.StartReviewedGoalContinuationV1(t.Context(), g.scope, changed, d, nil); e == nil {
		t.Fatal("改审阅预算仍可启动")
	}
	wrong := g.scope
	wrong.StateDir = t.TempDir()
	wrong.StateDir, _ = filepath.EvalSymlinks(wrong.StateDir)
	if _, e = svc.StartReviewedGoalContinuationV1(t.Context(), wrong, r, d, nil); e == nil {
		t.Fatal("错物理状态根仍可启动")
	}
	expired := d
	expired.AcceptedAt = time.Now().UTC().Add(-16 * time.Minute)
	if _, e = svc.StartReviewedGoalContinuationV1(t.Context(), g.scope, r, expired, nil); e == nil {
		t.Fatal("过期明确决定仍可启动")
	}
	if _, e = svc.ReadGoalContinuationV1(t.Context(), g.scope, r); e == nil {
		t.Fatal("不存在领取被作为实际记录")
	}
	if len(g.claims(t)) != 0 || !reflect.DeepEqual(g.f.get(t, g.b.ID), before) {
		t.Fatal("拒绝前已领取/修改后批")
	}
	g.unchangedSource(t, 3)
	g.assertCalls(t, 3, 2, 0, 0)
	return r
}
func (g *goalContinuationFixture) claim(t *testing.T, d app.GoalContinuationDecisionV1) (string, []byte, os.FileInfo) {
	t.Helper()
	files := g.claims(t)
	if len(files) != 1 {
		t.Fatal("原领取不是唯一文件", files)
	}
	raw, e := os.ReadFile(files[0])
	if e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(files[0])
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatal("原私有领取文件不符", e)
	}
	var receipt struct {
		Version  int                            `json:"version"`
		Decision app.GoalContinuationDecisionV1 `json:"decision"`
	}
	if json.Unmarshal(raw, &receipt) != nil || receipt.Version != 1 || !reflect.DeepEqual(receipt.Decision, d) {
		t.Fatal("唯一领取未钉住原明确决定", string(raw))
	}
	return files[0], raw, info
}
func (g *goalContinuationFixture) assertClaim(t *testing.T, path string, raw []byte, info os.FileInfo) {
	t.Helper()
	got, e := os.ReadFile(path)
	now, se := os.Lstat(path)
	if e != nil || se != nil || !bytes.Equal(raw, got) || !os.SameFile(info, now) || len(g.claims(t)) != 1 {
		t.Fatal("原领取被替换或补写", e, se)
	}
}

func (g *goalContinuationFixture) reviewFile(t *testing.T, r app.GoalContinuationReviewV1) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "original-review.json")
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
func (g *goalContinuationFixture) cliRead(t *testing.T, path string, r app.GoalContinuationReviewV1) app.GoalContinuationObservationV1 {
	t.Helper()
	return twoRoundJSON[app.GoalContinuationObservationV1](t, g.f.run(t, cli.ExitOK, "task", "read-goal-continuation", path, "--expect-review-digest", r.Digest))
}
func goalContinuationStartCLIArgs(path string, d app.GoalContinuationDecisionV1) []string {
	return []string{"task", "start-reviewed-goal-continuation", path, "--expect-review-digest", d.ReviewDigest, "--accepted-at", d.AcceptedAt.Format(time.RFC3339Nano), "--reason", d.Reason}
}

func TestReviewedGoalContinuationV1AcrossTwoExplicitBatches(t *testing.T) {
	g := newGoalContinuationFixture(t)
	svc := app.Service{}
	r := g.review(t)
	d := app.GoalContinuationDecisionV1{ReviewDigest: r.Digest, AcceptedAt: time.Now().UTC(), Reason: "明确启动原待审第二批，后续工具仍独立审批"}
	reviewFile := g.reviewFile(t, r)
	g.f.run(t, cli.ExitFailed, "task", "read-goal-continuation", reviewFile, "--expect-review-digest", r.Digest)
	bad := d
	bad.ReviewDigest = goalMemoryRefSHA([]byte("wrong CLI digest"))
	g.f.run(t, cli.ExitUsage, goalContinuationStartCLIArgs(reviewFile, bad)...)
	g.f.run(t, cli.ExitUsage, append(goalContinuationStartCLIArgs(reviewFile, d), "--workspace", g.scope.Workspace)...)
	g.assertCalls(t, 3, 2, 0, 0)
	// 正常命令由真实独立进程执行，而非在测试中调用 App 代替入口。
	out := twoRoundJSON[app.TaskView](t, g.f.run(t, cli.ExitApproval, goalContinuationStartCLIArgs(reviewFile, d)...))
	if out.Workflow == nil || out.Workflow.PendingApproval == nil || out.ID != g.b.ID {
		t.Fatalf("实际第二批没有到独立原工具门: %+v", out)
	}
	g.assertCalls(t, 3, 2, 2, 0)
	path, raw, info := g.claim(t, d)
	observed, e := (app.Service{}).ReadGoalContinuationV1(t.Context(), g.scope, r)
	if e != nil || !observed.AttemptRecorded || observed.ReviewDigest != r.Digest || !reflect.DeepEqual(observed.Current, g.f.get(t, g.b.ID)) || observed.Current.Workflow.PendingApproval.RunID != out.Workflow.PendingApproval.RunID || !reflect.DeepEqual(observed, g.cliRead(t, reviewFile, r)) {
		t.Fatal("真实待批冷读原领取/原 Run 不符", e)
	}
	if _, e = svc.StartReviewedGoalContinuationV1(t.Context(), g.scope, r, d, nil); e == nil {
		t.Fatal("已消费专属领取可重复首启")
	}
	if got := g.f.run(t, cli.ExitFailed, goalContinuationStartCLIArgs(reviewFile, d)...); len(got) != 0 {
		t.Fatal("未知/重复首启错误输出部分成功")
	}
	if _, e = svc.ReadGoalContinuationV1(t.Context(), g.scope, app.GoalContinuationReviewV1{}); e == nil {
		t.Fatal("错误收据查回原任务")
	}
	g.assertCalls(t, 3, 2, 2, 0)
	g.assertClaim(t, path, raw, info)
	g.unchangedSource(t, 4)
	current, e := json.Marshal(r.Next)
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(t.TempDir(), "next.json")
	if e = os.WriteFile(file, current, 0600); e != nil {
		t.Fatal(e)
	}
	g.accept(t, g.b.ID, current, file, "triple", 1)
	g.assertCalls(t, 3, 2, 3, 2)
	g.assertClaim(t, path, raw, info)
	g.unchangedSource(t, 6)
	final, e := svc.ReadGoalContinuationV1(t.Context(), g.scope, r)
	if e != nil || !final.AttemptRecorded || !reflect.DeepEqual(final.Current, g.f.get(t, g.b.ID)) || final.Current.State != task.Completed || !reflect.DeepEqual(final, g.cliRead(t, reviewFile, r)) {
		t.Fatal("验收后原领取冷读不能还原", e)
	}
	coverage, e := svc.ReadGoalHandoffInspection(t.Context(), g.scope, current)
	if e != nil || coverage.Progress.Preview.AcceptedPrefix != 2 || coverage.Progress.Preview.Status != "listed_tasks_accepted" || coverage.Coverage.UncoveredRequiredCriteria != 1 || g.f.get(t, g.goal.ID).State != task.Active {
		t.Fatal("两个子任务验收错误变成父目标验收", e)
	}
	t.Log("确切原续批领取单文件，2批10次物理替身请求，原A三Run不变，父目标仍有1未覆盖必需项")
}

func TestReviewedGoalContinuationV1InterruptionColdNoSpecialReplay(t *testing.T) {
	g := newGoalContinuationFixture(t)
	svc := app.Service{}
	r := g.review(t)
	d := app.GoalContinuationDecisionV1{ReviewDigest: r.Digest, AcceptedAt: time.Now().UTC(), Reason: "明确选择原第二批，独立测试真实首派发前组装中断"}
	sentinel := errors.New("synthetic provider assembly failed before RunCreated")
	constructs := 0
	fail := app.Service{NewProvider: func(cfg config.Config) (ports.Provider, error) {
		constructs++
		if cfg.Provider.BaseURL != g.scope.Config.Provider.BaseURL {
			t.Error("原连接变化")
		}
		return nil, sentinel
	}}
	reviewFile := g.reviewFile(t, r)
	var out, stderr bytes.Buffer
	args := g.f.command(t.Context(), goalContinuationStartCLIArgs(reviewFile, d)...).Args[1:]
	code := (cli.Command{Service: fail, Stdout: &out, Stderr: &stderr}).Run(t.Context(), args)
	if code != cli.ExitFailed || constructs != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "read-goal-continuation") || !strings.Contains(stderr.String(), "do not retry") || strings.Contains(stderr.String(), sentinel.Error()) {
		t.Fatal("真实首派发组装中断未保持unknown/no retry合同", code, constructs, stderr.String())
	}
	path, raw, info := g.claim(t, d)
	cold, e := (app.Service{}).ReadGoalContinuationV1(t.Context(), g.scope, r)
	v, w := cold.Current, cold.Current.Workflow
	if e != nil || !cold.AttemptRecorded || cold.ReviewDigest != r.Digest || v.ID != g.b.ID || v.Revision != g.b.Revision+2 || v.State != task.Active || v.Completion != nil || v.WorkflowBinding == nil || !v.WorkflowBinding.Attached || w == nil || w.Sequence != 1 || w.Phase != "ready" || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.Steps) != 4 || !reflect.DeepEqual(cold, g.cliRead(t, reviewFile, r)) {
		t.Fatalf("真实中断后原领取冷读不符: %v %+v", e, cold)
	}
	for _, s := range w.Steps {
		if s.RunID != "" || len(s.Attempts) != 0 {
			t.Fatal("组装中断前已产生 Run/StepStarted", s)
		}
	}
	if _, e = svc.StartReviewedGoalContinuationV1(t.Context(), g.scope, r, d, nil); e == nil {
		t.Fatal("未知原领取被专属入口重新派发")
	}
	if got := g.f.run(t, cli.ExitFailed, goalContinuationStartCLIArgs(reviewFile, d)...); len(got) != 0 {
		t.Fatal("未知/重复首启错误输出部分成功")
	}
	d2 := d
	d2.AcceptedAt = time.Now().UTC()
	d2.Reason = "不同理由不能复用同一专属领取"
	if _, e = svc.StartReviewedGoalContinuationV1(t.Context(), g.scope, r, d2, nil); e == nil {
		t.Fatal("不同决定重新领取")
	}
	body, e := json.Marshal(r.Next)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.ContinueGoalTaskWorkflow(t.Context(), g.scope, g.b.ID, body, r.Next.Checkpoint.SequenceDigest, nil); e == nil {
		t.Fatal("没有确认 Run 的普通 continue 错误派发")
	}
	if !reflect.DeepEqual(g.f.get(t, g.b.ID), v) {
		t.Fatal("拒绝重复或冷查改变原任务")
	}
	g.assertCalls(t, 3, 2, 0, 0)
	g.assertClaim(t, path, raw, info)
	g.unchangedSource(t, 3)
	// 独立显式普通首启是旧入口已存在的另一项决定，不属于专属领取重试。
	// 不在本次执行该权力：只观察原 first-start locator 是否保留旧精确恢复方案。
	loc, e := svc.LocatePreparedGoalNext(t.Context(), g.scope, body)
	if e != nil || !loc.AttachedBeforeDispatch || loc.TaskID != g.b.ID || loc.WorkflowID != w.WorkflowID || loc.TaskRevision != g.b.Revision+1 || loc.SequenceDigest != r.Next.Checkpoint.SequenceDigest {
		t.Fatal("普通原首启恢复定位变化", e, loc)
	}
	g.assertCalls(t, 3, 2, 0, 0)
	g.assertClaim(t, path, raw, info)
	t.Logf("实际组装中断，原 B revision=%d workflow=%s seq1，Run/HTTP/Step=0；专属入口不重派，旧独立显式普通首启定位仍存在（未执行）", v.Revision, w.WorkflowID)
}
