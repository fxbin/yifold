package task

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const (
	GoalDAGParentSharedOutputIssueV1             = "budget_issue_intent"
	GoalDAGParentSharedOutputBindV1              = "budget_ledger_bound"
	GoalDAGParentSharedOutputPublishV1           = "budget_head_published"
	goalDAGParentSharedOutputMaxRowBytesV1       = 1 << 20
	goalDAGParentSharedOutputMaxTailEventBytesV1 = 2048
)

// Explicit original preallocated participant coordinates, not proof of current
// physical native Run or authentic consent. The future owner must verify the
// exact original reviewed stage and actual native coordinate before first send.
type GoalDAGParentSharedOutputMemberV1 struct {
	ParticipantID          string `json:"participant_id"`
	TaskID                 ID     `json:"task_id"`
	NodeDigest             string `json:"node_digest"`
	NativeCoordinateDigest string `json:"native_coordinate_digest"`
	MaxModelRequests       uint64 `json:"max_model_requests"`
}
type GoalDAGParentSharedOutputMandateV1 struct {
	Version               int                                      `json:"version"`
	Review                contract.SharedModelOutputBudgetReviewV1 `json:"review"`
	Members               []GoalDAGParentSharedOutputMemberV1      `json:"members"`
	Principal             string                                   `json:"principal"`
	ApprovalReceiptDigest string                                   `json:"approval_receipt_digest"`
	ApprovedAt            time.Time                                `json:"approved_at"`
	ExpiresAt             time.Time                                `json:"expires_at"`
	Digest                string                                   `json:"digest"`
}

func (m GoalDAGParentSharedOutputMandateV1) digest() (string, error) {
	m.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.parent-shared-output-mandate.v1", m)
}
func (m GoalDAGParentSharedOutputMandateV1) valid(parent GoalDAGParentCapacityMandateV1, at time.Time) bool {
	if m.Version != 1 || m.Review.Validate() != nil || m.Review.OwnerScopeDigest != parent.Graph.ParentScopeDigest || m.Review.ReviewedPlanDigest != parent.GraphDigest || m.Review.GrantDigest != parent.MandateDigest || m.Principal != parent.Principal || !contract.ValidEvidenceDigest(m.ApprovalReceiptDigest) || m.ApprovalReceiptDigest == parent.ApprovalReceiptDigest || m.ApprovedAt.IsZero() || m.ApprovedAt.Location() != time.UTC || m.ExpiresAt.Location() != time.UTC || m.ApprovedAt.Before(parent.ApprovedAt) || !m.ExpiresAt.After(m.ApprovedAt) || m.ExpiresAt.After(parent.ExpiresAt) || at.Before(m.ApprovedAt) || !at.Before(m.ExpiresAt) || at.Sub(m.ApprovedAt) > GoalDAGParentCapacityMaxActivationDelayV1 || len(m.Members) != len(m.Review.Participants) {
		return false
	}
	h, e := m.digest()
	if e != nil || h != m.Digest {
		return false
	}
	nodes := map[ID]GoalDAGNodeV1{}
	for _, n := range parent.Graph.Nodes {
		nodes[n.TaskID] = n
	}
	used := map[ID]uint64{}
	roles := map[ID]map[string]bool{}
	coords := map[string]bool{}
	for i, b := range m.Members {
		p := m.Review.Participants[i]
		n, ok := nodes[b.TaskID]
		nd, e := n.Digest()
		if !ok || e != nil || b.ParticipantID != p.ID || b.NodeDigest != nd || !contract.ValidEvidenceDigest(b.NativeCoordinateDigest) || coords[b.NativeCoordinateDigest] || p.WorkspaceHash != n.WorkspaceHash || p.PhysicalScopeDigest != n.PhysicalScopeDigest || b.MaxModelRequests == 0 || b.MaxModelRequests > n.MaxModelRequests-used[b.TaskID] {
			return false
		}
		if roles[b.TaskID] == nil {
			roles[b.TaskID] = map[string]bool{}
		}
		if roles[b.TaskID][p.Role] {
			return false
		}
		roles[b.TaskID][p.Role] = true
		used[b.TaskID] += b.MaxModelRequests
		coords[b.NativeCoordinateDigest] = true
	}
	for id, n := range nodes {
		if used[id] != n.MaxModelRequests || !roles[id][contract.SharedModelOutputWorkerV1] || !roles[id][contract.SharedModelOutputReviewerV1] {
			return false
		}
	}
	return true
}
func NewGoalDAGParentSharedOutputMandateV1(parent GoalDAGParentCapacityMandateV1, review contract.SharedModelOutputBudgetReviewV1, members []GoalDAGParentSharedOutputMemberV1, principal, approval string, approved, expires time.Time) (GoalDAGParentSharedOutputMandateV1, error) {
	m := GoalDAGParentSharedOutputMandateV1{Version: 1, Review: review, Members: slices.Clone(members), Principal: principal, ApprovalReceiptDigest: approval, ApprovedAt: approved, ExpiresAt: expires}
	m.Review.Participants = slices.Clone(review.Participants)
	var e error
	m.Digest, e = m.digest()
	if e != nil || parent.Validate() != nil || !m.valid(parent, approved) {
		return GoalDAGParentSharedOutputMandateV1{}, ErrConflict
	}
	return m, nil
}

