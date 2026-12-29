package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestGoalDAGReviewStartedV1StrictDomainAndOwner(t *testing.T) {
	path, draft, definition, head, proof := programFinishedFixtureV1WithPartition(t, "success", true)
	finished, e := AppendGoalDAGClaimProgramFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, proof)
	if e != nil {
		t.Fatal(e)
	}
	head = ColdWorkflowHeadV1{Sequence: 5, EventHash: finished.EventHash}
	chain, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
	if e != nil {
		t.Fatal(e)
	}
	var def workflow.Definition
	if json.Unmarshal(definition, &def) != nil || def.StageModelBudgets == nil {
		t.Fatal("partition fixture not bound")
	}
	started := workflow.StepStartedPayload{StepID: "review", Attempt: 1, RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), ConfigFingerprint: dagMarkerDigestV1("f"), Input: workflow.StepIO{Ref: dagMarkerDigestV1("6"), SHA: dagMarkerDigestV1("6"), Summary: "goal DAG Reviewer plan"}}
	draft.Type = workflow.EventStepStarted
	draft.OccurredAt = finished.OccurredAt.Add(time.Second)
	draft.Payload, e = canonicaljson.Marshal(started)
	if e != nil {
		t.Fatal(e)
	}
	ev, e := workflow.NewEvent(draft, 6, head.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	t.Run("domain exact seq6", func(t *testing.T) {
		if p, e := workflow.Project(append(append([]workflow.Event{}, chain.Events...), ev)); e != nil || p == nil || p.LastSeq != 6 {
			t.Fatal("valid dedicated Reviewer bind rejected", e)
		}
	})
	t.Run("all original reserved owners", func(t *testing.T) {
		coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `INSERT INTO workflow_events(workflow_id,workspace_hash,seq,event_id,schema_version,occurred_at,event_type,payload_json,prev_hash,event_hash) VALUES(?,?,?,?,?,?,?,?,?,?)`, ev.WorkflowID, ev.WorkspaceHash, ev.Seq, ev.EventID, ev.SchemaVersion, ev.OccurredAt.Format(time.RFC3339Nano), ev.Type, []byte(ev.Payload), ev.PrevHash, ev.EventHash)
		before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
		for _, run := range []domain.RunID{proof.WorkerEvents[0].RunID, proof.ProgramEvents[0].RunID, domain.RunID(started.RunID)} {
			yes, e := HasTaskParallelRunReservationColdFirstV1(t.Context(), path, draft.WorkspaceHash, run)
			if e != nil || !yes {
				t.Fatal("dedicated seq6 lost original reservation", e)
			}
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
			t.Fatal("cold scan wrote")
		}
	})
}

func reviewStartedFixtureV1(t *testing.T, partitioned bool) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, GoalDAGReviewStartedEvidenceV1, GoalDAGReviewPlanV1) {
	t.Helper()
	return reviewStartedFixtureV1WithMutation(t, partitioned, false)
}

