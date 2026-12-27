// [INPUT]: 已准备普通限额任务与隔离本机单一手动技能。
// [OUTPUT]: 真实只读审阅、漂移拒绝与已领取未挂接原实例不可普通续派。
// [POS]: App 选择绑定回归；不请求模型、不执行技能或外部命令。

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

func TestPreparedManualSkillReviewAndOriginalOrphan(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	f.cfg = withTestProvider(f.cfg)
	f.cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/true"}}}
	state := t.TempDir()
	scope := TaskScope{Workspace: f.workspace, StateDir: state, Config: f.cfg}
	current, err := f.svc.CreateTask(ctx, scope, TaskDefinition{Goal: "明确编写新候选；偶然引用 $fixture-skill 不构成选择。", Criteria: []contract.AcceptanceCriterion{{ID: "one", Statement: "满足固定检查", Checks: []string{"check"}, Required: true}}})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.svc.PreviewTaskPlanWithLimit(ctx, scope, current.ID, 0, 4)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := f.svc.SaveTaskPlanWithLimit(ctx, scope, current.ID, current.Revision, 0, plan.Digest, 4)
	if err != nil {
		t.Fatal(err)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: current.Revision, DefinitionRevision: saved.Revision, Digest: plan.Digest}
	prepared, err := f.svc.PrepareReviewedTaskWorkflow(ctx, scope, current.ID, anchor, f.cfg.Fingerprint())
	if err != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached {
		t.Fatalf("ordinary task not independently prepared: %+v %v", prepared, err)
	}
	options := PreparedTaskFirstStartOptions{Revision: prepared.Revision, WorkflowID: workflow.ID(prepared.WorkflowBinding.WorkflowID), DefinitionRevision: saved.Revision}
	initial := func() {
		t.Helper()
		latest, err := f.svc.GetTask(ctx, scope, current.ID)
		if err != nil || latest.Revision != prepared.Revision || latest.WorkflowBinding == nil || latest.WorkflowBinding.Attached || latest.Workflow != nil || latest.State != task.Active || f.calls != 0 {
			t.Fatalf("review or rejected confirmation changed original task: %+v %v", latest, err)
		}
	}
	if _, err := f.svc.ReviewPreparedTaskSkillStart(ctx, scope, current.ID, options, f.review.Name, f.review.PackageDigest); err == nil {
		t.Fatal("uninstalled candidate accepted")
	}
	if _, err := f.svc.InstallReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.source, f.review.PackageDigest); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ReviewPreparedTaskSkillStart(ctx, scope, current.ID, options, f.review.Name, f.review.PackageDigest); err == nil {
		t.Fatal("disabled candidate accepted")
	}
	if _, err := f.svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.review.Name, f.review.PackageDigest); err != nil {
		t.Fatal(err)
	}
	read := func() PreparedTaskSkillStartReview {
		t.Helper()
		actual, err := f.svc.ReviewPreparedTaskSkillStart(ctx, scope, current.ID, options, f.review.Name, f.review.PackageDigest)
		if err != nil || !actual.ReviewOnly || !contract.ValidEvidenceDigest(actual.ReviewDigest) || actual.TaskID != current.ID || actual.PreparedRevision != prepared.Revision || actual.WorkflowID != options.WorkflowID || actual.DefinitionRevision != saved.Revision || actual.ReviewedPlanDigest != plan.Digest || actual.ConfigFingerprint != f.cfg.Fingerprint() || actual.Name != f.review.Name || actual.PackageDigest != f.review.PackageDigest || actual.PackageFiles != 1 || actual.PackageBytes != f.review.PackageBytes || actual.MaxModelRequests != 4 || !contract.ValidEvidenceDigest(actual.SkillSHA256) || !contract.ValidEvidenceDigest(actual.ContentDigest) || !contract.ValidEvidenceDigest(actual.SourceDigest) {
			t.Fatalf("manual source review drift: %+v %v", actual, err)
		}
		return actual
	}
	review := read()
	if again := read(); again != review {
		t.Fatal("same exact untouched review changed")
	}
	initial()
	stale := options
	stale.Revision++
	if _, err := f.svc.ReviewPreparedTaskSkillStart(ctx, scope, current.ID, stale, f.review.Name, f.review.PackageDigest); err == nil {
		t.Fatal("stale task reviewed")
	}
	wrong := "sha256:" + strings.Repeat("1", 64)
	if _, err := f.svc.StartPreparedTaskWithReviewedSkill(ctx, scope, current.ID, options, f.review.Name, f.review.PackageDigest, wrong); err == nil {
		t.Fatal("wrong review digest started")
	}
	root := filepath.Join(f.home, ".agents", "skills", f.review.Name)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.StartPreparedTaskWithReviewedSkill(ctx, scope, current.ID, options, f.review.Name, f.review.PackageDigest, review.ReviewDigest); err == nil {
		t.Fatal("new lower same-name root accepted")
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	initial()
	// 在既有工作区锁内真实追加原已审创建，但测试模拟进程在 Task attach 前退出。
	var request manualSkillStartRequest
	if r, err := f.svc.reviewPreparedTaskSkillStart(ctx, scope, current.ID, options, f.review.Name, f.review.PackageDigest, &request); err != nil || r != review {
		t.Fatal("original review cannot be captured", err)
	}
	resolved, hash, err := scope.resolve()
	if err != nil {
		t.Fatal(err)
	}
	hold, err := acquireWorkspaceLock(resolved.StateDir, hash)
	if err != nil {
		t.Fatal(err)
	}
	err = ensureTaskWorkflowInstanceWithSelectedIntent(ctx, resolved, prepared.Task, nil, nil, &request.intent)
	if releaseErr := hold.Release(); err != nil || releaseErr != nil {
		t.Fatalf("original created notice failed: %v %v", err, releaseErr)
	}
	original, err := readTaskWorkflowSnapshot(ctx, resolved.StateDir, hash, prepared.Task)
	if err != nil || original.ManualSkillStartIntent == nil || *original.ManualSkillStartIntent != request.intent || original.LastSeq != 1 {
		t.Fatal("actual orphan original intent missing", err)
	}
	if _, err := f.svc.ContinueTaskWorkflow(ctx, scope, current.ID, nil); !errors.Is(err, ErrManualSkillFirstDispatchUnconfirmed) {
		t.Fatal("ordinary attachment reused orphan selection", err)
	}
	if _, err := f.svc.StartPreparedTaskWorkflow(ctx, scope, current.ID, options); !errors.Is(err, ErrManualSkillFirstDispatchUnconfirmed) {
		t.Fatal("ordinary first start reused orphan selection", err)
	}
	if _, err := f.svc.StartPreparedTaskWithReviewedSkill(ctx, scope, current.ID, options, f.review.Name, f.review.PackageDigest, review.ReviewDigest); err == nil {
		t.Fatal("explicit original review replay reclaimed orphan")
	}
	latest, err := f.svc.GetTask(ctx, scope, current.ID)
	if err != nil || latest.Revision != prepared.Revision || latest.WorkflowBinding == nil || latest.WorkflowBinding.Attached || f.calls != 0 {
		t.Fatal("rejected orphan changed original task or provider", err)
	}
	after, err := readTaskWorkflowSnapshot(ctx, resolved.StateDir, hash, latest.Task)
	if err != nil || after.LastSeq != original.LastSeq || after.ManualSkillStartIntent == nil || *after.ManualSkillStartIntent != *original.ManualSkillStartIntent {
		t.Fatal("orphan original creation changed", err)
	}
}
