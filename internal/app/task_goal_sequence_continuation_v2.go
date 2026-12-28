// [INPUT]: fixed already-selected ordinary A/B/C handoff, A real first Worker,
// one explicit original finite grant for B+C. [OUTPUT]: exact original C Ask
// only after independently accepted A and B, or stop; immutable claim cold read.
// [POS]: no new Runtime/Team scheduler, replanning, approval, acceptance or retry.
package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const goalSequenceContinuationVersionV2 = 2
const goalSequenceContinuationCountV2 = 3

type GoalSequenceSourceAnchorV2 struct {
	TaskID                  TaskID       `json:"task_id"`
	ActiveRevision          uint64       `json:"active_revision"`
	WorkflowID              workflow.ID  `json:"workflow_id"`
	BindingDigest           string       `json:"binding_digest"`
	WorkerRunID             domain.RunID `json:"worker_run_id"`
	WorkerCreationEventID   string       `json:"worker_creation_event_id"`
	WorkerCreationEventHash string       `json:"worker_creation_event_hash"`
}
type GoalSequenceTailItemV2 struct {
	Ordinal          int                            `json:"ordinal"`
	TaskID           TaskID                         `json:"task_id"`
	CriterionID      string                         `json:"criterion_id"`
	ChildCriterionID string                         `json:"child_criterion_id"`
	Admission        ReviewedTaskExecutionAdmission `json:"admission"`
}
type GoalSequenceContinuationReviewV2 struct {
	Version               int                        `json:"version"`
	ReviewOnly            bool                       `json:"review_only"`
	ScopeDigest           string                     `json:"scope_digest"`
	Original              GoalHandoff                `json:"original"`
	GoalDigest            string                     `json:"goal_digest"`
	First                 GoalSequenceSourceAnchorV2 `json:"first"`
	FirstChildCriterionID string                     `json:"first_child_criterion_id"`
	FirstMaxModelRequests uint64                     `json:"first_max_model_requests"`
	Tail                  [2]GoalSequenceTailItemV2  `json:"tail"`
	TotalMaxModelRequests uint64                     `json:"total_max_model_requests"`
	Digest                string                     `json:"digest"`
}

// Original decision shape and clock contract are identical; V2 domain differs.
type GoalSequenceContinuationDecisionV2 = GoalDeferredContinuationDecisionV1
type GoalSequenceContinuationGrantV2 = GoalDeferredContinuationGrantV1
type goalSequenceContinuationGrantRecordV2 struct {
	Version     int                                `json:"version"`
	Decision    GoalSequenceContinuationDecisionV2 `json:"decision"`
	GrantDigest string                             `json:"grant_digest"`
}
type goalSequenceRunAnchorV2 struct {
	RunID     domain.RunID `json:"run_id"`
	Sequence  uint64       `json:"sequence"`
	EventHash string       `json:"event_hash"`
}
type goalSequenceAcceptedProofV2 struct {
	Source           GoalSequenceSourceAnchorV2 `json:"source"`
	ChildCriterionID string                     `json:"child_criterion_id"`
	TaskDigest       string                     `json:"task_digest"`
	WorkflowSequence uint64                     `json:"workflow_sequence"`
	WorkflowHead     string                     `json:"workflow_head"`
	Runs             [3]goalSequenceRunAnchorV2 `json:"runs"`
}
type goalSequenceStageClaimV2 struct {
	Version      int                                `json:"version"`
	GrantDigest  string                             `json:"grant_digest"`
	ReviewDigest string                             `json:"review_digest"`
	Ordinal      int                                `json:"ordinal"`
	TaskID       TaskID                             `json:"task_id"`
	CriterionID  string                             `json:"criterion_id"`
	Decision     GoalSequenceContinuationDecisionV2 `json:"decision"`
	Prefix       []goalSequenceAcceptedProofV2      `json:"accepted_prefix_proofs"`
	StageDigest  string                             `json:"stage_digest"`
}
type GoalSequenceStageObservationV2 struct {
	Ordinal     int    `json:"ordinal"`
	TaskID      TaskID `json:"task_id"`
	CriterionID string `json:"criterion_id"`
	Status      string `json:"status"`
	StageDigest string `json:"stage_digest,omitempty"`
}
type GoalSequenceContinuationObservationV2 struct {
	Status       string                            `json:"status"`
	ReviewDigest string                            `json:"review_digest"`
	GrantDigest  string                            `json:"grant_digest"`
	ExpiresAt    time.Time                         `json:"expires_at"`
	Stages       [2]GoalSequenceStageObservationV2 `json:"stages"`
}
type GoalSequenceContinuationWatchOptionsV2 struct {
	ReloadConfigPath *string
	// Non-authorizing notification only after actual original predecessor pending,
	// including B only after its exact first Worker Ask is observed and pinned.
	OnWaiting func(TaskID)
	OnEvent   EventSink
}

