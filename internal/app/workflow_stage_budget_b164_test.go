package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type b164StageProvider struct {
	calls, finishAt     int
	review              bool
	patchFirst, unknown bool
	target              string
}

func (p *b164StageProvider) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	if p.unknown {
		return errors.New("synthetic transport unknown")
	}
	if p.patchFirst && p.calls == 1 {
		if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "synthetic-patch", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"created.txt","mode":"create","content":"synthetic created"}`)}}); e != nil {
			return e
		}
		return emitTestCompletion(emit)
	}
	if p.finishAt > 0 && p.calls == p.finishAt {
		value := "synthetic worker complete"
		if p.review {
			value = `{"findings":[]}`
		}
		if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: value}); e != nil {
			return e
		}
	} else {
		target := p.target
		if target == "" {
			target = "marker.txt"
		}
		args, _ := json.Marshal(map[string]string{"path": target})
		if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: fmt.Sprintf("synthetic-read-%d", p.calls), Name: "read_file", Arguments: args}}); e != nil {
			return e
		}
	}
	return emitTestCompletion(emit)
}

func b164ReadStarted(t *testing.T, scope TaskScope, runID domain.RunID) int {
	t.Helper()
	_, hash, e := scope.resolve()
	if e != nil {
		t.Fatal(e)
	}
	j, e := openReadOnlyJournalContext(t.Context(), scope.StateDir, hash)
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	events, e := j.Load(t.Context(), runID)
	if e != nil {
		t.Fatal(e)
	}
	n := 0
	for _, e := range events {
		if e.Type == domain.EventModelRequestStarted {
			n++
		}
	}
	return n
}

func TestB164NativeWorkflowStagePartition(t *testing.T) {
	for _, tc := range []struct {
		name                                                 string
		budgets                                              TaskStageModelBudgetsV1
		workerFinish, reviewFinish, workerCalls, reviewCalls int
		patchFirst, unknown                                  bool
	}{
		{"worker_noborrow", TaskStageModelBudgetsV1{Worker: 2, Review: 3}, 0, 0, 2, 0, false, false},
		{"both_exact_reserved", TaskStageModelBudgetsV1{Worker: 2, Review: 2}, 2, 2, 2, 2, true, false},
		{"cold_worker_exhausted", TaskStageModelBudgetsV1{Worker: 1, Review: 3}, 0, 0, 1, 0, true, false},
		{"unknown_no_refund", TaskStageModelBudgetsV1{Worker: 1, Review: 3}, 0, 0, 1, 0, false, true},
		{"review_noborrow", TaskStageModelBudgetsV1{Worker: 3, Review: 2}, 1, 0, 1, 2, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("YIFOLD_HOME", filepath.Join(home, "yifold"))
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
			ctx := t.Context()
			scope := TaskScope{Workspace: t.TempDir(), StateDir: t.TempDir(), Config: b115StageBase()}
			if e := os.WriteFile(filepath.Join(scope.Workspace, "marker.txt"), []byte("synthetic marker"), 0600); e != nil {
				t.Fatal(e)
			}
			worker := &b164StageProvider{finishAt: tc.workerFinish, patchFirst: tc.patchFirst, unknown: tc.unknown}
			reviewer := &b164StageProvider{finishAt: tc.reviewFinish, review: true}
			if tc.patchFirst {
				reviewer.target = "created.txt"
			}
			fresh := func() Service {
				return Service{NewProvider: func(c config.Config) (ports.Provider, error) {
					if c.Tools.FileEditOnly {
						return worker, nil
					}
					if c.Tools.VerificationFilesOnly {
						return reviewer, nil
					}
					return b115StageNoModelProvider{t: t}, nil
				}}
			}
			svc := fresh()
			row, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "Synthetic separate request cap", Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Statement: "marker read and local check verified", Required: true, Checks: []string{"local-proof"}}}})
			if e != nil {
				t.Fatal(e)
			}
			total, _ := tc.budgets.TotalModelRequests()
			plan, e := svc.PreviewTaskPlanWithStageModelBudgets(ctx, scope, row.ID, 0, total, WorkerCapabilityProfileFileEditOnly, 0, tc.budgets)
			if e != nil {
				t.Fatal(e)
			}
			saved, e := svc.SaveTaskPlanWithStageModelBudgets(ctx, scope, row.ID, row.Revision, 0, plan.Digest, total, WorkerCapabilityProfileFileEditOnly, 0, tc.budgets)
			if e != nil {
				t.Fatal(e)
			}
			anchor := TaskPlanReviewAnchor{TaskRevision: row.Revision, DefinitionRevision: saved.Revision, Digest: plan.Digest}
			admitted, e := svc.CheckSingleTaskPlanAdmission(ctx, scope, row.ID, anchor)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = svc.PrepareReviewedTaskWorkflow(ctx, scope, row.ID, anchor, admitted.ConfigFingerprint); e != nil {
				t.Fatal(e)
			}
			view, err := svc.ContinueTaskWorkflow(ctx, scope, row.ID, nil)
			if tc.patchFirst {
				var wait *ports.WaitingApprovalError
				if !errors.As(err, &wait) || worker.calls != 1 || view.Workflow == nil || view.Workflow.ResumeIndex != 0 || view.Workflow.PendingApproval == nil {
					t.Fatal("original Worker Ask unavailable", err)
				}
				if _, e := os.Stat(filepath.Join(scope.Workspace, "created.txt")); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("unapproved synthetic patch executed", e)
				}
				wf := view.Workflow
				ask := wf.PendingApproval
				_, err = fresh().ApproveStep(ctx, WorkflowDecisionOptions{Scope: WorkflowScope(scope), WorkflowID: workflow.ID(wf.WorkflowID), Sequence: wf.Sequence, StepID: taskWorkerStepID, RunID: ask.RunID, OperationID: ask.OperationID, Fingerprint: ask.Fingerprint, Reason: "explicit synthetic fixture edit"})
				view, e = fresh().GetTask(ctx, scope, row.ID)
				if e != nil {
					t.Fatal(e)
				}
				if raw, e := os.ReadFile(filepath.Join(scope.Workspace, "created.txt")); e != nil || string(raw) != "synthetic created" {
					t.Fatal("exact synthetic patch not observed", e)
				}
			}
			if worker.calls != tc.workerCalls {
				t.Fatalf("actual Worker sends %d wanted %d, err=%v", worker.calls, tc.workerCalls, err)
			}
			if tc.workerFinish == 0 {
				if reviewer.calls != 0 {
					t.Fatal("failed worker dispatched Review")
				}
				cold, e := fresh().GetTask(ctx, scope, row.ID)
				if e != nil || cold.Workflow == nil || cold.Workflow.Steps[0].RunID == "" || b164ReadStarted(t, scope, cold.Workflow.Steps[0].RunID) != tc.workerCalls || cold.Workflow.Steps[1].RunID != "" {
					t.Fatal("worker cap exhaustion not independently observed", e)
				}
				if tc.unknown {
					_, hash, e := scope.resolve()
					if e != nil {
						t.Fatal(e)
					}
					j, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
					if e != nil {
						t.Fatal(e)
					}
					events, e := j.Load(ctx, cold.Workflow.Steps[0].RunID)
					j.Close()
					if e != nil {
						t.Fatal(e)
					}
					failed, finished := 0, 0
					for _, ev := range events {
						if ev.Type == domain.EventModelRequestFailed {
							failed++
						}
						if ev.Type == domain.EventModelResponseFinished {
							finished++
						}
					}
					if failed != 1 || finished != 0 {
						t.Fatal("unknown response fabricated completion")
					}
				}
				_, _ = fresh().ContinueTaskWorkflow(ctx, scope, row.ID, nil)
				if worker.calls != tc.workerCalls || reviewer.calls != 0 {
					t.Fatal("cold exhausted/unknown Worker replayed")
				}
				return
			}
			var wait *ports.WaitingApprovalError
			if !errors.As(err, &wait) || view.Workflow == nil || view.Workflow.ResumeIndex != 1 || view.Workflow.PendingApproval == nil {
				t.Fatalf("expected exact Program Ask, err=%v", err)
			}
			wf := view.Workflow
			p := wf.PendingApproval
			out, err := fresh().ApproveStep(ctx, WorkflowDecisionOptions{Scope: WorkflowScope(scope), WorkflowID: workflow.ID(wf.WorkflowID), Sequence: wf.Sequence, StepID: taskProgramStepID, RunID: p.RunID, OperationID: p.OperationID, Fingerprint: p.Fingerprint, Reason: "explicit synthetic fixed check"})
			if reviewer.calls != tc.reviewCalls || worker.calls != tc.workerCalls {
				t.Fatalf("actual Review sends %d wanted %d, worker=%d err=%v", reviewer.calls, tc.reviewCalls, worker.calls, err)
			}
			current, e := fresh().GetTask(ctx, scope, row.ID)
			if e != nil || current.State != task.Active || current.Completion != nil || current.Workflow == nil {
				t.Fatal("Task unexpectedly accepted or unavailable", e)
			}
			steps := current.Workflow.Steps
			if b164ReadStarted(t, scope, steps[0].RunID) != tc.workerCalls || b164ReadStarted(t, scope, steps[2].RunID) != tc.reviewCalls || b164ReadStarted(t, scope, steps[1].RunID) != 0 {
				t.Fatal("native durable attempt counts mismatch")
			}
			if tc.reviewFinish != 0 {
				if err != nil || out.View.Verification == nil || out.View.Verification.Evaluation.Verdict != contract.VerdictPassed || out.View.Finished {
					t.Fatalf("reserved Review did not independently finish without acceptance: phase=%s finished=%t report=%+v err=%v", out.View.Phase, out.View.Finished, out.View.Verification, err)
				}
			} else if err == nil && !out.View.Finished {
				t.Fatal("review cap exhaustion not closed")
			}
		})
	}
}

func TestB164StageBudgetRawArtifactMember(t *testing.T) {
	svc, scope, row := taskWorkerProfileFixtureB115(t, true)
	ctx := t.Context()
	budgets := TaskStageModelBudgetsV1{Worker: 3, Review: 2}
	plan, e := svc.PreviewTaskPlanWithStageModelBudgets(ctx, scope, row.ID, 0, 5, WorkerCapabilityProfileFileEditOnly, 0, budgets)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := svc.SaveTaskPlanWithStageModelBudgets(ctx, scope, row.ID, row.Revision, 0, plan.Digest, 5, WorkerCapabilityProfileFileEditOnly, 0, budgets)
	if e != nil {
		t.Fatal(e)
	}
	_, ref, e := svc.ReadWorkflowDefinitionSnapshot(ctx, WorkflowScope(scope), saved.ID, saved.Revision)
	if e != nil {
		t.Fatal(e)
	}
	root := manifestArtifactRoot(scope.StateDir, saved.WorkspaceHash)
	raw, e := readArtifactContent(root, ref.Artifact)
	if e != nil {
		t.Fatal(e)
	}
	needle := []byte(`"stage_model_budgets":` + string(contract.MustEncodeRedactedJSON(budgets)))
	if !bytes.Contains(raw, needle) {
		t.Fatal("canonical partition absent")
	}
	install := func(body []byte) WorkflowDefinitionRef {
		r := ref
		sum := fmt.Sprintf("%x", sha256.Sum256(body))
		r.Artifact.SHA256 = "sha256:" + sum
		r.Artifact.Bytes = int64(len(body))
		path := filepath.Join(root, "sha256", sum[:2], sum)
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, body, 0600); e != nil {
			t.Fatal(e)
		}
		return r
	}
	for name, replacement := range map[string][]byte{
		"null":             []byte(`"stage_model_budgets":null`),
		"alias":            []byte(strings.Replace(string(needle), "stage_model_budgets", "STAGE_MODEL_BUDGETS", 1)),
		"duplicate-null":   append(bytes.Clone(needle), []byte(`,"stage_model_budgets":null`)...),
		"duplicate-worker": []byte(`"stage_model_budgets":{"review":2,"worker":1,"worker":3}`),
	} {
		t.Run(name, func(t *testing.T) {
			bad := bytes.Replace(raw, needle, replacement, 1)
			if !json.Valid(bad) {
				t.Fatal("fixture invalid")
			}
			r := install(bad)
			if _, e := readWorkflowDefinitionArtifact(scope.StateDir, saved.WorkspaceHash, r); !errors.Is(e, ErrStateCorrupt) {
				t.Fatal("ambiguous new stage member accepted", e)
			}
		})
	}
	legacy := saved
	legacy.StageModelBudgets = nil
	body, e := json.Marshal(legacy)
	if e != nil {
		t.Fatal(e)
	}
	legacyRef := install(append(body, []byte("\n ")...))
	if _, e = readWorkflowDefinitionArtifact(scope.StateDir, saved.WorkspaceHash, legacyRef); e != nil {
		t.Fatal("old V1 noncanonical omission contract changed", e)
	}
}
