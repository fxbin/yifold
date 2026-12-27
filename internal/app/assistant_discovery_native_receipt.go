// [INPUT]: 用户已复核的探索身份、冻结两阶段预算和独立 Journal。
// [OUTPUT]: 原身份独占耐久领取、阶段事实及单次传输冷读。
// [POS]: 不重派不补造。合成证明仅由明确注入的测试 Service 接受。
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
	"strings"

	"github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type discoveryNativeStageProof struct {
	ConfigFingerprint string `json:"config_fingerprint"`
	RoleID            string `json:"role_id"`
	Protocol          string `json:"protocol"`
	Model             string `json:"model"`
	InputCap          int    `json:"input_cap"`
	OutputCap         int    `json:"output_cap"`
	Synthetic         bool   `json:"synthetic,omitempty"`
}

type discoveryNativeReceipt struct {
	ReviewDigest     string                    `json:"review_digest"`
	PlanReviewDigest string                    `json:"plan_review_digest"`
	Planner          discoveryNativeStageProof `json:"planner"`
	Reviewer         discoveryNativeStageProof `json:"reviewer"`
}

func validNativeDiscoveryProof(p discoveryNativeStageProof, review bool) bool {
	return contract.ValidEvidenceDigest(p.ConfigFingerprint) &&
		p.RoleID == assistant.DiscoveryRole(review).ID &&
		p.Protocol != "" && providerKindForProtocol(p.Protocol) != "" &&
		safeDiscoveryPlanLabel(p.Model) && p.InputCap > 0 && p.InputCap <= sideSessionMaxInputTokens && p.OutputCap > 0 && p.OutputCap <= sideSessionMaxOutputTokens
}

func validNativeDiscoveryRef(r DiscoveryRun, proof discoveryNativeStageProof) bool {
	return assistantSessionID.MatchString(r.Session) && r.ID != "" && r.Config == proof.ConfigFingerprint
}

// 旧 CLI receipt 使用 nil marker，仍按原合同验证。
func verifyNativeDiscoveryReceipt(r DiscoveryReceipt) error {
	n := r.Native
	if n == nil {
		return nil
	}
	if r.Selection == nil || validateSelection(*r.Selection) != nil ||
		!studyID.MatchString(r.ID) || r.InputDigest != "sha256:"+strings.TrimPrefix(r.ID, "study_") ||
		!contract.ValidEvidenceDigest(r.SelectionConfirm) ||
		!contract.ValidEvidenceDigest(n.ReviewDigest) || !contract.ValidEvidenceDigest(n.PlanReviewDigest) ||
		n.ReviewDigest == n.PlanReviewDigest || r.InputDigest == n.ReviewDigest || r.InputDigest == n.PlanReviewDigest ||
		!validNativeDiscoveryProof(n.Planner, false) || !validNativeDiscoveryProof(n.Reviewer, true) ||
		n.Planner.ConfigFingerprint == n.Reviewer.ConfigFingerprint ||
		n.Planner.Protocol != n.Reviewer.Protocol || n.Planner.Model != n.Reviewer.Model ||
		n.Planner.InputCap != n.Reviewer.InputCap || n.Planner.OutputCap != n.Reviewer.OutputCap ||
		n.Planner.Synthetic != n.Reviewer.Synthetic {
		return ErrStateCorrupt
	}
	zero := DiscoveryRun{}
	hasPlanner := validNativeDiscoveryRef(r.Planner, n.Planner)
	hasReviewer := validNativeDiscoveryRef(r.Reviewer, n.Reviewer)
	if r.Planner != zero && !hasPlanner || r.Reviewer != zero && !hasReviewer ||
		hasPlanner && hasReviewer && (r.Planner.Session == r.Reviewer.Session || r.Planner.ID == r.Reviewer.ID) {
		return ErrStateCorrupt
	}
	switch r.Phase {
	case "proposal_started":
		if r.Planner != zero || r.Reviewer != zero {
			return ErrStateCorrupt
		}
	case "proposal_stopped":
		if r.Reviewer != zero {
			return ErrStateCorrupt
		}
	case "proposal_complete", "challenge_started":
		if !hasPlanner || r.Reviewer != zero {
			return ErrStateCorrupt
		}
	case "challenge_stopped":
		if !hasPlanner {
			return ErrStateCorrupt
		}
	case "challenge_complete", "awaiting_choice", "dismissed", "adopting", "adopted":
		if !hasPlanner || !hasReviewer {
			return ErrStateCorrupt
		}
	default:
		return ErrStateCorrupt
	}
	return nil
}