func goalSequenceContinuationDigestV2(r GoalSequenceContinuationReviewV2) (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-sequence-continuation.review.v2", r)
}
func goalSequenceBudgetV2(a, b, c, total uint64) bool {
	return a > 0 && b > 0 && c > 0 && total <= taskDeliverySelectionMaxJSInteger && c < total && b < total-c && a == total-c-b
}
func goalSequenceFirstAnchorV2(f goalDeferredSourceFacts, activeRevision uint64) GoalSequenceSourceAnchorV2 {
	return GoalSequenceSourceAnchorV2{TaskID: f.task.ID, ActiveRevision: activeRevision,
		WorkflowID: workflow.ID(f.task.Workflow.WorkflowID), BindingDigest: f.bindingDigest, WorkerRunID: f.worker,
		WorkerCreationEventID: f.workerCreationID, WorkerCreationEventHash: f.workerCreationHash}
}
func goalSequenceValidSourceAnchorV2(a GoalSequenceSourceAnchorV2) bool {
	return a.TaskID != "" && a.ActiveRevision > 0 && a.ActiveRevision < taskDeliverySelectionMaxJSInteger && a.WorkflowID != "" && a.WorkerRunID != "" &&
		a.WorkerCreationEventID != "" && validResidentDigest(a.BindingDigest) && validResidentDigest("sha256:"+a.WorkerCreationEventHash)
}
func goalSequenceReviewValidV2(r GoalSequenceContinuationReviewV2) bool {
	d, e := goalSequenceContinuationDigestV2(r)
	p, cs := r.Original.Checkpoint, r.Original.Sequence.Candidates
	if e != nil || d != r.Digest || r.Version != 2 || !r.ReviewOnly || !validResidentDigest(r.Digest) || !validResidentDigest(r.ScopeDigest) || !validResidentDigest(r.GoalDigest) ||
		r.Original.Version != goalHandoffVersion || p.SequenceVersion != goalSequenceVersion || p.Total != 3 || p.AcceptedPrefix != 0 || p.Status != goalNextBlocked || p.GoalRevision == 0 || len(cs) != 3 ||
		p.TaskID != cs[0].TaskID || p.CriterionID != cs[0].CriterionID || cs[0].TaskID == p.GoalTaskID || r.First.TaskID != cs[0].TaskID || !goalSequenceValidSourceAnchorV2(r.First) ||
		cs[0].Plan.TaskRevision > taskDeliverySelectionMaxJSInteger-3 || r.First.ActiveRevision != cs[0].Plan.TaskRevision+2 || !contract.ValidAcceptanceIdentifier(cs[0].CriterionID) ||
		!contract.ValidAcceptanceIdentifier(r.FirstChildCriterionID) || !validResidentDigest(p.SequenceDigest) || !goalSequenceBudgetV2(r.FirstMaxModelRequests, r.Tail[0].Admission.MaxModelRequests, r.Tail[1].Admission.MaxModelRequests, r.TotalMaxModelRequests) {
		return false
	}
	seenTask := map[TaskID]bool{p.GoalTaskID: true, cs[0].TaskID: true}
	seenCriterion := map[string]bool{cs[0].CriterionID: true}
	for i, item := range r.Tail {
		c := cs[i+1]
		if item.Ordinal != i+2 || item.TaskID != c.TaskID || item.CriterionID != c.CriterionID || seenTask[item.TaskID] || seenCriterion[item.CriterionID] ||
			!contract.ValidAcceptanceIdentifier(item.ChildCriterionID) || !contract.ValidAcceptanceIdentifier(item.CriterionID) ||
			item.Admission.TaskID != c.TaskID || item.Admission.Anchor != c.Plan || !validResidentDigest(item.Admission.ConfigFingerprint) ||
			(i > 0 && item.Admission.ConfigFingerprint != r.Tail[0].Admission.ConfigFingerprint) {
			return false
		}
		seenTask[item.TaskID] = true
		seenCriterion[item.CriterionID] = true
	}
	return true
}
func goalSequenceGrantDecisionV2(r GoalSequenceContinuationReviewV2, d GoalSequenceContinuationDecisionV2) (goalSequenceContinuationGrantRecordV2, error) {
	if d.ReviewDigest != r.Digest || d.AcceptedAt.IsZero() || d.AcceptedAt.Location() != time.UTC || d.ExpiresAt.Location() != time.UTC ||
		!d.ExpiresAt.Equal(d.AcceptedAt.Add(goalContinuationTTL)) || !taskPlannerTextAllowed(d.Reason) {
		return goalSequenceContinuationGrantRecordV2{}, ErrTaskConflict
	}
	rec := goalSequenceContinuationGrantRecordV2{Version: 2, Decision: d}
	var e error
	rec.GrantDigest, e = canonicaljson.Fingerprint("yifold.goal-sequence-continuation.grant.v2", rec)
	return rec, e
}
func GoalSequenceContinuationGrantDigestV2(r GoalSequenceContinuationReviewV2, d GoalSequenceContinuationDecisionV2) (string, error) {
	if !goalSequenceReviewValidV2(r) {
		return "", ErrTaskConflict
	}
	rec, e := goalSequenceGrantDecisionV2(r, d)
	return rec.GrantDigest, e
}
func goalSequenceGrantNamesV2(r GoalSequenceContinuationReviewV2) (string, string) {
	p := r.Original.Checkpoint
	return goalDeferredNamesForGoalV1(p.GoalTaskID, p.GoalRevision)
}
func goalSequenceClaimNameV2(r GoalSequenceContinuationReviewV2, index int) string {
	p := r.Original.Checkpoint
	return goalContinuationClaimNameForCriterionV1(p.GoalTaskID, p.GoalRevision, r.Original.Sequence.Candidates[index].CriterionID)
}

