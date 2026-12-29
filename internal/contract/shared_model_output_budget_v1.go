package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

const (
	SharedModelOutputBudgetVersionV1 = 1
	SharedModelOutputWorkerV1        = "worker"
	SharedModelOutputReviewerV1      = "reviewer"
	SharedModelOutputReservationV1   = "reserved"
	SharedModelOutputSettlementV1    = "settled"
	SharedModelOutputBreachV1        = "breach"
	sharedModelOutputMaxSafe         = uint64(1<<53 - 1)
	sharedModelOutputMaxParticipants = 128
	sharedModelOutputMaxReservations = 512 // retain a second ledger slot for every possible settlement
	sharedModelOutputMaxEvents       = 2 * sharedModelOutputMaxReservations
	sharedModelOutputMaxEventBytes   = 8192
	sharedModelOutputMaxSourceEvents = 65536
	sharedModelOutputMaxSourceBytes  = 64 << 20
)

var (
	ErrSharedModelOutputConflictV1     = errors.New("shared model output evidence or head mismatch")
	ErrSharedModelOutputExhaustedV1    = errors.New("shared model output budget unavailable")
	ErrSharedModelOutputUnknownUsageV1 = errors.New("same-attempt final normalized output usage not confirmed; retain full reservation")
	sharedOutputRunIDV1                = regexp.MustCompile(`^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
	sharedOutputCreationIDV1           = regexp.MustCompile(`^evt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
	sharedOutputAttemptIDV1            = regexp.MustCompile(`^attempt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
	sharedOutputTurnIDV1               = regexp.MustCompile(`^turn_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)
)

// SharedModelOutputParticipantV1 fixes an original, independently authorized
// Run identity. The digest and role do not themselves authorize any Run.
type SharedModelOutputParticipantV1 struct {
	ID                  string       `json:"id"`
	Role                string       `json:"role"`
	RunID               domain.RunID `json:"run_id"`
	CreationEventID     string       `json:"creation_event_id"`
	WorkspaceHash       string       `json:"workspace_hash"`
	PhysicalScopeDigest string       `json:"physical_scope_digest"`
	ConfigFingerprint   string       `json:"config_fingerprint"`
	MaxRequestOutput    uint64       `json:"max_request_output"`
	MinRequestOutput    uint64       `json:"min_request_output"`
}

// SharedModelOutputBudgetReviewV1 is pure accounting of a previously reviewed
// fixed membership, not execution authority, billing evidence, or storage.
// The trusted host must authenticate the original scope, review/grant and
// physical member Runs. ReviewerReserve protects the unspent Reviewer floor.
type SharedModelOutputBudgetReviewV1 struct {
	Version            int                              `json:"version"`
	OwnerScopeDigest   string                           `json:"owner_scope_digest"`
	ReviewedPlanDigest string                           `json:"reviewed_plan_digest"`
	GrantDigest        string                           `json:"grant_digest"`
	TotalOutput        uint64                           `json:"total_output"`
	ReviewerReserve    uint64                           `json:"reviewer_reserve"`
	AllowDownsize      bool                             `json:"allow_downsize"`
	Participants       []SharedModelOutputParticipantV1 `json:"participants"`
}

func (r SharedModelOutputBudgetReviewV1) Validate() error {
	if r.Version != SharedModelOutputBudgetVersionV1 || !ValidEvidenceDigest(r.OwnerScopeDigest) || !ValidEvidenceDigest(r.ReviewedPlanDigest) || !ValidEvidenceDigest(r.GrantDigest) || r.TotalOutput == 0 || r.TotalOutput > sharedModelOutputMaxSafe || r.ReviewerReserve == 0 || r.ReviewerReserve >= r.TotalOutput || len(r.Participants) < 2 || len(r.Participants) > sharedModelOutputMaxParticipants {
		return ErrSharedModelOutputConflictV1
	}
	runs := map[domain.RunID]bool{}
	creations := map[string]bool{}
	workers, reviewers := 0, 0
	for i, p := range r.Participants {
		if !ValidEvidenceDigest(p.ID) || (i > 0 && r.Participants[i-1].ID >= p.ID) || !sharedOutputRunIDV1.MatchString(string(p.RunID)) || !sharedOutputCreationIDV1.MatchString(p.CreationEventID) || !ValidEvidenceDigest(p.WorkspaceHash) || !ValidEvidenceDigest(p.PhysicalScopeDigest) || !ValidEvidenceDigest(p.ConfigFingerprint) || p.MinRequestOutput == 0 || p.MaxRequestOutput < p.MinRequestOutput || p.MaxRequestOutput > r.TotalOutput || runs[p.RunID] || creations[p.CreationEventID] {
			return ErrSharedModelOutputConflictV1
		}
		runs[p.RunID] = true
		creations[p.CreationEventID] = true
		switch p.Role {
		case SharedModelOutputWorkerV1:
			if p.MinRequestOutput > r.TotalOutput-r.ReviewerReserve {
				return ErrSharedModelOutputConflictV1
			}
			workers++
		case SharedModelOutputReviewerV1:
			if p.MinRequestOutput > r.ReviewerReserve {
				return ErrSharedModelOutputConflictV1
			}
			reviewers++
		default:
			return ErrSharedModelOutputConflictV1
		}
	}
	if workers == 0 || reviewers == 0 {
		return ErrSharedModelOutputConflictV1
	}
	return nil
}
func (r SharedModelOutputBudgetReviewV1) Digest() (string, error) {
	if err := r.Validate(); err != nil {
		return "", err
	}
	return canonicaljson.Fingerprint("yifold-shared-model-output-review-v1", r)
}

type SharedModelOutputBudgetHeadV1 struct {
	Sequence uint64 `json:"sequence"`
	Hash     string `json:"hash"`
}

func SharedModelOutputGenesisHeadV1(r SharedModelOutputBudgetReviewV1) (SharedModelOutputBudgetHeadV1, error) {
	d, err := r.Digest()
	return SharedModelOutputBudgetHeadV1{Hash: d}, err
}

type SharedModelOutputRunAnchorV1 struct {
	Sequence uint64        `json:"sequence"`
	Hash     string        `json:"hash"`
	TurnID   domain.TurnID `json:"turn_id"`
}

type SharedModelOutputBudgetEventV1 struct {
	Version         int                           `json:"version"`
	ReviewDigest    string                        `json:"review_digest"`
	Sequence        uint64                        `json:"sequence"`
	PrevHash        string                        `json:"prev_hash"`
	Kind            string                        `json:"kind"`
	ParticipantID   string                        `json:"participant_id"`
	RunID           domain.RunID                  `json:"run_id"`
	AttemptID       domain.AttemptID              `json:"attempt_id"`
	Started         SharedModelOutputRunAnchorV1  `json:"started"`
	RequestedOutput uint64                        `json:"requested_output"`
	ReservedOutput  uint64                        `json:"reserved_output"`
	Response        *SharedModelOutputRunAnchorV1 `json:"response,omitempty"`
	ActualOutput    uint64                        `json:"actual_output,omitempty"`
	EventHash       string                        `json:"event_hash"`
}

func sharedModelOutputEventHashV1(e SharedModelOutputBudgetEventV1) (string, error) {
	e.EventHash = ""
	return canonicaljson.Fingerprint("yifold-shared-model-output-event-v1", e)
}
func validSharedOutputAnchorV1(a SharedModelOutputRunAnchorV1) bool {
	return a.Sequence > 0 && a.Sequence <= sharedModelOutputMaxSourceEvents && ValidEvidenceDigest(a.Hash) && sharedOutputTurnIDV1.MatchString(string(a.TurnID))
}
func EncodeSharedModelOutputBudgetEventV1(e SharedModelOutputBudgetEventV1) ([]byte, error) {
	hash, err := sharedModelOutputEventHashV1(e)
	if err != nil || e.Version != SharedModelOutputBudgetVersionV1 || !ValidEvidenceDigest(e.ReviewDigest) || e.Sequence == 0 || e.Sequence > sharedModelOutputMaxEvents || !ValidEvidenceDigest(e.PrevHash) || !ValidEvidenceDigest(e.ParticipantID) || !sharedOutputRunIDV1.MatchString(string(e.RunID)) || !sharedOutputAttemptIDV1.MatchString(string(e.AttemptID)) || !validSharedOutputAnchorV1(e.Started) || e.RequestedOutput == 0 || e.RequestedOutput > sharedModelOutputMaxSafe || e.ReservedOutput == 0 || e.ReservedOutput > e.RequestedOutput || e.EventHash != hash {
		return nil, ErrSharedModelOutputConflictV1
	}
	switch e.Kind {
	case SharedModelOutputReservationV1:
		if e.Response != nil || e.ActualOutput != 0 {
			return nil, ErrSharedModelOutputConflictV1
		}
	case SharedModelOutputSettlementV1, SharedModelOutputBreachV1:
		if e.Response == nil || !validSharedOutputAnchorV1(*e.Response) || e.Response.Sequence <= e.Started.Sequence || e.Response.TurnID != e.Started.TurnID || e.ActualOutput == 0 || e.ActualOutput > math.MaxInt64 || (e.Kind == SharedModelOutputBreachV1) != (e.ActualOutput > e.ReservedOutput) {
			return nil, ErrSharedModelOutputConflictV1
		}
	default:
		return nil, ErrSharedModelOutputConflictV1
	}
	raw, err := canonicaljson.Marshal(e)
	if err != nil || len(raw) > sharedModelOutputMaxEventBytes {
		return nil, ErrSharedModelOutputConflictV1
	}
	return raw, nil
}
func DecodeSharedModelOutputBudgetEventV1(raw []byte) (SharedModelOutputBudgetEventV1, error) {
	var e, zero SharedModelOutputBudgetEventV1
	if len(raw) == 0 || len(raw) > sharedModelOutputMaxEventBytes || json.Unmarshal(raw, &e) != nil {
		return zero, ErrSharedModelOutputConflictV1
	}
	encoded, err := EncodeSharedModelOutputBudgetEventV1(e)
	if err != nil || !bytes.Equal(encoded, raw) {
		return zero, ErrSharedModelOutputConflictV1
	}
	return e, nil
}

// SharedModelOutputRunSourceV1 supplies the exact original native Run chain
// from the member's physical scope. Pure verification cannot authenticate
// where the caller acquired it; the trusted host must pin/read that Journal.
type SharedModelOutputRunSourceV1 struct {
	ParticipantID       string
	PhysicalScopeDigest string
	Events              []domain.Event
}
type sharedOutputAttemptSourceV1 struct {
	start  domain.Event
	finish *domain.Event
}
type sharedOutputSourceIndexV1 struct {
	participant SharedModelOutputParticipantV1
	head        domain.Event
	canReserve  bool
	attempts    map[domain.AttemptID]sharedOutputAttemptSourceV1
}

func indexSharedOutputSourcesV1(r SharedModelOutputBudgetReviewV1, sources []SharedModelOutputRunSourceV1) (map[string]sharedOutputSourceIndexV1, error) {
	if len(sources) > len(r.Participants) {
		return nil, ErrSharedModelOutputConflictV1
	}
	members := map[string]SharedModelOutputParticipantV1{}
	for _, p := range r.Participants {
		members[p.ID] = p
	}
	out := make(map[string]sharedOutputSourceIndexV1, len(sources))
	allAttempts := map[domain.AttemptID]bool{}
	count, size := 0, 0
	for _, s := range sources {
		p, ok := members[s.ParticipantID]
		if !ok || s.PhysicalScopeDigest != p.PhysicalScopeDigest || out[s.ParticipantID].attempts != nil || len(s.Events) == 0 || len(s.Events) > sharedModelOutputMaxSourceEvents-count {
			return nil, ErrSharedModelOutputConflictV1
		}
		count += len(s.Events)
		for _, e := range s.Events {
			if len(e.Payload) > 1<<20 || len(e.Payload) > sharedModelOutputMaxSourceBytes-size {
				return nil, ErrSharedModelOutputConflictV1
			}
			size += len(e.Payload)
		}
		run, err := domain.Replay(s.Events)
		if err != nil || run.ID != p.RunID || run.WorkspaceHash != p.WorkspaceHash || run.ConfigFingerprint != p.ConfigFingerprint || s.Events[0].Type != domain.EventRunCreated || s.Events[0].EventID != p.CreationEventID || run.ParentRunID != "" || run.PrevRunID != "" || run.ForkSource != nil || len(run.Children) != 0 {
			return nil, ErrSharedModelOutputConflictV1
		}
		x := sharedOutputSourceIndexV1{participant: p, head: s.Events[len(s.Events)-1], attempts: map[domain.AttemptID]sharedOutputAttemptSourceV1{}}
		x.canReserve = run.State == domain.RunRunning && run.CurrentTurn != nil && x.head.TurnID != nil && *run.CurrentTurn == *x.head.TurnID
		var turn domain.TurnID
		turns := map[domain.TurnID]bool{}
		eventIDs := map[string]bool{}
		terminal := false
		cancelling := false
		for _, e := range s.Events {
			if e.EventID == "" || eventIDs[e.EventID] {
				return nil, ErrSharedModelOutputConflictV1
			}
			eventIDs[e.EventID] = true
			switch e.Type {
			case domain.EventTurnOpened:
				if e.TurnID == nil || !sharedOutputTurnIDV1.MatchString(string(*e.TurnID)) || turn != "" || terminal {
					return nil, ErrSharedModelOutputConflictV1
				}
				turn = *e.TurnID
			case domain.EventTurnClosed:
				if e.TurnID == nil || *e.TurnID != turn {
					return nil, ErrSharedModelOutputConflictV1
				}
				turn = ""
			case domain.EventRunCancelRequested:
				cancelling = true
			case domain.EventRunCompleted, domain.EventRunFailed, domain.EventRunCancelled:
				terminal = true
				turn = ""
			case domain.EventModelRequestStarted, domain.EventModelResponseFinished, domain.EventModelRequestFailed:
				if terminal || turn == "" || e.TurnID == nil || *e.TurnID != turn || e.AttemptID == nil || !sharedOutputAttemptIDV1.MatchString(string(*e.AttemptID)) {
					return nil, ErrSharedModelOutputConflictV1
				}
				if _, err := canonicaljson.NormalizeObjectMembers(e.Payload); err != nil {
					return nil, ErrSharedModelOutputConflictV1
				}
				a := *e.AttemptID
				if e.Type == domain.EventModelRequestStarted {
					if cancelling {
						return nil, ErrSharedModelOutputConflictV1
					}
					var request struct {
						RetryIndex uint64 `json:"retry_index"`
					}
					if turns[turn] || allAttempts[a] || json.Unmarshal(e.Payload, &request) != nil || request.RetryIndex != 0 {
						return nil, ErrSharedModelOutputConflictV1
					}
					turns[turn] = true
					allAttempts[a] = true
					x.attempts[a] = sharedOutputAttemptSourceV1{start: e}
				} else {
					prev, ok := x.attempts[a]
					if !ok || prev.finish != nil || prev.start.TurnID == nil || *prev.start.TurnID != turn {
						return nil, ErrSharedModelOutputConflictV1
					}
					copy := e
					prev.finish = &copy
					x.attempts[a] = prev
				}
			}
		}
		out[s.ParticipantID] = x
	}
	return out, nil
}

func sharedOutputAnchorV1(e domain.Event) SharedModelOutputRunAnchorV1 {
	return SharedModelOutputRunAnchorV1{Sequence: e.Seq, Hash: "sha256:" + e.EventHash, TurnID: *e.TurnID}
}

// Only positive, fully self-consistent normalized provider usage is creditable.
// Current adapter integer fields cannot distinguish missing completion from proven
// zero. An estimated, partial, zero or failed response retains the full cap.
// This is not raw-provider usage, billing, or proof of a physical send.
func sharedOutputKnownUsageV1(a sharedOutputAttemptSourceV1) (uint64, SharedModelOutputRunAnchorV1, error) {
	var zero SharedModelOutputRunAnchorV1
	if a.finish == nil || a.finish.Type != domain.EventModelResponseFinished {
		return 0, zero, ErrSharedModelOutputUnknownUsageV1
	}
	var body struct {
		Usage *struct {
			Prompt     *uint64 `json:"prompt_tokens"`
			Completion *uint64 `json:"completion_tokens"`
			Total      *uint64 `json:"total_tokens"`
		} `json:"usage"`
		Estimated bool `json:"usage_estimated"`
	}
	if json.Unmarshal(a.finish.Payload, &body) != nil || body.Estimated || body.Usage == nil || body.Usage.Prompt == nil || body.Usage.Completion == nil || body.Usage.Total == nil {
		return 0, zero, ErrSharedModelOutputUnknownUsageV1
	}
	p, c, total := *body.Usage.Prompt, *body.Usage.Completion, *body.Usage.Total
	if c == 0 || c > math.MaxInt64 || p > math.MaxInt64-c || total != p+c {
		return 0, zero, ErrSharedModelOutputUnknownUsageV1
	}
	return c, sharedOutputAnchorV1(*a.finish), nil
}

type SharedModelOutputBudgetSnapshotV1 struct {
	ReviewDigest        string                        `json:"review_digest"`
	Head                SharedModelOutputBudgetHeadV1 `json:"head"`
	WorkerCharged       uint64                        `json:"worker_charged"`
	ReviewerCharged     uint64                        `json:"reviewer_charged"`
	WorkerAvailable     uint64                        `json:"worker_available"`
	ReviewerAvailable   uint64                        `json:"reviewer_available"`
	PendingReservations uint64                        `json:"pending_reservations"`
	SettledReservations uint64                        `json:"settled_reservations"`
	Breached            bool                          `json:"breached"`
	// If a provider reports values whose aggregate cannot fit uint64, charged
	// is saturated and the scope remains held, never wrapped or refunded.
	AccountingOverflow bool `json:"accounting_overflow"`
}
type sharedOutputReservationStateV1 struct {
	reservation SharedModelOutputBudgetEventV1
	role        string
	settled     bool
	actual      uint64
}
type sharedOutputProjectionV1 struct {
	snapshot     SharedModelOutputBudgetSnapshotV1
	reservations map[domain.AttemptID]sharedOutputReservationStateV1
	sources      map[string]sharedOutputSourceIndexV1
}

func updateSharedOutputChargesV1(r SharedModelOutputBudgetReviewV1, p *sharedOutputProjectionV1) {
	s := &p.snapshot
	s.WorkerCharged = 0
	s.ReviewerCharged = 0
	s.WorkerAvailable = 0
	s.ReviewerAvailable = 0
	s.PendingReservations = 0
	s.SettledReservations = 0
	s.AccountingOverflow = false
	for _, e := range p.reservations {
		charge := e.reservation.ReservedOutput
		if e.settled {
			charge = e.actual
			s.SettledReservations++
		} else {
			s.PendingReservations++
		}
		dest := &s.WorkerCharged
		if e.role == SharedModelOutputReviewerV1 {
			dest = &s.ReviewerCharged
		}
		if charge > math.MaxUint64-*dest {
			*dest = math.MaxUint64
			s.AccountingOverflow = true
		} else {
			*dest += charge
		}
	}
	if s.AccountingOverflow || s.Breached || s.WorkerCharged > r.TotalOutput || s.ReviewerCharged > r.TotalOutput-s.WorkerCharged {
		return
	}
	s.ReviewerAvailable = r.TotalOutput - s.WorkerCharged - s.ReviewerCharged
	protected := uint64(0)
	if s.ReviewerCharged < r.ReviewerReserve {
		protected = r.ReviewerReserve - s.ReviewerCharged
	}
	if protected <= s.ReviewerAvailable {
		s.WorkerAvailable = s.ReviewerAvailable - protected
	}
}

// reservationCapV1 computes the only lawful cap under the current accounting
// head. The request already reflects independent per-Run/provider bounds;
// no zero value may become an unbounded adapter request.
func reservationCapV1(r SharedModelOutputBudgetReviewV1, p sharedOutputProjectionV1, participant SharedModelOutputParticipantV1, requested uint64) (uint64, error) {
	if requested < participant.MinRequestOutput || requested > participant.MaxRequestOutput {
		return 0, ErrSharedModelOutputConflictV1
	}
	if p.snapshot.Breached || p.snapshot.AccountingOverflow || len(p.reservations) >= sharedModelOutputMaxReservations {
		return 0, ErrSharedModelOutputExhaustedV1
	}
	available := p.snapshot.WorkerAvailable
	if participant.Role == SharedModelOutputReviewerV1 {
		available = p.snapshot.ReviewerAvailable
	}
	if requested <= available {
		return requested, nil
	}
	if r.AllowDownsize && available >= participant.MinRequestOutput {
		return available, nil
	}
	return 0, ErrSharedModelOutputExhaustedV1
}

// Each original member may start another budgeted attempt only after the
// previous reservation is settled. Unknown evidence parks that member, not
// other independently authorized members. Native start order cannot reverse.
func sharedOutputMemberFreshV1(p sharedOutputProjectionV1, participant string, started uint64) bool {
	for _, old := range p.reservations {
		if old.reservation.ParticipantID == participant && (!old.settled || old.reservation.Started.Sequence >= started) {
			return false
		}
	}
	return true
}

func projectSharedOutputV1(r SharedModelOutputBudgetReviewV1, events []SharedModelOutputBudgetEventV1, sources []SharedModelOutputRunSourceV1) (sharedOutputProjectionV1, error) {
	var zero sharedOutputProjectionV1
	head, err := SharedModelOutputGenesisHeadV1(r)
	if err != nil || len(events) > sharedModelOutputMaxEvents {
		return zero, ErrSharedModelOutputConflictV1
	}
	ix, err := indexSharedOutputSourcesV1(r, sources)
	if err != nil {
		return zero, err
	}
	p := sharedOutputProjectionV1{snapshot: SharedModelOutputBudgetSnapshotV1{ReviewDigest: head.Hash, Head: head}, reservations: map[domain.AttemptID]sharedOutputReservationStateV1{}, sources: ix}
	updateSharedOutputChargesV1(r, &p)
	for _, e := range events {
		if _, err := EncodeSharedModelOutputBudgetEventV1(e); err != nil || e.ReviewDigest != p.snapshot.ReviewDigest || e.Sequence != p.snapshot.Head.Sequence+1 || e.PrevHash != p.snapshot.Head.Hash {
			return zero, ErrSharedModelOutputConflictV1
		}
		x, ok := ix[e.ParticipantID]
		a, attemptOK := x.attempts[e.AttemptID]
		if !ok || !attemptOK || e.RunID != x.participant.RunID || e.Started != sharedOutputAnchorV1(a.start) {
			return zero, ErrSharedModelOutputConflictV1
		}
		old, exists := p.reservations[e.AttemptID]
		if e.Kind == SharedModelOutputReservationV1 {
			cap, err := reservationCapV1(r, p, x.participant, e.RequestedOutput)
			if exists || !sharedOutputMemberFreshV1(p, e.ParticipantID, e.Started.Sequence) || err != nil || cap != e.ReservedOutput {
				return zero, ErrSharedModelOutputConflictV1
			}
			p.reservations[e.AttemptID] = sharedOutputReservationStateV1{reservation: e, role: x.participant.Role}
		} else {
			amount, anchor, err := sharedOutputKnownUsageV1(a)
			if !exists || old.settled || err != nil || old.reservation.ParticipantID != e.ParticipantID || old.reservation.RunID != e.RunID || old.reservation.Started != e.Started || old.reservation.RequestedOutput != e.RequestedOutput || old.reservation.ReservedOutput != e.ReservedOutput || e.Response == nil || *e.Response != anchor || e.ActualOutput != amount {
				return zero, ErrSharedModelOutputConflictV1
			}
			old.settled = true
			old.actual = amount
			p.reservations[e.AttemptID] = old
			if e.Kind == SharedModelOutputBreachV1 {
				p.snapshot.Breached = true
			}
		}
		p.snapshot.Head = SharedModelOutputBudgetHeadV1{Sequence: e.Sequence, Hash: e.EventHash}
		updateSharedOutputChargesV1(r, &p)
	}
	// All earlier native starts must be represented, including failed/unknown.
	// The only permitted absent slot is the current exact started head awaiting
	// a pre-send reservation. It is not a factual send or a reservation.
	for _, x := range ix {
		for attempt, actual := range x.attempts {
			if _, exists := p.reservations[attempt]; exists {
				continue
			}
			if actual.finish != nil || x.head.Type != domain.EventModelRequestStarted || x.head.AttemptID == nil || *x.head.AttemptID != attempt || !x.canReserve {
				return zero, ErrSharedModelOutputConflictV1
			}
		}
	}
	return p, nil
}

// ProjectSharedModelOutputBudgetV1 fails closed if any native source is
// unavailable or inconsistent; the ledger alone cannot authenticate a refund.
func ProjectSharedModelOutputBudgetV1(r SharedModelOutputBudgetReviewV1, events []SharedModelOutputBudgetEventV1, sources []SharedModelOutputRunSourceV1) (SharedModelOutputBudgetSnapshotV1, error) {
	p, err := projectSharedOutputV1(r, events, sources)
	return p.snapshot, err
}

func nextSharedOutputEventV1(p sharedOutputProjectionV1, e SharedModelOutputBudgetEventV1) (SharedModelOutputBudgetEventV1, error) {
	if p.snapshot.Head.Sequence >= sharedModelOutputMaxEvents {
		return SharedModelOutputBudgetEventV1{}, ErrSharedModelOutputExhaustedV1
	}
	e.Version = SharedModelOutputBudgetVersionV1
	e.ReviewDigest = p.snapshot.ReviewDigest
	e.Sequence = p.snapshot.Head.Sequence + 1
	e.PrevHash = p.snapshot.Head.Hash
	var err error
	e.EventHash, err = sharedModelOutputEventHashV1(e)
	if err != nil {
		return SharedModelOutputBudgetEventV1{}, err
	}
	raw, err := EncodeSharedModelOutputBudgetEventV1(e)
	if err != nil {
		return SharedModelOutputBudgetEventV1{}, err
	}
	return DecodeSharedModelOutputBudgetEventV1(raw)
}

// ReserveSharedModelOutputV1 returns a pure CAS candidate, not a committed
// reservation. The current native head must be the original started attempt.
// A future trusted storage transaction must compare the exact expected head and
// persist/read back the candidate before any physical send, with no replay.
func ReserveSharedModelOutputV1(r SharedModelOutputBudgetReviewV1, events []SharedModelOutputBudgetEventV1, expected SharedModelOutputBudgetHeadV1, sources []SharedModelOutputRunSourceV1, participantID string, requested uint64) (SharedModelOutputBudgetEventV1, error) {
	var zero SharedModelOutputBudgetEventV1
	p, err := projectSharedOutputV1(r, events, sources)
	if err != nil || p.snapshot.Head != expected {
		return zero, ErrSharedModelOutputConflictV1
	}
	x, ok := p.sources[participantID]
	if !ok || !x.canReserve || x.head.Type != domain.EventModelRequestStarted || x.head.AttemptID == nil || x.head.TurnID == nil || !sharedOutputMemberFreshV1(p, participantID, x.head.Seq) {
		return zero, ErrSharedModelOutputConflictV1
	}
	attempt := *x.head.AttemptID
	if _, exists := p.reservations[attempt]; exists {
		return zero, ErrSharedModelOutputConflictV1
	}
	cap, err := reservationCapV1(r, p, x.participant, requested)
	if err != nil {
		return zero, err
	}
	return nextSharedOutputEventV1(p, SharedModelOutputBudgetEventV1{Kind: SharedModelOutputReservationV1, ParticipantID: participantID, RunID: x.participant.RunID, AttemptID: attempt, Started: sharedOutputAnchorV1(x.head), RequestedOutput: requested, ReservedOutput: cap})
}

// SettleSharedModelOutputV1 returns a pure candidate for the exact already
// reserved attempt. Unknown usage returns no event and retains the full cap.
// A provider overrun is visible as breach, blocking all future reservations.
func SettleSharedModelOutputV1(r SharedModelOutputBudgetReviewV1, events []SharedModelOutputBudgetEventV1, expected SharedModelOutputBudgetHeadV1, sources []SharedModelOutputRunSourceV1, attempt domain.AttemptID) (SharedModelOutputBudgetEventV1, error) {
	var zero SharedModelOutputBudgetEventV1
	p, err := projectSharedOutputV1(r, events, sources)
	if err != nil || p.snapshot.Head != expected {
		return zero, ErrSharedModelOutputConflictV1
	}
	old, exists := p.reservations[attempt]
	if !exists || old.settled {
		return zero, ErrSharedModelOutputConflictV1
	}
	e := old.reservation
	actual, anchor, err := sharedOutputKnownUsageV1(p.sources[e.ParticipantID].attempts[attempt])
	if err != nil {
		return zero, err
	}
	e.Kind = SharedModelOutputSettlementV1
	if actual > e.ReservedOutput {
		e.Kind = SharedModelOutputBreachV1
	}
	e.ActualOutput = actual
	e.Response = &anchor
	return nextSharedOutputEventV1(p, e)
}
