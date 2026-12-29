//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type ProjectVerificationSingleReviewRequest struct {
	LaunchID           string `json:"launch_id"`
	ExpectedPlanDigest string `json:"expected_plan_digest"`
	CriterionID        string `json:"criterion_id"`
	CheckID            string `json:"check_id"`
}

type ProjectVerificationSingleReview struct {
	Version                  int                                `json:"version"`
	LaunchID                 string                             `json:"launch_id"`
	PlanDigest               string                             `json:"plan_digest"`
	ClaimDigest              string                             `json:"claim_digest"`
	ClaimRef                 contract.Ref                       `json:"claim_ref"`
	TaskID                   string                             `json:"task_id"`
	TaskRevision             uint64                             `json:"task_revision"`
	AcceptanceDigest         string                             `json:"acceptance_digest"`
	CriterionID              string                             `json:"criterion_id"`
	CheckID                  string                             `json:"check_id"`
	SlotDigest               string                             `json:"slot_digest"`
	Check                    ProjectVerificationPairCheckReview `json:"check"`
	CheckPassed              bool                               `json:"check_passed"`
	Status                   string                             `json:"status"`
	ReviewOnly               bool                               `json:"review_only"`
	AcceptanceGranted        bool                               `json:"acceptance_granted"`
	ExecutionAuthority       bool                               `json:"execution_authority"`
	TaskCompletionAuthorized bool                               `json:"task_completion_authorized"`
	MemoryWriteAuthorized    bool                               `json:"memory_write_authorized"`
}

type projectVerificationSingleEvidenceV1 struct {
	plan        workflow.ProjectVerificationSinglePlanV1
	claim       ProjectVerificationSingleClaim
	claimDigest string
	terminal    ProjectVerificationSingleTerminal
	result      ProjectVerificationSingleCommandResult
}

func validProjectVerificationSingleReviewRequestV1(r ProjectVerificationSingleReviewRequest) bool {
	return workflow.DefinitionID(r.LaunchID).Valid() && validIssueDigest(r.ExpectedPlanDigest) &&
		contract.ValidAcceptanceIdentifier(r.CriterionID) && contract.ValidAcceptanceIdentifier(r.CheckID)
}

// This verifier intentionally reconstructs only the original immutable claim;
// current source/Task/config is neither needed for history nor new authority.
func projectVerificationSingleHistoricalClaimV1(reader projectVerificationPairReviewReader, start workflowsqlite.ScheduleContinuationRecord, id, hash, stateHash string) (ProjectVerificationSingleClaim, workflow.ProjectVerificationSinglePlanV1, contract.Ref, error) {
	var zero ProjectVerificationSingleClaim
	var planZero workflow.ProjectVerificationSinglePlanV1
	var refZero contract.Ref
	bad := func() (ProjectVerificationSingleClaim, workflow.ProjectVerificationSinglePlanV1, contract.Ref, error) {
		return zero, planZero, refZero, ErrStateCorrupt
	}
	c, e := decodeProjectVerificationPairReviewRecord[ProjectVerificationSingleClaim](start, projectVerificationSingleClaimDomain)
	if e != nil || c.Version != 1 || c.Mode != workflow.ProjectVerificationSingleModeV1 || c.LaunchID != id || c.WorkspaceHash != hash || c.StateScopeHash != stateHash ||
		c.StartedAt.IsZero() || !c.StartedAt.Equal(start.ConfirmedAt) || c.Anchor.TaskRevision != c.TaskRevision || c.Anchor.DefinitionRevision != c.Definition.Revision ||
		!validIssueDigest(c.Anchor.Digest) || c.Definition.Validate() != nil || c.Definition.ID != taskPlanDefinitionID(TaskID(c.TaskID)) {
		return bad()
	}
	ref := contract.Ref{SHA256: projectVerificationPairSHA(start.Body), Bytes: int64(len(start.Body)), MediaType: "application/json"}
	raw, e := projectVerificationPairReviewRef(reader, ref, "application/json", projectVerificationPairReviewRecordMax, false)
	if e != nil || !bytes.Equal(raw, start.Body) || ref.SHA256 == c.PlanRef.SHA256 {
		return bad()
	}
	raw, e = projectVerificationPairReviewRef(reader, c.PlanRef, "application/json", workflow.ProjectVerificationSingleMaxPlanBytesV1, false)
	if e != nil {
		return bad()
	}
	p, e := workflow.DecodeProjectVerificationSinglePlanV1(raw)
	if e != nil {
		return bad()
	}
	digest, e := p.Digest()
	if e != nil || digest != c.PlanDigest || p.LaunchID != id || p.WorkspaceHash != hash || p.StateScopeHash != stateHash ||
		p.TaskID != c.TaskID || p.TaskRevision != c.TaskRevision || p.AcceptanceDigest != c.AcceptanceDigest || p.CriterionID != c.CriterionID || p.Command.ID != c.CheckID {
		return bad()
	}
	slot, e := projectVerificationSingleSlotDigestV1(p)
	if e != nil || slot != c.SlotDigest || c.Approval.CommandID != p.Command.ID || c.Approval.Effect != "ask" || c.Approval.RuleID != "verification_process_execution" ||
		!validIssueDigest(c.Approval.Fingerprint) {
		return bad()
	}
	preview := ProjectVerificationSinglePreview{Version: 1, Plan: p, Anchor: c.Anchor, Definition: c.Definition, PlanDigest: digest, Approval: c.Approval, ReviewOnly: true, SlotDigest: slot}
	review, e := projectVerificationSingleReviewDigestV1(preview)
	if e != nil || review != c.ReviewDigest || !validIssueDigest(review) {
		return bad()
	}
	return c, p, ref, nil
}

