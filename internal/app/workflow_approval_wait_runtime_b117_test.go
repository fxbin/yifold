package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestB117ApprovalWaitDerivedStageBoundary(t *testing.T) {
	d := b115StageDefinition(t)
	d.ApprovalWaitSeconds = 86400
	base := b115StageBase()
	if err := validateWorkflowRuntime(d, base); err != nil {
		t.Fatal(err)
	}
	baseDigest := base.Fingerprint()
	for i, node := range d.Nodes[:3] {
		cfg, err := workflowConfiguredNode(base, &d, node)
		if err != nil {
			t.Fatal(err)
		}
		want := uint64(86400)
		if i == 2 {
			want = 0
		}
		if cfg.Budget.MaxApprovalWaitSeconds != want || (i < 2 && cfg.Fingerprint() == baseDigest) {
			t.Fatal("stage wait missing or unexpectedly inherited", i)
		}
		if i == 0 && (!cfg.Tools.FileEditOnly || cfg.Policy.Exec != "deny") {
			t.Fatal("worker expanded")
		}
		if i == 1 && (!reflect.DeepEqual(cfg.Verification.Commands, base.Verification.Commands) || cfg.Policy.Exec != "ask") {
			t.Fatal("program changed")
		}
		if i == 2 && (!cfg.Tools.VerificationFilesOnly || cfg.Policy.Exec != "deny") {
			t.Fatal("review changed")
		}
		if i < 2 {
			prompt := RunOptions{Config: cfg, Workspace: t.TempDir(), StateDir: t.TempDir(), Task: "must not start"}
			if _, err := (Service{}).Run(t.Context(), prompt); !errors.Is(err, ErrTaskTransition) {
				t.Fatal("ordinary Run accepted derived wait", err)
			}
		}
	}
	if base.Fingerprint() != baseDigest || base.Budget.MaxApprovalWaitSeconds != 0 {
		t.Fatal("base modified")
	}
	bad := base
	bad.Budget.MaxApprovalWaitSeconds = 1
	if _, err := workflowConfiguredNode(bad, &d, d.Nodes[0]); err == nil {
		t.Fatal("unbound wait config accepted")
	}
	bad = base
	bad.Verification.AutoAfterPatch = true
	if err := validateWorkflowRuntime(d, bad); err == nil {
		t.Fatal("program auto verification bypass accepted")
	}
}

