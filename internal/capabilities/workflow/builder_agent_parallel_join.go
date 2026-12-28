// [INPUT]: Exact original schema10 root-pair claim and independently verified original Run facts.
// [OUTPUT]: One join reservation and one human decision; not machine settlement or Task acceptance.
package workflow

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const BuilderAgentParallelJoinClaimedV1 EventType = "builder_agent_parallel_join_claimed_v1"
const BuilderAgentParallelHumanDecidedV1 EventType = "builder_agent_parallel_human_decided_v1"
const BuilderAgentParallelAnswerMaxBytesV1 = 32 * 1024
const BuilderAgentParallelJoinContextMaxBytesV1 = 64 * 1024

// Original Run heads are evidence coordinates, not facts manufactured by this event.
type BuilderAgentParallelAnswerProofV1 struct {
	StepID       string       `json:"step_id"`
	RunID        domain.RunID `json:"run_id"`
	Sequence     uint64       `json:"sequence"`
	EventHash    string       `json:"event_hash"`
	AnswerDigest string       `json:"answer_digest"`
	AnswerBytes  int64        `json:"answer_bytes"`
}

type BuilderAgentParallelJoinClaimV1 struct {
	RootClaimHash       string                               `json:"root_claim_hash"`
	Roots               [2]BuilderAgentParallelAnswerProofV1 `json:"roots"`
	Claims              [1]BuilderAgentParallelRootClaimV1   `json:"claims"`
	ContextDigest       string                               `json:"context_digest"`
	ContextBytes        int64                                `json:"context_bytes"`
	ReviewedAt          string                               `json:"reviewed_at"`
	ValidUntil          string                               `json:"valid_until"`
	ReviewDigest        string                               `json:"review_digest"`
	AutoJoinGrantDigest string                               `json:"auto_join_grant_digest,omitempty"`
}

type BuilderAgentParallelHumanDecisionV1 struct {
	JoinClaimHash string                            `json:"join_claim_hash"`
	Join          BuilderAgentParallelAnswerProofV1 `json:"join"`
	HumanStepID   string                            `json:"human_step_id"`
	Decision      string                            `json:"decision"`
	Note          string                            `json:"note"`
	Actor         string                            `json:"actor"`
	ReviewedAt    string                            `json:"reviewed_at"`
	ValidUntil    string                            `json:"valid_until"`
	ReviewDigest  string                            `json:"review_digest"`
}

var builderParallelHeadHashV1 = regexp.MustCompile(`^[a-f0-9]{64}$`)

func builderParallelHeadValidV1(hash string) bool {
	return builderParallelHeadHashV1.MatchString(hash) && strings.Trim(hash, "0") != ""
}

func builderParallelAnswerProofValidV1(p BuilderAgentParallelAnswerProofV1) bool {
	return validDefinitionID(p.StepID) && builderParallelRunID.MatchString(string(p.RunID)) && p.Sequence >= 2 && p.Sequence <= 1<<53-1 && builderParallelHeadValidV1(p.EventHash) && contract.ValidEvidenceDigest(p.AnswerDigest) && p.AnswerBytes > 0 && p.AnswerBytes <= BuilderAgentParallelAnswerMaxBytesV1
}

func builderParallelReviewWindowV1(reviewed, valid string, at time.Time) bool {
	r, er := time.Parse(time.RFC3339Nano, reviewed)
	u, eu := time.Parse(time.RFC3339Nano, valid)
	return er == nil && eu == nil && !r.IsZero() && !at.IsZero() && reviewed == r.UTC().Format(time.RFC3339Nano) && valid == u.UTC().Format(time.RFC3339Nano) && u.Equal(r.Add(5*time.Minute)) && !at.Before(r) && at.Before(u)
}

func BuilderAgentParallelJoinReviewDigestV1(workspace string, c BuilderAgentParallelJoinClaimV1) (string, error) {
	c.ReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.builder-agent.parallel-join-review.v1", struct {
		WorkspaceHash string                          `json:"workspace_hash"`
		Claim         BuilderAgentParallelJoinClaimV1 `json:"claim"`
	}{workspace, c})
}
func BuilderAgentParallelHumanReviewDigestV1(workspace string, c BuilderAgentParallelHumanDecisionV1) (string, error) {
	c.ReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.builder-agent.parallel-human-review.v1", struct {
		WorkspaceHash string                              `json:"workspace_hash"`
		Decision      BuilderAgentParallelHumanDecisionV1 `json:"decision"`
	}{workspace, c})
}

