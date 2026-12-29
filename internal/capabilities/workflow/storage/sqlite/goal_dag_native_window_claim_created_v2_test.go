package sqlite

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func b406Hash(t *testing.T, prefix string, v any) string {
	t.Helper()
	h, e := canonicaljson.Fingerprint(prefix, v)
	if e != nil {
		t.Fatal(e)
	}
	return h
}
func b406Seal(t *testing.T, d *workflow.EventDraft, raw map[string]any) {
	t.Helper()
	f := raw["goal_dag_claim_intent_v1"].(map[string]any)
	delete(f, "window_marker_digest")
	f["window_marker_digest"] = b406Hash(t, "yifold.goal-dag.native-window-workflow-created-marker.v2", map[string]any{"Marker": f, "WorkspaceHash": d.WorkspaceHash, "WorkerSessionID": raw["session_id"]})
	d.Payload, _ = json.Marshal(raw)
}
func b406Raw(t *testing.T, path string, d workflow.EventDraft, idx uint64, parent map[string]any, prev string, now, expiry time.Time) (workflow.EventDraft, map[string]any, []byte) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native private identity proof unsupported")
	}
	var p workflow.RunCreatedPayload
	if e := json.Unmarshal(d.Payload, &p); e != nil {
		t.Fatal(e)
	}
	m := p.GoalDAGClaimIntent
	d.OccurredAt = now
	if idx == 2 {
		d.WorkspaceHash = dagMarkerDigestV1("5")
		m.ChildPhysicalScopeDigest = dagMarkerDigestV1("6")
		m.NodeDigest = dagMarkerDigestV1("8")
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
		return b406Hash(t, "yifold.goal-dag.parent-native-coordinate.v1", map[string]any{"Subject": subject, "CreationEventID": creation, "NodeDigest": m.NodeDigest, "PhysicalScopeDigest": m.ChildPhysicalScopeDigest, "ReviewedPlanDigest": m.ReviewedPlanDigest, "MaxModelRequests": cap})
	}
	workerManifest, reviewerManifest := dagMarkerDigestV1("c"), dagMarkerDigestV1("d")
	wc := coord("worker", session, m.WorkerRunID, m.WorkerCreationEventID, m.WorkerConfigFingerprint, workerManifest, 2)
	rc := coord("reviewer", reviewerSession, reviewerRun, reviewerCreation, dagMarkerDigestV1("e"), reviewerManifest, 2)
	policy, selection, selEvent := dagMarkerDigestV1("a"), dagMarkerDigestV1("b"), dagMarkerDigestV1("c")
	head, roster, grant := dagMarkerDigestV1("d"), dagMarkerDigestV1("e"), dagMarkerDigestV1("f")
	if idx == 1 {
		prev = selEvent
	}
	claimed := now.Add(-4*time.Second + time.Duration(idx)*time.Second)
	claimPreimage := map[string]any{"Version": 2, "ParentID": f["goal_id"], "PriorParentRevision": uint64(1) + idx + 2, "PriorParentSequence": idx + 1, "PriorParentHead": prev, "PolicyDigest": policy, "GraphDigest": f["graph_digest"], "MandateDigest": f["grant_digest"], "SelectionDigest": selection, "SelectionEventHash": selEvent, "WindowOrdinal": uint64(1), "MemberOrdinal": idx, "RemainingOwedEvents": 5 - idx, "TaskID": m.ChildTaskID, "NodeDigest": m.NodeDigest, "GoalCriterionID": m.GoalCriterionID, "ChildCriterionID": m.ChildCriterionID, "PhysicalScopeDigest": m.ChildPhysicalScopeDigest, "WorkerCoordinateDigest": wc, "ReviewerCoordinateDigest": rc, "MaxModelRequests": uint64(4), "ClaimedAt": claimed, "Digest": ""}
	claim := b406Hash(t, "yifold.goal-dag.native-window-member-reservation.v2", claimPreimage)
	claimPreimage["Digest"] = claim
	event := b406Hash(t, "yifold.goal-dag.native-parent-capacity-event.v1", map[string]any{"sequence": idx + 2, "previous_hash": prev, "kind": "native_window_claimed_v2", "task_id": "", "node_digest": "", "claim_digest": "", "at": claimed, "event_hash": "", "window_claim_v2": claimPreimage})
	for k, v := range map[string]any{"claim_digest": claim, "binding_mode": "goal-dag-native-window-claim-v2", "selected_mode": "window_scoped_v2", "selection_digest": dagMarkerDigestV1("7"), "parent_mandate_digest": f["grant_digest"], "claim_sequence": idx + 2, "claim_previous_hash": prev, "claim_event_hash": event, "claimed_at": claimed.Format(time.RFC3339Nano), "observed_parent_sequence": uint64(6), "observed_parent_revision": uint64(8), "observed_parent_head": head, "observed_parent_updated_at": now.Add(-time.Second).Format(time.RFC3339Nano), "prepared_at": now.Format(time.RFC3339Nano), "expires_at": expiry.Format(time.RFC3339Nano), "roster_digest": roster, "native_coordinate_digest": wc, "scoped_grant_digest": grant, "scoped_permission_pin_digest": dagMarkerDigestV1("1"), "worker_role": "worker", "worker_tool_manifest_digest": workerManifest, "worker_max_model_requests": uint64(2), "window_ordinal": uint64(1), "window_member_ordinal": idx, "window_policy_digest": policy, "window_selection_digest": selection, "window_selection_event_hash": selEvent, "window_scope_bind_digest": dagMarkerDigestV1("2"), "window_scope_bind_event_hash": head, "window_scope_anchor_digest": dagMarkerDigestV1("3"), "window_issue_digest": dagMarkerDigestV1("4"), "window_issue_event_hash": dagMarkerDigestV1("5"), "window_scope_key": dagMarkerDigestV1("6"), "reviewer_role": "reviewer", "reviewer_run_id": reviewerRun, "reviewer_creation_event_id": reviewerCreation, "reviewer_session_id": reviewerSession, "reviewer_config_fingerprint": dagMarkerDigestV1("e"), "reviewer_tool_manifest_digest": reviewerManifest, "reviewer_max_model_requests": uint64(2), "reviewer_coordinate_digest": rc} {
		f[k] = v
	}
	d.WorkflowID = workflow.GoalDAGClaimWorkflowIDV1(claim)
	b406Seal(t, &d, raw)
	var filled workflow.RunCreatedPayload
	if e := json.Unmarshal(d.Payload, &filled); e != nil {
		t.Fatal(e)
	}
	criteria, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{ID: m.ChildCriterionID, Statement: "Synthetic fixed check", Required: true, Checks: []string{"check"}}})
	if e != nil {
		t.Fatal(e)
	}
	def, e := workflow.NewDefinition(d.WorkspaceHash, workflow.DefinitionDraft{ID: filled.Definition.ID, Name: "Synthetic reviewed Window Workflow", Verification: &criteria, Nodes: []workflow.Node{{ID: "worker", Kind: workflow.StepKindExecute, Prompt: "synthetic worker", MaxAttempts: 1}, {ID: "program", Kind: workflow.StepKindVerify, Inputs: []string{"worker"}, MaxAttempts: 1}, {ID: "review", Kind: workflow.StepKindReview, MaxAttempts: 1}, {ID: "accept", Kind: workflow.StepKindAccept, MaxAttempts: 1}}}, 1)
	if e != nil {
		t.Fatal(e)
	}
	def.MaxModelRequests = 4
	def.Nodes[0].CapabilityProfile = workflow.CapabilityProfileFileEditOnly
	def.StageModelBudgets = &workflow.TaskStageModelBudgetsV1{Worker: 2, Review: 2}
	if e = def.Validate(); e != nil {
		t.Fatal(e)
	}
	encoded, e := json.Marshal(def)
	if e != nil {
		t.Fatal(e)
	}
	body := contract.RedactJSON(encoded)
	// This synthetic fixture initialized the DB only for its schema. Replace its
	// fixture-only old definition index with exact reviewed canonical Window bytes.
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.db.ExecContext(t.Context(), "DELETE FROM workflow_definitions"); e != nil {
		t.Fatal(e)
	}
	filled.Definition.Artifact = contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(body)), Bytes: int64(len(body)), MediaType: "application/json"}
	if e = store.SaveDefinition(t.Context(), d.WorkspaceHash, *filled.Definition, 0); e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	// Synthetic setup, before any captured original pin. Production never repairs permissions.
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	filled.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(filled.Steps, filled.Definition.Artifact.SHA256, filled.ConfigFingerprint)
	d.Payload = mustPayload(t, filled)
	ev, e := workflow.NewEvent(d, 1, workflow.GenesisHash)
	if e != nil {
		t.Fatal("fixture marker", e)
	}
	if e = workflow.ValidateGoalDAGClaimDefinitionV1(ev, body); e != nil {
		t.Fatal("fixture definition", e)
	}
	return d, raw, body
}

