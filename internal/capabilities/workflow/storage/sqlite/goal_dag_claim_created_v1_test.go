package sqlite

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestGoalDAGReservedGenericAppendV1(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "workflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := workflow.ID("wf_goal_dag_claim_v1_" + strings.Repeat("a", 64))
	draft := workflow.EventDraft{WorkflowID: id, WorkspaceHash: "sha256:" + strings.Repeat("b", 64), Type: workflow.EventRunCreated, Payload: mustPayload(t, workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "ordinary", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: "legacy-plan", ConfigFingerprint: "legacy-config", AuthorizationSource: "user-explicit"})}
	if _, err := store.Append(t.Context(), 0, draft); !errors.Is(err, workflow.ErrConflict) {
		t.Fatalf("reserved DAG identity accepted by generic create: %v", err)
	}
	events, err := store.Load(t.Context(), id)
	if err != nil || len(events) != 0 {
		t.Fatal("generic reserved create wrote chain", events, err)
	}
}

func dagMarkerDigestV1(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func dagMarkerFixtureV1(t *testing.T) (string, workflow.EventDraft, []byte) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "workflow.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	taskID := domain.NewID("task")
	hash := dagMarkerDigestV1("a")
	criteria, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: "child", Statement: "Synthetic fixed check", Required: true, Checks: []string{"check"}}})
	if err != nil {
		t.Fatal(err)
	}
	def, err := workflow.NewDefinition(hash, workflow.DefinitionDraft{ID: workflow.DefinitionID("wfl_task_plan_" + taskID), Name: "Synthetic reviewed Workflow", Verification: &criteria, Nodes: []workflow.Node{{ID: "worker", Kind: workflow.StepKindExecute, Prompt: "synthetic worker", MaxAttempts: 1}, {ID: "program", Kind: workflow.StepKindVerify, Inputs: []string{"worker"}, MaxAttempts: 1}, {ID: "review", Kind: workflow.StepKindReview, MaxAttempts: 1}, {ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1}}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	def.MaxModelRequests = 4
	body, err := json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	ref := workflow.DefinitionRef{ID: def.ID, Revision: def.Revision, Artifact: contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(body)), Bytes: int64(len(body)), MediaType: "application/json"}}
	if err := store.SaveDefinition(t.Context(), hash, ref, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	steps := []workflow.StepSpec{{ID: "worker", Kind: workflow.StepKindExecute, Index: 0, MaxAttempts: 1}, {ID: "program", Kind: workflow.StepKindVerify, Index: 1, Inputs: []string{"worker"}, MaxAttempts: 1}, {ID: "review", Kind: workflow.StepKindReview, Index: 2, MaxAttempts: 1}, {ID: "accept", Kind: workflow.StepKindAccept, Index: 3, MaxAttempts: 1}}
	m := &workflow.GoalDAGClaimIntentV1{Version: 1, GoalID: domain.NewID("task"), GoalRevision: 1, ParentScopeDigest: dagMarkerDigestV1("1"), GraphDigest: dagMarkerDigestV1("2"), GrantDigest: dagMarkerDigestV1("3"), NodeDigest: dagMarkerDigestV1("4"), ClaimDigest: dagMarkerDigestV1("5"), GoalCriterionID: "parent", ChildCriterionID: "child", ChildTaskID: taskID, ChildTaskRevision: 1, PreparedRevision: 2, PreparedTaskDigest: dagMarkerDigestV1("6"), BindingDigest: dagMarkerDigestV1("7"), ChildPhysicalScopeDigest: dagMarkerDigestV1("8"), ReviewedPlanDigest: dagMarkerDigestV1("9"), MaxModelRequests: 4, WorkerRunID: string(domain.NewRunID()), WorkerCreationEventID: domain.NewID("evt"), WorkerConfigFingerprint: dagMarkerDigestV1("c")}
	cfg := dagMarkerDigestV1("b")
	p := workflow.RunCreatedPayload{Steps: steps, PlanSHA256: workflow.GoalDAGClaimPlanSHA256V1(steps, ref.Artifact.SHA256, cfg), ConfigFingerprint: cfg, AuthorizationSource: workflow.TaskWorkflowAuthorization, Definition: &ref, TaskID: taskID, SessionID: domain.NewID("session"), GoalDAGClaimIntent: m}
	return path, workflow.EventDraft{WorkflowID: workflow.GoalDAGClaimWorkflowIDV1(m.ClaimDigest), WorkspaceHash: hash, Type: workflow.EventRunCreated, OccurredAt: time.Now().UTC(), Payload: mustPayload(t, p)}, body
}

