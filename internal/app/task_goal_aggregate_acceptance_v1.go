// Dedicated ordinary Goal aggregation. No parent Run or child acceptance is
// manufactured; only a separate explicit decision may commit the parent row.
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

const GoalAggregateMaxChildrenV1 = task.GoalAggregateMaxChildrenV1
const GoalAggregateAcceptedSchemaVersionV1 = task.GoalAggregateAcceptedSchemaVersionV1

const GoalAggregateReviewMaxBytesV1 = task.GoalAggregateReceiptMaxBytesV1 - 4096

var ErrGoalAggregateDedicatedRead = fmt.Errorf("%w: use dedicated goal aggregate acceptance read; no ordinary parent Run exists", ErrTaskTransition)

type GoalAggregateAcceptanceReviewV1 struct {
	Version                     int                            `json:"version"`
	ReviewOnly                  bool                           `json:"review_only"`
	ScopeDigest                 string                         `json:"scope_digest"`
	WorkspaceHash               string                         `json:"workspace_hash"`
	ConfigFingerprint           string                         `json:"config_fingerprint"`
	ParentTaskID                TaskID                         `json:"parent_task_id"`
	ParentTaskRevision          uint64                         `json:"parent_task_revision"`
	ParentTaskDigest            string                         `json:"parent_task_digest"`
	ParentAcceptanceDigest      string                         `json:"parent_acceptance_digest"`
	FinalHandoff                GoalHandoff                    `json:"final_handoff"`
	PriorLineages               []GoalHandoff                  `json:"prior_lineages"`
	Children                    []GoalAggregateChildEvidenceV1 `json:"children"`
	IntegrationTaskID           TaskID                         `json:"integration_task_id"`
	IntegrationTaskRevision     uint64                         `json:"integration_task_revision"`
	CurrentWorkspaceObservation string                         `json:"current_workspace_observation"`
	IntegrationProgramProof     GoalAggregateProgramProofV1    `json:"integration_program_proof"`
	Digest                      string                         `json:"digest"`
}
type GoalAggregateAcceptanceDecisionV1 struct {
	ReviewDigest  string    `json:"review_digest"`
	AcceptedAt    time.Time `json:"accepted_at"`
	Reason        string    `json:"reason"`
	AllowComplete bool      `json:"allow_complete"`
}
type GoalAggregateAcceptanceReceiptV1 struct {
	Version        int                               `json:"version"`
	Review         GoalAggregateAcceptanceReviewV1   `json:"review"`
	Decision       GoalAggregateAcceptanceDecisionV1 `json:"decision"`
	DecisionDigest string                            `json:"decision_digest"`
}

func goalAggregateReviewDigestV1(review GoalAggregateAcceptanceReviewV1) (string, error) {
	review.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-aggregate.review.v1", review)
}

func goalAggregateDecisionDigestV1(review GoalAggregateAcceptanceReviewV1, decision GoalAggregateAcceptanceDecisionV1) (string, error) {
	actual, e := goalAggregateReviewDigestV1(review)
	if e != nil || actual != review.Digest || decision.ReviewDigest != actual || !decision.AllowComplete ||
		decision.AcceptedAt.IsZero() || decision.AcceptedAt.Location() != time.UTC || !taskPlannerTextAllowed(decision.Reason) || strings.TrimSpace(decision.Reason) != decision.Reason || len(decision.Reason) > 1024 {
		return "", ErrTaskConflict
	}
	for _, c := range review.Children {
		if !decision.AcceptedAt.After(c.AcceptedAt) {
			return "", ErrTaskConflict
		}
	}
	return canonicaljson.Fingerprint("yifold.goal-aggregate.decision.v1", decision)
}

func goalAggregateRawLineagesV1(r GoalAggregateAcceptanceReviewV1) ([]byte, [][]byte, error) {
	final, e := canonicaljson.Marshal(r.FinalHandoff)
	if e != nil {
		return nil, nil, e
	}
	if len(r.PriorLineages) >= task.GoalAggregateMaxChildrenV1 {
		return nil, nil, ErrTaskConflict
	}
	prior := make([][]byte, 0, len(r.PriorLineages))
	for _, h := range r.PriorLineages {
		raw, e := canonicaljson.Marshal(h)
		if e != nil {
			return nil, nil, e
		}
		prior = append(prior, raw)
	}
	return final, prior, nil
}

