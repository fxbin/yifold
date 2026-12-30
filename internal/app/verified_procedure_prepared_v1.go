//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// A same-invocation private review witness, not a Task preparation, start
// permission, authenticated user consent or future recovery authority.
type verifiedProcedurePreparedSelectionV1 struct {
	self       *verifiedProcedurePreparedSelectionV1
	used       atomic.Bool
	scope      TaskScope
	source     AcceptedRunExperienceSelectionV1
	target     TaskID
	anchor     TaskPlanReviewAnchor
	criterion  string
	topic      *verifiedExperienceTopicSelectionV1
	reference  memory.VerifiedExperienceReferenceV1
	procedure  memory.VerifiedProcedureV1
	choice     verifiedExperienceChoiceReceiptV1
	original   task.Task
	definition WorkflowDefinitionRef
	lockPin    os.FileInfo
}

type verifiedProcedurePreparedMaterialV1 struct {
	Kind      string                     `json:"kind"`
	Boundary  string                     `json:"boundary"`
	Procedure memory.VerifiedProcedureV1 `json:"procedure"`
}
type verifiedProcedurePreparedReceiptV1 struct {
	Version               int         `json:"version"`
	ReviewOnly            bool        `json:"review_only"`
	TaskID                TaskID      `json:"task_id"`
	OriginalRevision      uint64      `json:"original_revision"`
	PreparedRevision      uint64      `json:"prepared_revision"`
	WorkflowID            workflow.ID `json:"workflow_id"`
	PreparedTaskDigest    string      `json:"prepared_task_digest"`
	PreparedBindingDigest string      `json:"prepared_binding_digest"`
	PlanDigest            string      `json:"plan_digest"`
	ReferenceDigest       string      `json:"reference_digest"`
	ProcedureDigest       string      `json:"procedure_digest"`
	ChoiceArtifactDigest  string      `json:"choice_artifact_digest"`
	MaterialSHA256        string      `json:"material_sha256"`
	MaterialBytes         int64       `json:"material_bytes"`
	Digest                string      `json:"digest"`
}

func readVerifiedProcedureChoiceArtifactV1(scope TaskScope, workspaceHash string, choice verifiedExperienceChoiceReceiptV1, reviewed memory.VerifiedExperienceReferenceV1) bool {
	_, ok := readVerifiedProcedureChoiceArtifactPinV1(scope, workspaceHash, choice, reviewed)
	return ok
}

func readVerifiedProcedureChoiceArtifactPinV1(scope TaskScope, workspaceHash string, choice verifiedExperienceChoiceReceiptV1, reviewed memory.VerifiedExperienceReferenceV1) (os.FileInfo, bool) {
	ref := choice.Artifact
	if !choice.ReviewOnly || choice.ReferenceDigest != reviewed.Digest || ref.MediaType != "application/json" || ref.TruncatedPreview != "" || ref.Bytes <= 0 || ref.Bytes > verifiedExperienceChoiceMaxV1 {
		return nil, false
	}
	root := manifestArtifactRoot(scope.StateDir, workspaceHash)
	path, e := experienceWorkflowRefPathV1(root, ref.SHA256)
	if e != nil {
		return nil, false
	}
	pin, e := experienceArtifactFileV1(path)
	if e != nil || pin.Size() != ref.Bytes {
		return nil, false
	}
	store := artifact.Store{Root: root}
	raw, e := store.OpenBounded(ref, verifiedExperienceChoiceMaxV1)
	if e != nil || int64(len(raw)) != ref.Bytes {
		return nil, false
	}
	var material verifiedExperienceChoiceMaterialV1
	if json.Unmarshal(raw, &material) != nil || material.Version != 1 || material.Kind != "verified_experience_reference" || material.Boundary != "historical evidence only; revalidate current task; no authority or acceptance" || !reflect.DeepEqual(material.Reference, reviewed) {
		return nil, false
	}
	expected, e := contract.EncodeRedactedJSON(material)
	if e != nil || !bytes.Equal(expected, raw) {
		return nil, false
	}
	after, e := experienceArtifactFileV1(path)
	return pin, e == nil && sameExperienceFileV1(pin, after)
}

