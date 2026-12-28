package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type GoalAggregateRunAnchorV1 struct {
	RunID             domain.RunID       `json:"run_id"`
	CreationEventID   string             `json:"creation_event_id"`
	CreationEventHash string             `json:"creation_event_hash"`
	Terminal          workflow.RunAnchor `json:"terminal"`
}
type GoalAggregateChildEvidenceV1 struct {
	Position          int                          `json:"position"`
	Pin               task.GoalAggregateChildPinV1 `json:"pin"`
	AcceptedCriterion AcceptedTaskCriterion        `json:"accepted_criterion"`
	AcceptedAt        time.Time                    `json:"accepted_at"`
	Plan              TaskPlanReviewAnchor         `json:"plan"`
	BindingDigest     string                       `json:"binding_digest"`
	Definition        WorkflowDefinitionRef        `json:"definition"`
	SequenceDigest    string                       `json:"sequence_digest"`
	WorkflowID        string                       `json:"workflow_id"`
	WorkflowHead      workflow.RunAnchor           `json:"workflow_head"`
	Worker            GoalAggregateRunAnchorV1     `json:"worker"`
	Program           GoalAggregateRunAnchorV1     `json:"program"`
	Review            GoalAggregateRunAnchorV1     `json:"review"`
}

// Historical lineages are exact sequence identities, not trusted historic progress.
func goalAggregateDecodeHandoffV1(raw []byte, parent Task, criteria map[string]bool) (GoalHandoff, error) {
	var zero GoalHandoff
	if len(raw) == 0 || len(raw) > GoalHandoffMaxBytes || !utf8.Valid(raw) {
		return zero, ErrTaskConflict
	}
	canon, e := canonicaljson.Marshal(json.RawMessage(raw))
	if e != nil {
		return zero, ErrTaskConflict
	}
	var h GoalHandoff
	if json.Unmarshal(canon, &h) != nil || h.Version != goalHandoffVersion {
		return zero, ErrTaskConflict
	}
	typed, e := canonicaljson.Marshal(h)
	if e != nil || !bytes.Equal(canon, typed) {
		return zero, ErrTaskConflict
	}
	p := h.Checkpoint
	cp, e := canonicaljson.Marshal(p)
	if e != nil {
		return zero, e
	}
	var checked GoalNextTaskPreview
	if decodeGoalPreviewCheckpoint(cp, &checked) != nil || p.GoalTaskID != parent.ID || p.GoalRevision != parent.Revision || p.Total != len(h.Sequence.Candidates) ||
		p.Total == 0 || p.Total > task.GoalAggregateMaxChildrenV1 {
		return zero, ErrTaskConflict
	}
	seq, e := canonicaljson.Marshal(h.Sequence)
	if e != nil {
		return zero, e
	}
	candidates, e := decodeGoalNextCandidates(seq, parent.ID, criteria)
	if e != nil || !reflect.DeepEqual(candidates, h.Sequence.Candidates) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	digest, e := canonicaljson.Fingerprint("yifold.task.goal-sequence.v1", struct {
		WorkspaceHash string              `json:"workspace_hash"`
		GoalID        TaskID              `json:"goal_id"`
		GoalRevision  uint64              `json:"goal_revision"`
		Candidates    []goalNextCandidate `json:"candidates"`
	}{parent.WorkspaceHash, parent.ID, parent.Revision, candidates})
	if e != nil || p.SequenceDigest != digest {
		return zero, ErrTaskConflict
	}
	if p.AcceptedPrefix < p.Total {
		next := candidates[p.AcceptedPrefix]
		if p.TaskID != next.TaskID || p.CriterionID != next.CriterionID {
			return zero, ErrTaskConflict
		}
	}
	return h, nil
}

