package sqlite

import (
	"encoding/json"
	"github.com/fxbin/yifold/internal/domain"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

func TestNativeSelectedWorkerB255ExactProjection(t *testing.T) {
	path, d, body := b240SelectedFixture(t)
	created, e := AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, body)
	if e != nil {
		t.Fatal(e)
	}
	var payload workflow.RunCreatedPayload
	if e = json.Unmarshal(created.Payload, &payload); e != nil {
		t.Fatal(e)
	}
	m := payload.GoalDAGClaimIntent
	draft := workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: time.Now().UTC(), Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint})}
	second, e := workflow.NewEvent(draft, 2, created.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = workflow.Project([]workflow.Event{created, second}); e != nil {
		t.Fatal("valid B240 original selected marker cannot project exact first native binding:", e)
	}
}

func b255FirstWorker(t *testing.T) (string, workflow.Event, workflow.EventDraft, []byte, *workflow.GoalDAGClaimIntentV1) {
	t.Helper()
	path, d, body := b240SelectedFixture(t)
	created, e := AppendGoalDAGNativeSelectedClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, body)
	if e != nil {
		t.Fatal(e)
	}
	var p workflow.RunCreatedPayload
	if e = json.Unmarshal(created.Payload, &p); e != nil {
		t.Fatal(e)
	}
	m := p.GoalDAGClaimIntent
	draft := workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: time.Now().UTC(), Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint})}
	return path, created, draft, body, m
}
func TestNativeSelectedWorkerB255DedicatedActual(t *testing.T) {
	path, created, draft, body, m := b255FirstWorker(t)
	pin := coldWorkflowInfoV1(t, path)
	head := ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if _, e := AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, pin, head, draft, body); e == nil {
		t.Fatal("old path accepted selected")
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("old route mutated")
	}
	ev, e := AppendGoalDAGNativeSelectedFirstWorkerV1(t.Context(), path, pin, head, draft, body)
	if e != nil || ev.Seq != 2 {
		t.Fatal("exact selected append", e)
	}
	pin = coldWorkflowInfoV1(t, path)
	bound := ColdWorkflowHeadV1{Sequence: 2, EventHash: ev.EventHash}
	c, e := ReadColdWorkflowChainV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, &bound)
	if e != nil || len(c.Events) != 2 || !reflect.DeepEqual(c.Events[0], created) || !reflect.DeepEqual(c.Events[1], ev) || c.Snapshot.GoalDAGClaimIntent == nil || !c.Snapshot.GoalDAGClaimIntent.HasNativeSelectedClaimV1() {
		t.Fatal("exact selected cold readback", e)
	}
	after := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	runID := domain.RunID(m.WorkerRunID)
	if e = RequireColdGoalDAGNativeSelectedFirstWorkerReservationV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, head, bound, runID, m.WorkerCreationEventID); e != nil {
		t.Fatal("exact reservation", e)
	}
	for _, x := range []struct {
		h, b ColdWorkflowHeadV1
		r    domain.RunID
		c    string
	}{
		{bound, bound, runID, m.WorkerCreationEventID}, {head, head, runID, m.WorkerCreationEventID}, {head, bound, domain.NewRunID(), m.WorkerCreationEventID}, {head, bound, runID, domain.NewID("evt")},
	} {
		if e = RequireColdGoalDAGNativeSelectedFirstWorkerReservationV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, x.h, x.b, x.r, x.c); e == nil {
			t.Fatal("bad reservation accepted")
		}
	}
	if yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, runID); e != nil || !yes {
		t.Fatal("generic original run no longer reserved", e)
	}
	if _, e = AppendGoalDAGNativeSelectedFirstWorkerV1(t.Context(), path, pin, head, draft, body); e == nil {
		t.Fatal("selected duplicate")
	}
	if !reflect.DeepEqual(after, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold and duplicate mutated")
	}
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(t.Context(), 2, workflow.EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash, Type: workflow.EventWorkflowPaused, Payload: mustPayload(t, workflow.ControlPayload{Reason: "synthetic"})}); e == nil {
		s.Close()
		t.Fatal("selected generic seq3")
	}
	ordinary := workflow.NewID()
	appendCreated(t, s, ordinary, draft.WorkspaceHash)
	for _, x := range []workflow.StepStartedPayload{{StepID: "prepare", RunID: m.WorkerRunID, CreationEventID: domain.NewID("evt")}, {StepID: "prepare", RunID: string(domain.NewRunID()), CreationEventID: m.WorkerCreationEventID}} {
		if _, e = s.Append(t.Context(), 1, workflow.EventDraft{WorkflowID: ordinary, WorkspaceHash: draft.WorkspaceHash, Type: workflow.EventStepStarted, Payload: mustPayload(t, x)}); e == nil {
			s.Close()
			t.Fatal("foreign borrowed original coords")
		}
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
}
func TestNativeSelectedWorkerB255RejectDrift(t *testing.T) {
	for _, kind := range []string{"run", "creation", "cfg", "attempt", "expiry", "future", "foreign_pin", "head", "definition", "workspace", "generic"} {
		t.Run(kind, func(t *testing.T) {
			path, created, draft, body, m := b255FirstWorker(t)
			pin := coldWorkflowInfoV1(t, path)
			head := ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash}
			var started workflow.StepStartedPayload
			if e := json.Unmarshal(draft.Payload, &started); e != nil {
				t.Fatal(e)
			}
			switch kind {
			case "run":
				started.RunID = string(domain.NewRunID())
			case "creation":
				started.CreationEventID = domain.NewID("evt")
			case "cfg":
				started.ConfigFingerprint = dagMarkerDigestV1("a")
			case "attempt":
				started.Attempt = 2
			case "expiry":
				draft.OccurredAt, _ = time.Parse(time.RFC3339Nano, m.ExpiresAt)
			case "future":
				draft.OccurredAt = time.Now().UTC().Add(time.Second * 10)
			case "foreign_pin":
				other, _, _ := b240SelectedFixture(t)
				pin = coldWorkflowInfoV1(t, other)
			case "head":
				head.EventHash = created.PrevHash
			case "definition":
				body = append([]byte(nil), body...)
				body = append(body, ' ')
			case "workspace":
				draft.WorkspaceHash = dagMarkerDigestV1("c")
				if draft.WorkspaceHash == created.WorkspaceHash {
					draft.WorkspaceHash = dagMarkerDigestV1("b")
				}
			}
			draft.Payload = mustPayload(t, started)
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if kind == "generic" {
				s, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				_, e = s.Append(t.Context(), 1, draft)
				ce := s.Close()
				if e == nil || ce != nil {
					t.Fatal("generic selected seq2 accepted")
				}
				return
			}
			if _, e := AppendGoalDAGNativeSelectedFirstWorkerV1(t.Context(), path, pin, head, draft, body); e == nil {
				t.Fatal("bad candidate accepted")
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("bad candidate modified original")
			}
		})
	}
}

