package sqlite

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

type dagCollisionClaimFixtureV1 struct {
	def           []byte
	batchPlan     []byte
	ref           workflow.DefinitionRef
	workspace     string
	created, wave workflow.Event
	mode          string
}

func dagCollisionFixtureV1(t *testing.T, mode string, target *workflow.GoalDAGClaimIntentV1, which string) dagCollisionClaimFixtureV1 {
	t.Helper()
	f := makeDecisionDeliverySQLiteFixtureV1(t)
	wh := f.events[0].WorkspaceHash
	base := f.created.TaskParallelCreatedPayloadV2
	defRaw := f.definition
	var batchPlan []byte
	var v1wave workflow.TaskParallelDecisionDeliveryWavePayloadV1
	if e := json.Unmarshal(f.events[1].Payload, &v1wave); e != nil {
		t.Fatal(e)
	}
	wave := v1wave.TaskParallelWavePayloadV2
	wave.ClaimDigest = ""
	if which == "run" {
		wave.Claims[0].RunID = domain.RunID(target.WorkerRunID)
	}
	if which == "creation" {
		wave.Claims[0].CreationEventID = target.WorkerCreationEventID
	}
	at := f.events[0].OccurredAt
	makeEvent := func(wid workflow.ID, kind workflow.EventType, p any, seq uint64, prev string) workflow.Event {
		t.Helper()
		raw, err := workflow.EncodeTaskParallelPayloadV2(p)
		if err != nil {
			t.Fatal(err)
		}
		draft := workflow.EventDraft{WorkflowID: wid, WorkspaceHash: wh, Type: kind, OccurredAt: at.Add(time.Duration(seq-1) * time.Second), Payload: raw}
		id := domain.NewID("evt")
		var e workflow.Event
		switch mode {
		case "ordinary":
			e, err = workflow.NewTaskParallelEventV2(draft, id, seq, prev)
		case "decision-v1":
			e, err = workflow.NewTaskParallelDecisionDeliveryEventV1(draft, id, seq, prev)
		case "decision-v2":
			e, err = workflow.NewTaskParallelDecisionDeliveryEventV2(draft, id, seq, prev)
		case "decision-v3":
			e, err = workflow.NewTaskParallelDecisionDeliveryEventV3(draft, id, seq, prev)
		case "batch-v1":
			e, err = workflow.NewTaskParallelBatchEventV1(draft, id, seq, prev)
		}
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	var e1, e2 workflow.Event
	if mode == "ordinary" {
		base.PlanMode = workflow.TaskParallelPlanMode
		wid, e := workflow.TaskParallelWorkflowIDV2(base.ReviewedPlanDigest, base.Definition.Artifact.SHA256, base.BaseConfigFingerprint, 4)
		if e != nil {
			t.Fatal(e)
		}
		e1 = makeEvent(wid, workflow.TaskParallelCreatedV2, base, 1, workflow.GenesisHash)
		snap, e := workflow.ProjectTaskParallelV2([]workflow.Event{e1}, defRaw)
		if e != nil {
			t.Fatal(e)
		}
		wave.ClaimDigest, e = snap.WaveDigestV2(wave)
		if e != nil {
			t.Fatal(e)
		}
		e2 = makeEvent(wid, workflow.TaskParallelWaveClaimedV2, wave, 2, e1.EventHash)
	} else if mode == "decision-v1" {
		c := f.created
		wid := f.events[0].WorkflowID
		e1 = makeEvent(wid, workflow.TaskParallelDecisionDeliveryCreatedV1, c, 1, workflow.GenesisHash)
		snap, e := workflow.ProjectTaskParallelDecisionDeliveryV1([]workflow.Event{e1}, defRaw)
		if e != nil {
			t.Fatal(e)
		}
		w := workflow.TaskParallelDecisionDeliveryWavePayloadV1{TaskParallelWavePayloadV2: wave, ExecutionDigest: c.ExecutionDigest}
		w.ClaimDigest, e = snap.WaveDigestV1(w)
		if e != nil {
			t.Fatal(e)
		}
		e2 = makeEvent(wid, workflow.TaskParallelDecisionDeliveryWaveClaimedV1, w, 2, e1.EventHash)
	} else if mode == "batch-v1" {
		var def workflow.Definition
		if e := json.Unmarshal(defRaw, &def); e != nil {
			t.Fatal(e)
		}
		caps := workflow.TaskParallelBudgetsV2{ResearchA: 2, ResearchB: 2, Worker: 3, Review: 2}
		def.ParallelBudgets = &caps
		def.MaxModelRequests = 9
		var e error
		defRaw, e = json.Marshal(def)
		if e != nil {
			t.Fatal(e)
		}
		base.Definition.Artifact = decisionDeliverySQLiteRef(string(defRaw))
		base.PlanMode = workflow.TaskParallelBatchModeV1
		rows := []map[string]any{}
		var firstTarget workflow.TaskParallelBatchTargetPinV1
		var firstPin string
		for i := 0; i < 2; i++ {
			targetPath, line := "answer.txt", "fixture-result"
			rid, ref, planDigest, cfg := base.TaskID, base.Definition, base.ReviewedPlanDigest, base.BaseConfigFingerprint
			if i == 1 {
				targetPath, line = "answer-next.txt", "fixture-result-next"
				rid = "task_fixture_second"
				ref.ID = workflow.DefinitionID(workflow.TaskParallelPlanDefinitionPrefix + rid)
				ref.Artifact = decisionDeliverySQLiteRef("synthetic second frozen definition")
				planDigest = decisionDeliverySQLiteSHA("second plan")
				cfg = decisionDeliverySQLiteSHA("second config")
			}
			target := workflow.TaskParallelBatchTargetPinV1{Path: targetPath, ExpectedBeforeSHA256: "absent", ExpectedAfterSHA256: decisionDeliverySQLiteSHA(line + "\n"), ExpectedAfterBytes: uint64(len(line) + 1), CheckID: "check", VerificationArgumentsSHA256: decisionDeliverySQLiteSHA("fixed verification")}
			pin, e := canonicaljson.Fingerprint("yifold.task.goal-parallel-batch-target.v1", target)
			if e != nil {
				t.Fatal(e)
			}
			row := map[string]any{"task_id": rid, "criterion_id": fmt.Sprintf("criterion-%d", i), "plan": map[string]any{"task_revision": 1, "definition_revision": 1, "digest": planDigest}, "definition": ref, "acceptance_digest": base.AcceptanceDigest, "config_fingerprint": cfg, "node_limits": caps, "max_model_requests": 9, "target": target, "target_pin_digest": pin}
			if i == 1 {
				row["predecessor_rule"] = map[string]any{"source_ordinal": 1, "recipient": "research-a", "material_kind": "accepted-workflow-report-summary-v1", "max_bytes": 4096}
			} else {
				firstTarget, firstPin = target, pin
			}
			rows = append(rows, row)
		}
		plan := map[string]any{"version": 3, "mode": workflow.TaskParallelBatchModeV1, "task_plan_mode": workflow.TaskParallelPlanMode, "workspace_hash": wh, "goal_task_id": base.GoalID, "goal_revision": base.GoalRevision, "goal_acceptance_digest": base.AcceptanceDigest, "items": rows, "budget_basis": "synthetic_logical_model_requests", "max_model_requests": 18, "admission_probes_included": false}
		batchPlan, e = canonicaljson.Marshal(plan)
		if e != nil {
			t.Fatal(e)
		}
		digest, e := canonicaljson.Fingerprint("yifold.task.goal-parallel-batch.v1", plan)
		if e != nil {
			t.Fatal(e)
		}
		ref := decisionDeliverySQLiteRef(string(batchPlan))
		if e = workflow.ValidateTaskParallelBatchPlanArtifactV1(ref, digest, batchPlan); e != nil {
			t.Fatal(e)
		}
		base.GoalSequenceDigest = digest
		c := workflow.TaskParallelBatchCreatedPayloadV1{TaskParallelCreatedPayloadV2: base, Batch: workflow.TaskParallelBatchExecutionBindingV1{Version: 1, BatchPlanRef: ref, BatchPlanDomainDigest: digest, Ordinal: 1, Target: firstTarget, TargetPinDigest: firstPin, RowCap: 9, TotalCap: 18, RootPrompts: workflow.TaskParallelBatchRootPromptsV1{ResearchA: decisionDeliverySQLiteSHA(def.Nodes[0].Prompt), ResearchB: decisionDeliverySQLiteSHA(def.Nodes[1].Prompt)}}}
		wid, e := workflow.TaskParallelBatchWorkflowIDV1(base.TaskID, digest, ref.SHA256, 1, base.ReviewedPlanDigest, base.Definition.Artifact.SHA256, base.BaseConfigFingerprint, firstPin, 9)
		if e != nil {
			t.Fatal(e)
		}
		c.ExecutionDigest, e = workflow.TaskParallelBatchExecutionDigestV1(wid, wh, c)
		if e != nil {
			t.Fatal(e)
		}
		e1 = makeEvent(wid, workflow.TaskParallelBatchCreatedV1, c, 1, workflow.GenesisHash)
		snap, e := workflow.ProjectTaskParallelBatchV1([]workflow.Event{e1}, defRaw, batchPlan)
		if e != nil {
			t.Fatal(e)
		}
		for i := range wave.Claims {
			wave.Claims[i].Allowance = 2
		}
		w := workflow.TaskParallelBatchWavePayloadV1{TaskParallelWavePayloadV2: wave, ExecutionDigest: c.ExecutionDigest}
		w.ClaimDigest, e = snap.WaveDigestV1(w)
		if e != nil {
			t.Fatal(e)
		}
		e2 = makeEvent(wid, workflow.TaskParallelBatchWaveClaimedV1, w, 2, e1.EventHash)
	} else {
		var def workflow.Definition
		if e := json.Unmarshal(defRaw, &def); e != nil {
			t.Fatal(e)
		}
		caps := workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 2, Review: 2}
		def.ParallelBudgets = &caps
		def.MaxModelRequests = 6
		var e error
		defRaw, e = json.Marshal(def)
		if e != nil {
			t.Fatal(e)
		}
		base.Definition.Artifact = decisionDeliverySQLiteRef(string(defRaw))
		wa, e := workflow.TaskParallelDecisionDeliveryApprovalScopeDigestV2("worker")
		if e != nil {
			t.Fatal(e)
		}
		pa, e := workflow.TaskParallelDecisionDeliveryApprovalScopeDigestV2("program")
		if e != nil {
			t.Fatal(e)
		}
		if mode == "decision-v2" {
			base.PlanMode = workflow.TaskParallelDecisionDeliveryModeV2
			c := workflow.TaskParallelDecisionDeliveryCreatedPayloadV2{TaskParallelCreatedPayloadV2: base, Delivery: workflow.TaskParallelDecisionDeliveryBindingV2{Version: 2, StateScopeHash: f.created.Delivery.StateScopeHash, ProviderReviewDigest: f.created.Delivery.ProviderReviewDigest, DispatchCap: 6}, LaunchReviewDigest: f.created.LaunchReviewDigest, WriterApprovalScopeDigest: wa, ProgramApprovalScopeDigest: pa}
			wid, e := workflow.TaskParallelDecisionDeliveryWorkflowIDV2(c.IdentityV2(wh))
			if e != nil {
				t.Fatal(e)
			}
			c.ExecutionDigest, e = workflow.TaskParallelDecisionDeliveryExecutionDigestV2(wid, wh, c)
			if e != nil {
				t.Fatal(e)
			}
			e1 = makeEvent(wid, workflow.TaskParallelDecisionDeliveryCreatedV2, c, 1, workflow.GenesisHash)
			snap, e := workflow.ProjectTaskParallelDecisionDeliveryV2([]workflow.Event{e1}, defRaw)
			if e != nil {
				t.Fatal(e)
			}
			w := workflow.TaskParallelDecisionDeliveryWavePayloadV2{TaskParallelWavePayloadV2: wave, ExecutionDigest: c.ExecutionDigest}
			w.ClaimDigest, e = snap.WaveDigestV2(w)
			if e != nil {
				t.Fatal(e)
			}
			e2 = makeEvent(wid, workflow.TaskParallelDecisionDeliveryWaveClaimedV2, w, 2, e1.EventHash)
		} else {
			base.PlanMode = workflow.TaskParallelDecisionDeliveryModeV3
			pin := workflow.BoundedWorkflowOperationGrantPinV2{GrantDigest: dagMarkerDigestV1("1"), ConsentReviewDigest: dagMarkerDigestV1("2"), UserDecisionID: "consent_fixture", UserDecisionProofSHA256: dagMarkerDigestV1("3"), PreparedTaskDigest: dagMarkerDigestV1("4"), GoalDigest: dagMarkerDigestV1("5"), ProcessEpochDigest: dagMarkerDigestV1("6"), ChallengeSHA256: dagMarkerDigestV1("7"), StoreDevice: 1, StoreInode: 2, IssuedAt: at.Add(-time.Second), ExpiresAt: at.Add(time.Minute)}
			c := workflow.TaskParallelDecisionDeliveryCreatedPayloadV3{TaskParallelCreatedPayloadV2: base, Delivery: workflow.TaskParallelDecisionDeliveryBindingV3{Version: 3, StateScopeHash: f.created.Delivery.StateScopeHash, ProviderReviewDigest: f.created.Delivery.ProviderReviewDigest, DispatchCap: 6}, GrantPin: pin, LaunchReviewDigest: f.created.LaunchReviewDigest, WriterApprovalScopeDigest: wa, ProgramApprovalScopeDigest: pa}
			wid, e := workflow.TaskParallelDecisionDeliveryWorkflowIDV3(c.IdentityV3(wh))
			if e != nil {
				t.Fatal(e)
			}
			c.ExecutionDigest, e = workflow.TaskParallelDecisionDeliveryExecutionDigestV3(wid, wh, c)
			if e != nil {
				t.Fatal(e)
			}
			e1 = makeEvent(wid, workflow.TaskParallelDecisionDeliveryCreatedV3, c, 1, workflow.GenesisHash)
			snap, e := workflow.ProjectTaskParallelDecisionDeliveryV3([]workflow.Event{e1}, defRaw)
			if e != nil {
				t.Fatal(e)
			}
			w := workflow.TaskParallelDecisionDeliveryWavePayloadV3{TaskParallelWavePayloadV2: wave, ExecutionDigest: c.ExecutionDigest}
			w.ClaimDigest, e = snap.WaveDigestV3(w)
			if e != nil {
				t.Fatal(e)
			}
			e2 = makeEvent(wid, workflow.TaskParallelDecisionDeliveryWaveClaimedV3, w, 2, e1.EventHash)
		}
	}
	return dagCollisionClaimFixtureV1{batchPlan: batchPlan, def: defRaw, ref: base.Definition, workspace: wh, created: e1, wave: e2, mode: mode}
}