func (service Service) goalAggregateEvidenceV1(ctx context.Context, scope TaskScope, hash, physical string, parent Task, final []byte, lineage [][]byte, integration TaskID, configFingerprint string, current bool) (GoalAggregateAcceptanceReviewV1, error) {
	var zero GoalAggregateAcceptanceReviewV1
	if task.ValidateGoalAggregateParentV1(parent) != nil || parent.WorkspaceHash != hash || !contract.ValidEvidenceDigest(configFingerprint) ||
		len(lineage) >= task.GoalAggregateMaxChildrenV1 {
		return zero, ErrTaskConflict
	}
	acceptance, _, _ := parent.Definition.Contract()
	allowed := map[string]bool{}
	for _, c := range acceptance.Criteria {
		allowed[c.ID] = true
	}
	h, e := goalAggregateDecodeHandoffV1(final, parent, allowed)
	if e != nil || h.Checkpoint.Status != goalNextListAccepted || h.Checkpoint.AcceptedPrefix != h.Checkpoint.Total ||
		len(h.Sequence.Candidates) != len(acceptance.Criteria) {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	last := h.Sequence.Candidates[len(h.Sequence.Candidates)-1]
	if last.TaskID != integration {
		return zero, ErrTaskConflict
	}
	lr := make([]GoalHandoff, 0, len(lineage))
	seen := map[string]bool{h.Checkpoint.SequenceDigest: true}
	prefix := 0
	for _, raw := range lineage {
		old, e := goalAggregateDecodeHandoffV1(raw, parent, allowed)
		if e != nil || seen[old.Checkpoint.SequenceDigest] || len(old.Sequence.Candidates) < prefix || len(old.Sequence.Candidates) > len(h.Sequence.Candidates) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		for i, c := range old.Sequence.Candidates {
			f := h.Sequence.Candidates[i]
			if c.TaskID != f.TaskID || c.CriterionID != f.CriterionID {
				return zero, ErrTaskConflict
			}
		}
		seen[old.Checkpoint.SequenceDigest] = true
		prefix = len(old.Sequence.Candidates)
		lr = append(lr, old)
	}
	all := append(append([]GoalHandoff{}, lr...), h)
	used := make([]bool, len(all))
	dig, e := task.GoalAggregateTaskDigestV1(parent)
	if e != nil {
		return zero, e
	}
	r := GoalAggregateAcceptanceReviewV1{Version: 1, ReviewOnly: true, ScopeDigest: physical, WorkspaceHash: hash, ConfigFingerprint: configFingerprint,
		ParentTaskID: parent.ID, ParentTaskRevision: parent.Revision, ParentTaskDigest: dig, ParentAcceptanceDigest: parent.Definition.AcceptanceDigest,
		FinalHandoff: h, PriorLineages: lr, Children: make([]GoalAggregateChildEvidenceV1, 0, len(acceptance.Criteria)), IntegrationTaskID: integration}
	var db *tasksqlite.Store
	if current {
		db, e = tasksqlite.Open(ctx, scope.databasePath(hash), true)
		if e != nil {
			return zero, e
		}
		defer db.Close()
	}
	readChild := func(id TaskID) (Task, []task.Assignment, error) {
		if !current {
			return tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), id)
		}
		return db.Read(ctx, id)
	}
	sequenceIndex := 0
	runIDs := map[domain.RunID]bool{}
	for position, c := range h.Sequence.Candidates {
		criterion := acceptance.Criteria[position]
		if criterion.ID != c.CriterionID {
			return zero, ErrTaskConflict
		}
		rawChild, assigned, e := readChild(c.TaskID)
		if e != nil || rawChild.SchemaVersion != task.SchemaVersion || rawChild.State != task.Completed || len(assigned) != 0 {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		child, e := projectTaskView(ctx, rawChild, assigned, nil, scope.StateDir, hash)
		// Never enter an aggregate child's generic projection recursively. Scope
		// requires the exactly listed original ordinary child.
		if e != nil || child.SchemaVersion != task.SchemaVersion || child.WorkflowBinding == nil {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		index := -1
		for i, x := range all {
			if x.Checkpoint.SequenceDigest == child.WorkflowBinding.GoalSequenceDigest {
				if i < sequenceIndex || position >= len(x.Sequence.Candidates) || x.Sequence.Candidates[position] != c {
					return zero, ErrTaskConflict
				}
				index = i
				break
			}
		}
		if index < 0 {
			return zero, ErrTaskConflict
		}
		for _, x := range all[index:] {
			if position >= len(x.Sequence.Candidates) || x.Sequence.Candidates[position] != c {
				return zero, ErrTaskConflict
			}
		}
		sequenceIndex = index
		used[index] = true
		if position == len(h.Sequence.Candidates)-1 && index != len(all)-1 {
			return zero, ErrTaskConflict
		}
		evidence, program, e := goalAggregateChildV1(ctx, scope, hash, parent, child, c, criterion, configFingerprint, position+1)
		if e != nil {
			return zero, e
		}
		if len(r.Children) > 0 && !evidence.AcceptedAt.After(r.Children[len(r.Children)-1].AcceptedAt) {
			return zero, ErrTaskConflict
		}
		for _, a := range []GoalAggregateRunAnchorV1{evidence.Worker, evidence.Program, evidence.Review} {
			if runIDs[a.RunID] {
				return zero, ErrTaskConflict
			}
			runIDs[a.RunID] = true
		}
		r.Children = append(r.Children, evidence)
		if position == len(h.Sequence.Candidates)-1 {
			p, e := goalAggregateProgramV1(scope, hash, child, program, acceptance.RequiredCheckIDs(), current)
			if e != nil {
				return zero, e
			}
			if current {
				if e = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, child.Workflow.Verification); e != nil {
					return zero, e
				}
			}
			r.IntegrationTaskRevision = child.Revision
			r.IntegrationProgramProof = p
			r.CurrentWorkspaceObservation = p.WorkspaceObservation
		}
	}
	for _, u := range used {
		if !u {
			return zero, ErrTaskConflict
		}
	}
	r.Digest, e = goalAggregateReviewDigestV1(r)
	raw, rawErr := canonicaljson.Marshal(r)
	if e != nil || rawErr != nil || len(raw) > GoalAggregateReviewMaxBytesV1 || !workflowReceiptJSONEqual(raw, contract.RedactJSON(raw)) {
		return zero, errors.Join(ErrTaskConflict, e, rawErr)
	}
	return r, ctx.Err()
}

