package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// NativeSelectedInitialAskHostV1 is the original one-use physical owner and
// exact wrapped Provider, not a mode flag. An App owner must independently
// authenticate the original live cohort, parent/ledger, child and Journal.
// This bounded Core entry is not a general Run, Resume or effect permit.
type NativeSelectedInitialAskHostV1 interface {
	ports.Provider
	BeginNativeSelectedInitialAskV1(context.Context, NativeSelectedInitialAskFactsV1) (time.Time, error)
	CheckNativeSelectedInitialAskV1(context.Context, NativeSelectedInitialAskFactsV1) error
}

type NativeSelectedInitialAskPhaseV1 string

const (
	NativeSelectedInitialAskBeginV1        NativeSelectedInitialAskPhaseV1 = "begin"
	NativeSelectedInitialAskReadyV1        NativeSelectedInitialAskPhaseV1 = "ready"
	NativeSelectedInitialAskBeforeAppendV1 NativeSelectedInitialAskPhaseV1 = "before_append"
	NativeSelectedInitialAskAfterAppendV1  NativeSelectedInitialAskPhaseV1 = "after_append"
	NativeSelectedInitialAskBeforeSendV1   NativeSelectedInitialAskPhaseV1 = "before_send"
	NativeSelectedInitialAskCompleteV1     NativeSelectedInitialAskPhaseV1 = "complete_ask"
)

type NativeSelectedInitialAskFactsV1 struct {
	Phase           NativeSelectedInitialAskPhaseV1
	Route           domain.GoalDAGPermissionRouteV1
	Admission       domain.GoalDAGPermissionAdmissionV1
	Events          []domain.Event
	Journal         ports.Journal
	Registry        ToolRegistry
	Gate            Authorizer
	Provider        ports.Provider
	Model           string
	MaxOutputTokens int
	// Only before_send exposes the exact frozen expected wire request. The
	// host must separately match its actual Stream and durable attempt.
	Request   *ports.ModelRequest
	Candidate *domain.EventDraft
}

// Native selected first Ask refuses sequence-only Journal adapters. The exact
// previous raw hash and sequence must be checked in the same append transaction.
type nativeSelectedInitialAskExactJournalV1 interface {
	ports.Journal
	AppendExactHead(context.Context, uint64, string, domain.EventDraft) (domain.Event, error)
}

type nativeSelectedInitialAskV1 struct {
	host     NativeSelectedInitialAskHostV1
	journal  nativeSelectedInitialAskExactJournalV1
	facts    NativeSelectedInitialAskFactsV1
	deadline time.Time
	config   nativeSelectedInitialAskConfigV1
}

// The same original configuration must survive all host callbacks. Snapshot
// only inputs relevant to this finite first model and patch Ask; no mutable
// ordinary loop lifecycle or side-effect configuration may be introduced.
type nativeSelectedInitialAskConfigV1 struct {
	Model, ProviderKind, SystemPrompt, Fingerprint         string
	MaxTurns, MaxToolCalls, MaxInput, MaxOutput, MaxPrompt int
	MaxCost, InputPrice, OutputPrice                       float64
	Allowance                                              uint64
	RequireUsage                                           bool
	Stops                                                  []string
}