// The original study receipt is itself the one-time claim. Never remove a
// partial O_EXCL file, even if syncing or read-back fails.
func saveNativeDiscoveryClaim(root *os.Root, name string, r DiscoveryReceipt) error {
	if r.Native == nil || name != r.ID+".json" || r.Phase != "proposal_started" ||
		!validDiscoveryChoice(r) || r.Pick != 0 || r.TaskID != "" || r.WorkspaceHash != "" ||
		verifyNativeDiscoveryReceipt(r) != nil {
		return ErrStateCorrupt
	}
	_, err := writeAssistantProbeRecord(root, name, r)
	return err
}

func validNativeDiscoveryTransition(old, next DiscoveryReceipt) bool {
	if old.ID != next.ID || old.InputDigest != next.InputDigest ||
		old.SelectionConfirm != next.SelectionConfirm || !reflect.DeepEqual(old.Selection, next.Selection) ||
		!reflect.DeepEqual(old.Native, next.Native) || old.Native == nil ||
		old.TaskID != "" || next.TaskID != "" || old.Pick != 0 || next.Pick != 0 ||
		old.WorkspaceHash != "" || next.WorkspaceHash != "" ||
		!validDiscoveryChoice(old) || !validDiscoveryChoice(next) ||
		old.Planner != (DiscoveryRun{}) && old.Planner != next.Planner ||
		old.Reviewer != (DiscoveryRun{}) && old.Reviewer != next.Reviewer {
		return false
	}
	switch old.Phase {
	case "proposal_started":
		return next.Phase == "proposal_started" || next.Phase == "proposal_complete" || next.Phase == "proposal_stopped"
	case "proposal_complete":
		return next.Phase == "challenge_started"
	case "challenge_started":
		return next.Phase == "challenge_complete" || next.Phase == "challenge_stopped"
	case "challenge_complete":
		return next.Phase == "awaiting_choice"
	}
	return false
}

// Only the original claim may progress. The caller owns the same study lock.
func saveNativeDiscoveryCheckpoint(root *os.Root, name string, r DiscoveryReceipt) error {
	if name != r.ID+".json" || verifyNativeDiscoveryReceipt(r) != nil {
		return ErrStateCorrupt
	}
	old, _, err := readAssistantProbeRecord[DiscoveryReceipt](root, name)
	if err != nil || verifyNativeDiscoveryReceipt(old) != nil || !validNativeDiscoveryTransition(old, r) {
		return errors.Join(ErrStateCorrupt, err)
	}
	if err = saveCheckpoint(root, name, r); err != nil {
		return err
	}
	if err = syncAssistantProbeDir(root); err != nil {
		return err
	}
	latest, _, err := readAssistantProbeRecord[DiscoveryReceipt](root, name)
	if err != nil || !reflect.DeepEqual(latest, r) {
		return errors.Join(ErrStateCorrupt, err)
	}
	return nil
}

type nativeDiscoveryJournalProof struct {
	attempt           domain.AttemptID
	started, finished domain.Event
	usage             ports.Usage
}

