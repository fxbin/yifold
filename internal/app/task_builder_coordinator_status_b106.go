package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// TaskBuilderCoordinatorStatusV1 reports only locally observed records for an
// original review. Absence is not permission to send or a remote outcome.
type TaskBuilderCoordinatorStatusV1 struct {
	Status                   string                                      `json:"status"`
	AttemptID                domain.AttemptID                            `json:"attempt_id"`
	ReviewDigest             string                                      `json:"review_digest"`
	WorkspaceHash            string                                      `json:"workspace_hash"`
	TaskID                   TaskID                                      `json:"task_id"`
	TaskRevision             uint64                                      `json:"task_revision"`
	ClaimObserved            bool                                        `json:"claim_observed"`
	SendIntentObserved       bool                                        `json:"send_intent_observed"`
	HTTPObserved             bool                                        `json:"http_observed"`
	HTTPStatus               *int                                        `json:"http_status,omitempty"`
	CandidateReceiptObserved bool                                        `json:"candidate_receipt_observed"`
	CandidateDigest          string                                      `json:"candidate_digest,omitempty"`
	FailureObservation       *TaskBuilderCoordinatorFailureObservationV1 `json:"failure_observation,omitempty"`
}

func validCoordinatorHistoricalReviewForStatusV1(v TaskBuilderCoordinatorReviewV1, expected string) bool {
	d, e := taskCoordinatorReviewDigestV1(v)
	if e != nil || !contract.ValidEvidenceDigest(expected) || d != expected || v.ReviewDigest != expected ||
		v.Mode != taskCoordinatorModeV1 || !taskCoordinatorAttemptIDV1.MatchString(string(v.AttemptID)) ||
		!acceptedJoinTaskIDV1.MatchString(string(v.TaskID)) || v.TaskRevision < 1 || v.TaskRevision > 1<<53-1 ||
		!taskCoordinatorSaveTimeV1(v.ReviewedAt, v.ValidUntil, time.Time{}, false) ||
		v.Protocol != config.ProtocolOpenAIChatCompletions || !taskCoordinatorTopologyModesValidV1(v.StrictFourNodeSchema, v.FixedTopologyText) ||
		v.Instructions != taskCoordinatorInstructionsForModesV1(v.PreserveReviewedPaths, v.StrictFourNodeSchema, v.FixedTopologyText) ||
		!taskCoordinatorWallOptionValidV1(v.RequestedMaxWallSeconds) ||
		v.RequestedMaxWallSeconds != 0 && v.RequestedMaxWallSeconds != v.Budget.MaxWallSeconds {
		return false
	}
	for _, d := range []string{v.WorkspaceHash, v.ScopeDigest, v.TaskDigest, v.AcceptanceDigest, v.IntentDigest, v.ConfigFingerprint, v.AdmissionDigest} {
		if !contract.ValidEvidenceDigest(d) {
			return false
		}
	}
	intent, e := taskCoordinatorIntentV1(v.Goal, v.Criteria)
	b := v.Budget
	return e == nil && intent == v.Intent && taskCoordinatorSHA256V1([]byte(intent)) == v.IntentDigest &&
		b.MaxRequests == 1 && b.MaxInputTokens >= 1 && b.MaxInputTokens <= 24000 &&
		b.MaxPromptTokens >= 1 && b.MaxPromptTokens <= b.MaxInputTokens &&
		taskCoordinatorHistoricalOutputValidV1(v.RequestedMaxOutputTokens, b.MaxOutputTokens) && b.MaxWallSeconds >= 1 && b.MaxWallSeconds <= 120
}

func coordinatorStatusRecordV1(root *os.Root, id domain.AttemptID, suffix string) (taskCoordinatorSavePinnedRecordV1, bool, error) {
	name := taskCoordinatorRecordNameV1(id, suffix)
	if taskCoordinatorSaveAbsentV1(root, name) {
		return taskCoordinatorSavePinnedRecordV1{name: name}, false, nil
	}
	rec, e := taskCoordinatorSaveReadRecordV1(root, name)
	return rec, e == nil, e
}
func coordinatorStatusExactJSONV1[T any](raw []byte, canonical bool) (T, error) {
	var v T
	if json.Unmarshal(raw, &v) != nil {
		return v, ErrStateCorrupt
	}
	var encoded []byte
	var e error
	if canonical {
		encoded, e = canonicaljson.Marshal(v)
	} else {
		encoded, e = json.Marshal(v)
	}
	if e != nil || !bytes.Equal(raw, encoded) {
		return v, ErrStateCorrupt
	}
	return v, nil
}