func (loop *Loop) nativeSelectedInitialAskConfigV1() nativeSelectedInitialAskConfigV1 {
	var allowance uint64
	if loop.WorkflowModelRequestAllowance != nil {
		allowance = *loop.WorkflowModelRequestAllowance
	}
	return nativeSelectedInitialAskConfigV1{loop.Model, loop.ProviderKind, loop.SystemPrompt, loop.ConfigFingerprint, loop.MaxTurns, loop.MaxToolCalls, loop.MaxInputTokens, loop.MaxOutputTokens, loop.ContextMaxPromptTokens, loop.MaxCostUSD, loop.InputTokenUSD, loop.OutputTokenUSD, allowance, loop.RequireProviderUsage, append([]string(nil), loop.AllowedProviderStopReasons...)}
}
func (loop *Loop) nativeSelectedInitialAskObjectsV1(b *nativeSelectedInitialAskV1) bool {
	return sameNativeSharedOutputObjectV1(b.host, loop.Provider) && sameNativeSharedOutputObjectV1(b.journal, loop.Journal) && sameNativeSharedOutputObjectV1(b.facts.Journal, loop.Journal) && sameNativeSharedOutputObjectV1(b.facts.Registry, loop.Tools) && sameNativeSharedOutputObjectV1(b.facts.Gate, loop.Gate) && reflect.DeepEqual(loop.nativeSelectedInitialAskConfigV1(), b.config) && loop.WorkflowModelRequestAllowance != nil && loop.SharedModelOutputHostV1 == nil && loop.ScopedApprovalHostV1 == nil && !loop.ApprovalWaitCreditEnabledV1 && loop.OnEvent == nil && len(loop.Hooks) == 0 && loop.OnHookActions == nil && loop.Delegator == nil && !loop.AsyncDelegateEnabled && len(loop.ContextProviders) == 0 && len(loop.LifecycleParticipants) == 0 && len(loop.Verification) == 0 && !loop.VerificationAutoAfterPatch
}

func (loop *Loop) nativeSelectedInitialAskShapeV1(input RunInput, r domain.GoalDAGPermissionRouteV1, p domain.RunProjection) bool {
	n := r.NativeSelectedScope
	if n == nil || n.SelectedMode != domain.GoalDAGNativeSelectedScopeOnlyV1 || n.LiteralMode != "create" || n.InitialPreimage != "absent" || r.Execution != domain.GoalDAGPermissionPatchV1 || r.Mode != domain.GoalDAGPermissionSmartV1 || p.GoalDAGSharedOutputSelectedV1() || p.State != domain.RunRunning || input.RunID != r.WorkerRunID || input.WorkspaceHash != r.WorkspaceHash || input.SessionID != r.SessionID || input.Task == "" || input.Task != p.Task || input.PrevRunID != "" || input.PriorContext != "" || input.PriorContextRef != nil || input.ResumeFromSeq != 0 || input.ResumeInvocation != "" || input.ResumeObservation != "" || input.ApprovalWaitCreditV1 != nil || loop.ApprovalWaitCreditEnabledV1 || loop.boundedContinuationV1 || loop.ScopedApprovalHostV1 != nil || loop.SharedModelOutputHostV1 != nil || loop.nativeSharedOutputV1 != nil || loop.Model == "" || loop.ConfigFingerprint != r.ConfigFingerprint || loop.WorkflowModelRequestAllowance == nil || *loop.WorkflowModelRequestAllowance != n.MaxModelRequests || n.MaxModelRequests == 0 || loop.MaxOutputTokens <= 0 || !loop.RequireProviderUsage || len(loop.AllowedProviderStopReasons) == 0 || loop.PriorContext != "" || loop.PriorContextRef != nil || loop.AsyncDelegateEnabled || loop.Delegator != nil || loop.AsyncChildren != nil || len(loop.Hooks) != 0 || loop.OnHookActions != nil || loop.OnEvent != nil || len(loop.ContextProviders) != 0 || len(loop.ResultObservers) != 0 || len(loop.LifecycleParticipants) != 0 || loop.ContextAutoCompact || loop.ContextAdaptiveProtectedPrefix || loop.DecisionCheckpoint != (contract.DecisionCheckpoint{}) || len(loop.Verification) != 0 || loop.VerificationAutoAfterPatch || loop.Acceptance != nil || loop.ExplicitReadOnlyBudgetCue {
		return false
	}
	if loop.validateEnvironment() != nil {
		return false
	}
	digest, e := loop.scopedRegistryDigestV1()
	if e != nil || digest != r.ToolManifestDigest {
		return false
	}
	names := map[string]contract.SideEffectClass{"list_files": contract.SideEffectNone, "read_file": contract.SideEffectNone, "search_text": contract.SideEffectNone, "apply_patch": contract.SideEffectWorkspace}
	specs := loop.Tools.Specs()
	if len(specs) != len(names) {
		return false
	}
	for _, spec := range specs {
		effect, ok := names[spec.Name]
		if !ok || loop.Tools.SideEffect(spec.Name) != effect {
			return false
		}
		delete(names, spec.Name)
	}
	return len(names) == 0
}