func builderParallelJoinShapeV1(workspace string, c BuilderAgentParallelJoinClaimV1, at time.Time) bool {
	j := c.Claims[0]
	digest, e := BuilderAgentParallelJoinReviewDigestV1(workspace, c)
	return (c.AutoJoinGrantDigest == "" || contract.ValidEvidenceDigest(c.AutoJoinGrantDigest)) && contract.ValidEvidenceDigest(workspace) && builderParallelHeadValidV1(c.RootClaimHash) && builderParallelAnswerProofValidV1(c.Roots[0]) && builderParallelAnswerProofValidV1(c.Roots[1]) && c.Roots[0].StepID != c.Roots[1].StepID && c.Roots[0].RunID != c.Roots[1].RunID &&
		validDefinitionID(j.StepID) && builderParallelRunID.MatchString(string(j.RunID)) && builderParallelCreationID.MatchString(j.CreationEventID) && builderParallelSessionID.MatchString(j.SessionID) && contract.ValidEvidenceDigest(j.GoalDigest) && j.Allowance == 1 &&
		contract.ValidEvidenceDigest(c.ContextDigest) && c.ContextBytes >= c.Roots[0].AnswerBytes+c.Roots[1].AnswerBytes && c.ContextBytes <= BuilderAgentParallelJoinContextMaxBytesV1 && builderParallelReviewWindowV1(c.ReviewedAt, c.ValidUntil, at) && e == nil && digest == c.ReviewDigest
}
func builderParallelHumanShapeV1(workspace string, c BuilderAgentParallelHumanDecisionV1, at time.Time) bool {
	digest, e := BuilderAgentParallelHumanReviewDigestV1(workspace, c)
	return contract.ValidEvidenceDigest(workspace) && builderParallelHeadValidV1(c.JoinClaimHash) && builderParallelAnswerProofValidV1(c.Join) && validDefinitionID(c.HumanStepID) && c.Actor == "human" && (c.Decision == "accepted" || c.Decision == "rejected") && len(c.Note) > 0 && len(c.Note) <= 512 && utf8.ValidString(c.Note) && strings.TrimSpace(c.Note) == c.Note && strings.IndexFunc(c.Note, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) }) < 0 && string(contract.Redact([]byte(c.Note))) == c.Note && builderParallelReviewWindowV1(c.ReviewedAt, c.ValidUntil, at) && e == nil && digest == c.ReviewDigest
}
func builderParallelReviewedBeforeV1(review string, prior time.Time) bool {
	t, e := time.Parse(time.RFC3339Nano, review)
	return e != nil || t.Before(prior)
}

