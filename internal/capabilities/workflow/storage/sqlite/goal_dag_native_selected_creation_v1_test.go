package sqlite

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b240SelectedFixture(t *testing.T) (string, workflow.EventDraft, []byte) {
	t.Helper()
	return b240SelectedFixturePolicy(t, 4, workflow.CapabilityProfileFileEditOnly, 0)
}
func b240SelectedFixturePolicy(t *testing.T, cap uint64, profile string, wait uint64) (string, workflow.EventDraft, []byte) {
	t.Helper()
	path, d, body := dagMarkerFixtureV1(t)
	var p workflow.RunCreatedPayload
	var def workflow.Definition
	if e := json.Unmarshal(d.Payload, &p); e != nil {
		t.Fatal(e)
	}
	if e := json.Unmarshal(body, &def); e != nil {
		t.Fatal(e)
	}
	previous := def.Revision
	def.Revision++
	def.Nodes[0].CapabilityProfile = profile
	def.ApprovalWaitSeconds = wait
	body, e := json.Marshal(def)
	if e != nil {
		t.Fatal(e)
	}
	ref := workflow.DefinitionRef{ID: def.ID, Revision: def.Revision, Artifact: contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(body)), Bytes: int64(len(body)), MediaType: "application/json"}}
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = store.SaveDefinition(t.Context(), d.WorkspaceHash, ref, previous); e != nil {
		store.Close()
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	p.Definition = &ref
	p.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(p.Steps, ref.Artifact.SHA256, p.ConfigFingerprint)
	m := p.GoalDAGClaimIntent
	now := time.Now().UTC()
	d.OccurredAt = now
	manifest, roster, grant, pin := dagMarkerDigestV1("d"), dagMarkerDigestV1("e"), dagMarkerDigestV1("f"), dagMarkerDigestV1("7")
	prevHash, head := dagMarkerDigestV1("b"), dagMarkerDigestV1("9")
	claimed := now.Add(-3 * time.Second)
	claim, err := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-claim.v1", struct {
		MandateDigest, GraphDigest, NodeDigest string
		TaskID                                 string
		Sequence                               uint64
		At                                     time.Time
	}{m.GrantDigest, m.GraphDigest, m.NodeDigest, m.ChildTaskID, 4, claimed})
	if err != nil {
		t.Fatal(err)
	}
	m.ClaimDigest = claim
	d.WorkflowID = workflow.GoalDAGClaimWorkflowIDV1(claim)
	claimHash, err := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-event.v1", struct {
		Sequence     uint64    `json:"sequence"`
		PreviousHash string    `json:"previous_hash"`
		Kind         string    `json:"kind"`
		TaskID       string    `json:"task_id"`
		NodeDigest   string    `json:"node_digest"`
		ClaimDigest  string    `json:"claim_digest"`
		At           time.Time `json:"at"`
		EventHash    string    `json:"event_hash"`
	}{4, prevHash, "claim", m.ChildTaskID, m.NodeDigest, m.ClaimDigest, claimed, ""})
	if err != nil {
		t.Fatal(err)
	}
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: d.WorkspaceHash, TaskID: m.ChildTaskID, TaskRevision: m.ChildTaskRevision + 2, SessionID: p.SessionID, RunID: m.WorkerRunID, Role: "worker", ConfigFingerprint: m.WorkerConfigFingerprint, ToolManifestDigest: manifest}
	coord, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              contract.ScopedPermissionSubjectV1
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{subject, m.WorkerCreationEventID, m.NodeDigest, m.ChildPhysicalScopeDigest, m.ReviewedPlanDigest, cap})
	if e != nil {
		t.Fatal(e)
	}
	selection, e := canonicaljson.Fingerprint("yifold.goal-dag.native-selected-claim.v1", struct {
		Mode                                                                                                     string
		ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
	}{"scoped_only", m.GrantDigest, head, m.ClaimDigest, claimHash, m.GraphDigest, m.NodeDigest, roster, coord, grant, ""})
	if e != nil {
		t.Fatal(e)
	}
	m.GoalDAGNativeSelectedClaimV1 = workflow.GoalDAGNativeSelectedClaimV1{BindingMode: workflow.GoalDAGNativeSelectedBindingModeV1, SelectedMode: workflow.GoalDAGNativeScopedOnlyModeV1, SelectionDigest: selection, ParentMandateDigest: m.GrantDigest, ClaimSequence: 4, ClaimPreviousHash: prevHash, ClaimEventHash: claimHash, ClaimedAt: now.Add(-3 * time.Second).Format(time.RFC3339Nano), ObservedParentSequence: 5, ObservedParentRevision: m.GoalRevision + 6, ObservedParentHead: head, ObservedParentUpdatedAt: now.Add(-2 * time.Second).Format(time.RFC3339Nano), PreparedAt: now.Add(-time.Second).Format(time.RFC3339Nano), ExpiresAt: now.Add(time.Minute).Format(time.RFC3339Nano), RosterDigest: roster, NativeCoordinateDigest: coord, ScopedGrantDigest: grant, ScopedPermissionPinDigest: pin, WorkerRole: "worker", WorkerToolManifestDigest: manifest, WorkerMaxModelRequests: cap}
	d.Payload = mustPayload(t, p)
	return path, d, body
}

