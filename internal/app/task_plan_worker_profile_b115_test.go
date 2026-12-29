package app

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func taskWorkerProfileFixtureB115(t *testing.T, structured bool) (Service, TaskScope, Task) {
	t.Helper()
	cfg := config.Defaults()
	cfg.Provider.BaseURL = "https://offline-plan.example.invalid/v1"
	cfg.Provider.Model = "offline-plan-unused"
	cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
	cfg.Policy.EnvAllow = nil
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	scope := TaskScope{Workspace: t.TempDir(), StateDir: t.TempDir(), Config: cfg}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Error("plan/review/admission must not construct a Provider")
		return nil, errors.New("Provider forbidden")
	}}
	def := TaskDefinition{Goal: "Synthetic scoped file edit", Acceptance: []string{"explicit human acceptance"}}
	if structured {
		def.Acceptance = nil
		def.Criteria = []contract.AcceptanceCriterion{{ID: "criterion", Statement: "fixed verification", Required: true, Checks: []string{"check"}}}
	}
	created, err := service.CreateTask(t.Context(), scope, def)
	if err != nil {
		t.Fatal(err)
	}
	return service, scope, created
}

func TestTaskPlanWorkerProfileB115ExactPersistence(t *testing.T) {
	svc, scope, task := taskWorkerProfileFixtureB115(t, true)
	ctx := t.Context()
	profile := workflow.CapabilityProfileFileEditOnly
	ordinary, err := svc.PreviewTaskPlanWithLimit(ctx, scope, task.ID, 0, 4)
	if err != nil {
		t.Fatal(err)
	}
	oldBytes, err := json.Marshal(ordinary)
	if err != nil || strings.Contains(string(oldBytes), "capability_profile") {
		t.Fatal("old bytes changed", err)
	}
	viaExplicit, err := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, task.ID, 0, 4, "")
	if err != nil {
		t.Fatal(err)
	}
	explicitBytes, err := json.Marshal(viaExplicit)
	if err != nil || string(oldBytes) != string(explicitBytes) {
		t.Fatal("explicit empty profile differs from old plan", err)
	}
	restricted, err := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, task.ID, 0, 4, profile)
	if err != nil || restricted.Digest == ordinary.Digest || restricted.Definition.Nodes[0].CapabilityProfile != profile {
		t.Fatal(restricted, err)
	}
	for _, attempt := range []struct {
		name, p string
		digest  string
	}{
		{"omit", "", restricted.Digest},
		{"wrong-digest", profile, ordinary.Digest},
		{"unknown", "arbitrary", restricted.Digest},
	} {
		t.Run(attempt.name, func(t *testing.T) {
			if _, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, task.ID, task.Revision, 0, attempt.digest, 4, attempt.p); e == nil {
				t.Fatal("accepted mismatched plan")
			}
		})
	}
	if _, e := svc.ReadWorkflowDefinition(ctx, WorkflowScope(scope), restricted.Definition.ID, 0); !errors.Is(e, ErrWorkflowDefinitionNotFound) {
		t.Fatal("rejected save created definition", e)
	}
	saved, err := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, task.ID, task.Revision, 0, restricted.Digest, 4, profile)
	if err != nil || saved.Nodes[0].CapabilityProfile != profile {
		t.Fatal(saved, err)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: saved.Revision, Digest: restricted.Digest}
	cold := Service{NewProvider: svc.NewProvider}
	ready, err := cold.CheckTaskPlanReadiness(ctx, scope, task.ID, anchor)
	if err != nil || ready.WorkerCapabilityProfile != profile || ready.MaxModelRequests != 4 {
		t.Fatal(ready, err)
	}
	wrong := anchor
	wrong.Digest = ordinary.Digest
	if _, err := cold.CheckTaskPlanReadiness(ctx, scope, task.ID, wrong); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("old plan digest accepted", err)
	}
	reviewed, err := cold.ReadSavedTaskPlanReview(ctx, scope, task.ID, task.Revision, saved.Revision)
	if err != nil || reviewed.Plan.Digest != restricted.Digest || reviewed.Plan.Definition.Nodes[0].CapabilityProfile != profile || reviewed.Ready {
		t.Fatal(reviewed, err)
	}
	if _, err := svc.PreviewTaskPlanWithLimit(ctx, scope, task.ID, 1, 4); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("omission preview hid the frozen profile", err)
	}
	// 直接构造旧权限摘要只用于攻击性保存测试，不经过公开的预览护栏。
	current, err := svc.GetTask(ctx, scope, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	broad, err := proposeTaskPlanWithLimit(current, 1, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveTaskPlanWithLimit(ctx, scope, task.ID, task.Revision, 1, broad.Digest, 4); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("omitted profile downgraded", err)
	}
	if _, err := svc.SaveTaskPlanReview(ctx, scope, task.ID, task.Revision, 1, broad.Digest, &TaskPlanBudgetSelection{Mode: TaskPlanBudgetPreserve, ExpectedDefinitionRevision: 1, PriorMaxModelRequests: 4, ProposedMaxModelRequests: 4}); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("old Studio save downgraded", err)
	}
	if _, err := svc.PreviewTaskPlanRevisionReview(ctx, scope, task.ID, task.Revision, nil); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("old Studio preview hid profile", err)
	}
	if latest, err := cold.ReadWorkflowDefinition(ctx, WorkflowScope(scope), saved.ID, 0); err != nil || latest.Revision != 1 || latest.Nodes[0].CapabilityProfile != profile {
		t.Fatal(latest, err)
	}
	next, err := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, task.ID, 1, 5, profile)
	if err != nil {
		t.Fatal(err)
	}
	nextSaved, err := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, task.ID, task.Revision, 1, next.Digest, 5, profile)
	if err != nil || nextSaved.Revision != 2 || nextSaved.MaxModelRequests != 5 || nextSaved.Nodes[0].CapabilityProfile != profile {
		t.Fatal(nextSaved, err)
	}
	if _, err := cold.CheckTaskPlanReadiness(ctx, scope, task.ID, anchor); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("stale anchor accepted", err)
	}
	anchor = TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: 2, Digest: next.Digest}
	admission, err := cold.CheckSingleTaskPlanAdmission(ctx, scope, task.ID, anchor)
	if err != nil || admission.WorkerCapabilityProfile != profile || admission.ConfigFingerprint != scope.Config.Fingerprint() {
		t.Fatal(admission, err)
	}
	if _, err := cold.CheckReviewedTaskExecution(ctx, scope, task.ID, anchor); !errors.Is(err, ErrTaskTransition) {
		t.Fatal("limited profile admitted by generic/scheduled entry point", err)
	}
	if _, err := cold.PrepareReviewedTaskWorkflow(ctx, scope, task.ID, wrong, admission.ConfigFingerprint); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("stale/wrong digest prepared", err)
	}
	prepared, err := cold.PrepareReviewedTaskWorkflow(ctx, scope, task.ID, anchor, admission.ConfigFingerprint)
	if err != nil || prepared.WorkflowBinding == nil || prepared.WorkflowBinding.Attached || prepared.Workflow != nil || prepared.WorkflowBinding.ReviewedPlanDigest != next.Digest || prepared.WorkflowBinding.DefinitionArtifact != admission.Definition.Artifact {
		t.Fatal(prepared, err)
	}
	restored, err := cold.GetTask(ctx, scope, task.ID)
	if err != nil || restored.WorkflowBinding == nil || restored.WorkflowBinding.ReviewedPlanDigest != next.Digest || restored.Workflow != nil {
		t.Fatal(restored, err)
	}
}