func b406Fixture(t *testing.T, now, expiry time.Time) (string, workflow.EventDraft, []byte) {
	t.Helper()
	path, d, _ := dagMarkerFixtureV1(t)
	d, _, body := b406Raw(t, path, d, 1, nil, "", now, expiry)
	return path, d, body
}
func TestB406OldStaticWindowCreationGap(t *testing.T) {
	now := time.Now().UTC()
	path, d, body := b406Fixture(t, now, now.Add(2*time.Minute))
	pin := coldWorkflowInfoV1(t, path)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if ev, e := AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, pin, d, body); e == nil {
		t.Fatalf("old static wrapper incorrectly created exact Window seq=%d head=%s", ev.Seq, ev.EventHash)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("static refusal mutated original child DB")
	}
}

func TestB406ActualWindowCreatedBothOriginalSelectedMembers(t *testing.T) {
	now := time.Now().UTC()
	expiry := now.Add(3 * time.Minute)
	ap, ad, _ := dagMarkerFixtureV1(t)
	ad, ar, ab := b406Raw(t, ap, ad, 1, nil, "", now, expiry)
	am := ar["goal_dag_claim_intent_v1"].(map[string]any)
	bp, bd, _ := dagMarkerFixtureV1(t)
	bd, _, bb := b406Raw(t, bp, bd, 2, am, am["claim_event_hash"].(string), now, expiry)
	for i, row := range []struct {
		path string
		d    workflow.EventDraft
		body []byte
	}{{ap, ad, ab}, {bp, bd, bb}} {
		pin := coldWorkflowInfoV1(t, row.path)
		ev, e := AppendGoalDAGNativeWindowClaimCreatedV2(t.Context(), row.path, pin, row.d, row.body)
		if e != nil || ev.Seq != 1 {
			t.Fatal(i, ev, e)
		}
		post := coldWorkflowInfoV1(t, row.path)
		before := coldWorkflowSnapshotV1(t, filepath.Dir(row.path))
		if e = RequireColdGoalDAGNativeWindowCreatedReservationV2(t.Context(), row.path, post, ev, row.body); e != nil {
			t.Fatal(e)
		}
		cold, e := ReadColdWorkflowChainV1(t.Context(), row.path, post, row.d.WorkspaceHash, row.d.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: ev.EventHash})
		if e != nil || len(cold.Events) != 1 {
			t.Fatal(e)
		}
		m := cold.Snapshot.GoalDAGClaimIntent
		if m == nil || m.WindowMemberOrdinal != uint64(i+1) || m.WorkerRunID == m.ReviewerRunID || cold.Snapshot.LastSeq != 1 {
			t.Fatal("wrong native selected marker")
		}
		for _, id := range []string{m.WorkerRunID, m.ReviewerRunID} {
			yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), row.path, row.d.WorkspaceHash, domain.RunID(id))
			if e != nil || !yes {
				t.Fatal("original reserved Run not recognized", e)
			}
		}
		if _, e = AppendGoalDAGNativeWindowClaimCreatedV2(t.Context(), row.path, post, row.d, row.body); e == nil {
			t.Fatal("duplicate created")
		}
		start := workflow.EventDraft{WorkflowID: row.d.WorkflowID, WorkspaceHash: row.d.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: time.Now().UTC(), Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint})}
		head := ColdWorkflowHeadV1{Sequence: 1, EventHash: ev.EventHash}
		if _, e = AppendGoalDAGNativeSelectedFirstWorkerV1(t.Context(), row.path, post, head, start, row.body); e == nil {
			t.Fatal("static selected first bind bypass")
		}
		if e = RequireColdGoalDAGNativeSelectedCreatedReservationV1(t.Context(), row.path, post, row.d.WorkspaceHash, row.d.WorkflowID, head, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); e == nil {
			t.Fatal("old cold proof adopted Window")
		}
		if e = RequireColdGoalDAGFirstWorkerReservationV1(t.Context(), row.path, post, row.d.WorkspaceHash, row.d.WorkflowID, head, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); e == nil {
			t.Fatal("old legacy two-coordinate cold proof adopted Window")
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(row.path))) {
			t.Fatal("cold or rejected action changed original state")
		}
	}
}

