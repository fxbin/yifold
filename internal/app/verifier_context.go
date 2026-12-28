// [INPUT]: 共享验证开始记录。依赖终态 Run Journal、冻结验收合同与工作区制品。
// [OUTPUT]: 提供只读验证的目标版本、标准正文与有界制品引用。
// [POS]: 由应用层从宿主事实构造上下文，不读 Worker 会话正文。

// 本文件构造独立验证器的目标上下文。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	verifyview "github.com/fxbin/yifold/internal/app/internal/verification"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	verifierContextMaxArtifacts = 32
	verifierContextMaxBytes     = 128 << 10
)

// ErrVerifierTarget 表示目标 Run 的身份、终态或制品无法核验。
var ErrVerifierTarget = errors.New("verification target is invalid")

// verifierContext 只包含宿主可追溯的目标与验收输入。
type verifierContext struct {
	TargetRunID            domain.RunID                   `json:"target_run_id"`
	TerminalSequence       uint64                         `json:"terminal_sequence"`
	TargetVersion          string                         `json:"target_version"`
	WorkspaceObservation   string                         `json:"workspace_observation"`
	AcceptanceDigest       string                         `json:"acceptance_digest"`
	Criteria               []contract.AcceptanceCriterion `json:"criteria"`
	ProgramCriteria        []contract.CriterionEvidence   `json:"program_criteria,omitempty"`
	Artifacts              []verifierArtifact             `json:"artifacts"`
	ArtifactsLimited       bool                           `json:"artifacts_limited"`
	HumanReconciledPatches []verifierReconciledPatch      `json:"human_reconciled_patches,omitempty"`
}

// verifierArtifact 将制品引用锚定到目标 Journal 的具体事件。
type verifierArtifact struct {
	RunID         domain.RunID     `json:"run_id"`
	EventSequence uint64           `json:"event_sequence"`
	EventType     domain.EventType `json:"event_type"`
	Path          string           `json:"path,omitempty"`
	Ref           contract.Ref     `json:"ref"`
}

// verifierReconciledPatch 是人工观察原工作区补丁已生效的历史锚点，不是工具成功回执。
// 独立审查仍须实际完整读取路径；不传递人工备注、外部证据正文或工具参数。
type verifierReconciledPatch struct {
	RunID               domain.RunID       `json:"run_id"`
	OperationID         domain.OperationID `json:"operation_id"`
	StartedSequence     uint64             `json:"started_sequence"`
	StartedEventHash    string             `json:"started_event_hash"`
	ReconciledSequence  uint64             `json:"reconciled_sequence"`
	ReconciledEventHash string             `json:"reconciled_event_hash"`
	Path                string             `json:"path"`
	PlannedAfterSHA256  string             `json:"planned_after_sha256"`
	Observation         string             `json:"observation"`
}

