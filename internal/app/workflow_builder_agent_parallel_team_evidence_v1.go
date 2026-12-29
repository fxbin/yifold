package app

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// This report is a bounded view of one original completed Team, not a Task
// receipt, a transport receipt or a claim about the current workspace.
const (
	builderTeamEvidenceWorkflowMaxBytesV1 = 16 << 20
	builderTeamEvidenceJournalMaxBytesV1  = 32 << 20
	builderTeamEvidenceMaxEventsV1        = 512
)

type BuilderParallelTeamDecisionEvidenceV1 struct {
	Actor        string `json:"actor"`
	Decision     string `json:"decision"`
	ReviewDigest string `json:"review_digest"`
}
type BuilderParallelTeamAutoJoinEvidenceV1 struct {
	Mode                  string       `json:"mode"`
	StepID                string       `json:"step_id"`
	RunID                 domain.RunID `json:"run_id"`
	Deadline              string       `json:"deadline"`
	TotalMaxModelRequests uint64       `json:"total_max_model_requests"`
}

// BuilderParallelTeamEvidenceV1 contains recorded-event-chain coordinates
// and bounded journal metadata. Usage is provider-reported token totals, not
// a billing, HTTP-attempt or Task acceptance estimate.
type BuilderParallelTeamEvidenceV1 struct {
	ReviewOnly        bool                                   `json:"review_only"`
	Authorization     string                                 `json:"authorization"`
	WorkspaceHash     string                                 `json:"workspace_hash"`
	WorkflowID        workflow.ID                            `json:"workflow_id"`
	LaunchID          string                                 `json:"launch_id"`
	Status            string                                 `json:"status"`
	Sequence          uint64                                 `json:"sequence"`
	EventHash         string                                 `json:"event_hash"`
	RootClaimHash     string                                 `json:"root_claim_hash"`
	JoinClaimHash     string                                 `json:"join_claim_hash"`
	RootsReviewDigest string                                 `json:"roots_review_digest"`
	JoinReviewDigest  string                                 `json:"join_review_digest"`
	HumanStepID       string                                 `json:"human_step_id"`
	Decision          *BuilderParallelTeamDecisionEvidenceV1 `json:"decision,omitempty"`
	AutoJoin          *BuilderParallelTeamAutoJoinEvidenceV1 `json:"auto_join,omitempty"`
	Runs              [3]BuilderParallelTeamRunEvidenceV1    `json:"runs"`
	Usage             BuilderParallelTeamUsageV1             `json:"usage"`
	UsageComplete     bool                                   `json:"usage_complete"`
	EvidenceKind      string                                 `json:"evidence_kind"`
	ArtifactEvidence  string                                 `json:"artifact_evidence"`
	TransportEvidence string                                 `json:"transport_evidence"`
}

func boundedBuilderTeamEvidenceColdV1(c *builderAcceptedHandoffColdV1) bool {
	if c == nil {
		return false
	}
	w, j := c.files["workflow.db"], c.files["runs.db"]
	return w != nil && j != nil && w.Size() > 0 && j.Size() > 0 &&
		w.Size() <= builderTeamEvidenceWorkflowMaxBytesV1 && j.Size() <= builderTeamEvidenceJournalMaxBytesV1
}

func addBuilderTeamEvidenceUsageV1(sum *BuilderParallelTeamUsageV1, v BuilderParallelTeamUsageV1) bool {
	// Each Run has a bounded number of event-derived attempts. Numeric usage
	// itself is untrusted until checked, and totals must not overflow.
	dst := []*int64{&sum.ProviderReported.Input, &sum.ProviderReported.Output, &sum.ProviderReported.Total}
	src := []int64{v.ProviderReported.Input, v.ProviderReported.Output, v.ProviderReported.Total}
	for i, n := range src {
		if n < 0 || *dst[i] < 0 || n > math.MaxInt64-*dst[i] {
			return false
		}
		*dst[i] += n
	}
	sum.ReportedAttempts += v.ReportedAttempts
	sum.EstimatedAttempts += v.EstimatedAttempts
	sum.MissingAttempts += v.MissingAttempts
	return true
}