func reviewStartedFixtureV1WithMutation(t *testing.T, partitioned, patched bool) (string, workflow.EventDraft, []byte, ColdWorkflowHeadV1, GoalDAGReviewStartedEvidenceV1, GoalDAGReviewPlanV1) {
	t.Helper()
	path, draft, definition, head, previous := programFinishedFixtureV1WithMutation(t, "success", partitioned, patched)
	finished, e := AppendGoalDAGClaimProgramFinishedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, definition, previous)
	if e != nil {
		t.Fatal(e)
	}
	head = ColdWorkflowHeadV1{Sequence: 5, EventHash: finished.EventHash}
	chain, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
	if e != nil {
		t.Fatal(e)
	}
	var def workflow.Definition
	var worker, pf workflow.StepFinishedPayload
	var programCfg contract.FrozenRunConfig
	var script goalDAGProgramPlanEnvelopeV1
	if json.Unmarshal(definition, &def) != nil || json.Unmarshal(chain.Events[2].Payload, &worker) != nil || json.Unmarshal(finished.Payload, &pf) != nil || json.Unmarshal(previous.FrozenProgramConfig, &programCfg) != nil || json.Unmarshal(previous.ProgramPlan, &script) != nil {
		t.Fatal("fixture proof")
	}
	cfg := programCfg.Projection
	cfg.Preset = "read-only"
	cfg.Policy.Write = "deny"
	cfg.Policy.Exec = "deny"
	cfg.Verification.Commands = 0
	cfg.Verification.Fingerprint, e = contract.FingerprintVerificationCommands(nil)
	if e != nil {
		t.Fatal(e)
	}
	frozen, e := contract.NewFrozenRunConfig(dagMarkerDigestV1("f"), cfg)
	if e != nil {
		t.Fatal(e)
	}
	proof := GoalDAGReviewStartedEvidenceV1{Program: previous, ReviewPrompt: []byte("Synthetic native-shaped independent reviewer prompt; no model")}
	proof.FrozenReviewerConfig, e = contract.EncodeRedactedJSON(frozen)
	if e != nil {
		t.Fatal(e)
	}
	c := GoalDAGReviewCoordinatesV1{WorkerRunID: previous.WorkerEvents[0].RunID, WorkerCreationEventID: previous.WorkerEvents[0].EventID, ProgramRunID: previous.ProgramEvents[0].RunID, ProgramCreationEventID: previous.ProgramEvents[0].EventID, ReviewRunID: domain.NewRunID(), ReviewCreationEventID: domain.NewID("evt")}
	cap, _, e := def.StageModelRequestLimitV1("review")
	if e != nil {
		t.Fatal(e)
	}
	plan := GoalDAGReviewPlanV1{Version: 1, WorkflowID: draft.WorkflowID, ProgramFinishedEventHash: finished.EventHash, DefinitionSHA256: chain.Snapshot.Definition.Artifact.SHA256, Coordinates: c, WorkerTerminal: *worker.Terminal, ProgramTerminal: *pf.Terminal, WorkerOutputSHA256: worker.Output.SHA, ProgramOutputSHA256: pf.Output.SHA, SubjectVersion: script.SubjectVersion, AcceptanceDigest: def.Verification.Digest, ReviewerConfigFingerprint: frozen.ConfigFingerprint, ReviewerMaxModelRequests: cap, FrozenReviewerConfigSHA256: reviewDigestV1(proof.FrozenReviewerConfig), PromptSHA256: reviewDigestV1(proof.ReviewPrompt)}
	rewriteReviewFixtureV1(t, &draft, &proof, plan)
	draft.OccurredAt = finished.OccurredAt.Add(time.Second)
	return path, draft, definition, head, proof, plan
}
func rewriteReviewFixtureV1(t *testing.T, draft *workflow.EventDraft, proof *GoalDAGReviewStartedEvidenceV1, plan GoalDAGReviewPlanV1) {
	t.Helper()
	var e error
	proof.ReviewPlan, e = contract.EncodeRedactedJSON(plan)
	if e != nil {
		t.Fatal(e)
	}
	sha := reviewDigestV1(proof.ReviewPlan)
	draft.Type = workflow.EventStepStarted
	draft.Payload, e = canonicaljson.Marshal(workflow.StepStartedPayload{StepID: "review", Attempt: 1, RunID: string(plan.Coordinates.ReviewRunID), CreationEventID: plan.Coordinates.ReviewCreationEventID, ConfigFingerprint: plan.ReviewerConfigFingerprint, Input: workflow.StepIO{Ref: sha, SHA: sha, Summary: "goal DAG Reviewer plan"}})
	if e != nil {
		t.Fatal(e)
	}
}
func TestGoalDAGReviewStartedV1ExactProof(t *testing.T) {
	path, draft, def, head, proof, plan := reviewStartedFixtureV1(t, true)
	event, e := AppendGoalDAGClaimReviewStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof)
	if e != nil || event.Seq != 6 || event.PrevHash != head.EventHash {
		t.Fatal("exact dedicated Reviewer reservation", e)
	}
	head6 := ColdWorkflowHeadV1{Sequence: 6, EventHash: event.EventHash}
	chain, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head6)
	if e != nil || len(chain.Events) != 6 || chain.Snapshot.StepRuns["review"] != string(plan.Coordinates.ReviewRunID) || chain.Snapshot.Steps[2].State != workflow.StepRunning || chain.Snapshot.Steps[3].State != workflow.StepPending || chain.Snapshot.Finished {
		t.Fatal("exact seq6, no reviewer settlement/accept", e)
	}
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	if e = RequireColdGoalDAGReviewReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, head6, plan.Coordinates); e != nil {
		t.Fatal(e)
	}
	c := plan.Coordinates
	c.ReviewCreationEventID = domain.NewID("evt")
	if e = RequireColdGoalDAGReviewReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, head6, c); e == nil {
		t.Fatal("wrong Review creation accepted")
	}
	c = plan.Coordinates
	if e = RequireColdGoalDAGProgramFinishedReservationV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, head, c.WorkerRunID, c.WorkerCreationEventID, c.ProgramRunID, c.ProgramCreationEventID); e == nil {
		t.Fatal("old seq5 authority resurrected")
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		t.Fatal(e)
	}
	tx, e := db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	for _, legacy := range []bool{true, false} {
		for _, q := range []struct {
			run      domain.RunID
			creation string
		}{{run: c.WorkerRunID}, {creation: c.WorkerCreationEventID}, {run: c.ProgramRunID}, {creation: c.ProgramCreationEventID}, {run: c.ReviewRunID}, {creation: c.ReviewCreationEventID}} {
			owners, e := taskParallelOwnerIDsV2(t.Context(), tx, draft.WorkspaceHash, q.run, q.creation, legacy)
			if e != nil || len(owners) != 1 || owners[0] != draft.WorkflowID {
				t.Fatal("exact six shared owners", e)
			}
		}
	}
	if e = errors.Join(tx.Rollback(), db.Close()); e != nil {
		t.Fatal(e)
	}
	if _, e = AppendGoalDAGClaimReviewStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof); e == nil || !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("duplicate seq5 wrote", e)
	}
	next := draft
	next.Type = workflow.EventStepFinished
	next.Payload = mustPayload(t, workflow.StepFinishedPayload{StepID: "review", Attempt: 1, State: workflow.StepSucceeded, Output: workflow.StepIO{Ref: dagMarkerDigestV1("3"), SHA: dagMarkerDigestV1("3")}, Terminal: &workflow.RunAnchor{Sequence: 7, EventHash: dagMarkerDigestV1("4")[7:]}})
	next.OccurredAt = event.OccurredAt.Add(time.Second)
	ev, e := workflow.NewEvent(next, 7, event.EventHash)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = workflow.Project(append(chain.Events, ev)); e == nil {
		t.Fatal("seq7 unsupported")
	}
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if _, e = store.Append(t.Context(), 6, next); !errors.Is(e, workflow.ErrConflict) {
		t.Fatal("generic seq7 bypass", e)
	}
}

