// [INPUT]: Reviewed immutable Builder graph, original scope and both reserved identity tuples.
// [OUTPUT]: One canonical durable root-pair reservation; never evidence of Run creation or dispatch.
// [POS]: Separate schema10 contract, deliberately not a member of ordinary workflow replay.
package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const BuilderAgentParallelRootsSchemaV1 uint32 = 10
const BuilderAgentParallelRootsClaimedV1 EventType = "builder_agent_parallel_roots_claimed_v1"
const BuilderAgentParallelRootsMaxPayloadV1 = 16 * 1024

// BuilderAgentParallelRootClaimV1 is a reserved identity, not a Run or a dispatch receipt.
type BuilderAgentParallelRootClaimV1 struct {
	StepID          string       `json:"step_id"`
	RunID           domain.RunID `json:"run_id"`
	CreationEventID string       `json:"creation_event_id"`
	SessionID       string       `json:"session_id"`
	GoalDigest      string       `json:"goal_digest"`
	Allowance       uint64       `json:"allowance"`
}

// BuilderAgentParallelRootsClaimV1 freezes the exact reviewed dynamic graph and
// the entire first root wave in a single event. The original draft, admission
// and physical scope are independently authenticated by the App at confirmation.
type BuilderAgentParallelRootsClaimV1 struct {
	LaunchID                string                                `json:"launch_id"`
	DraftID                 string                                `json:"draft_id"`
	DraftRevision           uint64                                `json:"draft_revision"`
	DraftDigest             string                                `json:"draft_digest"`
	IntentDigest            string                                `json:"intent_digest"`
	Draft                   BuilderDraft                          `json:"draft"`
	ScopeDigest             string                                `json:"scope_digest"`
	ConfigFingerprint       string                                `json:"config_fingerprint"`
	WorkerConfigFingerprint string                                `json:"worker_config_fingerprint"`
	AdmissionDigest         string                                `json:"admission_digest"`
	ProviderPreset          string                                `json:"provider_preset"`
	ReviewedAt              string                                `json:"reviewed_at"`
	ValidUntil              string                                `json:"valid_until"`
	MaxWallSeconds          int                                   `json:"max_wall_seconds"`
	Claims                  [2]BuilderAgentParallelRootClaimV1    `json:"claims"`
	ReviewDigest            string                                `json:"review_digest"`
	AutoJoin                *BuilderAgentParallelAutoJoinPermitV1 `json:"auto_join_v1,omitempty"`
	Budget                  *BuilderAgentParallelBudgetV1         `json:"budget,omitempty"`
}

// BuilderAgentParallelBudgetV1 是显式审阅的自动汇合预算；旧事件省略此字段。
type BuilderAgentParallelBudgetV1 struct {
	RootMaxTurns          int    `json:"root_max_turns"`
	RootMaxToolCalls      int    `json:"root_max_tool_calls"`
	TotalMaxModelRequests uint64 `json:"total_max_model_requests"`
	CueVersion            int    `json:"cue_version,omitempty"`
}

// 预留两根节点的全部轮次及一次汇合请求，不将剩余额度转授给节点。
func builderParallelRootBudgetValidV1(c BuilderAgentParallelRootsClaimV1) bool {
	if c.Budget == nil {
		return c.Claims[0].Allowance >= 1 && c.Claims[0].Allowance <= 2 &&
			c.Claims[1].Allowance >= 1 && c.Claims[1].Allowance <= 2
	}
	b := c.Budget
	if c.AutoJoin == nil || b.RootMaxTurns < 1 || b.RootMaxTurns > 4 ||
		b.RootMaxToolCalls < 1 || b.RootMaxToolCalls > 6 ||
		b.TotalMaxModelRequests > 9 || b.CueVersion < 0 || b.CueVersion > 1 {
		return false
	}
	turns := uint64(b.RootMaxTurns)
	return c.Claims[0].Allowance == turns && c.Claims[1].Allowance == turns &&
		b.TotalMaxModelRequests >= 2*turns+1
}

// BuilderAgentParallelAutoJoinPermitV1 is the original explicit finite grant.
// Its future identity is reserved, not a Run, dispatch or output approval.
type BuilderAgentParallelAutoJoinPermitV1 struct {
	Mode                     string                          `json:"mode"`
	AllowOriginalRootAnswers bool                            `json:"allow_original_root_answers"`
	Deadline                 string                          `json:"deadline"`
	TotalMaxModelRequests    uint64                          `json:"total_max_model_requests"`
	Join                     BuilderAgentParallelRootClaimV1 `json:"join"`
}