// Capture the real unbound Task, exact reviewed procedure and B196 artifact
// before the host separately makes the existing ordinary Prepare CAS.
func (service Service) newVerifiedProcedurePreparedSelectionV1(ctx context.Context, scope TaskScope, source AcceptedRunExperienceSelectionV1, target TaskID, anchor TaskPlanReviewAnchor, criterion string, topic *verifiedExperienceTopicSelectionV1, reference memory.VerifiedExperienceReferenceV1, procedure memory.VerifiedProcedureV1, expectedProcedure string, choice verifiedExperienceChoiceReceiptV1) (*verifiedProcedurePreparedSelectionV1, error) {
	fail := func() (*verifiedProcedurePreparedSelectionV1, error) { return nil, ErrRunExperiencePreviewV1 }
	if ctx == nil || ctx.Err() != nil || procedure.Validate() != nil || expectedProcedure != procedure.Digest || procedure.ReferenceDigest != reference.Digest {
		return fail()
	}
	if topic != nil {
		v := *topic
		topic = &v
	}
	actual, e := service.reviewVerifiedExperienceProcedureV1(ctx, scope, source, target, anchor, criterion, topic, reference, reference.Digest, procedure.Kind)
	if e != nil || !reflect.DeepEqual(actual, procedure) {
		return fail()
	}
	// Deep-copy the approved public metadata. The original Task is read from
	// native cold storage, never furnished by an external selection.
	raw, e := canonicaljson.Marshal(reference)
	if e != nil {
		return fail()
	}
	reference, e = memory.DecodeVerifiedExperienceReferenceV1(raw)
	if e != nil {
		return fail()
	}
	raw, e = canonicaljson.Marshal(procedure)
	if e != nil {
		return fail()
	}
	procedure, e = memory.DecodeVerifiedProcedureV1(raw)
	if e != nil {
		return fail()
	}
	observed, e := observeGoalDAGScopeV1(scope)
	if e != nil {
		return fail()
	}
	original, digest, e := service.goalDAGUnboundTaskV1(ctx, observed, target, anchor.TaskRevision)
	if e != nil || digest != reference.Target.TaskDigest || original.SchemaVersion != task.SchemaVersion {
		return fail()
	}
	ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(scope.StateDir, observed.hash), observed.hash, taskPlanDefinitionID(target))
	if e != nil || ref.Validate() != nil || ref.Revision != anchor.DefinitionRevision || ref.Artifact.SHA256 != reference.Target.DefinitionDigest {
		return fail()
	}
	if !readVerifiedProcedureChoiceArtifactV1(scope, observed.hash, choice, reference) {
		return fail()
	}
	lockPin, e := os.Lstat(workspaceLockPath(scope.StateDir, observed.hash))
	if e != nil {
		return fail()
	}
	c := &verifiedProcedurePreparedSelectionV1{scope: scope, source: source, target: target, anchor: anchor, criterion: criterion, topic: topic, reference: reference, procedure: procedure, choice: choice, original: original.Task, definition: ref, lockPin: lockPin}
	c.self = c
	return c, nil
}