func (f dagCollisionClaimFixtureV1) append(t *testing.T, s *Store, event workflow.Event) error {
	t.Helper()
	expected := TaskParallelHeadV2{Sequence: event.Seq - 1, Hash: event.PrevHash}
	d := decisionDeliverySQLiteDraft(event)
	var r TaskParallelAppendReceiptV2
	var e error
	switch f.mode {
	case "ordinary":
		r, e = s.AppendTaskParallelV2(t.Context(), expected, d, event.EventID, f.def)
	case "decision-v1":
		r, e = s.AppendTaskParallelDecisionDeliveryV1(t.Context(), expected, d, event.EventID, f.def)
	case "decision-v2":
		r, e = s.AppendTaskParallelDecisionDeliveryV2(t.Context(), expected, d, event.EventID, f.def)
	case "decision-v3":
		r, e = s.AppendTaskParallelDecisionDeliveryV3(t.Context(), expected, d, event.EventID, f.def)
	case "batch-v1":
		r, e = s.AppendTaskParallelBatchV1(t.Context(), expected, d, event.EventID, f.def, f.batchPlan)
	}
	if e == nil && (!r.Confirmed || !equalTaskParallelEventV2(r.Attempted, event)) {
		t.Fatal("append not cold confirmed")
	}
	return e
}

