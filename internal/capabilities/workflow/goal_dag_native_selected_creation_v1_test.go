package workflow

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

func b240SelectedDraft(t *testing.T) (EventDraft, map[string]any) {
	t.Helper()
	p := newGoalDAGCreationFixtureV1(t)
	d := goalDAGCreationDraftV1(p)
	m := p.GoalDAGClaimIntent
	now := time.Now().UTC()
	d.OccurredAt = now
	manifest, roster, grant, pin := goalMemoryIntentDigest("c"), goalMemoryIntentDigest("d"), goalMemoryIntentDigest("e"), goalMemoryIntentDigest("f")
	priorHash, head := goalMemoryIntentDigest("7"), goalMemoryIntentDigest("9")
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
	d.WorkflowID = GoalDAGClaimWorkflowIDV1(claim)
	claimHash, err := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-event.v1", struct {
		Sequence     uint64    `json:"sequence"`
		PreviousHash string    `json:"previous_hash"`
		Kind         string    `json:"kind"`
		TaskID       string    `json:"task_id"`
		NodeDigest   string    `json:"node_digest"`
		ClaimDigest  string    `json:"claim_digest"`
		At           time.Time `json:"at"`
		EventHash    string    `json:"event_hash"`
	}{4, priorHash, "claim", m.ChildTaskID, m.NodeDigest, m.ClaimDigest, claimed, ""})
	if err != nil {
		t.Fatal(err)
	}
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: d.WorkspaceHash, TaskID: m.ChildTaskID, TaskRevision: m.ChildTaskRevision + 2, SessionID: p.SessionID, RunID: m.WorkerRunID, Role: "worker", ConfigFingerprint: m.WorkerConfigFingerprint, ToolManifestDigest: manifest}
	coord, e := canonicaljson.Fingerprint("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              contract.ScopedPermissionSubjectV1
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{subject, m.WorkerCreationEventID, m.NodeDigest, m.ChildPhysicalScopeDigest, m.ReviewedPlanDigest, 4})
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
	var raw map[string]any
	if e = json.Unmarshal(d.Payload, &raw); e != nil {
		t.Fatal(e)
	}
	fields := raw["goal_dag_claim_intent_v1"].(map[string]any)
	fields["claim_digest"] = m.ClaimDigest
	for k, v := range map[string]any{
		"binding_mode": "goal-dag-native-selected-claim-v1", "selected_mode": "scoped_only", "selection_digest": selection, "parent_mandate_digest": m.GrantDigest,
		"claim_sequence": uint64(4), "claim_previous_hash": priorHash, "claim_event_hash": claimHash, "claimed_at": now.Add(-3 * time.Second).Format(time.RFC3339Nano),
		"observed_parent_sequence": uint64(5), "observed_parent_revision": m.GoalRevision + 6, "observed_parent_head": head, "observed_parent_updated_at": now.Add(-2 * time.Second).Format(time.RFC3339Nano),
		"prepared_at": now.Add(-time.Second).Format(time.RFC3339Nano), "expires_at": now.Add(time.Minute).Format(time.RFC3339Nano),
		"roster_digest": roster, "native_coordinate_digest": coord, "scoped_grant_digest": grant, "scoped_permission_pin_digest": pin,
		"worker_role": "worker", "worker_tool_manifest_digest": manifest, "worker_max_model_requests": uint64(4),
	} {
		fields[k] = v
	}
	d.Payload, _ = json.Marshal(raw)
	return d, raw
}
func TestGoalDAGNativeSelectedCreationB240ExactMarker(t *testing.T) {
	d, _ := b240SelectedDraft(t)
	ev, e := NewEvent(d, 1, GenesisHash)
	if e != nil || ev.SchemaVersion != GoalDAGClaimIntentEventSchemaV1 {
		t.Fatal("native selected exact marker unavailable", e)
	}
	s, e := Project([]Event{ev})
	if e != nil || s.GoalDAGClaimIntent == nil || s.LastSeq != 1 {
		t.Fatal("native selected marker projection", e)
	}
}