func TestB406ActualWindowGenericFourCoordinateCollision(t *testing.T) {
	now := time.Now().UTC()
	path, d, body := b406Fixture(t, now, now.Add(2*time.Minute))
	pin := coldWorkflowInfoV1(t, path)
	ev, e := AppendGoalDAGNativeWindowClaimCreatedV2(t.Context(), path, pin, d, body)
	if e != nil {
		t.Fatal(e)
	}
	cold, e := workflow.Project([]workflow.Event{ev})
	if e != nil {
		t.Fatal(e)
	}
	m := cold.GoalDAGClaimIntent
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	id := workflow.NewID()
	appendCreated(t, s, id, d.WorkspaceHash)
	for _, st := range []workflow.StepStartedPayload{{StepID: "prepare", RunID: m.WorkerRunID, CreationEventID: domain.NewID("evt")}, {StepID: "prepare", RunID: string(domain.NewRunID()), CreationEventID: m.WorkerCreationEventID}, {StepID: "prepare", RunID: m.ReviewerRunID, CreationEventID: domain.NewID("evt")}, {StepID: "prepare", RunID: string(domain.NewRunID()), CreationEventID: m.ReviewerCreationEventID}} {
		if _, e = s.Append(t.Context(), 1, workflow.EventDraft{WorkflowID: id, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventStepStarted, Payload: mustPayload(t, st)}); !errors.Is(e, workflow.ErrConflict) {
			t.Fatal("reserved role identity escaped", e)
		}
	}
	rows, e := s.Load(t.Context(), id)
	if e != nil || len(rows) != 1 {
		t.Fatal("generic append escaped", e)
	}
}