func TestGoalDAGClaimCreatedV1ExactAppendAndGenericExclusion(t *testing.T) {
	path, draft, body := dagMarkerFixtureV1(t)
	info := coldWorkflowInfoV1(t, path)
	event, err := AppendGoalDAGClaimCreatedV1(t.Context(), path, info, draft, body)
	if err != nil || event.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || event.Seq != 1 {
		t.Fatal(event, err)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	current := coldWorkflowInfoV1(t, path)
	cold, err := ReadColdWorkflowChainV1(t.Context(), path, current, draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: event.EventHash})
	if err != nil || cold.Snapshot.GoalDAGClaimIntent == nil || len(cold.Events) != 1 {
		t.Fatal(cold, err)
	}
	if _, err := AppendGoalDAGClaimCreatedV1(t.Context(), path, current, draft, body); err == nil {
		t.Fatal("creation repeated")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold read or rejected duplicate mutated state")
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m := cold.Snapshot.GoalDAGClaimIntent
	if _, err := store.Append(t.Context(), 1, workflow.EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash, Type: workflow.EventStepStarted, Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint})}); !errors.Is(err, workflow.ErrConflict) {
		t.Fatal("generic reserved update accepted", err)
	}
	ordinary := workflow.NewID()
	appendCreated(t, store, ordinary, draft.WorkspaceHash)
	for _, start := range []workflow.StepStartedPayload{{StepID: "prepare", RunID: m.WorkerRunID, CreationEventID: domain.NewID("evt")}, {StepID: "prepare", RunID: string(domain.NewRunID()), CreationEventID: m.WorkerCreationEventID}} {
		if _, err := store.Append(t.Context(), 1, workflow.EventDraft{WorkflowID: ordinary, WorkspaceHash: draft.WorkspaceHash, Type: workflow.EventStepStarted, Payload: mustPayload(t, start)}); !errors.Is(err, workflow.ErrConflict) {
			t.Fatal("generic ordinary borrowed reserved Run identity", err)
		}
	}
	if rows, err := store.Load(t.Context(), draft.WorkflowID); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
}

func TestGoalDAGClaimCreatedV1RejectsPinnedSchemaAndDefinitionDrift(t *testing.T) {
	for _, name := range []string{"changed definition bytes", "wrong index", "extra trigger", "missing DB", "foreign physical pin", "second DAG in scope"} {
		t.Run(name, func(t *testing.T) {
			path, draft, body := dagMarkerFixtureV1(t)
			pin := coldWorkflowInfoV1(t, path)
			switch name {
			case "changed definition bytes":
				body = append(body, []byte(" ")...)
			case "wrong index":
				f := coldWorkflowFixtureV1{path: path}
				coldWorkflowEditV1(t, f, `UPDATE workflow_definitions SET artifact_sha256=?`, dagMarkerDigestV1("f"))
				pin = coldWorkflowInfoV1(t, path)
			case "extra trigger":
				f := coldWorkflowFixtureV1{path: path}
				coldWorkflowEditV1(t, f, `CREATE TRIGGER bad AFTER INSERT ON workflow_events BEGIN SELECT 1; END`)
				pin = coldWorkflowInfoV1(t, path)
			case "missing DB":
				path = filepath.Join(filepath.Dir(path), "absent.db")
			case "foreign physical pin":
				other := newColdWorkflowFixtureV1(t)
				pin = coldWorkflowInfoV1(t, other.path)
			case "second DAG in scope":
				if _, err := AppendGoalDAGClaimCreatedV1(t.Context(), path, pin, draft, body); err != nil {
					t.Fatal(err)
				}
				pin = coldWorkflowInfoV1(t, path)
				var p workflow.RunCreatedPayload
				if json.Unmarshal(draft.Payload, &p) != nil {
					t.Fatal("payload")
				}
				p.GoalDAGClaimIntent.ClaimDigest = dagMarkerDigestV1("f")
				draft.WorkflowID = workflow.GoalDAGClaimWorkflowIDV1(p.GoalDAGClaimIntent.ClaimDigest)
				draft.Payload = mustPayload(t, p)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if _, err := AppendGoalDAGClaimCreatedV1(t.Context(), path, pin, draft, body); err == nil {
				t.Fatal("invalid creation accepted")
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("rejected creation mutated existing state")
			}
			if name == "missing DB" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("created missing DB")
				}
			}
		})
	}
}
