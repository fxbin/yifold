//go:build darwin || linux

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type goalDAGProgramApprovalFixtureV1 struct {
	service   Service
	parent    TaskScope
	child     goalDAGObservedScopeV1
	plan      GoalDAGPlanV1
	item      GoalDAGPreviewItemV1
	selection goalDAGProgramApprovalSelectionV1
	at        time.Time
	factories *atomic.Int32
}

func newGoalDAGProgramApprovalFixtureV1(t *testing.T, mode string) goalDAGProgramApprovalFixtureV1 {
	t.Helper()
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL = "https://goal-dag-fixture.example.invalid/v1"
	cfg.Provider.Model = "offline-goal-dag-unused"
	cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
	argv := []string{"/usr/bin/true"}
	if mode == "red" {
		argv = []string{"/usr/bin/false"}
	}
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: argv, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	wait := uint64(0)
	if mode == "late" {
		cfg.Budget.MaxWallTime = "10s"
		wait = 60
	}
	newScope := func() TaskScope {
		w, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		s, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return TaskScope{Workspace: w, StateDir: s, Config: cfg}
	}
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { return nil }}, nil
	}}
	parent := newScope()
	criteria := []contract.AcceptanceCriterion{{ID: "criterion-a", Statement: "Synthetic fixed verification A", Required: true, Checks: []string{"check"}}, {ID: "criterion-b", Statement: "Synthetic fixed verification B", Required: true, Checks: []string{"check"}}}
	goal, e := svc.CreateTask(t.Context(), parent, TaskDefinition{Goal: "DAG approval parent", Criteria: criteria})
	if e != nil {
		t.Fatal(e)
	}
	var items []GoalDAGPreviewItemV1
	for i, c := range criteria {
		scope := newScope()
		childCriterion := c
		childCriterion.ID = fmt.Sprintf("child-%d", i)
		child, e := svc.CreateTask(t.Context(), scope, TaskDefinition{Goal: fmt.Sprintf("Original approval child %d", i), Criteria: []contract.AcceptanceCriterion{childCriterion}})
		if e != nil {
			t.Fatal(e)
		}
		cap := uint64(4 + i)
		p, e := svc.PreviewTaskPlanWithWorkerProfileAndApprovalWait(t.Context(), scope, child.ID, 0, cap, WorkerCapabilityProfileFileEditOnly, wait)
		if e != nil {
			t.Fatal(e)
		}
		saved, e := svc.SaveTaskPlanWithWorkerProfileAndApprovalWait(t.Context(), scope, child.ID, child.Revision, 0, p.Digest, cap, WorkerCapabilityProfileFileEditOnly, wait)
		if e != nil {
			t.Fatal(e)
		}
		items = append(items, GoalDAGPreviewItemV1{Scope: scope, TaskID: child.ID, GoalCriterionID: c.ID, Plan: TaskPlanReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}})
	}
	preview, e := svc.PreviewGoalDAGV1(t.Context(), parent, goal.ID, goal.Revision, items, 2)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	grant, e := svc.recordGoalDAGGrantV1(t.Context(), parent, preview, items, goalDAGGrantDecisionV1{GraphDigest: preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	item := items[0]
	o, token, e := svc.admitGoalDAGRootFirstWorkerV1(t.Context(), parent, preview.Plan, grant.GrantDigest, item)
	if e != nil || !o.Attachment.Attached {
		t.Fatal("original child admission", e)
	}
	completed, e := svc.dispatchAndSettleGoalDAGWorkerForProgramV1(t.Context(), preview.Plan, item, token, nil)
	if e != nil || !completed.Settled || completed.settled == nil {
		t.Fatal("original Worker terminal", e)
	}
	// Native Program Ask; no externally constructed provider and no command pre-approval.
	factories := &atomic.Int32{}
	svc.NewProvider = func(config.Config) (ports.Provider, error) {
		factories.Add(1)
		return nil, errors.New("external provider forbidden")
	}
	program, e := svc.dispatchGoalDAGProgramV1(t.Context(), completed.settled, nil)
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || !program.RunObserved || program.RunPhase != "waiting_approval" {
		t.Fatal("original Ask", e)
	}
	child := token.witness.child
	pin, e := goalDAGWorkerColdPinV1(child)
	if e != nil {
		t.Fatal(e)
	}
	j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), goalDAGWorkerJournalPathV1(child), pin.db)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(t.Context(), program.RunID)
	e = errors.Join(e, j.Close())
	if e != nil {
		t.Fatal(e)
	}
	var start workflow.StepStartedPayload
	if json.Unmarshal(program.Started.Payload, &start) != nil {
		t.Fatal("start")
	}
	var verification struct {
		WorkspaceObservation string `json:"workspace_observation"`
	}
	for _, ev := range events {
		if ev.Type == domain.EventVerificationStarted {
			if json.Unmarshal(ev.Payload, &verification) != nil {
				t.Fatal("verification")
			}
		}
	}
	digest, e := canonicaljson.Fingerprint("yifold.goal-dag.attached-task.v1", o.Attachment.Task)
	if e != nil {
		t.Fatal(e)
	}
	tail := events[len(events)-1]
	selection := goalDAGProgramApprovalSelectionV1{GrantDigest: grant.GrantDigest, ClaimDigest: o.ClaimDigest, WorkflowID: program.WorkflowID, WorkflowHead: workflowsqlite.ColdWorkflowHeadV1{Sequence: 4, EventHash: program.Started.EventHash}, RunID: program.RunID, CreationEventID: program.CreationEventID, AskSequence: tail.Seq, AskEventHash: tail.EventHash, OperationID: program.OperationID, Fingerprint: program.ApprovalFingerprint, TaskRevision: o.Attachment.Task.Revision, AttachedTaskDigest: digest, ProgramPlanDigest: start.Input.SHA, SubjectVersion: verification.WorkspaceObservation}
	return goalDAGProgramApprovalFixtureV1{svc, parent, child, preview.Plan, item, selection, events[0].OccurredAt, factories}
}
func TestGoalDAGProgramApprovalV1(t *testing.T) {
	for _, mode := range []string{"success", "red", "late", "wrong_head", "wrong_fingerprint", "subject_drift", "after_start_drift"} {
		t.Run(mode, func(t *testing.T) {
			f := newGoalDAGProgramApprovalFixtureV1(t, mode)
			s := f.selection
			approval := ports.Approval{Approve: true, Fingerprint: s.Fingerprint, Reason: "explicit synthetic original command"}
			var sink EventSink
			switch mode {
			case "late":
				time.Sleep(time.Until(f.at.Add(10*time.Second + 150*time.Millisecond)))
			case "wrong_head":
				s.WorkflowHead.EventHash = strings.Repeat("f", 64)
			case "wrong_fingerprint":
				s.Fingerprint = "sha256:" + strings.Repeat("f", 64)
				approval.Fingerprint = s.Fingerprint
			case "subject_drift":
				if e := os.WriteFile(filepath.Join(f.child.scope.Workspace, "synthetic-drift.txt"), []byte("drift"), 0600); e != nil {
					t.Fatal(e)
				}
			case "after_start_drift":
				sink = func(e domain.Event) {
					if e.Type == domain.EventOperationStarted {
						if err := os.WriteFile(filepath.Join(f.child.scope.Workspace, "synthetic-drift.txt"), []byte("drift"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			// Fresh Service value models restarting the application: no launch/settlement token retained.
			cold := Service{NewProvider: f.service.NewProvider}
			before := goalDAGSnapshotV1(t, f.parent, f.item.Scope)
			out, e := cold.approveGoalDAGProgramV1(t.Context(), f.parent, f.plan, f.item, s, approval, sink)
			valid := mode == "success" || mode == "red" || mode == "late"
			if !valid && mode != "after_start_drift" {
				if e == nil || out.CommandDelegated || !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, f.item.Scope)) {
					t.Fatalf("invalid approval mutated original state outcome=%+v err=%v", out, e)
				}
				return
			}
			if valid && (!out.CommandDelegated || !out.RunObserved || out.RunPhase != "completed") {
				t.Fatalf("original command not settled outcome=%+v err=%v", out, e)
			}
			if mode == "after_start_drift" && out.CommandDelegated {
				t.Fatal("drift crossed physical command guard")
			}
			if f.factories.Load() != 0 {
				t.Fatal("external provider constructed")
			}
			pin, e := goalDAGWorkerColdPinV1(f.child)
			if e != nil {
				t.Fatal(e)
			}
			j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), goalDAGWorkerJournalPathV1(f.child), pin.db)
			if e != nil {
				t.Fatal(e)
			}
			events, e := j.Load(t.Context(), f.selection.RunID)
			e = errors.Join(e, j.Close())
			if e != nil {
				t.Fatal(e)
			}
			var grants, starts, successes, models int
			var okVerification bool
			var credit *domain.ApprovalWaitGrantV1
			for _, ev := range events {
				switch ev.Type {
				case domain.EventApprovalGranted:
					grants++
					var g struct {
						Credit *domain.ApprovalWaitGrantV1 `json:"approval_wait_credit_v1"`
					}
					_ = json.Unmarshal(ev.Payload, &g)
					credit = g.Credit
				case domain.EventOperationStarted:
					starts++
				case domain.EventOperationSucceeded:
					successes++
				case domain.EventModelRequestStarted:
					models++
				case domain.EventVerificationFinished:
					var v domain.VerificationFinishedPayload
					_ = json.Unmarshal(ev.Payload, &v)
					okVerification = v.OK
				}
			}
			if grants != 1 || starts != 1 || models != 0 || ((mode == "success" || mode == "late") && (successes != 1 || !okVerification)) || (mode == "red" && (successes != 0 || okVerification)) || (mode == "after_start_drift" && successes != 0) {
				t.Fatalf("unexpected original evidence grant=%d start=%d success=%d model=%d verify=%v", grants, starts, successes, models, okVerification)
			}
			if mode == "late" && (credit == nil || credit.AskSequence != f.selection.AskSequence || credit.AskEventHash != f.selection.AskEventHash || !credit.CutoffAt.After(f.at.Add(10*time.Second))) {
				t.Fatal("actual late approval lacks exact wait receipt")
			}
			path := workflowDBPath(f.child.scope.StateDir, f.child.hash)
			info, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, f.child.hash, f.selection.WorkflowID, &f.selection.WorkflowHead)
			if e != nil || len(chain.Events) != 4 || chain.Snapshot.Finished {
				t.Fatal("approval must not settle Workflow", e)
			}
			current, assigned, e := tasksqlite.ReadColdTask(t.Context(), f.child.scope.databasePath(f.child.hash), f.item.TaskID)
			if e != nil || len(assigned) != 0 {
				t.Fatal(e)
			}
			digest, e := canonicaljson.Fingerprint("yifold.goal-dag.attached-task.v1", current)
			if e != nil || digest != f.selection.AttachedTaskDigest {
				t.Fatal("approval changed original Task", e)
			}
			after := goalDAGSnapshotV1(t, f.parent, f.item.Scope)
			if _, e = cold.approveGoalDAGProgramV1(t.Context(), f.parent, f.plan, f.item, s, approval, nil); e == nil || !reflect.DeepEqual(after, goalDAGSnapshotV1(t, f.parent, f.item.Scope)) {
				t.Fatal("old approval replay", e)
			}
		})
	}
}

