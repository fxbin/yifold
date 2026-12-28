package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/adapters/mcpclient"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// SkillMCPLearningObservation 仅是旧 MCP 路径中实际观察的过程，不是可复用授权。
type SkillMCPLearningObservation struct {
	ObservationDigest string                    `json:"observation_digest"`
	Server            string                    `json:"server"`
	Alias             string                    `json:"alias"`
	CatalogDigest     string                    `json:"catalog_digest"`
	ToolDigest        string                    `json:"tool_digest"`
	UnobservedSearch  SkillLearningWitness      `json:"unobserved_search"`
	Discovery         SkillLearningWitness      `json:"discovery"`
	ExposureSearch    SkillLearningWitness      `json:"exposure_search"`
	Business          SkillLearningWitness      `json:"business"`
	DiscoveryApproval SkillReuseApprovalWitness `json:"discovery_approval"`
	BusinessApproval  SkillReuseApprovalWitness `json:"business_approval"`
}
type SkillMCPLearningReview struct {
	Status                       string                        `json:"status"`
	Coverage                     string                        `json:"coverage"`
	CurrentCapabilityNotVerified bool                          `json:"current_capability_not_verified"`
	ReuseAuthority               bool                          `json:"reuse_authority"`
	Observations                 []SkillMCPLearningObservation `json:"observations"`
}

type mcpLearningStep struct {
	name                string
	args                json.RawMessage
	result              contract.ToolResult
	witness             SkillLearningWitness
	approval            SkillReuseApprovalWitness
	end, begin          uint64
	approvalFingerprint string
}