// Inspect actual events rather than the already projected final text. Core
// may have completed with estimated usage; that is deliberately not enough.
func nativeDiscoveryJournalEvidence(events []domain.Event, p discoveryNativeStageProof) (nativeDiscoveryJournalProof, error) {
	var out nativeDiscoveryJournalProof
	var response string
	var assistantText string
	var finalText string
	var opened, closed *domain.TurnID
	var openedCount, closedCount, messageCount, completedCount int
	var verificationID string
	var verificationDone bool
	for _, e := range events {
		switch e.Type {
		case domain.EventRunCreated, domain.EventRunStarted:
		case domain.EventTurnOpened:
			openedCount++
			opened = e.TurnID
		case domain.EventModelRequestStarted:
			var started struct {
				Provider string `json:"provider"`
				Model    string `json:"model"`
			}
			if out.started.Seq != 0 || e.AttemptID == nil || !assistantProbeAttemptID.MatchString(string(*e.AttemptID)) ||
				e.TurnID == nil || json.Unmarshal(e.Payload, &started) != nil ||
				started.Provider != providerKindForProtocol(p.Protocol) || started.Model != p.Model {
				return nativeDiscoveryJournalProof{}, ErrStateCorrupt
			}
			out.started = e
			out.attempt = *e.AttemptID
		case domain.EventModelResponseFinished:
			var finished struct {
				Text       string           `json:"text"`
				ToolCalls  []ports.ToolCall `json:"tool_calls"`
				Usage      *ports.Usage     `json:"usage"`
				Estimated  bool             `json:"usage_estimated"`
				StopReason string           `json:"stop_reason"`
			}
			if out.finished.Seq != 0 || out.started.Seq == 0 || e.AttemptID == nil || *e.AttemptID != out.attempt ||
				e.TurnID == nil || *e.TurnID != *out.started.TurnID || e.Seq <= out.started.Seq ||
				json.Unmarshal(e.Payload, &finished) != nil || len(finished.ToolCalls) != 0 || finished.Estimated ||
				finished.Usage == nil || finished.Usage.PromptTokens <= 0 || finished.Usage.CompletionTokens <= 0 ||
				finished.Usage.PromptTokens > p.InputCap || finished.Usage.CompletionTokens > p.OutputCap ||
				finished.Usage.TotalTokens < finished.Usage.PromptTokens || finished.Usage.TotalTokens-finished.Usage.PromptTokens != finished.Usage.CompletionTokens ||
				strings.TrimSpace(finished.Text) == "" || finished.StopReason != strictAssistantProbeStops(p.Protocol, 2) {
				return nativeDiscoveryJournalProof{}, ErrStateCorrupt
			}
			out.finished = e
			out.usage = *finished.Usage
			response = finished.Text
		case domain.EventAssistantMessageAppended:
			var message domain.AssistantMessagePayload
			messageCount++
			if e.TurnID == nil || out.finished.TurnID == nil || *e.TurnID != *out.finished.TurnID || json.Unmarshal(e.Payload, &message) != nil {
				return nativeDiscoveryJournalProof{}, ErrStateCorrupt
			}
			assistantText = message.Text
		case domain.EventVerificationStarted:
			// Core records an explicit unverified terminal for a text-only
			// assistant with zero verification commands; this is not an action.
			var started struct {
				ID       string `json:"verification_id"`
				Mutation uint64 `json:"last_mutation_seq"`
			}
			if verificationID != "" || e.TurnID == nil || out.finished.TurnID == nil || *e.TurnID != *out.finished.TurnID ||
				json.Unmarshal(e.Payload, &started) != nil || started.ID == "" || started.Mutation != 0 {
				return nativeDiscoveryJournalProof{}, ErrStateCorrupt
			}
			verificationID = started.ID
		case domain.EventVerificationFinished:
			var finished domain.VerificationFinishedPayload
			if verificationID == "" || verificationDone || e.TurnID == nil || out.finished.TurnID == nil || *e.TurnID != *out.finished.TurnID ||
				json.Unmarshal(e.Payload, &finished) != nil || finished.VerificationID != verificationID || finished.OK {
				return nativeDiscoveryJournalProof{}, ErrStateCorrupt
			}
			verificationDone = true
		case domain.EventTurnClosed:
			closedCount++
			closed = e.TurnID
			var closePayload domain.TurnClosedPayload
			if json.Unmarshal(e.Payload, &closePayload) != nil || closePayload.Outcome != "final" {
				return nativeDiscoveryJournalProof{}, ErrStateCorrupt
			}
		case domain.EventRunCompleted:
			var final domain.RunCompletedPayload
			completedCount++
			if json.Unmarshal(e.Payload, &final) != nil {
				return nativeDiscoveryJournalProof{}, ErrStateCorrupt
			}
			finalText = final.FinalResponse
		default:
			// No tool operations, resumes, verification commands, indirect work, or
			// unreviewed extra actions may hide in a completed text-only stage.
			return nativeDiscoveryJournalProof{}, ErrStateCorrupt
		}
	}
	if len(events) == 0 || events[len(events)-1].Type != domain.EventRunCompleted ||
		out.started.Seq == 0 || out.finished.Seq == 0 || openedCount != 1 || closedCount != 1 ||
		messageCount != 1 || completedCount != 1 || !verificationDone || opened == nil || closed == nil ||
		*opened != *out.started.TurnID || *closed != *out.started.TurnID ||
		response != assistantText || response != finalText {
		return nativeDiscoveryJournalProof{}, ErrStateCorrupt
	}
	return out, nil
}

func readNativeDiscoveryWire(root *os.Root, name string, dst any) error {
	raw, err := readAssistantProbeBytes(root, name)
	if err != nil || json.Unmarshal(raw, dst) != nil {
		return errors.Join(ErrStateCorrupt, err)
	}
	canonical, err := json.Marshal(dst)
	if err != nil || !bytes.Equal(raw, canonical) {
		return ErrStateCorrupt
	}
	return nil
}

func nativeDiscoveryWireCount(root *os.Root) bool {
	dir, err := root.Open(".")
	if err != nil {
		return false
	}
	defer dir.Close()
	records, err := dir.ReadDir(3)
	return err == nil && len(records) == 2
}