// verifierHumanReconciledPatches 仅投影已由调用者回放核验的原历史中的同 Run、
// Op、Turn 工作区补丁人工对账事实。不构造 ResultRef，不补写任何事件。
func verifierHumanReconciledPatches(events []domain.Event) ([]verifierReconciledPatch, error) {
	type key struct {
		run domain.RunID
		op  domain.OperationID
	}
	type pair struct {
		start, reconcile               domain.Event
		startSeen, conflictingTerminal bool
	}
	pairs := make(map[key]*pair)
	var ordered []key
	bad := fmt.Errorf("%w: reconciled patch history is not confirmed", ErrVerifierTarget)
	for _, ev := range events {
		if ev.Type != domain.EventOperationReconciled {
			continue
		}
		if ev.OperationID == nil || ev.RunID == "" {
			return nil, bad
		}
		k := key{ev.RunID, *ev.OperationID}
		if pairs[k] != nil {
			return nil, bad
		}
		pairs[k] = &pair{reconcile: ev}
		ordered = append(ordered, k)
	}
	if len(ordered) == 0 {
		return nil, nil
	}
	for _, ev := range events {
		if ev.OperationID == nil {
			continue
		}
		if p := pairs[key{ev.RunID, *ev.OperationID}]; p != nil {
			switch ev.Type {
			case domain.EventOperationStarted:
				if p.startSeen {
					return nil, bad
				}
				p.startSeen, p.start = true, ev
			case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled:
				p.conflictingTerminal = true
			}
		}
	}
	var rows []verifierReconciledPatch
	for _, k := range ordered {
		p := pairs[k]
		start, rec := p.start, p.reconcile
		if p.conflictingTerminal || start.Seq == 0 || start.Seq >= rec.Seq || !contract.ValidEvidenceDigest(start.WorkspaceHash) ||
			start.WorkspaceHash != rec.WorkspaceHash || start.TurnID == nil || rec.TurnID == nil || *start.TurnID != *rec.TurnID ||
			!contract.ValidEvidenceDigest("sha256:"+start.EventHash) || !contract.ValidEvidenceDigest("sha256:"+rec.EventHash) || start.EventHash == rec.EventHash {
			return nil, bad
		}
		var planned struct {
			ToolName        string `json:"tool_name"`
			SideEffectClass string `json:"side_effect_class"`
			PlannedPath     string `json:"planned_path"`
			PlannedBefore   string `json:"planned_before"`
			PlannedAfter    string `json:"planned_after"`
		}
		if json.Unmarshal(start.Payload, &planned) != nil {
			return nil, bad
		}
		if planned.ToolName != "apply_patch" {
			continue
		} // 不解释外部进程或其他操作的结果
		if planned.SideEffectClass != "workspace" {
			return nil, bad
		}
		var result struct{ Verdict, Actor string }
		if json.Unmarshal(rec.Payload, &result) != nil || result.Actor != "human" {
			return nil, bad
		}
		switch result.Verdict {
		case "not_applied", "applied_failure", "abort_run":
			continue
		case "applied_success":
		default:
			return nil, bad
		}
		// 删除后的 absent 不是可读文件摘要；保留原审查拒绝语义。
		if planned.PlannedAfter == "absent" {
			continue
		}
		path := planned.PlannedPath
		if len(path) == 0 || len(path) > 1024 || !utf8.ValidString(path) || !filepath.IsLocal(path) || path == "." ||
			filepath.ToSlash(filepath.Clean(path)) != path || strings.Contains(path, "\\") ||
			strings.ContainsFunc(path, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) ||
			string(contract.Redact([]byte(path))) != path || !contract.ValidEvidenceDigest(planned.PlannedAfter) ||
			(planned.PlannedBefore != "absent" && !contract.ValidEvidenceDigest(planned.PlannedBefore)) ||
			!contract.ValidAcceptanceIdentifier(string(k.run)) || !contract.ValidAcceptanceIdentifier(string(k.op)) ||
			string(contract.Redact([]byte(k.run))) != string(k.run) || string(contract.Redact([]byte(k.op))) != string(k.op) ||
			len(rows) >= verifierContextMaxArtifacts {
			return nil, bad
		}
		rows = append(rows, verifierReconciledPatch{k.run, k.op, start.Seq, start.EventHash, rec.Seq, rec.EventHash, path, planned.PlannedAfter, "human_applied_success_not_tool_receipt"})
	}
	return rows, nil
}

// loadVerifierContext 复核目标归属和终态，收集已归档制品及冻结标准正文。
func loadVerifierContext(ctx context.Context, journal ports.Journal, workspaceHash, workspaceObservation string, request VerifierRequest) (verifierContext, error) {
	criteria, err := verifierCriteria(request)
	if err != nil {
		return verifierContext{}, err
	}
	events, err := journal.Load(ctx, request.TargetRunID)
	if err != nil {
		return verifierContext{}, fmt.Errorf("%w: %w", ErrVerifierTarget, err)
	}
	target, err := domain.Replay(events)
	if err != nil {
		return verifierContext{}, fmt.Errorf("%w: replay: %w", ErrVerifierTarget, err)
	}
	if target.ID != request.TargetRunID || target.WorkspaceHash != workspaceHash {
		return verifierContext{}, fmt.Errorf("%w: run is missing or belongs to another workspace", ErrVerifierTarget)
	}
	if target.State != domain.RunCompleted && target.State != domain.RunFailed {
		return verifierContext{}, fmt.Errorf("%w: run is not a completed or failed execution", ErrVerifierTarget)
	}
	terminal := events[len(events)-1]
	if terminal.Type != domain.EventRunCompleted && terminal.Type != domain.EventRunFailed {
		return verifierContext{}, fmt.Errorf("%w: run has no terminal anchor at its chain head", ErrVerifierTarget)
	}
	program, err := verifierProgramContext(events, target, workspaceObservation, request, workspaceHash)
	if err != nil {
		return verifierContext{}, err
	}
	artifacts, limited, err := verifierTargetArtifacts(events, manifestArtifactRoot(request.StateDir, workspaceHash))
	if err != nil {
		return verifierContext{}, fmt.Errorf("%w: %w", ErrVerifierTarget, err)
	}
	return verifierContext{
		TargetRunID: target.ID, TerminalSequence: terminal.Seq, TargetVersion: terminal.EventHash,
		WorkspaceObservation: workspaceObservation, AcceptanceDigest: request.Acceptance.Digest,
		Criteria: criteria, ProgramCriteria: program, Artifacts: artifacts, ArtifactsLimited: limited,
	}, nil
}

