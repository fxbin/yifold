package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const goalDAGAcceptanceGateFieldV1 = "goal_dag_acceptance_gate_v1"
const GoalDAGAcceptanceFinishReasonV1 = "goal DAG explicit human acceptance"

var goalDAGAcceptanceReviewIDV1 = regexp.MustCompile(`^review_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var goalDAGAcceptanceDecisionIDV1 = regexp.MustCompile(`^decision_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// Reviewed selection for the exact original successful Reviewer result only.
// It binds immutable reported bytes and current subject; storage checks the
// full original Run proof, and only App can authenticate actual user consent,
// physical sources and current Task/parent authority.
type GoalDAGAcceptanceSelectionV1 struct {
	Version                  int       `json:"version"`
	ReviewID                 string    `json:"review_id"`
	ReviewedAt               time.Time `json:"reviewed_at"`
	WorkflowID               ID        `json:"workflow_id"`
	WorkspaceHash            string    `json:"workspace_hash"`
	ReviewFinishedEventHash  string    `json:"review_finished_event_hash"`
	GoalID                   string    `json:"goal_id"`
	GoalRevision             uint64    `json:"goal_revision"`
	ParentScopeDigest        string    `json:"parent_scope_digest"`
	GraphDigest              string    `json:"graph_digest"`
	GrantDigest              string    `json:"grant_digest"`
	NodeDigest               string    `json:"node_digest"`
	ClaimDigest              string    `json:"claim_digest"`
	GoalCriterionID          string    `json:"goal_criterion_id"`
	ChildCriterionID         string    `json:"child_criterion_id"`
	ChildTaskID              string    `json:"child_task_id"`
	AttachedTaskRevision     uint64    `json:"attached_task_revision"`
	AttachedTaskDigest       string    `json:"attached_task_digest"`
	PreparedTaskDigest       string    `json:"prepared_task_digest"`
	BindingDigest            string    `json:"binding_digest"`
	ChildPhysicalScopeDigest string    `json:"child_physical_scope_digest"`
	ReviewedPlanDigest       string    `json:"reviewed_plan_digest"`
	DefinitionSHA256         string    `json:"definition_sha256"`
	ReviewRunID              string    `json:"review_run_id"`
	ReviewCreationEventID    string    `json:"review_creation_event_id"`
	ReviewTerminal           RunAnchor `json:"review_terminal"`
	SubjectVersion           string    `json:"subject_version"`
	AcceptanceDigest         string    `json:"acceptance_digest"`
	ReviewReceiptSHA256      string    `json:"review_receipt_sha256"`
	ReviewReportSHA256       string    `json:"review_report_sha256"`
}

func (s GoalDAGAcceptanceSelectionV1) Validate() error {
	if s.Version != 1 || !goalDAGAcceptanceReviewIDV1.MatchString(s.ReviewID) || s.ReviewedAt.IsZero() || s.ReviewedAt.Location() != time.UTC || !validGoalDAGClaimWorkflowIDV1(s.WorkflowID) || s.WorkflowID != GoalDAGClaimWorkflowIDV1(s.ClaimDigest) || s.GoalID == s.ChildTaskID || !goalMemoryTaskID.MatchString(s.GoalID) || !goalMemoryTaskID.MatchString(s.ChildTaskID) || s.GoalRevision == 0 || s.GoalRevision > goalDAGIntentMaxNumberV1 || s.AttachedTaskRevision < 3 || s.AttachedTaskRevision > goalDAGIntentMaxNumberV1 || !contract.ValidAcceptanceIdentifier(s.GoalCriterionID) || !contract.ValidAcceptanceIdentifier(s.ChildCriterionID) || !goalDAGIntentRunIDV1.MatchString(s.ReviewRunID) || !goalDAGIntentCreationIDV1.MatchString(s.ReviewCreationEventID) || s.ReviewTerminal.Sequence == 0 || s.ReviewTerminal.Sequence > goalDAGIntentMaxNumberV1 || !contract.ValidEvidenceDigest("sha256:"+s.ReviewTerminal.EventHash) || !contract.ValidEvidenceDigest("sha256:"+s.ReviewFinishedEventHash) || s.ParentScopeDigest == s.ChildPhysicalScopeDigest || s.ReviewReceiptSHA256 == s.ReviewReportSHA256 {
		return errors.New("invalid original Goal DAG acceptance selection")
	}
	for _, d := range []string{s.WorkspaceHash, s.ParentScopeDigest, s.GraphDigest, s.GrantDigest, s.NodeDigest, s.ClaimDigest, s.AttachedTaskDigest, s.PreparedTaskDigest, s.BindingDigest, s.ChildPhysicalScopeDigest, s.ReviewedPlanDigest, s.DefinitionSHA256, s.SubjectVersion, s.AcceptanceDigest, s.ReviewReceiptSHA256, s.ReviewReportSHA256} {
		if !contract.ValidEvidenceDigest(d) {
			return errors.New("invalid Goal DAG acceptance evidence digest")
		}
	}
	return nil
}
func (s GoalDAGAcceptanceSelectionV1) Digest() (string, error) {
	if e := s.Validate(); e != nil {
		return "", e
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.acceptance-review.v1", s)
}

// Explicit selected human decision evidence, never a scope/Task/Run permit.
// No denial, inferred decision or empty proof produces accepted Workflow.
type GoalDAGAcceptanceGateV1 struct {
	Version             int                          `json:"version"`
	Selection           GoalDAGAcceptanceSelectionV1 `json:"selection"`
	ReviewDigest        string                       `json:"review_digest"`
	DecisionID          string                       `json:"decision_id"`
	PrincipalDigest     string                       `json:"principal_digest"`
	DecisionProofDigest string                       `json:"decision_proof_digest"`
	DecidedAt           time.Time                    `json:"decided_at"`
	DecisionDigest      string                       `json:"decision_digest"`
}

func (g GoalDAGAcceptanceGateV1) DigestDecision(reason string) (string, error) {
	if g.Version != 1 || !goalDAGAcceptanceDecisionIDV1.MatchString(g.DecisionID) || !contract.ValidEvidenceDigest(g.PrincipalDigest) || !contract.ValidEvidenceDigest(g.DecisionProofDigest) || g.DecidedAt.IsZero() || g.DecidedAt.Location() != time.UTC || g.DecidedAt.Before(g.Selection.ReviewedAt) || reason == "" || len(reason) > 1024 || strings.TrimSpace(reason) != reason || strings.ContainsFunc(reason, unicode.IsControl) || string(contract.Redact([]byte(reason))) != reason {
		return "", errors.New("invalid explicit Goal DAG acceptance decision")
	}
	review, e := g.Selection.Digest()
	if e != nil || review != g.ReviewDigest || g.DecisionProofDigest == review || g.PrincipalDigest == g.DecisionProofDigest {
		return "", errors.New("Goal DAG acceptance decision not bound to original review")
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.acceptance-decision.v1", struct {
		ReviewDigest        string    `json:"review_digest"`
		Decision            string    `json:"decision"`
		Reason              string    `json:"reason"`
		DecisionID          string    `json:"decision_id"`
		PrincipalDigest     string    `json:"principal_digest"`
		DecisionProofDigest string    `json:"decision_proof_digest"`
		DecidedAt           time.Time `json:"decided_at"`
	}{g.ReviewDigest, GateApproved, reason, g.DecisionID, g.PrincipalDigest, g.DecisionProofDigest, g.DecidedAt})
}
func (g GoalDAGAcceptanceGateV1) Validate(reason string) error {
	d, e := g.DigestDecision(reason)
	if e != nil || d != g.DecisionDigest {
		return errors.New("invalid Goal DAG acceptance decision digest")
	}
	return nil
}

// Central namespace fence also applies to low-level generic Store.Append,
// which does not project a candidate before its INSERT. Alias/null/mixed or
// cross-workflow marker use cannot downgrade to an ordinary gate event.
func validateGoalDAGAcceptanceGateEventNamespaceV1(draft EventDraft, seq uint64, prevHash string) (uint32, error) {
	var decided GateDecidedPayload
	normalized, e := canonicaljson.NormalizeObjectMembers(draft.Payload)
	if e != nil || draft.Type != EventGateDecided || seq != 8 || !validGoalDAGClaimWorkflowIDV1(draft.WorkflowID) || draft.OccurredAt.IsZero() || draft.OccurredAt.Location() != time.UTC || json.Unmarshal(draft.Payload, &decided) != nil || decided.GoalDAGAcceptance == nil || decided.StepID != "accept" || decided.Attempt != 1 || decided.Decision != GateApproved || len(decided.Dependencies) != 0 {
		return 0, errors.New("invalid dedicated Goal DAG acceptance gate")
	}
	typed, e := canonicaljson.Marshal(decided)
	g := decided.GoalDAGAcceptance
	if e != nil || !bytes.Equal(typed, normalized) || g.Validate(decided.Reason) != nil || g.Selection.WorkflowID != draft.WorkflowID || g.Selection.WorkspaceHash != draft.WorkspaceHash || g.Selection.ReviewFinishedEventHash != prevHash || g.DecidedAt.After(draft.OccurredAt) {
		return 0, errors.New("invalid canonical original Goal DAG acceptance gate")
	}
	return SchemaVersion, nil
}

func validateGoalDAGAcceptanceOriginalV1(s *Snapshot, event Event, decided GateDecidedPayload) error {
	if s == nil || s.GoalDAGClaimIntent == nil || s.GoalDAGClaimIntent.HasNativeSelectedClaimV1() || s.Definition == nil || decided.GoalDAGAcceptance == nil {
		return errors.New("dedicated old Goal DAG claim required")
	}
	if _, e := validateGoalDAGAcceptanceGateEventNamespaceV1(EventDraft{WorkflowID: event.WorkflowID, WorkspaceHash: event.WorkspaceHash, Type: event.Type, Payload: event.Payload, OccurredAt: event.OccurredAt}, event.Seq, event.PrevHash); e != nil {
		return e
	}
	m := s.GoalDAGClaimIntent
	g := decided.GoalDAGAcceptance
	v := g.Selection
	reviews := s.Attempts["review"]
	if len(reviews) != 1 || reviews[0].State != StepSucceeded || reviews[0].Terminal == nil || v.ReviewedAt.Before(reviews[0].FinishedAt) || v.GoalID != m.GoalID || v.GoalRevision != m.GoalRevision || v.ParentScopeDigest != m.ParentScopeDigest || v.GraphDigest != m.GraphDigest || v.GrantDigest != m.GrantDigest || v.NodeDigest != m.NodeDigest || v.ClaimDigest != m.ClaimDigest || v.GoalCriterionID != m.GoalCriterionID || v.ChildCriterionID != m.ChildCriterionID || v.ChildTaskID != m.ChildTaskID || v.AttachedTaskRevision != m.PreparedRevision+1 || v.PreparedTaskDigest != m.PreparedTaskDigest || v.BindingDigest != m.BindingDigest || v.ChildPhysicalScopeDigest != m.ChildPhysicalScopeDigest || v.ReviewedPlanDigest != m.ReviewedPlanDigest || v.DefinitionSHA256 != s.Definition.Artifact.SHA256 || v.ReviewRunID != string(reviews[0].RunID) || v.ReviewCreationEventID != reviews[0].CreationEventID || v.ReviewTerminal != *reviews[0].Terminal || v.ReviewReportSHA256 != reviews[0].Output.SHA {
		return errors.New("Goal DAG acceptance selection differs from original reviewed claim")
	}
	return nil
}
