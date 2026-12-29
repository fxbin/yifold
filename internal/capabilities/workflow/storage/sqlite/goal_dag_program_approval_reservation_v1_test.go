package sqlite

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

type programApprovalReservationFixtureV1 struct {
	path                            string
	id                              workflow.ID
	workspace                       string
	head                            ColdWorkflowHeadV1
	workerRun, programRun           domain.RunID
	workerCreation, programCreation string
}

func newProgramApprovalReservationFixtureV1(t *testing.T) programApprovalReservationFixtureV1 {
	t.Helper()
	path, draft, definition, head, events, output, program := programStartedFixtureV1(t)
	e, err := AppendGoalDAGClaimProgramStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, events, output, program)
	if err != nil {
		t.Fatal(err)
	}
	head = ColdWorkflowHeadV1{Sequence: 4, EventHash: e.EventHash}
	chain, err := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
	if err != nil {
		t.Fatal(err)
	}
	m := chain.Snapshot.GoalDAGClaimIntent
	var p workflow.StepStartedPayload
	if err = json.Unmarshal(e.Payload, &p); err != nil {
		t.Fatal(err)
	}
	return programApprovalReservationFixtureV1{path, draft.WorkflowID, draft.WorkspaceHash, head, domain.RunID(m.WorkerRunID), domain.RunID(p.RunID), m.WorkerCreationEventID, p.CreationEventID}
}
func (f programApprovalReservationFixtureV1) require(t *testing.T, pin os.FileInfo) error {
	t.Helper()
	return RequireColdGoalDAGProgramReservationV1(t.Context(), f.path, pin, f.workspace, f.id, f.head, f.workerRun, f.workerCreation, f.programRun, f.programCreation)
}
func approvalReservationInjectEventV1(t *testing.T, path string, e workflow.Event) {
	t.Helper()
	coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, e.WorkflowID, e.WorkspaceHash, e.Seq, e.EventID, e.SchemaVersion, e.OccurredAt.Format(time.RFC3339Nano), e.Type, []byte(e.Payload), e.PrevHash, e.EventHash)
}

func TestGoalDAGProgramApprovalReservationV1Exact(t *testing.T) {
	f := newProgramApprovalReservationFixtureV1(t)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	pin := coldWorkflowInfoV1(t, f.path)
	if e := f.require(t, pin); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("read mutated scope")
	}
	for _, name := range []string{"wrong head", "wrong sequence", "wrong Worker run", "wrong Worker creation", "wrong Program run", "wrong Program creation", "foreign pin", "foreign workspace"} {
		t.Run(name, func(t *testing.T) {
			altered := f
			selected := pin
			switch name {
			case "wrong head":
				altered.head.EventHash = strings.Repeat("f", 64)
			case "wrong sequence":
				altered.head.Sequence = 3
			case "wrong Worker run":
				altered.workerRun = domain.NewRunID()
			case "wrong Worker creation":
				altered.workerCreation = domain.NewID("evt")
			case "wrong Program run":
				altered.programRun = domain.NewRunID()
			case "wrong Program creation":
				altered.programCreation = domain.NewID("evt")
			case "foreign pin":
				other := newColdWorkflowFixtureV1(t)
				selected = coldWorkflowInfoV1(t, other.path)
			case "foreign workspace":
				altered.workspace = dagMarkerDigestV1("f")
			}
			if e := altered.require(t, selected); e == nil {
				t.Fatal("invalid original owner accepted")
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
				t.Fatal("rejected read mutated scope")
			}
		})
	}
}