func TestB406ActualWindowCreatedDenials(t *testing.T) {
	for _, name := range []string{"expired", "future", "hard bound", "wrong pin", "wrong definition", "foreign prior row", "generic", "legacy", "malformed marker"} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC()
			at := now
			expiry := now.Add(2 * time.Minute)
			if name == "expired" {
				at = now.Add(-time.Minute)
				expiry = now.Add(-time.Second)
			}
			if name == "future" {
				at = now.Add(time.Minute)
				expiry = at.Add(2 * time.Minute)
			}
			if name == "hard bound" {
				at = now.Add(-6 * time.Minute)
				expiry = now.Add(2 * time.Minute)
			}
			path, d, body := b406Fixture(t, at, expiry)
			pin := coldWorkflowInfoV1(t, path)
			switch name {
			case "wrong pin":
				other, _, _ := dagMarkerFixtureV1(t)
				pin = coldWorkflowInfoV1(t, other)
			case "wrong definition":
				body = append(body, ' ')
			case "foreign prior row":
				s, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				appendCreated(t, s, workflow.NewID(), dagMarkerDigestV1("4"))
				if e = s.Close(); e != nil {
					t.Fatal(e)
				}
				pin = coldWorkflowInfoV1(t, path)
			case "malformed marker":
				var p workflow.RunCreatedPayload
				if e := json.Unmarshal(d.Payload, &p); e != nil {
					t.Fatal(e)
				}
				p.GoalDAGClaimIntent.ReviewerRunID = p.GoalDAGClaimIntent.WorkerRunID
				d.Payload = mustPayload(t, p)
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			var e error
			switch name {
			case "legacy":
				_, e = AppendGoalDAGClaimCreatedV1(t.Context(), path, pin, d, body)
			case "generic":
				// Legacy Open may create its own transient WAL/SHM and change
				// directory metadata. Test the already-open Append separately;
				// it must not mutate its exact hot store or insert any row.
				originalBody, x := os.ReadFile(path)
				if x != nil {
					t.Fatal(x)
				}
				s, x := Open(path)
				if x != nil {
					t.Fatal(x)
				}
				hotBefore := coldWorkflowSnapshotV1(t, filepath.Dir(path))
				ev, x := s.Append(t.Context(), 0, d)
				if !errors.Is(x, workflow.ErrConflict) || ev.Seq != 0 {
					t.Fatal("reserved generic append escaped", x)
				}
				hotAfter := coldWorkflowSnapshotV1(t, filepath.Dir(path))
				if !reflect.DeepEqual(hotBefore, hotAfter) {
					t.Fatal("reserved append modified already-open legacy store")
				}
				rows, x := s.Load(t.Context(), d.WorkflowID)
				if x != nil || len(rows) != 0 {
					t.Fatal("reserved generic append created event", x)
				}
				if x = s.Close(); x != nil {
					t.Fatal(x)
				}
				final, x := observeColdWorkflowFilesV1(path)
				if x != nil || final.wal != nil || final.shm != nil || !os.SameFile(pin, final.database) || pin.Mode() != final.database.Mode() {
					t.Fatal("legacy lifecycle changed original DB identity/mode or left sidecars", x)
				}
				bodyAfter, x := os.ReadFile(path)
				if x != nil || !bytes.Equal(originalBody, bodyAfter) {
					t.Fatal("legacy lifecycle changed original main DB bytes", x)
				}
				coldAfter := coldWorkflowSnapshotV1(t, filepath.Dir(path))
				if len(before) != len(coldAfter) {
					t.Fatal("legacy lifecycle left unexpected objects")
				}
				for p, meta := range before {
					if p != path && p != filepath.Dir(path) && coldAfter[p] != meta {
						t.Fatal("legacy lifecycle changed unrelated object", p)
					}
				}
				t.Logf("legacy Open/Close observed directory metadata changed=%t; original main bytes and identity invariant; reserved Append exact hot snapshot unchanged", before[filepath.Dir(path)] != coldAfter[filepath.Dir(path)])
				return
			default:
				_, e = AppendGoalDAGNativeWindowClaimCreatedV2(t.Context(), path, pin, d, body)
			}
			if e == nil {
				t.Fatal("denial escaped", name)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("denial modified original file state", name)
			}
		})
	}
}