// Scalar physical evidence is architecture-neutral: no workflow storage import.
// A future trusted App compares these fields to the actual B185 pinned receipt.
type GoalDAGParentSharedOutputPinV1 struct {
	Device          uint64 `json:"device"`
	Inode           uint64 `json:"inode"`
	DirectoryDevice uint64 `json:"directory_device"`
	DirectoryInode  uint64 `json:"directory_inode"`
	ParentTaskID    ID     `json:"parent_task_id"`
	ScopeKey        string `json:"scope_key"`
	ReviewDigest    string `json:"review_digest"`
}

func (p GoalDAGParentSharedOutputPinV1) valid(parent ID, m GoalDAGParentSharedOutputMandateV1) bool {
	// Same stable slot derivation as B185; no independent filename or ledger.
	key, e := canonicaljson.Fingerprint("yifold-shared-model-output-parent-slot-v1", struct{ Parent, Owner string }{string(parent), m.Review.OwnerScopeDigest})
	d, de := m.Review.Digest()
	return e == nil && de == nil && p.ParentTaskID == parent && p.ScopeKey == key && p.ReviewDigest == d && p.Inode != 0 && p.DirectoryInode != 0 && (p.Device != p.DirectoryDevice || p.Inode != p.DirectoryInode)
}

type GoalDAGParentSharedOutputEvidenceV1 struct {
	Mandate     *GoalDAGParentSharedOutputMandateV1      `json:"mandate,omitempty"`
	Pin         *GoalDAGParentSharedOutputPinV1          `json:"pin,omitempty"`
	Head        *contract.SharedModelOutputBudgetHeadV1  `json:"head,omitempty"`
	Publication *contract.SharedModelOutputBudgetEventV1 `json:"publication,omitempty"`
}

func cloneGoalDAGParentSharedOutputEvidenceV1(v *GoalDAGParentSharedOutputEvidenceV1) *GoalDAGParentSharedOutputEvidenceV1 {
	if v == nil {
		return nil
	}
	q := *v
	if v.Mandate != nil {
		m := *v.Mandate
		m.Members = slices.Clone(m.Members)
		m.Review.Participants = slices.Clone(m.Review.Participants)
		q.Mandate = &m
	}
	if v.Pin != nil {
		p := *v.Pin
		q.Pin = &p
	}
	if v.Head != nil {
		h := *v.Head
		q.Head = &h
	}
	if v.Publication != nil {
		e := *v.Publication
		if e.Response != nil {
			r := *e.Response
			e.Response = &r
		}
		q.Publication = &e
	}
	return &q
}

