package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func markedMemoryFixtureDraft(workspace string) (workflow.EventDraft, *workflow.GoalWorkerMemoryIntentV1) {
	digest := func(ch string) string { return "sha256:" + strings.Repeat(ch, 64) }
	taskID := domain.NewID("task")
	mark := &workflow.GoalWorkerMemoryIntentV1{PreparedRevision: 2, GoalSequenceDigest: digest("a"),
		ReferenceDigest: digest("b"), MaterialSHA256: digest("c"), MaterialBytes: 1200}
	p := workflow.RunCreatedPayload{
		Steps: []workflow.StepSpec{
			{ID: "worker", Kind: workflow.StepKindExecute, Index: 0, MaxAttempts: 1},
			{ID: "program", Kind: workflow.StepKindVerify, Index: 1, MaxAttempts: 1},
			{ID: "review", Kind: workflow.StepKindReview, Index: 2, MaxAttempts: 1},
			{ID: "accept", Kind: workflow.StepKindAccept, Index: 3, MaxAttempts: 1},
		}, PlanSHA256: digest("d"), ConfigFingerprint: digest("e"),
		TaskID: taskID, SessionID: domain.NewID("session"), AuthorizationSource: workflow.TaskWorkflowAuthorization,
		Definition: &workflow.DefinitionRef{ID: workflow.DefinitionID("wfl_task_plan_" + taskID), Revision: 1,
			Artifact: contract.Ref{SHA256: digest("f"), Bytes: 128, MediaType: "application/json"}},
		GoalWorkerMemoryIntent: mark,
	}
	return workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: workspace, Type: workflow.EventRunCreated,
		Payload: contract.MustEncodeRedactedJSON(p)}, mark
}

func TestGoalWorkerMemoryIntentSQLiteOrdinaryAndReservedCoexist(t *testing.T) {
	ctx := t.Context()
	f := makeDecisionDeliverySQLiteFixtureV1(t)
	_, store := decisionDeliverySQLiteOpenV1(t, f)
	workspace := f.events[0].WorkspaceHash
	draft, marker := markedMemoryFixtureDraft(workspace)
	created, err := store.Append(ctx, 0, draft)
	if err != nil || created.SchemaVersion != workflow.GoalWorkerMemoryIntentEventSchemaV1 {
		t.Fatalf("append marked ordinary root: %v", err)
	}
	run := domain.NewRunID()
	step := workflow.EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: workspace, Type: workflow.EventStepStarted,
		Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1,
			RunID: string(run), CreationEventID: domain.NewID("evt"), ConfigFingerprint: "sha256:" + strings.Repeat("a", 64)})}
	started, err := store.Append(ctx, 1, step)
	if err != nil || started.SchemaVersion != workflow.SchemaVersion {
		t.Fatalf("append first ordinary attempt after schema8 root: %v", err)
	}
	if err := store.Check(ctx); err != nil {
		t.Fatalf("check ordinary typed chain: %v", err)
	}
	loaded, err := store.Load(ctx, draft.WorkflowID)
	snapshot, projectErr := workflow.Project(loaded)
	if err != nil || projectErr != nil || !reflect.DeepEqual(snapshot.GoalWorkerMemoryIntent, marker) ||
		snapshot.StepRuns["worker"] != string(run) || len(loaded) != 2 {
		t.Fatalf("ordinary marked cold load failed: %v / %v", err, projectErr)
	}
	before := append([]workflow.Event(nil), loaded...)
	ids, err := store.ListInstances(ctx, workspace)
	if err != nil || len(ids) != 1 || ids[0] != draft.WorkflowID {
		t.Fatalf("ordinary instance index should include new root: %v", err)
	}
	// A real prior schema5 reservation remains distinct. The ordinary StepStarted
	// still participates in legacy overlap checking and never becomes a parallel claim.
	decisionDeliverySQLiteAppendV1(t, store, f, 0, 2)
	got, err := store.HasTaskParallelRunReservationV2(ctx, workspace, "run_fixture_a")
	if err != nil || !got {
		t.Fatalf("existing specialized reservation was not preserved: %v", err)
	}
	got, err = store.HasTaskParallelRunReservationV2(ctx, workspace, run)
	if err != nil || got {
		t.Fatalf("ordinary schema8 root/1 step was treated as reserved: %v", err)
	}
	loaded, err = store.Load(ctx, draft.WorkflowID)
	if err != nil || !reflect.DeepEqual(loaded, before) {
		t.Fatal("ordinary historical marker chain was rewritten by specialized reservation scan")
	}
	// Same actual reserved Run must not be claimed through another new ordinary root.
	distinct, _ := markedMemoryFixtureDraft(workspace)
	if _, err := store.Append(ctx, 0, distinct); err != nil {
		t.Fatal(err)
	}
	step.WorkflowID = distinct.WorkflowID
	step.Payload = mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1,
		RunID: "run_fixture_a", CreationEventID: domain.NewID("evt"), ConfigFingerprint: "sha256:" + strings.Repeat("a", 64)})
	if _, err := store.Append(ctx, 1, step); !errors.Is(err, workflow.ErrConflict) {
		t.Fatalf("new ordinary typed root bypassed reserved Run identity: %v", err)
	}
}