func cloneNativeSelectedInitialAskFactsV1(f NativeSelectedInitialAskFactsV1) (NativeSelectedInitialAskFactsV1, error) {
	// Copy owned serializable facts before crossing host boundary; ports remain
	// exact original object identities. Host cannot rewrite expected evidence.
	var r domain.GoalDAGPermissionRouteV1
	raw, e := json.Marshal(f.Route)
	if e != nil {
		return f, e
	}
	if e = json.Unmarshal(raw, &r); e != nil {
		return f, e
	}
	f.Route = r
	var a domain.GoalDAGPermissionAdmissionV1
	raw, e = json.Marshal(f.Admission)
	if e != nil {
		return f, e
	}
	if e = json.Unmarshal(raw, &a); e != nil {
		return f, e
	}
	f.Admission = a
	var events []domain.Event
	raw, e = json.Marshal(f.Events)
	if e != nil {
		return f, e
	}
	if e = json.Unmarshal(raw, &events); e != nil {
		return f, e
	}
	f.Events = events
	if f.Request != nil {
		var req ports.ModelRequest
		raw, e = json.Marshal(f.Request)
		if e != nil {
			return f, e
		}
		if e = json.Unmarshal(raw, &req); e != nil {
			return f, e
		}
		f.Request = &req
	}
	if f.Candidate != nil {
		var candidate domain.EventDraft
		raw, e = json.Marshal(f.Candidate)
		if e != nil {
			return f, e
		}
		if e = json.Unmarshal(raw, &candidate); e != nil {
			return f, e
		}
		f.Candidate = &candidate
	}
	return f, nil
}

func (loop *Loop) nativeSelectedInitialAskCurrentV1(ctx context.Context, b *nativeSelectedInitialAskV1, phase NativeSelectedInitialAskPhaseV1, req *ports.ModelRequest, candidate *domain.EventDraft) error {
	if ctx == nil || ctx.Err() != nil || b == nil || b.host == nil || !time.Now().Before(b.deadline) || !time.Now().Before(b.facts.Route.NativeSelectedScope.ExpiresAt) || !loop.nativeSelectedInitialAskObjectsV1(b) {
		return ErrNativeSelectedScopeHoldV1
	}
	digest, e := loop.scopedRegistryDigestV1()
	if e != nil || digest != b.facts.Route.ToolManifestDigest {
		return ErrNativeSelectedScopeHoldV1
	}
	actual, e := loop.Journal.Load(ctx, b.facts.Route.WorkerRunID)
	if e != nil || !reflect.DeepEqual(actual, b.facts.Events) {
		return ErrNativeSelectedScopeHoldV1
	}
	f := b.facts
	f.Phase = phase
	f.Request = req
	f.Candidate = candidate
	f, e = cloneNativeSelectedInitialAskFactsV1(f)
	if e != nil || b.host.CheckNativeSelectedInitialAskV1(ctx, f) != nil {
		return ErrNativeSelectedScopeHoldV1
	}
	actual, e = loop.Journal.Load(ctx, b.facts.Route.WorkerRunID)
	if e != nil || !reflect.DeepEqual(actual, b.facts.Events) || !loop.nativeSelectedInitialAskObjectsV1(b) || ctx.Err() != nil || !time.Now().Before(b.deadline) {
		return ErrNativeSelectedScopeHoldV1
	}
	digest, e = loop.scopedRegistryDigestV1()
	if e != nil || digest != b.facts.Route.ToolManifestDigest {
		return ErrNativeSelectedScopeHoldV1
	}
	return nil
}

