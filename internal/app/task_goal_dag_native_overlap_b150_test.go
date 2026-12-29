//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Read the exact current original attachment plus both authoritative histories.
// In-flight reads are against the existing read-only Journal while TLS is parked;
// the separate Workflow/Task stores are cold. No Run enumeration by guessed ID.
func b150ObserveRoot(t *testing.T, ctx context.Context, item GoalDAGPreviewItemV1, graph, grant string) (Task, workflowsqlite.ColdWorkflowChainV1, domain.RunProjection, []domain.Event) {
	t.Helper()
	sc, hash, err := item.Scope.resolve()
	if err != nil {
		t.Fatal(err)
	}
	row, assignments, err := tasksqlite.ReadColdTask(ctx, sc.databasePath(hash), item.TaskID)
	if err != nil || len(assignments) != 0 || row.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || row.State != task.Active || row.Completion != nil || row.Revision != item.Plan.TaskRevision+2 || row.WorkflowBinding == nil || !row.WorkflowBinding.Attached || row.ValidateSchema() != nil {
		t.Fatalf("original attached Task unavailable: %v", err)
	}
	b := row.WorkflowBinding.GoalDAGClaim
	if b == nil || b.Attachment == nil || b.GraphDigest != graph || b.GrantDigest != grant || b.ChildTaskID != item.TaskID || b.MaxModelRequests != 5 {
		t.Fatal("wrong original DAG attachment")
	}
	a := b.Attachment
	path := workflowDBPath(item.Scope.StateDir, hash)
	pin, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	chain, err := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, pin, hash, workflow.ID(row.WorkflowBinding.WorkflowID), nil)
	if err != nil || len(chain.Events) != 2 || chain.Events[0].EventHash != a.CreatedEventHash || chain.Events[1].Type != workflow.EventStepStarted || chain.Snapshot == nil || chain.Snapshot.Finished || chain.Snapshot.GoalDAGClaimIntent == nil {
		t.Fatalf("original seq1/2 chain unavailable: %v", err)
	}
	marker := chain.Snapshot.GoalDAGClaimIntent
	if marker.WorkerRunID != a.WorkerRunID || marker.WorkerCreationEventID != a.WorkerCreationEventID || chain.Snapshot.SessionID != a.SessionID || marker.WorkerConfigFingerprint != a.WorkerConfigFingerprint {
		t.Fatal("Workflow marker identity differs")
	}
	attempts := chain.Snapshot.Attempts[taskWorkerStepID]
	if len(attempts) != 1 || string(attempts[0].RunID) != a.WorkerRunID || attempts[0].CreationEventID != a.WorkerCreationEventID || attempts[0].ConfigFingerprint != a.WorkerConfigFingerprint {
		t.Fatal("original Worker attempt not unique")
	}
	j, err := openReadOnlyJournalContext(ctx, item.Scope.StateDir, hash)
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	ids, err := j.RunIDs(ctx)
	if err != nil || !slices.Equal(ids, []domain.RunID{domain.RunID(a.WorkerRunID)}) {
		t.Fatalf("original singular run history: %v %v", ids, err)
	}
	run, events, err := readWorkflowAttempt(ctx, j, hash, a.SessionID, attempts[0])
	if err != nil || len(events) < 3 || events[0].Type != domain.EventRunCreated || events[0].EventID != a.WorkerCreationEventID {
		t.Fatalf("original native RunCreated missing: %v", err)
	}
	return row, chain, run, events
}

