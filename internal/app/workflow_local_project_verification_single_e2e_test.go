//go:build (darwin || linux) && yifold_project_verification_pair_e2e

// [INPUT]: 已存在的本机固定 Docker 档位、独立普通 Task 与合成 Git 工作区。
// [OUTPUT]: 两个独立单检查标准的真实选择、隔离退出、原持久证据和拒绝重领。
// [POS]: 不操作真实用户项目、Provider 或远端，不生成任务验收或执行授权。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

type localSingleE2EFixture struct {
	service       Service
	scope         TaskScope
	hash          string
	original      TaskView
	anchor        TaskPlanReviewAnchor
	readiness     TaskPlanReadiness
	alpha, beta   ProjectVerificationSingleRequest
	source        map[string]string
	originalState map[string]string
}

// 本地普通任务从创建之初就有两个各自明确的 required 标准，不为新协议合并标准。
func newLocalSingleE2EFixture(t *testing.T, ctx context.Context, program ProjectVerificationPairProgram) localSingleE2EFixture {
	t.Helper()
	root, base := projectPairE2ERepo(t, ctx)
	cfg := config.Defaults()
	cfg.Provider.BaseURL = "https://offline-fixture.example.invalid/v1"
	cfg.Provider.Model = "offline-verification-unused"
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.APIKeyEnv = "YIFOLD_PROJECT_VERIFY_UNUSED_KEY"
	cfg.Policy.Exec, cfg.Policy.Write = "ask", "ask"
	cfg.Policy.EnvAllow = nil
	cfg.Verification.VolatilePaths = nil
	cfg.Sandbox = config.SandboxConfig{Backend: "docker", DockerImage: program.ImageID, MaxPIDs: program.MaxPIDs}
	cfg.Verification.Commands = []config.VerificationCommand{
		{ID: "read-alpha", Argv: []string{"/bin/cat", "alpha.txt"}, CWD: ".", Timeout: "15s", MaxOutputBytes: 4096},
		{ID: "check-beta", Argv: []string{"/bin/grep", "-F", "fixture-no-match", "beta.txt"}, CWD: ".", Timeout: "15s", MaxOutputBytes: 4096},
	}
	scope := TaskScope{Workspace: root, StateDir: projectPairE2ECanonicalDir(t), Config: cfg}
	var providerCalls atomic.Int32
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		providerCalls.Add(1)
		return nil, errors.New("Provider forbidden in local offline single verification E2E")
	}}
	t.Cleanup(func() {
		if providerCalls.Load() != 0 {
			t.Errorf("unexpected Provider construction: %d", providerCalls.Load())
		}
	})
	created, err := service.CreateTask(ctx, scope, TaskDefinition{
		Goal: "本地项目两个独立的单检查标准（合成数据）",
		Criteria: []contract.AcceptanceCriterion{
			{ID: "criterion-alpha", Statement: "独立核验 alpha 可读", Required: true, Checks: []string{"read-alpha"}},
			{ID: "criterion-beta", Statement: "独立核验 beta 目标字符串", Required: true, Checks: []string{"check-beta"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	draft, err := service.PreviewTaskPlan(ctx, scope, created.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := service.SaveTaskPlanWithLimit(ctx, scope, created.ID, created.Revision, 0, draft.Digest, 0)
	if err != nil || saved.ProjectedBaseline != nil || saved.IssueSourceDigest != "" || saved.MaxModelRequests != 0 {
		t.Fatalf("ordinary source plan was not saved as ordinary: %v", err)
	}
	original, err := service.GetTask(ctx, scope, created.ID)
	if err != nil || original.Definition.IssueSource != nil {
		t.Fatalf("ordinary original Task unavailable: %v", err)
	}
	contractValue, ok, err := original.Definition.Contract()
	if err != nil || !ok || len(contractValue.Criteria) != 2 {
		t.Fatalf("original independent criteria unavailable: %v", err)
	}
	for i, cid := range []string{"criterion-alpha", "criterion-beta"} {
		c := contractValue.Criteria[i]
		if c.ID != cid || !c.Required || len(c.Checks) != 1 || c.Checks[0] != cfg.Verification.Commands[i].ID {
			t.Fatal("the original standard must contain exactly its independently selected check")
		}
	}
	_, hash, err := scope.resolve()
	if err != nil {
		t.Fatal(err)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: created.Revision, DefinitionRevision: saved.Revision, Digest: draft.Digest}
	ready, err := service.CheckTaskPlanReadiness(ctx, scope, created.ID, anchor)
	if err != nil || ready.Anchor != anchor || ready.ProjectedBaseline != nil || ready.IssueSourceDigest != "" {
		t.Fatalf("ordinary original plan readiness unavailable: %v", err)
	}
	req := ProjectVerificationSingleRequest{TaskID: created.ID, Anchor: anchor, LaunchID: "single-alpha", Program: program,
		FilePaths: []string{"alpha.txt", "beta.txt"}, LocalBase: base, CriterionID: "criterion-alpha", CheckID: "read-alpha"}
	beta := req
	beta.LaunchID, beta.CriterionID, beta.CheckID = "single-beta", "criterion-beta", "check-beta"
	f := localSingleE2EFixture{service: service, scope: scope, hash: hash, original: original, anchor: anchor, readiness: ready,
		alpha: req, beta: beta, source: projectPairE2ESnapshot(t, root)}
	projectPairE2EAssertOriginal(t, ctx, f.service, f.scope, f.original, f.source)
	f.originalState = f.protectedState(t)
	return f
}

// 原业务状态连同任务、模板制品及 Journal 逐文件核对；仅本功能专属领取库与制品目录允许新增。
func (f localSingleE2EFixture) protectedState(t *testing.T) map[string]string {
	t.Helper()
	snap := projectPairE2ESnapshot(t, f.scope.StateDir)
	store := filepath.Join(filepath.Dir(f.scope.databasePath(f.hash)), "project-verification-pair.db")
	artifact := projectVerificationPairArtifactRoot(f.scope, f.hash)
	storeRel, err := filepath.Rel(f.scope.StateDir, store)
	if err != nil {
		t.Fatal(err)
	}
	artRel, err := filepath.Rel(f.scope.StateDir, artifact)
	if err != nil {
		t.Fatal(err)
	}
	for name := range snap {
		if name == storeRel || name == storeRel+"-wal" || name == storeRel+"-shm" || name == storeRel+"-journal" ||
			name == artRel || strings.HasPrefix(name, artRel+string(os.PathSeparator)) {
			delete(snap, name)
		}
	}
	return snap
}

func (f localSingleE2EFixture) assertOriginal(t *testing.T, ctx context.Context) {
	t.Helper()
	projectPairE2EAssertOriginal(t, ctx, f.service, f.scope, f.original, f.source)
	ready, err := f.service.CheckTaskPlanReadiness(ctx, f.scope, f.original.ID, f.anchor)
	if err != nil || !reflect.DeepEqual(ready, f.readiness) {
		t.Fatalf("ordinary original plan changed: %v", err)
	}
	if !reflect.DeepEqual(f.originalState, f.protectedState(t)) {
		t.Fatal("original Task, plan, Workflow, Run or other protected state bytes changed")
	}
}

func (f localSingleE2EFixture) preview(t *testing.T, ctx context.Context, req ProjectVerificationSingleRequest) ProjectVerificationSinglePreview {
	t.Helper()
	p, err := f.service.PreviewWorkflowProjectVerificationSingle(ctx, f.scope, req)
	if err != nil {
		t.Fatalf("single preview: %v", err)
	}
	plan := p.Plan
	if p.Version != workflow.ProjectVerificationSingleVersionV1 || plan.Version != workflow.ProjectVerificationSingleVersionV1 ||
		plan.Mode != workflow.ProjectVerificationSingleModeV1 || plan.MaxCommands != 1 ||
		!p.ReviewOnly || p.PlanDigest == "" || p.ReviewDigest == "" || p.SlotDigest == "" ||
		p.Anchor != req.Anchor || plan.LaunchID != req.LaunchID || plan.TaskID != string(req.TaskID) ||
		plan.TaskRevision != req.Anchor.TaskRevision || plan.WorkspaceHash != f.hash ||
		plan.CriterionID != req.CriterionID || plan.Command.ID != req.CheckID ||
		plan.Program != req.Program || plan.Baseline.ConfigFingerprint != f.scope.Config.Fingerprint() ||
		plan.Baseline.Base != req.LocalBase || plan.ReadScope != workflow.ProjectVerificationPairReadScopeV1 ||
		plan.Baseline.Files != 2 || len(plan.Files) != 2 ||
		plan.Files[0].Path != "alpha.txt" || plan.Files[1].Path != "beta.txt" ||
		plan.Files[0].SHA256 != projectPairE2EDigest([]byte(projectPairAlpha)) ||
		plan.Files[1].SHA256 != projectPairE2EDigest([]byte(projectPairBeta)) ||
		p.Approval.CommandID != req.CheckID || p.Approval.Effect != "ask" ||
		p.Approval.RuleID != "verification_process_execution" || p.Approval.Fingerprint == "" {
		t.Fatal("single preview must freeze only the exact selected criterion/check with full original baseline, config and its own Ask")
	}
	args, err := workflow.ProjectVerificationPairCommandArgumentsV1(plan.Command)
	wantArgv := []string{"/bin/cat", "alpha.txt"}
	if req.CheckID == "check-beta" {
		wantArgv = []string{"/bin/grep", "-F", "fixture-no-match", "beta.txt"}
	}
	if err != nil || !reflect.DeepEqual(args.Argv, wantArgv) || args.CWD != "." ||
		args.TimeoutMS != 15000 || args.MaxOutputBytes != 4096 || len(args.Env) != 0 || len(args.EnvRefs) != 0 {
		t.Fatal("frozen command must match the one original configured argv/cwd/limits without environment or credentials")
	}
	return p
}

func singleE2EApproval(p ProjectVerificationSinglePreview) ProjectVerificationSingleApproval {
	return ProjectVerificationSingleApproval{ReviewDigest: p.ReviewDigest, PlanDigest: p.PlanDigest, Fingerprint: p.Approval.Fingerprint}
}

func singleE2ELocator(p ProjectVerificationSinglePreview) ProjectVerificationSingleReviewRequest {
	return ProjectVerificationSingleReviewRequest{LaunchID: p.Plan.LaunchID, ExpectedPlanDigest: p.PlanDigest, CriterionID: p.Plan.CriterionID, CheckID: p.Plan.Command.ID}
}

func (f localSingleE2EFixture) assertNoClaim(t *testing.T, ctx context.Context, p ProjectVerificationSinglePreview) {
	t.Helper()
	r, err := (Service{}).ReviewWorkflowProjectVerificationSingle(ctx, f.scope, singleE2ELocator(p))
	if err == nil || r.CheckPassed || r.AcceptanceGranted || r.TaskCompletionAuthorized || r.ExecutionAuthority || r.MemoryWriteAuthorized {
		t.Fatalf("missing original check cannot yield evidence: %v", err)
	}
}

// Status is only a cold observation, independently of current readiness and any new authority.
func (f localSingleE2EFixture) assertStatus(t *testing.T, ctx context.Context, p ProjectVerificationSinglePreview, run *ProjectVerificationSingleRun, indexObserved bool) {
	t.Helper()
	before := projectPairE2ESnapshot(t, f.scope.StateDir)
	v, err := (Service{}).InspectWorkflowProjectVerificationSingleStatus(ctx, f.scope, singleE2ELocator(p))
	if err != nil || v.Version != p.Version || v.LaunchID != p.Plan.LaunchID || v.ExpectedPlanDigest != p.PlanDigest ||
		v.CriterionID != p.Plan.CriterionID || v.CheckID != p.Plan.Command.ID || v.WorkspaceHash != p.Plan.WorkspaceHash ||
		v.StateScopeHash != p.Plan.StateScopeHash || !v.ObservationComplete || v.IndexObserved != indexObserved ||
		!v.ReadOnly || !v.HistoricalOnly || v.CurrentTaskVerified || v.CurrentWorkspaceVerified ||
		v.HostLiveness != "not_observed" || v.ContainerLiveness != "not_observed" ||
		v.DispatchAuthorized || v.RecoveryAuthorized || v.AcceptanceGranted || v.TaskCompletionAuthorized || v.MemoryWriteAuthorized {
		t.Fatalf("cold exact status must only observe history and never grant authority: %v", err)
	}
	if run == nil {
		if v.Status != "not_observed" || v.ClaimDigest != "" || v.ClaimRef != nil || v.Terminal != nil {
			t.Fatal("unclaimed exact selection acquired invented evidence")
		}
	} else if v.Status != "results_recorded" || v.ClaimDigest != run.ClaimDigest ||
		v.ClaimRef == nil || *v.ClaimRef != run.ClaimRef || !reflect.DeepEqual(v.Terminal, run.Terminal) {
		t.Fatal("cold historical status did not retain the original actual terminal")
	}
	if !reflect.DeepEqual(before, projectPairE2ESnapshot(t, f.scope.StateDir)) {
		t.Fatal("cold status changed original state or receipt evidence")
	}
}

func (f localSingleE2EFixture) assertRows(t *testing.T, ctx context.Context, expected ...string) {
	t.Helper()
	store, err := openProjectVerificationPairStore(ctx, f.scope, f.hash, true)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(expected) {
		t.Fatalf("unexpected physical reservation/result count: got %d want %d", len(rows), len(expected))
	}
	for _, key := range expected {
		if _, ok := rows[key]; !ok {
			t.Fatalf("missing exact row %s", key)
		}
	}
}

func (f localSingleE2EFixture) assertRejected(t *testing.T, ctx context.Context, req ProjectVerificationSingleRequest, approval ProjectVerificationSingleApproval, scope TaskScope) {
	t.Helper()
	before := projectPairE2ESnapshot(t, f.scope.StateDir)
	r, err := f.service.RunWorkflowProjectVerificationSingle(ctx, scope, req, approval)
	if err == nil || r.Claim.LaunchID != "" || r.ClaimDigest != "" || r.ClaimRef.SHA256 != "" || r.Terminal != nil {
		t.Fatalf("rejected/stale selection crossed original claim gate: %v", err)
	}
	if !reflect.DeepEqual(before, projectPairE2ESnapshot(t, f.scope.StateDir)) {
		t.Fatal("rejected/stale selection changed persisted state or artifacts")
	}
}

func (f localSingleE2EFixture) assertKnown(t *testing.T, ctx context.Context, p ProjectVerificationSinglePreview, run ProjectVerificationSingleRun, output string, wantExit int) string {
	t.Helper()
	end := run.Terminal
	status, outcome := "check_passed", "completed"
	if wantExit != 0 {
		status, outcome = "check_failed", "failed"
	}
	if end == nil || !end.CleanupConfirmed || end.State != "results_recorded" || end.Outcome != status ||
		end.LaunchID != p.Plan.LaunchID || end.CriterionID != p.Plan.CriterionID || end.CheckID != p.Plan.Command.ID ||
		end.SlotDigest != p.SlotDigest || end.PlanDigest != p.PlanDigest || end.ClaimDigest != run.ClaimDigest ||
		end.Mode != p.Plan.Mode || run.Claim.Mode != p.Plan.Mode || end.ClaimRef != run.ClaimRef ||
		end.WorkspaceHash != p.Plan.WorkspaceHash || end.StateScopeHash != p.Plan.StateScopeHash ||
		run.Claim.WorkspaceHash != p.Plan.WorkspaceHash || run.Claim.StateScopeHash != p.Plan.StateScopeHash ||
		run.Claim.ReviewDigest != p.ReviewDigest || run.Claim.AcceptanceDigest != p.Plan.AcceptanceDigest ||
		run.Claim.Anchor != p.Anchor || run.Claim.Definition != p.Definition || run.Claim.Approval != p.Approval ||
		run.Claim.LaunchID != p.Plan.LaunchID || run.Claim.TaskID != p.Plan.TaskID || run.Claim.TaskRevision != p.Plan.TaskRevision ||
		run.Claim.CheckID != p.Plan.Command.ID || run.Claim.CriterionID != p.Plan.CriterionID || run.Claim.SlotDigest != p.SlotDigest {
		t.Fatal("must retain exact original selected checkout and actual singular settlement")
	}
	raw, err := readProjectVerificationPairArtifact(f.scope, f.hash, run.Claim.PlanRef, projectVerificationPairArtifactLimit)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := workflow.DecodeProjectVerificationSinglePlanV1(raw)
	if err != nil || !reflect.DeepEqual(frozen, p.Plan) {
		t.Fatalf("original selected plan lost in physical claim: %v", err)
	}
	raw, err = readProjectVerificationPairArtifact(f.scope, f.hash, end.ResultRef, projectVerificationPairArtifactLimit)
	if err != nil {
		t.Fatal(err)
	}
	var result ProjectVerificationSingleCommandResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	r := result.Receipt
	if result.LaunchID != p.Plan.LaunchID || result.PlanDigest != p.PlanDigest || result.ClaimDigest != run.ClaimDigest ||
		result.Version != p.Plan.Version || result.Mode != p.Plan.Mode || result.WorkspaceHash != p.Plan.WorkspaceHash ||
		result.StateScopeHash != p.Plan.StateScopeHash || result.CriterionID != p.Plan.CriterionID || result.SlotDigest != p.SlotDigest ||
		result.CommandID != p.Plan.Command.ID || result.CommandIndex != 0 || result.ApprovalFingerprint != p.Approval.Fingerprint ||
		r.ID != result.CommandID || r.CommandIndex != 0 || r.ArgumentsSHA256 != projectPairE2EDigest(p.Plan.Command.Arguments) ||
		r.Outcome != outcome || r.ExitCode != wantExit || r.ContainerID == "" || !r.Started || !r.Terminal ||
		!r.ContainerRemoved || !r.RuntimeVerified || !r.MountVerified || r.OutputCapped ||
		r.ImageID != p.Plan.Program.ImageID || r.DaemonID != p.Plan.Program.DockerDaemonID ||
		r.BeforeObservation != p.Plan.Baseline.Observation || r.AfterObservation != r.BeforeObservation ||
		r.OutputSHA256 != projectPairE2EDigest([]byte(output)) || r.OutputBytes != int64(len(output)) {
		t.Fatalf("actual singular command receipt failed independent oracle: exit=%d outcome=%s", r.ExitCode, r.Outcome)
	}
	body, err := readProjectVerificationPairArtifact(f.scope, f.hash, result.OutputRef, projectVerificationPairArtifactLimit)
	if err != nil || string(body) != output || result.OutputRef.SHA256 != r.OutputSHA256 || result.OutputRef.Bytes != r.OutputBytes {
		t.Fatalf("actual output mismatch: %v", err)
	}
	before := projectPairE2ESnapshot(t, f.scope.StateDir)
	review, err := (Service{}).ReviewWorkflowProjectVerificationSingle(ctx, f.scope, singleE2ELocator(p))
	if err != nil || review.Status != status || review.CheckPassed != (wantExit == 0) || !review.ReviewOnly ||
		review.AcceptanceGranted || review.ExecutionAuthority || review.TaskCompletionAuthorized || review.MemoryWriteAuthorized ||
		review.TaskID != p.Plan.TaskID || review.TaskRevision != p.Plan.TaskRevision || review.PlanDigest != p.PlanDigest ||
		review.ClaimDigest != run.ClaimDigest || review.CriterionID != p.Plan.CriterionID || review.CheckID != p.Plan.Command.ID {
		t.Fatalf("cold original single check review overclaimed or lost identity: %v", err)
	}
	check := review.Check
	if check.CommandID != result.CommandID || check.CommandIndex != 0 || check.ContainerID != r.ContainerID ||
		check.Outcome != r.Outcome || check.ExitCode != wantExit || check.ResultRef != end.ResultRef ||
		check.OutputRef != result.OutputRef || check.OutputSHA256 != r.OutputSHA256 || check.OutputBytes != r.OutputBytes {
		t.Fatal("cold proof does not match the single actual result")
	}
	if !reflect.DeepEqual(before, projectPairE2ESnapshot(t, f.scope.StateDir)) {
		t.Fatal("cold review changed original state or receipt evidence")
	}
	t.Logf("actual selected %s/%s settled %s, container %s, exit=%d, claim %s", p.Plan.CriterionID, p.Plan.Command.ID, status, r.ContainerID, wantExit, run.ClaimDigest)
	f.assertStatus(t, ctx, p, &run, true)
	f.assertOriginal(t, ctx)
	return r.ContainerID
}

func TestWorkflowLocalProjectVerificationSingleRealOfflineE2E(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	program := projectPairE2EProgram(t, ctx)
	f := newLocalSingleE2EFixture(t, ctx, program)

	// 旧双检查合同拒绝两条单检查标准，不能把同一个单检查伪装组合通过。
	for _, req := range []ProjectVerificationSingleRequest{f.alpha, f.beta} {
		legacy := ProjectVerificationPairRequest{TaskID: req.TaskID, Anchor: req.Anchor, LaunchID: req.LaunchID, Program: req.Program,
			FilePaths: req.FilePaths, CriterionID: req.CriterionID, LocalBase: req.LocalBase}
		if _, err := f.service.PreviewWorkflowProjectVerificationPair(ctx, f.scope, legacy); err == nil {
			t.Fatalf("legacy pair accepted singleton criterion %s", req.CriterionID)
		}
	}

	alpha, beta := f.preview(t, ctx, f.alpha), f.preview(t, ctx, f.beta)
	if alpha.SlotDigest == beta.SlotDigest || alpha.PlanDigest == beta.PlanDigest || alpha.Approval.Fingerprint == beta.Approval.Fingerprint {
		t.Fatal("independent exact selection requires distinct slot, plan and Ask")
	}
	f.assertNoClaim(t, ctx, alpha)
	f.assertNoClaim(t, ctx, beta)
	f.assertStatus(t, ctx, alpha, nil, false)
	f.assertStatus(t, ctx, beta, nil, false)
	for _, path := range []string{filepath.Join(filepath.Dir(f.scope.databasePath(f.hash)), "project-verification-pair.db"), projectVerificationPairArtifactRoot(f.scope, f.hash)} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("preview fabricated execution state %s: %v", filepath.Base(path), err)
		}
	}

	// 所有这些错误均在领取之前拒绝，无任何原状态或制品改变。
	for _, tc := range []struct {
		name   string
		change func(*ProjectVerificationSingleRequest)
	}{
		{"unknown-check", func(r *ProjectVerificationSingleRequest) { r.CheckID = "absent" }},
		{"other-check", func(r *ProjectVerificationSingleRequest) { r.CheckID = f.beta.CheckID }},
		{"other-criterion", func(r *ProjectVerificationSingleRequest) { r.CriterionID = f.beta.CriterionID }},
		{"unknown-criterion", func(r *ProjectVerificationSingleRequest) { r.CriterionID = "absent" }},
		{"stale-task", func(r *ProjectVerificationSingleRequest) { r.Anchor.TaskRevision++ }},
		{"stale-plan", func(r *ProjectVerificationSingleRequest) { r.Anchor.DefinitionRevision++ }},
		{"unknown-base", func(r *ProjectVerificationSingleRequest) { r.LocalBase = strings.Repeat("a", 40) }},
		{"missing-base", func(r *ProjectVerificationSingleRequest) { r.LocalBase = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := f.alpha
			tc.change(&bad)
			if _, err := f.service.PreviewWorkflowProjectVerificationSingle(ctx, f.scope, bad); err == nil {
				t.Fatal("invalid selection unexpectedly previewed")
			}
			f.assertRejected(t, ctx, bad, singleE2EApproval(alpha), f.scope)
		})
	}
	changed := f.scope
	changed.Config.Budget.MaxTurns++
	f.assertRejected(t, ctx, f.alpha, singleE2EApproval(alpha), changed)
	f.assertRejected(t, ctx, f.beta, singleE2EApproval(alpha), f.scope)
	f.assertOriginal(t, ctx)

	runA, err := f.service.RunWorkflowProjectVerificationSingle(ctx, f.scope, f.alpha, singleE2EApproval(alpha))
	if err != nil {
		t.Fatalf("actual alpha container did not settle, not a pass: %v", err)
	}
	containerA := f.assertKnown(t, ctx, alpha, runA, projectPairAlpha, 0)
	f.assertRows(t, ctx, "start:single-alpha", "result:single-alpha")
	f.assertNoClaim(t, ctx, beta)
	f.assertStatus(t, ctx, beta, nil, true)

	// 相同原领取不能重放。换名称重新审阅仍是相同原标准槽，不得再次执行。
	f.assertRejected(t, ctx, f.alpha, singleE2EApproval(alpha), f.scope)
	renamed := f.alpha
	renamed.LaunchID = "single-alpha-other-launch"
	renamePreview, err := f.service.PreviewWorkflowProjectVerificationSingle(ctx, f.scope, renamed)
	if err == nil {
		if renamePreview.SlotDigest != alpha.SlotDigest || renamePreview.PlanDigest == alpha.PlanDigest {
			t.Fatal("a different launch name must not change original semantic slot")
		}
		f.assertRejected(t, ctx, renamed, singleE2EApproval(renamePreview), f.scope)
	} else {
		// 更早拒绝也是保守的；不能通过复用原批准绕过。
		f.assertRejected(t, ctx, renamed, singleE2EApproval(alpha), f.scope)
	}
	f.assertRows(t, ctx, "start:single-alpha", "result:single-alpha")

	// B 仍需独立准确选择；A 的批准不授权 B。B 的真实 grep 非零退出只留下 RED。
	f.assertRejected(t, ctx, f.beta, singleE2EApproval(alpha), f.scope)
	betaAfter := f.preview(t, ctx, f.beta)
	if !reflect.DeepEqual(beta, betaAfter) {
		t.Fatal("independent beta review changed although original plan and source did not")
	}
	runB, err := f.service.RunWorkflowProjectVerificationSingle(ctx, f.scope, f.beta, singleE2EApproval(betaAfter))
	if err != nil {
		t.Fatalf("actual beta container did not settle as known RED: %v", err)
	}
	containerB := f.assertKnown(t, ctx, betaAfter, runB, "", 1)
	if containerB == containerA {
		t.Fatal("independent selections share one actual container identity")
	}
	f.assertRows(t, ctx, "start:single-alpha", "result:single-alpha", "start:single-beta", "result:single-beta")
	f.assertRejected(t, ctx, f.beta, singleE2EApproval(betaAfter), f.scope)
	renamedBeta := f.beta
	renamedBeta.LaunchID = "single-beta-other-launch"
	if p, err := f.service.PreviewWorkflowProjectVerificationSingle(ctx, f.scope, renamedBeta); err == nil {
		if p.SlotDigest != betaAfter.SlotDigest {
			t.Fatal("known RED semantic slot changed by rename")
		}
		f.assertRejected(t, ctx, renamedBeta, singleE2EApproval(p), f.scope)
	} else {
		f.assertRejected(t, ctx, renamedBeta, singleE2EApproval(betaAfter), f.scope)
	}
	// 另一真实终态不覆写原 A，且错误选择不能把 B 的失败投影成 A 的通过。
	f.assertKnown(t, ctx, alpha, runA, projectPairAlpha, 0)
	loc := singleE2ELocator(betaAfter)
	loc.CriterionID, loc.CheckID = f.alpha.CriterionID, f.alpha.CheckID
	r, err := (Service{}).ReviewWorkflowProjectVerificationSingle(ctx, f.scope, loc)
	if err == nil || r.CheckPassed || r.AcceptanceGranted {
		t.Fatal("mismatched original criterion/check yielded review")
	}
	beforeStatus := projectPairE2ESnapshot(t, f.scope.StateDir)
	v, err := (Service{}).InspectWorkflowProjectVerificationSingleStatus(ctx, f.scope, loc)
	if err == nil || v.Status != "unavailable" || v.ObservationComplete || v.ClaimRef != nil ||
		v.Terminal != nil || v.DispatchAuthorized || v.RecoveryAuthorized || v.AcceptanceGranted {
		t.Fatal("mismatched original criterion/check yielded usable cold status")
	}
	if !reflect.DeepEqual(beforeStatus, projectPairE2ESnapshot(t, f.scope.StateDir)) {
		t.Fatal("invalid historical lookup changed state")
	}
	f.assertRows(t, ctx, "start:single-alpha", "result:single-alpha", "start:single-beta", "result:single-beta")
	f.assertOriginal(t, ctx)
	t.Log("two original required singleton criteria, separately settled pass and RED; no Task/Workflow acceptance, replay or provider")

	t.Run("legacy-ordinary-pair-preview-still-valid", func(t *testing.T) {
		legacy := newLocalPairE2EFixture(t, ctx, program, false)
		_ = legacy.preview(t, ctx, legacy.request)
		legacy.assertNoClaimStore(t)
		legacy.assertOriginal(t, ctx)
	})
}