func TestB406ActualWindowCreatedPostCommitUnknown(t *testing.T) {
	now := time.Now().UTC()
	path, d, body := b406Fixture(t, now, now.Add(3*time.Minute))
	pin := coldWorkflowInfoV1(t, path)
	called := false
	ev, e := appendGoalDAGClaimCreatedV1(t.Context(), path, pin, d, body, goalDAGCreatedWindowV2, func(actual workflow.Event) error {
		called = true
		post := coldWorkflowInfoV1(t, path)
		cold, x := ReadColdWorkflowChainV1(t.Context(), path, post, d.WorkspaceHash, d.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: actual.EventHash})
		if x != nil || len(cold.Events) != 1 {
			t.Fatal("actual row not visible after close", x)
		}
		return errors.New("synthetic acknowledgement loss after exact observed commit")
	})
	if !called || ev.Seq != 1 || !errors.Is(e, ErrGoalDAGClaimCreatedUnconfirmedV1) {
		t.Fatal(called, ev, e)
	}
	post := coldWorkflowInfoV1(t, path)
	cold, e := ReadColdWorkflowChainV1(t.Context(), path, post, d.WorkspaceHash, d.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: ev.EventHash})
	if e != nil || len(cold.Events) != 1 {
		t.Fatal(e)
	}
}