func builderParallelJoinAgainstV1(r BuilderAgentParallelRootsReservationV1, c BuilderAgentParallelJoinClaimV1, at time.Time) bool {
	if len(r.Claim.Draft.Nodes) != 4 || r.Join != nil || r.Decision != nil || !builderParallelJoinShapeV1(r.WorkspaceHash, c, at) || c.RootClaimHash != r.Event.EventHash || at.Before(r.Event.OccurredAt) {
		return false
	}
	if r.Claim.AutoJoin == nil {
		if c.AutoJoinGrantDigest != "" || builderParallelReviewedBeforeV1(c.ReviewedAt, r.Event.OccurredAt) {
			return false
		}
	} else {
		// This derived claim consumes exactly the originally reviewed reserved
		// identity and original review window; it is not a new answer review.
		if !builderParallelAutoJoinPermitAgainstV1(r.Claim, at) || c.AutoJoinGrantDigest != r.Claim.ReviewDigest ||
			c.Claims[0] != r.Claim.AutoJoin.Join || c.ReviewedAt != r.Claim.ReviewedAt || c.ValidUntil != r.Claim.ValidUntil {
			return false
		}
	}
	j := c.Claims[0]
	node := r.Claim.Draft.Nodes[2]
	if j.StepID != node.ID || j.GoalDigest != BuilderAgentParallelGoalDigestV1(node.Goal) {
		return false
	}
	for i, root := range r.Claim.Claims {
		p := c.Roots[i]
		if p.StepID != root.StepID || p.RunID != root.RunID || j.RunID == root.RunID || j.CreationEventID == root.CreationEventID || j.SessionID == root.SessionID {
			return false
		}
	}
	return true
}
func builderParallelHumanAgainstV1(r BuilderAgentParallelRootsReservationV1, c BuilderAgentParallelHumanDecisionV1, at time.Time) bool {
	if len(r.Claim.Draft.Nodes) != 4 || r.Join == nil || r.JoinEvent == nil || r.Decision != nil || !builderParallelHumanShapeV1(r.WorkspaceHash, c, at) || c.JoinClaimHash != r.JoinEvent.EventHash || at.Before(r.JoinEvent.OccurredAt) || builderParallelReviewedBeforeV1(c.ReviewedAt, r.JoinEvent.OccurredAt) {
		return false
	}
	j := r.Join.Claims[0]
	return c.Join.StepID == j.StepID && c.Join.RunID == j.RunID && c.HumanStepID == r.Claim.Draft.Nodes[3].ID
}
func newBuilderParallelFollowupV1(r BuilderAgentParallelRootsReservationV1, typ EventType, seq uint64, prev string, body any, at time.Time) (Event, error) {
	raw, e := canonicaljson.Marshal(body)
	if e != nil || len(raw) > BuilderAgentParallelRootsMaxPayloadV1 {
		return Event{}, ErrConflict
	}
	ev := Event{SchemaVersion: BuilderAgentParallelRootsSchemaV1, EventID: domain.NewID("wfe"), WorkflowID: r.WorkflowID, WorkspaceHash: r.WorkspaceHash, Seq: seq, OccurredAt: at.UTC(), Type: typ, Payload: raw, PrevHash: prev}
	ev.EventHash, e = ComputeEventHash(ev)
	return ev, e
}
func NewBuilderAgentParallelJoinEventV1(r BuilderAgentParallelRootsReservationV1, c BuilderAgentParallelJoinClaimV1, at time.Time) (Event, error) {
	base, e := ProjectBuilderAgentParallelRootsV1([]Event{r.Event})
	if e != nil || base.WorkflowID != r.WorkflowID || base.WorkspaceHash != r.WorkspaceHash || !reflect.DeepEqual(base.Claim, r.Claim) || !builderParallelJoinAgainstV1(r, c, at) {
		return Event{}, ErrConflict
	}
	return newBuilderParallelFollowupV1(r, BuilderAgentParallelJoinClaimedV1, 2, r.Event.EventHash, c, at)
}
func NewBuilderAgentParallelHumanEventV1(r BuilderAgentParallelRootsReservationV1, c BuilderAgentParallelHumanDecisionV1, at time.Time) (Event, error) {
	if r.JoinEvent == nil {
		return Event{}, ErrConflict
	}
	base, e := ProjectBuilderAgentParallelRootsV1([]Event{r.Event, *r.JoinEvent})
	if e != nil || base.WorkflowID != r.WorkflowID || base.WorkspaceHash != r.WorkspaceHash || !reflect.DeepEqual(base.Claim, r.Claim) || !reflect.DeepEqual(base.Join, r.Join) || !builderParallelHumanAgainstV1(r, c, at) {
		return Event{}, ErrConflict
	}
	return newBuilderParallelFollowupV1(r, BuilderAgentParallelHumanDecidedV1, 3, r.JoinEvent.EventHash, c, at)
}

func decodeBuilderParallelFollowupV1[T any](ev Event, seq uint64, typ EventType) (T, error) {
	var out T
	if ev.SchemaVersion != BuilderAgentParallelRootsSchemaV1 || ev.Type != typ || ev.Seq != seq || !builderParallelHeadValidV1(ev.PrevHash) || !builderParallelEventID.MatchString(ev.EventID) || len(ev.Payload) == 0 || len(ev.Payload) > BuilderAgentParallelRootsMaxPayloadV1 || !utf8.Valid(ev.Payload) {
		return out, ErrConflict
	}
	normalized, e := canonicaljson.NormalizeObjectMembers(ev.Payload)
	if e != nil || !bytes.Equal(normalized, ev.Payload) || json.Unmarshal(ev.Payload, &out) != nil {
		return out, ErrConflict
	}
	raw, e := canonicaljson.Marshal(out)
	if e != nil || !bytes.Equal(raw, ev.Payload) {
		return out, ErrConflict
	}
	h, e := ComputeEventHash(ev)
	if e != nil || h != ev.EventHash {
		return out, ErrConflict
	}
	return out, nil
}

// ValidateBuilderAgentParallelEventV1 is row-shape validation; only the full
// Project validates prior claim IDs, order, immutable root linkage and chain.
func ValidateBuilderAgentParallelEventV1(e Event) error {
	switch e.Type {
	case BuilderAgentParallelRootsClaimedV1:
		_, err := ProjectBuilderAgentParallelRootsV1([]Event{e})
		return err
	case BuilderAgentParallelJoinClaimedV1:
		c, err := decodeBuilderParallelFollowupV1[BuilderAgentParallelJoinClaimV1](e, 2, e.Type)
		if err != nil || !builderParallelJoinShapeV1(e.WorkspaceHash, c, e.OccurredAt) {
			return ErrConflict
		}
	case BuilderAgentParallelHumanDecidedV1:
		c, err := decodeBuilderParallelFollowupV1[BuilderAgentParallelHumanDecisionV1](e, 3, e.Type)
		if err != nil || !builderParallelHumanShapeV1(e.WorkspaceHash, c, e.OccurredAt) {
			return ErrConflict
		}
	default:
		return ErrConflict
	}
	return nil
}
