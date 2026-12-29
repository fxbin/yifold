//go:build darwin || linux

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

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalDAGGenericFenceV1MissingAndCold(t *testing.T) {
	ctx := t.Context()
	f := newGoalDAGPreparedMatchFixtureV1(t)
	p, err := goalDAGPreparedWorkflowPayloadV1(f.current, f.definition, f.child.Config, f.witness, f.coords)
	if err != nil {
		t.Fatal(err)
	}
	id := workflow.GoalDAGClaimWorkflowIDV1(p.GoalDAGClaimIntent.ClaimDigest)
	requests := 0
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { requests++; return nil, errors.New("provider trap") }}
	check := func(t *testing.T, scope WorkflowScope, id workflow.ID) {
		t.Helper()
		control := WorkflowControlOptions{Scope: scope, WorkflowID: id, Sequence: 1, Reason: "explicit test only"}
		decision := WorkflowDecisionOptions{Scope: scope, WorkflowID: id, Sequence: 1, Reason: control.Reason, StepID: "worker"}
		for label, op := range map[string]func() error{
			"status": func() error {
				_, e := svc.WorkflowStatus(ctx, scope.Workspace, scope.StateDir, scope.Config, id)
				return e
			},
			"legacy resume": func() error {
				_, e := svc.WorkflowResume(ctx, WorkflowResumeOptions{WorkflowID: id, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, Sequence: 1})
				return e
			},
			"legacy accept": func() error {
				_, e := svc.WorkflowAccept(ctx, WorkflowAcceptOptions{WorkflowID: id, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config})
				return e
			},
			"pause":  func() error { _, e := svc.PauseWorkflow(ctx, control); return e },
			"resume": func() error { _, e := svc.ResumeWorkflow(ctx, control); return e },
			"cancel": func() error { _, e := svc.CancelWorkflow(ctx, control); return e },
			"retry": func() error {
				_, e := svc.RetryStep(ctx, WorkflowRetryOptions{WorkflowControlOptions: control, StepID: "worker"})
				return e
			},
			"approve": func() error { _, e := svc.ApproveStep(ctx, decision); return e },
			"reject":  func() error { _, e := svc.RejectStep(ctx, decision); return e },
			"reconcile": func() error {
				_, e := svc.ReconcileWorkflowStep(ctx, WorkflowReconcileOptions{WorkflowControlOptions: control, StepID: "worker", Verdict: "abort_run"})
				return e
			},
		} {
			t.Run(label, func(t *testing.T) {
				if e := op(); !errors.Is(e, ErrWorkflowRunControlled) {
					t.Errorf("expected reserved route denial, got %v", e)
				}
			})
		}
	}
	t.Run("missing store", func(t *testing.T) {
		scope := WorkflowScope(f.child)
		scope.StateDir = filepath.Join(t.TempDir(), "absent")
		check(t, scope, id)
		check(t, scope, workflow.ID(workflow.GoalDAGClaimWorkflowIDPrefixV1+"malformed"))
		if _, e := os.Stat(scope.StateDir); !os.IsNotExist(e) {
			t.Fatal("generic created state", e)
		}
	})
	path := workflowDBPath(f.child.StateDir, f.current.WorkspaceHash)
	pin, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	created, err := workflowsqlite.AppendGoalDAGClaimCreatedV1(ctx, path, pin, workflow.EventDraft{WorkflowID: id, WorkspaceHash: f.current.WorkspaceHash, Type: workflow.EventRunCreated, Payload: raw, OccurredAt: time.Now().UTC()}, f.definition)
	if err != nil {
		t.Fatal("fixture marker", err)
	}
	if created.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 {
		t.Fatal("not schema12")
	}
	before := goalDAGSnapshotV1(t, f.parent, f.child)
	t.Run("cold original marker", func(t *testing.T) { check(t, WorkflowScope(f.child), id) })
	if requests != 0 {
		t.Fatal("generic provider contacted", requests)
	}
	if after := goalDAGSnapshotV1(t, f.parent, f.child); !reflect.DeepEqual(before, after) {
		t.Error("generic route changed source/state")
	}
	store, err := workflowsqlite.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	events, err := store.Load(ctx, id)
	if err != nil || len(events) != 1 || events[0].EventHash != created.EventHash {
		t.Fatal("cold original chain changed", err)
	}
}

func TestGoalDAGGenericFenceV1InternalSubstitution(t *testing.T) {
	f := newGoalDAGPreparedMatchFixtureV1(t)
	p, e := goalDAGPreparedWorkflowPayloadV1(f.current, f.definition, f.child.Config, f.witness, f.coords)
	if e != nil {
		t.Fatal(e)
	}
	ev := dagMatchCreationV1(t, f, p)
	snap, e := workflow.Project([]workflow.Event{ev})
	if e != nil {
		t.Fatal(e)
	}
	ordinary := f.current
	ordinary.SchemaVersion = task.SchemaVersion
	b := *ordinary.WorkflowBinding
	ordinary.WorkflowBinding = &b
	b.GoalDAGClaim = nil
	b.PlanMode = ""
	b.WorkflowID = "wf_" + strings.Repeat("a", 64)
	snap.WorkflowID = workflow.ID(b.WorkflowID)
	if e := validateTaskWorkflowSnapshot(ordinary, snap); !errors.Is(e, ErrTaskTransition) {
		t.Errorf("generic Task accepted or misclassified schema12 payload: %v", e)
	}
	var ex workflowExecution
	if _, _, e := ex.reloadHistory(t.Context(), ev.WorkflowID); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Error("generic reload without store", e)
	}
	if _, e := ex.appendDraftAt(t.Context(), ev.WorkflowID, 1, workflow.EventWorkflowPaused, workflow.ControlPayload{Reason: "test"}); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Error("generic append without store", e)
	}
	if e := ex.startBoundStepRun(t.Context(), snap, WorkflowNode{}, config.Config{}, nil, nil); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Error("generic direct start with substituted marker", e)
	}
	if e := ex.resumeVersionedStepRun(t.Context(), snap, WorkflowNode{}, config.Config{}); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Error("generic direct resume with substituted marker", e)
	}
	if e := validateTaskWorkflowBinding(f.current); !errors.Is(e, ErrTaskTransition) {
		t.Error("generic schema9 binding", e)
	}
	if _, e := projectTaskWorkflow(t.Context(), "", "", f.current); !errors.Is(e, ErrTaskTransition) {
		t.Error("generic schema9 projection", e)
	}
	if e := ex.prepareVersionedWorkflow(t.Context(), snap); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Errorf("generic preparation accepted or misclassified marker: %v", e)
	}
}