const BuilderAgentParallelAutoJoinModeV1 = "automatic_under_original_grant"

// BuilderAgentParallelAutoJoinDeadlineV1 validates the original reviewed
// absolute deadline, not a newly computed relative execution budget.
func BuilderAgentParallelAutoJoinDeadlineV1(c BuilderAgentParallelRootsClaimV1) (time.Time, error) {
	if c.AutoJoin == nil || c.MaxWallSeconds < 1 || c.MaxWallSeconds > 180 {
		return time.Time{}, ErrConflict
	}
	reviewed, er := time.Parse(time.RFC3339Nano, c.ReviewedAt)
	valid, ev := time.Parse(time.RFC3339Nano, c.ValidUntil)
	deadline, ed := time.Parse(time.RFC3339Nano, c.AutoJoin.Deadline)
	if er != nil || ev != nil || ed != nil || reviewed.IsZero() || c.ReviewedAt != reviewed.UTC().Format(time.RFC3339Nano) || c.ValidUntil != valid.UTC().Format(time.RFC3339Nano) ||
		c.AutoJoin.Deadline != deadline.UTC().Format(time.RFC3339Nano) || !valid.Equal(reviewed.Add(5*time.Minute)) || !deadline.Equal(reviewed.Add(time.Duration(c.MaxWallSeconds)*time.Second)) || deadline.After(valid) {
		return time.Time{}, ErrConflict
	}
	return deadline, nil
}

func builderParallelAutoJoinPermitAgainstV1(c BuilderAgentParallelRootsClaimV1, at time.Time) bool {
	p := c.AutoJoin
	if p == nil {
		return true
	}
	if len(c.Draft.Nodes) != 4 || p.Mode != BuilderAgentParallelAutoJoinModeV1 || !p.AllowOriginalRootAnswers ||
		!builderParallelRootBudgetValidV1(c) ||
		p.TotalMaxModelRequests != c.Claims[0].Allowance+c.Claims[1].Allowance+1 ||
		(c.Budget != nil && p.TotalMaxModelRequests > c.Budget.TotalMaxModelRequests) {
		return false
	}
	deadline, err := BuilderAgentParallelAutoJoinDeadlineV1(c)
	review, re := time.Parse(time.RFC3339Nano, c.ReviewedAt)
	if err != nil || re != nil || at.Before(review) || !at.Before(deadline) {
		return false
	}
	j, node := p.Join, c.Draft.Nodes[2]
	if j.StepID != node.ID || j.GoalDigest != BuilderAgentParallelGoalDigestV1(node.Goal) || j.Allowance != 1 ||
		!builderParallelRunID.MatchString(string(j.RunID)) || !builderParallelCreationID.MatchString(j.CreationEventID) || !builderParallelSessionID.MatchString(j.SessionID) {
		return false
	}
	for _, root := range c.Claims {
		if j.RunID == root.RunID || j.CreationEventID == root.CreationEventID || j.SessionID == root.SessionID {
			return false
		}
	}
	return true
}

// BuilderAgentParallelRootsReservationV1 has only the facts this first schema
// knows: both identities were reserved atomically. It has no liveness claim.
type BuilderAgentParallelRootsReservationV1 struct {
	WorkflowID    ID
	WorkspaceHash string
	Event         Event
	Claim         BuilderAgentParallelRootsClaimV1
	JoinEvent     *Event
	Join          *BuilderAgentParallelJoinClaimV1
	DecisionEvent *Event
	Decision      *BuilderAgentParallelHumanDecisionV1
}