// Unlike openModelSends this never creates a directory. A successful HTTP
// header observation is not a receipt of provider billing.
func verifyNativeDiscoveryWire(dir string, ref DiscoveryRun, p discoveryNativeStageProof, j nativeDiscoveryJournalProof) error {
	base, baseInfo, err := openAssistantProbeRoot(dir)
	if err != nil {
		return errors.Join(ErrStateCorrupt, err)
	}
	defer base.Close()
	root, info, err := openAssistantProbeChild(base, modelSendsDir)
	if err != nil {
		return errors.Join(ErrStateCorrupt, err)
	}
	defer root.Close()
	prefix := fmt.Sprintf("%x", sha256.Sum256([]byte(j.attempt)))
	var intent modelSendIntent
	var observation modelHTTPObservation
	if !nativeDiscoveryWireCount(root) ||
		readNativeDiscoveryWire(root, prefix+".intent.json", &intent) != nil ||
		readNativeDiscoveryWire(root, prefix+".http.json", &observation) != nil ||
		intent.Attempt != j.attempt || intent.Run != ref.ID || intent.Protocol != p.Protocol ||
		intent.Remaining != p.OutputCap || !contract.ValidEvidenceDigest(intent.BodySHA256) || intent.PersonalContextDigest != "" ||
		observation.Attempt != j.attempt || observation.Status < 200 || observation.Status >= 300 ||
		intent.At.IsZero() || observation.At.IsZero() ||
		intent.At.Before(j.started.OccurredAt) || observation.At.Before(intent.At) ||
		observation.At.After(j.finished.OccurredAt) ||
		!probeRootCurrent(base, dir, baseInfo) || !probeChildCurrent(base, root, modelSendsDir, info) ||
		!nativeDiscoveryWireCount(root) {
		return ErrStateCorrupt
	}
	return nil
}

func (s Service) readNativeDiscoveryStageProof(ctx context.Context, state string, ref DiscoveryRun, p discoveryNativeStageProof, allowSynthetic bool) (out nativeDiscoveryJournalProof, err error) {
	review := p.RoleID == assistant.DiscoveryRole(true).ID
	if !validNativeDiscoveryProof(p, review) || !validNativeDiscoveryRef(ref, p) || p.Synthetic && (!allowSynthetic || s.NewProvider == nil) {
		return nativeDiscoveryJournalProof{}, ErrStateCorrupt
	}
	root, err := assistantRoot(state)
	if err != nil {
		return nativeDiscoveryJournalProof{}, err
	}
	dir, hash, err := assistantStorage(root, ref.Session)
	if err != nil {
		return nativeDiscoveryJournalProof{}, err
	}
	journal, err := openReadOnlyJournalContext(ctx, dir, hash)
	if err != nil {
		return nativeDiscoveryJournalProof{}, err
	}
	defer func() { err = errors.Join(err, journal.Close()) }()
	err = journal.WithRunReadSnapshot(ctx, func(snapshot *sqlite.RunReadSnapshot) error {
		ids, err := snapshot.RunIDs(ctx)
		if err != nil || len(ids) != 1 || ids[0] != ref.ID {
			return errors.Join(ErrStateCorrupt, err)
		}
		events, err := snapshot.Load(ctx, ref.ID)
		if err != nil {
			return err
		}
		r, err := domain.Replay(events)
		if err != nil || r.ID != ref.ID || r.SessionID != ref.Session || r.WorkspaceHash != hash ||
			r.PrevRunID != "" || r.ParentRunID != "" || r.ForkSource != nil || r.State != domain.RunCompleted ||
			r.ConfigFingerprint != ref.Config || r.LastMutationSeq != 0 {
			return errors.Join(ErrStateCorrupt, err)
		}
		if err = checkRunArtifactReferences(events, dir, hash); err != nil {
			return err
		}
		manifest, err := runManifest(events, r, dir, hash)
		if err != nil || manifest.Preset != config.PresetAssistant || manifest.AgentDigest != assistant.DiscoveryRole(review).Fingerprint() ||
			manifest.Provider.Model != p.Model || manifest.Provider.Kind != providerKindForProtocol(p.Protocol) ||
			manifest.ConfigFingerprint != ref.Config || manifest.Verification.Commands != 0 {
			return errors.Join(ErrStateCorrupt, err)
		}
		proof, err := nativeDiscoveryJournalEvidence(events, p)
		if err != nil {
			return err
		}
		if !p.Synthetic {
			if err = verifyNativeDiscoveryWire(dir, ref, p, proof); err != nil {
				return err
			}
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		out = proof
		return nil
	})
	if err != nil {
		return nativeDiscoveryJournalProof{}, err
	}
	return out, nil
}

func (s Service) verifyNativeDiscoveryStage(ctx context.Context, state string, ref DiscoveryRun, p discoveryNativeStageProof, allowSynthetic bool) error {
	_, err := s.readNativeDiscoveryStageProof(ctx, state, ref, p, allowSynthetic)
	return err
}
