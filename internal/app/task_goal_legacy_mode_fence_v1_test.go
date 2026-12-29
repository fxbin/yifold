//go:build darwin || linux

package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

func legacyFenceFixtureV1(t *testing.T, _ bool) (goalDAGPreviewFixtureV1, GoalHandoff, []byte, GoalNextPreparation, TaskView) {
	t.Helper()
	f := goalDAGPreviewFixture(t, 2)
	child, e := f.svc.CreateTask(t.Context(), f.parent, TaskDefinition{Goal: "Legacy local child", Criteria: []contract.AcceptanceCriterion{{ID: "legacy", Statement: "fixed synthetic verification 0", Required: true, Checks: []string{"check"}}}})
	if e != nil {
		t.Fatal(e)
	}
	plan, e := f.svc.PreviewTaskPlanWithLimit(t.Context(), f.parent, child.ID, 0, 4)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := f.svc.SaveTaskPlanWithLimit(t.Context(), f.parent, child.ID, child.Revision, 0, plan.Digest, 4)
	if e != nil {
		t.Fatal(e)
	}
	seq, e := f.svc.BuildGoalSequence(t.Context(), f.parent, f.goal.ID, f.goal.Revision, []GoalSequenceItem{{TaskID: child.ID, CriterionID: "criterion-0", TaskRevision: child.Revision, DefinitionRevision: saved.Revision}})
	if e != nil {
		t.Fatal(e)
	}
	seqRaw, e := canonicaljson.Marshal(seq)
	if e != nil {
		t.Fatal(e)
	}
	h, e := f.svc.ExportGoalHandoff(t.Context(), f.parent, f.goal.ID, f.goal.Revision, seqRaw)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := canonicaljson.Marshal(h)
	if e != nil {
		t.Fatal(e)
	}
	choice := GoalNextPreparation{TaskID: child.ID, SequenceDigest: h.Checkpoint.SequenceDigest, PlanDigest: plan.Digest, ConfigFingerprint: f.parent.Config.Fingerprint()}
	return f, h, raw, choice, TaskView{}
}

func TestLegacyGoalDAGFenceRoutesV1(t *testing.T) {
	for _, start := range []bool{false, true} {
		t.Run(map[bool]string{false: "prepare", true: "start"}[start], func(t *testing.T) {
			f, h, raw, choice, v := legacyFenceFixtureV1(t, false)
			p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
			if e != nil {
				t.Fatal(e)
			}
			now := time.Now().UTC()
			_, e = f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: now, ExpiresAt: now.Add(time.Hour)})
			if e != nil {
				t.Fatal(e)
			}
			_, _, scopeDigest, e := goalContinuationScopeV1(f.parent)
			if e != nil {
				t.Fatal(e)
			}
			r := GoalContinuationReviewV1{ScopeDigest: scopeDigest, Accepted: h, Next: h, Digest: "sha256:" + strings.Repeat("8", 64)}
			_, e = f.svc.StartReviewedGoalContinuationV1(t.Context(), f.parent, r, GoalContinuationDecisionV1{ReviewDigest: r.Digest, AcceptedAt: now, Reason: "synthetic only"}, nil)
			if !errors.Is(e, ErrTaskConflict) || !strings.Contains(e.Error(), "goal grant mode blocks legacy execution") {
				t.Errorf("direct: %v", e)
			}
			if start {
				// Simulate a cross-version old binary preparing after exact DAG grant.
				// This is the pre-marker historical binding operation, not a new route.
				scope, hash, err := f.parent.resolve()
				if err != nil {
					t.Fatal(err)
				}
				lease, err := acquireWorkspaceLock(scope.StateDir, hash)
				if err != nil {
					t.Fatal(err)
				}
				v, e = f.svc.prepareReviewedTaskWorkflowLocked(t.Context(), scope, hash, choice.TaskID, h.Sequence.Candidates[0].Plan, choice.ConfigFingerprint)
				lease.Release()
				if e != nil {
					t.Fatal(e)
				}
				_, e = f.svc.StartGoalNextTaskWorkflow(t.Context(), f.parent, choice.TaskID, PreparedTaskFirstStartOptions{Revision: v.Revision, WorkflowID: workflow.ID(v.WorkflowBinding.WorkflowID), DefinitionRevision: v.WorkflowBinding.DefinitionRevision}, raw, choice.SequenceDigest)
			} else {
				_, e = f.svc.PrepareGoalNextTask(t.Context(), f.parent, raw, choice)
			}
			if !errors.Is(e, ErrTaskConflict) || !strings.Contains(e.Error(), "goal grant mode blocks legacy execution") {
				t.Fatalf("legacy route not fenced: %v", e)
			}
			actual, e := f.svc.GetTask(t.Context(), f.parent, choice.TaskID)
			if e != nil {
				t.Fatal(e)
			}
			if start && (actual.Revision != v.Revision || actual.WorkflowBinding == nil || actual.WorkflowBinding.Attached) {
				t.Fatalf("attachment mutated: %+v", actual.WorkflowBinding)
			}
			if !start && actual.WorkflowBinding != nil {
				t.Fatal("prepared despite DAG grant")
			}
		})
	}
}

