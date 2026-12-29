package sqlite

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// The dedicated writer gets the existing B151 deterministic declaration fixture;
// no actual Run, model transport, Journal writer or Task acceptance is performed.
func settledReservationFixtureB154(t *testing.T) (string, workflow.EventDraft, workflow.GoalDAGClaimIntentV1) {
	t.Helper()
	path, draft, def, head, events, out := workerFinishedFixtureV1(t)
	ev, e := AppendGoalDAGClaimWorkerFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, events, out)
	if e != nil || ev.Seq != 3 {
		t.Fatalf("dedicated synthetic settlement failed: %v", e)
	}
	cold, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 3, EventHash: ev.EventHash})
	if e != nil || cold.Snapshot == nil || cold.Snapshot.GoalDAGClaimIntent == nil {
		t.Fatal("cold settled chain", e)
	}
	return path, draft, *cold.Snapshot.GoalDAGClaimIntent
}

func TestGoalDAGSettledReservationColdB154(t *testing.T) {
	path, draft, m := settledReservationFixtureB154(t)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	got, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, domain.RunID(m.WorkerRunID))
	if e != nil || !got {
		t.Fatalf("settled original owner lost: %v", e)
	}
	got, e = HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, domain.NewRunID())
	if e != nil || got {
		t.Fatalf("settled intact chain made unrelated negative unknown: %v", e)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold reads mutated store")
	}
	// The exact seq1-only API is deliberately not reusable after settlement.
	if e = RequireColdGoalDAGFirstWorkerReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, ColdWorkflowHeadV1{Sequence: 1, EventHash: decisionDeliverySQLiteBare("old")}, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); !errors.Is(e, workflow.ErrConflict) {
		t.Fatalf("settled marker reauthorized: %v", e)
	}
}