// This is native execution through the same-invocation private controller,
// not the standalone TLS harness. No patch approval, Program, Review, Task
// acceptance, or successor launch is granted by this test.
func TestB150NativeDAGTwoRootsOverlapAtAsk(t *testing.T) {
	f := newB139NativeFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	defer f.tls.openBarrier()
	f.tls.enabled.Store(true)
	type result struct {
		i   int
		o   goalDAGRootWorkerOutcomeV1
		err error
	}
	results := make(chan result, 2)
	// Parent claim admission is serialized: the current parent lock is
	// nonblocking. Start B only after A has physically entered its held model
	// request. This is concurrent execution, not concurrent claim mutation
	// or automatic retry of a failed claim.
	entered := map[string]bool{}
	for i := 0; i < 2; i++ {
		go func(i int) {
			o, err := f.service.runGoalDAGRootFirstWorkerV1(ctx, f.parent, f.preview.Plan, f.grant.GrantDigest, f.items[i], nil)
			results <- result{i, o, err}
		}(i)
		select {
		case role := <-f.tls.entered:
			if role != b139Roles[i] {
				t.Fatal("unexpected native role at barrier")
			}
			entered[role] = true
		case o := <-results:
			t.Fatalf("original controller ended before both physical requests entered: index=%d err=%v phase=%s", o.i, o.err, o.o.Phase)
		case <-ctx.Done():
			t.Fatal("native first Worker physical overlap not established")
		}
	}
	during := f.tls.snapshot()
	if !entered["A"] || !entered["B"] || during.Physical != 2 || during.Rejected != 0 || during.Constructed != 2 || !during.Roles["A"].Left.IsZero() || !during.Roles["B"].Left.IsZero() {
		t.Fatalf("two native requests not parked: %+v", during)
	}
	var roots [2]Task
	var heads [2]string
	var sends [2]domain.AttemptID
	for i := range roots {
		row, chain, run, events := b150ObserveRoot(t, ctx, f.items[i], f.preview.Digest, f.grant.GrantDigest)
		last := events[len(events)-1]
		if run.Terminal() || run.PendingApproval != nil || last.Type != domain.EventModelRequestStarted || last.AttemptID == nil {
			t.Fatal("original durable ModelRequestStarted not present before TLS release")
		}
		count := 0
		for _, e := range events {
			if e.Type == domain.EventModelRequestStarted {
				count++
			}
		}
		if count != 1 {
			t.Fatal("unexpected earlier model attempts")
		}
		roots[i], heads[i], sends[i] = row, chain.Events[1].EventHash, *last.AttemptID
	}
	if roots[0].ID == roots[1].ID || roots[0].WorkspaceHash == roots[1].WorkspaceHash || roots[0].WorkflowBinding.WorkflowID == roots[1].WorkflowBinding.WorkflowID || roots[0].WorkflowBinding.GoalDAGClaim.Attachment.WorkerRunID == roots[1].WorkflowBinding.GoalDAGClaim.Attachment.WorkerRunID || sends[0] == sends[1] {
		t.Fatal("original root identity collapsed")
	}
	f.tls.openBarrier()
	var done [2]result
	for range 2 {
		select {
		case r := <-results:
			done[r.i] = r
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	for i, r := range done {
		var waiting *ports.WaitingApprovalError
		m := roots[i].WorkflowBinding.GoalDAGClaim.Attachment
		if !errors.As(r.err, &waiting) || !r.o.ClaimRecorded || r.o.ClaimDigest != roots[i].WorkflowBinding.GoalDAGClaim.ClaimDigest || !r.o.Attachment.Attached || !r.o.Worker.AttemptRecorded || !r.o.Worker.RunObserved || r.o.Worker.RunPhase != "waiting_approval" || string(r.o.Worker.RunID) != m.WorkerRunID || r.o.Worker.StepStarted.EventHash != heads[i] {
			t.Fatalf("original controller did not park at Ask: %d phase=%s outcome=%+v err=%v", i, r.o.Phase, r.o.Worker, r.err)
		}
		row, chain, run, events := b150ObserveRoot(t, ctx, f.items[i], f.preview.Digest, f.grant.GrantDigest)
		if !reflect.DeepEqual(row, roots[i]) || chain.Events[1].EventHash != heads[i] || run.Phase() != "waiting_approval" || run.PendingApproval == nil || run.PendingApproval.OperationID != waiting.OperationID || run.PendingApproval.Fingerprint != waiting.Fingerprint || run.LastMutationSeq != 0 {
			t.Fatal("original parked Run drifted")
		}
		var attempts []domain.AttemptID
		var tools []string
		modelFinished, readStarted, readSucceeded, asked := 0, 0, 0, 0
		for _, e := range events {
			switch e.Type {
			case domain.EventModelRequestStarted:
				if e.AttemptID == nil {
					t.Fatal("empty attempt ID")
				}
				attempts = append(attempts, *e.AttemptID)
			case domain.EventModelResponseFinished:
				modelFinished++
			case domain.EventToolCallProposed:
				var p struct {
					ToolName string `json:"tool_name"`
				}
				if json.Unmarshal(e.Payload, &p) != nil {
					t.Fatal("invalid tool proposal")
				}
				tools = append(tools, p.ToolName)
			case domain.EventOperationStarted:
				if e.OperationID == nil || *e.OperationID == waiting.OperationID {
					t.Fatal("Ask operation started without approval")
				}
				readStarted++
			case domain.EventOperationSucceeded:
				readSucceeded++
			case domain.EventApprovalRequested:
				if e.OperationID == nil || *e.OperationID != waiting.OperationID {
					t.Fatal("wrong Ask operation")
				}
				asked++
			case domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1, domain.EventVerificationStarted, domain.EventVerificationCommandProposed, domain.EventRunCompleted, domain.EventSubagentDelegated:
				t.Fatalf("unapproved action/settlement: %s", e.Type)
			}
		}
		if len(attempts) != 2 || attempts[0] != sends[i] || attempts[0] == attempts[1] || modelFinished != 2 || !slices.Equal(tools, []string{"read_file", "apply_patch"}) || readStarted != 1 || readSucceeded != 1 || asked != 1 || string(waiting.RunID) != m.WorkerRunID {
			t.Fatalf("original read/Ask ledger invalid: attempts=%v tools=%v", attempts, tools)
		}
	}
	after := f.tls.snapshot()
	a, b := after.Roles["A"], after.Roles["B"]
	if after.Physical != 4 || after.Rejected != 0 || after.Constructed != 2 || a.Worker != 2 || b.Worker != 2 || a.Probe+b.Probe+a.Review+b.Review+a.Harness+b.Harness != 0 || after.Roles["C"].Worker+after.Roles["D"].Worker != 0 || !a.Entered.Before(b.Left) || !b.Entered.Before(a.Left) {
		t.Fatalf("physical overlap or count drift: %+v", after)
	}
	scopes := []TaskScope{f.parent}
	for _, item := range f.items {
		scopes = append(scopes, item.Scope)
	}
	before := goalDAGSnapshotV1(t, scopes...)
	cold := Service{NewProvider: f.tls.factory}
	for i, row := range roots {
		target := f.items[i+2]
		gate, err := cold.readGoalDAGDependencyGateV1(ctx, f.parent, f.preview.Plan, f.grant.GrantDigest, target, []goalDAGDependencySelectionV1{{Item: f.items[i], ClaimDigest: row.WorkflowBinding.GoalDAGClaim.ClaimDigest}})
		// Current prepared-only gate cannot produce an attached predecessor proof.
		// It must fail closed (not fabricate human acceptance or successor authority).
		if !errors.Is(err, ErrTaskConflict) || gate.Ready {
			t.Fatal("unaccepted root did not fail closed", err)
		}
		sc, hash, err := target.Scope.resolve()
		if err != nil {
			t.Fatal(err)
		}
		actual, assign, err := tasksqlite.ReadColdTask(ctx, sc.databasePath(hash), target.TaskID)
		if err != nil || len(assign) != 0 || actual.Revision != target.Plan.TaskRevision || actual.WorkflowBinding != nil || actual.Completion != nil {
			t.Fatal("dependent Task advanced without human acceptance", err)
		}
		path := filepath.Join(target.Scope.StateDir, "workspaces", safeWorkspaceDir(hash), "runs.db")
		if _, err = os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("dependent Run created")
		}
		if _, err = cold.runGoalDAGRootFirstWorkerV1(ctx, f.parent, f.preview.Plan, f.grant.GrantDigest, f.items[i], nil); err == nil {
			t.Fatal("cold original controller replay")
		}
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, scopes...)) || !reflect.DeepEqual(after, f.tls.snapshot()) {
		t.Fatal("cold rejected observations/replay mutated state or sent requests")
	}
	for i, role := range b139Roles {
		body, err := os.ReadFile(filepath.Join(f.items[i].Scope.Workspace, "marker.txt"))
		if err != nil || string(body) != b139Marker(role, false) {
			t.Fatal("unexpected marker side effect", err)
		}
	}
	f.executable.verify(t)
	overlapStart, overlapEnd := a.Entered, a.Left
	if b.Entered.After(overlapStart) {
		overlapStart = b.Entered
	}
	if b.Left.Before(overlapEnd) {
		overlapEnd = b.Left
	}
	t.Logf("two native original DAG roots physically overlapped %s; 4 TLS Worker requests, two read results, two exact pending patch Ask; 0 patch/Program/Review/acceptance/successor; duplicate cold controller refused", overlapEnd.Sub(overlapStart))
}