func TestB117ApprovalWaitParkedReturnAndColdGrant(t *testing.T) {
	for _, mode := range []string{"legacy", "opt-in", "preflight-expired"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("YIFOLD_HOME", filepath.Join(home, "yifold"))
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
			base := b115StageBase()
			const wall = 2 * time.Second
			base.Budget.MaxWallTime = wall.String()
			scope := TaskScope{Workspace: t.TempDir(), StateDir: t.TempDir(), Config: base}
			worker := &b115StageColdProvider{t: t}
			fresh := func() Service {
				return Service{NewProvider: func(c config.Config) (ports.Provider, error) {
					if c.Tools.FileEditOnly {
						return worker, nil
					}
					return b115StageNoModelProvider{t: t}, nil
				}}
			}
			service := fresh()
			task, err := service.CreateTask(ctx, scope, TaskDefinition{Goal: "Create synthetic fixture", Criteria: []contract.AcceptanceCriterion{{ID: "fixture", Statement: "fixture matches", Required: true, Checks: []string{"local-proof"}}}})
			if err != nil {
				t.Fatal(err)
			}
			seconds := uint64(0)
			if mode != "legacy" {
				seconds = 15
			}
			plan, err := service.PreviewTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, 0, 5, workflow.CapabilityProfileFileEditOnly, seconds)
			if err != nil {
				t.Fatal(err)
			}
			def, err := service.SaveTaskPlanWithWorkerProfileAndApprovalWait(ctx, scope, task.ID, task.Revision, 0, plan.Digest, 5, workflow.CapabilityProfileFileEditOnly, seconds)
			if err != nil {
				t.Fatal(err)
			}
			anchor := TaskPlanReviewAnchor{TaskRevision: task.Revision, DefinitionRevision: def.Revision, Digest: plan.Digest}
			admission, err := service.CheckSingleTaskPlanAdmission(ctx, scope, task.ID, anchor)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = service.PrepareReviewedTaskWorkflow(ctx, scope, task.ID, anchor, admission.ConfigFingerprint); err != nil {
				t.Fatal(err)
			}
			var askEvent domain.Event
			v, err := service.ContinueTaskWorkflow(ctx, scope, task.ID, func(e domain.Event) {
				if askEvent.Seq == 0 && e.Type == domain.EventApprovalRequested {
					askEvent = e
					time.Sleep(wall + 150*time.Millisecond)
				}
			})
			if askEvent.Seq == 0 || worker.calls != 1 {
				t.Fatal("synthetic Worker did not reach Ask", err)
			}
			if _, err := os.Stat(filepath.Join(scope.Workspace, "created.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unapproved patch executed", err)
			}
			if mode == "legacy" {
				if v.Workflow == nil || !v.Workflow.Finished || v.Workflow.Phase != "failed" || v.Workflow.PendingApproval != nil {
					t.Fatalf("default wall-clock semantics unexpectedly changed: %+v (%v)", v.Workflow, err)
				}
				return
			}
			var waiting *ports.WaitingApprovalError
			if !errors.As(err, &waiting) || v.Workflow == nil || v.Workflow.PendingApproval == nil || v.Workflow.ResumeIndex != 0 {
				t.Fatalf("in-time persisted Ask lost because callback crossed old wall: %+v %v", v.Workflow, err)
			}
			orig := v.Workflow
			p := orig.PendingApproval
			cold := fresh()
			before, err := cold.Inspect(ctx, scope.Workspace, scope.StateDir, base, p.RunID, true)
			if err != nil || before.Events[len(before.Events)-1].EventHash != askEvent.EventHash || !time.Now().After(before.Projection.CreatedAt.Add(wall)) {
				t.Fatal("expected exact parked Ask beyond historical deadline", err)
			}
			opts := WorkflowDecisionOptions{Scope: WorkflowScope(scope), WorkflowID: workflow.ID(orig.WorkflowID), StepID: "worker", Sequence: orig.Sequence, RunID: p.RunID, OperationID: p.OperationID, Fingerprint: p.Fingerprint, Reason: "explicit isolated fixture patch"}
			bad := opts
			bad.Scope.Config.Budget.MaxWallTime = "10s"
			if _, err := cold.ApproveStep(ctx, bad); !errors.Is(err, ErrConfigDrift) {
				t.Fatal("active wall extension approved", err)
			}
			// 即使直接 typed caller 填写正确公开 operation/fingerprint 也缺少私有工作流批准。
			derived, err := workflowConfiguredNode(base, &def, def.Nodes[0])
			if err != nil {
				t.Fatal(err)
			}
			if _, err = cold.Resume(ctx, ResumeOptions{RunID: p.RunID, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: derived, ExpectedApprovalOperationID: p.OperationID, Approval: ports.Approval{Approve: true, Fingerprint: p.Fingerprint}}); !errors.Is(err, domain.ErrApprovalWaitInvalid) {
				t.Fatal("unbound direct grant acquired wait credit", err)
			}
			// 模拟公开 ApproveStep 在链头/锁/工作区预检之前采样的私有时刻，
			// 让确定的宿主延迟发生在采样和实际审批之间。
			cutoff := time.Now().UTC()
			opts.approvalWaitAt = cutoff
			if mode == "preflight-expired" {
				time.Sleep(wall + 150*time.Millisecond)
				out, err := cold.decideWorkflowGate(ctx, opts, workflow.GateApproved)
				if !errors.Is(err, domain.ErrApprovalWaitExpired) || out.View.PendingApproval == nil ||
					*out.View.PendingApproval != *p || out.View.Sequence != orig.Sequence || worker.calls != 1 {
					t.Fatalf("preflight elapsed active time was incorrectly subsidized: %+v %v", out, err)
				}
				unchanged, err := cold.Inspect(ctx, scope.Workspace, scope.StateDir, base, p.RunID, true)
				if err != nil || !reflect.DeepEqual(unchanged.Events, before.Events) {
					t.Fatal("failed direct grant or expired preflight changed original journal", err)
				}
				if _, err := os.Stat(filepath.Join(scope.Workspace, "created.txt")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("expired preflight executed edit", err)
				}
				return
			}
			time.Sleep(120 * time.Millisecond)
			out, err := cold.decideWorkflowGate(ctx, opts, workflow.GateApproved)
			if !errors.As(err, &waiting) || out.View.ResumeIndex != 1 || out.View.PendingApproval == nil || out.View.Phase != "waiting_approval" || worker.calls != 2 {
				t.Fatalf("cold delayed Worker grant did not reach separate Program Ask: %+v %v", out, err)
			}
			after, err := cold.Inspect(ctx, scope.Workspace, scope.StateDir, base, p.RunID, true)
			if err != nil {
				t.Fatal(err)
			}
			var got int
			for _, event := range after.Events {
				if event.Type == domain.EventApprovalGranted {
					var body struct {
						Credit *domain.ApprovalWaitGrantV1 `json:"approval_wait_credit_v1"`
					}
					if json.Unmarshal(event.Payload, &body) != nil || body.Credit == nil || body.Credit.AskSequence != askEvent.Seq || body.Credit.AskEventHash != askEvent.EventHash ||
						!body.Credit.CutoffAt.Equal(cutoff) || body.Credit.CutoffAt.Before(before.Projection.CreatedAt.Add(wall)) || body.Credit.CutoffAt.After(event.OccurredAt) {
						t.Fatal("grant receipt does not anchor trusted old Ask and cutoff")
					}
					got++
				}
			}
			if got != 1 || after.Projection.State != domain.RunCompleted || !strings.Contains(out.View.PendingApproval.Summary, "/usr/bin/true") {
				t.Fatal("grant or Program binding missing")
			}
			if b, err := os.ReadFile(filepath.Join(scope.Workspace, "created.txt")); err != nil || string(b) != "created" {
				t.Fatal("fixture edit not exact", err)
			}
		})
	}
}