func TestGoalDAGProgramApprovalV1CrashAndGenericFence(t *testing.T) {
	for _, mode := range []string{"generic_direct", "wrong_operation", "wrong_ask_head", "legacy_mode_marker", "cancel_after_grant"} {
		t.Run(mode, func(t *testing.T) {
			f := newGoalDAGProgramApprovalFixtureV1(t, "success")
			s := f.selection
			approval := ports.Approval{Approve: true, Fingerprint: s.Fingerprint, Reason: "explicit original synthetic command"}
			cold := Service{NewProvider: f.service.NewProvider}
			switch mode {
			case "generic_direct":
				before := goalDAGSnapshotV1(t, f.parent, f.item.Scope)
				if _, e := cold.Resume(t.Context(), ResumeOptions{RunID: s.RunID, Workspace: f.child.scope.Workspace, StateDir: f.child.scope.StateDir, Config: f.child.scope.Config, Approval: approval, ExpectedApprovalOperationID: s.OperationID, approvalWaitAt: time.Now().UTC()}); !errors.Is(e, ErrWorkflowRunControlled) {
					t.Fatal("generic Run approval allowed", e)
				}
				if _, e := cold.ApproveStep(t.Context(), WorkflowDecisionOptions{Scope: WorkflowScope(f.child.scope), WorkflowID: s.WorkflowID, StepID: taskProgramStepID, Sequence: 4, RunID: s.RunID, OperationID: s.OperationID, Fingerprint: s.Fingerprint, Reason: approval.Reason}); !errors.Is(e, ErrWorkflowRunControlled) {
					t.Fatal("generic Workflow approval allowed", e)
				}
				if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, f.item.Scope)) || f.factories.Load() != 0 {
					t.Fatal("generic approval mutated original")
				}
				return
			case "wrong_operation":
				s.OperationID = domain.OperationID("unknown-operation")
			case "wrong_ask_head":
				s.AskEventHash = strings.Repeat("f", 64)
			case "legacy_mode_marker":
				_, control, _, e := goalContinuationScopeV1(f.parent)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				e = errors.Join(writeResidentReceipt(base, goalLegacyModeNameV1(f.plan.GoalID, f.plan.GoalRevision), []byte("synthetic conflicting marker")), base.Close())
				if e != nil {
					t.Fatal(e)
				}
			}
			before := goalDAGSnapshotV1(t, f.parent, f.item.Scope)
			if mode != "cancel_after_grant" {
				o, e := cold.approveGoalDAGProgramV1(t.Context(), f.parent, f.plan, f.item, s, approval, nil)
				if e == nil || o.CommandDelegated || !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, f.item.Scope)) {
					t.Fatal("stale/mode approval mutated", e)
				}
				return
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			o, e := cold.approveGoalDAGProgramV1(ctx, f.parent, f.plan, f.item, s, approval, func(ev domain.Event) {
				if ev.Type == domain.EventApprovalGranted {
					cancel()
				}
			})
			if e == nil || o.CommandDelegated {
				t.Fatal("cancellation after durable grant executed command", e)
			}
			pin, e := goalDAGWorkerColdPinV1(f.child)
			if e != nil {
				t.Fatal(e)
			}
			j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), goalDAGWorkerJournalPathV1(f.child), pin.db)
			if e != nil {
				t.Fatal(e)
			}
			events, e := j.Load(t.Context(), s.RunID)
			e = errors.Join(e, j.Close())
			if e != nil {
				t.Fatal(e)
			}
			grants := 0
			for _, ev := range events {
				if ev.Type == domain.EventApprovalGranted {
					grants++
				}
				if ev.Type == domain.EventOperationSucceeded || ev.Type == domain.EventModelRequestStarted {
					t.Fatal("unexpected physical success or model")
				}
			}
			if grants != 1 {
				t.Fatalf("expected one durable grant %d", grants)
			}
			after := goalDAGSnapshotV1(t, f.parent, f.item.Scope)
			if _, e = cold.approveGoalDAGProgramV1(t.Context(), f.parent, f.plan, f.item, s, approval, nil); e == nil || !reflect.DeepEqual(after, goalDAGSnapshotV1(t, f.parent, f.item.Scope)) {
				t.Fatal("durable grant replay", e)
			}
		})
	}
}