func adaptDAGMarkerCollisionWorkspaceV1(t *testing.T, path string, draft workflow.EventDraft, body []byte, wh string) (workflow.EventDraft, []byte) {
	t.Helper()
	var def workflow.Definition
	var p workflow.RunCreatedPayload
	if e := json.Unmarshal(body, &def); e != nil {
		t.Fatal(e)
	}
	if e := json.Unmarshal(draft.Payload, &p); e != nil {
		t.Fatal(e)
	}
	def.WorkspaceHash = wh
	var e error
	body, e = json.Marshal(def)
	if e != nil {
		t.Fatal(e)
	}
	p.Definition.Artifact = decisionDeliverySQLiteRef(string(body))
	p.PlanSHA256 = workflow.GoalDAGClaimPlanSHA256V1(p.Steps, p.Definition.Artifact.SHA256, p.ConfigFingerprint)
	draft.WorkspaceHash = wh
	draft.Payload = mustPayload(t, p)
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.SaveDefinition(t.Context(), wh, *p.Definition, 0); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	return draft, body
}

func TestGoalDAGReservationSQLiteCollisionV1(t *testing.T) {
	for _, mode := range []string{"ordinary", "decision-v1", "decision-v2", "decision-v3", "batch-v1"} {
		for _, which := range []string{"run", "creation", "none"} {
			for _, dagFirst := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s-%s-dagfirst-%t", mode, which, dagFirst), func(t *testing.T) {
					path, draft, body := dagMarkerFixtureV1(t)
					var p workflow.RunCreatedPayload
					if e := json.Unmarshal(draft.Payload, &p); e != nil {
						t.Fatal(e)
					}
					f := dagCollisionFixtureV1(t, mode, p.GoalDAGClaimIntent, which)
					draft, body = adaptDAGMarkerCollisionWorkspaceV1(t, path, draft, body, f.workspace)
					s, e := Open(path)
					if e != nil {
						t.Fatal(e)
					}
					if e = s.SaveDefinition(t.Context(), f.workspace, f.ref, 0); e != nil {
						t.Fatal(e)
					}
					if !dagFirst {
						if e = f.append(t, s, f.created); e != nil {
							t.Fatal(e)
						}
						if e = f.append(t, s, f.wave); e != nil {
							t.Fatal(e)
						}
					}
					if e = s.Close(); e != nil {
						t.Fatal(e)
					}
					before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
					_, e = AppendGoalDAGClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft, body)
					if !dagFirst {
						if !errors.Is(e, workflow.ErrConflict) {
							t.Fatalf("fresh DAG creation did not reject earlier workflow events: %v", e)
						}
						if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
							t.Fatal("rejected marker altered DB")
						}
						return
					}
					if e != nil {
						t.Fatal(e)
					}
					s, e = Open(path)
					if e != nil {
						t.Fatal(e)
					}
					defer s.Close()
					reserved, e := s.HasTaskParallelRunReservationV2(t.Context(), f.workspace, domain.RunID(p.GoalDAGClaimIntent.WorkerRunID))
					if e != nil || !reserved {
						t.Errorf("generic reservation omitted DAG Worker: %v", e)
					}
					if dagFirst {
						if e = f.append(t, s, f.created); e != nil {
							t.Fatal(e)
						}
						e = f.append(t, s, f.wave)
						if which != "none" {
							if !errors.Is(e, workflow.ErrConflict) {
								t.Fatalf("DAG marker did not block old claim: %v", e)
							}
							// Store.Load is ordinary projection; use exact row count in test.
							var n int
							if e = s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM workflow_events WHERE workflow_id=?", f.created.WorkflowID).Scan(&n); e != nil || n != 1 {
								t.Fatalf("rejected wave changed chain: %d %v", n, e)
							}
						} else if e != nil {
							t.Fatal(e)
						}
					}
				})
			}
		}
	}
}