// Select only the current original workflow head; a rejected/unknown or
// historical seq2 after acceptance is not a current report.
func builderTeamEvidenceCurrentHeadV1(r workflow.BuilderAgentParallelRootsReservationV1, expected string) (string, uint64, bool) {
	if r.Join == nil || r.JoinEvent == nil || r.JoinEvent.Seq != 2 {
		return "", 0, false
	}
	if r.Decision == nil && r.DecisionEvent == nil && r.JoinEvent.EventHash == expected {
		return "waiting_human", 2, true
	}
	if r.Decision != nil && r.DecisionEvent != nil && r.DecisionEvent.Seq == 3 &&
		r.DecisionEvent.EventHash == expected && r.Decision.Actor == "human" && r.Decision.Decision == "accepted" {
		return "accepted", 3, true
	}
	return "", 0, false
}

func builderTeamEvidenceRecordedRefV1(raw json.RawMessage, media string, expected []byte) bool {
	exact, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return false
	}
	var fields map[string]json.RawMessage
	var ref contract.Ref
	var preview *string
	if json.Unmarshal(exact, &fields) != nil || len(fields) != 4 ||
		len(fields["sha256"]) == 0 || len(fields["bytes"]) == 0 || len(fields["media_type"]) == 0 ||
		json.Unmarshal(fields["truncated_preview"], &preview) != nil || preview == nil ||
		json.Unmarshal(exact, &ref) != nil {
		return false
	}
	return ref.MediaType == media && ref.Bytes > 0 && ref.Bytes == int64(len(expected)) &&
		ref.SHA256 == workflow.BuilderAgentParallelGoalDigestV1(string(expected))
}

func builderTeamEvidencePriorRefV1(i int, raw json.RawMessage, context []byte) bool {
	if i < 2 {
		return len(raw) == 0
	}
	return i == 2 && builderTeamEvidenceRecordedRefV1(raw, "text/plain", context)
}

// Replay only the selected recorded Run. Verify the original creation and
// recorded link ref against its expected canonical bytes without opening
// that, its config, or any other referenced artifact.
func builderTeamEvidenceRunV1(s builderParallelScopeV1, r workflow.BuilderAgentParallelRootsReservationV1, i int, events []domain.Event, joinContext []byte) (BuilderAgentParallelRootViewV1, domain.RunProjection, error) {
	var zero BuilderAgentParallelRootViewV1
	bad := func() (BuilderAgentParallelRootViewV1, domain.RunProjection, error) {
		return zero, domain.RunProjection{}, workflow.ErrConflict
	}
	if len(events) == 0 || len(events) > builderTeamEvidenceMaxEventsV1 || i < 0 || i > 2 || r.Join == nil {
		return bad()
	}
	var claim workflow.BuilderAgentParallelRootClaimV1
	var expected []byte
	var media string
	var err error
	if i < 2 {
		claim = r.Claim.Claims[i]
		expected, err = canonicaljson.Marshal(builderParallelLink(r, i))
		media = builderParallelRootMediaV1
	} else {
		claim = r.Join.Claims[0]
		expected, err = canonicaljson.Marshal(builderParallelJoinLink(r))
		media = builderParallelJoinMediaV1
	}
	if err != nil {
		return bad()
	}
	first, last := events[0], events[len(events)-1]
	p, err := domain.Replay(events)
	if err != nil || first.Type != domain.EventRunCreated || first.EventID != claim.CreationEventID || p.ID != claim.RunID ||
		p.WorkspaceHash != s.hash || p.Workspace != s.scope.Workspace || p.SessionID != claim.SessionID ||
		p.ParentRunID != "" || p.PrevRunID != "" || p.ForkSource != nil || p.ConfigFingerprint != r.Claim.WorkerConfigFingerprint ||
		p.Task != r.Claim.Draft.Nodes[i].Goal || p.LastMutationSeq != 0 || len(p.Children) != 0 || p.State != domain.RunCompleted ||
		last.Type != domain.EventRunCompleted || p.LastSeq != last.Seq || p.PendingApproval != nil || p.PendingOperation != nil ||
		!builderParallelAnswerV1(p.LastAssistantMessage) {
		return bad()
	}
	var created struct {
		TaskRef json.RawMessage `json:"task_ref"`
		Limit   uint64          `json:"workflow_max_model_requests"`
		Prior   json.RawMessage `json:"prior_context_ref"`
		Project json.RawMessage `json:"project_instructions_ref"`
	}
	if json.Unmarshal(first.Payload, &created) != nil || created.Limit != claim.Allowance ||
		len(created.Project) != 0 || !builderTeamEvidenceRecordedRefV1(created.TaskRef, media, expected) ||
		!builderTeamEvidencePriorRefV1(i, created.Prior, joinContext) {
		return bad()
	}
	out := BuilderAgentParallelRootViewV1{StepID: claim.StepID, RunID: claim.RunID, Status: "succeeded", Sequence: last.Seq, EventHash: last.EventHash, ResponseDigest: workflow.BuilderAgentParallelGoalDigestV1(p.LastAssistantMessage)}
	opened, started := 0, 0
	for _, ev := range events {
		switch ev.Type {
		case domain.EventTurnOpened:
			opened++
		case domain.EventModelRequestStarted:
			out.ModelAttempts++
		case domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1, domain.EventOperationReconciled:
			return bad()
		case domain.EventToolCallProposed, domain.EventToolResultAppended:
			if i == 2 {
				return bad()
			}
		case domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled:
			if i == 2 {
				return bad()
			}
			var body struct {
				ToolName        string `json:"tool_name"`
				SideEffectClass string `json:"side_effect_class"`
				MutationBarrier bool   `json:"mutation_barrier"`
			}
			if json.Unmarshal(ev.Payload, &body) != nil || !builderParallelToolV1(body.ToolName) ||
				ev.Type == domain.EventOperationStarted && (body.SideEffectClass != "none" || body.MutationBarrier) {
				return bad()
			}
			if ev.Type == domain.EventOperationStarted {
				started++
			}
			if ev.Type == domain.EventOperationSucceeded {
				out.Reads++
			}
		}
	}
	if out.ModelAttempts < 1 || uint64(out.ModelAttempts) > claim.Allowance || i == 2 && (out.ModelAttempts != 1 || started != 0 || out.Reads != 0) ||
		i < 2 && r.Claim.Budget != nil && (opened > r.Claim.Budget.RootMaxTurns || started > r.Claim.Budget.RootMaxToolCalls || out.Reads > r.Claim.Budget.RootMaxToolCalls) {
		return bad()
	}
	return out, p, nil
}