func TestGoalWorkerMemoryIntentSQLiteRejectsDamagedRoot(t *testing.T) {
	for _, corruption := range []string{"schema1 downgrade", "noncanonical timestamp", "payload TEXT", "payload oversize"} {
		t.Run(corruption, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "workflow.db")
			store, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			draft, _ := markedMemoryFixtureDraft("sha256:" + strings.Repeat("a", 64))
			created, err := store.Append(ctx, 0, draft)
			if err != nil {
				t.Fatal(err)
			}
			// These four mutations exist only in this isolated storage corruption fixture.
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			switch corruption {
			case "schema1 downgrade":
				created.SchemaVersion = workflow.SchemaVersion
				created.EventHash, err = workflow.ComputeEventHash(created)
				if err == nil {
					_, err = db.Exec("UPDATE workflow_events SET schema_version=?,event_hash=? WHERE workflow_id=? AND seq=1",
						created.SchemaVersion, created.EventHash, draft.WorkflowID)
				}
			case "noncanonical timestamp":
				_, err = db.Exec("UPDATE workflow_events SET occurred_at=? WHERE workflow_id=? AND seq=1", "2026-01-01T00:00:00+00:00", draft.WorkflowID)
			case "payload TEXT":
				_, err = db.Exec("UPDATE workflow_events SET payload_json=CAST(payload_json AS TEXT) WHERE workflow_id=? AND seq=1", draft.WorkflowID)
			case "payload oversize":
				_, err = db.Exec("UPDATE workflow_events SET payload_json=? WHERE workflow_id=? AND seq=1",
					[]byte(strings.Repeat("a", workflow.MaxGoalWorkerMemoryIntentPayloadBytes+1)), draft.WorkflowID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Load(ctx, draft.WorkflowID); !errors.Is(err, ErrPersistedContent) {
				t.Fatalf("damaged new root returned ordinary Load: %v", err)
			}
			if err := store.Check(ctx); err == nil {
				t.Fatal("damaged new root passed check")
			}
			ordinary := workflow.EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash,
				Type: workflow.EventWorkflowPaused, Payload: mustPayload(t, workflow.ControlPayload{Reason: "isolated explicit pause"})}
			if _, err := store.Append(ctx, 1, ordinary); !errors.Is(err, ErrPersistedContent) {
				t.Fatalf("damaged new root accepted later ordinary append: %v", err)
			}
			var count int
			if err := db.QueryRow("SELECT count(*) FROM workflow_events WHERE workflow_id=?", draft.WorkflowID).Scan(&count); err != nil || count != 1 {
				t.Fatalf("damaged new root mutated append history: %v", err)
			}
		})
	}
}
