package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func programReservationFixtureB161(t *testing.T) (string, workflow.EventDraft, workflow.GoalDAGClaimIntentV1, workflow.StepStartedPayload, workflow.Event) {
	t.Helper()
	path, draft, def, head, events, out, plan := programStartedFixtureV1(t)
	ev, e := AppendGoalDAGClaimProgramStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, events, out, plan)
	if e != nil || ev.Seq != 4 {
		t.Fatalf("dedicated synthetic Program bind: %v", e)
	}
	cold, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 4, EventHash: ev.EventHash})
	if e != nil || cold.Snapshot == nil || cold.Snapshot.GoalDAGClaimIntent == nil {
		t.Fatal("cold exact Program chain", e)
	}
	var p workflow.StepStartedPayload
	if e = json.Unmarshal(ev.Payload, &p); e != nil {
		t.Fatal(e)
	}
	return path, draft, *cold.Snapshot.GoalDAGClaimIntent, p, ev
}

func TestGoalDAGProgramReservationB161(t *testing.T) {
	path, draft, m, p, _ := programReservationFixtureB161(t)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	for _, id := range []domain.RunID{domain.RunID(m.WorkerRunID), domain.RunID(p.RunID), domain.NewRunID()} {
		got, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, id)
		want := id == domain.RunID(m.WorkerRunID) || id == domain.RunID(p.RunID)
		if e != nil || got != want {
			t.Fatalf("Program bound reservation (want %v): %v %v", want, got, e)
		}
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		t.Fatal(e)
	}
	tx, e := db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	for _, legacy := range []bool{false, true} {
		for _, c := range []struct {
			run      domain.RunID
			creation string
		}{{run: domain.RunID(m.WorkerRunID)}, {creation: m.WorkerCreationEventID}, {run: domain.RunID(p.RunID)}, {creation: p.CreationEventID}} {
			got, e := taskParallelOwnerIDsV2(t.Context(), tx, draft.WorkspaceHash, c.run, c.creation, legacy)
			if e != nil || len(got) != 1 || got[0] != draft.WorkflowID {
				t.Fatalf("owner lookup (legacy=%v): %v %v", legacy, got, e)
			}
		}
	}
	if e = tx.Rollback(); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold owner lookup changed store")
	}
	if e = RequireColdGoalDAGFirstWorkerReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, ColdWorkflowHeadV1{Sequence: 1, EventHash: decisionDeliverySQLiteBare("old")}, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); !errors.Is(e, workflow.ErrConflict) {
		t.Fatalf("old first Work proof restored: %v", e)
	}
}

func TestGoalDAGProgramReservationOldClaimB161(t *testing.T) {
	for _, which := range []string{"worker-run", "worker-creation", "program-run", "program-creation", "none"} {
		t.Run(which, func(t *testing.T) {
			path, draft, m, p, _ := programReservationFixtureB161(t)
			match := which
			if which == "program-run" || which == "program-creation" {
				m.WorkerRunID = p.RunID
				m.WorkerCreationEventID = p.CreationEventID
			}
			if which != "none" {
				if which == "worker-run" || which == "program-run" {
					match = "run"
				} else {
					match = "creation"
				}
			}
			f := settledOrdinaryClaimFixtureB154(t, draft.WorkspaceHash, m, match)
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
			if which == "none" {
				if e != nil {
					t.Fatalf("unrelated old claim: %v", e)
				}
				return
			}
			if !errors.Is(e, workflow.ErrConflict) {
				t.Fatalf("old claim used reserved %s: %v", which, e)
			}
			var n int
			if e = s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM workflow_events WHERE workflow_id=?", f.created.WorkflowID).Scan(&n); e != nil || n != 1 {
				t.Fatalf("old rejected wave changed chain: %d %v", n, e)
			}
		})
	}
}

func TestGoalDAGProgramReservationInvalidB161(t *testing.T) {
	for _, mode := range []string{"generic", "corrupt", "duplicate-worker", "wrong-role", "unknown-field", "extra"} {
		t.Run(mode, func(t *testing.T) {
			path, draft, def, head, events, out, plan := programStartedFixtureV1(t)
			if mode == "generic" {
				s, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				defer s.Close()
				if _, e = s.Append(t.Context(), head.Sequence, draft); !errors.Is(e, workflow.ErrConflict) {
					t.Fatalf("generic appended Program: %v", e)
				}
				return
			}
			if mode == "extra" || mode == "corrupt" {
				ev, e := AppendGoalDAGClaimProgramStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, events, out, plan)
				if e != nil {
					t.Fatal(e)
				}
				if mode == "corrupt" {
					coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE workflow_events SET payload_json=? WHERE workflow_id=? AND seq=?`, []byte("{}"), draft.WorkflowID, 4)
				} else {
					extra, e := workflow.NewEvent(draft, 5, ev.EventHash)
					if e != nil {
						t.Fatal(e)
					}
					coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, extra.WorkflowID, extra.WorkspaceHash, extra.Seq, extra.EventID, extra.SchemaVersion, extra.OccurredAt.Format("2006-01-02T15:04:05.999999999Z07:00"), extra.Type, []byte(extra.Payload), extra.PrevHash, extra.EventHash)
				}
			} else {
				var p map[string]any
				if e := json.Unmarshal(draft.Payload, &p); e != nil {
					t.Fatal(e)
				}
				if mode == "duplicate-worker" {
					cold, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
					if e != nil {
						t.Fatal(e)
					}
					p["run_id"] = cold.Snapshot.GoalDAGClaimIntent.WorkerRunID
				} else if mode == "wrong-role" {
					p["step_id"] = "review"
				} else {
					p["extra_field"] = true
				}
				raw, e := json.Marshal(p)
				if e != nil {
					t.Fatal(e)
				}
				draft.Payload = raw
				before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
				if _, e = AppendGoalDAGClaimProgramStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, events, out, plan); e == nil {
					t.Fatal("invalid dedicated Program accepted")
				}
				if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
					t.Fatal("rejected Program changed cold store")
				}
				ev, e := workflow.NewEvent(draft, 4, head.EventHash)
				if e != nil {
					t.Fatal(e)
				}
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, ev.WorkflowID, ev.WorkspaceHash, ev.Seq, ev.EventID, ev.SchemaVersion, ev.OccurredAt.Format("2006-01-02T15:04:05.999999999Z07:00"), ev.Type, []byte(ev.Payload), ev.PrevHash, ev.EventHash)
			}
			if _, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, domain.NewRunID()); e == nil {
				t.Fatal("invalid Program downgraded to negative lookup")
			}
		})
	}
}
