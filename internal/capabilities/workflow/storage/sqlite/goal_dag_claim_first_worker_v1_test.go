package sqlite

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func firstWorkerFixtureV1(t *testing.T) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1) {
	t.Helper()
	return firstWorkerFixtureV1WithPartition(t, false)
}

func firstWorkerFixtureV1WithPartition(t *testing.T, partitioned bool) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1) {
	t.Helper()
	var path string
	var draft workflow.EventDraft
	var definition []byte
	if partitioned {
		path, draft, definition = b173StorageDefinitionFixture(t, "canonical")
	} else {
		path, draft, definition = dagMarkerFixtureV1(t)
	}
	created, err := AppendGoalDAGClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft, definition)
	if err != nil {
		t.Fatal(err)
	}
	var p workflow.RunCreatedPayload
	if err := json.Unmarshal(created.Payload, &p); err != nil {
		t.Fatal(err)
	}
	marker := p.GoalDAGClaimIntent
	draft.Type = workflow.EventStepStarted
	draft.Payload = mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: marker.WorkerRunID, CreationEventID: marker.WorkerCreationEventID, ConfigFingerprint: marker.WorkerConfigFingerprint})
	draft.OccurredAt = created.OccurredAt.Add(time.Second)
	return path, draft, definition, ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash}
}

func TestGoalDAGFirstWorkerV1ExactOnce(t *testing.T) {
	path, draft, definition, head := firstWorkerFixtureV1(t)
	pin := coldWorkflowInfoV1(t, path)
	event, err := AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, pin, head, draft, definition)
	if err != nil || event.Seq != 2 || event.PrevHash != head.EventHash || event.SchemaVersion != workflow.SchemaVersion {
		t.Fatal(event, err)
	}
	current := coldWorkflowInfoV1(t, path)
	cold, err := ReadColdWorkflowChainV1(t.Context(), path, current, draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 2, EventHash: event.EventHash})
	if err != nil || len(cold.Events) != 2 || cold.Events[0].EventHash != head.EventHash || cold.Snapshot.GoalDAGClaimIntent == nil || cold.Snapshot.StepRuns["worker"] != cold.Snapshot.GoalDAGClaimIntent.WorkerRunID {
		t.Fatal(cold, err)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if _, err := AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, current, head, draft, definition); err == nil {
		t.Fatal("replayed seq1")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("rejected replay mutated scope")
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Append(t.Context(), 2, draft); !errors.Is(err, workflow.ErrConflict) {
		t.Fatal("generic reserved update", err)
	}
}

func TestGoalDAGFirstWorkerV1InvalidNoWrite(t *testing.T) {
	for _, name := range []string{"wrong head", "wrong sequence", "wrong workspace", "wrong workflow", "wrong run", "wrong creation", "wrong config", "wrong attempt", "wrong step", "extra payload", "earlier time", "definition drift", "index drift", "trigger", "corrupt original", "foreign pin", "legacy collision", "specialized run collision", "specialized creation collision", "malformed specialized chain"} {
		t.Run(name, func(t *testing.T) {
			path, draft, definition, head := firstWorkerFixtureV1(t)
			pin := coldWorkflowInfoV1(t, path)
			var p workflow.StepStartedPayload
			if err := json.Unmarshal(draft.Payload, &p); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "wrong head":
				head.EventHash = strings.Repeat("e", 64)
			case "wrong sequence":
				head.Sequence = 2
			case "wrong workspace":
				draft.WorkspaceHash = dagMarkerDigestV1("f")
			case "wrong workflow":
				draft.WorkflowID = workflow.GoalDAGClaimWorkflowIDV1(dagMarkerDigestV1("f"))
			case "wrong run":
				p.RunID = string(domain.NewRunID())
			case "wrong creation":
				p.CreationEventID = domain.NewID("evt")
			case "wrong config":
				p.ConfigFingerprint = dagMarkerDigestV1("e")
			case "wrong attempt":
				p.Attempt = 2
			case "wrong step":
				p.StepID = "program"
			case "definition drift":
				definition = append(definition, ' ')
			case "index drift":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE workflow_definitions SET artifact_sha256=?`, dagMarkerDigestV1("f"))
			case "trigger":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `CREATE TRIGGER bad AFTER INSERT ON workflow_events BEGIN SELECT 1; END`)
			case "corrupt original":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE workflow_events SET event_hash=?`, strings.Repeat("e", 64))
			case "earlier time":
				draft.OccurredAt = draft.OccurredAt.Add(-2 * time.Second)
			case "foreign pin":
				other := newColdWorkflowFixtureV1(t)
				pin = coldWorkflowInfoV1(t, other.path)
			case "specialized run collision", "specialized creation collision", "malformed specialized chain":
				_, claim := builderRootsSQLiteFixture(t)
				raw, err := json.Marshal(claim.Draft)
				if err != nil {
					t.Fatal(err)
				}
				reviewed, err := workflow.ReviewBuilderDraft(draft.WorkspaceHash, "Check two actual sources", raw)
				if err != nil {
					t.Fatal(err)
				}
				claim.DraftDigest, claim.IntentDigest, claim.Draft = reviewed.Digest, reviewed.IntentDigest, reviewed.Draft
				if name == "specialized run collision" {
					claim.Claims[0].RunID = domain.RunID(p.RunID)
				}
				if name == "specialized creation collision" {
					claim.Claims[0].CreationEventID = p.CreationEventID
				}
				claim.ReviewDigest, err = workflow.BuilderAgentParallelReviewDigestV1(draft.WorkspaceHash, claim)
				if err != nil {
					t.Fatal(err)
				}
				at, err := time.Parse(time.RFC3339Nano, claim.ReviewedAt)
				if err != nil {
					t.Fatal(err)
				}
				e, err := workflow.NewBuilderAgentParallelRootsEventV1(draft.WorkspaceHash, claim, at)
				if err != nil {
					t.Fatal(err)
				}
				if name == "malformed specialized chain" {
					e.EventHash = strings.Repeat("e", 64)
				}
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, e.WorkflowID, e.WorkspaceHash, e.Seq, e.EventID, e.SchemaVersion, e.OccurredAt.Format(time.RFC3339Nano), e.Type, []byte(e.Payload), e.PrevHash, e.EventHash)
			case "legacy collision":
				other := workflow.NewID()
				e, err := workflow.NewEvent(workflow.EventDraft{WorkflowID: other, WorkspaceHash: draft.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: draft.OccurredAt, Payload: draft.Payload}, 2, strings.Repeat("e", 64))
				if err != nil {
					t.Fatal(err)
				}
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, e.WorkflowID, e.WorkspaceHash, e.Seq, e.EventID, e.SchemaVersion, e.OccurredAt.Format(time.RFC3339Nano), e.Type, []byte(e.Payload), e.PrevHash, e.EventHash)
			}
			draft.Payload = mustPayload(t, p)
			if name == "extra payload" {
				draft.Payload = append(draft.Payload[:len(draft.Payload)-1], []byte(`,"unreviewed":true}`)...)
			}
			if name != "foreign pin" {
				pin = coldWorkflowInfoV1(t, path)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			event, err := AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, pin, head, draft, definition)
			if err == nil || event.EventID != "" {
				t.Fatal("invalid bind accepted", event, err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("rejected bind mutated scope")
			}
		})
	}
}