var builderParallelRunID = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var builderParallelCreationID = regexp.MustCompile(`^evt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var builderParallelSessionID = regexp.MustCompile(`^session_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
var builderParallelEventID = regexp.MustCompile(`^wfe_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// BuilderAgentParallelRootsIDV1 deliberately shares the existing serial
// Builder launch identity; the same launch cannot reserve both modes.
func BuilderAgentParallelRootsIDV1(workspace, launch string) ID {
	sum := sha256.Sum256([]byte(workspace + ":" + launch))
	return ID(fmt.Sprintf("wf_builder_%x", sum[:16]))
}

func builderParallelDigestV1(s string) string {
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("sha256:%x", sum)
}

func BuilderAgentParallelGoalDigestV1(goal string) string { return builderParallelDigestV1(goal) }

func BuilderAgentParallelReviewDigestV1(workspace string, c BuilderAgentParallelRootsClaimV1) (string, error) {
	c.ReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.builder-agent.parallel-roots-review.v1", struct {
		WorkspaceHash string                           `json:"workspace_hash"`
		Claim         BuilderAgentParallelRootsClaimV1 `json:"claim"`
	}{workspace, c})
}

func validateBuilderAgentParallelRootsClaimV1(workspace string, at time.Time, c BuilderAgentParallelRootsClaimV1) error {
	bad := fmt.Errorf("%w: invalid builder parallel root claim", ErrConflict)
	if !contract.ValidEvidenceDigest(workspace) || !validDefinitionID(c.LaunchID) || !validDefinitionID(c.DraftID) ||
		c.DraftRevision == 0 || c.DraftRevision > 1<<53-1 || !validDefinitionID(c.ProviderPreset) ||
		c.MaxWallSeconds <= 0 || c.MaxWallSeconds > 180 {
		return bad
	}
	for _, h := range []string{c.DraftDigest, c.IntentDigest, c.ScopeDigest, c.ConfigFingerprint, c.WorkerConfigFingerprint, c.AdmissionDigest, c.ReviewDigest} {
		if !contract.ValidEvidenceDigest(h) {
			return bad
		}
	}
	review, er := time.Parse(time.RFC3339Nano, c.ReviewedAt)
	until, eu := time.Parse(time.RFC3339Nano, c.ValidUntil)
	if er != nil || eu != nil || review.IsZero() || until.IsZero() || at.IsZero() ||
		c.ReviewedAt != review.UTC().Format(time.RFC3339Nano) ||
		c.ValidUntil != until.UTC().Format(time.RFC3339Nano) ||
		!until.Equal(review.Add(5*time.Minute)) || at.Before(review) || !at.Before(until) {
		return bad
	}
	raw, err := json.Marshal(c.Draft)
	if err != nil {
		return bad
	}
	draft, err := RestoreBuilderDraft(workspace, c.IntentDigest, raw)
	if err != nil || draft.Digest != c.DraftDigest {
		return bad
	}
	original, eo := canonicaljson.Marshal(draft.Draft)
	canonical, ec := canonicaljson.Marshal(c.Draft)
	if eo != nil || ec != nil || !bytes.Equal(original, canonical) {
		return bad
	}
	n := c.Draft.Nodes
	if len(n) != 4 || c.Draft.SuggestedIntervalMinutes != 0 ||
		n[0].Kind != "analyse" || n[1].Kind != "analyse" || n[0].Goal == n[1].Goal ||
		len(n[0].DependsOn) != 0 || len(n[1].DependsOn) != 0 ||
		n[2].Kind != "summarize" || !slices.Equal(n[2].DependsOn, []string{n[0].ID, n[1].ID}) ||
		n[3].Kind != "human" || !slices.Equal(n[3].DependsOn, []string{n[2].ID}) {
		return bad
	}
	for i, root := range c.Claims {
		if root.StepID != n[i].ID || root.GoalDigest != BuilderAgentParallelGoalDigestV1(n[i].Goal) ||
			!builderParallelRunID.MatchString(string(root.RunID)) || !builderParallelCreationID.MatchString(root.CreationEventID) ||
			!builderParallelSessionID.MatchString(root.SessionID) {
			return bad
		}
	}
	a, b := c.Claims[0], c.Claims[1]
	if a.RunID == b.RunID || a.CreationEventID == b.CreationEventID || a.SessionID == b.SessionID {
		return bad
	}
	if !builderParallelRootBudgetValidV1(c) || !builderParallelAutoJoinPermitAgainstV1(c, at) {
		return bad
	}
	digest, err := BuilderAgentParallelReviewDigestV1(workspace, c)
	if err != nil || digest != c.ReviewDigest {
		return bad
	}
	return nil
}

// NewBuilderAgentParallelRootsEventV1 constructs exactly one first claim;
// callers cannot append any other event type or follow-up in schema10 yet.
func NewBuilderAgentParallelRootsEventV1(workspace string, c BuilderAgentParallelRootsClaimV1, at time.Time) (Event, error) {
	if err := validateBuilderAgentParallelRootsClaimV1(workspace, at, c); err != nil {
		return Event{}, err
	}
	body, err := canonicaljson.Marshal(c)
	if err != nil || len(body) > BuilderAgentParallelRootsMaxPayloadV1 {
		return Event{}, ErrConflict
	}
	e := Event{SchemaVersion: BuilderAgentParallelRootsSchemaV1, EventID: domain.NewID("wfe"), WorkflowID: BuilderAgentParallelRootsIDV1(workspace, c.LaunchID),
		WorkspaceHash: workspace, Seq: 1, OccurredAt: at.UTC(), Type: BuilderAgentParallelRootsClaimedV1, Payload: body, PrevHash: GenesisHash}
	e.EventHash, err = ComputeEventHash(e)
	return e, err
}

// ProjectBuilderAgentParallelRootsV1 rejects missing, mixed, malformed and
// future events rather than treating them as dispatch or success.
func ProjectBuilderAgentParallelRootsV1(events []Event) (BuilderAgentParallelRootsReservationV1, error) {
	var out BuilderAgentParallelRootsReservationV1
	if len(events) < 1 || len(events) > 3 {
		return out, ErrConflict
	}
	e := events[0]
	if e.SchemaVersion != BuilderAgentParallelRootsSchemaV1 || e.Type != BuilderAgentParallelRootsClaimedV1 || e.Seq != 1 ||
		e.PrevHash != GenesisHash || !builderParallelEventID.MatchString(e.EventID) ||
		len(e.Payload) == 0 || len(e.Payload) > BuilderAgentParallelRootsMaxPayloadV1 {
		return out, ErrConflict
	}
	normalized, err := canonicaljson.NormalizeObjectMembers(e.Payload)
	var c BuilderAgentParallelRootsClaimV1
	if err != nil || !bytes.Equal(normalized, e.Payload) || json.Unmarshal(e.Payload, &c) != nil {
		return out, ErrConflict
	}
	typed, err := canonicaljson.Marshal(c)
	if err != nil || !bytes.Equal(typed, e.Payload) {
		return out, ErrConflict
	}
	if e.WorkflowID != BuilderAgentParallelRootsIDV1(e.WorkspaceHash, c.LaunchID) ||
		validateBuilderAgentParallelRootsClaimV1(e.WorkspaceHash, e.OccurredAt, c) != nil {
		return out, ErrConflict
	}
	hash, err := ComputeEventHash(e)
	if err != nil || hash != e.EventHash {
		return out, ErrConflict
	}
	out = BuilderAgentParallelRootsReservationV1{WorkflowID: e.WorkflowID, WorkspaceHash: e.WorkspaceHash, Event: e, Claim: c}
	if len(events) > 1 {
		j := events[1]
		claim, err := decodeBuilderParallelFollowupV1[BuilderAgentParallelJoinClaimV1](j, 2, BuilderAgentParallelJoinClaimedV1)
		if err != nil || j.WorkflowID != e.WorkflowID || j.WorkspaceHash != e.WorkspaceHash || j.PrevHash != e.EventHash || j.EventID == e.EventID || !builderParallelJoinAgainstV1(out, claim, j.OccurredAt) {
			return BuilderAgentParallelRootsReservationV1{}, ErrConflict
		}
		out.JoinEvent = &j
		out.Join = &claim
	}
	if len(events) > 2 {
		h := events[2]
		decision, err := decodeBuilderParallelFollowupV1[BuilderAgentParallelHumanDecisionV1](h, 3, BuilderAgentParallelHumanDecidedV1)
		if err != nil || h.WorkflowID != e.WorkflowID || h.WorkspaceHash != e.WorkspaceHash || h.PrevHash != out.JoinEvent.EventHash || h.EventID == e.EventID || h.EventID == out.JoinEvent.EventID || !builderParallelHumanAgainstV1(out, decision, h.OccurredAt) {
			return BuilderAgentParallelRootsReservationV1{}, ErrConflict
		}
		out.DecisionEvent = &h
		out.Decision = &decision
	}
	return out, nil
}
