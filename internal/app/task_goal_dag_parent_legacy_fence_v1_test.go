//go:build darwin || linux

package app

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func b198bLegacyCandidate(t *testing.T, f goalDAGPreviewFixtureV1) (GoalSequenceItem, []byte) {
	t.Helper()
	c := f.goal.Definition.Criteria[0]
	c.ID = "legacy-child"
	child, e := f.svc.CreateTask(t.Context(), f.parent, TaskDefinition{Goal: "Synthetic legacy sibling", Criteria: []contract.AcceptanceCriterion{c}})
	if e != nil {
		t.Fatal(e)
	}
	plan, e := f.svc.PreviewTaskPlanWithWorkerProfile(t.Context(), f.parent, child.ID, 0, 4, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	saved, e := f.svc.SaveTaskPlanWithWorkerProfile(t.Context(), f.parent, child.ID, child.Revision, 0, plan.Digest, 4, WorkerCapabilityProfileFileEditOnly)
	if e != nil {
		t.Fatal(e)
	}
	item := GoalSequenceItem{TaskID: child.ID, CriterionID: f.goal.Definition.Criteria[0].ID, TaskRevision: child.Revision, DefinitionRevision: saved.Revision}
	m := GoalSequenceManifest{Candidates: []goalNextCandidate{{TaskID: child.ID, CriterionID: item.CriterionID, Plan: TaskPlanReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: saved.Revision, Digest: plan.Digest}}}}
	raw, e := json.Marshal(m)
	if e != nil {
		t.Fatal(e)
	}
	return item, raw
}

func TestGoalDAGParentLegacyFenceB198b(t *testing.T) {
	f, v, trap, _ := b198ReservedFixture(t, false)
	item, raw := b198bLegacyCandidate(t, f)
	s := f.svc
	before := b198SnapshotV1(t, f.scopes()...)
	if _, e := s.BuildGoalSequence(t.Context(), f.parent, v.ID, v.Revision, []GoalSequenceItem{item}); !errors.Is(e, ErrTaskConflict) {
		t.Errorf("old Build admitted reserved Goal: %v", e)
	}
	match := item
	match.CriterionID = ""
	if _, e := s.BuildMatchingGoalSequence(t.Context(), f.parent, v.ID, v.Revision, []GoalSequenceItem{match}); !errors.Is(e, ErrTaskConflict) {
		t.Errorf("old Match admitted reserved Goal: %v", e)
	}
	p, e := s.PreviewGoalNextTask(t.Context(), f.parent, v.ID, v.Revision, raw)
	if !errors.Is(e, ErrTaskConflict) {
		t.Errorf("old Preview admitted reserved Goal: %v; status=%s", e, p.Status)
	}
	checkpoint := GoalNextTaskPreview{GoalTaskID: v.ID, GoalRevision: v.Revision, TaskID: item.TaskID, CriterionID: item.CriterionID, SequenceDigest: "sha256:" + strings.Repeat("a", 64)}
	if _, _, _, e := s.goalDeferredParent(t.Context(), f.parent, checkpoint); !errors.Is(e, ErrTaskConflict) {
		t.Errorf("old Deferred parent admitted: %v", e)
	}
	if !goalReplanLocked(v) || goalParallelBatchUnstartedV1(v) {
		t.Error("old replan or parallel sees reserved row unstarted")
	}
	if _, e := s.goalCriteriaFromProgress(t.Context(), f.parent, GoalProgressView{Preview: checkpoint}); !errors.Is(e, ErrTaskConflict) {
		t.Errorf("old criteria admitted: %v", e)
	}
	b198Unchanged(t, before, f, trap)
	scope, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	before = b198SnapshotV1(t, f.scopes()...)
	if e = s.reserveLegacyGoalModeV1(t.Context(), scope, hash, checkpoint, item.TaskRevision); !errors.Is(e, ErrTaskConflict) {
		t.Errorf("old O_EXCL marker reserved schema10: %v", e)
	}
	b198Unchanged(t, before, f, trap)
	latest, e := s.GetTask(t.Context(), f.parent, v.ID)
	if e != nil || !reflect.DeepEqual(latest.Task, v.Task) {
		t.Fatal("factual read changed", e)
	}
}

func TestGoalDAGParentLegacyFenceB198bOrdinary(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	item, raw := b198bLegacyCandidate(t, f)
	s := f.svc
	if _, e := s.BuildGoalSequence(t.Context(), f.parent, f.goal.ID, f.goal.Revision, []GoalSequenceItem{item}); e != nil {
		t.Fatal(e)
	}
	match := item
	match.CriterionID = ""
	if _, e := s.BuildMatchingGoalSequence(t.Context(), f.parent, f.goal.ID, f.goal.Revision, []GoalSequenceItem{match}); e != nil {
		t.Fatal(e)
	}
	p, e := s.PreviewGoalNextTask(t.Context(), f.parent, f.goal.ID, f.goal.Revision, raw)
	if e != nil {
		t.Fatal(e)
	}
	scope, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	if e = s.reserveLegacyGoalModeV1(t.Context(), scope, hash, p, item.TaskRevision); e != nil {
		t.Fatal("ordinary marker", e)
	}
}