func TestTaskPlanWorkerProfileB115InvalidChoices(t *testing.T) {
	for _, x := range []struct {
		name, profile string
		max           uint64
		structured    bool
	}{
		{"unbounded", workflow.CapabilityProfileFileEditOnly, 0, true},
		{"unstructured", workflow.CapabilityProfileFileEditOnly, 4, false},
		{"unknown", "everything", 4, true},
		{"leading-space", " " + workflow.CapabilityProfileFileEditOnly, 4, true},
	} {
		t.Run(x.name, func(t *testing.T) {
			svc, scope, task := taskWorkerProfileFixtureB115(t, x.structured)
			if _, err := svc.PreviewTaskPlanWithWorkerProfile(t.Context(), scope, task.ID, 0, x.max, x.profile); err == nil {
				t.Fatal("invalid profile preview accepted")
			}
		})
	}
	svc, scope, task := taskWorkerProfileFixtureB115(t, true)
	view, err := svc.GetTask(t.Context(), scope, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := observeTaskPlanWithWorkerProfile(t.Context(), scope, view, 0, 4, strings.Repeat("a", 40), workflow.CapabilityProfileFileEditOnly); !errors.Is(err, ErrTaskTransition) {
		t.Fatal("projected profile accepted", err)
	}
	view.Definition.IssueSource = &TaskIssueSource{}
	if _, err := proposeTaskPlanWithWorkerProfile(view, 0, 4, workflow.CapabilityProfileFileEditOnly); !errors.Is(err, ErrTaskTransition) {
		t.Fatal("Issue-bound profile accepted", err)
	}
}