func TestLegacyGoalDAGFenceReceiptShapesV1(t *testing.T) {
	for _, mode := range []string{"absent", "old-v1", "old-v2", "old-v3", "bad-digest", "unknown-version", "unknown-kind", "bad-json", "alias", "stale-dag", "symlink", "noncanonical", "wrong-mode"} {
		t.Run(mode, func(t *testing.T) {
			f, _, raw, choice, _ := legacyFenceFixtureV1(t, false)
			_, control, _, e := goalContinuationScopeV1(f.parent)
			if e != nil {
				t.Fatal(e)
			}
			base, e := control.OpenRuntimeHostControlBase(true)
			if e != nil {
				t.Fatal(e)
			}
			defer base.Close()
			name, _ := goalDeferredNamesForGoalV1(f.goal.ID, f.goal.Revision)
			now := time.Now().UTC()
			old := goalDeferredGrantRecord{Version: 1, Decision: GoalDeferredContinuationDecisionV1{ReviewDigest: "sha256:" + strings.Repeat("a", 64), AcceptedAt: now.Add(-2 * goalContinuationTTL), ExpiresAt: now.Add(-goalContinuationTTL), Reason: "original old receipt"}}
			if mode == "old-v2" {
				old.Version = 2
			}
			if mode == "old-v3" {
				old.Version = 3
			}
			if mode == "unknown-version" {
				old.Version = 4
			}
			namespaces := map[int]string{1: "yifold.goal-deferred-continuation.grant.v1", 2: "yifold.goal-sequence-continuation.grant.v2", 3: "yifold.goal-sequence-continuation.grant.v3", 4: "unknown"}
			old.GrantDigest, e = canonicaljson.Fingerprint(namespaces[old.Version], old)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "bad-digest" {
				old.GrantDigest = "sha256:" + strings.Repeat("b", 64)
			}
			body, e := canonicaljson.Marshal(old)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "absent":
			case "symlink":
				target := filepath.Join(t.TempDir(), "receipt")
				if e = os.WriteFile(target, body, 0600); e != nil {
					t.Fatal(e)
				}
				if e = base.Symlink(target, name); e != nil {
					t.Fatal(e)
				}
			default:
				switch mode {
				case "bad-json":
					body = []byte("{")
				case "unknown-kind":
					body = []byte(`{"kind":"unknown"}`)
				case "alias":
					body = []byte(strings.ReplaceAll(string(body), `"version":`, `"Version":`))
				case "noncanonical":
					body = append(body, ' ')
				case "stale-dag":
					p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
					if e != nil {
						t.Fatal(e)
					}
					g, e := newGoalDAGGrantV1(p.Plan, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour)})
					if e != nil {
						t.Fatal(e)
					}
					body, e = canonicaljson.Marshal(g)
					if e != nil {
						t.Fatal(e)
					}
				}
				if e = writeResidentReceipt(base, name, body); e != nil {
					t.Fatal(e)
				}
				if mode == "wrong-mode" {
					if e = base.Chmod(name, 0644); e != nil {
						t.Fatal(e)
					}
				}
			}
			_, e = f.svc.PrepareGoalNextTask(t.Context(), f.parent, raw, choice)
			allowed := mode == "absent" || strings.HasPrefix(mode, "old-v")
			if allowed && e != nil {
				t.Fatal(e)
			}
			if !allowed && !errors.Is(e, errLegacyGoalGrantModeV1) {
				t.Fatal(fmt.Sprintf("%s: %v", mode, e))
			}
			actual, e := f.svc.GetTask(t.Context(), f.parent, choice.TaskID)
			if e != nil {
				t.Fatal(e)
			}
			if (actual.WorkflowBinding != nil) != allowed {
				t.Fatalf("binding changed unexpectedly: %+v", actual.WorkflowBinding)
			}
		})
	}
}