type GoalDAGParentSharedOutputViewV1 struct {
	// Observations only. Issued but unbound is a permanent tombstone, not a
	// cold Create or retry permit. A bound row is not a live dispatch owner.
	ReviewOnly                                            bool
	MandateDigest                                         string
	Pin                                                   *GoalDAGParentSharedOutputPinV1
	Head                                                  *contract.SharedModelOutputBudgetHeadV1
	Issued                                                bool
	Breached                                              bool
	ReservedRequests, PendingRequests, OwedParentSlots    uint64
	OwedClaimSlots, OwedReacquireSlots, CapacityFreeSlots uint64
}
type goalDAGParentSharedOutputReplayV1 struct {
	view         GoalDAGParentSharedOutputViewV1
	mandate      *GoalDAGParentSharedOutputMandateV1
	reservations map[domain.AttemptID]contract.SharedModelOutputBudgetEventV1
	closed       map[domain.AttemptID]bool
	perMember    map[string]uint64
}

func isGoalDAGParentSharedOutputKindV1(kind string) bool {
	return kind == GoalDAGParentSharedOutputIssueV1 || kind == GoalDAGParentSharedOutputBindV1 || kind == GoalDAGParentSharedOutputPublishV1
}
func (s *goalDAGParentSharedOutputReplayV1) apply(parent GoalDAGParentCapacityMandateV1, event GoalDAGParentCapacityEventV1, claims map[ID]GoalDAGParentCapacityClaimViewV1) error {
	p := event.SharedOutput
	if p == nil || event.TaskID != parent.Graph.GoalID || event.NodeDigest != parent.GraphDigest || event.ClaimDigest != "" || event.Observation != nil || event.ParkedEventHash != "" {
		return ErrConflict
	}
	if event.Kind == GoalDAGParentSharedOutputIssueV1 {
		if s.view.Issued || len(claims) != 0 || p.Mandate == nil || p.Pin != nil || p.Head != nil || p.Publication != nil || !p.Mandate.valid(parent, event.At) || parent.Graph.TotalMaxModelRequests > (GoalDAGParentCapacityMaxEventsV1-2)/2 {
			return ErrConflict
		}
		s.mandate = cloneGoalDAGParentSharedOutputEvidenceV1(p).Mandate
		s.view = GoalDAGParentSharedOutputViewV1{ReviewOnly: true, Issued: true, MandateDigest: s.mandate.Digest}
		s.reservations = map[domain.AttemptID]contract.SharedModelOutputBudgetEventV1{}
		s.closed = map[domain.AttemptID]bool{}
		s.perMember = map[string]uint64{}
	} else {
		if !s.view.Issued || s.mandate == nil || event.At.Before(s.mandate.ApprovedAt) || !event.At.Before(s.mandate.ExpiresAt) || p.Mandate != nil || p.Head == nil {
			return ErrConflict
		}
		switch event.Kind {
		case GoalDAGParentSharedOutputBindV1:
			genesis, e := contract.SharedModelOutputGenesisHeadV1(s.mandate.Review)
			if e != nil || s.view.Pin != nil || s.view.Head != nil || p.Pin == nil || p.Publication != nil || !p.Pin.valid(parent.Graph.GoalID, *s.mandate) || *p.Head != genesis {
				return ErrConflict
			}
			pin, head := *p.Pin, *p.Head
			s.view.Pin = &pin
			s.view.Head = &head
		case GoalDAGParentSharedOutputPublishV1:
			if p.Pin != nil || s.view.Pin == nil || s.view.Head == nil || p.Publication == nil {
				return ErrConflict
			}
			e := *p.Publication
			if _, err := contract.EncodeSharedModelOutputBudgetEventV1(e); err != nil || e.ReviewDigest != s.view.Pin.ReviewDigest || e.Sequence != s.view.Head.Sequence+1 || e.PrevHash != s.view.Head.Hash || p.Head.Sequence != e.Sequence || p.Head.Hash != e.EventHash {
				return ErrConflict
			}
			var member GoalDAGParentSharedOutputMemberV1
			var reviewed contract.SharedModelOutputParticipantV1
			for i, b := range s.mandate.Members {
				if b.ParticipantID == e.ParticipantID {
					member = b
					reviewed = s.mandate.Review.Participants[i]
					break
				}
			}
			c, claimed := claims[member.TaskID]
			if member.TaskID == "" || reviewed.RunID != e.RunID || !claimed || c.Parked || c.NodeDigest != member.NodeDigest {
				return ErrConflict
			}
			old, exists := s.reservations[e.AttemptID]
			if e.Kind == contract.SharedModelOutputReservationV1 {
				if s.view.Breached || exists || s.perMember[e.ParticipantID] >= member.MaxModelRequests || e.ReservedOutput < reviewed.MinRequestOutput || e.RequestedOutput > reviewed.MaxRequestOutput || (!s.mandate.Review.AllowDownsize && e.ReservedOutput != e.RequestedOutput) {
					return ErrConflict
				}
				for a, r := range s.reservations {
					if r.ParticipantID == e.ParticipantID && !s.closed[a] {
						return ErrConflict
					}
				}
				s.reservations[e.AttemptID] = e
				s.perMember[e.ParticipantID]++
				s.view.ReservedRequests++
				s.view.PendingRequests++
			} else {
				if !exists || s.closed[e.AttemptID] || old.ParticipantID != e.ParticipantID || old.RunID != e.RunID || old.Started != e.Started || old.RequestedOutput != e.RequestedOutput || old.ReservedOutput != e.ReservedOutput || s.view.PendingRequests == 0 {
					return ErrConflict
				}
				s.closed[e.AttemptID] = true
				s.view.PendingRequests--
				if e.Kind == contract.SharedModelOutputBreachV1 {
					s.view.Breached = true
				}
			}
			head := *p.Head
			s.view.Head = &head
		default:
			return ErrConflict
		}
	}
	return nil
}
func (s *goalDAGParentSharedOutputReplayV1) checkSlots(parent GoalDAGParentCapacityMandateV1, seq uint64, claimsNow map[ID]GoalDAGParentCapacityClaimViewV1) error {
	if !s.view.Issued {
		return nil
	}
	total := parent.Graph.TotalMaxModelRequests
	if s.view.ReservedRequests > total {
		return ErrConflict
	}
	owed := 2*(total-s.view.ReservedRequests) + s.view.PendingRequests
	if s.view.Pin == nil {
		owed++
	}
	claimed := len(claimsNow)
	if claimed > len(parent.Graph.Nodes) || seq > GoalDAGParentCapacityMaxEventsV1 || owed > GoalDAGParentCapacityMaxEventsV1-seq {
		return ErrConflict
	}
	claims := uint64(len(parent.Graph.Nodes) - claimed)
	if claims > GoalDAGParentCapacityMaxEventsV1-seq-owed {
		return ErrConflict
	}
	var parked uint64
	for _, c := range claimsNow {
		if c.Parked {
			parked++
		}
	}
	if parked > GoalDAGParentCapacityMaxEventsV1-seq-owed-claims {
		return ErrConflict
	}
	s.view.OwedParentSlots = owed
	s.view.OwedClaimSlots = claims
	s.view.OwedReacquireSlots = parked
	s.view.CapacityFreeSlots = GoalDAGParentCapacityMaxEventsV1 - seq - owed - claims - parked
	return nil
}

