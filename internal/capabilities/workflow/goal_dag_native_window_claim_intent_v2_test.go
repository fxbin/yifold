package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"testing"
	"time"
)

func b402Hash(t *testing.T, prefix string, v any) string {
	t.Helper()
	h, e := canonicaljson.Fingerprint(prefix, v)
	if e != nil {
		t.Fatal(e)
	}
	return h
}
func b402Seal(t *testing.T, d *EventDraft, raw map[string]any) {
	t.Helper()
	f := raw["goal_dag_claim_intent_v1"].(map[string]any)
	delete(f, "window_marker_digest")
	f["window_marker_digest"] = b402Hash(t, "yifold.goal-dag.native-window-workflow-created-marker.v2", map[string]any{"Marker": f, "WorkspaceHash": d.WorkspaceHash, "WorkerSessionID": raw["session_id"]})
	d.Payload, _ = json.Marshal(raw)
}
func b402Raw(t *testing.T, idx uint64, parent map[string]any, prev string) (EventDraft, map[string]any) {
	t.Helper()
	p := newGoalDAGCreationFixtureV1(t)
	d := goalDAGCreationDraftV1(p)
	m := p.GoalDAGClaimIntent
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	d.OccurredAt = now
	if idx == 2 {
		d.WorkspaceHash = goalMemoryIntentDigest("5")
		m.ChildPhysicalScopeDigest = goalMemoryIntentDigest("6")
		m.NodeDigest = goalMemoryIntentDigest("8")
		m.GoalCriterionID = "parent_b"
		m.ChildCriterionID = "child_b"
	}
	rawBytes, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	var raw map[string]any
	decoder := json.NewDecoder(bytes.NewReader(rawBytes))
	decoder.UseNumber()
	if e = decoder.Decode(&raw); e != nil {
		t.Fatal(e)
	}
	f := raw["goal_dag_claim_intent_v1"].(map[string]any)
	if parent != nil {
		for _, k := range []string{"goal_id", "graph_digest", "grant_digest", "parent_scope_digest", "goal_revision"} {
			f[k] = parent[k]
		}
	}
	wh := d.WorkspaceHash
	session := p.SessionID
	reviewerSession := domain.NewID("session")
	reviewerRun := string(domain.NewRunID())
	reviewerCreation := domain.NewID("evt")
	coord := func(role, ss, run, creation, cfg, manifest string, cap uint64) string {
		subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: wh, TaskID: m.ChildTaskID, TaskRevision: m.ChildTaskRevision + 2, SessionID: ss, RunID: run, Role: role, ConfigFingerprint: cfg, ToolManifestDigest: manifest}
		return b402Hash(t, "yifold.goal-dag.parent-native-coordinate.v1", map[string]any{"Subject": subject, "CreationEventID": creation, "NodeDigest": m.NodeDigest, "PhysicalScopeDigest": m.ChildPhysicalScopeDigest, "ReviewedPlanDigest": m.ReviewedPlanDigest, "MaxModelRequests": cap})
	}
	workerManifest, reviewerManifest := goalMemoryIntentDigest("c"), goalMemoryIntentDigest("d")
	wc := coord("worker", session, m.WorkerRunID, m.WorkerCreationEventID, m.WorkerConfigFingerprint, workerManifest, 2)
	rc := coord("reviewer", reviewerSession, reviewerRun, reviewerCreation, goalMemoryIntentDigest("e"), reviewerManifest, 2)
	policy, selection, selEvent := goalMemoryIntentDigest("a"), goalMemoryIntentDigest("b"), goalMemoryIntentDigest("c")
	head, roster, grant := goalMemoryIntentDigest("d"), goalMemoryIntentDigest("e"), goalMemoryIntentDigest("f")
	if idx == 1 {
		prev = selEvent
	}
	claimed := now.Add(-4*time.Second + time.Duration(idx)*time.Second)
	claimPreimage := map[string]any{"Version": 2, "ParentID": f["goal_id"], "PriorParentRevision": uint64(1) + idx + 2, "PriorParentSequence": idx + 1, "PriorParentHead": prev, "PolicyDigest": policy, "GraphDigest": f["graph_digest"], "MandateDigest": f["grant_digest"], "SelectionDigest": selection, "SelectionEventHash": selEvent, "WindowOrdinal": uint64(1), "MemberOrdinal": idx, "RemainingOwedEvents": 5 - idx, "TaskID": m.ChildTaskID, "NodeDigest": m.NodeDigest, "GoalCriterionID": m.GoalCriterionID, "ChildCriterionID": m.ChildCriterionID, "PhysicalScopeDigest": m.ChildPhysicalScopeDigest, "WorkerCoordinateDigest": wc, "ReviewerCoordinateDigest": rc, "MaxModelRequests": uint64(4), "ClaimedAt": claimed, "Digest": ""}
	claim := b402Hash(t, "yifold.goal-dag.native-window-member-reservation.v2", claimPreimage)
	claimPreimage["Digest"] = claim
	event := b402Hash(t, "yifold.goal-dag.native-parent-capacity-event.v1", map[string]any{"sequence": idx + 2, "previous_hash": prev, "kind": "native_window_claimed_v2", "task_id": "", "node_digest": "", "claim_digest": "", "at": claimed, "event_hash": "", "window_claim_v2": claimPreimage})
	for k, v := range map[string]any{"claim_digest": claim, "binding_mode": "goal-dag-native-window-claim-v2", "selected_mode": "window_scoped_v2", "selection_digest": goalMemoryIntentDigest("7"), "parent_mandate_digest": f["grant_digest"], "claim_sequence": idx + 2, "claim_previous_hash": prev, "claim_event_hash": event, "claimed_at": claimed.Format(time.RFC3339Nano), "observed_parent_sequence": uint64(6), "observed_parent_revision": uint64(8), "observed_parent_head": head, "observed_parent_updated_at": now.Add(-time.Second).Format(time.RFC3339Nano), "prepared_at": now.Format(time.RFC3339Nano), "expires_at": now.Add(20 * time.Minute).Format(time.RFC3339Nano), "roster_digest": roster, "native_coordinate_digest": wc, "scoped_grant_digest": grant, "scoped_permission_pin_digest": goalMemoryIntentDigest("1"), "worker_role": "worker", "worker_tool_manifest_digest": workerManifest, "worker_max_model_requests": uint64(2), "window_ordinal": uint64(1), "window_member_ordinal": idx, "window_policy_digest": policy, "window_selection_digest": selection, "window_selection_event_hash": selEvent, "window_scope_bind_digest": goalMemoryIntentDigest("2"), "window_scope_bind_event_hash": head, "window_scope_anchor_digest": goalMemoryIntentDigest("3"), "window_issue_digest": goalMemoryIntentDigest("4"), "window_issue_event_hash": goalMemoryIntentDigest("5"), "window_scope_key": goalMemoryIntentDigest("6"), "reviewer_role": "reviewer", "reviewer_run_id": reviewerRun, "reviewer_creation_event_id": reviewerCreation, "reviewer_session_id": reviewerSession, "reviewer_config_fingerprint": goalMemoryIntentDigest("e"), "reviewer_tool_manifest_digest": reviewerManifest, "reviewer_max_model_requests": uint64(2), "reviewer_coordinate_digest": rc} {
		f[k] = v
	}
	d.WorkflowID = GoalDAGClaimWorkflowIDV1(claim)
	b402Seal(t, &d, raw)
	return d, raw
}
func TestB402ExactWindowCreatedAndFirstBind(t *testing.T) {
	a, ar := b402Raw(t, 1, nil, "")
	am := ar["goal_dag_claim_intent_v1"].(map[string]any)
	b, _ := b402Raw(t, 2, am, am["claim_event_hash"].(string))
	for i, d := range []EventDraft{a, b} {
		created, e := NewEvent(d, 1, GenesisHash)
		if e != nil || created.SchemaVersion != GoalDAGClaimIntentEventSchemaV1 {
			t.Fatal(i, e)
		}
		s, e := Project([]Event{created})
		if e != nil || s.LastSeq != 1 || s.GoalDAGClaimIntent == nil {
			t.Fatal(e)
		}
		m := s.GoalDAGClaimIntent
		if m.SelectedMode != GoalDAGNativeWindowScopedModeV2 || m.ClaimSequence != uint64(i+3) || m.ObservedParentSequence != 6 || m.WindowMemberOrdinal != uint64(i+1) || m.WorkerRunID == m.ReviewerRunID || m.NativeCoordinateDigest == m.ReviewerCoordinateDigest {
			t.Fatal("exact original Window coordinates")
		}
		var p RunCreatedPayload
		if e = json.Unmarshal(d.Payload, &p); e != nil || *p.GoalDAGClaimIntent != *m {
			t.Fatal("comparable exact marker", e)
		}
		bind := StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint}
		plain, e := NewEvent(EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: EventStepStarted, OccurredAt: d.OccurredAt, Payload: contract.MustEncodeRedactedJSON(bind)}, 2, created.EventHash)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = Project([]Event{created, plain}); e == nil {
			t.Fatal("plain Window binding no longer admitted")
		}
		bind.NativeWindowWorkerBindingV2 = b412Witness(t, created)
		bound, _ := time.Parse(time.RFC3339Nano, m.ObservedParentUpdatedAt)
		limit := bound.Add(5 * time.Minute)
		start, e := NewEvent(EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: EventStepStarted, OccurredAt: limit, Payload: contract.MustEncodeRedactedJSON(bind)}, 2, created.EventHash)
		if e != nil {
			t.Fatal(e)
		}
		both, e := Project([]Event{created, start})
		if e != nil || both.LastSeq != 2 || len(both.Attempts["worker"]) != 1 || len(both.Attempts["review"]) != 0 || both.Attempts["worker"][0].RunID != domain.RunID(m.WorkerRunID) {
			t.Fatal("factual original first Worker only", e)
		}
		for _, c := range []struct {
			name string
			at   time.Time
			typ  EventType
			p    any
		}{
			{"past original hard deadline", limit.Add(time.Nanosecond), EventStepStarted, bind},
			{"wrong reviewer", d.OccurredAt, EventStepStarted, StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.ReviewerRunID, CreationEventID: m.ReviewerCreationEventID, ConfigFingerprint: m.ReviewerConfigFingerprint}},
			{"wrong stage", d.OccurredAt, EventStepStarted, StepStartedPayload{StepID: "review", Attempt: 1, RunID: m.ReviewerRunID, CreationEventID: m.ReviewerCreationEventID, ConfigFingerprint: m.ReviewerConfigFingerprint}},
			{"pause", d.OccurredAt, EventWorkflowPaused, ControlPayload{Reason: "synthetic"}},
		} {
			t.Run(c.name, func(t *testing.T) {
				ev, e := NewEvent(EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: c.typ, OccurredAt: c.at, Payload: contract.MustEncodeRedactedJSON(c.p)}, 2, created.EventHash)
				if e == nil {
					if _, e = Project([]Event{created, ev}); e == nil {
						t.Fatal("invalid first binding")
					}
				}
			})
		}
		third, e := NewEvent(EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: EventStepFinished, OccurredAt: limit, Payload: contract.MustEncodeRedactedJSON(StepFinishedPayload{StepID: "worker", Attempt: 1})}, 3, start.EventHash)
		if e == nil {
			if _, e = Project([]Event{created, start, third}); e == nil {
				t.Fatal("no later stage authorized")
			}
		}
	}
}
func TestB402ForgedAndOldModeHold(t *testing.T) {
	for _, key := range []string{"claim_digest", "claim_event_hash", "claim_sequence", "claim_previous_hash", "window_ordinal", "window_member_ordinal", "observed_parent_sequence", "observed_parent_revision", "window_scope_bind_event_hash", "reviewer_run_id", "reviewer_creation_event_id", "reviewer_session_id", "reviewer_role", "reviewer_max_model_requests", "reviewer_coordinate_digest", "worker_max_model_requests", "window_policy_digest", "window_selection_event_hash", "selected_mode", "binding_mode", "window_marker_digest", "window_scope_key"} {
		t.Run(key, func(t *testing.T) {
			d, raw := b402Raw(t, 1, nil, "")
			f := raw["goal_dag_claim_intent_v1"].(map[string]any)
			switch key {
			case "claim_sequence", "window_ordinal", "window_member_ordinal", "observed_parent_sequence", "observed_parent_revision", "reviewer_max_model_requests", "worker_max_model_requests":
				f[key] = uint64(99)
			case "reviewer_run_id":
				f[key] = f["worker_run_id"]
			case "reviewer_creation_event_id":
				f[key] = f["worker_creation_event_id"]
			case "reviewer_session_id":
				f[key] = raw["session_id"]
			case "reviewer_role":
				f[key] = "worker"
			case "selected_mode":
				f[key] = "scoped_only"
			case "binding_mode":
				f[key] = "goal-dag-native-selected-claim-v1"
			default:
				f[key] = goalMemoryIntentDigest("9")
			}
			// Exact structurally coherent reference can only be authenticated by App;
			// intentionally preserve stale digest when changing an opaque reference.
			if key != "window_marker_digest" && key != "window_scope_key" {
				b402Seal(t, &d, raw)
			} else {
				d.Payload, _ = json.Marshal(raw)
			}
			if _, e := NewEvent(d, 1, GenesisHash); e == nil {
				t.Fatal("malformed marker admitted", key)
			}
		})
	}
	for _, name := range []string{"case", "null", "duplicate", "expired", "hard expiry"} {
		t.Run(name, func(t *testing.T) {
			d, raw := b402Raw(t, 1, nil, "")
			switch name {
			case "case":
				d.Payload = bytes.Replace(d.Payload, []byte(`"window_ordinal"`), []byte(`"WINDOW_ORDINAL"`), 1)
			case "null":
				raw["goal_dag_claim_intent_v1"].(map[string]any)["window_ordinal"] = nil
				d.Payload, _ = json.Marshal(raw)
			case "duplicate":
				d.Payload = bytes.Replace(d.Payload, []byte(`"window_ordinal":1`), []byte(`"window_ordinal":1,"window_ordinal":1`), 1)
			case "expired":
				d.OccurredAt = d.OccurredAt.Add(20 * time.Minute)
			case "hard expiry":
				d.OccurredAt = d.OccurredAt.Add(5 * time.Minute)
			}
			if _, e := NewEvent(d, 1, GenesisHash); e == nil {
				t.Fatal("malformed wire/time", name)
			}
		})
	}
	old, _ := b240SelectedDraft(t)
	ev, e := NewEvent(old, 1, GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	var p RunCreatedPayload
	if e = json.Unmarshal(ev.Payload, &p); e != nil {
		t.Fatal(e)
	}
	if p.GoalDAGClaimIntent.GoalDAGNativeWindowClaimFactsV2 != (GoalDAGNativeWindowClaimFactsV2{}) || bytes.Contains(ev.Payload, []byte("window_")) || bytes.Contains(ev.Payload, []byte("reviewer_run_id")) {
		t.Fatal("old scoped marker changed")
	}
}

func TestB402ExactDefinitionPartition(t *testing.T) {
	d, _ := b402Raw(t, 1, nil, "")
	var p RunCreatedPayload
	if e := json.Unmarshal(d.Payload, &p); e != nil {
		t.Fatal(e)
	}
	def := b115OrdinaryDefinition(t)
	def.WorkspaceHash = d.WorkspaceHash
	def.ID = p.Definition.ID
	def.Revision = p.Definition.Revision
	def.MaxModelRequests = 4
	def.Nodes[0].CapabilityProfile = CapabilityProfileFileEditOnly
	for i, n := range def.Nodes {
		p.Steps[i].ID = n.ID
		p.Steps[i].Kind = n.Kind
		p.Steps[i].MaxAttempts = n.MaxAttempts
		p.Steps[i].Inputs = n.Inputs
		p.Steps[i].RetryFrom = n.RetryFrom
	}
	for _, row := range []struct {
		budget string
		want   bool
	}{{`{"worker":2,"review":2}`, true}, {`{"worker":3,"review":1}`, false}} {
		candidate := b164InjectPartition(t, def, row.budget)
		if e := candidate.Validate(); e != nil {
			t.Fatal(e)
		}
		raw, e := json.Marshal(candidate)
		if e != nil {
			t.Fatal(e)
		}
		if e := ValidateStageModelBudgetArtifactV1(raw, candidate); e == nil {
			t.Fatal("original unsorted fixture unexpectedly satisfies the native artifact contract")
		}
		raw = contract.RedactJSON(raw)
		if e := ValidateStageModelBudgetArtifactV1(raw, candidate); e != nil {
			t.Fatalf("native canonical definition fixture: %v", e)
		}
		p.Definition.Artifact = contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), Bytes: int64(len(raw)), MediaType: "application/json"}
		p.PlanSHA256 = GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
		d.Payload, e = json.Marshal(p)
		if e != nil {
			t.Fatal(e)
		}
		event, e := NewEvent(d, 1, GenesisHash)
		if e != nil {
			t.Fatal(e)
		}
		if got := ValidateGoalDAGClaimDefinitionV1(event, raw) == nil; got != row.want {
			t.Fatal("reviewed Worker/Reviewer cap contract", row.budget, got)
		}
	}
}

