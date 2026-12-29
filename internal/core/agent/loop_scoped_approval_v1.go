package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"reflect"
	"time"
)

// ScopedPatchProposalV1 comes from the original policy Ask and physical patch plan.
// It is not an authority or model input. Prepare must only observe; nil candidate
// is an explicit nonmatch before any durable intent or consumption.
type ScopedPatchProposalV1 struct {
	RunID                                                           domain.RunID
	WorkspaceHash, SessionID, ConfigFingerprint, ToolManifestDigest string
	TurnID                                                          domain.TurnID
	OperationID                                                     domain.OperationID
	Fingerprint, Path, Mode, Before, After                          string
	BeforeBytes                                                     uint64
	Arguments                                                       json.RawMessage
}
type ScopedApprovalCandidateV1 struct {
	Grant                  contract.ScopedPermissionGrantV1
	Subject                contract.ScopedPermissionSubjectV1
	Deadline               time.Time // Original live monotonic expiry; never reconstructed from JSON.
	PatchBytes             uint64
	ExecutionBindingDigest string
}

// ScopedApprovalEffectV1 can only be delivered after exact durable consumption,
// receipt, policy and started readback. The host must independently pin/recheck
// the original physical effect and refuse changed identity without fallback.
type ScopedApprovalEffectV1 struct {
	Candidate                    ScopedApprovalCandidateV1
	Proposal                     ScopedPatchProposalV1
	Ask, Attempt, Grant, Started domain.Event
	Consumption                  contract.ScopedPermissionLedgerEventV1
}

// ScopedApprovalHostV1 is a trusted owner-private capability. No default
// adapter can be inferred from a scope declaration or restored from a journal.
type ScopedApprovalHostV1 interface {
	PrepareScopedPatchV1(context.Context, ScopedPatchProposalV1) (*ScopedApprovalCandidateV1, error)
	ConsumeScopedPatchV1(context.Context, ScopedApprovalCandidateV1, contract.ScopedPermissionConsumptionV1) (contract.ScopedPermissionLedgerEventV1, error)
	ExecuteScopedPatchV1(context.Context, ScopedApprovalEffectV1) (contract.ToolResult, error)
}

func scopedApprovalHoldV1(input RunInput, op domain.OperationID) error {
	return &ports.ScopedApprovalHoldErrorV1{RunID: input.RunID, OperationID: op}
}
func scopedApprovalCurrentHoldV1(p domain.RunProjection) error {
	if op, ok := p.ScopedApprovalHeldV1(); ok {
		return &ports.ScopedApprovalHoldErrorV1{RunID: p.ID, OperationID: op}
	}
	return nil
}
func scopedApprovalDigestV1(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}
func (loop *Loop) scopedRegistryDigestV1() (string, error) {
	return canonicaljson.Fingerprint("yifold-tool-registry-v1", struct {
		Tools []ports.ToolSpec `json:"tools"`
	}{loop.Tools.Specs()})
}
func scopedApprovalCloneCandidateV1(x ScopedApprovalCandidateV1) (ScopedApprovalCandidateV1, error) {
	raw, e := contract.EncodeScopedPermissionGrantV1(x.Grant)
	if e != nil {
		return ScopedApprovalCandidateV1{}, e
	}
	x.Grant, e = contract.DecodeScopedPermissionGrantV1(raw)
	return x, e
}
func scopedApprovalCandidateCurrentV1(c ScopedApprovalCandidateV1, p ScopedPatchProposalV1) bool {
	s := c.Subject
	g := c.Grant
	return g.Validate() == nil && g.Review.ContainsSubject(s) && g.Review.ContainsPatchPath(s.RunID, p.Path) && (s.Role == "worker" || s.Role == "standalone") && s.RunID == string(p.RunID) && s.WorkspaceHash == p.WorkspaceHash && s.SessionID == p.SessionID && s.ConfigFingerprint == p.ConfigFingerprint && s.ToolManifestDigest == p.ToolManifestDigest && contract.ValidEvidenceDigest(c.ExecutionBindingDigest) && c.PatchBytes >= max(1, p.BeforeBytes) && g.Review.Budget.CanPreview(contract.ScopedPermissionUsageV1{}, c.PatchBytes, 0) && boundedApprovalDeadlineCurrentV1(time.Now(), c.Deadline, g.Review.ExpiresAt)
}