func TestB406ActualWindowCreatedConcurrent(t *testing.T) {
	now := time.Now().UTC()
	path, d, body := b406Fixture(t, now, now.Add(3*time.Minute))
	pin := coldWorkflowInfoV1(t, path)
	type outcome struct {
		event workflow.Event
		err   error
	}
	ch := make(chan outcome, 2)
	ready := make(chan struct{})
	for i := 0; i < 2; i++ {
		go func() {
			<-ready
			ev, e := AppendGoalDAGNativeWindowClaimCreatedV2(t.Context(), path, pin, d, body)
			ch <- outcome{ev, e}
		}()
	}
	close(ready)
	a, b := <-ch, <-ch
	if a.err == nil && b.err == nil {
		t.Fatal("two confirmed creations")
	}
	if a.event.Seq == 0 && b.event.Seq == 0 {
		t.Fatal("neither attempted", a.err, b.err)
	}
	post := coldWorkflowInfoV1(t, path)
	cold, e := ReadColdWorkflowChainV1(t.Context(), path, post, d.WorkspaceHash, d.WorkflowID, nil)
	if e != nil || len(cold.Events) != 1 {
		t.Fatal("exactly one committed original required", e)
	}
}

func TestB406ActualWindowCreatedPostCommitExpiry(t *testing.T) {
	now := time.Now().UTC()
	expiry := now.Add(45 * time.Second)
	path, d, body := b406Fixture(t, now, expiry)
	pin := coldWorkflowInfoV1(t, path)
	called := false
	ev, e := appendGoalDAGClaimCreatedV1(t.Context(), path, pin, d, body, goalDAGCreatedWindowV2, func(actual workflow.Event) error {
		called = true
		entered := time.Now().UTC()
		if !entered.Before(expiry) {
			t.Fatal("fixture expired before the confirmed commit callback", entered.Sub(now))
		}
		post := coldWorkflowInfoV1(t, path)
		cold, x := ReadColdWorkflowChainV1(t.Context(), path, post, d.WorkspaceHash, d.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: actual.EventHash})
		if x != nil || len(cold.Events) != 1 {
			t.Fatal("committed row not independently observed", x)
		}
		observed := time.Now().UTC()
		if !observed.Before(expiry) {
			t.Fatal("fixture expired before independent original row observation", observed.Sub(now))
		}
		t.Logf("commit callback=%s exact cold row=%s", entered.Sub(now), observed.Sub(now))
		time.Sleep(time.Until(expiry) + 100*time.Millisecond)
		return nil
	})
	if !called || ev.Seq != 1 || !errors.Is(e, ErrGoalDAGClaimCreatedUnconfirmedV1) {
		t.Fatal(called, ev, e)
	}
	if time.Now().UTC().Before(expiry) {
		t.Fatal("not actual expiry")
	}
	post := coldWorkflowInfoV1(t, path)
	cold, x := ReadColdWorkflowChainV1(t.Context(), path, post, d.WorkspaceHash, d.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: ev.EventHash})
	if x != nil || len(cold.Events) != 1 {
		t.Fatal(x)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if x = RequireColdGoalDAGNativeWindowCreatedReservationV2(t.Context(), path, post, ev, body); x == nil {
		t.Fatal("expired observation granted fresh proof")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold expired observation mutated state")
	}
	t.Logf("actual expiry and unconfirmed original seq1 at %s", time.Since(now))
}

