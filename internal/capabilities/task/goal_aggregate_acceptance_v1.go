package task

import (
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

// GoalAggregateAcceptedSchemaVersionV1 reserves a dedicated parent completion
// which never masquerades as ordinary single-Run acceptance.
const GoalAggregateAcceptedSchemaVersionV1 = 8
const GoalAggregateMaxChildrenV1 = 8
const GoalAggregateReceiptMaxBytesV1 = 1 << 20

type GoalAggregateChildPinV1 struct {
	TaskID       ID     `json:"task_id"`
	TaskRevision uint64 `json:"task_revision"`
	TaskDigest   string `json:"task_digest"`
	CriterionID  string `json:"criterion_id"`
}

// GoalAggregateAcceptanceV1 records the one separate human parent decision.
// Application proof and child rows are verified separately; this is not a Run.
type GoalAggregateAcceptanceV1 struct {
	Version                 int                       `json:"version"`
	ParentTaskID            ID                        `json:"parent_task_id"`
	ParentTaskRevision      uint64                    `json:"parent_task_revision"`
	WorkspaceHash           string                    `json:"workspace_hash"`
	StateScopeHash          string                    `json:"state_scope_hash"`
	PriorTaskDigest         string                    `json:"prior_task_digest"`
	PriorTaskUpdatedAt      time.Time                 `json:"prior_task_updated_at"`
	ParentAcceptanceDigest  string                    `json:"parent_acceptance_digest"`
	SequenceDigest          string                    `json:"sequence_digest"`
	WorkspaceObservation    string                    `json:"workspace_observation"`
	IntegrationTaskID       ID                        `json:"integration_task_id"`
	IntegrationTaskRevision uint64                    `json:"integration_task_revision"`
	ReviewDigest            string                    `json:"review_digest"`
	DecisionDigest          string                    `json:"decision_digest"`
	AcceptedAt              time.Time                 `json:"accepted_at"`
	ReceiptRef              contract.Ref              `json:"receipt_ref"`
	Children                []GoalAggregateChildPinV1 `json:"children"`
}

func (current Task) hasGoalAggregateAcceptanceV1() bool {
	return current.SchemaVersion == GoalAggregateAcceptedSchemaVersionV1 || current.GoalAggregateAcceptance != nil
}

// GoalAggregateTaskDigestV1 binds the exact ordinary Task row.
func GoalAggregateTaskDigestV1(current Task) (string, error) {
	if current.SchemaVersion != SchemaVersion || current.hasGoalAggregateAcceptanceV1() || current.ValidateSchema() != nil {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.task.goal-aggregate-row.v1", current)
}

// ValidateGoalAggregateParentV1 admits only a pristine ordinary local parent.
func ValidateGoalAggregateParentV1(current Task) error {
	if current.SchemaVersion != SchemaVersion || current.hasGoalAggregateAcceptanceV1() || current.ValidateSchema() != nil ||
		!validGoalParallelBatchSecondTaskIDV2(current.ID) || !contract.ValidEvidenceDigest(current.WorkspaceHash) ||
		current.Revision != 1 || current.State != Active || current.Definition.IssueSource != nil || current.Completion != nil ||
		current.WorkflowBinding != nil || current.WorkerDecisionThroughReviewAcceptance != nil || current.CreatedAt.IsZero() ||
		!current.CreatedAt.Equal(current.UpdatedAt) || current.Progress.Summary != "" || !slices.Equal(current.Progress.Remaining, current.Definition.Acceptance) {
		return ErrConflict
	}
	c, found, err := current.Definition.Contract()
	if err != nil || !found || len(c.Criteria) == 0 || len(c.Criteria) > GoalAggregateMaxChildrenV1 {
		return ErrConflict
	}
	for _, criterion := range c.Criteria {
		if !criterion.Required {
			return ErrConflict
		}
	}
	return nil
}

func goalAggregatePriorTaskV1(current Task) Task {
	prior := current
	prior.SchemaVersion = SchemaVersion
	prior.Revision = 1
	prior.State = Active
	prior.UpdatedAt = current.GoalAggregateAcceptance.PriorTaskUpdatedAt
	prior.GoalAggregateAcceptance = nil
	prior.Progress.Remaining = append([]string(nil), current.Definition.Acceptance...)
	return prior
}

func validateGoalAggregateCompletedV1(current Task) error {
	r := current.GoalAggregateAcceptance
	if current.SchemaVersion != GoalAggregateAcceptedSchemaVersionV1 || r == nil ||
		current.Revision != 2 || current.State != Completed || current.Completion != nil || current.WorkflowBinding != nil ||
		current.WorkerDecisionThroughReviewAcceptance != nil || current.Definition.IssueSource != nil || current.Progress.Summary != "" ||
		current.Progress.Remaining != nil || !current.UpdatedAt.Equal(r.AcceptedAt) || r.Version != 1 || r.ParentTaskID != current.ID ||
		r.ParentTaskRevision != 1 || r.WorkspaceHash != current.WorkspaceHash || r.ParentAcceptanceDigest != current.Definition.AcceptanceDigest ||
		r.AcceptedAt.IsZero() || r.AcceptedAt.Location() != time.UTC || !r.AcceptedAt.After(r.PriorTaskUpdatedAt) ||
		r.ReceiptRef.MediaType != "application/json" || r.ReceiptRef.Bytes <= 0 || r.ReceiptRef.Bytes > GoalAggregateReceiptMaxBytesV1 || r.ReceiptRef.TruncatedPreview != "" {
		return ErrConflict
	}
	for _, d := range []string{r.WorkspaceHash, r.StateScopeHash, r.PriorTaskDigest, r.ParentAcceptanceDigest, r.SequenceDigest, r.WorkspaceObservation, r.ReviewDigest, r.DecisionDigest, r.ReceiptRef.SHA256} {
		if !contract.ValidEvidenceDigest(d) {
			return ErrConflict
		}
	}
	prior := goalAggregatePriorTaskV1(current)
	if ValidateGoalAggregateParentV1(prior) != nil {
		return ErrConflict
	}
	digest, err := GoalAggregateTaskDigestV1(prior)
	if err != nil || digest != r.PriorTaskDigest {
		return ErrConflict
	}
	criteria, _, _ := prior.Definition.Contract()
	if len(r.Children) != len(criteria.Criteria) {
		return ErrConflict
	}
	seen := map[ID]bool{current.ID: true}
	for i, p := range r.Children {
		if seen[p.TaskID] || !validGoalParallelBatchSecondTaskIDV2(p.TaskID) || p.TaskRevision <= 1 || p.CriterionID != criteria.Criteria[i].ID || !contract.ValidEvidenceDigest(p.TaskDigest) {
			return ErrConflict
		}
		seen[p.TaskID] = true
	}
	last := r.Children[len(r.Children)-1]
	if last.TaskID != r.IntegrationTaskID || last.TaskRevision != r.IntegrationTaskRevision {
		return ErrConflict
	}
	return nil
}

// GoalAggregatePriorTaskV1 reconstructs only the original immutable parent row.
func GoalAggregatePriorTaskV1(current Task) (Task, error) {
	if validateGoalAggregateCompletedV1(current) != nil {
		return Task{}, ErrConflict
	}
	return goalAggregatePriorTaskV1(current), nil
}

// CompleteGoalAggregateV1 constructs the exact next revision, not a generic
// transition. The dedicated SQLite CAS is the only supported writer.
func (current *Task) CompleteGoalAggregateV1(receipt GoalAggregateAcceptanceV1) error {
	if ValidateGoalAggregateParentV1(*current) != nil {
		return ErrConflict
	}
	next := *current
	next.SchemaVersion = GoalAggregateAcceptedSchemaVersionV1
	next.Revision = 2
	next.State = Completed
	next.UpdatedAt = receipt.AcceptedAt
	next.Progress.Remaining = nil
	receipt.Children = slices.Clone(receipt.Children)
	next.GoalAggregateAcceptance = &receipt
	if validateGoalAggregateCompletedV1(next) != nil {
		return ErrConflict
	}
	*current = next
	return nil
}

// ValidateGoalAggregateChildV1 verifies the exact ordinary accepted child row
// and its criterion correspondence. Journal proof is an application concern.
func ValidateGoalAggregateChildV1(parent, child Task, pin GoalAggregateChildPinV1) error {
	if parent.hasGoalAggregateAcceptanceV1() {
		original, err := GoalAggregatePriorTaskV1(parent)
		if err != nil {
			return err
		}
		parent = original
	}
	if ValidateGoalAggregateParentV1(parent) != nil {
		return ErrConflict
	}
	b := child.WorkflowBinding
	if child.SchemaVersion != SchemaVersion || child.ValidateSchema() != nil || child.GoalAggregateAcceptance != nil || child.Definition.IssueSource != nil ||
		child.WorkerDecisionThroughReviewAcceptance != nil || child.State != Completed || child.ID != pin.TaskID || child.ID == parent.ID ||
		child.WorkspaceHash != parent.WorkspaceHash || child.Revision != pin.TaskRevision || child.Completion == nil || len(child.Progress.Remaining) != 0 ||
		b == nil || !b.Attached || b.PlanMode != "" || b.GoalParallelBatch != nil || b.DecisionDelivery != nil || b.DecisionThroughReview != nil || b.DecisionThroughReviewBounded != nil ||
		b.RecurringSeriesID != "" || b.RecurringSlotIndex != 0 || b.ReworkAttempts != 0 || b.MaxModelRequests == 0 ||
		b.AuthorizedRevision > ^uint64(0)-3 || child.Revision != b.AuthorizedRevision+3 || !contract.ValidEvidenceDigest(b.GoalSequenceDigest) ||
		child.Completion.WorkflowID != b.WorkflowID || child.Completion.AcceptanceDigest != child.Definition.AcceptanceDigest ||
		child.Completion.RunID == "" || child.Completion.Sequence == 0 || !workerDecisionThroughReviewBareHashV1(child.Completion.EventHash) ||
		child.Completion.EvidenceRef == nil || !contract.ValidEvidenceDigest(child.Completion.EvidenceRef.SHA256) {
		return ErrConflict
	}
	digest, err := GoalAggregateTaskDigestV1(child)
	if err != nil || digest != pin.TaskDigest {
		return ErrConflict
	}
	pc, _, _ := parent.Definition.Contract()
	cc, found, err := child.Definition.Contract()
	if err != nil || !found {
		return ErrConflict
	}
	matches := 0
	for _, p := range pc.Criteria {
		if p.ID != pin.CriterionID {
			continue
		}
		for _, c := range cc.Criteria {
			if p.Statement == c.Statement && p.Required == c.Required && slices.Equal(p.Checks, c.Checks) {
				matches++
			}
		}
	}
	if matches != 1 {
		return ErrConflict
	}
	return nil
}
