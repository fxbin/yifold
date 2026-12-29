//go:build darwin || linux

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func legacySpecialTestServiceV1(t *testing.T) Service {
	t.Helper()
	return Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("no Provider may be constructed")
		return nil, ErrTaskConflict
	}}
}

func TestLegacyGoalModeBatchFirstV1(t *testing.T) {
	for _, mode := range []string{"legacy-wins", "dag-wins"} {
		t.Run(mode, func(t *testing.T) {
			root := modelPilotScopeForTest(t, TaskParallelModelPilotDirectV1)
			svc := legacySpecialTestServiceV1(t)
			var configs [2]config.Config
			criteria := make([]contract.AcceptanceCriterion, 2)
			for i := range configs {
				path, line, _ := goalParallelBatchTargetV1(i + 1)
				raw, e := json.Marshal(map[string]any{"version": config.CurrentVersion, "preset": config.PresetCoding, "provider": map[string]any{"id": contract.ProviderIDCustom, "admission": config.ProviderAdmissionRequired, "protocol": config.ProtocolOpenAIChatCompletions, "base_url": "http://127.0.0.1:9/v1", "model": "synthetic-batch", "api_key_env": taskParallelNoCredentialV2, "request_timeout": "10s", "capability": map[string]bool{"tool_calls": true, "streaming_usage": true}}, "policy": map[string]string{"write": "ask", "exec": "ask"}, "verification": map[string]any{"volatile_paths": []string{}, "commands": []any{map[string]any{"id": "check", "argv": []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}, "cwd": "."}}}})
				if e != nil {
					t.Fatal(e)
				}
				configs[i], e = config.LoadRuntimeHostFixtureJSON(raw)
				if e != nil {
					t.Fatal(e)
				}
				configs[i].Verification.Commands[0].Argv = []string{"/usr/bin/grep", "-x", line, path}
				criteria[i] = contract.AcceptanceCriterion{ID: fmt.Sprintf("criterion-%d", i), Statement: fmt.Sprintf("%s contains exactly %s followed by one newline", path, line), Required: true, Checks: []string{"check"}}
			}
			input := GoalParallelBatchScopeV1{Workspace: root.Workspace, StateDir: root.StateDir, Configs: configs}
			root.Config = configs[0]
			goal, e := svc.CreateTask(t.Context(), root, TaskDefinition{Goal: "synthetic batch goal", Criteria: criteria})
			if e != nil {
				t.Fatal(e)
			}
			f := goalDAGPreviewFixtureV1{svc: svc, parent: root, goal: goal}
			var items []GoalSequenceItem
			for i, c := range criteria {
				scope := TaskScope{Workspace: root.Workspace, StateDir: root.StateDir, Config: configs[i]}
				child, e := svc.CreateTask(t.Context(), scope, TaskDefinition{Goal: fmt.Sprintf("synthetic batch child %d", i), Criteria: []contract.AcceptanceCriterion{c}})
				if e != nil {
					t.Fatal(e)
				}
				caps := workflow.TaskParallelBudgetsV2{ResearchA: 2, ResearchB: 2, Worker: 3, Review: 2}
				p, e := svc.PreviewTaskParallelPlanV2(t.Context(), scope, child.ID, 0, caps)
				if e != nil {
					t.Fatal(e)
				}
				d, e := svc.SaveTaskParallelPlanV2(t.Context(), scope, child.ID, child.Revision, 0, p.Digest, caps)
				if e != nil {
					t.Fatal(e)
				}
				items = append(items, GoalSequenceItem{TaskID: child.ID, CriterionID: c.ID, TaskRevision: child.Revision, DefinitionRevision: d.Revision})
				// Real independent DAG children are separate workspaces.
				w, e := filepath.EvalSymlinks(t.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				st, e := filepath.EvalSymlinks(t.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				dc := config.Defaults()
				dc.Provider.BaseURL = "https://synthetic-batch.invalid/v1"
				dc.Provider.Model = "unused"
				dc.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
				ds := TaskScope{Workspace: w, StateDir: st, Config: dc}
				dagChild, e := svc.CreateTask(t.Context(), ds, TaskDefinition{Goal: "isolated DAG child", Criteria: []contract.AcceptanceCriterion{c}})
				if e != nil {
					t.Fatal(e)
				}
				dp, e := svc.PreviewTaskPlanWithWorkerProfile(t.Context(), ds, dagChild.ID, 0, 4, WorkerCapabilityProfileFileEditOnly)
				if e != nil {
					t.Fatal(e)
				}
				dd, e := svc.SaveTaskPlanWithWorkerProfile(t.Context(), ds, dagChild.ID, dagChild.Revision, 0, dp.Digest, 4, WorkerCapabilityProfileFileEditOnly)
				if e != nil {
					t.Fatal(e)
				}
				f.items = append(f.items, GoalDAGPreviewItemV1{Scope: ds, TaskID: dagChild.ID, GoalCriterionID: c.ID, Plan: TaskPlanReviewAnchor{TaskRevision: dagChild.Revision, DefinitionRevision: dd.Revision, Digest: dp.Digest}})
			}
			r, e := svc.PreviewGoalParallelBatchPlanV1(t.Context(), input, goal.ID, goal.Revision, items)
			if e != nil {
				t.Fatal(e)
			}
			rb, e := canonicaljson.Marshal(r)
			if e != nil {
				t.Fatal(e)
			}
			h, e := svc.ExportGoalParallelBatchHandoffV1(t.Context(), input, rb)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := canonicaljson.Marshal(h)
			if e != nil {
				t.Fatal(e)
			}
			choice, e := svc.ReviewGoalParallelBatchNextV1(t.Context(), input, raw, items[0].TaskID)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "dag-wins" {
				pdag, e := svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
				if e != nil {
					t.Fatalf("batch DAG preview: %v", e)
				}
				now := time.Now().UTC()
				if _, e = svc.recordGoalDAGGrantV1(t.Context(), f.parent, pdag, f.items, goalDAGGrantDecisionV1{GraphDigest: pdag.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: now, ExpiresAt: now.Add(time.Hour)}); e != nil {
					t.Fatalf("batch DAG record: %v", e)
				}
			}
			v, e := svc.PrepareGoalParallelBatchFirstTaskV1(t.Context(), input, raw, choice)
			if mode == "dag-wins" {
				if !errors.Is(e, errLegacyGoalGrantModeV1) {
					t.Fatalf("batch first route not blocked: %v", e)
				}
				after, e := svc.GetTask(t.Context(), root, items[0].TaskID)
				if e != nil || after.WorkflowBinding != nil {
					t.Fatal("old batch binding changed", e)
				}
				return
			}
			if e != nil || v.WorkflowBinding == nil || v.WorkflowBinding.Attached {
				t.Fatal("legacy batch prepare failed", e)
			}
			_, control, _, e := goalContinuationScopeV1(root)
			if e != nil {
				t.Fatal(e)
			}
			base, e := control.OpenRuntimeHostControlBase(false)
			if e != nil {
				t.Fatal(e)
			}
			defer base.Close()
			got, _, _, e := goalDeferredReceipt[goalLegacyModeMarkerV1](base, goalLegacyModeNameV1(goal.ID, goal.Revision))
			if e != nil || !got.valid() || got.FirstTaskID != items[0].TaskID || got.FirstSequenceDigest != r.Digest {
				t.Fatal("batch marker not exact", e)
			}
			// Older/corrupt writer may publish a conflicting kind after valid
			// legacy preparation; genuine host gate must stop before Created.
			loc, e := svc.LocatePreparedGoalParallelBatchFirstV1(t.Context(), input, raw)
			if e != nil {
				t.Fatal(e)
			}
			opt := PreparedTaskFirstStartOptions{Revision: loc.TaskRevision, WorkflowID: loc.WorkflowID, DefinitionRevision: loc.DefinitionRevision}
			// Existing offline fixture admission, explicitly synthetic and not a
			// claim that a provider was actually probed. Required only to prove
			// the real batch Host selection gate before the new mode fence.
			_, hash, e := root.resolve()
			if e != nil {
				t.Fatal(e)
			}
			def, e := readWorkflowDefinitionArtifact(root.StateDir, hash, taskWorkflowDefinitionRef(*v.WorkflowBinding))
			if e != nil {
				t.Fatal(e)
			}
			workerDecisionHandoffTestAdmissionV1(t, root, hash, def)
			selection, e := svc.PreviewManualHostPreparedGoalParallelBatchFirstV1(t.Context(), input, loc.TaskID, opt, raw, loc.BatchDigest, loc.BatchPlanRef.SHA256, loc.TargetPinDigest)
			if e != nil {
				t.Fatal(e)
			}
			hostID := "22222222222222222222222222222222"
			if e = base.Mkdir(hostID, 0700); e != nil {
				t.Fatal(e)
			}
			host, _, e := OpenRuntimeHostPrivateDirectory(base, hostID)
			if e != nil {
				t.Fatal(e)
			}
			defer host.Close()
			if e = WriteRuntimeHostSelection(host, hostID, selection.Task); e != nil {
				t.Fatal(e)
			}
			if e = WriteRuntimeHostParallelBatchSelectionV1(host, hostID, selection); e != nil {
				t.Fatal(e)
			}
			if e = WriteRuntimeHostMarker(host, HostControlDispatchLock); e != nil {
				t.Fatal(e)
			}
			gate, e := OpenRuntimeHostParallelBatchV1ClaimGate(t.Context(), root.Workspace, root.StateDir, hostID, selection, host)
			if e != nil {
				t.Fatal(e)
			}
			legacyDecisionForeignDAGSlotV1(t, root, goal)
			if _, e = svc.attachPreparedGoalParallelBatchFirstV1(t.Context(), input, loc.TaskID, opt, raw, loc.BatchDigest, gate); !errors.Is(e, errLegacyGoalGrantModeV1) {
				t.Fatalf("batch genuine host not fenced: %v", e)
			}
			after, e := svc.GetTask(t.Context(), root, loc.TaskID)
			if e != nil || after.Revision != v.Revision || after.WorkflowBinding == nil || after.WorkflowBinding.Attached || after.Workflow != nil {
				t.Fatal("batch attach changed durable state", e)
			}

		})
	}
}

// Decision fixtures are exact one-criterion legacy modes; an App DAG grant
// cannot be approved for them under current >=2-node admission. Insert a
// canonical incompatible kind receipt directly in a disposable fixture to
// verify fail-closed behavior, not evidence of approved DAG execution.
func legacyDecisionForeignDAGSlotV1(t *testing.T, scope TaskScope, goal Task) {
	t.Helper()
	_, control, _, e := goalContinuationScopeV1(scope)
	if e != nil {
		t.Fatal(e)
	}
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	name, _ := goalDeferredNamesForGoalV1(goal.ID, goal.Revision)
	b, e := canonicaljson.Marshal(map[string]any{"kind": "goal_dag_grant_v1", "goal_id": goal.ID, "goal_revision": goal.Revision})
	if e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(base, name, b); e != nil {
		t.Fatal(e)
	}
}

func TestLegacyGoalModeDecisionPreparationsV1(t *testing.T) {
	for _, ver := range []int{1, 2, 3} {
		for _, blocked := range []bool{false, true} {
			t.Run(fmt.Sprintf("v%d-blocked-%t", ver, blocked), func(t *testing.T) {
				if ver != 1 && runtime.GOOS != "darwin" {
					t.Skip("legacy decision through review unsupported on this OS")
				}
				scope := modelPilotScopeForTest(t, TaskParallelModelPilotDirectV1)
				scope.Config.Policy.EnvAllow = nil
				scope.Config.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/grep", "-x", "fixture-result", "answer.txt"}, CWD: ".", Timeout: "1s", MaxOutputBytes: 1024}}
				svc := legacySpecialTestServiceV1(t)
				goalDef, childDef := WorkerDecisionDeliverySyntheticGoalDefinitionV1(), WorkerDecisionDeliverySyntheticTaskDefinitionV1()
				caps := workflow.TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 1, Review: 1}
				if ver != 1 {
					goalDef, childDef = WorkerDecisionDeliverySyntheticGoalDefinitionV2(), WorkerDecisionDeliverySyntheticTaskDefinitionV2()
					caps.Worker = 2
					caps.Review = 2
				}
				goal, e := svc.CreateTask(t.Context(), scope, goalDef)
				if e != nil {
					t.Fatal(e)
				}
				child, e := svc.CreateTask(t.Context(), scope, childDef)
				if e != nil {
					t.Fatal(e)
				}
				p, e := svc.PreviewTaskParallelPlanV2(t.Context(), scope, child.ID, 0, caps)
				if e != nil {
					t.Fatal(e)
				}
				saved, e := svc.SaveTaskParallelPlanV2(t.Context(), scope, child.ID, child.Revision, 0, p.Digest, caps)
				if e != nil {
					t.Fatal(e)
				}
				seq, e := svc.BuildGoalSequenceParallelV2(t.Context(), scope, goal.ID, goal.Revision, []GoalSequenceItem{{TaskID: child.ID, CriterionID: "criterion", TaskRevision: child.Revision, DefinitionRevision: saved.Revision}})
				if e != nil {
					t.Fatal(e)
				}
				b, e := json.Marshal(seq)
				if e != nil {
					t.Fatal(e)
				}
				h, e := svc.ExportGoalHandoffParallelV2(t.Context(), scope, goal.ID, goal.Revision, b)
				if e != nil {
					t.Fatal(e)
				}
				raw, e := json.Marshal(h)
				if e != nil {
					t.Fatal(e)
				}
				pr, e := ReviewTaskParallelModelPilotProviderV1(scope, TaskParallelModelPilotDirectV1)
				if e != nil {
					t.Fatal(e)
				}
				if blocked {
					legacyDecisionForeignDAGSlotV1(t, scope, goal)
				}
				switch ver {
				case 1:
					r, x := svc.ReviewGoalNextDecisionDeliveryV1(t.Context(), scope, raw, pr)
					if x != nil {
						t.Fatal(x)
					}
					_, e = svc.PrepareGoalNextDecisionDeliveryV1(t.Context(), scope, raw, pr, r)
				case 2:
					r, x := svc.ReviewGoalNextDecisionDeliveryV2(t.Context(), scope, raw, pr)
					if x != nil {
						t.Fatal(x)
					}
					_, e = svc.PrepareGoalNextDecisionDeliveryV2(t.Context(), scope, raw, pr, r)
				case 3:
					r, x := svc.ReviewGoalNextDecisionDeliveryBoundedV3(t.Context(), scope, raw, pr)
					if x != nil {
						t.Fatal(x)
					}
					_, e = svc.PrepareGoalNextDecisionDeliveryBoundedV3(t.Context(), scope, raw, pr, r)
				}
				if blocked {
					if !errors.Is(e, errLegacyGoalGrantModeV1) {
						t.Fatalf("decision route not fenced: %v", e)
					}
					after, e := svc.GetTask(t.Context(), scope, child.ID)
					if e != nil || after.WorkflowBinding != nil {
						t.Fatal("decision changed despite fence", e)
					}
					return
				}
				if e != nil {
					t.Fatal(e)
				}
				_, control, _, e := goalContinuationScopeV1(scope)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				defer base.Close()
				got, _, _, e := goalDeferredReceipt[goalLegacyModeMarkerV1](base, goalLegacyModeNameV1(goal.ID, goal.Revision))
				if e != nil || !got.valid() || got.FirstTaskID != child.ID || got.FirstSequenceDigest != h.Checkpoint.SequenceDigest {
					t.Fatal("decision marker not exact", e)
				}
			})
		}
	}
}
