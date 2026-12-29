// [INPUT]: 原 schema9 prepared Task、同次领取的 B131 live witness、原保存定义及预分配 Worker 坐标。
// [OUTPUT]: 唯一 schema12 创建负载与精确匹配核验；不写 Workflow 或运行。
// [POS]: 仅私有挂接前纯核验。调用方须另持原作用域锁核对实时父/子凭据并消耗派发许可。
package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

// The next private launch token chooses these coordinates once. Neither
// this matcher nor a historical marker may allocate or substitute them.
type goalDAGFirstWorkerCoordinatesV1 struct {
	RunID           domain.RunID
	CreationEventID string
	SessionID       string
}

var goalDAGFirstRunIDV1 = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalDAGFirstCreationIDV1 = regexp.MustCompile(`^evt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalDAGFirstSessionIDV1 = regexp.MustCompile(`^session_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func (c goalDAGFirstWorkerCoordinatesV1) valid() bool {
	return goalDAGFirstRunIDV1.MatchString(string(c.RunID)) && goalDAGFirstCreationIDV1.MatchString(c.CreationEventID) && goalDAGFirstSessionIDV1.MatchString(c.SessionID)
}

// Check all the frozen parent, claim, child and prepared identities, not merely
// the apparent phase or a caller-supplied serialized binding. The actual
// locks, original receipt file pins and one-use dispatch transition are owned
// by the future private launch entry, not inferred by this pure helper.
func goalDAGPreparedWitnessMatchesV1(current task.Task, w *goalDAGLiveWitnessV1) bool {
	if w == nil || w.self != w || w.phase.Load() != goalDAGLivePreparedV1 ||
		current.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || current.ValidateSchema() != nil ||
		current.WorkflowBinding == nil || current.WorkflowBinding.GoalDAGClaim == nil || current.WorkflowBinding.Attached ||
		!w.grant.active(time.Now().UTC()) {
		return false
	}
	b := current.WorkflowBinding
	d := b.GoalDAGClaim
	preparedDigest, e := canonicaljson.Fingerprint("yifold.goal-dag.prepared-task.v1", current)
	bindingDigest, be := canonicaljson.Fingerprint("yifold.goal-dag.claim-binding.v1", b)
	if e != nil || be != nil || preparedDigest != w.preparedTaskDigest || bindingDigest != w.preparedBindingDigest ||
		w.preparedRevision != current.Revision || w.preparedWorkflowID != b.WorkflowID {
		return false
	}
	c, g := w.record, w.grant
	claimRaw, ce := canonicaljson.Marshal(c)
	grantRaw, ge := canonicaljson.Marshal(g)
	claimUnsigned, grantUnsigned := c, g
	claimUnsigned.ClaimDigest, grantUnsigned.GrantDigest = "", ""
	claimDigest, cde := canonicaljson.Fingerprint("yifold.goal-dag.claim.v1", claimUnsigned)
	grantDigest, gde := canonicaljson.Fingerprint("yifold.goal-dag.grant.v1", grantUnsigned)
	grantName, _ := goalDeferredNamesForGoalV1(d.GoalID, d.GoalRevision)
	if ce != nil || ge != nil || cde != nil || gde != nil || c.Kind != "goal_dag_claim_v1" || g.Kind != "goal_dag_grant_v1" ||
		claimDigest != c.ClaimDigest || grantDigest != g.GrantDigest ||
		!bytes.Equal(claimRaw, w.claimPin.Raw) || !bytes.Equal(grantRaw, w.grantPin.Raw) ||
		len(claimRaw) > goalContinuationReceiptLimit || len(grantRaw) > goalContinuationReceiptLimit {
		return false
	}
	return w.baseInfo != nil && w.baseInfo.IsDir() && w.claimPin.Info != nil && w.grantPin.Info != nil &&
		w.claimPin.Info.Mode().IsRegular() && w.claimPin.Info.Mode().Perm() == 0600 &&
		w.grantPin.Info.Mode().IsRegular() && w.grantPin.Info.Mode().Perm() == 0600 &&
		w.grantPin.Name == grantName && w.claimPin.Name == goalContinuationClaimNameForCriterionV1(d.GoalID, d.GoalRevision, d.GoalCriterionID) &&
		g.GoalID == d.GoalID && g.GoalRevision == d.GoalRevision && g.ParentScopeDigest == d.ParentScopeDigest &&
		g.ParentTaskDigest == d.ParentTaskDigest && g.AcceptanceDigest == d.ParentAcceptanceDigest &&
		g.Decision.GraphDigest == d.GraphDigest && g.GrantDigest == d.GrantDigest &&
		c.GraphDigest == d.GraphDigest && c.GrantDigest == d.GrantDigest && c.NodeDigest == d.NodeDigest && c.ClaimDigest == d.ClaimDigest &&
		c.TaskID == d.ChildTaskID && c.GoalCriterionID == d.GoalCriterionID && c.ChildCriterionID == d.ChildCriterionID &&
		c.TaskDigest == d.ChildTaskDigest && c.PlanDigest == d.PlanDigest && c.PhysicalScopeDigest == d.ChildPhysicalScopeDigest &&
		c.MaxModelRequests == d.MaxModelRequests && d.MaxModelRequests <= g.TotalMaxModelRequests &&
		len(c.Prerequisites) == 0 && g.active(c.ClaimedAt) && !current.UpdatedAt.Before(c.ClaimedAt) &&
		w.parent.physical == d.ParentScopeDigest && w.child.physical == d.ChildPhysicalScopeDigest &&
		w.child.hash == d.ChildWorkspaceHash && w.child.stateHash == d.ChildStateScopeHash && w.child.configFingerprint == d.ConfigFingerprint &&
		w.criterion.ID == d.GoalCriterionID && w.criterion.Required
}

// Validate exact content-addressed definition bytes and derive the actual
// Worker configuration in the same way as the existing workflow executor.
func goalDAGPreparedDefinitionV1(current task.Task, definitionJSON []byte, cfg config.Config) (WorkflowDefinition, string, error) {
	var zero WorkflowDefinition
	b := current.WorkflowBinding
	if b == nil || b.GoalDAGClaim == nil || cfg.Fingerprint() != b.ConfigFingerprint ||
		len(definitionJSON) == 0 || len(definitionJSON) > workflow.MaxDefinitionArtifactBytes {
		return zero, "", ErrTaskConflict
	}
	ref := taskWorkflowDefinitionRef(*b)
	if ref.Validate() != nil || int64(len(definitionJSON)) != ref.Artifact.Bytes ||
		fmt.Sprintf("sha256:%x", sha256.Sum256(definitionJSON)) != ref.Artifact.SHA256 ||
		ref.Artifact.TruncatedPreview != "" {
		return zero, "", ErrTaskConflict
	}
	var def WorkflowDefinition
	canonical, err := canonicaljson.Marshal(json.RawMessage(definitionJSON))
	if err != nil || json.Unmarshal(canonical, &def) != nil {
		return zero, "", ErrTaskConflict
	}
	typed, err := canonicaljson.Marshal(def)
	if err != nil || !bytes.Equal(canonical, typed) || def.Validate() != nil || def.ID != ref.ID ||
		def.Revision != ref.Revision || def.WorkspaceHash != current.WorkspaceHash || def.MaxModelRequests != b.MaxModelRequests ||
		def.PlanMode != "" || def.ParallelBudgets != nil || def.ProjectedBaseline != nil || def.IssueSourceDigest != "" ||
		validateReviewedTaskExecutionDefinition(current, def) != nil || len(def.Nodes) != 4 ||
		cfg.Tools.DelegateAsync || validateHookConfiguration(cfg) != nil || validateWorkflowRuntime(def, cfg) != nil {
		return zero, "", ErrTaskConflict
	}
	original := current
	original.SchemaVersion = task.SchemaVersion
	original.WorkflowBinding = nil
	original.Revision = b.GoalDAGClaim.ChildTaskRevision
	original.UpdatedAt = b.GoalDAGClaim.ChildUpdatedAt
	originalDigest, err := task.GoalDAGChildTaskDigestV1(original)
	reviewed, re := reviewedTaskPlan(original, original.Revision, def)
	if err != nil || re != nil || originalDigest != b.GoalDAGClaim.ChildTaskDigest || reviewed.Digest != b.ReviewedPlanDigest {
		return zero, "", errors.Join(ErrTaskConflict, err, re)
	}
	worker, err := workflowConfiguredNode(cfg, &def, def.Nodes[0])
	if err != nil || !validResidentDigest(worker.Fingerprint()) {
		return zero, "", errors.Join(ErrTaskConflict, err)
	}
	return def, worker.Fingerprint(), nil
}

// Build the exact prepared creation payload with preallocated first-run
// identity. This is in-memory only; it does not allocate an ID or append an event.
func goalDAGPreparedWorkflowPayloadV1(current task.Task, definitionJSON []byte, cfg config.Config, witness *goalDAGLiveWitnessV1, coords goalDAGFirstWorkerCoordinatesV1) (workflow.RunCreatedPayload, error) {
	var zero workflow.RunCreatedPayload
	if !coords.valid() || !goalDAGPreparedWitnessMatchesV1(current, witness) {
		return zero, ErrTaskConflict
	}
	def, workerFP, err := goalDAGPreparedDefinitionV1(current, definitionJSON, cfg)
	if err != nil {
		return zero, err
	}
	b := current.WorkflowBinding
	d := b.GoalDAGClaim
	ref := taskWorkflowDefinitionRef(*b)
	steps := workflowStepSpecs(def)
	intent := &workflow.GoalDAGClaimIntentV1{
		Version: 1, GoalID: string(d.GoalID), GoalRevision: d.GoalRevision, ParentScopeDigest: d.ParentScopeDigest,
		GraphDigest: d.GraphDigest, GrantDigest: d.GrantDigest, NodeDigest: d.NodeDigest, ClaimDigest: d.ClaimDigest,
		GoalCriterionID: d.GoalCriterionID, ChildCriterionID: d.ChildCriterionID, ChildTaskID: string(d.ChildTaskID),
		ChildTaskRevision: d.ChildTaskRevision, PreparedRevision: current.Revision,
		PreparedTaskDigest: witness.preparedTaskDigest, BindingDigest: witness.preparedBindingDigest,
		ChildPhysicalScopeDigest: d.ChildPhysicalScopeDigest, ReviewedPlanDigest: d.PlanDigest, MaxModelRequests: d.MaxModelRequests,
		WorkerRunID: string(coords.RunID), WorkerCreationEventID: coords.CreationEventID, WorkerConfigFingerprint: workerFP,
	}
	return workflow.RunCreatedPayload{Steps: steps, PlanSHA256: workflow.GoalDAGClaimPlanSHA256V1(steps, ref.Artifact.SHA256, cfg.Fingerprint()),
		ConfigFingerprint: cfg.Fingerprint(), AuthorizationSource: workflow.TaskWorkflowAuthorization,
		Definition: &ref, SessionID: coords.SessionID, TaskID: string(current.ID), GoalDAGClaimIntent: intent}, nil
}

// Validate an exact schema12 creation against the original local prepared row,
// live witness and preallocated coordinates. The caller must still recheck
// original durable pins and acquire the separate one-use launch transition.
func validateGoalDAGPreparedWorkflowCreationV1(current task.Task, created workflow.Event, definitionJSON []byte, cfg config.Config, witness *goalDAGLiveWitnessV1, coords goalDAGFirstWorkerCoordinatesV1) error {
	want, err := goalDAGPreparedWorkflowPayloadV1(current, definitionJSON, cfg, witness, coords)
	if err != nil {
		return err
	}
	if created.SchemaVersion != workflow.GoalDAGClaimIntentEventSchemaV1 || created.Type != workflow.EventRunCreated ||
		created.Seq != 1 || created.PrevHash != workflow.GenesisHash ||
		created.WorkflowID != workflow.ID(current.WorkflowBinding.WorkflowID) || created.WorkspaceHash != current.WorkspaceHash ||
		created.OccurredAt.IsZero() || created.OccurredAt.Location() != time.UTC || created.OccurredAt.Before(current.UpdatedAt) ||
		!witness.grant.active(created.OccurredAt) || created.OccurredAt.After(time.Now().UTC()) ||
		workflow.ValidateGoalDAGClaimDefinitionV1(created, definitionJSON) != nil {
		return ErrTaskConflict
	}
	snapshot, err := workflow.Project([]workflow.Event{created})
	if err != nil || snapshot == nil || snapshot.LastSeq != 1 || snapshot.TaskID != string(current.ID) ||
		snapshot.GoalDAGClaimIntent == nil || *snapshot.GoalDAGClaimIntent != *want.GoalDAGClaimIntent {
		return errors.Join(ErrTaskConflict, err)
	}
	raw, err := canonicaljson.Marshal(want)
	if err != nil {
		return errors.Join(ErrTaskConflict, err)
	}
	got, err := canonicaljson.Marshal(json.RawMessage(created.Payload))
	if err != nil || !bytes.Equal(got, raw) {
		return errors.Join(ErrTaskConflict, err)
	}
	return nil
}