func readProjectVerificationSingleEvidenceV1(reader projectVerificationPairReviewReader, req ProjectVerificationSingleReviewRequest, hash, stateHash string, records map[string]workflowsqlite.ScheduleContinuationRecord) (projectVerificationSingleEvidenceV1, error) {
	var zero projectVerificationSingleEvidenceV1
	bad := func() (projectVerificationSingleEvidenceV1, error) { return zero, ErrStateCorrupt }
	if !validProjectVerificationSingleReviewRequestV1(req) {
		return zero, ErrTaskConflict
	}
	start, found := records["start:"+req.LaunchID]
	end, settled := records["result:"+req.LaunchID]
	if !found && !settled {
		return zero, ErrWorkflowNotFound
	}
	if !found {
		return bad()
	}
	if !settled {
		return zero, ErrTaskUnverified
	}
	claim, p, ref, e := projectVerificationSingleHistoricalClaimV1(reader, start, req.LaunchID, hash, stateHash)
	if e != nil {
		return bad()
	}
	if claim.PlanDigest != req.ExpectedPlanDigest || claim.CriterionID != req.CriterionID || claim.CheckID != req.CheckID {
		return zero, ErrTaskConflict
	}
	t, e := decodeProjectVerificationPairReviewRecord[ProjectVerificationSingleTerminal](end, projectVerificationSingleResultDomain)
	if e != nil || t.Version != 1 || t.Mode != claim.Mode || t.LaunchID != claim.LaunchID || t.WorkspaceHash != hash || t.StateScopeHash != stateHash ||
		t.PlanDigest != claim.PlanDigest || t.ClaimDigest != start.Digest || t.ClaimRef != ref || t.CriterionID != claim.CriterionID || t.CheckID != claim.CheckID ||
		t.SlotDigest != claim.SlotDigest || !t.StartedAt.Equal(claim.StartedAt) || !t.StartedAt.Equal(end.ConfirmedAt) || !t.FinishedAt.After(t.StartedAt) ||
		!t.CleanupConfirmed || t.State != projectVerificationPairRecorded || t.ResultRef.SHA256 == ref.SHA256 || t.ResultRef.SHA256 == claim.PlanRef.SHA256 {
		return bad()
	}
	raw, e := projectVerificationPairReviewRef(reader, t.ResultRef, "application/json", projectVerificationPairReviewRecordMax, false)
	if e != nil {
		return bad()
	}
	r, e := decodeProjectVerificationPairReviewCanonical[ProjectVerificationSingleCommandResult](raw)
	if e != nil || r.Version != 1 || r.Mode != claim.Mode || r.LaunchID != claim.LaunchID || r.WorkspaceHash != hash || r.StateScopeHash != stateHash ||
		r.PlanDigest != claim.PlanDigest || r.ClaimDigest != start.Digest || r.CriterionID != claim.CriterionID || r.SlotDigest != claim.SlotDigest ||
		r.CommandIndex != 0 || r.CommandID != claim.CheckID || r.ApprovalFingerprint != claim.Approval.Fingerprint ||
		r.OutputRef.SHA256 == ref.SHA256 || r.OutputRef.SHA256 == t.ResultRef.SHA256 || r.OutputRef.SHA256 == claim.PlanRef.SHA256 ||
		r.OutputRef.SHA256 != r.Receipt.OutputSHA256 || r.OutputRef.Bytes != r.Receipt.OutputBytes {
		return bad()
	}
	output, e := projectVerificationPairReviewRef(reader, r.OutputRef, "application/octet-stream", projectVerificationPairReviewOutputMax, true)
	if e != nil || !bytes.Equal(contract.Redact(output), output) || !projectVerificationSingleReceiptKnownV1(p, r.Receipt, output) {
		return bad()
	}
	outcome := "check_passed"
	if r.Receipt.Outcome == "failed" {
		outcome = "check_failed"
	}
	if t.Outcome != outcome {
		return bad()
	}
	return projectVerificationSingleEvidenceV1{plan: p, claim: claim, claimDigest: start.Digest, terminal: t, result: r}, nil
}