func TestGoalDAGReviewStartedV1RejectUntrusted(t *testing.T) {
	for _, mode := range []string{"legacy partition absent", "wrong cap", "wrong subject", "wrong definition", "wrong program terminal", "missing prior proof", "forged Program output", "wrong prompt digest", "wrong config digest", "writable config", "wrong provider", "duplicate run", "duplicate creation", "nonempty dependencies", "wrong head", "generic append", "foreign marker", "old run collision", "old creation collision"} {
		t.Run(mode, func(t *testing.T) {
			path, draft, def, head, proof, plan := reviewStartedFixtureV1(t, mode != "legacy partition absent")
			switch mode {
			case "wrong cap":
				plan.ReviewerMaxModelRequests++
				rewriteReviewFixtureV1(t, &draft, &proof, plan)
			case "wrong subject":
				plan.SubjectVersion = dagMarkerDigestV1("7")
				rewriteReviewFixtureV1(t, &draft, &proof, plan)
			case "wrong definition":
				plan.DefinitionSHA256 = dagMarkerDigestV1("7")
				rewriteReviewFixtureV1(t, &draft, &proof, plan)
			case "wrong program terminal":
				plan.ProgramTerminal.EventHash = dagMarkerDigestV1("7")[7:]
				rewriteReviewFixtureV1(t, &draft, &proof, plan)
			case "missing prior proof":
				proof.Program.ProgramEvents = nil
			case "forged Program output":
				proof.Program.ProgramOutput = []byte("fabricated acceptance")
			case "wrong prompt digest":
				proof.ReviewPrompt = []byte("unrelated prompt")
			case "wrong config digest":
				proof.FrozenReviewerConfig = []byte("{}")
			case "writable config", "wrong provider":
				var cfg contract.FrozenRunConfig
				if json.Unmarshal(proof.FrozenReviewerConfig, &cfg) != nil {
					t.Fatal("cfg")
				}
				if mode == "writable config" {
					cfg.Projection.Policy.Write = "allow"
				} else {
					cfg.Projection.Provider.Model = "unreviewed"
				}
				// Forge even the internal projection digest; native constructor
				// correctly refuses writable read-only, so encode manually only in test.
				var e error
				cfg.ProjectionFingerprint, e = canonicaljson.Fingerprint("yifold-frozen-run-config-projection-v1", cfg.Projection)
				if e != nil {
					t.Fatal(e)
				}
				proof.FrozenReviewerConfig, e = contract.EncodeRedactedJSON(cfg)
				if e != nil {
					t.Fatal(e)
				}
				plan.FrozenReviewerConfigSHA256 = reviewDigestV1(proof.FrozenReviewerConfig)
				rewriteReviewFixtureV1(t, &draft, &proof, plan)
			case "duplicate run":
				plan.Coordinates.ReviewRunID = plan.Coordinates.WorkerRunID
				rewriteReviewFixtureV1(t, &draft, &proof, plan)
			case "duplicate creation":
				plan.Coordinates.ReviewCreationEventID = plan.Coordinates.ProgramCreationEventID
				rewriteReviewFixtureV1(t, &draft, &proof, plan)
			case "nonempty dependencies":
				var start workflow.StepStartedPayload
				if json.Unmarshal(draft.Payload, &start) != nil {
					t.Fatal("start")
				}
				start.Dependencies = []workflow.Dependency{{StepID: "program", Attempt: 1, Output: workflow.StepIO{Ref: plan.ProgramOutputSHA256, SHA: plan.ProgramOutputSHA256}}}
				draft.Payload = mustPayload(t, start)
			case "wrong head":
				head.EventHash = dagMarkerDigestV1("7")[7:]
			case "foreign marker":
				coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE workflow_events SET workspace_hash=? WHERE seq=1`, dagMarkerDigestV1("7"))
			case "old run collision", "old creation collision":
				chain, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &head)
				if e != nil {
					t.Fatal(e)
				}
				m := *chain.Snapshot.GoalDAGClaimIntent
				m.WorkerRunID = string(plan.Coordinates.ReviewRunID)
				m.WorkerCreationEventID = plan.Coordinates.ReviewCreationEventID
				which := "run"
				if mode == "old creation collision" {
					which = "creation"
				}
				f := settledOrdinaryClaimFixtureB154(t, draft.WorkspaceHash, m, which)
				s, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = s.SaveDefinition(t.Context(), f.workspace, f.ref, 0); e != nil {
					t.Fatal(e)
				}
				if e = f.append(t, s, f.created); e != nil {
					t.Fatal(e)
				}
				if e = f.append(t, s, f.wave); e != nil {
					t.Fatal("preexisting old claim fixture", e)
				}
				if e = s.Close(); e != nil {
					t.Fatal(e)
				}
			case "generic append":
				s, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = s.Append(t.Context(), 5, draft); !errors.Is(e, workflow.ErrConflict) {
					t.Fatal("generic seq6 bypass", e)
				}
				if e = s.Close(); e != nil {
					t.Fatal(e)
				}
				return
			}
			before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
			if _, e := AppendGoalDAGClaimReviewStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof); e == nil || !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
				t.Fatal("untrusted Reviewer bind wrote", e)
			}
		})
	}
}

func TestGoalDAGReviewStartedV1OldClaimCollisionAfter(t *testing.T) {
	for _, which := range []string{"run", "creation"} {
		t.Run(which, func(t *testing.T) {
			path, draft, def, head, proof, plan := reviewStartedFixtureV1(t, true)
			event, e := AppendGoalDAGClaimReviewStartedV1(t.Context(), path, coldWorkflowInfoV1(t, path), head, draft, def, proof)
			if e != nil {
				t.Fatal(e)
			}
			chain, e := ReadColdWorkflowChainV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft.WorkspaceHash, draft.WorkflowID, &ColdWorkflowHeadV1{Sequence: 6, EventHash: event.EventHash})
			if e != nil {
				t.Fatal(e)
			}
			m := *chain.Snapshot.GoalDAGClaimIntent
			m.WorkerRunID = string(plan.Coordinates.ReviewRunID)
			m.WorkerCreationEventID = plan.Coordinates.ReviewCreationEventID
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
			if e = f.append(t, s, f.wave); !errors.Is(e, workflow.ErrConflict) {
				t.Fatal("old claim stole Reviewer reservation", e)
			}
			var n int
			if e = s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM workflow_events WHERE workflow_id=?", f.created.WorkflowID).Scan(&n); e != nil || n != 1 {
				t.Fatal("old collision mutated chain", n, e)
			}
		})
	}
}