// Rebuild a valid existing ordinary V2 declaration in the same workspace as
// the settled marker, so real old SQLite append tests hit the common owner
// query (not an arbitrary JSON insertion or a fake execution).
func settledOrdinaryClaimFixtureB154(t *testing.T, workspace string, m workflow.GoalDAGClaimIntentV1, which string) dagCollisionClaimFixtureV1 {
	t.Helper()
	f := dagCollisionFixtureV1(t, "ordinary", &m, which)
	var d workflow.Definition
	var p workflow.TaskParallelCreatedPayloadV2
	var w workflow.TaskParallelWavePayloadV2
	if e := json.Unmarshal(f.def, &d); e != nil {
		t.Fatal(e)
	}
	if e := json.Unmarshal(f.created.Payload, &p); e != nil {
		t.Fatal(e)
	}
	if e := json.Unmarshal(f.wave.Payload, &w); e != nil {
		t.Fatal(e)
	}
	d.WorkspaceHash = workspace
	var e error
	f.def, e = json.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	p.Definition.Artifact = decisionDeliverySQLiteRef(string(f.def))
	f.ref = p.Definition
	f.workspace = workspace
	wid, e := workflow.TaskParallelWorkflowIDV2(p.ReviewedPlanDigest, p.Definition.Artifact.SHA256, p.BaseConfigFingerprint, d.MaxModelRequests)
	if e != nil {
		t.Fatal(e)
	}
	payload, e := workflow.EncodeTaskParallelPayloadV2(p)
	if e != nil {
		t.Fatal(e)
	}
	f.created, e = workflow.NewTaskParallelEventV2(workflow.EventDraft{WorkflowID: wid, WorkspaceHash: workspace, Type: workflow.TaskParallelCreatedV2, OccurredAt: f.created.OccurredAt, Payload: payload}, domain.NewID("evt"), 1, workflow.GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	snap, e := workflow.ProjectTaskParallelV2([]workflow.Event{f.created}, f.def)
	if e != nil {
		t.Fatal(e)
	}
	w.ClaimDigest = ""
	w.ClaimDigest, e = snap.WaveDigestV2(w)
	if e != nil {
		t.Fatal(e)
	}
	payload, e = workflow.EncodeTaskParallelPayloadV2(w)
	if e != nil {
		t.Fatal(e)
	}
	f.wave, e = workflow.NewTaskParallelEventV2(workflow.EventDraft{WorkflowID: wid, WorkspaceHash: workspace, Type: workflow.TaskParallelWaveClaimedV2, OccurredAt: f.wave.OccurredAt, Payload: payload}, domain.NewID("evt"), 2, f.created.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func TestGoalDAGSettledReservationOldClaimB154(t *testing.T) {
	for _, which := range []string{"run", "creation", "none"} {
		t.Run(which, func(t *testing.T) {
			path, draft, m := settledReservationFixtureB154(t)
			f := settledOrdinaryClaimFixtureB154(t, draft.WorkspaceHash, m, which)
			s, e := Open(path)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			if e = s.SaveDefinition(t.Context(), f.workspace, f.ref, 0); e != nil {
				t.Fatal(e)
			}
			if e = f.append(t, s, f.created); e != nil {
				t.Fatal(e)
			}
			e = f.append(t, s, f.wave)
			if which != "none" {
				if !errors.Is(e, workflow.ErrConflict) {
					t.Fatalf("old claim borrowed settled reservation: %v", e)
				}
				var count int
				if e = s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM workflow_events WHERE workflow_id=?", f.created.WorkflowID).Scan(&count); e != nil || count != 1 {
					t.Fatalf("rejected old wave mutated chain: %d %v", count, e)
				}
			} else if e != nil {
				t.Fatalf("unrelated old claim rejected: %v", e)
			}
		})
	}
}

func TestGoalDAGSettlementInvalidScopeB154(t *testing.T) {
	for _, mode := range []string{"generic", "failed", "malformed", "corrupt", "extra"} {
		t.Run(mode, func(t *testing.T) {
			path, draft, def, head, events, out := workerFinishedFixtureV1(t)
			if mode == "corrupt" || mode == "extra" {
				ev, e := AppendGoalDAGClaimWorkerFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, events, out)
				if e != nil {
					t.Fatal(e)
				}
				if mode == "corrupt" {
					coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE workflow_events SET payload_json=? WHERE workflow_id=? AND seq=?`, []byte("{}"), draft.WorkflowID, ev.Seq)
				} else {
					// Synthetic externally injected future row is not a supported
					// next-stage schema and must not expose a negative lookup.
					extra, e := workflow.NewEvent(draft, 4, ev.EventHash)
					if e != nil {
						t.Fatal(e)
					}
					coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, extra.WorkflowID, extra.WorkspaceHash, extra.Seq, extra.EventID, extra.SchemaVersion, extra.OccurredAt.Format("2006-01-02T15:04:05.999999999Z07:00"), extra.Type, []byte(extra.Payload), extra.PrevHash, extra.EventHash)
				}
				if _, e = HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, domain.NewRunID()); e == nil {
					t.Fatal("corrupted settlement downgraded")
				}
				return
			}
			if mode == "generic" {
				s, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				defer s.Close()
				if _, e = s.Append(t.Context(), head.Sequence, draft); !errors.Is(e, workflow.ErrConflict) {
					t.Fatalf("generic append obtained reserved seq3: %v", e)
				}
				var n int
				if e = s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM workflow_events WHERE workflow_id=?", draft.WorkflowID).Scan(&n); e != nil || n != 2 {
					t.Fatal("generic append changed chain")
				}
				return
			}
			var payload workflow.StepFinishedPayload
			if e := json.Unmarshal(draft.Payload, &payload); e != nil {
				t.Fatal(e)
			}
			if mode == "failed" {
				payload.State = workflow.StepFailed
				payload.ErrorClass = "synthetic failure"
			} else {
				payload.Output.SHA = decisionDeliverySQLiteSHA("different output")
			}
			raw, e := json.Marshal(payload)
			if e != nil {
				t.Fatal(e)
			}
			draft.Payload = raw
			// Actual dedicated failed-settlement rejection before any row. Then emulate
			// externally tampered but hash-valid persisted declaration for scanner only.
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if _, e = AppendGoalDAGClaimWorkerFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, events, out); e == nil {
				t.Fatal("failed Worker settlement accepted")
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("rejected dedicated settlement changed store")
			}
			ev, e := workflow.NewEvent(draft, 3, head.EventHash)
			if e != nil {
				t.Fatal(fmt.Sprintf("generic event envelope fixture: %v", e))
			}
			coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, ev.WorkflowID, ev.WorkspaceHash, ev.Seq, ev.EventID, ev.SchemaVersion, ev.OccurredAt.Format("2006-01-02T15:04:05.999999999Z07:00"), ev.Type, []byte(ev.Payload), ev.PrevHash, ev.EventHash)
			if _, e = HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, domain.NewRunID()); e == nil {
				t.Fatal("hash-valid failed settlement downgraded")
			}
		})
	}
}
