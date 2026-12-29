//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Exercise the actual initial-wave controller in one invocation. Unlike B150,
// the caller does not stage A/B admission; the controller serializes original
// claim/attach itself then owns both disjoint first dispatches under cap=2.
func TestB155NativeDAGInitialSchedulerOverlapAtAsk(t *testing.T) {
	f := newB139NativeFixture(t)
	if f.preview.Plan.MaxParallel != 2 {
		t.Fatal("wrong original cap")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	defer f.tls.openBarrier()
	f.tls.enabled.Store(true)
	type result struct {
		o   []goalDAGInitialRootOutcomeV1
		err error
	}
	done := make(chan result, 1)
	// Reverse caller order to exercise canonical graph selection rather than
	// role or input order; all four items retain their exact original anchors.
	items := slices.Clone(f.items[:])
	slices.Reverse(items)
	go func() {
		o, err := f.service.runGoalDAGInitialRootsV1(ctx, f.parent, f.preview.Plan, f.grant.GrantDigest, items, nil)
		done <- result{o, err}
	}()
	entered := map[string]bool{}
	for range 2 {
		select {
		case role := <-f.tls.entered:
			if entered[role] {
				t.Fatal("native role entered twice")
			}
			entered[role] = true
		case r := <-done:
			t.Fatalf("scheduler stopped before simultaneous physical barrier: %v", r.err)
		case <-ctx.Done():
			t.Fatal("native scheduler physical overlap not established")
		}
	}
	parked := f.tls.snapshot()
	if !entered["A"] || !entered["B"] || parked.Physical != 2 || parked.Constructed != 2 || parked.Rejected != 0 || !parked.Roles["A"].Left.IsZero() || !parked.Roles["B"].Left.IsZero() {
		t.Fatalf("original cap=2 roots did not concurrently enter: %+v", parked)
	}
	var roots [2]Task
	var heads [2]string
	var first [2]domain.Event
	var created [2]time.Time
	for i := range roots {
		row, chain, run, events := b150ObserveRoot(t, ctx, f.items[i], f.preview.Digest, f.grant.GrantDigest)
		e := events[len(events)-1]
		if e.Type != domain.EventModelRequestStarted || e.AttemptID == nil || run.Terminal() || run.PendingApproval != nil {
			t.Fatal("original first ModelRequestStarted not durable before TLS release")
		}
		roots[i], heads[i], first[i], created[i] = row, chain.Events[1].EventHash, e, events[0].OccurredAt
		count := 0
		for _, event := range events {
			if event.Type == domain.EventModelRequestStarted {
				count++
			}
		}
		if count != 1 {
			t.Fatal("first admission already has duplicate model start")
		}
	}
	for _, root := range roots {
		attachAt := root.WorkflowBinding.GoalDAGClaim.Attachment.CreatedAt
		for _, runCreatedAt := range created {
			if attachAt.After(runCreatedAt) {
				t.Fatal("controller did not durably attach both original roots before dispatch")
			}
		}
	}
	if roots[0].ID == roots[1].ID || roots[0].WorkspaceHash == roots[1].WorkspaceHash || roots[0].WorkflowBinding.WorkflowID == roots[1].WorkflowBinding.WorkflowID || first[0].RunID == first[1].RunID || *first[0].AttemptID == *first[1].AttemptID {
		t.Fatal("native root identities collapsed")
	}
	f.tls.openBarrier()
	var out result
	select {
	case out = <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if len(out.o) != 4 || out.err == nil {
		t.Fatalf("expected two observed waiting Ask and two deferred outcomes; %v", out.err)
	}
	byID := map[TaskID]goalDAGInitialRootOutcomeV1{}
	for i, o := range out.o {
		if o.TaskID != f.preview.Plan.Nodes[i].TaskID {
			t.Fatal("noncanonical scheduler output")
		}
		if _, exists := byID[o.TaskID]; exists {
			t.Fatal("duplicate outcome")
		}
		byID[o.TaskID] = o
	}
	for i, root := range roots {
		o := byID[root.ID]
		at := root.WorkflowBinding.GoalDAGClaim.Attachment
		var waiting *ports.WaitingApprovalError
		if !errors.As(o.Err, &waiting) || !o.Outcome.ClaimRecorded || o.Outcome.ClaimDigest != root.WorkflowBinding.GoalDAGClaim.ClaimDigest || !o.Outcome.Attachment.Attached || !o.Outcome.Worker.AttemptRecorded || !o.Outcome.Worker.RunObserved || o.Outcome.Worker.RunPhase != "waiting_approval" || string(o.Outcome.Worker.RunID) != at.WorkerRunID || o.Outcome.Worker.StepStarted.EventHash != heads[i] {
			t.Fatalf("original scheduler root not parked: %s %v", o.Outcome.Phase, o.Err)
		}
		row, chain, run, events := b150ObserveRoot(t, ctx, f.items[i], f.preview.Digest, f.grant.GrantDigest)
		if !reflect.DeepEqual(row, root) || chain.Events[1].EventHash != heads[i] || run.Phase() != "waiting_approval" || run.PendingApproval == nil || run.PendingApproval.OperationID != waiting.OperationID || run.PendingApproval.Fingerprint != waiting.Fingerprint || run.LastMutationSeq != 0 {
			t.Fatal("original Ask state changed")
		}
		var attempts []domain.Event
		starts, results, asks := 0, 0, 0
		for _, e := range events {
			switch e.Type {
			case domain.EventModelRequestStarted:
				attempts = append(attempts, e)
			case domain.EventOperationStarted:
				if e.OperationID == nil || *e.OperationID == waiting.OperationID {
					t.Fatal("unapproved operation started")
				}
				starts++
			case domain.EventToolResultAppended:
				results++
			case domain.EventApprovalRequested:
				if e.OperationID == nil || *e.OperationID != waiting.OperationID {
					t.Fatal("wrong Ask")
				}
				asks++
			case domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1, domain.EventVerificationStarted, domain.EventVerificationCommandProposed, domain.EventRunCompleted, domain.EventSubagentDelegated:
				t.Fatal("unapproved advance", e.Type)
			}
		}
		if len(attempts) != 2 || attempts[0].EventHash != first[i].EventHash || attempts[1].AttemptID == nil || *attempts[1].AttemptID == *first[i].AttemptID || starts != 1 || results != 1 || asks != 1 {
			t.Fatal("original two model attempts / one read / one Ask not independently proven")
		}
	}
	_, parentControl, _, err := goalContinuationScopeV1(f.parent)
	if err != nil {
		t.Fatal(err)
	}
	base, err := parentControl.OpenRuntimeHostControlBase(false)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	parentScope, parentHash, err := f.parent.resolve()
	if err != nil {
		t.Fatal(err)
	}
	parent, parentAssign, err := tasksqlite.ReadColdTask(ctx, parentScope.databasePath(parentHash), f.goal.ID)
	if err != nil || len(parentAssign) != 0 || !reflect.DeepEqual(parent, f.goal) {
		t.Fatal("original parent Goal mutated", err)
	}
	for i := 2; i < 4; i++ {
		o := byID[f.items[i].TaskID]
		r := o.Outcome
		if err := goalDAGAbsentV1(base, goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, f.items[i].GoalCriterionID)); err != nil {
			t.Fatal("dependent parent claim exists", err)
		}
		if o.Err != nil || r.Phase != "dependency_blocked" || r.ClaimRecorded || r.ClaimDigest != "" || r.Preparation.Prepared || r.Attachment.Attached || r.Worker.AttemptRecorded || r.Worker.RunObserved {
			t.Fatal("nonroot was admitted or dispatched")
		}
		sc, hash, err := f.items[i].Scope.resolve()
		if err != nil {
			t.Fatal(err)
		}
		row, assign, err := tasksqlite.ReadColdTask(ctx, sc.databasePath(hash), f.items[i].TaskID)
		if err != nil || len(assign) != 0 || row.Revision != f.items[i].Plan.TaskRevision || row.WorkflowBinding != nil || row.Completion != nil {
			t.Fatal("dependent mutated", err)
		}
		path := filepath.Join(f.items[i].Scope.StateDir, "workspaces", safeWorkspaceDir(hash), "runs.db")
		if _, err = os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("dependent Run exists")
		}
	}
	after := f.tls.snapshot()
	a, b := after.Roles["A"], after.Roles["B"]
	if after.Physical != 4 || after.Rejected != 0 || after.Constructed != 2 || a.Worker != 2 || b.Worker != 2 || a.Probe+b.Probe+a.Review+b.Review+a.Harness+b.Harness != 0 || !a.Entered.Before(b.Left) || !b.Entered.Before(a.Left) {
		t.Fatalf("physical overlap / cap drift %+v", after)
	}
	scopes := []TaskScope{f.parent}
	for _, item := range f.items {
		scopes = append(scopes, item.Scope)
	}
	before := goalDAGSnapshotV1(t, scopes...)
	cold := Service{NewProvider: f.tls.factory}
	if _, err := cold.runGoalDAGInitialRootsV1(ctx, f.parent, f.preview.Plan, f.grant.GrantDigest, items, nil); err == nil {
		t.Fatal("cold scheduler replay accepted")
	}
	for i := range roots {
		gate, err := cold.readGoalDAGDependencyGateV1(ctx, f.parent, f.preview.Plan, f.grant.GrantDigest, f.items[i+2], []goalDAGDependencySelectionV1{{Item: f.items[i], ClaimDigest: roots[i].WorkflowBinding.GoalDAGClaim.ClaimDigest}})
		if !errors.Is(err, ErrTaskConflict) || gate.Ready {
			t.Fatal("unaccepted root unlocked dependent")
		}
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, scopes...)) || !reflect.DeepEqual(after, f.tls.snapshot()) {
		t.Fatal("cold replay/gate altered original state or sent")
	}
	for i, role := range b139Roles {
		body, err := os.ReadFile(filepath.Join(f.items[i].Scope.Workspace, "marker.txt"))
		if err != nil || string(body) != b139Marker(role, false) {
			t.Fatal("unapproved marker edit")
		}
	}
	f.executable.verify(t)
	start, end := a.Entered, a.Left
	if b.Entered.After(start) {
		start = b.Entered
	}
	if b.Left.Before(end) {
		end = b.Left
	}
	t.Logf("one native scheduler invocation cap=2: serial original attach, first model TLS overlap %s, 4 physical requests / 2 reads / 2 exact pending Ask; C/D unclaimed; cold replay refused; 0 patch/Program/Review/acceptance", end.Sub(start))
}