// ScopedApprovalSourceProofDigestV1 is a deterministic evidence coordinate; it
// does not authenticate the physical Journal or the native user decision.
func ScopedApprovalSourceProofDigestV1(c ScopedApprovalCandidateV1, p ScopedPatchProposalV1, ask, attempt domain.Event) (string, error) {
	gd, e := c.Grant.Digest()
	if e != nil {
		return "", e
	}
	return canonicaljson.Fingerprint("yifold-scoped-approval-original-source-v1", struct {
		Grant, Binding, Run, Workspace, Turn, Operation, Ask, Attempt, Arguments, Fingerprint, Path, Before, After string
		AskSequence, AttemptSequence, PatchBytes                                                                   uint64
	}{gd, c.ExecutionBindingDigest, string(p.RunID), p.WorkspaceHash, string(p.TurnID), string(p.OperationID), "sha256:" + ask.EventHash, "sha256:" + attempt.EventHash, scopedApprovalDigestV1(p.Arguments), p.Fingerprint, p.Path, p.Before, p.After, ask.Seq, attempt.Seq, c.PatchBytes})
}
func (loop *Loop) scopedPatchStillExactV1(ctx context.Context, p ScopedPatchProposalV1) bool {
	if ctx.Err() != nil || loop.Tools.SideEffect("apply_patch") != contract.SideEffectWorkspace || loop.ConfigFingerprint != p.ConfigFingerprint {
		return false
	}
	digest, e := loop.scopedRegistryDigestV1()
	if e != nil || digest != p.ToolManifestDigest {
		return false
	}
	d, e := loop.Gate.Decide("apply_patch", p.Arguments)
	if e != nil || d.Effect != AuthorizationAsk || d.RuleID != "workspace_write" || d.Fingerprint != p.Fingerprint || d.ExecutionBinding != "" {
		return false
	}
	plan, e := loop.planPatch(p.Arguments)
	return e == nil && plan.Path == p.Path && plan.Mode == p.Mode && plan.BeforeHash == p.Before && plan.AfterHash == p.After && uint64(len(plan.Before)) == p.BeforeBytes && plan.ExecutionBinding == ""
}

// appendScopedCASV1 is an exact one-shot append, never the ordinary resync/retry
// path. Sink delivery is deliberately outside the short authorization sequence.
func (loop *Loop) appendScopedCASV1(ctx context.Context, p *domain.RunProjection, events *[]domain.Event, d domain.EventDraft, c ScopedApprovalCandidateV1) (domain.Event, error) {
	var zero domain.Event
	if ctx.Err() != nil || !boundedApprovalDeadlineCurrentV1(time.Now(), c.Deadline, c.Grant.Review.ExpiresAt) || len(*events) == 0 {
		return zero, domain.ErrScopedApprovalUnresolvedV1
	}
	d.EventID = domain.NewID("evt")
	d.OccurredAt = time.Now().UTC()
	if e := p.ValidateDraft(d); e != nil {
		return zero, e
	}
	want, e := domain.NewEvent(d, p.LastSeq+1, (*events)[len(*events)-1].EventHash)
	if e != nil {
		return zero, e
	}
	ev, e := loop.Journal.Append(ctx, p.LastSeq, d)
	if e != nil || !reflect.DeepEqual(ev, want) {
		return zero, domain.ErrScopedApprovalUnresolvedV1
	}
	if e = p.Apply(ev); e != nil {
		return zero, e
	}
	*events = append(*events, ev)
	return ev, nil
}