var mcpLearningServer = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func mcpLearningRelevant(name string) bool {
	return name == "mcp_discover" || name == "tool_search" || strings.HasPrefix(name, "mcp__")
}
func mcpLearningExact(raw json.RawMessage, value any) bool {
	if len(raw) == 0 || len(raw) > 64<<10 {
		return false
	}
	norm, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil || json.Unmarshal(raw, value) != nil {
		return false
	}
	b, e := json.Marshal(value)
	if e != nil {
		return false
	}
	n, e := canonicaljson.NormalizeObjectMembers(b)
	return e == nil && bytes.Equal(norm, n)
}
func mcpLearningSame(e, ref domain.Event) bool {
	return reuseComparisonEventHash(e) && e.RunID == ref.RunID && e.WorkspaceHash == ref.WorkspaceHash && e.OperationID != nil && ref.OperationID != nil && *e.OperationID == *ref.OperationID && e.TurnID != nil && ref.TurnID != nil && *e.TurnID == *ref.TurnID
}
func mcpLearningApproval(op reuseComparisonOperation, process bool) (SkillReuseApprovalWitness, string, bool) {
	var z SkillReuseApprovalWitness
	if !process {
		return z, "", op.ask.Seq == 0 && op.grant.Seq == 0 && len(op.policies) == 1 && op.proposal.Seq < op.policies[0].Seq && op.policies[0].Seq < op.start.Seq && reuseComparisonPolicy(op.policies[0], op.start, "allow", "mcp_tool", "")
	}
	a, g := op.ask, op.grant
	if !mcpLearningSame(a, op.start) || !mcpLearningSame(g, op.start) || len(op.policies) != 2 || !(op.proposal.Seq < op.policies[0].Seq && op.policies[0].Seq < a.Seq && a.Seq < g.Seq && g.Seq < op.policies[1].Seq && op.policies[1].Seq < op.start.Seq) {
		return z, "", false
	}
	var ask struct{ Fingerprint, Rule string }
	var grant struct{ Fingerprint, Actor string }
	if json.Unmarshal(a.Payload, &ask) != nil || json.Unmarshal(g.Payload, &grant) != nil || ask.Rule != "mcp_tool" || grant.Actor != "user" || !contract.ValidEvidenceDigest(ask.Fingerprint) || ask.Fingerprint != grant.Fingerprint || !reuseComparisonPolicy(op.policies[0], op.start, "ask", "mcp_tool", ask.Fingerprint) || !reuseComparisonPolicy(op.policies[1], op.start, "allow", "approved_once", ask.Fingerprint) {
		return z, "", false
	}
	return SkillReuseApprovalWitness{OperationID: *a.OperationID, AskSequence: a.Seq, AskEventHash: a.EventHash, GrantSequence: g.Seq, GrantEventHash: g.EventHash}, ask.Fingerprint, true
}
func readMCPLearningStep(op reuseComparisonOperation) (mcpLearningStep, bool) {
	var out mcpLearningStep
	p, s, t, a := op.proposal, op.start, op.terminal, op.append
	if op.invalid || !mcpLearningSame(s, s) || !mcpLearningSame(p, s) || !mcpLearningSame(t, s) || !mcpLearningSame(a, s) || !(p.Seq < s.Seq && s.Seq < t.Seq && t.Seq < a.Seq) || !skillCandidateSourceIdentifier(string(*s.OperationID)) {
		return out, false
	}
	var proposal struct {
		CallID    string          `json:"call_id"`
		ToolName  string          `json:"tool_name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	var start candidateSourceStart
	if json.Unmarshal(p.Payload, &proposal) != nil || proposal.CallID == "" || !mcpLearningRelevant(proposal.ToolName) || json.Unmarshal(s.Payload, &start) != nil || start.ToolName != proposal.ToolName {
		return out, false
	}
	process := proposal.ToolName != "tool_search"
	expected := contract.SideEffectNone
	if process {
		expected = contract.SideEffectProcess
	}
	if start.SideEffectClass != string(expected) {
		return out, false
	}
	approval, fp, ok := mcpLearningApproval(op, process)
	if !ok {
		return out, false
	}
	var terminal struct {
		ToolName           string              `json:"tool_name"`
		Result             contract.ToolResult `json:"result"`
		ResultRef          *contract.Ref       `json:"result_ref"`
		HookActions        []json.RawMessage   `json:"hook_actions"`
		ResultStorageError string              `json:"result_storage_error"`
	}
	var appended contract.ToolResult
	if json.Unmarshal(t.Payload, &terminal) != nil || terminal.ToolName != proposal.ToolName || terminal.ResultStorageError != "" || terminal.Result.Truncated || len(terminal.HookActions) != 0 || terminal.ResultRef == nil || !contract.ValidEvidenceDigest(terminal.ResultRef.SHA256) || terminal.ResultRef.MediaType != "application/json" || json.Unmarshal(a.Payload, &appended) != nil || !reflect.DeepEqual(terminal.Result, appended) {
		return out, false
	}
	data, e := contract.EncodeRedactedJSON(terminal.Result)
	if e != nil || terminal.ResultRef.Bytes != int64(len(data)) || terminal.ResultRef.SHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256(data)) {
		return out, false
	}
	if t.Type == domain.EventOperationSucceeded {
		if !terminal.Result.OK || terminal.Result.Code != "ok" {
			return out, false
		}
	} else if t.Type != domain.EventOperationFailed || terminal.Result.OK || terminal.Result.Code != "mcp_catalog_not_observed" || proposal.ToolName != "tool_search" {
		return out, false
	}
	if _, e = canonicaljson.NormalizeObjectMembers(proposal.Arguments); e != nil {
		return out, false
	}
	return mcpLearningStep{proposal.ToolName, proposal.Arguments, terminal.Result, SkillLearningWitness{OperationID: *s.OperationID, TerminalSequence: t.Seq, TerminalEventHash: t.EventHash, AppendedSequence: a.Seq, AppendedEventHash: a.EventHash, ResultSHA256: terminal.ResultRef.SHA256}, approval, a.Seq, p.Seq, fp}, true
}

// 暂只提炼唯一四步明确 deferred 路径；复杂或多次重发现的历史保守 partial，
// 不拼接不同目录、操作或失败后的成功文字。仅使用已验证的原事件与制品。
func mcpLearningObservations(events []domain.Event) SkillMCPLearningReview {
	out := SkillMCPLearningReview{Status: "none_observed", Coverage: "complete", CurrentCapabilityNotVerified: true, Observations: []SkillMCPLearningObservation{}}
	if len(events) > maxLearningObservationEvents {
		out.Coverage = "partial"
		return out
	}
	ops := map[domain.OperationID]*reuseComparisonOperation{}
	var ordered []*reuseComparisonOperation
	for _, e := range events {
		if e.OperationID == nil {
			continue
		}
		id := *e.OperationID
		if e.Type == domain.EventToolCallProposed {
			var p struct {
				ToolName string `json:"tool_name"`
			}
			if json.Unmarshal(e.Payload, &p) != nil || !mcpLearningRelevant(p.ToolName) {
				continue
			}
			if prior := ops[id]; prior != nil {
				prior.invalid = true
				continue
			}
			if len(ordered) >= 4 {
				out.Coverage = "partial"
				return out
			}
			o := &reuseComparisonOperation{}
			o.proposal = e
			ops[id] = o
			ordered = append(ordered, o)
			continue
		}
		o := ops[id]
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
	if len(ordered) != 4 {
		if len(ordered) > 0 {
			out.Coverage = "partial"
		}
		return out
	}
	steps := make([]mcpLearningStep, 4)
	for i, o := range ordered {
		s, ok := readMCPLearningStep(*o)
		if !ok || i > 0 && steps[i-1].end >= s.begin {
			out.Coverage = "partial"
			return out
		}
		steps[i] = s
	}
	u, d, x, b := steps[0], steps[1], steps[2], steps[3]
	type searchArgs struct {
		Query  string `json:"query"`
		Server string `json:"server,omitempty"`
		Limit  int    `json:"limit,omitempty"`
	}
	var ua, xa searchArgs
	var da struct {
		Server string `json:"server"`
	}
	if u.name != "tool_search" || u.result.OK || u.result.Code != "mcp_catalog_not_observed" || d.name != "mcp_discover" || !d.result.OK || x.name != "tool_search" || !x.result.OK || !b.result.OK || !strings.HasPrefix(b.name, "mcp__") || !mcpLearningExact(u.args, &ua) || !mcpLearningExact(x.args, &xa) || !mcpLearningExact(d.args, &da) || !mcpLearningServer.MatchString(da.Server) || ua.Server != da.Server || xa.Server != da.Server || strings.TrimSpace(ua.Query) == "" || strings.TrimSpace(xa.Query) == "" || ua.Limit < 0 || ua.Limit > config.MaxMCPSearchResults || xa.Limit < 0 || xa.Limit > config.MaxMCPSearchResults || d.approvalFingerprint == b.approvalFingerprint {
		out.Coverage = "partial"
		return out
	}
	selected, e := mcpclient.ReadHistoricalSelection(d.result.Data, x.result.Data)
	if e != nil || selected.Server != da.Server || selected.Alias != b.name || d.result.SHA256 != selected.CatalogDigest {
		out.Coverage = "partial"
		return out
	}
	observation := SkillMCPLearningObservation{Server: selected.Server, Alias: selected.Alias, CatalogDigest: selected.CatalogDigest, ToolDigest: selected.ToolDigest, UnobservedSearch: u.witness, Discovery: d.witness, ExposureSearch: x.witness, Business: b.witness, DiscoveryApproval: d.approval, BusinessApproval: b.approval}
	digest, err := mcpLearningObservationDigest(events[0].RunID, events[0].WorkspaceHash, observation)
	if err != nil || !contract.ValidEvidenceDigest(digest) {
		out.Coverage = "partial"
		return out
	}
	observation.ObservationDigest = digest
	out.Status = "observed_needs_independent_review"
	out.Observations = append(out.Observations, observation)
	return out
}

// 稳定身份只绑定原Run/工作区及确切非敏感历史事实；不是授权或当前目录证明。
func mcpLearningObservationDigest(run domain.RunID, hash string, o SkillMCPLearningObservation) (string, error) {
	o.ObservationDigest = ""
	return canonicaljson.Fingerprint("yifold.skill-mcp-learning-observation.v1", struct {
		RunID         domain.RunID                `json:"run_id"`
		WorkspaceHash string                      `json:"workspace_hash"`
		Observation   SkillMCPLearningObservation `json:"observation"`
	}{run, hash, o})
}