// ReviewGoalAggregateAcceptanceV1 validates only actual accepted children and
// current independently checked integration work. It performs no writes.
func (service Service) ReviewGoalAggregateAcceptanceV1(ctx context.Context, input TaskScope, final []byte, lineage [][]byte, integration TaskID) (GoalAggregateAcceptanceReviewV1, error) {
	var zero GoalAggregateAcceptanceReviewV1
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	scope, control, physical, e := goalContinuationScopeV1(input)
	if e != nil || !goalDeferredConfigAllowed(scope.Config) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	read := func() (GoalAggregateAcceptanceReviewV1, error) {
		scan, e := service.scanGoalHandoff(ctx, scope, final)
		if e != nil {
			return zero, e
		}
		if scan.preview.Status != goalNextListAccepted || scan.preview.AcceptedPrefix != scan.preview.Total || scan.preview.Total == 0 || scan.preview.Total > task.GoalAggregateMaxChildrenV1 {
			return zero, ErrTaskUnverified
		}
		parent, e := service.GetTask(ctx, scope, scan.preview.GoalTaskID)
		if e != nil || len(parent.Assignments) != 0 || task.ValidateGoalAggregateParentV1(parent.Task) != nil {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		db, e := tasksqlite.Open(ctx, scope.databasePath(hash), true)
		if e != nil {
			return zero, e
		}
		defer db.Close()
		if e = db.ValidateGoalAggregateParentReferencesV1(ctx, hash, parent.ID); e != nil {
			return zero, e
		}
		latest, e := packGoalHandoff(scan)
		if e != nil {
			return zero, e
		}
		latestRaw, e := canonicaljson.Marshal(latest)
		if e != nil {
			return zero, e
		}
		review, e := service.goalAggregateEvidenceV1(ctx, scope, hash, physical, parent.Task, latestRaw, lineage, integration, scope.Config.Fingerprint(), true)
		if e != nil {
			return zero, e
		}
		current, _, e := db.Read(ctx, parent.ID)
		if e != nil || !reflect.DeepEqual(current, parent.Task) {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		currentPhysical, e := goalContinuationPhysicalScopeV1(control)
		if e != nil || currentPhysical != physical {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		if _, _, live, e := goalContinuationScopeV1(input); e != nil || live != physical {
			return zero, errors.Join(ErrTaskConflict, e)
		}
		return review, ctx.Err()
	}
	first, e := read()
	if e != nil {
		return zero, e
	}
	second, e := read()
	if e != nil || !reflect.DeepEqual(first, second) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return second, nil
}

// ConfirmGoalAggregateAcceptanceV1 rechecks all facts under the original
// workspace lease and publishes only the exact independent parent CAS.
func (service Service) ConfirmGoalAggregateAcceptanceV1(ctx context.Context, input TaskScope, review GoalAggregateAcceptanceReviewV1, decision GoalAggregateAcceptanceDecisionV1) (TaskView, error) {
	var zero TaskView
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	digest, e := goalAggregateDecisionDigestV1(review, decision)
	if e != nil || !goalAggregateDecisionFreshV1(decision, time.Now().UTC()) {
		return zero, ErrTaskConflict
	}
	if e = rejectResidentMiniMaxControlV1(input.StateDir); e != nil {
		return zero, e
	}
	scope, _, physical, e := goalContinuationScopeV1(input)
	if e != nil || physical != review.ScopeDigest {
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
	final, prior, e := goalAggregateRawLineagesV1(review)
	if e != nil {
		return zero, e
	}
	actual, e := service.ReviewGoalAggregateAcceptanceV1(ctx, scope, final, prior, review.IntegrationTaskID)
	if e != nil || !reflect.DeepEqual(actual, review) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	parent, e := service.GetTask(ctx, scope, review.ParentTaskID)
	if e != nil || !decision.AcceptedAt.After(parent.UpdatedAt) || task.ValidateGoalAggregateParentV1(parent.Task) != nil || len(parent.Assignments) != 0 {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	receipt := GoalAggregateAcceptanceReceiptV1{Version: 1, Review: review, Decision: decision, DecisionDigest: digest}
	raw, e := canonicaljson.Marshal(receipt)
	if e != nil || len(raw) > task.GoalAggregateReceiptMaxBytesV1 || !workflowReceiptJSONEqual(raw, contract.RedactJSON(raw)) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	// Store the complete evidence before the single authoritative row CAS.
	// An unreferenced artifact after a failed CAS is not a completion.
	a := artifact.Store{Root: manifestArtifactRoot(scope.StateDir, hash), MaxBytes: task.GoalAggregateReceiptMaxBytesV1}
	ref, e := a.Put(raw, "application/json")
	if e != nil {
		return zero, e
	}
	ref.TruncatedPreview = ""
	observed, e := readGoalWorkerMemoryReceiptArtifact(&a, ref, task.GoalAggregateReceiptMaxBytesV1)
	if e != nil || !bytes.Equal(contract.RedactJSON(raw), observed) {
		return zero, errors.Join(ErrStateCorrupt, e)
	}
	pins := make([]task.GoalAggregateChildPinV1, len(review.Children))
	for i, c := range review.Children {
		pins[i] = c.Pin
	}
	aggregate := task.GoalAggregateAcceptanceV1{
		Version: 1, ParentTaskID: parent.ID, ParentTaskRevision: parent.Revision, WorkspaceHash: hash, StateScopeHash: physical,
		PriorTaskDigest: review.ParentTaskDigest, PriorTaskUpdatedAt: parent.UpdatedAt, ParentAcceptanceDigest: review.ParentAcceptanceDigest,
		SequenceDigest: review.FinalHandoff.Checkpoint.SequenceDigest, WorkspaceObservation: review.CurrentWorkspaceObservation,
		IntegrationTaskID: review.IntegrationTaskID, IntegrationTaskRevision: review.IntegrationTaskRevision,
		ReviewDigest: review.Digest, DecisionDigest: digest, AcceptedAt: decision.AcceptedAt, ReceiptRef: ref, Children: pins,
	}
	next := parent.Task
	if e = next.CompleteGoalAggregateV1(aggregate); e != nil {
		return zero, e
	}
	if _, _, live, e := goalContinuationScopeV1(input); e != nil || live != physical {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	if e = requireObservedWorkflowVersion(scope.Workspace, scope.Config, review.CurrentWorkspaceObservation); e != nil {
		return zero, e
	}
	if e = ctx.Err(); e != nil {
		return zero, e
	}
	db, e := tasksqlite.Open(ctx, scope.databasePath(hash), false)
	if e != nil {
		return zero, e
	}
	if !goalAggregateDecisionFreshV1(decision, time.Now().UTC()) || ctx.Err() != nil {
		_ = db.Close()
		return zero, ErrTaskConflict
	}
	committed, e := db.CommitGoalAggregateCompletionV1(ctx, next, review.ParentTaskDigest)
	e = errors.Join(e, db.Close())
	if e != nil || !reflect.DeepEqual(committed, next) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	durable, assigned, e := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), next.ID)
	if e != nil || len(assigned) != 0 || !reflect.DeepEqual(durable, next) {
		return zero, errors.Join(ErrStateCorrupt, e)
	}
	_, e = service.readGoalAggregateRowV1(ctx, scope, hash, durable)
	if e != nil {
		return zero, e
	}
	return TaskView{Task: durable, Assignments: []TaskAssignmentView{}}, nil
}

// ReadGoalAggregateAcceptanceV1 verifies exact historical completion. Later
// workspace/config edits do not become new evidence or retroactive erasure.
func (service Service) ReadGoalAggregateAcceptanceV1(ctx context.Context, input TaskScope, parent TaskID, revision uint64, reviewDigest, decisionDigest string) (GoalAggregateAcceptanceReceiptV1, error) {
	var zero GoalAggregateAcceptanceReceiptV1
	if ctx == nil || ctx.Err() != nil || revision != 2 || !contract.ValidEvidenceDigest(reviewDigest) || !contract.ValidEvidenceDigest(decisionDigest) {
		return zero, ErrTaskConflict
	}
	input.Config = config.Defaults()
	scope, _, _, e := goalContinuationScopeV1(input)
	if e != nil {
		return zero, e
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return zero, e
	}
	current, assignments, e := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), parent)
	r := current.GoalAggregateAcceptance
	if e != nil || len(assignments) != 0 || current.ID != parent || current.Revision != revision || r == nil || r.ReviewDigest != reviewDigest || r.DecisionDigest != decisionDigest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return service.readGoalAggregateRowV1(ctx, scope, hash, current)
}

func (service Service) readGoalAggregateRowV1(ctx context.Context, scope TaskScope, hash string, current Task) (GoalAggregateAcceptanceReceiptV1, error) {
	var zero GoalAggregateAcceptanceReceiptV1
	prior, e := task.GoalAggregatePriorTaskV1(current)
	if e != nil {
		return zero, e
	}
	r := current.GoalAggregateAcceptance
	_, _, physical, e := goalContinuationScopeV1(scope)
	if e != nil || physical != r.StateScopeHash || hash != current.WorkspaceHash {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	a := artifact.Store{Root: manifestArtifactRoot(scope.StateDir, hash)}
	raw, e := readGoalWorkerMemoryReceiptArtifact(&a, r.ReceiptRef, task.GoalAggregateReceiptMaxBytesV1)
	var receipt GoalAggregateAcceptanceReceiptV1
	if e != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Version != 1 {
		return zero, ErrStateCorrupt
	}
	canonical, e := canonicaljson.Marshal(receipt)
	if e != nil || !bytes.Equal(contract.RedactJSON(canonical), raw) || !workflowReceiptJSONEqual(canonical, raw) {
		return zero, ErrStateCorrupt
	}
	review := receipt.Review
	digest, e := goalAggregateDecisionDigestV1(review, receipt.Decision)
	if e != nil || digest != r.DecisionDigest || digest != receipt.DecisionDigest || review.Digest != r.ReviewDigest ||
		review.ParentTaskID != current.ID || review.ParentTaskRevision != r.ParentTaskRevision || review.ParentTaskDigest != r.PriorTaskDigest ||
		review.ParentAcceptanceDigest != r.ParentAcceptanceDigest || review.ScopeDigest != physical || review.WorkspaceHash != hash ||
		review.FinalHandoff.Checkpoint.SequenceDigest != r.SequenceDigest || review.CurrentWorkspaceObservation != r.WorkspaceObservation ||
		review.IntegrationTaskID != r.IntegrationTaskID || review.IntegrationTaskRevision != r.IntegrationTaskRevision || !receipt.Decision.AcceptedAt.Equal(r.AcceptedAt) ||
		len(review.Children) != len(r.Children) {
		return zero, ErrStateCorrupt
	}
	for i, c := range review.Children {
		if c.Pin != r.Children[i] {
			return zero, ErrStateCorrupt
		}
	}
	final, lineage, e := goalAggregateRawLineagesV1(review)
	if e != nil {
		return zero, e
	}
	actual, e := service.goalAggregateEvidenceV1(ctx, scope, hash, physical, prior, final, lineage, review.IntegrationTaskID, review.ConfigFingerprint, false)
	if e != nil || !reflect.DeepEqual(actual, review) {
		return zero, errors.Join(ErrStateCorrupt, e)
	}
	if _, _, live, e := goalContinuationScopeV1(scope); e != nil || live != physical {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	latest, assigned, e := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), current.ID)
	if e != nil || len(assigned) != 0 || !reflect.DeepEqual(latest, current) {
		return zero, errors.Join(ErrStateCorrupt, e)
	}
	return receipt, ctx.Err()
}

// readScopedGoalAggregateTaskV1 is used only on the reserved schema marker.
// Ordinary task projections never take this additional path.
func (service Service) readScopedGoalAggregateTaskV1(ctx context.Context, input TaskScope, id TaskID) (TaskView, error) {
	scope, _, _, e := goalContinuationScopeV1(input)
	if e != nil {
		return TaskView{}, e
	}
	_, hash, e := scope.resolve()
	if e != nil {
		return TaskView{}, e
	}
	db, e := tasksqlite.Open(ctx, scope.databasePath(hash), true)
	if e != nil {
		return TaskView{}, e
	}
	defer db.Close()
	current, assigned, e := db.Read(ctx, id)
	if e != nil || current.ID != id || len(assigned) != 0 || current.SchemaVersion != task.GoalAggregateAcceptedSchemaVersionV1 {
		return TaskView{}, errors.Join(ErrStateCorrupt, e)
	}
	if _, e = service.readGoalAggregateRowV1(ctx, scope, hash, current); e != nil {
		return TaskView{}, e
	}
	return TaskView{Task: current, Assignments: []TaskAssignmentView{}}, nil
}

func goalAggregateDecisionFreshV1(d GoalAggregateAcceptanceDecisionV1, now time.Time) bool {
	return !d.AcceptedAt.IsZero() && !d.AcceptedAt.After(now) && now.Before(d.AcceptedAt.Add(5*time.Minute))
}