// Exactly one CAS; unlike the ordinary loop no conflict resync, lifecycle
// callback, terminal synthesis or repair. Any unknown retains the actual head.
func (loop *Loop) nativeSelectedInitialAskAppendV1(ctx context.Context, b *nativeSelectedInitialAskV1, p *domain.RunProjection, d domain.EventDraft) error {
	d.EventID = domain.NewID("evt")
	d.OccurredAt = time.Now().UTC()
	if loop.nativeSelectedInitialAskCurrentV1(ctx, b, NativeSelectedInitialAskBeforeAppendV1, nil, &d) != nil {
		return ErrNativeSelectedScopeHoldV1
	}
	if p.ValidateDraft(d) != nil {
		return ErrNativeSelectedScopeHoldV1
	}
	want, e := domain.NewEvent(d, p.LastSeq+1, b.facts.Events[len(b.facts.Events)-1].EventHash)
	if e != nil {
		return ErrNativeSelectedScopeHoldV1
	}
	got, e := b.journal.AppendExactHead(ctx, p.LastSeq, b.facts.Events[len(b.facts.Events)-1].EventHash, d)
	if e != nil || !reflect.DeepEqual(got, want) || p.Apply(got) != nil {
		return ErrNativeSelectedScopeHoldV1
	}
	b.facts.Events = append(b.facts.Events, got)
	return loop.nativeSelectedInitialAskCurrentV1(ctx, b, NativeSelectedInitialAskAfterAppendV1, nil, nil)
}

// A selected Worker cannot share another reserved native birth identity. This
// negative raw check intentionally works before that other schema is installed;
// explicit null, case/underscore aliases and malformed envelopes do not downgrade.
func nativeSelectedInitialAskReservedMemoryV1(raw json.RawMessage) bool {
	normalized, e := canonicaljson.NormalizeObjectMembers(raw)
	var fields map[string]json.RawMessage
	if e != nil || json.Unmarshal(normalized, &fields) != nil || fields == nil {
		return true
	}
	for key, value := range fields {
		name := strings.ReplaceAll(key, "_", "")
		if strings.EqualFold(name, "verifiedprocedureassistroutev1") || strings.EqualFold(name, "verifiedprocedureassistbirthreceiptv1") {
			return true
		}
		if !strings.EqualFold(name, "taskref") {
			continue
		}
		var ref map[string]json.RawMessage
		if json.Unmarshal(value, &ref) != nil {
			continue
		}
		for field, rawMedia := range ref {
			if !strings.EqualFold(strings.ReplaceAll(field, "_", ""), "mediatype") {
				continue
			}
			var media string
			if json.Unmarshal(rawMedia, &media) == nil && strings.EqualFold(media, "application/vnd.yifold.verified-procedure-assist-run+json") {
				return true
			}
		}
	}
	return false
}