// ReadTaskBuilderCoordinatorStatusV1 is metadata-only, never reads current Task
// content/config/credentials, never creates directories, consumes or recovers work.
func (Service) ReadTaskBuilderCoordinatorStatusV1(ctx context.Context, scope TaskScope, original TaskBuilderCoordinatorReviewV1, expected string) (TaskBuilderCoordinatorStatusV1, error) {
	var zero TaskBuilderCoordinatorStatusV1
	if ctx == nil || ctx.Err() != nil || !validCoordinatorHistoricalReviewForStatusV1(original, expected) {
		return zero, ErrTaskConflict
	}
	// Ignore live configuration entirely. Workspace identity is physical and
	// path-based; these read-only facts are bound to the original sealed claim.
	scope.Config = config.Defaults()
	s, _, e := taskCoordinatorScopeV1(scope)
	if e != nil || original.Workspace != s.scope.Workspace || original.WorkspaceHash != s.hash || original.ScopeDigest != s.digest {
		return zero, ErrTaskConflict
	}
	out := TaskBuilderCoordinatorStatusV1{Status: "unconfirmed", AttemptID: original.AttemptID, ReviewDigest: expected, WorkspaceHash: s.hash, TaskID: original.TaskID, TaskRevision: original.TaskRevision}
	h, e := openTaskCoordinatorSendRootModeV1(s, false)
	if errors.Is(e, os.ErrNotExist) {
		root, re := os.OpenRoot(s.scope.StateDir)
		if re != nil {
			return zero, ErrTaskConflict
		}
		defer root.Close()
		info, re := root.Stat(".")
		if re != nil || !os.SameFile(info, s.stateInfo) || !taskCoordinatorSaveAbsentV1(root, modelSendsDir) || !s.unchanged() || ctx.Err() != nil {
			return zero, ErrTaskConflict
		}
		out.Status = "not_observed"
		return out, nil
	}
	if e != nil {
		return zero, ErrTaskConflict
	}
	defer h.close()
	suffixes := []string{taskCoordinatorClaimSuffixV1, "intent", "http", taskCoordinatorResultSuffixV1, taskCoordinatorFailureSuffixV1}
	records := make([]taskCoordinatorSavePinnedRecordV1, len(suffixes))
	present := make([]bool, len(suffixes))
	for i, suffix := range suffixes {
		records[i], present[i], e = coordinatorStatusRecordV1(h.sends, original.AttemptID, suffix)
		if e != nil {
			return zero, ErrTaskConflict
		}
	}
	if !present[0] {
		if present[1] || present[2] || present[3] || present[4] {
			return zero, ErrStateCorrupt
		}
		out.Status = "not_observed"
	} else {
		expectedClaim := taskCoordinatorClaimOfV1(original)
		raw, e := canonicaljson.Marshal(expectedClaim)
		if e != nil || !bytes.Equal(raw, records[0].raw) {
			return zero, ErrStateCorrupt
		}
		out.ClaimObserved = true
		if present[1] {
			intent, e := coordinatorStatusExactJSONV1[modelSendIntent](records[1].raw, false)
			reviewed, _ := time.Parse(time.RFC3339Nano, original.ReviewedAt)
			validUntil, _ := time.Parse(time.RFC3339Nano, original.ValidUntil)
			if e != nil || intent.Attempt != original.AttemptID || intent.Run != "" || intent.Protocol != original.Protocol ||
				!contract.ValidEvidenceDigest(intent.BodySHA256) || intent.Remaining != original.Budget.MaxOutputTokens ||
				intent.PersonalContextDigest != "" || intent.At.IsZero() || intent.At.Before(reviewed) || !intent.At.Before(validUntil) {
				return zero, ErrStateCorrupt
			}
			out.SendIntentObserved = true
			if present[2] {
				http, e := coordinatorStatusExactJSONV1[modelHTTPObservation](records[2].raw, false)
				if e != nil || http.Attempt != original.AttemptID || http.At.IsZero() || http.At.Before(intent.At) ||
					(http.Status != 0 && (http.Status < 100 || http.Status > 599)) {
					return zero, ErrStateCorrupt
				}
				out.HTTPObserved = true
				out.HTTPStatus = &http.Status
			}
		} else if present[2] {
			return zero, ErrStateCorrupt
		}
		if present[3] {
			if present[4] {
				return zero, ErrStateCorrupt
			}
			v, e := coordinatorStatusExactJSONV1[taskCoordinatorReceiptV1](records[3].raw, true)
			if e != nil || v.Claim != expectedClaim || !contract.ValidEvidenceDigest(v.CandidateDigest) || !contract.ValidEvidenceDigest(v.ProposalSHA256) ||
				v.ProposalBytes < 1 || v.ProposalBytes > workflow.BuilderProposalLimit || v.PromptTokens < 1 || v.PromptTokens > original.Budget.MaxPromptTokens ||
				v.CompletionTokens < 1 || v.CompletionTokens > original.Budget.MaxOutputTokens || v.TotalTokens != v.PromptTokens+v.CompletionTokens {
				return zero, ErrStateCorrupt
			}
			out.CandidateReceiptObserved = true
			out.CandidateDigest = v.CandidateDigest
			out.Status = "candidate_receipt_observed"
		}
		if present[4] {
			obs, re := readTaskBuilderCoordinatorFailureV1(ctx, h, original)
			if re != nil || obs == nil {
				return zero, ErrStateCorrupt
			}
			// Bind the projection to the first pinned bytes as well as the independent cold read.
			projected, pe := canonicaljson.Marshal(taskCoordinatorFailureReceiptV1{Claim: expectedClaim, Observation: *obs})
			if pe != nil || !bytes.Equal(projected, records[4].raw) {
				return zero, ErrStateCorrupt
			}
			out.FailureObservation = obs
		}
	}
	for i, record := range records {
		if present[i] {
			if !record.same(h.sends) {
				return zero, ErrTaskConflict
			}
		} else if !taskCoordinatorSaveAbsentV1(h.sends, record.name) {
			return zero, ErrTaskConflict
		}
	}
	if !h.anchored() || !s.unchanged() || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	// Ensure no path was used as a fallback or derived from actual credentials.
	if filepath.Clean(original.Workspace) != original.Workspace {
		return zero, ErrTaskConflict
	}
	return out, nil
}
