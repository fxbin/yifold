package app

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

func TestTaskPlanApprovalWaitB117ExactPersistence(t *testing.T) {
	svc, scope, task := taskWorkerProfileFixtureB115(t, true)
	ctx, profile := t.Context(), WorkerCapabilityProfileFileEditOnly
	legacy, err := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, task.ID, 0, 4, profile)
	if err != nil {
		t.Fatal(err)
	}
	legacyBytes, err := json.Marshal(legacy)
	if err != nil || strings.Contains(string(legacyBytes), "approval_wait_seconds") {
		t.Fatal("legacy plan bytes contain wait", err)
	}
	zero, err := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, 0, 4, profile, 0)
	if err != nil {
		t.Fatal(err)
	}
	zeroBytes, err := json.Marshal(zero)
	if err != nil || string(zeroBytes) != string(legacyBytes) {
		t.Fatal("historical zero changed bytes", err)
	}
	wait, err := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, 0, 4, profile, 7200)
	if err != nil || wait.Definition.ApprovalWaitSeconds != 7200 || wait.Digest == legacy.Digest {
		t.Fatal(wait, err)
	}
	for _, x := range []struct {
		name    string
		seconds uint64
		digest  string
	}{
		{"omitted", 0, wait.Digest},
		{"changed", 7201, wait.Digest},
		{"legacy-digest", 7200, legacy.Digest},
	} {
		t.Run(x.name, func(t *testing.T) {
			if _, e := svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, task.Revision, 0, x.digest, 4, profile, x.seconds); !errors.Is(e, ErrTaskConflict) {
				t.Fatal("accepted mismatch", e)
			}
		})
	}
	if _, e := svc.ReadWorkflowDefinition(ctx, WorkflowScope(scope), wait.Definition.ID, 0); !errors.Is(e, ErrWorkflowDefinitionNotFound) {
		t.Fatal("failed save created plan", e)
	}
	saved, err := svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, task.Revision, 0, wait.Digest, 4, profile, 7200)
	if err != nil || saved.ApprovalWaitSeconds != 7200 {
		t.Fatal(saved, err)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: saved.Revision, Digest: wait.Digest}
	cold := Service{NewProvider: svc.NewProvider}
	ready, err := cold.CheckTaskPlanReadiness(ctx, scope, task.ID, anchor)
	if err != nil || ready.ApprovalWaitSeconds != 7200 || ready.WorkerCapabilityProfile != profile || ready.MaxModelRequests != 4 {
		t.Fatal(ready, err)
	}
	readyBytes, err := json.Marshal(ready)
	if err != nil || !strings.Contains(string(readyBytes), "\"approval_wait_seconds\":7200") {
		t.Fatal("wait missing from readiness", err)
	}
	reviewed, err := cold.ReadSavedTaskPlanReview(ctx, scope, task.ID, task.Revision, 1)
	if err != nil || reviewed.Plan.Digest != wait.Digest || reviewed.Plan.Definition.ApprovalWaitSeconds != 7200 || reviewed.Ready {
		t.Fatal(reviewed, err)
	}
	wrong := anchor
	wrong.Digest = legacy.Digest
	if _, err := cold.CheckTaskPlanReadiness(ctx, scope, task.ID, wrong); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("legacy anchor accepted", err)
	}
	if _, err := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, task.ID, 1, 4, profile); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("legacy preview dropped wait", err)
	}
	current, err := svc.GetTask(ctx, scope, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 绕过公开预览，仅构造攻击性旧摘要来检验保存拒绝。
	broad, err := proposeTaskPlanWithWorkerProfile(current, 1, 4, profile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, task.ID, task.Revision, 1, broad.Digest, 4, profile); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("legacy save dropped wait", err)
	}
	if _, err := svc.SaveTaskPlanReview(ctx, scope, task.ID, task.Revision, 1, broad.Digest, &TaskPlanBudgetSelection{Mode: TaskPlanBudgetPreserve, ExpectedDefinitionRevision: 1, PriorMaxModelRequests: 4, ProposedMaxModelRequests: 4}); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("Studio save dropped wait", err)
	}
	if _, err := svc.PreviewTaskPlanRevisionReview(ctx, scope, task.ID, task.Revision, nil); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("Studio preview dropped wait", err)
	}
	next, err := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, 1, 4, profile, MaxApprovalWaitSeconds)
	if err != nil || next.Definition.ApprovalWaitSeconds != 86400 {
		t.Fatal(next, err)
	}
	if _, err := svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, task.Revision, 1, next.Digest, 4, profile, 7200); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("mismatched next wait accepted", err)
	}
	latest, err := cold.ReadWorkflowDefinition(ctx, WorkflowScope(scope), saved.ID, 0)
	if err != nil || latest.Revision != 1 || latest.ApprovalWaitSeconds != 7200 {
		t.Fatal(latest, err)
	}
	nextSaved, err := svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, task.Revision, 1, next.Digest, 4, profile, MaxApprovalWaitSeconds)
	if err != nil || nextSaved.ApprovalWaitSeconds != 86400 || nextSaved.Revision != 2 {
		t.Fatal(nextSaved, err)
	}
	if _, err := cold.CheckTaskPlanReadiness(ctx, scope, task.ID, anchor); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("old revision accepted", err)
	}
	anchor = TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: 2, Digest: next.Digest}
	admission, err := cold.CheckSingleTaskPlanAdmission(ctx, scope, task.ID, anchor)
	if err != nil || admission.ApprovalWaitSeconds != 86400 || admission.ConfigFingerprint != scope.Config.Fingerprint() {
		t.Fatal(admission, err)
	}
	if _, err := cold.CheckReviewedTaskExecution(ctx, scope, task.ID, anchor); !errors.Is(err, ErrTaskTransition) {
		t.Fatal("generic admission accepted finite wait", err)
	}
	wrong = anchor
	wrong.Digest = wait.Digest
	if _, err := cold.PrepareReviewedTaskWorkflow(ctx, scope, task.ID, wrong, admission.ConfigFingerprint); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("wrong wait digest prepared", err)
	}
	prepared, err := cold.PrepareReviewedTaskWorkflow(ctx, scope, task.ID, anchor, admission.ConfigFingerprint)
	if err != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.WorkflowBinding.ReviewedPlanDigest != next.Digest || prepared.WorkflowBinding.DefinitionArtifact != admission.Definition.Artifact {
		t.Fatal(prepared, err)
	}
}