func TestB117ApprovalWaitRestoreLegacyIsolation(t *testing.T) {
	hash := "sha256:" + strings.Repeat("2", 64)
	ordinary := decisionDeliveryIsolationCreationV1(t, "synthetic-ordinary", hash, "")
	assigned := decisionDeliveryIsolationCreationV1(t, "synthetic-assigned", hash, assignedTaskAcceptanceMediaType)
	excluded := decisionDeliveryIsolationCreationV1(t, "synthetic-delivery", hash, taskParallelDecisionDeliveryRunMediaTypeV1)
	optIn := &Boot{}
	optIn.Config.Budget.MaxApprovalWaitSeconds = 1
	for _, tc := range []struct {
		name  string
		event domain.Event
		boot  *Boot
		want  error
	}{
		{"ordinary_without_boot", ordinary, nil, nil},
		{"ordinary_zero_wait", ordinary, &Boot{}, nil},
		{"assigned_without_boot", assigned, nil, nil},
		{"assigned_zero_wait", assigned, &Boot{}, nil},
		{"ordinary_opt_in", ordinary, optIn, ErrWorkflowRunControlled},
		{"assigned_opt_in", assigned, optIn, ErrWorkflowRunControlled},
		{"excluded_without_boot", excluded, nil, ErrWorkflowRunControlled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, scripted, err := restoreWorkflowRun(t.Context(), "", tc.event, tc.boot, true)
			if calls != nil || scripted || !errors.Is(err, tc.want) {
				t.Fatalf("restore crossed isolation: calls=%v scripted=%t err=%v want=%v", calls, scripted, err, tc.want)
			}
		})
	}
}
