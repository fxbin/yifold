//go:build darwin || linux

package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

func markerTestDAGGrantV1(t *testing.T, f goalDAGPreviewFixtureV1) {
	t.Helper()
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	_, e = f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: now, ExpiresAt: now.Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
}

func TestLegacyGoalModeMarkerOrdinaryV1(t *testing.T) {
	f, h, raw, choice, _ := legacyFenceFixtureV1(t, false)
	scope, _, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	_, control, _, e := goalContinuationScopeV1(scope)
	if e != nil {
		t.Fatal(e)
	}
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	if e = requireGoalDAGLegacyModeAbsentV1(base, f.goal.ID, f.goal.Revision); e != nil {
		t.Fatal(e)
	}
	v, e := f.svc.PrepareGoalNextTask(t.Context(), scope, raw, choice)
	if e != nil {
		t.Fatal(e)
	}
	if v.WorkflowBinding == nil || v.WorkflowBinding.Attached {
		t.Fatal("actual old prepare absent")
	}
	name := goalLegacyModeNameV1(f.goal.ID, f.goal.Revision)
	mark, body, info, e := goalDeferredReceipt[goalLegacyModeMarkerV1](base, name)
	if e != nil || !mark.valid() || mark.FirstTaskID != choice.TaskID || mark.FirstCriterionID != h.Checkpoint.CriterionID || mark.FirstSequenceDigest != h.Checkpoint.SequenceDigest || mark.FirstTaskRevision != v.WorkflowBinding.AuthorizedRevision {
		t.Fatalf("unexpected marker: %+v %v", mark, e)
	}
	if e = requireGoalDAGLegacyModeAbsentV1(base, f.goal.ID, f.goal.Revision); !errors.Is(e, ErrTaskConflict) {
		t.Fatalf("reciprocal gate: %v", e)
	}
	// A valid second independent explicit old candidate under the same Goal revision
	// must not replace the first receipt or be authorized solely by the marker.
	child, e := f.svc.CreateTask(t.Context(), scope, TaskDefinition{Goal: "another old candidate", Criteria: []contract.AcceptanceCriterion{{ID: "old-other", Statement: "fixed synthetic verification 1", Required: true, Checks: []string{"check"}}}})
	if e != nil {
		t.Fatal(e)
	}
	plan, e := f.svc.PreviewTaskPlanWithLimit(t.Context(), scope, child.ID, 0, 4)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := f.svc.SaveTaskPlanWithLimit(t.Context(), scope, child.ID, child.Revision, 0, plan.Digest, 4)
	if e != nil {
		t.Fatal(e)
	}
	seq, e := f.svc.BuildGoalSequence(t.Context(), scope, f.goal.ID, f.goal.Revision, []GoalSequenceItem{{TaskID: child.ID, CriterionID: "criterion-1", TaskRevision: child.Revision, DefinitionRevision: saved.Revision}})
	if e != nil {
		t.Fatal(e)
	}
	seqRaw, e := canonicaljson.Marshal(seq)
	if e != nil {
		t.Fatal(e)
	}
	second, e := f.svc.ExportGoalHandoff(t.Context(), scope, f.goal.ID, f.goal.Revision, seqRaw)
	if e != nil {
		t.Fatal(e)
	}
	secondRaw, e := canonicaljson.Marshal(second)
	if e != nil {
		t.Fatal(e)
	}
	c := GoalNextPreparation{TaskID: child.ID, SequenceDigest: second.Checkpoint.SequenceDigest, PlanDigest: plan.Digest, ConfigFingerprint: scope.Config.Fingerprint()}
	wrong := c
	wrong.PlanDigest = "sha256:" + strings.Repeat("7", 64)
	if _, e = f.svc.PrepareGoalNextTask(t.Context(), scope, secondRaw, wrong); e == nil {
		t.Fatal("marker authorized a bad plan")
	}
	if _, e = f.svc.PrepareGoalNextTask(t.Context(), scope, secondRaw, c); e != nil {
		t.Fatal(e)
	}
	got, after, afterInfo, e := goalDeferredReceipt[goalLegacyModeMarkerV1](base, name)
	if e != nil || got != mark || !bytes.Equal(body, after) || !os.SameFile(info, afterInfo) || !info.ModTime().Equal(afterInfo.ModTime()) {
		t.Fatal("legacy marker overwritten", e)
	}
}

