package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// The original live owner, not a policy switch or detached persisted Ask.
// The App must independently verify original parent, grant, physical target
// and Journal ownership. No consume, grant, operation or model callback here.
type NativeSelectedScopedAttemptHostV1 interface {
	NativeSelectedInitialAskHostV1
	PrepareNativeSelectedScopedAttemptV1(context.Context, NativeSelectedScopedAttemptFactsV1) (ScopedApprovalCandidateV1, time.Time, error)
	AppendNativeSelectedScopedAttemptV1(context.Context, NativeSelectedScopedAttemptFactsV1) (domain.Event, error)
	ObserveNativeSelectedScopedAttemptV1(context.Context, NativeSelectedScopedAttemptFactsV1) ([]domain.Event, error)
}
type NativeSelectedScopedAttemptFactsV1 struct {
	Original  NativeSelectedInitialAskFactsV1
	Proposal  ScopedPatchProposalV1
	Candidate *ScopedApprovalCandidateV1
	Draft     *domain.EventDraft
	Expected  *domain.Event
}
type NativeSelectedScopedAttemptObservationV1 struct {
	Attempt domain.Event
	Events  []domain.Event
}

func cloneNativeSelectedScopedAttemptFactsV1(f NativeSelectedScopedAttemptFactsV1) (NativeSelectedScopedAttemptFactsV1, error) {
	original, e := cloneNativeSelectedInitialAskFactsV1(f.Original)
	if e != nil {
		return f, e
	}
	f.Original = original
	f.Proposal.Arguments = append(json.RawMessage(nil), f.Proposal.Arguments...)
	if f.Candidate != nil {
		c, e := scopedApprovalCloneCandidateV1(*f.Candidate)
		if e != nil {
			return f, e
		}
		f.Candidate = &c
	}
	if f.Draft != nil {
		var d domain.EventDraft
		raw, e := json.Marshal(f.Draft)
		if e != nil {
			return f, e
		}
		if e = json.Unmarshal(raw, &d); e != nil {
			return f, e
		}
		f.Draft = &d
	}
	if f.Expected != nil {
		var ev domain.Event
		raw, e := json.Marshal(f.Expected)
		if e != nil {
			return f, e
		}
		if e = json.Unmarshal(raw, &ev); e != nil {
			return f, e
		}
		f.Expected = &ev
	}
	return f, nil
}