func TestB402HiddenWindowScalarsCannotBecomeLegacyClaim(t *testing.T) {
	for _, tc := range []struct {
		key   string
		value any
	}{{"window_ordinal", uint64(1)}, {"window_policy_digest", goalMemoryIntentDigest("a")}, {"window_marker_digest", goalMemoryIntentDigest("b")}, {"reviewer_run_id", string(domain.NewRunID())}, {"reviewer_max_model_requests", uint64(1)}} {
		t.Run(tc.key, func(t *testing.T) {
			payload := newGoalDAGCreationFixtureV1(t)
			d := goalDAGCreationDraftV1(payload)
			original, e := NewEvent(d, 1, GenesisHash)
			if e != nil {
				t.Fatal(e)
			}
			var raw map[string]any
			decoder := json.NewDecoder(bytes.NewReader(original.Payload))
			decoder.UseNumber()
			if e = decoder.Decode(&raw); e != nil {
				t.Fatal(e)
			}
			fields := raw["goal_dag_claim_intent_v1"].(map[string]any)
			fields[tc.key] = tc.value
			bad, e := json.Marshal(raw)
			if e != nil {
				t.Fatal(e)
			}
			var parsed RunCreatedPayload
			if e = json.Unmarshal(bad, &parsed); e != nil || !parsed.GoalDAGClaimIntent.HasNativeSelectedClaimV1() || parsed.GoalDAGClaimIntent.validNativeSelectedV1(d.WorkspaceHash, parsed.SessionID) {
				t.Fatal("single reserved Window scalar not recognized and rejected", e)
			}
			d.Payload = bad
			if _, e = NewEvent(d, 1, GenesisHash); e == nil {
				t.Fatal("ordinary constructor adopted Window scalar")
			}
			forged := original
			forged.Payload, e = canonicaljson.NormalizeObjectMembers(bad)
			if e != nil {
				t.Fatal(e)
			}
			forged.EventHash, e = ComputeEventHash(forged)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = Project([]Event{forged}); e == nil {
				t.Fatal("hash-coherent reserved scalar projected as legacy")
			}
		})
	}
}