// RunNativeSelectedInitialAskV1 consumes only an original paired birth and one
// exact model attempt. The generic public Loop entrypoints remain held. No
// tool execution, operation start, scoped consumption or human grant is reachable.
func (loop *Loop) RunNativeSelectedInitialAskV1(ctx context.Context, input RunInput, host NativeSelectedInitialAskHostV1) (Result, error) {
	held := func() (Result, error) { return nativeSelectedScopeHoldV1(input) }
	if loop == nil || ctx == nil || ctx.Err() != nil || !sameNativeSharedOutputObjectV1(host, loop.Provider) || !sameNativeSharedOutputObjectV1(loop.Journal, loop.Journal) || !sameNativeSharedOutputObjectV1(loop.Tools, loop.Tools) || !sameNativeSharedOutputObjectV1(loop.Gate, loop.Gate) {
		return held()
	}
	journal, exact := loop.Journal.(nativeSelectedInitialAskExactJournalV1)
	if !exact || !sameNativeSharedOutputObjectV1(journal, loop.Journal) {
		return held()
	}
	evs, e := loop.Journal.Load(ctx, input.RunID)
	if e != nil || len(evs) != 2 || evs[0].Type != domain.EventRunCreated || evs[1].Type != domain.EventRunStarted || !nativeSelectedScopedMarkedV1(evs) || nativeSelectedInitialAskReservedMemoryV1(evs[0].Payload) || nativeSelectedInitialAskReservedMemoryV1(evs[1].Payload) {
		return held()
	}
	p, e := domain.Replay(evs)
	if e != nil {
		return held()
	}
	r, a, ok := p.GoalDAGPermissionFactsV1()
	if !ok || !loop.nativeSelectedInitialAskShapeV1(input, r, p) || !time.Now().Before(r.NativeSelectedScope.ExpiresAt) {
		return held()
	}
	var created domain.RunCreatedPayload
	if json.Unmarshal(evs[0].Payload, &created) != nil || len(created.PriorContextRef) > 0 || len(created.ProjectInstructionsRef) > 0 || created.PrevRunID != "" || created.ParentRunID != "" || created.ForkSource != nil || created.GoalDAGSharedOutputRouteV1 != nil {
		return held()
	}
	b := &nativeSelectedInitialAskV1{host: host, journal: journal, config: loop.nativeSelectedInitialAskConfigV1(), facts: NativeSelectedInitialAskFactsV1{Phase: NativeSelectedInitialAskBeginV1, Route: r, Admission: a, Events: evs, Journal: loop.Journal, Registry: loop.Tools, Gate: loop.Gate, Provider: loop.Provider, Model: loop.Model, MaxOutputTokens: loop.MaxOutputTokens}}
	f, e := cloneNativeSelectedInitialAskFactsV1(b.facts)
	if e != nil {
		return held()
	}
	deadline, e := host.BeginNativeSelectedInitialAskV1(ctx, f)
	if e != nil || deadline.IsZero() || deadline.After(r.NativeSelectedScope.ExpiresAt) || !time.Now().Before(deadline) {
		return held()
	}
	b.deadline = deadline
	ac, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if loop.nativeSelectedInitialAskCurrentV1(ac, b, NativeSelectedInitialAskReadyV1, nil, nil) != nil || !loop.nativeSelectedInitialAskShapeV1(input, r, p) {
		return held()
	}
	messages, e := loop.messagesFromEvents(evs, input.Task)
	if e != nil || loop.ContextMaxPromptTokens > 0 && loop.estimatePromptTokens(messages) > loop.ContextMaxPromptTokens {
		return held()
	}
	turn := domain.NewTurnID()
	attempt := domain.NewAttemptID()
	draft := func(kind domain.EventType, payload json.RawMessage) domain.EventDraft {
		return domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, Type: kind, TurnID: &turn, Payload: payload}
	}
	if loop.nativeSelectedInitialAskAppendV1(ac, b, &p, draft(domain.EventTurnOpened, mustJSON(struct {
		Turn int `json:"turn"`
	}{1}))) != nil {
		return held()
	}
	providerKind := loop.ProviderKind
	if providerKind == "" {
		providerKind = "openai_compatible"
	}
	d := draft(domain.EventModelRequestStarted, mustJSON(modelRequestPayload{Provider: providerKind, Model: loop.Model}))
	d.AttemptID = &attempt
	if loop.nativeSelectedInitialAskAppendV1(ac, b, &p, d) != nil {
		return held()
	}
	request := ports.ModelRequest{Model: loop.Model, Messages: messages, Tools: loop.Tools.Specs()}
	requestCtx := ports.WithModelAttempt(ac, ports.ModelAttempt{RunID: input.RunID, ID: attempt, RemainingOutput: b.facts.MaxOutputTokens})
	if loop.nativeSelectedInitialAskCurrentV1(requestCtx, b, NativeSelectedInitialAskBeforeSendV1, &request, nil) != nil {
		return held()
	}
	response, e := loop.callModel(requestCtx, messages)
	if e != nil || response.Usage == nil || response.Usage.CompletionTokens <= 0 || response.Usage.TotalTokens != response.Usage.PromptTokens+response.Usage.CompletionTokens || len(response.ProtocolBlocks) != 0 {
		return held()
	}
	d = draft(domain.EventModelResponseFinished, mustJSON(modelResponsePayload{Text: response.Text, ToolCalls: response.ToolCalls, Usage: response.Usage, StopReason: response.StopReason}))
	d.AttemptID = &attempt
	if loop.nativeSelectedInitialAskAppendV1(ac, b, &p, d) != nil {
		return held()
	}
	usage := budgetUsage{ModelRequests: 1}
	usage.add(response.Usage)
	if loop.responseBudgetExceeded(usage) != nil || len(response.ToolCalls) != 1 {
		return held()
	}
	call := response.ToolCalls[0]
	if call.Name != "apply_patch" || call.ID == "" || containsSensitiveToolCall(call) || loop.Tools.SideEffect(call.Name) != contract.SideEffectWorkspace {
		return held()
	}
	n := r.NativeSelectedScope
	strict, strictErr := canonicaljson.NormalizeObjectMembers(call.Arguments)
	var raw map[string]json.RawMessage
	var literal struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
	}
	if strictErr != nil || json.Unmarshal(strict, &raw) != nil || json.Unmarshal(strict, &literal) != nil || literal.Path != n.LiteralPath || literal.Mode != n.LiteralMode {
		return held()
	}
	// The existing Gate.PlanPatch contract intentionally omits After bytes.
	// This first seam therefore accepts only the exact reviewed absent create;
	// its strict original content directly determines the resulting byte hash
	// and bounded footprint. Update needs a future complete physical preview.
	var content, expectedPreimage *string
	if len(raw) != 4 || json.Unmarshal(raw["content"], &content) != nil || content == nil || json.Unmarshal(raw["expected_sha256"], &expectedPreimage) != nil || expectedPreimage == nil || *expectedPreimage != "absent" {
		return held()
	}
	plan, e := loop.planPatch(call.Arguments)
	if e != nil || plan.Path != n.LiteralPath || plan.Mode != "create" || plan.BeforeHash != "absent" || plan.Exists || len(plan.Before) != 0 || plan.ExecutionBinding != "" || plan.AfterHash != scopedApprovalDigestV1([]byte(*content)) || max(1, uint64(len([]byte(*content)))) > n.MaxFootprintBytes || (plan.After != nil && string(plan.After) != *content) {
		return held()
	}
	decision, e := loop.Gate.Decide(call.Name, call.Arguments)
	if e != nil || decision.Effect != AuthorizationAsk || decision.RuleID != "workspace_write" || !contract.ValidEvidenceDigest(decision.Fingerprint) || decision.ExecutionBinding != "" {
		return held()
	}
	op := domain.NewOperationID()
	d = draft(domain.EventToolCallProposed, mustJSON(toolCallPayload{CallID: call.ID, ToolName: call.Name, Arguments: call.Arguments}))
	d.OperationID = &op
	if loop.nativeSelectedInitialAskAppendV1(ac, b, &p, d) != nil {
		return held()
	}
	if loop.nativeSelectedInitialAskAppendV1(ac, b, &p, policyDecisionDraft(input, turn, op, decision)) != nil {
		return held()
	}
	current, e := loop.Gate.Decide(call.Name, call.Arguments)
	if e != nil || !reflect.DeepEqual(current, decision) {
		return held()
	}
	again, e := loop.planPatch(call.Arguments)
	if e != nil || !reflect.DeepEqual(again, plan) {
		return held()
	}
	d = draft(domain.EventApprovalRequested, mustJSON(struct {
		Fingerprint string `json:"fingerprint"`
		Summary     string `json:"summary"`
		Rule        string `json:"rule"`
	}{decision.Fingerprint, decision.Summary, decision.RuleID}))
	d.OperationID = &op
	if loop.nativeSelectedInitialAskAppendV1(ac, b, &p, d) != nil || p.PendingApproval == nil || p.PendingApproval.OperationID != op || p.PendingApproval.Fingerprint != decision.Fingerprint || p.LastSeq != 8 || loop.nativeSelectedInitialAskCurrentV1(ac, b, NativeSelectedInitialAskCompleteV1, nil, nil) != nil {
		return held()
	}
	return Result{RunID: input.RunID}, &ports.WaitingApprovalError{RunID: input.RunID, OperationID: op, Fingerprint: decision.Fingerprint, Summary: decision.Summary}
}