// Rebind the original target reference to exactly one real ordinary prepared
// revision. No new Task/Workflow mutation or artifact write is performed here.
func (service Service) reviewVerifiedProcedurePreparedV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1) (out verifiedProcedurePreparedReceiptV1, material string, err error) {
	var zero verifiedProcedurePreparedReceiptV1
	stage := 1
	fail := func() (verifiedProcedurePreparedReceiptV1, string, error) {
		return zero, "", fmt.Errorf("%w: prepared stage %d", ErrRunExperiencePreviewV1, stage)
	}
	if c == nil || c.self != c || !c.used.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil {
		return fail()
	}
	stage = 2
	scope := c.scope
	observed, e := observeGoalDAGScopeV1(scope)
	if e != nil || observed.configFingerprint != c.reference.Target.ConfigDigest {
		return fail()
	}
	hash, state := observed.hash, scope.StateDir
	stage = 3
	lp := workspaceLockPath(state, hash)
	held, e := lock.AcquireExistingPinned(lp, c.lockPin)
	if e != nil {
		return fail()
	}
	defer func() {
		if releaseErr := held.Release(); releaseErr != nil {
			out, material = zero, ""
			err = errors.Join(err, ErrRunExperiencePreviewV1, releaseErr)
		}
	}()
	return service.readVerifiedProcedurePreparedHeldV1(ctx, c, held, nil, nil)
}