func TestGoalDAGProgramApprovalV1SharedReservationDrift(t *testing.T) {
	for _, mode := range []string{"before_approval", "after_operation_started"} {
		t.Run(mode, func(t *testing.T) {
			// Deliberately inject an unrelated corrupt specialized marker only in this
			// isolated temporary child DB. The original selected schema12 chain is unmodified.
			f := newGoalDAGProgramApprovalFixtureV1(t, "success")
			s := f.selection
			approval := ports.Approval{Approve: true, Fingerprint: s.Fingerprint, Reason: "explicit synthetic original command"}
			cold := Service{NewProvider: f.service.NewProvider}
			inject := func() {
				path := workflowDBPath(f.child.scope.StateDir, f.child.hash)
				db, e := sql.Open("sqlite", path)
				if e != nil {
					t.Fatal(e)
				}
				result, e := db.Exec(`INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) SELECT ?,workspace_hash,seq,?,?,occurred_at,?,?,prev_hash,event_hash FROM workflow_events WHERE workflow_id=? AND seq=1`, workflow.NewID(), domain.NewID("wfe"), workflow.TaskParallelDecisionDeliveryEventSchemaV3, workflow.TaskParallelDecisionDeliveryWaveClaimedV3, []byte("{"), s.WorkflowID)
				if e != nil {
					_ = db.Close()
					t.Fatal(e)
				}
				n, e := result.RowsAffected()
				e = errors.Join(e, db.Close())
				if e != nil || n != 1 {
					t.Fatal("corrupt marker fixture not inserted", e)
				}
			}
			var sink EventSink
			if mode == "before_approval" {
				inject()
			} else {
				sink = func(ev domain.Event) {
					if ev.Type == domain.EventOperationStarted {
						inject()
					}
				}
			}
			before := goalDAGSnapshotV1(t, f.parent, f.item.Scope)
			out, e := cold.approveGoalDAGProgramV1(t.Context(), f.parent, f.plan, f.item, s, approval, sink)
			if out.CommandDelegated {
				t.Fatalf("foreign corrupt reservation crossed original physical Program boundary; mode=%s run_observed=%t phase=%s err=%v", mode, out.RunObserved, out.RunPhase, e)
			}
			if mode == "before_approval" && (e == nil || !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, f.item.Scope))) {
				t.Fatal("corrupt sibling mutated original approval", e)
			}
			pin, e := goalDAGWorkerColdPinV1(f.child)
			if e != nil {
				t.Fatal(e)
			}
			j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), goalDAGWorkerJournalPathV1(f.child), pin.db)
			if e != nil {
				t.Fatal(e)
			}
			events, e := j.Load(t.Context(), s.RunID)
			e = errors.Join(e, j.Close())
			if e != nil {
				t.Fatal(e)
			}
			grants, starts, successes := 0, 0, 0
			for _, ev := range events {
				switch ev.Type {
				case domain.EventApprovalGranted:
					grants++
				case domain.EventOperationStarted:
					starts++
				case domain.EventOperationSucceeded:
					successes++
				}
			}
			if successes != 0 || (mode == "before_approval" && (grants != 0 || starts != 0)) || (mode == "after_operation_started" && (grants != 1 || starts != 1)) {
				t.Fatalf("incorrect durable boundary grants=%d starts=%d successes=%d", grants, starts, successes)
			}
		})
	}
}