// Review only: existing full three-row original handoff and already started A.
func (service Service) ReviewGoalSequenceContinuationV2(ctx context.Context, input TaskScope, raw []byte, bMax, cMax, total uint64) (GoalSequenceContinuationReviewV2, error) {
	var zero GoalSequenceContinuationReviewV2
	if ctx == nil || ctx.Err() != nil || !goalDeferredConfigAllowed(input.Config) {
		return zero, ErrTaskConflict
	}
	scope, _, sd, e := goalContinuationScopeV1(input)
	if e != nil {
		return zero, e
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	scan, e := service.scanGoalHandoff(ctx, scope, raw)
	if e != nil || len(scan.candidates) != 3 || scan.preview.Total != 3 || scan.preview.AcceptedPrefix != 0 || scan.preview.Status != goalNextBlocked || scan.preview.TaskID != scan.candidates[0].TaskID {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	a, e := service.goalDeferredSequenceSource(ctx, scope, hash, scan.candidates[0], scan.preview.SequenceDigest, false)
	if e != nil {
		return zero, e
	}
	if !goalSequenceBudgetV2(a.task.WorkflowBinding.MaxModelRequests, bMax, cMax, total) {
		return zero, ErrTaskConflict
	}
	_, parent, gd, e := service.goalDeferredParent(ctx, scope, scan.preview)
	if e != nil {
		return zero, e
	}
	find := func(id string) (contract.AcceptanceCriterion, bool) {
		for _, c := range parent.Criteria {
			if c.ID == id && c.Required {
				return c, true
			}
		}
		return contract.AcceptanceCriterion{}, false
	}
	original, e := packGoalHandoff(scan)
	if e != nil {
		return zero, e
	}
	r := GoalSequenceContinuationReviewV2{Version: 2, ReviewOnly: true, ScopeDigest: sd, Original: original, GoalDigest: gd, First: goalSequenceFirstAnchorV2(a, a.task.Revision), FirstMaxModelRequests: a.task.WorkflowBinding.MaxModelRequests, TotalMaxModelRequests: total}
	tailPlans := []GoalSequenceItem{}
	for _, c := range scan.candidates[1:] {
		tailPlans = append(tailPlans, GoalSequenceItem{TaskID: c.TaskID, TaskRevision: c.Plan.TaskRevision, DefinitionRevision: c.Plan.DefinitionRevision})
	}
	matched, e := service.matchGoalPlans(ctx, scope, scan.preview.GoalTaskID, scan.preview.GoalRevision, tailPlans)
	if e != nil || len(matched) != 2 || matched[0].CriterionID != scan.candidates[1].CriterionID || matched[1].CriterionID != scan.candidates[2].CriterionID {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	for i, c := range scan.candidates {
		pc, ok := find(c.CriterionID)
		if !ok {
			return zero, ErrTaskConflict
		}
		t, e := service.GetTask(ctx, scope, c.TaskID)
		if e != nil {
			return zero, e
		}
		child, e := goalDeferredChildCriterion(t, pc)
		if e != nil {
			return zero, e
		}
		if i == 0 {
			r.FirstChildCriterionID = child
			continue
		}
		admission, e := service.CheckSingleTaskPlanAdmission(ctx, scope, c.TaskID, c.Plan)
		want := bMax
		if i == 2 {
			want = cMax
		}
		if e != nil || admission.MaxModelRequests != want || admission.ConfigFingerprint != scope.Config.Fingerprint() {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		r.Tail[i-1] = GoalSequenceTailItemV2{Ordinal: i + 1, TaskID: c.TaskID, CriterionID: c.CriterionID, ChildCriterionID: child, Admission: admission}
	}
	r.Digest, e = goalSequenceContinuationDigestV2(r)
	if e != nil || !goalSequenceReviewValidV2(r) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return r, ctx.Err()
}

type goalSequenceFilePinV2 struct {
	Name string
	Raw  []byte
	Info os.FileInfo
}

func (pin goalSequenceFilePinV2) verify(base *os.Root) error {
	return goalDeferredVerifyReceipt(base, pin.Name, pin.Raw, pin.Info)
}

type goalSequenceGrantPinV2 struct {
	record   goalSequenceContinuationGrantRecordV2
	file     goalSequenceFilePinV2
	baseInfo os.FileInfo
}

func goalSequenceReadGrantV2(base *os.Root, r GoalSequenceContinuationReviewV2, digest string) (goalSequenceGrantPinV2, error) {
	var zero goalSequenceGrantPinV2
	gn, an := goalSequenceGrantNamesV2(r)
	bi, e := base.Stat(".")
	if e != nil {
		return zero, e
	}
	got, raw, info, e := goalDeferredReceipt[goalSequenceContinuationGrantRecordV2](base, gn)
	if e != nil {
		return zero, e
	}
	want, e := goalSequenceGrantDecisionV2(r, got.Decision)
	if e != nil || got != want || got.GrantDigest != digest || !validResidentDigest(digest) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if _, e = base.Lstat(an); !errors.Is(e, os.ErrNotExist) {
		return zero, ErrTaskConflict
	}
	return goalSequenceGrantPinV2{record: got, file: goalSequenceFilePinV2{Name: gn, Raw: raw, Info: info}, baseInfo: bi}, nil
}
func (pin goalSequenceGrantPinV2) verify(base *os.Root, r GoalSequenceContinuationReviewV2) error {
	bi, e := base.Stat(".")
	if e != nil || !os.SameFile(pin.baseInfo, bi) {
		return errors.Join(ErrTaskConflict, e)
	}
	if e = pin.file.verify(base); e != nil {
		return e
	}
	_, an := goalSequenceGrantNamesV2(r)
	if _, e = base.Lstat(an); !errors.Is(e, os.ErrNotExist) {
		return ErrTaskConflict
	}
	return nil
}
func goalSequenceClaimAbsentV2(base *os.Root, r GoalSequenceContinuationReviewV2, index int) error {
	if _, e := base.Lstat(goalSequenceClaimNameV2(r, index)); !errors.Is(e, os.ErrNotExist) {
		return ErrTaskConflict
	}
	return nil
}

// One immutable original authorization shared with legacy deferred Goal revision slot.
func (service Service) GrantGoalSequenceContinuationV2(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV2, d GoalSequenceContinuationDecisionV2) (GoalSequenceContinuationGrantV2, error) {
	var zero GoalSequenceContinuationGrantV2
	if ctx == nil || ctx.Err() != nil || !goalSequenceReviewValidV2(r) {
		return zero, ErrTaskConflict
	}
	rec, e := goalSequenceGrantDecisionV2(r, d)
	if e != nil || !goalDeferredFresh(d) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != r.ScopeDigest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		return zero, e
	}
	defer lease.Release()
	if e = rejectResidentMiniMaxControlV1(scope.StateDir); e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(r.Original)
	if e != nil {
		return zero, e
	}
	current, e := service.ReviewGoalSequenceContinuationV2(ctx, scope, raw, r.Tail[0].Admission.MaxModelRequests, r.Tail[1].Admission.MaxModelRequests, r.TotalMaxModelRequests)
	if e != nil || !reflect.DeepEqual(current, r) || !goalDeferredFresh(d) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	bi, e := base.Stat(".")
	if e != nil {
		return zero, e
	}
	state, e := os.Open(scope.StateDir)
	if e != nil {
		return zero, e
	}
	info, se := state.Stat()
	if se != nil || !os.SameFile(info, hostctrl.StateIdentity(control)) {
		_ = state.Close()
		return zero, errors.Join(ErrTaskConflict, se)
	}
	if e = errors.Join(state.Sync(), state.Close()); e != nil {
		return zero, e
	}
	gn, an := goalSequenceGrantNamesV2(r)
	for _, name := range []string{gn, an, goalSequenceClaimNameV2(r, 1), goalSequenceClaimNameV2(r, 2)} {
		if _, e = base.Lstat(name); !errors.Is(e, os.ErrNotExist) {
			return zero, ErrTaskConflict
		}
	}
	body, e := canonicaljson.Marshal(rec)
	if e != nil || len(body) > goalContinuationReceiptLimit {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || !goalDeferredFresh(d) || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	if e = writeResidentReceipt(base, gn, body); e != nil {
		return zero, e
	}
	pin, e := goalSequenceReadGrantV2(base, r, rec.GrantDigest)
	if e != nil || !bytes.Equal(pin.file.Raw, body) || !os.SameFile(pin.baseInfo, bi) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	again, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer again.Close()
	if e = pin.verify(again, r); e != nil {
		return zero, e
	}
	_, _, fresh, e = goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	return GoalSequenceContinuationGrantV2{Version: 2, ReviewDigest: r.Digest, GrantDigest: rec.GrantDigest, AcceptedAt: d.AcceptedAt, ExpiresAt: d.ExpiresAt}, nil
}

// Re-read actual prior acceptance evidence, never rely on listed or workflow-only acceptance.
func (service Service) goalSequenceAcceptedProofV2(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV2, index int, expect GoalSequenceSourceAnchorV2) (goalSequenceAcceptedProofV2, error) {
	var zero goalSequenceAcceptedProofV2
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	p, c := r.Original.Checkpoint, r.Original.Sequence.Candidates[index]
	f, e := service.goalDeferredSequenceSource(ctx, scope, hash, c, p.SequenceDigest, true)
	if e != nil || goalSequenceFirstAnchorV2(f, expect.ActiveRevision) != expect || f.task.Revision != expect.ActiveRevision+1 {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	child := r.FirstChildCriterionID
	if index > 0 {
		child = r.Tail[index-1].ChildCriterionID
	}
	evidence, e := taskWorkflowCompletion(f.task, scope.StateDir)
	w := f.task.Workflow
	if e != nil || evidence == nil || !reflect.DeepEqual(evidence, f.task.Completion) || w.Verification == nil ||
		w.Verification.WorkerRunID != expect.WorkerRunID || w.Verification.ProgramRunID == "" || w.Verification.ReviewRunID != evidence.RunID ||
		w.Verification.ProgramRunID == expect.WorkerRunID || w.Verification.ReviewRunID == expect.WorkerRunID || w.Verification.ProgramRunID == w.Verification.ReviewRunID {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	accepted, _, e := service.ReadAcceptedTaskCriterion(ctx, scope, f.task.ID, f.task.Revision, child)
	if e != nil || accepted.ReviewRunID != string(evidence.RunID) {
		return zero, errors.Join(ErrTaskUnverified, e)
	}
	snapshot, history, e := loadTaskWorkflowHistory(ctx, scope.StateDir, hash, f.task.Task)
	if e != nil || len(history) == 0 || snapshot.LastSeq != w.Sequence {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	td, e := canonicaljson.Fingerprint("yifold.goal-sequence-continuation.accepted-task.v2", f.task.Task)
	if e != nil {
		return zero, e
	}
	result := goalSequenceAcceptedProofV2{Source: expect, ChildCriterionID: child, TaskDigest: td, WorkflowSequence: snapshot.LastSeq, WorkflowHead: history[len(history)-1].EventHash}
	journal, e := openReadOnlyJournalContext(ctx, scope.StateDir, hash)
	if e != nil {
		return zero, e
	}
	defer journal.Close()
	refs := [3]domain.RunID{w.Verification.WorkerRunID, w.Verification.ProgramRunID, w.Verification.ReviewRunID}
	kinds := [3]string{workflow.StepKindExecute, workflow.StepKindVerify, workflow.StepKindReview}
	for i, id := range []string{taskWorkerStepID, taskProgramStepID, taskReviewStepID} {
		attempts := snapshot.Attempts[id]
		if len(attempts) != 1 || attempts[0].State != workflow.StepSucceeded || attempts[0].Terminal == nil || attempts[0].RunID != refs[i] {
			return zero, ErrTaskUnverified
		}
		a := attempts[0]
		run, events, e := readWorkflowAttempt(ctx, journal, hash, workflowAttemptSession(snapshot.SessionID, kinds[i]), a)
		if e != nil || len(events) == 0 || run.State != domain.RunCompleted || run.LastSeq != a.Terminal.Sequence || events[len(events)-1].EventHash != a.Terminal.EventHash {
			return zero, errors.Join(ErrTaskUnverified, e)
		}
		result.Runs[i] = goalSequenceRunAnchorV2{RunID: run.ID, Sequence: run.LastSeq, EventHash: a.Terminal.EventHash}
	}
	return result, ctx.Err()
}

func goalSequenceStageDigestV2(claim goalSequenceStageClaimV2) (string, error) {
	claim.StageDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-sequence-continuation.stage.v2", claim)
}

func goalSequenceStageClaimValidV2(r GoalSequenceContinuationReviewV2, pin goalSequenceGrantPinV2, index int, c goalSequenceStageClaimV2) bool {
	if index < 1 || index > 2 {
		return false
	}
	d, e := goalSequenceStageDigestV2(c)
	item := r.Tail[index-1]
	if e != nil || c.Version != 2 || c.StageDigest != d || !validResidentDigest(d) || c.GrantDigest != pin.record.GrantDigest || c.ReviewDigest != r.Digest ||
		c.Decision != pin.record.Decision || c.Ordinal != index+1 || c.TaskID != item.TaskID || c.CriterionID != item.CriterionID || len(c.Prefix) != index {
		return false
	}
	for j, p := range c.Prefix {
		original := r.Original.Sequence.Candidates[j]
		child := r.FirstChildCriterionID
		if j > 0 {
			child = r.Tail[j-1].ChildCriterionID
		}
		if !goalSequenceValidSourceAnchorV2(p.Source) || p.Source.TaskID != original.TaskID || original.Plan.TaskRevision > taskDeliverySelectionMaxJSInteger-3 ||
			p.Source.ActiveRevision != original.Plan.TaskRevision+2 || p.ChildCriterionID != child || !validResidentDigest(p.TaskDigest) ||
			p.WorkflowSequence == 0 || !validResidentDigest("sha256:"+p.WorkflowHead) || p.Runs[0].RunID != p.Source.WorkerRunID || (j == 0 && p.Source != r.First) {
			return false
		}
		seen := map[domain.RunID]bool{}
		for _, a := range p.Runs {
			if a.RunID == "" || seen[a.RunID] || a.Sequence == 0 || !validResidentDigest("sha256:"+a.EventHash) {
				return false
			}
			seen[a.RunID] = true
		}
	}
	return true
}

type goalSequenceStageProofV2 struct {
	review  GoalSequenceContinuationReviewV2
	grant   goalSequenceGrantPinV2
	earlier *goalSequenceFilePinV2
	claim   goalSequenceStageClaimV2
}

func (p *goalSequenceStageProofV2) verifyPrior(ctx context.Context, service Service, scope TaskScope) error {
	if p == nil || !goalDeferredFresh(p.grant.record.Decision) || ctx.Err() != nil {
		return ErrTaskConflict
	}
	r := p.review
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return e
	}
	defer base.Close()
	if e = p.grant.verify(base, r); e != nil {
		return e
	}
	if p.earlier != nil {
		if e = p.earlier.verify(base); e != nil {
			return e
		}
	}
	// The complete originally frozen tail is a single grant, not just the
	// current B selection. A saved future C definition can change without its
	// Task row changing. Recheck every later unstarted admission in the actual
	// reservation and each existing Prepare/Attach/first Run bind lock.
	// Never re-admit the current stage here after its original preparation.
	if p.claim.Ordinal < 2 || p.claim.Ordinal > 3 || len(p.claim.Prefix) != p.claim.Ordinal-1 {
		return ErrTaskConflict
	}
	for next := p.claim.Ordinal; next < goalSequenceContinuationCountV2; next++ {
		if e = goalSequenceClaimAbsentV2(base, r, next); e != nil {
			return e
		}
		item := r.Tail[next-1]
		verify, e := service.CheckSingleTaskPlanAdmission(ctx, scope, item.TaskID, item.Admission.Anchor)
		if e != nil || !reflect.DeepEqual(verify, item.Admission) {
			return errors.Join(ErrTaskConflict, e)
		}
	}
	_, _, gd, e := service.goalDeferredParent(ctx, scope, r.Original.Checkpoint)
	if e != nil || gd != r.GoalDigest {
		return errors.Join(ErrTaskConflict, e)
	}
	for i, expected := range p.claim.Prefix {
		actual, e := service.goalSequenceAcceptedProofV2(ctx, scope, r, i, expected.Source)
		if e != nil || !reflect.DeepEqual(actual, expected) {
			return errors.Join(ErrTaskConflict, e)
		}
		if i == len(p.claim.Prefix)-1 {
			// Only immediate predecessor is current; earlier A's view is historical.
			v, e := service.GetTask(ctx, scope, expected.Source.TaskID)
			if e != nil || v.Workflow == nil {
				return errors.Join(ErrTaskUnverified, e)
			}
			if e = requireCurrentWorkflowVerification(scope.Workspace, scope.Config, v.Workflow.Verification); e != nil {
				return e
			}
		}
	}
	if e = p.grant.verify(base, r); e != nil {
		return e
	}
	if p.earlier != nil {
		if e = p.earlier.verify(base); e != nil {
			return e
		}
	}
	if !goalDeferredFresh(p.grant.record.Decision) {
		return ErrTaskConflict
	}
	return ctx.Err()
}

// Draft continuation below: stage reserve enters existing ordinary Prepare/Attach/
// Run with fixed private selection envelope, without modifying shared workflow code.
func (service Service) startGoalSequenceStageV2(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV2, pin goalSequenceGrantPinV2, index int, prefix []goalSequenceAcceptedProofV2, earlier *goalSequenceFilePinV2, onEvent EventSink) (TaskView, goalSequenceFilePinV2, error) {
	var zero goalSequenceFilePinV2
	if index < 1 || index > 2 || len(prefix) != index || !goalDeferredFresh(pin.record.Decision) {
		return TaskView{}, zero, ErrTaskConflict
	}
	item := r.Tail[index-1]
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest {
		return TaskView{}, zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return TaskView{}, zero, e
	}
	lease, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		return TaskView{}, zero, e
	}
	var guard *goalContinuationGuardV1
	var current GoalHandoff
	var stagePin goalSequenceFilePinV2
	reserveErr := func() error {
		defer lease.Release()
		if e := rejectResidentMiniMaxControlV1(scope.StateDir); e != nil {
			return e
		}
		p := &goalSequenceStageProofV2{review: r, grant: pin, earlier: earlier, claim: goalSequenceStageClaimV2{Version: 2, GrantDigest: pin.record.GrantDigest, ReviewDigest: r.Digest, Ordinal: index + 1, TaskID: item.TaskID, CriterionID: item.CriterionID, Decision: pin.record.Decision, Prefix: prefix}}
		if e := p.verifyPrior(ctx, service, scope); e != nil {
			return e
		}
		original, e := canonicaljson.Marshal(r.Original)
		if e != nil {
			return e
		}
		scan, e := service.scanGoalHandoff(ctx, scope, original)
		if e != nil || scan.preview.Status != goalNextReview || scan.preview.AcceptedPrefix != index || scan.preview.Total != 3 ||
			scan.preview.SequenceDigest != r.Original.Checkpoint.SequenceDigest || scan.preview.TaskID != item.TaskID || scan.preview.CriterionID != item.CriterionID ||
			scan.admission == nil || !reflect.DeepEqual(*scan.admission, item.Admission) {
			return errors.Join(ErrTaskConflict, e)
		}
		current, e = packGoalHandoff(scan)
		if e != nil {
			return e
		}
		p.claim.StageDigest, e = goalSequenceStageDigestV2(p.claim)
		if e != nil || !goalSequenceStageClaimValidV2(r, pin, index, p.claim) {
			return errors.Join(ErrTaskConflict, e)
		}
		body, e := canonicaljson.Marshal(p.claim)
		if e != nil || len(body) > goalContinuationReceiptLimit {
			return errors.Join(ErrTaskConflict, e)
		}
		// Private envelope consumed only by existing selection / attach checks.
		selector := GoalContinuationReviewV1{Version: 2, ScopeDigest: sd, Next: current, Admission: item.Admission, Digest: p.claim.StageDigest}
		decision := GoalContinuationDecisionV1{ReviewDigest: p.claim.StageDigest, AcceptedAt: pin.record.Decision.AcceptedAt, Reason: pin.record.Decision.Reason}
		guard, e = pinGoalContinuationGuardV1(control, selector, decision, body)
		if e != nil {
			return e
		}
		guard.sequenceV2 = p
		base, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			return e
		}
		defer base.Close()
		if e = pin.verify(base, r); e != nil {
			return e
		}
		if earlier != nil {
			if e = earlier.verify(base); e != nil {
				return e
			}
		}
		for j := index; j <= 2; j++ {
			if e = goalSequenceClaimAbsentV2(base, r, j); e != nil {
				return e
			}
		}
		if !goalDeferredFresh(pin.record.Decision) || ctx.Err() != nil {
			return errors.Join(ErrTaskConflict, ctx.Err())
		}
		name := goalSequenceClaimNameV2(r, index)
		if e = writeResidentReceipt(base, name, body); e != nil {
			return e
		}
		if e = guard.pinClaim(base); e != nil {
			return e
		}
		stagePin = goalSequenceFilePinV2{Name: name, Raw: body, Info: guard.claimInfo}
		if e = stagePin.verify(base); e != nil {
			return e
		}
		return guard.verify(ctx, service, scope)
	}()
	if guard != nil {
		defer guard.close()
	}
	if reserveErr != nil {
		return TaskView{}, stagePin, reserveErr
	}
	raw, e := canonicaljson.Marshal(current)
	if e != nil {
		return TaskView{}, stagePin, e
	}
	prepared, e := service.prepareGoalNextTask(ctx, scope, raw, GoalNextPreparation{TaskID: item.TaskID, SequenceDigest: current.Checkpoint.SequenceDigest, PlanDigest: item.Admission.Anchor.Digest, ConfigFingerprint: item.Admission.ConfigFingerprint}, guard)
	if e != nil {
		return prepared, stagePin, e
	}
	loc, e := service.LocatePreparedGoalNext(ctx, scope, raw)
	if e != nil || loc.AttachedBeforeDispatch || loc.TaskID != item.TaskID || loc.TaskRevision != prepared.Revision || loc.SequenceDigest != current.Checkpoint.SequenceDigest || loc.Plan != item.Admission.Anchor || loc.ConfigFingerprint != item.Admission.ConfigFingerprint {
		return prepared, stagePin, errors.Join(ErrTaskConflict, e)
	}
	if e = guard.verify(ctx, service, scope); e != nil {
		return prepared, stagePin, e
	}
	v, e := service.StartGoalNextTaskWorkflow(ctx, scope, item.TaskID, PreparedTaskFirstStartOptions{Revision: loc.TaskRevision, WorkflowID: workflow.ID(loc.WorkflowID), DefinitionRevision: loc.Plan.DefinitionRevision, OnEvent: onEvent, continuationGuard: guard}, raw, loc.SequenceDigest)
	return v, stagePin, e
}

// Observe exact Task rows only; active is not liveness. All prefix proof is
// revalidated from independent original journals at the actual stage reservation.
func (service Service) goalSequenceWaitSampleV2(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV2, pin goalSequenceGrantPinV2, index int, source GoalSequenceSourceAnchorV2, prefix []goalSequenceAcceptedProofV2, earlier *goalSequenceFilePinV2) (bool, error) {
	if index < 1 || index > 2 || len(prefix) != index-1 || source.TaskID != r.Original.Sequence.Candidates[index-1].TaskID || (index == 2) != (earlier != nil) {
		return false, ErrTaskConflict
	}
	if !goalDeferredFresh(pin.record.Decision) || ctx.Err() != nil {
		return false, errors.Join(ErrTaskConflict, ctx.Err())
	}
	_, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest {
		return false, errors.Join(ErrTaskConflict, e)
	}
	check := func() error {
		base, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			return e
		}
		defer base.Close()
		if e = pin.verify(base, r); e != nil {
			return e
		}
		if earlier != nil {
			if e = earlier.verify(base); e != nil {
				return e
			}
		}
		for j := index; j <= 2; j++ {
			if e = goalSequenceClaimAbsentV2(base, r, j); e != nil {
				return e
			}
		}
		return nil
	}
	if e = check(); e != nil {
		return false, e
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return false, e
	}
	store, e := tasksqlite.Open(ctx, scope.databasePath(hash), true)
	if e != nil {
		return false, e
	}
	defer store.Close()
	parent, pa, e := store.Read(ctx, r.Original.Checkpoint.GoalTaskID)
	if e != nil || len(pa) != 0 || parent.WorkspaceHash != hash {
		return false, errors.Join(ErrTaskConflict, e)
	}
	gd, e := canonicaljson.Fingerprint("yifold.goal-continuation.goal.v1", parent)
	if e != nil || gd != r.GoalDigest {
		return false, errors.Join(ErrTaskConflict, e)
	}
	ready := false
	for i, c := range r.Original.Sequence.Candidates {
		t, as, e := store.Read(ctx, c.TaskID)
		if e != nil || len(as) != 0 || t.WorkspaceHash != hash {
			return false, errors.Join(ErrTaskConflict, e)
		}
		switch {
		case i < index-1:
			td, e := canonicaljson.Fingerprint("yifold.goal-sequence-continuation.accepted-task.v2", t)
			if e != nil || td != prefix[i].TaskDigest {
				return false, errors.Join(ErrTaskConflict, e)
			}
		case i == index-1:
			if t.WorkflowBinding == nil || !t.WorkflowBinding.Attached || t.WorkflowBinding.WorkflowID != string(source.WorkflowID) {
				return false, ErrTaskConflict
			}
			bd, e := canonicaljson.Fingerprint("yifold.goal-deferred-continuation.source-binding.v1", *t.WorkflowBinding)
			if e != nil || bd != source.BindingDigest {
				return false, errors.Join(ErrTaskConflict, e)
			}
			if t.State == task.Completed && t.Revision == source.ActiveRevision+1 && t.Completion != nil {
				ready = true
			} else if t.State != task.Active || t.Revision != source.ActiveRevision || t.Completion != nil {
				return false, ErrTaskConflict
			}
		default:
			if t.State != task.Active || t.Revision != c.Plan.TaskRevision || t.WorkflowBinding != nil || t.Completion != nil {
				return false, ErrTaskConflict
			}
		}
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd {
		return false, errors.Join(ErrTaskConflict, e)
	}
	if e = check(); e != nil {
		return false, e
	}
	return ready, ctx.Err()
}

// Only a confirmed exact first Worker Ask in this actual invocation authorizes
// waiting for that same B's later separate human acceptance, never an unknown.
func (service Service) goalSequenceConfirmedAskV2(ctx context.Context, scope TaskScope, r GoalSequenceContinuationReviewV2, index int, v TaskView, startErr error) (GoalSequenceSourceAnchorV2, error) {
	var zero GoalSequenceSourceAnchorV2
	var waiting *ports.WaitingApprovalError
	if !errors.As(startErr, &waiting) || waiting == nil || v.Workflow == nil || v.Workflow.PendingApproval == nil {
		return zero, errors.Join(ErrTaskConflict, startErr)
	}
	cold, e := service.GetTask(ctx, scope, r.Tail[index-1].TaskID)
	if e != nil || !reflect.DeepEqual(cold, v) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	f, e := service.goalDeferredSequenceSource(ctx, scope, hash, r.Original.Sequence.Candidates[index], r.Original.Checkpoint.SequenceDigest, false)
	if e != nil || !reflect.DeepEqual(f.task, cold) || waiting.RunID != f.worker || waiting.OperationID != cold.Workflow.PendingApproval.OperationID || waiting.Fingerprint != cold.Workflow.PendingApproval.Fingerprint ||
		waiting.RunID != cold.Workflow.PendingApproval.RunID || waiting.OperationID == "" || waiting.Fingerprint == "" {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return goalSequenceFirstAnchorV2(f, cold.Revision), nil
}

func (service Service) WatchGoalSequenceContinuationV2(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV2, digest string, opt GoalSequenceContinuationWatchOptionsV2) (TaskView, error) {
	if ctx == nil || !goalSequenceReviewValidV2(r) || !goalDeferredConfigAllowed(input.Config) {
		return TaskView{}, ErrTaskConflict
	}
	if ctx.Err() != nil {
		return TaskView{}, ctx.Err()
	}
	if opt.ReloadConfigPath != nil {
		chosen := *opt.ReloadConfigPath
		opt.ReloadConfigPath = &chosen
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return TaskView{}, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return TaskView{}, e
	}
	pin, e := goalSequenceReadGrantV2(base, r, digest)
	if e == nil {
		e = goalSequenceClaimAbsentV2(base, r, 1)
	}
	if e == nil {
		e = goalSequenceClaimAbsentV2(base, r, 2)
	}
	e = errors.Join(e, base.Close())
	if e != nil {
		return TaskView{}, e
	}
	remaining, e := goalDeferredWaitRemainingV1(pin.record.Decision, time.Now())
	if e != nil {
		return TaskView{}, e
	}
	waitCtx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	stop := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		return ErrTaskConflict
	}
	source := r.First
	var prefix []goalSequenceAcceptedProofV2
	var earlier *goalSequenceFilePinV2
	for index := 1; index <= 2; index++ {
		notified := false
		for {
			if waitCtx.Err() != nil {
				return TaskView{}, stop()
			}
			ready, e := service.goalSequenceWaitSampleV2(waitCtx, scope, r, pin, index, source, prefix, earlier)
			if waitCtx.Err() != nil {
				return TaskView{}, stop()
			}
			if e != nil {
				return TaskView{}, e
			}
			if ready {
				break
			}
			if !notified {
				notified = true
				if opt.OnWaiting != nil {
					opt.OnWaiting(source.TaskID)
				}
			}
			timer := time.NewTimer(goalDeferredWaitPollV1)
			select {
			case <-waitCtx.Done():
				timer.Stop()
				return TaskView{}, stop()
			case <-timer.C:
			}
		}
		proof, e := service.goalSequenceAcceptedProofV2(waitCtx, scope, r, index-1, source)
		if e != nil {
			return TaskView{}, e
		}
		prefix = append(prefix, proof)
		if e = goalDeferredWaitConfigV1(scope, opt.ReloadConfigPath, r.Tail[index-1].Admission.ConfigFingerprint); e != nil {
			return TaskView{}, e
		}
		if waitCtx.Err() != nil || !goalDeferredFresh(pin.record.Decision) {
			return TaskView{}, stop()
		}
		v, claim, startErr := service.startGoalSequenceStageV2(ctx, scope, r, pin, index, prefix, earlier, opt.OnEvent)
		// Only exact actual response plus cold confirmation leads to continued watch.
		confirmed, e := service.goalSequenceConfirmedAskV2(ctx, scope, r, index, v, startErr)
		if e != nil {
			return TaskView{}, e
		}
		if index == 2 {
			return v, startErr
		}
		if claim.Info == nil {
			return TaskView{}, ErrTaskConflict
		}
		earlier = &claim
		source = confirmed
	}
	return TaskView{}, ErrTaskConflict
}

// Read claims as their own immutable intended first-attempt facts only; never
// infer actual execution, liveness, successful completion or safe resume.
func (service Service) ReadGoalSequenceContinuationV2(ctx context.Context, input TaskScope, r GoalSequenceContinuationReviewV2, digest string) (GoalSequenceContinuationObservationV2, error) {
	var zero GoalSequenceContinuationObservationV2
	if ctx == nil || ctx.Err() != nil || !goalSequenceReviewValidV2(r) {
		return zero, ErrTaskConflict
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Tail[0].Admission.ConfigFingerprint {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	pin, e := goalSequenceReadGrantV2(base, r, digest)
	if e != nil {
		return zero, e
	}
	result := GoalSequenceContinuationObservationV2{Status: "grant_recorded", ReviewDigest: r.Digest, GrantDigest: digest, ExpiresAt: pin.record.Decision.ExpiresAt}
	var claims [2]*goalSequenceFilePinV2
	var firstPrefix []goalSequenceAcceptedProofV2
	for i, item := range r.Tail {
		row := GoalSequenceStageObservationV2{Ordinal: i + 2, TaskID: item.TaskID, CriterionID: item.CriterionID, Status: "not_claimed_at_read"}
		name := goalSequenceClaimNameV2(r, i+1)
		got, body, info, e := goalDeferredReceipt[goalSequenceStageClaimV2](base, name)
		if e == nil {
			if !goalSequenceStageClaimValidV2(r, pin, i+1, got) || (i == 1 && (len(firstPrefix) != 1 || !reflect.DeepEqual(got.Prefix[:1], firstPrefix))) {
				row.Status = "unconfirmed"
				result.Status = "unconfirmed"
			} else {
				if i == 0 {
					firstPrefix = got.Prefix
				}
				row.Status = "original_claim_recorded"
				row.StageDigest = got.StageDigest
				claims[i] = &goalSequenceFilePinV2{Name: name, Raw: body, Info: info}
				if result.Status != "unconfirmed" {
					result.Status = "claims_recorded"
				}
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			row.Status = "unconfirmed"
			result.Status = "unconfirmed"
		}
		result.Stages[i] = row
	}
	// Do not certify a later claim over a missing/unconfirmed earlier one.
	if result.Stages[1].Status == "original_claim_recorded" && result.Stages[0].Status != "original_claim_recorded" {
		result.Stages[1].Status = "unconfirmed"
		result.Stages[1].StageDigest = ""
		result.Status = "unconfirmed"
	}
	again, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer again.Close()
	if e = pin.verify(again, r); e != nil {
		return zero, e
	}
	for i, claim := range claims {
		if claim != nil {
			if e = claim.verify(again); e != nil {
				return zero, e
			}
		} else if result.Stages[i].Status == "not_claimed_at_read" {
			if e = goalSequenceClaimAbsentV2(again, r, i+1); e != nil {
				return zero, e
			}
		}
	}
	_, _, fresh, e := goalContinuationScopeV1(scope)
	if e != nil || fresh != sd || ctx.Err() != nil {
		return zero, errors.Join(ErrTaskConflict, e, ctx.Err())
	}
	return result, nil
}