func TestGoalDAGNativeSelectedCreationB240OldRoutesHold(t *testing.T) {
	t.Run("old create", func(t *testing.T) {
		path, d, body := b240SelectedFixture(t)
		before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
		if _, e := AppendGoalDAGClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, body); e == nil {
			t.Error("old creation appended native selected marker")
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
			t.Error("old creation mutated original Workflow DB")
		}
	})
	t.Run("old Worker bind", func(t *testing.T) {
		path, d, body := b240SelectedFixture(t)
		created, e := AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, body)
		if e != nil {
			t.Fatal("selected fixture creation", e)
		}
		var p workflow.RunCreatedPayload
		if e = json.Unmarshal(d.Payload, &p); e != nil {
			t.Fatal(e)
		}
		m := p.GoalDAGClaimIntent
		started := workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: time.Now().UTC(), Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint})}
		before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
		if _, e = AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, coldWorkflowInfoV1(t, path), ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash}, started, body); e == nil {
			t.Error("old first Worker bind advanced native selected marker before cohort birth barrier")
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
			t.Error("old Worker bind mutated original Workflow DB")
		}
	})
}

func TestGoalDAGNativeSelectedCreationB240ExactAppendAndReservation(t *testing.T) {
	path, d, body := b240SelectedFixture(t)
	ev, e := AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, body)
	if e != nil || ev.Seq != 1 || ev.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 {
		t.Fatal("selected creation", e)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	pin := coldWorkflowInfoV1(t, path)
	head := ColdWorkflowHeadV1{Sequence: 1, EventHash: ev.EventHash}
	c, e := ReadColdWorkflowChainV1(t.Context(), path, pin, d.WorkspaceHash, d.WorkflowID, &head)
	if e != nil || len(c.Events) != 1 || !reflect.DeepEqual(c.Events[0], ev) || c.Snapshot.GoalDAGClaimIntent == nil || !c.Snapshot.GoalDAGClaimIntent.HasNativeSelectedClaimV1() {
		t.Fatal("exact cold native marker", e)
	}
	m := c.Snapshot.GoalDAGClaimIntent
	if e = RequireColdGoalDAGFirstWorkerReservationV1(t.Context(), path, pin, d.WorkspaceHash, d.WorkflowID, head, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); e != nil {
		t.Fatal("both original coordinates not reserved", e)
	}
	if _, e = AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, pin, d, body); e == nil {
		t.Fatal("selected creation replay")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold/replay mutation")
	}
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	start := workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: time.Now().UTC(), Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint})}
	if _, e = store.Append(t.Context(), 1, start); e == nil {
		store.Close()
		t.Fatal("generic selected update")
	}
	ordinary := workflow.NewID()
	appendCreated(t, store, ordinary, d.WorkspaceHash)
	for _, x := range []workflow.StepStartedPayload{{StepID: "prepare", RunID: m.WorkerRunID, CreationEventID: domain.NewID("evt")}, {StepID: "prepare", RunID: string(domain.NewRunID()), CreationEventID: m.WorkerCreationEventID}} {
		if _, e = store.Append(t.Context(), 1, workflow.EventDraft{WorkflowID: ordinary, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventStepStarted, Payload: mustPayload(t, x)}); e == nil {
			store.Close()
			t.Fatal("generic borrowed selected coordinates")
		}
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
}

