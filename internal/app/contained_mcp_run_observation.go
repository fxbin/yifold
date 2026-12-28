// B95 ignored draft: not compiled or executed. No current config/provider use.
package app

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const maxContainedMCPRunSessions = 32
const maxContainedMCPRunOperations = 96

type ContainedMCPRunObservationQuery struct {
	RunID         domain.RunID
	WorkspaceHash string
}

func (q ContainedMCPRunObservationQuery) Valid() bool {
	return learningRunID.MatchString(string(q.RunID)) && contract.ValidContainedMCPLifecycleDigest(q.WorkspaceHash)
}

type ContainedMCPRunOperationWitness struct {
	SkillLearningWitness
	TurnID              domain.TurnID              `json:"turn_id"`
	StartedSequence     uint64                     `json:"started_sequence"`
	StartedEventHash    string                     `json:"started_event_hash"`
	ToolName            string                     `json:"tool_name"`
	Approval            *SkillReuseApprovalWitness `json:"approval,omitempty"`
	ApprovalFingerprint string                     `json:"approval_fingerprint,omitempty"`
}
type ContainedMCPRunSessionObservation struct {
	SessionDigest            string                           `json:"session_digest"`
	Server                   string                           `json:"server"`
	ImageID                  string                           `json:"image_id"`
	PrestartInspectionSHA256 string                           `json:"prestart_inspection_sha256"`
	RunningFacts             []ContainedMCPRunRunningFact     `json:"running_facts"`
	Cleanup                  *ContainedMCPRunOperationWitness `json:"cleanup,omitempty"`
	TerminalInspectionSHA256 string                           `json:"terminal_inspection_sha256,omitempty"`
	Status                   string                           `json:"status"`
}
type ContainedMCPRunRunningFact struct {
	RunningInspectionSHA256 string                          `json:"running_inspection_sha256"`
	Operation               ContainedMCPRunOperationWitness `json:"operation"`
}
type ContainedMCPRunObservation struct {
	RunID                      domain.RunID                        `json:"run_id"`
	WorkspaceHash              string                              `json:"workspace_hash"`
	RunPhase                   string                              `json:"run_phase"`
	ReviewOnly                 bool                                `json:"review_only"`
	ExternalEffectsNotVerified bool                                `json:"external_effects_not_verified"`
	ReuseAuthority             bool                                `json:"reuse_authority"`
	AcceptanceNotEvaluated     bool                                `json:"acceptance_not_evaluated"`
	Status                     string                              `json:"status"`
	Coverage                   string                              `json:"coverage"`
	Sessions                   []ContainedMCPRunSessionObservation `json:"sessions"`
}

// ReadContainedMCPRunObservation uses the original read-only journal and
// frozen evidence, not the current config, MCP daemon/credentials or provider.
// A pending Run is explicitly allowed to be inspected, not dispatched.
func (service Service) ReadContainedMCPRunObservation(ctx context.Context, input TaskScope, q ContainedMCPRunObservationQuery) (ContainedMCPRunObservation, error) {
	var z ContainedMCPRunObservation
	if ctx == nil || ctx.Err() != nil || !q.Valid() || input.Workspace == "" || input.StateDir == "" {
		return z, ErrTaskUnverified
	}
	workspace, wi, e := reviewedSkillPhysicalDirectory(input.Workspace)
	if e != nil || workspace != input.Workspace {
		return z, ErrTaskUnverified
	}
	state, si, e := reviewedSkillPhysicalDirectory(input.StateDir)
	if e != nil || state != input.StateDir || os.SameFile(wi, si) || skillAuthorFoldedContains(workspace, state) || skillAuthorFoldedContains(state, workspace) {
		return z, ErrTaskUnverified
	}
	scope, hash, e := taskMemoryScope(TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()})
	if e != nil || scope.Workspace != workspace || scope.StateDir != state || hash != q.WorkspaceHash {
		return z, ErrTaskUnverified
	}
	current := func() bool {
		return ctx.Err() == nil && reviewedSkillSameDirectory(workspace, wi) && reviewedSkillSameDirectory(state, si)
	}
	if !current() {
		return z, ErrTaskUnverified
	}
	journal, e := openReadOnlyJournalContext(ctx, state, hash)
	if e != nil {
		return z, ErrTaskUnverified
	}
	defer journal.Close()
	events, e := journal.Load(ctx, q.RunID)
	if e != nil || len(events) == 0 || len(events) > maxLearningObservationEvents {
		return z, ErrTaskUnverified
	}
	projection, e := domain.Replay(events)
	if e != nil || projection.ID != q.RunID || projection.WorkspaceHash != hash || checkRunArtifactReferences(events, state, hash) != nil || checkFrozenRunContract(events, state, hash) != nil {
		return z, ErrTaskUnverified
	}
	report := projectContainedMCPRunObservation(events, projection)
	again, e := journal.Load(ctx, q.RunID)
	if e != nil || !reflect.DeepEqual(again, events) || !current() {
		return z, ErrTaskUnverified
	}
	return report, nil
}