// tryScopedPatchV1 is a same-invocation, patch-only extension of an already
// evaluated Ask. The original intent is committed before the separate grant
// ledger can be touched. No post-intent error can fall back to manual or retry.
func (loop *Loop) tryScopedPatchV1(ctx context.Context, projection *domain.RunProjection, input RunInput, turn domain.TurnID, op domain.OperationID, call ports.ToolCall, decision AuthorizationDecision) (contract.ToolResult, bool, error) {
	var zero contract.ToolResult
	if loop.ScopedApprovalHostV1 == nil || call.Name != "apply_patch" || decision.Effect != AuthorizationAsk || decision.RuleID != "workspace_write" || decision.ExecutionBinding != "" || projection.RequiresFreshApproval(decision.Fingerprint) || loop.ApprovalWaitCreditEnabledV1 || input.ApprovalWaitCreditV1 != nil {
		return zero, false, nil
	}
	hold := func() (contract.ToolResult, bool, error) { return zero, true, scopedApprovalHoldV1(input, op) }
	if ctx.Err() != nil || projection.PendingApproval != nil || projection.PendingOperation != nil || len(projection.StartedOperations()) != 0 || len(projection.Children) != 0 || projection.SessionID == "" || projection.ConfigFingerprint != loop.ConfigFingerprint || loop.Tools.SideEffect(call.Name) != contract.SideEffectWorkspace {
		return hold()
	}
	events, e := loop.Journal.Load(ctx, input.RunID)
	if e != nil || len(events) < 2 || events[len(events)-1].Seq != projection.LastSeq {
		return hold()
	}
	original, ok := proposedToolCall(events, op)
	if !ok || original.ID != call.ID || original.Name != call.Name {
		return hold()
	}
	a, e := canonicaljson.NormalizeObjectMembers(original.Arguments)
	b, bErr := canonicaljson.NormalizeObjectMembers(call.Arguments)
	if e != nil || bErr != nil || !bytes.Equal(a, b) || containsSensitiveToolCall(original) {
		return hold()
	}
	var q struct {
		Path     string `json:"path"`
		Mode     string `json:"mode"`
		Expected string `json:"expected_sha256"`
	}
	if json.Unmarshal(original.Arguments, &q) != nil || !contract.ValidScopedPermissionPathV1(q.Path) || (q.Mode != "create" && q.Mode != "update") || ((q.Mode == "create") != (q.Expected == "absent")) {
		return zero, false, nil
	}
	plan, e := loop.planPatch(original.Arguments)
	if e != nil || plan.Path != q.Path || plan.Mode != q.Mode || plan.BeforeHash != q.Expected || !contract.ValidEvidenceDigest(plan.AfterHash) || plan.ExecutionBinding != "" {
		return zero, false, nil
	}
	manifest, e := loop.scopedRegistryDigestV1()
	if e != nil {
		return hold()
	}
	p := ScopedPatchProposalV1{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, SessionID: projection.SessionID, ConfigFingerprint: loop.ConfigFingerprint, ToolManifestDigest: manifest, TurnID: turn, OperationID: op, Fingerprint: decision.Fingerprint, Path: plan.Path, Mode: plan.Mode, Before: plan.BeforeHash, After: plan.AfterHash, BeforeBytes: uint64(len(plan.Before)), Arguments: append(json.RawMessage(nil), original.Arguments...)}
	// A trusted Prepare is observe-only; explicit no match retains the old ask.
	candidate, e := loop.ScopedApprovalHostV1.PrepareScopedPatchV1(ctx, p)
	if e != nil {
		if loop.append(ctx, projection, approvalRequestedDraft(input, turn, op, decision)) != nil {
			return hold()
		}
		return hold()
	}
	if candidate == nil {
		return zero, false, nil
	}
	c, e := scopedApprovalCloneCandidateV1(*candidate)
	if e != nil || !scopedApprovalCandidateCurrentV1(c, p) || !loop.scopedPatchStillExactV1(ctx, p) {
		_ = loop.append(ctx, projection, approvalRequestedDraft(input, turn, op, decision))
		return hold()
	}
	startedPayload, e := loop.plannedOperationPayload(original)
	if e != nil || startedPayload.PlannedPath != p.Path || startedPayload.PlannedBefore != p.Before || startedPayload.PlannedAfter != p.After || startedPayload.SideEffectClass != "workspace" || startedPayload.MutationBarrier || (p.Mode == "update" && (startedPayload.PlannedBeforeRef == nil || startedPayload.PlannedBeforeRef.SHA256 != p.Before)) || (p.Mode == "create" && startedPayload.PlannedBeforeRef != nil) {
		return hold()
	}
	if p.Mode == "create" {
		var v struct {
			Content *string `json:"content"`
		}
		if json.Unmarshal(p.Arguments, &v) != nil || v.Content == nil || scopedApprovalDigestV1([]byte(*v.Content)) != p.After || max(1, uint64(len(*v.Content))) != c.PatchBytes {
			return hold()
		}
	}
	gd, e := c.Grant.Digest()
	if e != nil {
		return hold()
	}
	scope := c.Grant.Review
	ask, e := loop.appendScopedCASV1(ctx, projection, &events, approvalRequestedDraft(input, turn, op, decision), c)
	if e != nil {
		return hold()
	}
	attemptPayload := domain.ScopedApprovalAttemptedPayloadV1{AuthorizationSource: domain.ScopedApprovalSourceV1, GrantDigest: gd, ReviewDigest: c.Grant.ReviewDigest, OwnerScopeDigest: c.Grant.OwnerScopeDigest, ConsentProofDigest: c.Grant.ConsentProofDigest, ExecutionBindingDigest: c.ExecutionBindingDigest, ScopeKind: scope.ScopeKind, ScopeID: scope.ScopeID, ScopeRevision: scope.ScopeRevision, ScopeAnchorDigest: scope.ScopeAnchorDigest, TaskID: c.Subject.TaskID, TaskRevision: c.Subject.TaskRevision, SessionID: p.SessionID, Role: c.Subject.Role, ToolManifestDigest: p.ToolManifestDigest, ConfigFingerprint: p.ConfigFingerprint, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, Fingerprint: p.Fingerprint, ArgumentsDigest: scopedApprovalDigestV1(p.Arguments), ArgumentsBytes: uint64(len(p.Arguments)), Tool: "apply_patch", PatchPath: p.Path, PatchBefore: p.Before, PatchAfter: p.After, PatchBytes: c.PatchBytes, GrantExpiresAt: scope.ExpiresAt}
	attempt, e := loop.appendScopedCASV1(ctx, projection, &events, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventScopedApprovalAttemptedV1, TurnID: &turn, OperationID: &op, Payload: mustJSON(attemptPayload)}, c)
	if e != nil {
		return hold()
	}
	actual, e := loop.Journal.Load(ctx, input.RunID)
	if e != nil || !reflect.DeepEqual(actual, events) || !loop.scopedPatchStillExactV1(ctx, p) || !scopedApprovalCandidateCurrentV1(c, p) {
		return hold()
	}
	source, e := ScopedApprovalSourceProofDigestV1(c, p, ask, attempt)
	if e != nil {
		return hold()
	}
	use := contract.ScopedPermissionConsumptionV1{Subject: c.Subject, TurnID: string(turn), OperationID: string(op), AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, AttemptSequence: attempt.Seq, AttemptEventHash: "sha256:" + attempt.EventHash, OperationFingerprint: p.Fingerprint, ArgumentsDigest: scopedApprovalDigestV1(p.Arguments), SourceProofDigest: source, Tool: "apply_patch", PatchPaths: []string{p.Path}, PatchBytes: c.PatchBytes}
	given, e := scopedApprovalCloneCandidateV1(c)
	if e != nil {
		return hold()
	}
	passedUse := use
	passedUse.PatchPaths = append([]string(nil), use.PatchPaths...)
	ledger, e := loop.ScopedApprovalHostV1.ConsumeScopedPatchV1(ctx, given, passedUse)
	if e != nil {
		return hold()
	}
	if _, e = contract.EncodeScopedPermissionLedgerEventV1(ledger); e != nil || ledger.GrantDigest != gd || ledger.Consumption == nil || !reflect.DeepEqual(*ledger.Consumption, use) || ledger.Revocation != nil || !ledger.OccurredAt.Before(scope.ExpiresAt) || ledger.OccurredAt.Before(attempt.OccurredAt) || ledger.OccurredAt.After(time.Now().UTC()) || !scopedApprovalCandidateCurrentV1(c, p) || !loop.scopedPatchStillExactV1(ctx, p) {
		return hold()
	}
	receipt := domain.ScopedApprovalGrantedPayloadV1{AuthorizationSource: domain.ScopedApprovalSourceV1, GrantDigest: gd, ReviewDigest: c.Grant.ReviewDigest, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, AttemptSequence: attempt.Seq, AttemptEventHash: "sha256:" + attempt.EventHash, Fingerprint: p.Fingerprint, LedgerConsumeSequence: ledger.Sequence, LedgerConsumeEventHash: ledger.EventHash, SourceProofDigest: source, GrantExpiresAt: scope.ExpiresAt}
	grant, e := loop.appendScopedCASV1(ctx, projection, &events, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventApprovalGrantedScopedV1, TurnID: &turn, OperationID: &op, Payload: mustJSON(receipt)}, c)
	if e != nil {
		return hold()
	}
	policy, e := loop.appendScopedCASV1(ctx, projection, &events, policyDecisionDraft(input, turn, op, AuthorizationDecision{Effect: AuthorizationAllow, RuleID: domain.ScopedApprovalRuleV1, Fingerprint: p.Fingerprint, Summary: "original reviewed scoped grant consumed"}), c)
	if e != nil {
		return hold()
	}
	started, e := loop.appendScopedCASV1(ctx, projection, &events, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: domain.EventOperationStarted, TurnID: &turn, OperationID: &op, Payload: mustJSON(startedPayload)}, c)
	if e != nil {
		return hold()
	}
	actual, e = loop.Journal.Load(ctx, input.RunID)
	if e != nil || !reflect.DeepEqual(actual, events) || projection.PendingOperation == nil || projection.PendingOperation.ID != op {
		return hold()
	}
	loop.startedOperations++
	if loop.OnEvent != nil {
		for _, ev := range []domain.Event{ask, attempt, grant, policy, started} {
			loop.OnEvent(ev)
		}
	}
	if !scopedApprovalCandidateCurrentV1(c, p) || !loop.scopedPatchStillExactV1(ctx, p) {
		return hold()
	}
	given, e = scopedApprovalCloneCandidateV1(c)
	if e != nil {
		return hold()
	}
	result, e := loop.ScopedApprovalHostV1.ExecuteScopedPatchV1(ctx, ScopedApprovalEffectV1{Candidate: given, Proposal: p, Ask: ask, Attempt: attempt, Grant: grant, Started: started, Consumption: ledger})
	// A claimed success must carry the exact original output digest and total
	// observed file footprint. Any unknown or mismatch retains started for reconciliation.
	if e != nil || !result.OK || result.Code != "ok" || result.SHA256 != p.After || result.Bytes < 0 || max(1, p.BeforeBytes+uint64(result.Bytes)) != c.PatchBytes {
		return hold()
	}
	return redactToolResult(result), true, nil
}