func TestB406ActualWindowPhysicalPreconditions(t *testing.T) {
	for _, name := range []string{"wide DB mode", "wide directory mode", "hard link", "existing WAL", "existing SHM", "existing rollback journal"} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().UTC()
			path, d, body := b406Fixture(t, now, now.Add(3*time.Minute))
			var e error
			switch name {
			case "wide DB mode":
				e = os.Chmod(path, 0644)
			case "wide directory mode":
				e = os.Chmod(filepath.Dir(path), 0755)
			case "hard link":
				e = os.Link(path, filepath.Join(filepath.Dir(path), "second-link.db"))
			case "existing WAL":
				e = os.WriteFile(path+"-wal", nil, 0600)
			case "existing SHM":
				e = os.WriteFile(path+"-shm", nil, 0600)
			case "existing rollback journal":
				e = os.WriteFile(path+"-journal", nil, 0600)
			}
			if e != nil {
				t.Fatal(e)
			}
			pin := coldWorkflowInfoV1(t, path)
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if ev, e := AppendGoalDAGNativeWindowClaimCreatedV2(t.Context(), path, pin, d, body); e == nil || ev.Seq != 0 {
				t.Fatal("unsafe physical precondition accepted", name, e)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("unsafe original changed", name)
			}
		})
	}
}
func TestB406ActualWindowPostCommitPhysicalModeDrift(t *testing.T) {
	for _, dir := range []bool{false, true} {
		t.Run(fmt.Sprintf("directory=%t", dir), func(t *testing.T) {
			now := time.Now().UTC()
			path, d, body := b406Fixture(t, now, now.Add(3*time.Minute))
			pin := coldWorkflowInfoV1(t, path)
			called := false
			target, mode := path, os.FileMode(0644)
			if dir {
				target, mode = filepath.Dir(path), 0755
			}
			original, e := os.Lstat(target)
			if e != nil {
				t.Fatal(e)
			}
			ev, e := appendGoalDAGClaimCreatedV1(t.Context(), path, pin, d, body, goalDAGCreatedWindowV2, func(actual workflow.Event) error {
				called = true
				post := coldWorkflowInfoV1(t, path)
				cold, x := ReadColdWorkflowChainV1(t.Context(), path, post, d.WorkspaceHash, d.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: actual.EventHash})
				if x != nil || len(cold.Events) != 1 {
					t.Fatal("actual committed row not observed", x)
				}
				if x = os.Chmod(target, mode); x != nil {
					t.Fatal(x)
				}
				changed, x := os.Lstat(target)
				if x != nil || !os.SameFile(original, changed) || changed.Mode() == original.Mode() {
					t.Fatal("same inode chmod not observed", x)
				}
				return nil
			})
			if !called || ev.Seq != 1 || !errors.Is(e, ErrGoalDAGClaimCreatedUnconfirmedV1) {
				t.Fatal(called, ev, e)
			}
			post := coldWorkflowInfoV1(t, path)
			cold, e := ReadColdWorkflowChainV1(t.Context(), path, post, d.WorkspaceHash, d.WorkflowID, &ColdWorkflowHeadV1{Sequence: 1, EventHash: ev.EventHash})
			if e != nil || len(cold.Events) != 1 {
				t.Fatal(e)
			}
			if e = RequireColdGoalDAGNativeWindowCreatedReservationV2(t.Context(), path, post, ev, body); e == nil {
				t.Fatal("wide changed permissions accepted")
			}
		})
	}
}
func TestB406UnsupportedPhysicalIdentityHold(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		t.Skip("native supported platform")
	}
	path, _, _ := dagMarkerFixtureV1(t)
	file, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	dir, e := os.Lstat(filepath.Dir(path))
	if e != nil {
		t.Fatal(e)
	}
	if windowCreatedPrivateIdentityV2(file, dir) {
		t.Fatal("unsupported native private identity proof")
	}
}