func TestGoalDAGNativeSelectedCreationB240DefinitionAndIngressFence(t *testing.T) {
	for _, kind := range []string{"legacy marker to native ingress", "coherent wrong stage cap", "coherent ordinary profile", "coherent approval wait", "foreign pin", "changed artifact bytes", "preexisting history"} {
		t.Run(kind, func(t *testing.T) {
			var path string
			var d workflow.EventDraft
			var body []byte
			switch kind {
			case "legacy marker to native ingress":
				path, d, body = dagMarkerFixtureV1(t)
			case "coherent wrong stage cap":
				path, d, body = b240SelectedFixturePolicy(t, 3, workflow.CapabilityProfileFileEditOnly, 0)
			case "coherent ordinary profile":
				path, d, body = b240SelectedFixturePolicy(t, 4, "", 0)
			case "coherent approval wait":
				path, d, body = b240SelectedFixturePolicy(t, 4, workflow.CapabilityProfileFileEditOnly, 30)
			default:
				path, d, body = b240SelectedFixture(t)
			}
			pin := coldWorkflowInfoV1(t, path)
			switch kind {
			case "foreign pin":
				other, _, _ := dagMarkerFixtureV1(t)
				pin = coldWorkflowInfoV1(t, other)
			case "changed artifact bytes":
				body = append(body, ' ')
			case "preexisting history":
				store, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				appendCreated(t, store, workflow.NewID(), d.WorkspaceHash)
				if e = store.Close(); e != nil {
					t.Fatal(e)
				}
				pin = coldWorkflowInfoV1(t, path)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if _, e := AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, pin, d, body); e == nil {
				t.Fatal("invalid selected marker appended")
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("invalid selected marker wrote original DB")
			}
		})
	}
}

// A raw schema13 insert models a damaged/foreign original chain for scanner
// regression only, never a generic creation API or actual assist execution.
func TestGoalDAGNativeSelectedCreationB240CrossSchema13Fence(t *testing.T) {
	for _, kind := range []string{"schema13 prior", "distinct original owners", "duplicate Worker Run", "duplicate creation identity"} {
		t.Run(kind, func(t *testing.T) {
			path, d, body := b240SelectedFixture(t)
			var selected workflow.Event
			var e error
			var p workflow.RunCreatedPayload
			if e = json.Unmarshal(d.Payload, &p); e != nil {
				t.Fatal(e)
			}
			if kind != "schema13 prior" {
				selected, e = AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, body)
				if e != nil {
					t.Fatal(e)
				}
			}
			store, e := Open(path)
			if e != nil {
				t.Fatal(e)
			}
			assistDraft, assist := b237Draft(t, store, d.WorkspaceHash, "8")
			switch kind {
			case "duplicate Worker Run":
				assist.VerifiedProcedureAssistIntent.WorkerRunID = p.GoalDAGClaimIntent.WorkerRunID
			case "duplicate creation identity":
				assist.VerifiedProcedureAssistIntent.WorkerCreationEventID = p.GoalDAGClaimIntent.WorkerCreationEventID
			}
			assistDraft.Payload = contract.MustEncodeRedactedJSON(assist)
			assistEvent := b237Event(t, assistDraft, 1, workflow.GenesisHash)
			b237Insert(t, store, assistEvent, nil, "")
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			pin := coldWorkflowInfoV1(t, path)
			if kind == "schema13 prior" {
				if _, e = AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, pin, d, body); e == nil {
					t.Fatal("selected creation admitted existing schema13 history")
				}
			} else {
				head := ColdWorkflowHeadV1{Sequence: 1, EventHash: selected.EventHash}
				e = RequireColdGoalDAGFirstWorkerReservationV1(t.Context(), path, pin, d.WorkspaceHash, d.WorkflowID, head, domain.RunID(p.GoalDAGClaimIntent.WorkerRunID), p.GoalDAGClaimIntent.WorkerCreationEventID)
				if (e == nil) != (kind == "distinct original owners") {
					t.Fatal("cross-marker identity exclusion wrong", kind, e)
				}
				if kind == "distinct original owners" {
					found, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, d.WorkspaceHash, domain.RunID(assist.VerifiedProcedureAssistIntent.WorkerRunID))
					if e != nil || !found {
						t.Fatal("schema13 original owner hidden by native selected marker", e)
					}
				}
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("mixed marker cold denial changed state")
			}
		})
	}
}