// All prior single reservations are verified as historical facts in the shared
// pair/single scanner; never consult today's Task to certify an old claim.
func readProjectVerificationSingleReservationEvidenceV1(reader projectVerificationPairReviewReader, launchID, hash, stateHash string, records map[string]workflowsqlite.ScheduleContinuationRecord) (string, string, error) {
	start, ok := records["start:"+launchID]
	if !ok {
		return "", "", ErrStateCorrupt
	}
	c, _, _, e := projectVerificationSingleHistoricalClaimV1(reader, start, launchID, hash, stateHash)
	if e != nil {
		return "", "", e
	}
	ev, e := readProjectVerificationSingleEvidenceV1(reader, ProjectVerificationSingleReviewRequest{LaunchID: launchID, ExpectedPlanDigest: c.PlanDigest, CriterionID: c.CriterionID, CheckID: c.CheckID}, hash, stateHash, records)
	if e != nil {
		return "", "", e
	}
	return ev.claim.SlotDigest, ev.result.Receipt.ContainerID, nil
}

func projectVerificationSingleCheckReviewV1(ev projectVerificationSingleEvidenceV1) ProjectVerificationPairCheckReview {
	r := ev.result.Receipt
	return ProjectVerificationPairCheckReview{CommandID: ev.result.CommandID, CommandIndex: 0, ArgumentsSHA256: r.ArgumentsSHA256, ContainerID: r.ContainerID,
		Outcome: r.Outcome, ExitCode: r.ExitCode, OutputSHA256: r.OutputSHA256, OutputBytes: r.OutputBytes, ResultRef: ev.terminal.ResultRef, OutputRef: ev.result.OutputRef}
}

// ReviewWorkflowProjectVerificationSingle rechecks the current original
// Task, saved plan, singleton check, policy and Git projection. It never
// creates a formal Program Run or authorizes Task/Workflow acceptance.
func (Service) ReviewWorkflowProjectVerificationSingle(ctx context.Context, input TaskScope, req ProjectVerificationSingleReviewRequest) (out ProjectVerificationSingleReview, err error) {
	var zero ProjectVerificationSingleReview
	if !validProjectVerificationSingleReviewRequestV1(req) {
		return zero, ErrTaskConflict
	}
	p, e := projectVerificationSingleScopePin(ctx, input)
	if e != nil {
		return zero, e
	}
	lease, e := lock.AcquireExistingPinned(p.lockPath, p.lockFile)
	if e != nil {
		return zero, e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			out = zero
			err = errors.Join(err, e)
		}
	}()
	reader := projectVerificationPairReviewPrivateReader{scope: p.scope, hash: p.hash}
	db := filepath.Join(filepath.Dir(p.scope.databasePath(p.hash)), "project-verification-pair.db")
	before, e := projectVerificationPairPrivateFile(db)
	if e != nil {
		return zero, e
	}
	store, e := openProjectVerificationPairStore(ctx, p.scope, p.hash, true)
	if e != nil {
		return zero, e
	}
	defer func() {
		if e := store.Close(); e != nil {
			out = zero
			err = errors.Join(err, e)
		}
	}()
	records, e := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if e != nil {
		return zero, e
	}
	ev, e := readProjectVerificationSingleEvidenceV1(reader, req, p.hash, p.stateHash, records)
	if e != nil {
		return zero, e
	}
	original := ProjectVerificationSingleRequest{TaskID: TaskID(ev.claim.TaskID), Anchor: ev.claim.Anchor, LaunchID: ev.claim.LaunchID, Program: ev.plan.Program,
		FilePaths: projectVerificationPairPinPaths(ev.plan.Files), CriterionID: ev.claim.CriterionID, CheckID: ev.claim.CheckID, LocalBase: ev.plan.Baseline.Base}
	current, e := projectVerificationSinglePrepareV1(ctx, p.scope, p.hash, p.stateHash, original)
	if e != nil || !reflect.DeepEqual(current.Plan, ev.plan) || current.Anchor != ev.claim.Anchor || current.Definition != ev.claim.Definition ||
		current.PlanDigest != ev.claim.PlanDigest || current.ReviewDigest != ev.claim.ReviewDigest || current.Approval != ev.claim.Approval || current.SlotDigest != ev.claim.SlotDigest || !p.stable(ctx) {
		return zero, ErrTaskConflict
	}
	again, e := store.ReadProjectVerificationPairReservationSnapshotV1(ctx)
	if e != nil || !reflect.DeepEqual(records, again) || !p.stable(ctx) {
		return zero, ErrTaskConflict
	}
	after, e := projectVerificationPairPrivateFile(db)
	if e != nil || !projectVerificationPairStatusSameFileV1(before, after) {
		return zero, ErrTaskConflict
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e := os.Lstat(db + suffix); !errors.Is(e, os.ErrNotExist) {
			return zero, ErrStateCorrupt
		}
	}

	return ProjectVerificationSingleReview{Version: 1, LaunchID: ev.claim.LaunchID, PlanDigest: ev.claim.PlanDigest, ClaimDigest: ev.claimDigest, ClaimRef: ev.terminal.ClaimRef,
		TaskID: ev.claim.TaskID, TaskRevision: ev.claim.TaskRevision, AcceptanceDigest: ev.claim.AcceptanceDigest, CriterionID: ev.claim.CriterionID, CheckID: ev.claim.CheckID, SlotDigest: ev.claim.SlotDigest,
		Check: projectVerificationSingleCheckReviewV1(ev), CheckPassed: ev.terminal.Outcome == "check_passed", Status: ev.terminal.Outcome, ReviewOnly: true}, nil
}