func TestGoalDAGProgramApprovalReservationV1PostBindCollisions(t *testing.T) {
	for _, name := range []string{"legacy Worker run", "legacy Worker creation", "legacy Program run", "legacy Program creation", "specialized Program run", "specialized Program creation", "malformed reserved prefix", "foreign workspace history", "unrelated same workspace"} {
		t.Run(name, func(t *testing.T) {
			f := newProgramApprovalReservationFixtureV1(t)
			if strings.HasPrefix(name, "specialized") {
				_, claim := builderRootsSQLiteFixture(t)
				body, e := json.Marshal(claim.Draft)
				if e != nil {
					t.Fatal(e)
				}
				reviewed, e := workflow.ReviewBuilderDraft(f.workspace, "Check two actual sources", body)
				if e != nil {
					t.Fatal(e)
				}
				claim.DraftDigest, claim.IntentDigest, claim.Draft = reviewed.Digest, reviewed.IntentDigest, reviewed.Draft
				if name == "specialized Program run" {
					claim.Claims[0].RunID = f.programRun
				} else {
					claim.Claims[0].CreationEventID = f.programCreation
				}
				claim.ReviewDigest, e = workflow.BuilderAgentParallelReviewDigestV1(f.workspace, claim)
				if e != nil {
					t.Fatal(e)
				}
				at, e := time.Parse(time.RFC3339Nano, claim.ReviewedAt)
				if e != nil {
					t.Fatal(e)
				}
				event, e := workflow.NewBuilderAgentParallelRootsEventV1(f.workspace, claim, at)
				if e != nil {
					t.Fatal(e)
				}
				approvalReservationInjectEventV1(t, f.path, event)
			} else {
				p := workflow.StepStartedPayload{StepID: "prepare", Attempt: 1, RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), ConfigFingerprint: dagMarkerDigestV1("a")}
				workspace := f.workspace
				switch name {
				case "legacy Worker run":
					p.RunID = string(f.workerRun)
				case "legacy Worker creation":
					p.CreationEventID = f.workerCreation
				case "legacy Program run":
					p.RunID = string(f.programRun)
				case "legacy Program creation":
					p.CreationEventID = f.programCreation
				case "foreign workspace history":
					workspace = dagMarkerDigestV1("f")
				}
				event, e := workflow.NewEvent(workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: workspace, Type: workflow.EventStepStarted, OccurredAt: time.Now().UTC(), Payload: mustPayload(t, p)}, 2, strings.Repeat("f", 64))
				if e != nil {
					t.Fatal(e)
				}
				if name == "malformed reserved prefix" {
					event.WorkflowID = workflow.ID(workflow.GoalDAGClaimWorkflowIDPrefixV1 + "malformed")
					event.EventHash, e = workflow.ComputeEventHash(event)
					if e != nil {
						t.Fatal(e)
					}
				}
				approvalReservationInjectEventV1(t, f.path, event)
			}
			pin := coldWorkflowInfoV1(t, f.path)
			before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
			// Old B166 selected-chain authority can still read the exact original
			// seq4 prefix after independent injected conflicting reserved history.
			old, e := ReadColdWorkflowChainV1(t.Context(), f.path, pin, f.workspace, f.id, &f.head)
			if e != nil || len(old.Events) != 4 {
				t.Fatal("old selected chain unexpectedly rejects independent conflicting history", e)
			}
			e = f.require(t, pin)
			if (name == "unrelated same workspace") != (e == nil) {
				t.Fatal("unexpected shared owner proof outcome", e)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
				t.Fatal("shared proof changed original state")
			}
		})
	}
}

func TestGoalDAGProgramApprovalReservationV1MalformedOrHot(t *testing.T) {
	for _, name := range []string{"extra schema trigger", "changed definition index", "nonempty WAL", "orphan SHM", "missing DB"} {
		t.Run(name, func(t *testing.T) {
			f := newProgramApprovalReservationFixtureV1(t)
			selected := coldWorkflowInfoV1(t, f.path)
			switch name {
			case "extra schema trigger":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: f.path}, `CREATE TRIGGER bad AFTER INSERT ON workflow_events BEGIN SELECT 1; END`)
				selected = coldWorkflowInfoV1(t, f.path)
			case "changed definition index":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: f.path}, `UPDATE workflow_definitions SET artifact_sha256=?`, dagMarkerDigestV1("f"))
				selected = coldWorkflowInfoV1(t, f.path)
			case "nonempty WAL":
				if e := os.WriteFile(f.path+"-wal", []byte("synthetic hot WAL"), 0600); e != nil {
					t.Fatal(e)
				}
			case "orphan SHM":
				if e := os.WriteFile(f.path+"-shm", []byte("synthetic orphan"), 0600); e != nil {
					t.Fatal(e)
				}
			case "missing DB":
				f.path = filepath.Join(filepath.Dir(f.path), "missing.db")
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
			if e := f.require(t, selected); e == nil {
				t.Fatal("invalid or hot owner proof accepted")
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
				t.Fatal("rejected proof mutated scope")
			}
		})
	}
}