func TestGoalDAGNativeSelectedCreationB240StrictShape(t *testing.T) {
	for _, x := range []struct {
		k string
		v any
	}{
		{"binding_mode", ""}, {"selected_mode", ""}, {"selected_mode", "combined"}, {"selected_mode", "shared_output_only"},
		{"selection_digest", goalMemoryIntentDigest("1")}, {"parent_mandate_digest", goalMemoryIntentDigest("1")}, {"claim_sequence", uint64(3)}, {"claim_previous_hash", goalMemoryIntentDigest("2")}, {"claim_event_hash", goalMemoryIntentDigest("2")},
		{"claimed_at", "2026-01-01T00:00:00Z"}, {"observed_parent_sequence", uint64(3)}, {"observed_parent_revision", uint64(4)}, {"observed_parent_head", goalMemoryIntentDigest("3")}, {"observed_parent_updated_at", "not-time"},
		{"prepared_at", "not-time"}, {"expires_at", "2026-01-01T00:00:00Z"}, {"roster_digest", goalMemoryIntentDigest("1")}, {"native_coordinate_digest", goalMemoryIntentDigest("1")}, {"scoped_grant_digest", goalMemoryIntentDigest("1")},
		{"scoped_permission_pin_digest", "bad"}, {"worker_role", "reviewer"}, {"worker_tool_manifest_digest", goalMemoryIntentDigest("1")}, {"worker_max_model_requests", uint64(3)}, {"worker_run_id", "run_bad"}, {"worker_config_fingerprint", goalMemoryIntentDigest("1")},
	} {
		t.Run(x.k+":"+fmtValueB240(x.v), func(t *testing.T) {
			d, raw := b240SelectedDraft(t)
			raw["goal_dag_claim_intent_v1"].(map[string]any)[x.k] = x.v
			d.Payload, _ = json.Marshal(raw)
			if _, e := NewEvent(d, 1, GenesisHash); e == nil {
				t.Fatal("tampered selected marker accepted")
			}
		})
	}
	for _, kind := range []string{"reserved omitted", "wrong workflow", "nested case alias", "nested duplicate", "nested unknown", "nested null", "outside lifetime", "missing event time"} {
		t.Run(kind, func(t *testing.T) {
			d, raw := b240SelectedDraft(t)
			switch kind {
			case "reserved omitted":
				delete(raw, "goal_dag_claim_intent_v1")
				d.Payload, _ = json.Marshal(raw)
			case "wrong workflow":
				d.WorkflowID = NewID()
			case "nested case alias":
				d.Payload = []byte(strings.Replace(string(d.Payload), `"selected_mode"`, `"SELECTED_MODE"`, 1))
			case "nested duplicate":
				d.Payload = []byte(strings.Replace(string(d.Payload), `"selected_mode":"scoped_only"`, `"selected_mode":"scoped_only","selected_mode":"scoped_only"`, 1))
			case "nested unknown":
				raw["goal_dag_claim_intent_v1"].(map[string]any)["shared_output_mandate_digest"] = goalMemoryIntentDigest("f")
				d.Payload, _ = json.Marshal(raw)
			case "nested null":
				raw["goal_dag_claim_intent_v1"].(map[string]any)["binding_mode"] = nil
				d.Payload, _ = json.Marshal(raw)
			case "outside lifetime":
				d.OccurredAt = d.OccurredAt.Add(2 * time.Minute)
			case "missing event time":
				d.OccurredAt = time.Time{}
			}
			if _, e := NewEvent(d, 1, GenesisHash); e == nil {
				t.Fatal("selected marker shape/time downgrade")
			}
		})
	}
}