type goalAggregateProgramRunV1 struct {
	run    domain.RunProjection
	events []domain.Event
}

func goalAggregateChildV1(ctx context.Context, scope TaskScope, hash string, parent Task, child TaskView, c goalNextCandidate, criterion contract.AcceptanceCriterion, configFingerprint string, position int) (GoalAggregateChildEvidenceV1, goalAggregateProgramRunV1, error) {
	var zero GoalAggregateChildEvidenceV1
	var none goalAggregateProgramRunV1
	digest, e := task.GoalAggregateTaskDigestV1(child.Task)
	pin := task.GoalAggregateChildPinV1{TaskID: child.ID, TaskRevision: child.Revision, TaskDigest: digest, CriterionID: criterion.ID}
	if e != nil || len(child.Assignments) != 0 || task.ValidateGoalAggregateChildV1(parent, child.Task, pin) != nil {
		return zero, none, errors.Join(ErrTaskConflict, e)
	}
	b, w := child.WorkflowBinding, child.Workflow
	if b.ConfigFingerprint != configFingerprint || b.WorkflowID != limitedReviewedWorkflowID(*b) || b.DefinitionID != string(taskPlanDefinitionID(child.ID)) ||
		w == nil || w.WorkflowID != b.WorkflowID || w.TaskID != string(child.ID) || w.WorkspaceHash != hash || w.TaskState != string(task.Completed) ||
		w.ConfigFingerprint != configFingerprint || w.Authorization != workflow.TaskWorkflowAuthorization || w.PlanMode != "" || w.HostLaunch != nil ||
		w.Paused || w.PendingApproval != nil || w.PendingReconcile != nil || len(w.RequiresReconcile) != 0 || w.OperationLiveness != "" ||
		!w.Finished || w.FinishState != workflow.RunStateCompleted || w.LastRetry != nil || w.ReviewedManualReferenceSkillSelectedV1 || w.ReviewedManualSkillSelectedV1 || w.Verification == nil ||
		len(w.Steps) != 4 || w.Definition == nil || *w.Definition != taskWorkflowDefinitionRef(*b) {
		return zero, none, ErrTaskUnverified
	}
	matched, e := checkAcceptedGoalCandidate(child, c.Plan, scope.StateDir, hash)
	if e != nil || !matched {
		return zero, none, errors.Join(ErrTaskUnverified, e)
	}
	childCriterion, e := goalDeferredChildCriterion(child, criterion)
	if e != nil {
		return zero, none, e
	}
	source, ok := projectAcceptedTaskCriterion(child, childCriterion)
	if !ok {
		return zero, none, ErrTaskUnverified
	}
	s, history, e := loadTaskWorkflowHistory(ctx, scope.StateDir, hash, child.Task)
	if e != nil || s == nil || len(history) == 0 || len(history) > 256 || s.LastSeq != w.Sequence || s.WorkspaceHash != hash || s.TaskID != string(child.ID) ||
		s.GoalWorkerMemoryIntent != nil || s.ManualSkillStartIntent != nil || s.HostLaunch != nil || s.LastRetry != nil ||
		!s.Finished || s.FinishState != workflow.RunStateCompleted {
		return zero, none, errors.Join(ErrTaskUnverified, e)
	}
	if s.Definition == nil || *s.Definition != taskWorkflowDefinitionRef(*b) {
		return zero, none, ErrStateCorrupt
	}
	journal, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if e != nil {
		return zero, none, e
	}
	defer journal.Close()
	anchors := make([]GoalAggregateRunAnchorV1, 0, 3)
	var program goalAggregateProgramRunV1
	ids := []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID, "accept"}
	kinds := []string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview, workflow.StepKindAccept}
	for i, step := range w.Steps {
		attempts := s.Attempts[ids[i]]
		if step.ID != ids[i] || step.Kind != kinds[i] || step.State != string(workflow.StepSucceeded) || len(attempts) != 1 || len(step.Attempts) != 1 ||
			attempts[0].Number != 1 || attempts[0].State != workflow.StepSucceeded || !reflect.DeepEqual(step.Attempts[0], attempts[0]) {
			return zero, none, ErrTaskUnverified
		}
		a := attempts[0]
		if i == 3 {
			if a.Decision != workflow.GateApproved || step.RunID != "" || a.RunID != "" || a.Terminal != nil {
				return zero, none, ErrTaskUnverified
			}
			continue
		}
		if a.RunID == "" || a.RunID != step.RunID || a.Terminal == nil || a.CreationEventID == "" {
			return zero, none, ErrTaskUnverified
		}
		run, events, e := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(s.SessionID, kinds[i]), a)
		if e != nil || len(events) == 0 || len(events) > 4096 || events[0].Type != domain.EventRunCreated || run.State != domain.RunCompleted ||
			run.PendingApproval != nil || run.PendingOperation != nil || len(run.Children) != 0 || run.CurrentTurn != nil {
			return zero, none, errors.Join(ErrTaskUnverified, e)
		}
		for _, ev := range events {
			if ev.Type == domain.EventOperationReconciled {
				return zero, none, ErrTaskUnverified
			}
		}
		anchors = append(anchors, GoalAggregateRunAnchorV1{a.RunID, a.CreationEventID, events[0].EventHash, *a.Terminal})
		if i == 1 {
			program = goalAggregateProgramRunV1{run, events}
		}
	}
	report := w.Verification
	if anchors[0].RunID != report.WorkerRunID || anchors[1].RunID != report.ProgramRunID || anchors[2].RunID != report.ReviewRunID ||
		report.Evaluation.Verdict != contract.VerdictPassed || source.ReviewRunID != string(anchors[2].RunID) ||
		source.ReviewSequence != anchors[2].Terminal.Sequence || source.ReviewEventHash != anchors[2].Terminal.EventHash {
		return zero, none, ErrTaskUnverified
	}
	// Generic completed-task projection already reconstructed the independent
	// report from actual Worker/Program/Review and frozen artifacts.
	bindingDigest, e := canonicaljson.Fingerprint("yifold.goal-aggregate.binding.v1", *b)
	if e != nil {
		return zero, none, e
	}
	tail := history[len(history)-1]
	return GoalAggregateChildEvidenceV1{Position: position, Pin: pin, AcceptedCriterion: source, AcceptedAt: child.UpdatedAt, Plan: c.Plan,
		BindingDigest: bindingDigest, Definition: *w.Definition, SequenceDigest: b.GoalSequenceDigest, WorkflowID: b.WorkflowID,
		WorkflowHead: workflow.RunAnchor{Sequence: tail.Seq, EventHash: tail.EventHash}, Worker: anchors[0], Program: anchors[1], Review: anchors[2]}, program, ctx.Err()
}