func readBuilderTeamEvidenceClaimV1(ctx context.Context, cold *builderAcceptedHandoffColdV1, s builderParallelScopeV1, launch string) (workflow.BuilderAgentParallelRootsReservationV1, error) {
	var zero workflow.BuilderAgentParallelRootsReservationV1
	if !cold.stable(ctx) {
		return zero, workflow.ErrConflict
	}
	store, e := workflowsqlite.OpenBuilderJoinColdV1(ctx, workflowDBPath(s.scope.StateDir, s.hash), cold.files["workflow.db"])
	if e != nil {
		return zero, e
	}
	r, e := store.ReadBuilderParallelTeamClaimV1(ctx, s.hash, launch)
	ce := store.Close()
	if e != nil || ce != nil || !cold.stable(ctx) || r.Claim.ScopeDigest != s.digest {
		return zero, workflow.ErrConflict
	}
	return r, nil
}

// ReadBuilderParallelTeamEvidenceV1 checks one exact CURRENT recorded Team
// chain (seq2 waiting_human or seq3 accepted). It never loads current config,
// artifact bodies or unrelated workflow chains, starts a model or accepts a Task.
func (Service) ReadBuilderParallelTeamEvidenceV1(ctx context.Context, input WorkflowScope, launchID, expectedHead string) (BuilderParallelTeamEvidenceV1, error) {
	var zero BuilderParallelTeamEvidenceV1
	fail := func() (BuilderParallelTeamEvidenceV1, error) { return zero, workflow.ErrConflict }
	if ctx == nil || ctx.Err() != nil || !workflow.DefinitionID(launchID).Valid() ||
		len(expectedHead) != 64 || !contract.ValidEvidenceDigest("sha256:"+expectedHead) {
		return fail()
	}
	input.Config = config.Defaults()
	s, err := resolveBuilderParallelScopeV1(input)
	if err != nil {
		return fail()
	}
	cold, err := openBuilderAcceptedHandoffColdV1(ctx, s)
	if err != nil {
		return fail()
	}
	defer cold.anchor.close()
	if !boundedBuilderTeamEvidenceColdV1(cold) || !cold.stable(ctx) {
		return fail()
	}
	r, err := readBuilderTeamEvidenceClaimV1(ctx, cold, s, launchID)
	status, seq, ok := builderTeamEvidenceCurrentHeadV1(r, expectedHead)
	if err != nil || !ok {
		return fail()
	}
	out := BuilderParallelTeamEvidenceV1{
		ReviewOnly: true, Authorization: "none", WorkspaceHash: s.hash, WorkflowID: r.WorkflowID, LaunchID: launchID,
		Status: status, Sequence: seq, EventHash: expectedHead, RootClaimHash: r.Event.EventHash, JoinClaimHash: r.JoinEvent.EventHash,
		RootsReviewDigest: r.Claim.ReviewDigest, JoinReviewDigest: r.Join.ReviewDigest, HumanStepID: r.Claim.Draft.Nodes[3].ID,
		EvidenceKind: "recorded_event_chain_v1", ArtifactEvidence: "not_checked", TransportEvidence: "unavailable",
	}
	if r.Decision != nil {
		out.Decision = &BuilderParallelTeamDecisionEvidenceV1{Actor: r.Decision.Actor, Decision: r.Decision.Decision, ReviewDigest: r.Decision.ReviewDigest}
	}
	if a := r.Claim.AutoJoin; a != nil {
		out.AutoJoin = &BuilderParallelTeamAutoJoinEvidenceV1{Mode: a.Mode, StepID: a.Join.StepID, RunID: a.Join.RunID, Deadline: a.Deadline, TotalMaxModelRequests: a.TotalMaxModelRequests}
	}
	j, err := journalsqlite.OpenBuilderJoinColdV1(ctx, filepath.Join(filepath.Dir(workflowDBPath(s.scope.StateDir, s.hash)), "runs.db"), cold.files["runs.db"])
	if err != nil {
		return fail()
	}
	err = j.WithRunReadSnapshot(ctx, func(snapshot *journalsqlite.RunReadSnapshot) error {
		var answers [2]builderParallelJoinAnswerV1
		var facts builderParallelJoinFactsV1
		for i, claim := range [3]workflow.BuilderAgentParallelRootClaimV1{r.Claim.Claims[0], r.Claim.Claims[1], r.Join.Claims[0]} {
			events, e := snapshot.LoadBuilderParallelTeamEvidenceV1(ctx, claim.RunID)
			if e != nil {
				return workflow.ErrConflict
			}
			v, p, e := builderTeamEvidenceRunV1(s, r, i, events, []byte(facts.context))
			if e != nil {
				return workflow.ErrConflict
			}
			if i < 2 {
				facts.proofs[i] = builderParallelAnswerProofV1(v, p.LastAssistantMessage)
				answers[i] = builderParallelJoinAnswerV1{StepID: v.StepID, RunID: v.RunID, Answer: p.LastAssistantMessage}
				if i == 1 {
					raw, e := canonicaljson.Marshal(answers)
					if e != nil || len(raw) > workflow.BuilderAgentParallelJoinContextMaxBytesV1 {
						return workflow.ErrConflict
					}
					facts.context = string(raw)
					if !builderParallelJoinFactsMatchV1(facts, *r.Join) {
						return workflow.ErrConflict
					}
				}
			} else if r.Decision != nil && r.Decision.Join != builderParallelAnswerProofV1(v, p.LastAssistantMessage) {
				return workflow.ErrConflict
			}
			row, e := projectBuilderParallelTeamRunEvidenceV1(v, events)
			if e != nil || !addBuilderTeamEvidenceUsageV1(&out.Usage, row.Usage) {
				return workflow.ErrConflict
			}
			out.Runs[i] = row
		}
		return nil
	})
	ce := j.Close()
	if err != nil || ce != nil || !cold.stable(ctx) {
		return fail()
	}
	again, err := readBuilderTeamEvidenceClaimV1(ctx, cold, s, launchID)
	if err != nil || !sameBuilderParallelHeadV1(again, r) || !cold.stable(ctx) || !s.unchanged() || ctx.Err() != nil {
		return fail()
	}
	out.UsageComplete = out.Usage.EstimatedAttempts == 0 && out.Usage.MissingAttempts == 0
	return out, nil
}