// verifierProgramContext 核对历史工作区观察及冻结合同，并只传标准级检查状态。
func verifierProgramContext(events []domain.Event, target domain.RunProjection, current string, request VerifierRequest, hash string) ([]contract.CriterionEvidence, error) {
	if target.LastVerificationSeq == 0 {
		return nil, fmt.Errorf("%w: run has no verifiable workspace version", ErrVerifierTarget)
	}
	index := int(target.LastVerificationSeq - 1)
	finish := events[index]
	var payload domain.VerificationFinishedPayload
	if finish.TurnID == nil || json.Unmarshal(finish.Payload, &payload) != nil || payload.VerificationID == "" {
		return nil, fmt.Errorf("%w: run has no bound verification finish", ErrVerifierTarget)
	}
	start, found := verifyview.FindStart(events, index, *finish.TurnID, payload.VerificationID)
	if !found || start.WorkspaceObservation == "" || start.LastMutationSeq != target.LastMutationSeq ||
		(payload.WorkspaceObservation != "" && payload.WorkspaceObservation != start.WorkspaceObservation) {
		return nil, fmt.Errorf("%w: run verification version is missing or stale", ErrVerifierTarget)
	}
	if current != start.WorkspaceObservation {
		return nil, fmt.Errorf("%w: workspace differs from the target run version", ErrVerifierTarget)
	}
	if start.PlanRef == nil {
		return nil, fmt.Errorf("%w: run has no frozen verification plan", ErrVerifierTarget)
	}
	content, err := readArtifactContent(manifestArtifactRoot(request.StateDir, hash), *start.PlanRef)
	if err != nil {
		return nil, fmt.Errorf("%w: read frozen verification plan: %w", ErrVerifierTarget, err)
	}
	var plan contract.VerificationPlanSpec
	if json.Unmarshal(content, &plan) != nil || plan.Version != contract.VerificationPlanVersion ||
		plan.VerificationID != payload.VerificationID || plan.LastMutationSeq != target.LastMutationSeq ||
		plan.ConfigFingerprint != target.ConfigFingerprint || plan.CommandsFingerprint != start.CommandsFingerprint {
		return nil, fmt.Errorf("%w: verification plan does not match the target journal", ErrVerifierTarget)
	}
	if plan.Acceptance == nil || plan.Acceptance.Validate() != nil || plan.Acceptance.Digest != request.Acceptance.Digest {
		return nil, fmt.Errorf("%w: frozen acceptance contract does not match the request", ErrVerifierTarget)
	}
	if len(payload.EvidenceRef) == 0 {
		return nil, nil
	}
	evidence, err := acceptanceEvidenceFromRun(events, finish.Seq, request.StateDir, hash, request.Acceptance)
	if err != nil || evidence == nil {
		return nil, fmt.Errorf("%w: target acceptance evidence cannot be bound", ErrVerifierTarget)
	}
	return evidence.Criteria, nil
}

// verifierTargetArtifacts 只选择已执行的变更结果和程序验证证据。事件中的
// 预览、模型文本、请求参数、配置与规约正文均不进入提示。
func verifierTargetArtifacts(events []domain.Event, root string) ([]verifierArtifact, bool, error) {
	started := make(map[domain.OperationID]string)
	var candidates []verifierArtifact
	for _, event := range events {
		var payload struct {
			SideEffectClass string        `json:"side_effect_class"`
			PlannedPath     string        `json:"planned_path"`
			ResultRef       *contract.Ref `json:"result_ref"`
			EvidenceRef     *contract.Ref `json:"evidence_ref"`
		}
		switch event.Type {
		case domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventVerificationFinished:
			if err := json.Unmarshal(event.Payload, &payload); err != nil {
				return nil, false, fmt.Errorf("decode artifact source event %d: %w", event.Seq, err)
			}
		default:
			continue
		}
		switch event.Type {
		case domain.EventOperationStarted:
			if payload.SideEffectClass == "workspace" || payload.SideEffectClass == "process" {
				started[*event.OperationID] = payload.PlannedPath
			}
		case domain.EventOperationSucceeded:
			path, ok := started[*event.OperationID]
			if ok && payload.ResultRef != nil {
				candidates = append(candidates, verifierArtifact{RunID: event.RunID, EventSequence: event.Seq, EventType: event.Type, Path: path, Ref: *payload.ResultRef})
			}
		case domain.EventVerificationFinished:
			if payload.EvidenceRef != nil {
				candidates = append(candidates, verifierArtifact{RunID: event.RunID, EventSequence: event.Seq, EventType: event.Type, Ref: *payload.EvidenceRef})
			}
		}
	}
	refs := make([]verifierArtifact, 0, min(len(candidates), verifierContextMaxArtifacts))
	seen := make(map[string]bool, len(refs))
	for index := len(candidates) - 1; index >= 0; index-- {
		candidate := candidates[index]
		if seen[candidate.Ref.SHA256] {
			continue
		}
		if len(refs) == verifierContextMaxArtifacts {
			return refs, true, nil
		}
		if err := checkArtifactReference(root, candidate.Ref); err != nil {
			return nil, false, fmt.Errorf("artifact from target event %d: %w", candidate.EventSequence, err)
		}
		candidate.Ref.TruncatedPreview = ""
		refs = append(refs, candidate)
		seen[candidate.Ref.SHA256] = true
	}
	return refs, false, nil
}