// Re-observe the same actual cold source under the live original lease.
// An exact committed selection is accepted solely for this post-CAS readback;
// it is never an alternate input to the legacy review or a cold start permit.
func (service Service) readVerifiedProcedurePreparedHeldV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, held *lock.Lock, committed *task.Task, capture **verifiedProcedureSourcePinsV1) (verifiedProcedurePreparedReceiptV1, string, error) {
	return service.readVerifiedProcedurePreparedHeldWithSelectedV1(ctx, c, held, committed, capture, nil)
}
func (service Service) readVerifiedProcedurePreparedHeldWithSelectedV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, held *lock.Lock, committed *task.Task, capture **verifiedProcedureSourcePinsV1, selected *verifiedProcedureSelectedSourceV1) (verifiedProcedurePreparedReceiptV1, string, error) {
	var zero verifiedProcedurePreparedReceiptV1
	stage := 2
	fail := func() (verifiedProcedurePreparedReceiptV1, string, error) {
		return zero, "", fmt.Errorf("%w: prepared stage %d", ErrRunExperiencePreviewV1, stage)
	}
	if c == nil || c.self != c || !c.used.Load() || ctx == nil || ctx.Err() != nil {
		return fail()
	}
	if selected != nil && (capture != nil || committed == nil || selected.selection != c || selected.held != held || !reflect.DeepEqual(*committed, selected.actual)) {
		return fail()
	}
	scope := c.scope
	observed, e := observeGoalDAGScopeV1(scope)
	if e != nil || observed.configFingerprint != c.reference.Target.ConfigDigest {
		return fail()
	}
	hash, state := observed.hash, scope.StateDir
	stage = 3
	lp := workspaceLockPath(state, hash)
	if held.RequireExistingPinned(lp, c.lockPin) != nil {
		return fail()
	}
	stage = 4
	tpath, wpath := scope.databasePath(hash), workflowDBPath(state, hash)
	tpin, e := experienceColdFileV1(tpath)
	if e != nil {
		return fail()
	}
	stage = 41
	wpin, e := experienceColdFileV1(wpath)
	if e != nil {
		return fail()
	}
	stage = 5
	row, assignments, e := tasksqlite.ReadColdTask(ctx, tpath, c.target)
	if e != nil || len(assignments) != 0 || row.WorkflowBinding == nil {
		return fail()
	}
	actualRow := row
	if committed != nil {
		if !reflect.DeepEqual(actualRow, *committed) || actualRow.SchemaVersion != task.VerifiedProcedureAssistSchemaVersionV1 || actualRow.ValidateSchema() != nil || actualRow.WorkflowBinding.VerifiedProcedureAssist == nil {
			return fail()
		}
		i := actualRow.WorkflowBinding.VerifiedProcedureAssist
		binding := *row.WorkflowBinding
		binding.PlanMode = ""
		binding.VerifiedProcedureAssist = nil
		row.WorkflowBinding = &binding
		row.SchemaVersion = task.SchemaVersion
		row.Revision = i.Receipt.PreparedRevision
		row.UpdatedAt = i.PreparedUpdatedAt
	}
	if row.Revision != c.original.Revision+1 || row.UpdatedAt.Before(c.original.UpdatedAt) || row.SchemaVersion != task.SchemaVersion {
		return fail()
	}

	// All original fields except the one authorized preparation transition
	// must remain identical. Bind the exact previously captured original time.
	stage = 6
	old := row
	old.WorkflowBinding = nil
	old.Revision = c.original.Revision
	old.UpdatedAt = c.original.UpdatedAt
	if !reflect.DeepEqual(old, c.original) {
		return fail()
	}
	originalDigest, e := canonicaljson.Fingerprint("yifold.goal-dag.task.v1", old)
	if e != nil || originalDigest != c.reference.Target.TaskDigest {
		return fail()
	}
	stage = 7
	ref, e := workflowsqlite.ReadColdDefinition(ctx, wpath, hash, taskPlanDefinitionID(c.target))
	if e != nil || ref != c.definition {
		return fail()
	}
	stage = 8
	var targetPath string
	var targetPin os.FileInfo
	if capture != nil {
		targetPath, e = experienceWorkflowRefPathV1(manifestArtifactRoot(state, hash), ref.Artifact.SHA256)
		if e != nil {
			return fail()
		}
		targetPin, e = experienceArtifactFileV1(targetPath)
		if e != nil || targetPin.Size() != ref.Artifact.Bytes || !experienceArtifactHashV1(targetPath, targetPin) {
			return fail()
		}
	}
	definition, e := readWorkflowDefinitionArtifact(state, hash, ref)
	if e != nil || definition.MaxModelRequests == 0 || definition.IssueSourceDigest != "" || definition.ProjectedBaseline != nil || definition.PlanMode != "" || validateReviewedTaskExecutionDefinition(old, definition) != nil {
		return fail()
	}
	stage = 9
	expected := task.WorkflowBinding{DefinitionID: string(ref.ID), DefinitionRevision: ref.Revision, DefinitionArtifact: ref.Artifact, ConfigFingerprint: scope.Config.Fingerprint(), AuthorizedRevision: c.anchor.TaskRevision, ReviewedPlanDigest: c.anchor.Digest, MaxModelRequests: definition.MaxModelRequests}
	expected.WorkflowID = limitedReviewedWorkflowID(expected)
	if !reflect.DeepEqual(*row.WorkflowBinding, expected) || !verifiedProcedureWorkflowObservationV1(ctx, scope, hash, workflow.ID(expected.WorkflowID), wpin, c, held, selected) {
		return fail()
	}
	stage = 10
	if _, e = compareSavedTaskPlan(ctx, scope, TaskView{Task: old}, c.anchor, definition, ref); e != nil {
		return fail()
	}
	// B194's ordinary unbound target check intentionally rejects prepared
	// rows. Independently recheck its source, active candidate and topic, and
	// reconstruct its exact target metadata only via the verified transition.
	stage = 11
	f, e := readAcceptedRunCriterionWithSelectedColdV1(ctx, scope, c.source, selected)
	if e != nil || f.evidence != c.reference.Accepted {
		return fail()
	}
	stage = 12
	candidate, mp, e := experienceCandidateV1(ctx, state, hash, f.run, f.events)
	if e != nil {
		return fail()
	}
	stage = 13
	attempts, e := experienceAttemptsV1(f.events)
	if e != nil {
		return fail()
	}
	stage = 14
	x, e := memory.NewRunExperienceV1(f.scope, f.source, candidate, &f.evidence, attempts)
	if e != nil {
		return fail()
	}
	stage = 15
	topic, e := readVerifiedExperienceTopicV1(ctx, c.topic, x)
	if e != nil {
		return fail()
	}
	stage = 16
	rebuilt, e := memory.NewVerifiedExperienceReferenceV1(x, candidate, f.evidence, c.reference.Target, topic, time.Now().UTC())
	if e != nil || !c.reference.MatchesCurrentV1(rebuilt, time.Now().UTC()) {
		return fail()
	}
	stage = 17
	evidence, e := readVerifiedProcedureEvidenceWithSelectedV1(ctx, scope, c.source, rebuilt, selected)
	if e != nil || !c.procedure.MatchesCurrentV1(rebuilt, evidence, time.Now().UTC()) {
		return fail()
	}
	stage = 18
	choicePin, choiceOK := readVerifiedProcedureChoiceArtifactPinV1(scope, hash, c.choice, rebuilt)
	if !choiceOK {
		return fail()
	}
	stage = 19
	preparedDigest, e := canonicaljson.Fingerprint("yifold.verified-procedure.prepared-task.v1", row)
	if e != nil {
		return fail()
	}
	bindingDigest, e := canonicaljson.Fingerprint("yifold.verified-procedure.prepared-binding.v1", *row.WorkflowBinding)
	if e != nil {
		return fail()
	}
	stage = 20
	material := verifiedProcedurePreparedMaterialV1{Kind: "verified_procedure_reference", Boundary: "Historical verified checklist only; revalidate current target; no authority or acceptance.", Procedure: c.procedure}
	raw, e := canonicaljson.Marshal(material)
	if e != nil || len(raw) == 0 || len(raw) > verifiedExperienceChoiceMaxV1 || !bytes.Equal(raw, contract.Redact(raw)) {
		return fail()
	}
	// Reobserve topic, exact current prepared row, pinned source/artifacts and
	// the absence of this specific Workflow (other history remains intact).
	stage = 21
	freshTopic, e := readVerifiedExperienceTopicV1(ctx, c.topic, x)
	if e != nil || !reflect.DeepEqual(topic, freshTopic) || !f.unchanged(ctx, scope) || !experienceFileUnchangedV1(memoryDBPath(state, hash), mp) || !experienceFileUnchangedV1(tpath, tpin) || !experienceFileUnchangedV1(wpath, wpin) || held.RequireExistingPinned(lp, c.lockPin) != nil || !verifiedProcedureWorkflowObservationV1(ctx, scope, hash, workflow.ID(expected.WorkflowID), wpin, c, held, selected) || !candidate.ExpiresAt.After(time.Now().UTC()) || (topic != nil && !topic.ExpiresAt.After(time.Now().UTC())) {
		return fail()
	}
	stage = 22
	latest, aa, e := tasksqlite.ReadColdTask(ctx, tpath, c.target)
	if e != nil || len(aa) != 0 || !reflect.DeepEqual(latest, actualRow) || !readVerifiedProcedureChoiceArtifactV1(scope, hash, c.choice, rebuilt) {
		return fail()
	}
	stage = 23
	receipt := verifiedProcedurePreparedReceiptV1{Version: 1, ReviewOnly: true, TaskID: c.target, OriginalRevision: old.Revision, PreparedRevision: row.Revision, WorkflowID: workflow.ID(expected.WorkflowID), PreparedTaskDigest: preparedDigest, PreparedBindingDigest: bindingDigest, PlanDigest: expected.ReviewedPlanDigest, ReferenceDigest: rebuilt.Digest, ProcedureDigest: c.procedure.Digest, ChoiceArtifactDigest: c.choice.Artifact.SHA256, MaterialSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), MaterialBytes: int64(len(raw))}
	receipt.Digest, e = canonicaljson.Fingerprint("yifold.verified-procedure.prepared-review.v1", receipt)
	if e != nil {
		return fail()
	}
	if capture != nil {
		if committed != nil || *capture != nil || targetPin == nil || choicePin == nil {
			return fail()
		}
		chosenPath, e := experienceWorkflowRefPathV1(manifestArtifactRoot(state, hash), c.choice.Artifact.SHA256)
		if e != nil {
			return fail()
		}
		pins, e := service.captureVerifiedProcedureSourcePinsV1(ctx, c, observed, held, f, mp, targetPath, targetPin, chosenPath, choicePin)
		if e != nil {
			return fail()
		}
		*capture = pins
	}
	return receipt, string(raw), nil
}