func TestTaskPlanApprovalWaitB117InvalidChoices(t *testing.T) {
	profile := workflow.CapabilityProfileFileEditOnly
	for _, x := range []struct {
		name, profile string
		count, wait   uint64
		structured    bool
	}{
		{"no-profile", "", 4, 1, true},
		{"unknown-profile", "arbitrary", 4, 1, true},
		{"unbounded", profile, 0, 1, true},
		{"unstructured", profile, 4, 1, false},
		{"over-max", profile, 4, 86401, true},
		{"overflow", profile, 4, ^uint64(0), true},
	} {
		t.Run(x.name, func(t *testing.T) {
			svc, scope, task := taskWorkerProfileFixtureB115(t, x.structured)
			if _, err := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(t.Context(), scope, task.ID, 0, x.count, x.profile, x.wait); err == nil {
				t.Fatal("invalid wait accepted")
			}
		})
	}
	svc, scope, task := taskWorkerProfileFixtureB115(t, true)
	one, err := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(t.Context(), scope, task.ID, 0, 4, profile, 1)
	if err != nil || one.Definition.ApprovalWaitSeconds != 1 {
		t.Fatal(one, err)
	}
	view, err := svc.GetTask(t.Context(), scope, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := observeTaskPlanWithWorkerProfileAndApprovalWait(t.Context(), scope, view, 0, 4, strings.Repeat("a", 40), profile, 1); !errors.Is(err, ErrTaskTransition) {
		t.Fatal("projected wait accepted", err)
	}
	view.Definition.IssueSource = &TaskIssueSource{}
	if _, err := proposeTaskPlanWithWorkerProfileAndApprovalWait(view, 0, 4, profile, 1); !errors.Is(err, ErrTaskTransition) {
		t.Fatal("issue wait accepted", err)
	}
}

// 已保存的旧定义仍保持零值合同；只有新显式审阅可追加 opted-in 修订。
func TestTaskPlanApprovalWaitB117LegacyRevisionUpgrade(t *testing.T) {
	svc, scope, task := taskWorkerProfileFixtureB115(t, true)
	ctx, profile := t.Context(), WorkerCapabilityProfileFileEditOnly
	plan, err := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, task.ID, 0, 4, profile)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, task.ID, task.Revision, 0, plan.Digest, 4, profile)
	if err != nil || saved.ApprovalWaitSeconds != 0 {
		t.Fatal(saved, err)
	}
	oldBytes, err := json.Marshal(saved)
	if err != nil || strings.Contains(string(oldBytes), "approval_wait_seconds") {
		t.Fatal("legacy definition changed", err)
	}
	oldAnchor := TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: 1, Digest: plan.Digest}
	ready, err := svc.CheckTaskPlanReadiness(ctx, scope, task.ID, oldAnchor)
	if err != nil || ready.ApprovalWaitSeconds != 0 {
		t.Fatal(ready, err)
	}
	readyBytes, err := json.Marshal(ready)
	if err != nil || strings.Contains(string(readyBytes), "approval_wait_seconds") {
		t.Fatal("legacy readiness changed", err)
	}
	next, err := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, 1, 4, profile, 1)
	if err != nil || next.Digest == plan.Digest {
		t.Fatal(next, err)
	}
	if _, err := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, task.ID, task.Revision, 1, next.Digest, 4, profile); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("legacy save used explicit wait digest", err)
	}
	selected, err := svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, task.Revision, 1, next.Digest, 4, profile, 1)
	if err != nil || selected.Revision != 2 || selected.ApprovalWaitSeconds != 1 {
		t.Fatal(selected, err)
	}
	old, err := svc.ReadWorkflowDefinition(ctx, WorkflowScope(scope), saved.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	preserved, err := json.Marshal(old)
	if err != nil || string(oldBytes) != string(preserved) {
		t.Fatal("old artifact rewritten", err)
	}
}