func TestGoalDAGColdOwnerExactReservationV1(t *testing.T) {
	path, draft, body := dagMarkerFixtureV1(t)
	var p workflow.RunCreatedPayload
	if e := json.Unmarshal(draft.Payload, &p); e != nil {
		t.Fatal(e)
	}
	ev, e := AppendGoalDAGClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft, body)
	if e != nil {
		t.Fatal(e)
	}
	info := coldWorkflowInfoV1(t, path)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
	head := ColdWorkflowHeadV1{Sequence: 1, EventHash: ev.EventHash}
	run := domain.RunID(p.GoalDAGClaimIntent.WorkerRunID)
	creation := p.GoalDAGClaimIntent.WorkerCreationEventID
	if e = RequireColdGoalDAGFirstWorkerReservationV1(t.Context(), path, info, draft.WorkspaceHash, draft.WorkflowID, head, run, creation); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		head     ColdWorkflowHeadV1
		run      domain.RunID
		creation string
	}{{ColdWorkflowHeadV1{Sequence: 2, EventHash: ev.EventHash}, run, creation}, {ColdWorkflowHeadV1{Sequence: 1, EventHash: decisionDeliverySQLiteBare("foreign")}, run, creation}, {head, domain.NewRunID(), creation}, {head, run, domain.NewID("evt")}} {
		if e = RequireColdGoalDAGFirstWorkerReservationV1(t.Context(), path, info, draft.WorkspaceHash, draft.WorkflowID, tc.head, tc.run, tc.creation); e == nil {
			t.Fatal("foreign owner proof accepted")
		}
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
		t.Fatal("cold owner proof mutated DB")
	}
	// Corruption of raw marker fail-closes unrelated negative lookup.
	coldWorkflowEditV1(t, coldWorkflowFixtureV1{path: path}, `UPDATE workflow_events SET payload_json=? WHERE workflow_id=?`, []byte("{}"), draft.WorkflowID)
	s, e := OpenReadOnly(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.HasTaskParallelRunReservationV2(t.Context(), draft.WorkspaceHash, domain.NewRunID()); e == nil {
		t.Fatal("damaged marker downgraded")
	}
}
func TestGoalDAGBuilderReservationCollisionV1(t *testing.T) {
	for _, which := range []string{"run", "creation", "none"} {
		for _, dagFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s-dagfirst-%t", which, dagFirst), func(t *testing.T) {
				path, draft, body := dagMarkerFixtureV1(t)
				var p workflow.RunCreatedPayload
				if e := json.Unmarshal(draft.Payload, &p); e != nil {
					t.Fatal(e)
				}
				wh, c := builderRootsSQLiteFixture(t)
				draft, body = adaptDAGMarkerCollisionWorkspaceV1(t, path, draft, body, wh)
				if which == "run" {
					c.Claims[0].RunID = domain.RunID(p.GoalDAGClaimIntent.WorkerRunID)
				}
				if which == "creation" {
					c.Claims[0].CreationEventID = p.GoalDAGClaimIntent.WorkerCreationEventID
				}
				var e error
				c.ReviewDigest, e = workflow.BuilderAgentParallelReviewDigestV1(wh, c)
				if e != nil {
					t.Fatal(e)
				}
				if !dagFirst {
					s, e := Open(path)
					if e != nil {
						t.Fatal(e)
					}
					got, e := s.ClaimBuilderAgentParallelRootsV1(t.Context(), wh, c, c.ReviewDigest)
					if e != nil || !got.Confirmed {
						t.Fatal(e)
					}
					if e = s.Close(); e != nil {
						t.Fatal(e)
					}
				}
				before := coldWorkflowSnapshotV1(t, filepath.Dir(path))
				_, e = AppendGoalDAGClaimCreatedV1(t.Context(), path, coldWorkflowInfoV1(t, path), draft, body)
				if !dagFirst {
					if !errors.Is(e, workflow.ErrConflict) {
						t.Fatalf("fresh DAG creation did not reject earlier builder event: %v", e)
					}
					if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(path))) {
						t.Fatal("rejected DAG mutated DB")
					}
					return
				}
				if e != nil {
					t.Fatal(e)
				}
				if dagFirst {
					s, e := Open(path)
					if e != nil {
						t.Fatal(e)
					}
					defer s.Close()
					got, e := s.ClaimBuilderAgentParallelRootsV1(t.Context(), wh, c, c.ReviewDigest)
					if which != "none" {
						if !errors.Is(e, workflow.ErrConflict) || got.Confirmed {
							t.Fatalf("DAG did not block builder reservation: %v", e)
						}
						var n int
						if e = s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM workflow_events WHERE workspace_hash=?", wh).Scan(&n); e != nil || n != 1 {
							t.Fatal("rejected builder changed DB")
						}
					} else if e != nil || !got.Confirmed {
						t.Fatal("nonoverlap denied", e)
					}
				}
			})
		}
	}
}