func containedMCPRelevantOperation(name string) bool {
	return name == "mcp_discover" || name == contract.MCPQuiesceTool || strings.HasPrefix(name, "mcp__")
}

// Narrowly reuse original B91 exact policy/witness helper for side-effecting
// discovery/business. Internal mcp_close is the fixed local allow only.
func readContainedMCPOperation(op reuseComparisonOperation) (ContainedMCPRunOperationWitness, *contract.ContainedMCPLifecycleObservation, bool) {
	var z ContainedMCPRunOperationWitness
	p, s, t, a := op.proposal, op.start, op.terminal, op.append
	if op.invalid || p.Type != domain.EventToolCallProposed || s.Type != domain.EventOperationStarted || t.Type != domain.EventOperationSucceeded || a.Type != domain.EventToolResultAppended || !mcpLearningSame(s, s) || !mcpLearningSame(p, s) || !mcpLearningSame(t, s) || !mcpLearningSame(a, s) || !(p.Seq < s.Seq && s.Seq < t.Seq && t.Seq < a.Seq) || !skillCandidateSourceIdentifier(string(*s.OperationID)) {
		return z, nil, false
	}
	// Verify unambiguous original event objects, not a last duplicate JSON field.
	for _, event := range []domain.Event{p, s, t, a} {
		if _, e := canonicaljson.NormalizeObjectMembers(event.Payload); e != nil {
			return z, nil, false
		}
	}
	for _, event := range op.policies {
		if _, e := canonicaljson.NormalizeObjectMembers(event.Payload); e != nil {
			return z, nil, false
		}
	}
	for _, event := range []domain.Event{op.ask, op.grant} {
		if event.Seq != 0 {
			if _, e := canonicaljson.NormalizeObjectMembers(event.Payload); e != nil {
				return z, nil, false
			}
		}
	}
	var proposal struct {
		CallID    string          `json:"call_id"`
		ToolName  string          `json:"tool_name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	var exactStart struct {
		ToolName        string `json:"tool_name"`
		SideEffectClass string `json:"side_effect_class"`
		MutationBarrier bool   `json:"mutation_barrier"`
	}
	if json.Unmarshal(p.Payload, &proposal) != nil || proposal.CallID == "" || !containedMCPRelevantOperation(proposal.ToolName) || json.Unmarshal(s.Payload, &exactStart) != nil || exactStart.ToolName != proposal.ToolName || exactStart.SideEffectClass != string(contract.SideEffectProcess) || !exactStart.MutationBarrier {
		return z, nil, false
	}
	approval, fp, ok := mcpLearningApproval(op, proposal.ToolName != contract.MCPQuiesceTool)
	if !ok {
		return z, nil, false
	}
	var terminal struct {
		ToolName           string              `json:"tool_name"`
		Result             contract.ToolResult `json:"result"`
		ResultRef          *contract.Ref       `json:"result_ref"`
		ResultStorageError string              `json:"result_storage_error"`
		HookActions        []json.RawMessage   `json:"hook_actions"`
		Observation        json.RawMessage     `json:"contained_mcp_lifecycle_observation"`
	}
	var appended contract.ToolResult
	if json.Unmarshal(t.Payload, &terminal) != nil || terminal.ToolName != proposal.ToolName || terminal.ResultStorageError != "" || terminal.Result.Truncated || !terminal.Result.OK || terminal.Result.Code != "ok" || len(terminal.HookActions) != 0 || terminal.ResultRef == nil || !contract.ValidContainedMCPLifecycleDigest(terminal.ResultRef.SHA256) || terminal.ResultRef.MediaType != "application/json" || json.Unmarshal(a.Payload, &appended) != nil || !reflect.DeepEqual(terminal.Result, appended) {
		return z, nil, false
	}
	data, e := contract.EncodeRedactedJSON(terminal.Result)
	if e != nil || terminal.ResultRef.Bytes != int64(len(data)) || terminal.ResultRef.SHA256 != reuseDigest(data) {
		return z, nil, false
	}
	if _, e = canonicaljson.NormalizeObjectMembers(proposal.Arguments); e != nil {
		return z, nil, false
	}
	var obs contract.ContainedMCPLifecycleObservation
	if !mcpLearningExact(terminal.Observation, &obs) {
		return z, nil, false
	}
	observed := contract.ValidatedContainedMCPLifecycleObservation(proposal.ToolName, &obs)
	if observed == nil {
		return z, nil, false
	}
	if proposal.ToolName == "mcp_discover" {
		var arg struct {
			Server string `json:"server"`
		}
		if !mcpLearningExact(proposal.Arguments, &arg) || arg.Server != observed.Facts[0].Server {
			return z, nil, false
		}
	}
	if proposal.ToolName == contract.MCPQuiesceTool {
		if strings.TrimSpace(string(proposal.Arguments)) != "{}" || proposal.CallID != "yifold-mcp-close-"+string(*s.OperationID) {
			return z, nil, false
		}
		var close struct {
			ClientSessionsClosed     int `json:"client_sessions_closed"`
			RemoteReleaseUnsupported int `json:"remote_release_unsupported"`
		}
		if !mcpLearningExact(terminal.Result.Data, &close) || close.ClientSessionsClosed != len(observed.Facts) || close.RemoteReleaseUnsupported != 0 {
			return z, nil, false
		}
	}
	z = ContainedMCPRunOperationWitness{SkillLearningWitness: SkillLearningWitness{OperationID: *s.OperationID, TerminalSequence: t.Seq, TerminalEventHash: t.EventHash, AppendedSequence: a.Seq, AppendedEventHash: a.EventHash, ResultSHA256: terminal.ResultRef.SHA256}, TurnID: *s.TurnID, StartedSequence: s.Seq, StartedEventHash: s.EventHash, ToolName: proposal.ToolName}
	if proposal.ToolName != contract.MCPQuiesceTool {
		z.Approval = &approval
		z.ApprovalFingerprint = fp
	}
	return z, observed, true
}

// Absent or contradictory history cannot imply a complete paired lifecycle.
// This first version intentionally treats mixed/unattributed process history
// as partial and does not make a claim about old uncontained servers.
func projectContainedMCPRunObservation(events []domain.Event, p domain.RunProjection) ContainedMCPRunObservation {
	out := ContainedMCPRunObservation{RunID: p.ID, WorkspaceHash: p.WorkspaceHash, RunPhase: p.Phase(), ReviewOnly: true, ExternalEffectsNotVerified: true, AcceptanceNotEvaluated: true, Status: "not_observed", Coverage: "complete", Sessions: []ContainedMCPRunSessionObservation{}}
	if len(events) > maxLearningObservationEvents {
		out.Status = "unconfirmed"
		out.Coverage = "unavailable"
		return out
	}
	byOp := map[domain.OperationID]*reuseComparisonOperation{}
	ordered := []*reuseComparisonOperation{}
	partial := false
	for _, e := range events {
		if e.Type == domain.EventOperationSucceeded || e.Type == domain.EventOperationFailed || e.Type == domain.EventOperationReconciled || e.Type == domain.EventOperationCancelled {
			var metadata struct {
				Contained json.RawMessage `json:"contained_mcp_lifecycle_observation"`
			}
			if json.Unmarshal(e.Payload, &metadata) == nil && len(metadata.Contained) != 0 && (e.OperationID == nil || byOp[*e.OperationID] == nil || e.Type != domain.EventOperationSucceeded) {
				out.Status = "unconfirmed"
				out.Coverage = "partial"
				return out
			}
		}
		if e.OperationID == nil {
			continue
		}
		id := *e.OperationID
		if e.Type == domain.EventToolCallProposed {
			var q struct {
				ToolName string `json:"tool_name"`
			}
			if json.Unmarshal(e.Payload, &q) != nil || !containedMCPRelevantOperation(q.ToolName) {
				continue
			}
			if o := byOp[id]; o != nil {
				o.invalid = true
				continue
			}
			if len(ordered) >= maxContainedMCPRunOperations {
				out.Status = "unconfirmed"
				out.Coverage = "unavailable"
				return out
			}
			o := &reuseComparisonOperation{}
			o.proposal = e
			byOp[id] = o
			ordered = append(ordered, o)
			continue
		}
		o := byOp[id]
		if o == nil {
			continue
		}
		var target *domain.Event
		switch e.Type {
		case domain.EventPolicyDecided:
			o.policies = append(o.policies, e)
			if len(o.policies) > 2 {
				o.invalid = true
			}
		case domain.EventApprovalRequested:
			target = &o.ask
		case domain.EventApprovalGranted:
			target = &o.grant
		case domain.EventOperationStarted:
			target = &o.start
		case domain.EventOperationSucceeded, domain.EventOperationFailed:
			target = &o.terminal
		case domain.EventToolResultAppended:
			target = &o.append
		case domain.EventOperationCancelled, domain.EventOperationReconciled, domain.EventApprovalDenied, domain.EventApprovalGrantedBoundedV1:
			o.invalid = true
		}
		if target != nil {
			if target.Seq != 0 {
				o.invalid = true
			} else {
				*target = e
			}
		}
	}
	sessions := map[string]*ContainedMCPRunSessionObservation{}
	contradiction := false
	// Initial version excludes duplicate/overlap and bounds whole original history.
	var lastEnd uint64
	for _, o := range ordered {
		if o.start.Seq == 0 {
			partial = true
			continue
		} // pending or denied are never observed success.
		witness, obs, ok := readContainedMCPOperation(*o)
		if !ok {
			partial = true
			continue
		}
		if o.proposal.Seq <= lastEnd {
			contradiction = true
			break
		}
		lastEnd = o.append.Seq
		for _, f := range obs.Facts {
			row := sessions[f.SessionDigest]
			if row == nil {
				if f.Stage != contract.ContainedMCPLifecycleObservedRunning || len(sessions) >= maxContainedMCPRunSessions {
					contradiction = true
					break
				}
				row = &ContainedMCPRunSessionObservation{SessionDigest: f.SessionDigest, Server: f.Server, ImageID: f.ImageID, PrestartInspectionSHA256: f.PrestartInspectionSHA256, RunningFacts: []ContainedMCPRunRunningFact{}, Status: "cleanup_unconfirmed"}
				sessions[f.SessionDigest] = row
			}
			if row.Server != f.Server || row.ImageID != f.ImageID || row.PrestartInspectionSHA256 != f.PrestartInspectionSHA256 || row.Cleanup != nil {
				contradiction = true
				break
			}
			if f.Stage == contract.ContainedMCPLifecycleObservedRunning {
				row.RunningFacts = append(row.RunningFacts, ContainedMCPRunRunningFact{f.RunningInspectionSHA256, witness})
				continue
			}
			// Must match the original last running observation for this session, not any other proof.
			if len(row.RunningFacts) == 0 || row.RunningFacts[len(row.RunningFacts)-1].RunningInspectionSHA256 != f.RunningInspectionSHA256 {
				contradiction = true
				break
			}
			cleanup := witness
			row.Cleanup = &cleanup
			row.TerminalInspectionSHA256 = f.TerminalInspectionSHA256
			row.Status = "reaped_observed"
		}
		if contradiction {
			break
		}
	}
	if contradiction {
		out.Status = "unconfirmed"
		out.Coverage = "partial"
		return out
	} // do not expose misleading partial pair.
	for _, row := range sessions {
		out.Sessions = append(out.Sessions, *row)
		if row.Cleanup == nil {
			partial = true
		}
	}
	slices.SortFunc(out.Sessions, func(a, b ContainedMCPRunSessionObservation) int {
		return strings.Compare(a.SessionDigest, b.SessionDigest)
	})
	if len(out.Sessions) > 0 {
		out.Status = "observed"
	}
	if partial || p.PendingApproval != nil || p.PendingOperation != nil || !p.Terminal() {
		out.Coverage = "partial"
		if len(out.Sessions) > 0 {
			out.Status = "partial"
		} else {
			out.Status = "unconfirmed"
		}
	}
	return out
}