func TestNativeSelectedWorkerB255ExtraHistoryBlocksSelectedOnly(t *testing.T) {
	for _, stage := range []string{"before_same", "before_foreign", "after_same", "after_foreign"} {
		t.Run(stage, func(t *testing.T) {
			path, created, draft, body, m := b255FirstWorker(t)
			pin := coldWorkflowInfoV1(t, path)
			head := ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash}
			run := domain.RunID(m.WorkerRunID)
			if e := RequireColdGoalDAGNativeSelectedCreatedReservationV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, head, run, m.WorkerCreationEventID); e != nil {
				t.Fatal("fresh exact selected seq1", e)
			}
			var bound ColdWorkflowHeadV1
			if stage[:5] == "after" {
				ev, e := AppendGoalDAGNativeSelectedFirstWorkerV1(t.Context(), path, pin, head, draft, body)
				if e != nil {
					t.Fatal(e)
				}
				bound = ColdWorkflowHeadV1{Sequence: 2, EventHash: ev.EventHash}
			}
			s, e := Open(path)
			if e != nil {
				t.Fatal(e)
			}
			wh := draft.WorkspaceHash
			if stage[len(stage)-7:] == "foreign" {
				wh = dagMarkerDigestV1("c")
				if wh == draft.WorkspaceHash {
					wh = dagMarkerDigestV1("b")
				}
			}
			ordinary := workflow.NewID()
			appendCreated(t, s, ordinary, wh)
			if e = s.Close(); e != nil {
				t.Fatal(e)
			}
			pin = coldWorkflowInfoV1(t, path)
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if stage[:5] == "after" {
				if e = RequireColdGoalDAGNativeSelectedFirstWorkerReservationV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, head, bound, run, m.WorkerCreationEventID); e == nil {
					t.Fatal("extra postbind history permitted")
				}
			} else {
				if e = RequireColdGoalDAGNativeSelectedCreatedReservationV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, head, run, m.WorkerCreationEventID); e == nil {
					t.Fatal("extra prebind history permitted")
				}
				if _, e = AppendGoalDAGNativeSelectedFirstWorkerV1(t.Context(), path, pin, head, draft, body); e == nil {
					t.Fatal("extra history advanced selected")
				}
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("extra rejection mutated DB")
			}
		})
	}
}