func (loop *Loop) nativeSelectedScopedAttemptProposalV1(events []domain.Event, p domain.RunProjection, r domain.GoalDAGPermissionRouteV1) (ScopedPatchProposalV1, error) {
	var zero ScopedPatchProposalV1
	if len(events) != 8 || p.State != domain.RunRunning || p.PendingApproval == nil || p.PendingOperation != nil || p.CurrentTurn == nil || p.LastMutationSeq != 0 || p.LastVerificationSeq != 0 || len(p.StartedOperations()) != 0 || len(p.Children) != 0 {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	if _, held := p.UnresolvedScopedApprovalV1(); held {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	types := []domain.EventType{domain.EventRunCreated, domain.EventRunStarted, domain.EventTurnOpened, domain.EventModelRequestStarted, domain.EventModelResponseFinished, domain.EventToolCallProposed, domain.EventPolicyDecided, domain.EventApprovalRequested}
	for i, e := range events {
		if e.Type != types[i] || e.Seq != uint64(i+1) || e.RunID != r.WorkerRunID || e.WorkspaceHash != r.WorkspaceHash || e.OccurredAt.IsZero() || e.OccurredAt.After(time.Now().UTC()) || !e.OccurredAt.Before(r.NativeSelectedScope.ExpiresAt) || i > 0 && e.OccurredAt.Before(events[i-1].OccurredAt) {
			return zero, ErrNativeSelectedScopeHoldV1
		}
		if i < 2 && (e.TurnID != nil || e.OperationID != nil || e.AttemptID != nil) || i >= 2 && (e.TurnID == nil || *e.TurnID != *p.CurrentTurn) || i <= 4 && e.OperationID != nil || (i < 3 || i > 4) && e.AttemptID != nil {
			return zero, ErrNativeSelectedScopeHoldV1
		}
	}
	ask := events[7]
	op := p.PendingApproval.OperationID
	if ask.OperationID == nil || *ask.OperationID != op || events[6].OperationID == nil || *events[6].OperationID != op || events[5].OperationID == nil || *events[5].OperationID != op || events[3].AttemptID == nil || events[4].AttemptID == nil || *events[3].AttemptID != *events[4].AttemptID || p.RequiresFreshApproval(p.PendingApproval.Fingerprint) {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	call, ok := proposedToolCall(events, op)
	var response modelResponsePayload
	if !ok || call.Name != "apply_patch" || call.ID == "" || containsSensitiveToolCall(call) || json.Unmarshal(events[4].Payload, &response) != nil || len(response.ToolCalls) != 1 || response.ToolCalls[0].ID != call.ID || response.ToolCalls[0].Name != call.Name || response.Usage == nil || response.UsageEstimated || response.ProtocolBlocksRef != nil || response.Usage.PromptTokens < 0 || response.Usage.CompletionTokens <= 0 || response.Usage.TotalTokens != response.Usage.PromptTokens+response.Usage.CompletionTokens || response.StopReason != "tool_calls" {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	usage := budgetUsage{ModelRequests: 1}
	usage.add(response.Usage)
	if loop.responseBudgetExceeded(usage) != nil {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	a, e := canonicaljson.NormalizeObjectMembers(call.Arguments)
	b, be := canonicaljson.NormalizeObjectMembers(response.ToolCalls[0].Arguments)
	var fields map[string]json.RawMessage
	var path, mode, before *string
	var content *string
	if e != nil || be != nil || string(a) != string(b) || json.Unmarshal(a, &fields) != nil || len(fields) != 4 || json.Unmarshal(fields["path"], &path) != nil || path == nil || json.Unmarshal(fields["mode"], &mode) != nil || mode == nil || json.Unmarshal(fields["expected_sha256"], &before) != nil || before == nil || json.Unmarshal(fields["content"], &content) != nil || content == nil || *path != r.NativeSelectedScope.LiteralPath || *mode != "create" || *before != "absent" || max(1, uint64(len([]byte(*content)))) > r.NativeSelectedScope.MaxFootprintBytes {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	var policy struct{ Effect, Rule, Fingerprint string }
	var originalAsk struct{ Fingerprint, Rule string }
	if json.Unmarshal(events[6].Payload, &policy) != nil || policy.Effect != "ask" || policy.Rule != "workspace_write" || policy.Fingerprint != p.PendingApproval.Fingerprint || json.Unmarshal(ask.Payload, &originalAsk) != nil || originalAsk.Rule != policy.Rule || originalAsk.Fingerprint != policy.Fingerprint {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	decision, e := loop.Gate.Decide(call.Name, call.Arguments)
	if e != nil || decision.Effect != AuthorizationAsk || decision.RuleID != policy.Rule || decision.Fingerprint != policy.Fingerprint || decision.ExecutionBinding != "" || !contract.ValidEvidenceDigest(decision.Fingerprint) {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	plan, e := loop.planPatch(call.Arguments)
	if e != nil || plan.Path != *path || plan.Mode != "create" || plan.BeforeHash != "absent" || plan.Exists || len(plan.Before) != 0 || plan.ExecutionBinding != "" || plan.AfterHash != scopedApprovalDigestV1([]byte(*content)) || (plan.After != nil && string(plan.After) != *content) {
		return zero, ErrNativeSelectedScopeHoldV1
	}
	return ScopedPatchProposalV1{RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, SessionID: r.SessionID, ConfigFingerprint: r.ConfigFingerprint, ToolManifestDigest: r.ToolManifestDigest, TurnID: *p.CurrentTurn, OperationID: op, Fingerprint: decision.Fingerprint, Path: plan.Path, Mode: plan.Mode, Before: plan.BeforeHash, After: plan.AfterHash, BeforeBytes: 0, Arguments: append(json.RawMessage(nil), call.Arguments...)}, nil
}

func nativeSelectedScopedAttemptCandidateV1(c ScopedApprovalCandidateV1, p ScopedPatchProposalV1, r domain.GoalDAGPermissionRouteV1, a domain.GoalDAGPermissionAdmissionV1, deadline time.Time) bool {
	n := r.NativeSelectedScope
	if n == nil || a.ScopedGrant == nil || !reflect.DeepEqual(*a.ScopedGrant, n.Grant) || !scopedApprovalCandidateCurrentV1(c, p) || deadline.IsZero() || deadline == deadline.Round(0) || !time.Now().Before(deadline) || deadline.After(n.ExpiresAt) || deadline.After(c.Deadline) {
		return false
	}
	g := c.Grant
	gd, e := g.Digest()
	key, ke := g.ScopeKey()
	s := contract.ScopedPermissionSubjectV1{WorkspaceHash: r.WorkspaceHash, TaskID: r.TaskID, TaskRevision: r.TaskRevision, SessionID: r.SessionID, RunID: string(r.WorkerRunID), Role: "worker", ConfigFingerprint: r.ConfigFingerprint, ToolManifestDigest: r.ToolManifestDigest}
	var content struct{ Content *string }
	if json.Unmarshal(p.Arguments, &content) != nil || content.Content == nil {
		return false
	}
	selectedRoots := 0
	for _, root := range g.Review.PatchRoots {
		if root.SubjectRunID == s.RunID {
			if root.Path != p.Path {
				return false
			}
			selectedRoots++
		}
	}
	return selectedRoots == 1 && len(g.Review.Programs) == 0 && e == nil && ke == nil && c.Subject == s && string(g.Review.Mode) == r.Mode && g.Review.ScopeKind == "goal" && g.Review.ScopeID == r.GoalID && g.Review.ScopeRevision == r.GoalRevision && g.GrantID == n.Grant.GrantID && gd == n.Grant.GrantDigest && key == n.Grant.ScopeKeyDigest && g.ReviewDigest == n.Grant.ReviewDigest && g.OwnerScopeDigest == n.Grant.OwnerScopeDigest && g.PrincipalDigest == n.Grant.PrincipalDigest && g.ConsentID == n.Grant.ConsentID && g.ConsentProofDigest == n.Grant.ConsentProofDigest && g.Review.ScopeAnchorDigest == n.Grant.ScopeAnchorDigest && g.ApprovedAt.Equal(n.Grant.ApprovedAt) && g.Review.ExpiresAt.Equal(n.Grant.ExpiresAt) && c.PatchBytes == max(1, uint64(len([]byte(*content.Content)))) && c.PatchBytes <= n.MaxFootprintBytes
}

// Explicit finite factual recording only. The original host retains the
// same physical lifetime and prepares the actual target before any transfer.
// originalDeadline comes from that retained App session, never from the
// persisted route or the post-Ask host candidate. The Core cannot authenticate
// a caller-supplied deadline independently of the original live App.
// The original initial-only Journal may be tombstoned by the dedicated host
// append, so no original generic Journal operation is made afterwards.
func (loop *Loop) RecordNativeSelectedScopedAttemptV1(ctx context.Context, input RunInput, host NativeSelectedScopedAttemptHostV1, originalDeadline time.Time) (NativeSelectedScopedAttemptObservationV1, error) {
	var zero NativeSelectedScopedAttemptObservationV1
	hold := func() (NativeSelectedScopedAttemptObservationV1, error) { return zero, ErrNativeSelectedScopeHoldV1 }
	if loop == nil || ctx == nil || ctx.Err() != nil || !sameNativeSharedOutputObjectV1(host, loop.Provider) || !sameNativeSharedOutputObjectV1(loop.Journal, loop.Journal) || !sameNativeSharedOutputObjectV1(loop.Tools, loop.Tools) || !sameNativeSharedOutputObjectV1(loop.Gate, loop.Gate) {
		return hold()
	}
	j, ok := loop.Journal.(nativeSelectedInitialAskExactJournalV1)
	if !ok || !sameNativeSharedOutputObjectV1(j, loop.Journal) {
		return hold()
	}
	events, e := j.Load(ctx, input.RunID)
	if e != nil || len(events) != 8 || !nativeSelectedScopedMarkedV1(events) || nativeSelectedInitialAskReservedMemoryV1(events[0].Payload) || nativeSelectedInitialAskReservedMemoryV1(events[1].Payload) {
		return hold()
	}
	p, e := domain.Replay(events)
	if e != nil {
		return hold()
	}
	r, a, ok := p.GoalDAGPermissionFactsV1()
	if !ok || !loop.nativeSelectedInitialAskShapeV1(input, r, p) || !time.Now().Before(r.NativeSelectedScope.ExpiresAt) || originalDeadline.IsZero() || originalDeadline == originalDeadline.Round(0) || !time.Now().Before(originalDeadline) || originalDeadline.After(r.NativeSelectedScope.ExpiresAt) {
		return hold()
	}
	var created domain.RunCreatedPayload
	if json.Unmarshal(events[0].Payload, &created) != nil || len(created.PriorContextRef) > 0 || len(created.ProjectInstructionsRef) > 0 || created.PrevRunID != "" || created.ParentRunID != "" || created.ForkSource != nil || created.GoalDAGSharedOutputRouteV1 != nil {
		return hold()
	}
	b := &nativeSelectedInitialAskV1{host: host, journal: j, config: loop.nativeSelectedInitialAskConfigV1(), facts: NativeSelectedInitialAskFactsV1{Phase: NativeSelectedInitialAskCompleteV1, Route: r, Admission: a, Events: events, Journal: loop.Journal, Registry: loop.Tools, Gate: loop.Gate, Provider: loop.Provider, Model: loop.Model, MaxOutputTokens: loop.MaxOutputTokens}}
	original, e := cloneNativeSelectedInitialAskFactsV1(b.facts)
	if e != nil {
		return hold()
	}
	b.facts = original
	proposal, e := loop.nativeSelectedScopedAttemptProposalV1(original.Events, p, r)
	if e != nil {
		return hold()
	}
	facts := NativeSelectedScopedAttemptFactsV1{Original: original, Proposal: proposal}
	sent, e := cloneNativeSelectedScopedAttemptFactsV1(facts)
	if e != nil {
		return hold()
	}
	c, deadline, e := host.PrepareNativeSelectedScopedAttemptV1(ctx, sent)
	if e != nil {
		return hold()
	}
	c, e = scopedApprovalCloneCandidateV1(c)
	if e != nil || deadline.After(originalDeadline) || !nativeSelectedScopedAttemptCandidateV1(c, proposal, r, a, deadline) {
		return hold()
	}
	ac, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	actual, e := j.Load(ac, input.RunID)
	current, ce := loop.nativeSelectedScopedAttemptProposalV1(original.Events, p, r)
	if e != nil || ce != nil || !reflect.DeepEqual(actual, original.Events) || !reflect.DeepEqual(current, proposal) || !loop.nativeSelectedInitialAskObjectsV1(b) || !loop.nativeSelectedInitialAskShapeV1(input, r, p) || ac.Err() != nil {
		return hold()
	}
	gd, _ := c.Grant.Digest()
	scope := c.Grant.Review
	ask := original.Events[7]
	payload := domain.ScopedApprovalAttemptedPayloadV1{AuthorizationSource: domain.ScopedApprovalSourceV1, GrantDigest: gd, ReviewDigest: c.Grant.ReviewDigest, OwnerScopeDigest: c.Grant.OwnerScopeDigest, ConsentProofDigest: c.Grant.ConsentProofDigest, ExecutionBindingDigest: c.ExecutionBindingDigest, ScopeKind: scope.ScopeKind, ScopeID: scope.ScopeID, ScopeRevision: scope.ScopeRevision, ScopeAnchorDigest: scope.ScopeAnchorDigest, TaskID: c.Subject.TaskID, TaskRevision: c.Subject.TaskRevision, SessionID: proposal.SessionID, Role: c.Subject.Role, ToolManifestDigest: proposal.ToolManifestDigest, ConfigFingerprint: proposal.ConfigFingerprint, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, Fingerprint: proposal.Fingerprint, ArgumentsDigest: scopedApprovalDigestV1(proposal.Arguments), ArgumentsBytes: uint64(len(proposal.Arguments)), Tool: "apply_patch", PatchPath: proposal.Path, PatchBefore: proposal.Before, PatchAfter: proposal.After, PatchBytes: c.PatchBytes, GrantExpiresAt: scope.ExpiresAt}
	d := domain.EventDraft{EventID: domain.NewID("evt"), RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, OccurredAt: time.Now().UTC(), Type: domain.EventScopedApprovalAttemptedV1, TurnID: &proposal.TurnID, OperationID: &proposal.OperationID, Payload: mustJSON(payload)}
	if p.ValidateDraft(d) != nil {
		return hold()
	}
	want, e := domain.NewEvent(d, 9, ask.EventHash)
	if e != nil {
		return hold()
	}
	expected := append(append([]domain.Event(nil), original.Events...), want)
	projected, e := domain.Replay(expected)
	op, held := projected.UnresolvedScopedApprovalV1()
	if e != nil || !held || op != proposal.OperationID || projected.PendingApproval == nil || projected.PendingOperation != nil {
		return hold()
	}
	facts.Candidate, facts.Draft, facts.Expected = &c, &d, &want
	sent, e = cloneNativeSelectedScopedAttemptFactsV1(facts)
	if e != nil || ac.Err() != nil || !nativeSelectedScopedAttemptCandidateV1(c, proposal, r, a, deadline) {
		return hold()
	}
	got, e := host.AppendNativeSelectedScopedAttemptV1(ac, sent)
	if e != nil || !reflect.DeepEqual(got, want) || !loop.nativeSelectedInitialAskObjectsV1(b) || !loop.nativeSelectedInitialAskShapeV1(input, r, projected) || ac.Err() != nil || !nativeSelectedScopedAttemptCandidateV1(c, proposal, r, a, deadline) {
		return hold()
	}
	// The old original initial adapter may now be tombstoned. Only the
	// dedicated same-owner factual observation may read the transferred head.
	sent, e = cloneNativeSelectedScopedAttemptFactsV1(facts)
	if e != nil {
		return hold()
	}
	observed, e := host.ObserveNativeSelectedScopedAttemptV1(ac, sent)
	current, ce = loop.nativeSelectedScopedAttemptProposalV1(original.Events, p, r)
	if e != nil || ce != nil || !reflect.DeepEqual(current, proposal) || !reflect.DeepEqual(observed, expected) || !loop.nativeSelectedInitialAskObjectsV1(b) || !loop.nativeSelectedInitialAskShapeV1(input, r, projected) || ac.Err() != nil || !nativeSelectedScopedAttemptCandidateV1(c, proposal, r, a, deadline) {
		return hold()
	}
	read, e := domain.Replay(observed)
	op, held = read.UnresolvedScopedApprovalV1()
	if e != nil || !held || op != proposal.OperationID || read.LastSeq != 9 || read.State != domain.RunRunning || !reflect.DeepEqual(read.PendingApproval, p.PendingApproval) || read.PendingOperation != nil || read.LastMutationSeq != 0 || read.LastVerificationSeq != 0 || len(read.StartedOperations()) != 0 {
		return hold()
	}
	final, e := cloneNativeSelectedInitialAskFactsV1(NativeSelectedInitialAskFactsV1{Events: observed})
	if e != nil {
		return hold()
	}
	return NativeSelectedScopedAttemptObservationV1{Attempt: final.Events[8], Events: final.Events}, nil
}