func TestLegacyGoalModeMarkerParallelV2(t *testing.T) {
	for _, route := range []string{"legacy-wins", "dag-wins-prepare", "dag-wins-start"} {
		t.Run(route, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			root, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			fixture := filepath.Join(root, ".agents", "evidence", "task-parallel-v2-proof", "marker")
			cfg := f.parent.Config
			cfg.Provider.BaseURL = "http://127.0.0.1:9/v1"
			cfg.Provider.Admission = config.ProviderAdmissionRequired
			cfg.Provider.APIKeyEnv = taskParallelNoCredentialV2
			cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
			cfg.Policy.EnvAllow = nil
			cfg.Verification.VolatilePaths = nil
			parent := TaskScope{Workspace: filepath.Join(fixture, "workspace"), StateDir: filepath.Join(fixture, "state"), Config: cfg}
			for _, dir := range []string{parent.Workspace, parent.StateDir} {
				if e = os.MkdirAll(dir, 0700); e != nil {
					t.Fatal(e)
				}
			}
			f.parent = parent
			f.goal, e = f.svc.CreateTask(t.Context(), parent, f.goal.Definition)
			if e != nil {
				t.Fatal(e)
			}
			child, e := f.svc.CreateTask(t.Context(), parent, TaskDefinition{Goal: "parallel old local child", Criteria: []contract.AcceptanceCriterion{{ID: "old", Statement: "fixed synthetic verification 0", Required: true, Checks: []string{"check"}}}})
			if e != nil {
				t.Fatal(e)
			}
			budgets := workflow.TaskParallelBudgetsV2{ResearchA: 2, ResearchB: 2, Worker: 2, Review: 2}
			plan, e := f.svc.PreviewTaskParallelPlanV2(t.Context(), parent, child.ID, 0, budgets)
			if e != nil {
				t.Fatal(e)
			}
			saved, e := f.svc.SaveTaskParallelPlanV2(t.Context(), parent, child.ID, child.Revision, 0, plan.Digest, budgets)
			if e != nil {
				t.Fatal(e)
			}
			seq, e := f.svc.BuildGoalSequenceParallelV2(t.Context(), parent, f.goal.ID, f.goal.Revision, []GoalSequenceItem{{TaskID: child.ID, CriterionID: "criterion-0", TaskRevision: child.Revision, DefinitionRevision: saved.Revision}})
			if e != nil {
				t.Fatal(e)
			}
			seqRaw, e := canonicaljson.Marshal(seq)
			if e != nil {
				t.Fatal(e)
			}
			h, e := f.svc.ExportGoalHandoffParallelV2(t.Context(), parent, f.goal.ID, f.goal.Revision, seqRaw)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := canonicaljson.Marshal(h)
			if e != nil {
				t.Fatal(e)
			}
			choice := GoalNextPreparation{TaskID: child.ID, SequenceDigest: h.Checkpoint.SequenceDigest, PlanDigest: plan.Digest, ConfigFingerprint: cfg.Fingerprint()}
			if route != "legacy-wins" {
				markerTestDAGGrantV1(t, f)
			}
			if route != "dag-wins-start" {
				v, e := f.svc.PrepareGoalNextTaskParallelV2(t.Context(), parent, raw, choice)
				if route == "dag-wins-prepare" {
					if !errors.Is(e, errLegacyGoalGrantModeV1) {
						t.Fatalf("DAG did not block parallel prepare: %v", e)
					}
					return
				}
				if e != nil || v.WorkflowBinding == nil || v.WorkflowBinding.Attached {
					t.Fatal(e)
				}
				_, control, _, e := goalContinuationScopeV1(parent)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				defer base.Close()
				m, _, _, e := goalDeferredReceipt[goalLegacyModeMarkerV1](base, goalLegacyModeNameV1(f.goal.ID, f.goal.Revision))
				if e != nil || !m.valid() || m.FirstTaskID != child.ID {
					t.Fatal("parallel old marker", e)
				}
				if !errors.Is(requireGoalDAGLegacyModeAbsentV1(base, f.goal.ID, f.goal.Revision), ErrTaskConflict) {
					t.Fatal("missing reciprocal fence")
				}
				return
			}
			// Reproduce a pre-B133/older binary's prior preparation after valid DAG grant
			// as historical state using the exact old preparation binding. Never call a Run.
			scope, hash, e := parent.resolve()
			if e != nil {
				t.Fatal(e)
			}
			lease, e := acquireWorkspaceLock(scope.StateDir, hash)
			if e != nil {
				t.Fatal(e)
			}
			admission, e := f.svc.checkTaskParallelGoalAdmissionV2(t.Context(), scope, child.ID, TaskPlanReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: saved.Revision, Digest: plan.Digest})
			if e != nil {
				t.Fatal(e)
			}
			ref := admission.Definition
			wid, e := workflow.TaskParallelWorkflowIDV2(plan.Digest, ref.Artifact.SHA256, cfg.Fingerprint(), admission.MaxModelRequests)
			if e != nil {
				t.Fatal(e)
			}
			binding := task.WorkflowBinding{WorkflowID: string(wid), PlanMode: workflow.TaskParallelPlanMode, PreparedGoalSequenceDigest: choice.SequenceDigest, DefinitionID: string(ref.ID), DefinitionRevision: ref.Revision, DefinitionArtifact: ref.Artifact, ConfigFingerprint: cfg.Fingerprint(), AuthorizedRevision: child.Revision, ReviewedPlanDigest: plan.Digest, MaxModelRequests: admission.MaxModelRequests}
			store, e := tasksqlite.Open(t.Context(), scope.databasePath(hash), false)
			if e != nil {
				t.Fatal(e)
			}
			v, e := readTaskView(t.Context(), store, scope.StateDir, hash, child.ID)
			if e != nil {
				t.Fatal(e)
			}
			if e = v.PrepareWorkflow(binding); e != nil {
				t.Fatal(e)
			}
			if e = commitTaskWorkflowBinding(t.Context(), store, &v.Task); e != nil {
				t.Fatal(e)
			}
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			lease.Release()
			_, control, _, e := goalContinuationScopeV1(parent)
			if e != nil {
				t.Fatal(e)
			}
			base, e := control.OpenRuntimeHostControlBase(false)
			if e != nil {
				t.Fatal(e)
			}
			defer base.Close()
			hostID := "11111111111111111111111111111111"
			if e = base.Mkdir(hostID, 0700); e != nil {
				t.Fatal(e)
			}
			host, _, e := OpenRuntimeHostPrivateDirectory(base, hostID)
			if e != nil {
				t.Fatal(e)
			}
			defer host.Close()
			selection := RuntimeHostSelectedTask{Task: child.ID, Revision: v.Revision, Workflow: string(wid), DefinitionRevision: saved.Revision}
			if e = WriteRuntimeHostSelection(host, hostID, selection); e != nil {
				t.Fatal(e)
			}
			if e = WriteRuntimeHostMarker(host, HostControlDispatchLock); e != nil {
				t.Fatal(e)
			}
			gate, e := OpenRuntimeHostParallelV2ClaimGate(t.Context(), parent.Workspace, parent.StateDir, hostID, workflow.TaskParallelPlanMode, selection, host)
			if e != nil {
				t.Fatal(e)
			}
			_, e = f.svc.attachPreparedGoalTaskParallelV2(t.Context(), parent, child.ID, PreparedTaskFirstStartOptions{Revision: v.Revision, WorkflowID: wid, DefinitionRevision: saved.Revision}, raw, choice.SequenceDigest, gate, false)
			if !errors.Is(e, errLegacyGoalGrantModeV1) {
				t.Fatalf("DAG did not block genuine parallel host selection: %v", e)
			}
			after, e := f.svc.GetTask(t.Context(), parent, child.ID)
			if e != nil || after.WorkflowBinding == nil || after.WorkflowBinding.Attached || after.Revision != v.Revision || after.Workflow != nil {
				t.Fatalf("parallel start changed binding: %v", e)
			}
		})
	}
}