// Separate explicit pure candidate. Persisting this event requires the same
// existing B193 original-row CAS; there is no storage or instruction authority.
func AdvanceGoalDAGParentSharedOutputV1(prior Task, expectedHead, kind string, p GoalDAGParentSharedOutputEvidenceV1, at time.Time) (Task, error) {
	v, e := goalDAGParentReplayV1(prior)
	if e != nil || v.HeadDigest != expectedHead || !isGoalDAGParentSharedOutputKindV1(kind) || v.Sequence >= GoalDAGParentCapacityMaxEventsV1 || prior.Revision >= GoalDAGMaxRequestsV1 || !prior.GoalDAGParentAuthority.Mandate.active(at) {
		return Task{}, ErrConflict
	}
	m := prior.GoalDAGParentAuthority.Mandate
	row := GoalDAGParentCapacityEventV1{Sequence: v.Sequence + 1, PreviousHash: v.HeadDigest, Kind: kind, TaskID: m.Graph.GoalID, NodeDigest: m.GraphDigest, At: at, SharedOutput: cloneGoalDAGParentSharedOutputEvidenceV1(&p)}
	row.EventHash, e = row.expectedHash()
	if e != nil {
		return Task{}, e
	}
	next := cloneGoalDAGParentTaskV1(prior)
	next.Revision++
	next.UpdatedAt = at
	next.GoalDAGParentAuthority.Events = append(next.GoalDAGParentAuthority.Events, row)
	if next.ValidateSchema() != nil {
		return Task{}, ErrConflict
	}
	return next, nil
}