func fmtValueB240(v any) string { b, _ := json.Marshal(v); return string(b) }
func TestGoalDAGNativeSelectedCreationB240ExactSelectedFirstBindingB255(t *testing.T) {
	d, _ := b240SelectedDraft(t)
	created, e := NewEvent(d, 1, GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	var p RunCreatedPayload
	if e = json.Unmarshal(created.Payload, &p); e != nil {
		t.Fatal(e)
	}
	m := p.GoalDAGClaimIntent
	bind := StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint}
	started, e := NewEvent(EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: EventStepStarted, OccurredAt: d.OccurredAt, Payload: contract.MustEncodeRedactedJSON(bind)}, 2, created.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	snap, e := Project([]Event{created, started})
	if e != nil || snap.LastSeq != 2 || len(snap.Attempts["worker"]) != 1 {
		t.Fatal("exact selected factual first binding", e)
	}
	expiry, e := time.Parse(time.RFC3339Nano, m.ExpiresAt)
	if e != nil {
		t.Fatal(e)
	}
	for _, c := range []struct {
		name    string
		at      time.Time
		typ     EventType
		payload any
	}{
		{"pause", d.OccurredAt, EventWorkflowPaused, ControlPayload{Reason: "synthetic"}},
		{"wrong_run", d.OccurredAt, EventStepStarted, StepStartedPayload{StepID: "worker", Attempt: 1, RunID: "run_wrong", CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint}},
		{"wrong_attempt", d.OccurredAt, EventStepStarted, StepStartedPayload{StepID: "worker", Attempt: 2, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint}},
		{"expired", expiry, EventStepStarted, bind},
	} {
		t.Run(c.name, func(t *testing.T) {
			ev, e := NewEvent(EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: c.typ, OccurredAt: c.at, Payload: contract.MustEncodeRedactedJSON(c.payload)}, 2, created.EventHash)
			if e == nil {
				if _, e = Project([]Event{created, ev}); e == nil {
					t.Fatal("bad selected binding")
				}
			}
		})
	}
	third, e := NewEvent(EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: EventStepFinished, OccurredAt: d.OccurredAt, Payload: contract.MustEncodeRedactedJSON(StepFinishedPayload{StepID: "worker", Attempt: 1})}, 3, started.EventHash)
	if e == nil {
		if _, e = Project([]Event{created, started, third}); e == nil {
			t.Fatal("selected seq3 not open")
		}
	}
}
func TestGoalDAGNativeSelectedCreationB240LegacyWireUnchanged(t *testing.T) {
	p := newGoalDAGCreationFixtureV1(t)
	m := p.GoalDAGClaimIntent
	// Exact old schema12 scalar field order and values, before the new extension.
	old := struct {
		Version                  int    `json:"version"`
		GoalID                   string `json:"goal_id"`
		GoalRevision             uint64 `json:"goal_revision"`
		ParentScopeDigest        string `json:"parent_scope_digest"`
		GraphDigest              string `json:"graph_digest"`
		GrantDigest              string `json:"grant_digest"`
		NodeDigest               string `json:"node_digest"`
		ClaimDigest              string `json:"claim_digest"`
		GoalCriterionID          string `json:"goal_criterion_id"`
		ChildCriterionID         string `json:"child_criterion_id"`
		ChildTaskID              string `json:"child_task_id"`
		ChildTaskRevision        uint64 `json:"child_task_revision"`
		PreparedRevision         uint64 `json:"prepared_revision"`
		PreparedTaskDigest       string `json:"prepared_task_digest"`
		BindingDigest            string `json:"binding_digest"`
		ChildPhysicalScopeDigest string `json:"child_physical_scope_digest"`
		ReviewedPlanDigest       string `json:"reviewed_plan_digest"`
		MaxModelRequests         uint64 `json:"max_model_requests"`
		WorkerRunID              string `json:"worker_run_id"`
		WorkerCreationEventID    string `json:"worker_creation_event_id"`
		WorkerConfigFingerprint  string `json:"worker_config_fingerprint"`
	}{m.Version, m.GoalID, m.GoalRevision, m.ParentScopeDigest, m.GraphDigest, m.GrantDigest, m.NodeDigest, m.ClaimDigest, m.GoalCriterionID, m.ChildCriterionID, m.ChildTaskID, m.ChildTaskRevision, m.PreparedRevision, m.PreparedTaskDigest, m.BindingDigest, m.ChildPhysicalScopeDigest, m.ReviewedPlanDigest, m.MaxModelRequests, m.WorkerRunID, m.WorkerCreationEventID, m.WorkerConfigFingerprint}
	before, e := json.Marshal(old)
	if e != nil {
		t.Fatal(e)
	}
	after, e := json.Marshal(m)
	if e != nil || m.HasNativeSelectedClaimV1() || !bytes.Equal(before, after) {
		t.Fatal("legacy marker bytes changed", e)
	}
}