func TestLegacyGoalModeMarkerMalformedV1(t *testing.T) {
	for _, mode := range []string{"bad-json", "unknown-kind", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			f, _, raw, c, _ := legacyFenceFixtureV1(t, false)
			_, control, _, e := goalContinuationScopeV1(f.parent)
			if e != nil {
				t.Fatal(e)
			}
			base, e := control.OpenRuntimeHostControlBase(true)
			if e != nil {
				t.Fatal(e)
			}
			defer base.Close()
			name := goalLegacyModeNameV1(f.goal.ID, f.goal.Revision)
			if mode == "symlink" {
				target := filepath.Join(t.TempDir(), "marker")
				if e = os.WriteFile(target, []byte("test"), 0600); e != nil {
					t.Fatal(e)
				}
				if e = base.Symlink(target, name); e != nil {
					t.Fatal(e)
				}
			} else {
				b := []byte("{")
				if mode == "unknown-kind" {
					b = []byte(`{"kind":"other"}`)
				}
				if e = writeResidentReceipt(base, name, b); e != nil {
					t.Fatal(e)
				}
			}
			if e = requireGoalDAGLegacyModeAbsentV1(base, f.goal.ID, f.goal.Revision); !errors.Is(e, ErrTaskConflict) {
				t.Fatal("unknown marker not blocked")
			}
			info, e := base.Lstat(name)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.svc.PrepareGoalNextTask(t.Context(), f.parent, raw, c); !errors.Is(e, ErrTaskConflict) {
				t.Fatalf("old prepare not blocked: %v", e)
			}
			final, e := base.Lstat(name)
			if e != nil || !os.SameFile(info, final) || !final.ModTime().Equal(info.ModTime()) {
				t.Fatal("invalid marker modified", e)
			}
			v, e := f.svc.GetTask(t.Context(), f.parent, c.TaskID)
			if e != nil || v.WorkflowBinding != nil {
				t.Fatal("invalid marker granted preparation", e)
			}
		})
	}
}
