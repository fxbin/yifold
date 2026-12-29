package app

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestB164StageBudgetReviewedPersistence(t *testing.T) {
	svc, scope, row := taskWorkerProfileFixtureB115(t, true)
	ctx := t.Context()
	profile := WorkerCapabilityProfileFileEditOnly
	old, e := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, row.ID, 0, 5, profile, 60)
	if e != nil {
		t.Fatal(e)
	}
	oldBody, e := json.Marshal(old)
	if e != nil || strings.Contains(string(oldBody), "stage_model_budgets") {
		t.Fatal("old omitted bytes changed", e)
	}
	partition := TaskStageModelBudgetsV1{Worker: 3, Review: 2}
	reviewed, e := svc.PreviewTaskPlanWithStageModelBudgets(ctx, scope, row.ID, 0, 5, profile, 60, partition)
	if e != nil || reviewed.Digest == old.Digest || reviewed.Definition.StageModelBudgets == nil || *reviewed.Definition.StageModelBudgets != partition {
		t.Fatal("exact reviewed partition unavailable", e)
	}
	for _, x := range []TaskStageModelBudgetsV1{{Worker: 2, Review: 3}, {Worker: 4, Review: 1}} {
		if _, e = svc.SaveTaskPlanWithStageModelBudgets(ctx, scope, row.ID, row.Revision, 0, reviewed.Digest, 5, profile, 60, x); !errors.Is(e, ErrTaskConflict) {
			t.Fatal("changed partition accepted", e)
		}
	}
	if _, e = svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, row.ID, row.Revision, 0, reviewed.Digest, 5, profile, 60); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("dropped partition accepted", e)
	}
	if _, e = svc.SaveTaskPlanWithStageModelBudgets(ctx, scope, row.ID, row.Revision, 0, old.Digest, 5, profile, 60, partition); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("old digest accepted", e)
	}
	if _, e = svc.ReadWorkflowDefinition(ctx, WorkflowScope(scope), reviewed.Definition.ID, 0); !errors.Is(e, ErrWorkflowDefinitionNotFound) {
		t.Fatal("failed save created definition", e)
	}
	saved, e := svc.SaveTaskPlanWithStageModelBudgets(ctx, scope, row.ID, row.Revision, 0, reviewed.Digest, 5, profile, 60, partition)
	if e != nil || saved.StageModelBudgets == nil || *saved.StageModelBudgets != partition {
		t.Fatal("original exact save", e)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: row.Revision, DefinitionRevision: saved.Revision, Digest: reviewed.Digest}
	cold := Service{NewProvider: svc.NewProvider}
	ready, e := cold.CheckTaskPlanReadiness(ctx, scope, row.ID, anchor)
	if e != nil || ready.StageModelBudgets == nil || *ready.StageModelBudgets != partition || ready.ApprovalWaitSeconds != 60 || ready.MaxModelRequests != 5 {
		t.Fatal("cold readiness drift", e)
	}
	view, e := cold.ReadSavedTaskPlanReview(ctx, scope, row.ID, row.Revision, saved.Revision)
	if e != nil || view.Plan.Digest != reviewed.Digest || view.Plan.Definition.StageModelBudgets == nil || *view.Plan.Definition.StageModelBudgets != partition || view.Ready {
		t.Fatal("cold review drift or authority", e)
	}
	wrong := anchor
	wrong.Digest = old.Digest
	if _, e = cold.CheckTaskPlanReadiness(ctx, scope, row.ID, wrong); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("old anchor accepted", e)
	}
	if _, e = svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, row.ID, 1, 5, profile, 60); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("omitted current partition preview", e)
	}
	current, e := svc.GetTask(ctx, scope, row.ID)
	if e != nil {
		t.Fatal(e)
	}
	broad, e := proposeTaskPlanWithWorkerProfileAndApprovalWait(current, 1, 5, profile, 60)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, row.ID, row.Revision, 1, broad.Digest, 5, profile, 60); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("omitted current partition save", e)
	}
	next := TaskStageModelBudgetsV1{Worker: 4, Review: 1}
	proposal, e := svc.PreviewTaskPlanWithStageModelBudgets(ctx, scope, row.ID, 1, 5, profile, 60, next)
	if e != nil || proposal.Digest == reviewed.Digest {
		t.Fatal("explicit rereview", e)
	}
	nextSaved, e := svc.SaveTaskPlanWithStageModelBudgets(ctx, scope, row.ID, row.Revision, 1, proposal.Digest, 5, profile, 60, next)
	if e != nil || nextSaved.Revision != 2 || nextSaved.StageModelBudgets == nil || *nextSaved.StageModelBudgets != next {
		t.Fatal("explicit next review failed", e)
	}
}

func TestB164StageBudgetRejectsOutsideExactReviewedScope(t *testing.T) {
	svc, scope, row := taskWorkerProfileFixtureB115(t, true)
	profile := WorkerCapabilityProfileFileEditOnly
	for _, tc := range []struct {
		name    string
		total   uint64
		profile string
		budgets TaskStageModelBudgetsV1
	}{
		{"zero worker", 5, profile, TaskStageModelBudgetsV1{Review: 5}},
		{"zero reviewer", 5, profile, TaskStageModelBudgetsV1{Worker: 5}},
		{"sum mismatch", 5, profile, TaskStageModelBudgetsV1{Worker: 2, Review: 2}},
		{"no profile", 5, "", TaskStageModelBudgetsV1{Worker: 3, Review: 2}},
		{"unknown profile", 5, "other", TaskStageModelBudgetsV1{Worker: 3, Review: 2}},
		{"unbounded", 0, profile, TaskStageModelBudgetsV1{Worker: 3, Review: 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, e := svc.PreviewTaskPlanWithStageModelBudgets(t.Context(), scope, row.ID, 0, tc.total, tc.profile, 0, tc.budgets); !errors.Is(e, ErrTaskTransition) {
				t.Fatal("invalid plan accepted", e)
			}
		})
	}
	view, e := svc.GetTask(t.Context(), scope, row.ID)
	if e != nil {
		t.Fatal(e)
	}
	b := TaskStageModelBudgetsV1{Worker: 3, Review: 2}
	if _, e = observeTaskPlanWithStageModelBudgets(t.Context(), scope, view, 0, 5, strings.Repeat("a", 40), profile, 0, &b); !errors.Is(e, ErrTaskTransition) {
		t.Fatal("projected scope accepted", e)
	}
	svc2, scope2, row2 := taskWorkerProfileFixtureB115(t, false)
	if _, e = svc2.PreviewTaskPlanWithStageModelBudgets(t.Context(), scope2, row2.ID, 0, 5, profile, 0, b); e == nil {
		t.Fatal("unstructured plan accepted")
	}
}
