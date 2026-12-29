package sqlite

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

const goalDAGAcceptanceReasonTestV1 = "synthetic explicit acceptance"

type goalDAGAcceptanceFixtureTestV1 struct {
	path  string
	draft workflow.EventDraft
	def   []byte
	head  ColdWorkflowHeadV1
	proof GoalDAGReviewFinishedEvidenceV1
	plan  GoalDAGReviewPlanV1
	gate  workflow.GateDecidedPayload
}

func acceptanceFixtureV1(t *testing.T) goalDAGAcceptanceFixtureTestV1 {
	t.Helper()
	p, d, def, h, proof, plan := reviewFinishedFixtureV1(t, true, "success")
	finished, e := AppendGoalDAGClaimReviewFinishedV1(t.Context(), p, coldWorkflowInfoV1(t, p), h, d, def, proof)
	if e != nil {
		t.Fatal(e)
	}
	h = ColdWorkflowHeadV1{Sequence: 7, EventHash: finished.EventHash}
	chain, e := ReadColdWorkflowChainV1(t.Context(), p, coldWorkflowInfoV1(t, p), d.WorkspaceHash, d.WorkflowID, &h)
	if e != nil {
		t.Fatal(e)
	}
	m := chain.Snapshot.GoalDAGClaimIntent
	var payload workflow.StepFinishedPayload
	if e = json.Unmarshal(finished.Payload, &payload); e != nil || payload.Terminal == nil {
		t.Fatal(e)
	}
	at := finished.OccurredAt.Add(time.Second)
	s := workflow.GoalDAGAcceptanceSelectionV1{
		Version: 1, ReviewID: domain.NewID("review"), ReviewedAt: at, WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, ReviewFinishedEventHash: finished.EventHash,
		GoalID: m.GoalID, GoalRevision: m.GoalRevision, ParentScopeDigest: m.ParentScopeDigest, GraphDigest: m.GraphDigest, GrantDigest: m.GrantDigest, NodeDigest: m.NodeDigest, ClaimDigest: m.ClaimDigest, GoalCriterionID: m.GoalCriterionID, ChildCriterionID: m.ChildCriterionID, ChildTaskID: m.ChildTaskID, AttachedTaskRevision: m.PreparedRevision + 1, AttachedTaskDigest: dagMarkerDigestV1("8"), PreparedTaskDigest: m.PreparedTaskDigest, BindingDigest: m.BindingDigest, ChildPhysicalScopeDigest: m.ChildPhysicalScopeDigest, ReviewedPlanDigest: m.ReviewedPlanDigest,
		DefinitionSHA256: plan.DefinitionSHA256, ReviewRunID: string(plan.Coordinates.ReviewRunID), ReviewCreationEventID: plan.Coordinates.ReviewCreationEventID, ReviewTerminal: *payload.Terminal, SubjectVersion: plan.SubjectVersion, AcceptanceDigest: plan.AcceptanceDigest, ReviewReceiptSHA256: reviewDigestV1(proof.ReviewReceipt), ReviewReportSHA256: reviewDigestV1(proof.ReviewOutput)}
	g := workflow.GoalDAGAcceptanceGateV1{Version: 1, Selection: s, DecisionID: domain.NewID("decision"), PrincipalDigest: dagMarkerDigestV1("4"), DecisionProofDigest: dagMarkerDigestV1("5"), DecidedAt: at.Add(time.Second)}
	d.Type = workflow.EventGateDecided
	d.OccurredAt = g.DecidedAt.Add(time.Second)
	f := goalDAGAcceptanceFixtureTestV1{p, d, def, h, proof, plan, workflow.GateDecidedPayload{StepID: "accept", Attempt: 1, Decision: workflow.GateApproved, Reason: goalDAGAcceptanceReasonTestV1, GoalDAGAcceptance: &g}}
	f.bind(t)
	return f
}
func (f *goalDAGAcceptanceFixtureTestV1) bind(t *testing.T) {
	t.Helper()
	g := f.gate.GoalDAGAcceptance
	var e error
	g.ReviewDigest, e = g.Selection.Digest()
	if e != nil {
		t.Fatal(e)
	}
	g.DecisionDigest, e = g.DigestDecision(f.gate.Reason)
	if e != nil {
		t.Fatal(e)
	}
	f.draft.Payload = mustPayload(t, f.gate)
}
func (f goalDAGAcceptanceFixtureTestV1) verifyOriginal(t *testing.T, before []byte) {
	t.Helper()
	after, e := os.ReadFile(f.path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("original sqlite bytes changed", e)
	}
	c, e := ReadColdWorkflowChainV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.draft.WorkspaceHash, f.draft.WorkflowID, &f.head)
	if e != nil || len(c.Events) != 7 || c.Snapshot.Finished {
		t.Fatal("original head changed", e)
	}
}
func TestGoalDAGClaimAcceptedV1ExactAtomic(t *testing.T) {
	f := acceptanceFixtureV1(t)
	result, e := AppendGoalDAGClaimAcceptedV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.head, f.draft, f.def, f.proof)
	if e != nil {
		t.Fatal(e)
	}
	if result.Gate.Seq != 8 || result.Finished.Seq != 9 || result.Gate.PrevHash != f.head.EventHash || result.Finished.PrevHash != result.Gate.EventHash {
		t.Fatal(result)
	}
	h := ColdWorkflowHeadV1{Sequence: 9, EventHash: result.Finished.EventHash}
	c, e := ReadColdWorkflowChainV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.draft.WorkspaceHash, f.draft.WorkflowID, &h)
	if e != nil || !c.Snapshot.Finished || c.Snapshot.FinishState != workflow.RunStateCompleted || c.Snapshot.ResumeIndex != -1 || c.Snapshot.Attempts["accept"][0].GoalDAGAcceptance == nil || *c.Snapshot.Attempts["accept"][0].GoalDAGAcceptance != *f.gate.GoalDAGAcceptance {
		t.Fatal("accepted original proof not retained", e)
	}
	if e = RequireColdGoalDAGAcceptedReservationV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.draft.WorkspaceHash, f.draft.WorkflowID, h, f.plan.Coordinates, f.gate.GoalDAGAcceptance.DecisionDigest); e != nil {
		t.Fatal(e)
	}
	if e = RequireColdGoalDAGAcceptedReservationV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.draft.WorkspaceHash, f.draft.WorkflowID, h, f.plan.Coordinates, dagMarkerDigestV1("a")); e == nil {
		t.Fatal("wrong decision proof accepted")
	}
	for _, r := range []domain.RunID{f.plan.Coordinates.WorkerRunID, f.plan.Coordinates.ProgramRunID, f.plan.Coordinates.ReviewRunID} {
		yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), f.path, f.draft.WorkspaceHash, r)
		if e != nil || !yes {
			t.Fatal("original reservation lost", r, e)
		}
	}
	before, _ := os.ReadFile(f.path)
	if _, e = AppendGoalDAGClaimAcceptedV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.head, f.draft, f.def, f.proof); e == nil {
		t.Fatal("duplicate acceptance")
	}
	after, _ := os.ReadFile(f.path)
	if !bytes.Equal(before, after) {
		t.Fatal("duplicate changed original")
	}
}
func TestGoalDAGClaimAcceptedV1Rollback(t *testing.T) {
	f := acceptanceFixtureV1(t)
	before, _ := os.ReadFile(f.path)
	observed := false
	want := errors.New("synthetic stop after first uncommitted INSERT")
	_, e := appendGoalDAGClaimAcceptedWithObservationV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.head, f.draft, f.def, f.proof, func(rows int64) error { observed = rows == 1; return want })
	if !observed || !errors.Is(e, want) {
		t.Fatal("injection did not reach first insert", e)
	}
	f.verifyOriginal(t, before)
}
func TestGoalDAGClaimAcceptedV1Hold(t *testing.T) {
	for _, test := range []struct {
		name  string
		alter func(*testing.T, *goalDAGAcceptanceFixtureTestV1)
	}{
		{"rejected", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.Decision = workflow.GateRejected
			f.draft.Payload = mustPayload(t, f.gate)
		}},
		{"unknown", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.Decision = "unknown"
			f.draft.Payload = mustPayload(t, f.gate)
		}},
		{"missing marker", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance = nil
			f.draft.Payload = mustPayload(t, f.gate)
		}},
		{"wrong principal stale digest", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.PrincipalDigest = dagMarkerDigestV1("a")
			f.draft.Payload = mustPayload(t, f.gate)
		}},
		{"wrong decision proof stale digest", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.DecisionProofDigest = dagMarkerDigestV1("a")
			f.draft.Payload = mustPayload(t, f.gate)
		}},
		{"wrong graph", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.Selection.GraphDigest = dagMarkerDigestV1("a")
			f.bind(t)
		}},
		{"wrong receipt", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.Selection.ReviewReceiptSHA256 = dagMarkerDigestV1("a")
			f.bind(t)
		}},
		{"wrong report", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.Selection.ReviewReportSHA256 = dagMarkerDigestV1("a")
			f.bind(t)
		}},
		{"wrong subject", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.Selection.SubjectVersion = dagMarkerDigestV1("a")
			f.bind(t)
		}},
		{"wrong acceptance", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.Selection.AcceptanceDigest = dagMarkerDigestV1("a")
			f.bind(t)
		}},
		{"wrong reviewer run", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.Selection.ReviewRunID = domain.NewID("run")
			f.bind(t)
		}},
		{"wrong attached revision", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.Selection.AttachedTaskRevision++
			f.bind(t)
		}},
		{"review earlier than original", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.Selection.ReviewedAt = f.gate.GoalDAGAcceptance.Selection.ReviewedAt.Add(-2 * time.Hour)
			f.bind(t)
		}},
		{"decision after event", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) {
			f.gate.GoalDAGAcceptance.DecidedAt = f.draft.OccurredAt.Add(time.Second)
			f.bind(t)
		}},
		{"missing original evidence", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) { f.proof = GoalDAGReviewFinishedEvidenceV1{} }},
		{"forged evidence receipt", func(t *testing.T, f *goalDAGAcceptanceFixtureTestV1) { f.proof.ReviewReceipt = []byte("{}") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := acceptanceFixtureV1(t)
			test.alter(t, &f)
			before, _ := os.ReadFile(f.path)
			if _, e := AppendGoalDAGClaimAcceptedV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.head, f.draft, f.def, f.proof); e == nil {
				t.Fatal("unexpected accepted proof")
			}
			f.verifyOriginal(t, before)
		})
	}
}
func TestGoalDAGClaimAcceptedV1OrphanAndGeneric(t *testing.T) {
	f := acceptanceFixtureV1(t)
	gate, e := workflow.NewEvent(f.draft, 8, f.head.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: f.path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, gate.WorkflowID, gate.WorkspaceHash, gate.Seq, gate.EventID, gate.SchemaVersion, gate.OccurredAt.Format(time.RFC3339Nano), gate.Type, []byte(gate.Payload), gate.PrevHash, gate.EventHash)
	if yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), f.path, f.draft.WorkspaceHash, f.plan.Coordinates.ReviewRunID); e == nil || yes {
		t.Fatal("orphan accepted", yes, e)
	}
	before, _ := os.ReadFile(f.path)
	if _, e = AppendGoalDAGClaimAcceptedV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), f.head, f.draft, f.def, f.proof); e == nil {
		t.Fatal("orphan repaired by replay")
	}
	after, _ := os.ReadFile(f.path)
	if !bytes.Equal(before, after) {
		t.Fatal("orphan changed")
	}
	store, e := Open(filepath.Join(t.TempDir(), "workflow.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	id := workflow.NewID()
	appendCreated(t, store, id, "ordinary-fixture")
	d := f.draft
	d.WorkflowID = id
	d.WorkspaceHash = "ordinary-fixture"
	for _, raw := range [][]byte{d.Payload, []byte(`{"Goal_Dag_Acceptance_Gate_V1":{}}`), []byte(`{"goal_dag_acceptance_gate_v1":null}`), []byte(`{"goal_dag_acceptance_gate_v1":{},"goal_dag_acceptance_gate_v1":{}}`)} {
		d.Payload = raw
		if _, e = store.Append(t.Context(), 1, d); e == nil {
			t.Fatal("ordinary accepted dedicated marker")
		}
	}
	d = f.draft
	if _, e = store.Append(t.Context(), 7, d); e == nil {
		t.Fatal("generic dedicated append admitted")
	}
}