func TestNativeSelectedWorkerB255NativeIngressRejectsOldAndSidecar(t *testing.T) {
	t.Run("legacy_marker", func(t *testing.T) {
		path, d, body := dagMarkerFixtureV1(t)
		ev, e := AppendGoalDAGClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), d, body)
		if e != nil {
			t.Fatal(e)
		}
		var p workflow.RunCreatedPayload
		if e = json.Unmarshal(ev.Payload, &p); e != nil {
			t.Fatal(e)
		}
		m := p.GoalDAGClaimIntent
		first := ColdWorkflowHeadV1{Sequence: 1, EventHash: ev.EventHash}
		pin := coldWorkflowInfoV1(t, path)
		draft := workflow.EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: workflow.EventStepStarted, OccurredAt: time.Now().UTC(), Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: m.WorkerRunID, CreationEventID: m.WorkerCreationEventID, ConfigFingerprint: m.WorkerConfigFingerprint})}
		before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
		if _, e = AppendGoalDAGNativeSelectedFirstWorkerV1(t.Context(), path, pin, first, draft, body); e == nil {
			t.Fatal("legacy acquired native selected binding")
		}
		if e = RequireColdGoalDAGNativeSelectedCreatedReservationV1(t.Context(), path, pin, d.WorkspaceHash, d.WorkflowID, first, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); e == nil {
			t.Fatal("legacy acquired native selected reservation proof")
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
			t.Fatal("old route mutated")
		}
		if _, e = AppendGoalDAGClaimFirstWorkerV1(t.Context(), path, pin, first, draft, body); e != nil {
			t.Fatal("old binding no longer works", e)
		}
	})
	t.Run("zero_wal", func(t *testing.T) {
		path, created, draft, body, m := b255FirstWorker(t)
		pin := coldWorkflowInfoV1(t, path)
		head := ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash}
		if e := os.WriteFile(path+"-wal", nil, 0600); e != nil {
			t.Fatal(e)
		}
		before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
		if e := RequireColdGoalDAGNativeSelectedCreatedReservationV1(t.Context(), path, pin, draft.WorkspaceHash, draft.WorkflowID, head, domain.RunID(m.WorkerRunID), m.WorkerCreationEventID); e == nil {
			t.Fatal("selected sidecar accepted")
		}
		if _, e := AppendGoalDAGNativeSelectedFirstWorkerV1(t.Context(), path, pin, head, draft, body); e == nil {
			t.Fatal("selected sidecar append")
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
			t.Fatal("sidecar rejection mutated")
		}
	})
}