func ReadGoalDAGParentSharedOutputV1(t Task) (GoalDAGParentSharedOutputViewV1, error) {
	v, e := goalDAGParentReplayV1(t)
	if e != nil || v.SharedOutput == nil {
		return GoalDAGParentSharedOutputViewV1{}, ErrConflict
	}
	return *v.SharedOutput, nil
}

// Capacity remains an independent gate. An unbound/expired/breached budget
// cannot start or reacquire a slot; an outstanding original reservation
// cannot be turned into a quiescent Ask by a pure advisory observation.
func (s *goalDAGParentSharedOutputReplayV1) permitsCapacityEvent(e GoalDAGParentCapacityEventV1) bool {
	if !s.view.Issued {
		return true
	}
	switch e.Kind {
	case GoalDAGParentCapacityClaimV1, GoalDAGParentCapacityReacquireV1:
		if s.view.Pin == nil || s.view.Breached || !e.At.Before(s.mandate.ExpiresAt) {
			return false
		}
	case GoalDAGParentCapacityParkV1:
		for attempt, reserved := range s.reservations {
			if s.closed[attempt] {
				continue
			}
			for _, m := range s.mandate.Members {
				if m.ParticipantID == reserved.ParticipantID && m.TaskID == e.TaskID {
					return false
				}
			}
		}
	}
	if (e.Kind == GoalDAGParentCapacityParkV1 || e.Kind == GoalDAGParentCapacityReacquireV1) && e.Observation != nil && e.Observation.WorkflowSequence == 2 {
		for i, m := range s.mandate.Members {
			p := s.mandate.Review.Participants[i]
			if m.TaskID == e.TaskID && p.Role == contract.SharedModelOutputWorkerV1 {
				return string(p.RunID) == e.Observation.RunID && p.CreationEventID == e.Observation.CreationEventID
			}
		}
		return false
	}
	return true
}

// Reserve the same bounded native Task row used by B193. The single initial
// reviewed mandate may be larger; every later fixed-shaped event is bounded.
// Conservative bytes cover every remaining parent event plus delimiters and
// mutable revision/timestamp scalar growth. Old no-budget rows are unaffected.
func (s *goalDAGParentSharedOutputReplayV1) checkRow(t Task, seq uint64) error {
	if !s.view.Issued {
		return nil
	}
	raw, e := json.Marshal(t)
	if e != nil || seq > GoalDAGParentCapacityMaxEventsV1 || uint64(len(raw))+512+(GoalDAGParentCapacityMaxEventsV1-seq)*(goalDAGParentSharedOutputMaxTailEventBytesV1+1) > goalDAGParentSharedOutputMaxRowBytesV1 {
		return ErrConflict
	}
	return nil
}
func (s *goalDAGParentSharedOutputReplayV1) checkTailEvent(e GoalDAGParentCapacityEventV1) error {
	if !s.view.Issued || e.Kind == GoalDAGParentSharedOutputIssueV1 {
		return nil
	}
	raw, err := json.Marshal(e)
	if err != nil || len(raw) > goalDAGParentSharedOutputMaxTailEventBytesV1 {
		return ErrConflict
	}
	return nil
}
