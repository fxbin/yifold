// Native static Goal scope facts share the original parent chain. Neither a
// typed candidate nor cold replay authenticates consent or permits a live effect.
package task

import (
	"encoding/json"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/contract"
)

const (
	GoalDAGParentNativeRosterDeclaredV1    = "native_roster_declared"
	GoalDAGParentScopedPermissionIssueV1   = "scope_issue_intent"
	GoalDAGParentScopedPermissionBindV1    = "scope_ledger_bound"
	GoalDAGParentScopedPermissionIntentV1  = "scope_ledger_mutation_intent"
	GoalDAGParentScopedPermissionPublishV1 = "scope_head_published"
	nativeScopeMaxLedgerEventBytesV1       = 4096
	nativeScopeMaxRosterEventBytesV1       = 96 << 10
	nativeScopeMaxGrantEventBytesV1        = 72 << 10
	nativeScopeMaxBudgetEventBytesV1       = 64 << 10
)

type GoalDAGParentNativeSelectionV1 struct {
	Roster                    GoalDAGParentNativeRosterV1 `json:"roster"`
	ScopedPermission          bool                        `json:"scoped_permission"`
	SharedOutput              bool                        `json:"shared_output"`
	CohortBirthRequired       bool                        `json:"cohort_birth_required,omitempty"`
	BudgetCohortBirthRequired bool                        `json:"budget_cohort_birth_required,omitempty"`
}

// Same original physical B169 pin and stable ScopeKey, not a new slot.
type GoalDAGParentScopedPermissionPinV1 struct {
	Device          uint64 `json:"device"`
	Inode           uint64 `json:"inode"`
	DirectoryDevice uint64 `json:"directory_device"`
	DirectoryInode  uint64 `json:"directory_inode"`
	ScopeKey        string `json:"scope_key"`
	GrantDigest     string `json:"grant_digest"`
}

func (p GoalDAGParentScopedPermissionPinV1) valid(g contract.ScopedPermissionGrantV1) bool {
	k, e := g.ScopeKey()
	d, de := g.Digest()
	return e == nil && de == nil && p.ScopeKey == k && p.GrantDigest == d && p.Inode != 0 && p.DirectoryInode != 0 && (p.Device != p.DirectoryDevice || p.Inode != p.DirectoryInode)
}

type GoalDAGParentScopedPermissionEvidenceV1 struct {
	Selection *GoalDAGParentNativeSelectionV1 `json:"selection,omitempty"`
	// Parent principal is the original graph principal; the independently
	// authenticated native owner/principal digest belongs to the B169 Grant.
	Principal   string                                  `json:"principal,omitempty"`
	Grant       *contract.ScopedPermissionGrantV1       `json:"grant,omitempty"`
	Pin         *GoalDAGParentScopedPermissionPinV1     `json:"pin,omitempty"`
	Head        *contract.ScopedPermissionHeadV1        `json:"head,omitempty"`
	LedgerEvent *contract.ScopedPermissionLedgerEventV1 `json:"ledger_event,omitempty"`
	Birth       *GoalDAGParentNativeCohortBirthV1       `json:"birth,omitempty"`
	BudgetBirth *GoalDAGParentNativeBudgetCohortBirthV1 `json:"budget_birth,omitempty"`
}

func cloneGoalDAGParentScopedPermissionEvidenceV1(v *GoalDAGParentScopedPermissionEvidenceV1) *GoalDAGParentScopedPermissionEvidenceV1 {
	if v == nil {
		return nil
	}
	q := *v
	q.Birth = cloneGoalDAGNativeCohortBirthV1(v.Birth)
	q.BudgetBirth = cloneGoalDAGNativeBudgetCohortBirthV1(v.BudgetBirth)
	if v.Selection != nil {
		s := *v.Selection
		s.Roster.Members = make([]GoalDAGParentNativeMemberV1, len(v.Selection.Roster.Members))
		for i, m := range v.Selection.Roster.Members {
			s.Roster.Members[i] = m.clone()
		}
		q.Selection = &s
	}
	if v.Grant != nil {
		g := *v.Grant
		g.Review.Subjects = slices.Clone(g.Review.Subjects)
		g.Review.PatchRoots = slices.Clone(g.Review.PatchRoots)
		g.Review.Programs = slices.Clone(g.Review.Programs)
		q.Grant = &g
	}
	if v.Pin != nil {
		p := *v.Pin
		q.Pin = &p
	}
	if v.Head != nil {
		h := *v.Head
		q.Head = &h
	}
	if v.LedgerEvent != nil {
		e := *v.LedgerEvent
		if e.Consumption != nil {
			c := *e.Consumption
			c.PatchPaths = slices.Clone(c.PatchPaths)
			if c.Program != nil {
				p := *c.Program
				c.Program = &p
			}
			e.Consumption = &c
		}
		if e.Revocation != nil {
			r := *e.Revocation
			e.Revocation = &r
		}
		q.LedgerEvent = &e
	}
	return &q
}

type GoalDAGParentScopedPermissionViewV1 struct {
	ReviewOnly                                                                             bool
	Selection                                                                              GoalDAGParentNativeSelectionV1
	Grant                                                                                  *contract.ScopedPermissionGrantV1
	Pin                                                                                    *GoalDAGParentScopedPermissionPinV1
	Snapshot                                                                               *contract.ScopedPermissionLedgerSnapshotV1
	Pending                                                                                *contract.ScopedPermissionLedgerEventV1
	OwedScopeSlots, OwedBudgetSlots, OwedClaimSlots, OwedReacquireSlots, CapacityFreeSlots uint64
	Birth                                                                                  *GoalDAGParentNativeCohortBirthV1       `json:"Birth,omitempty"`
	BudgetBirth                                                                            *GoalDAGParentNativeBudgetCohortBirthV1 `json:"BudgetBirth,omitempty"`
	OwedBirthSlots                                                                         uint64                                  `json:"OwedBirthSlots,omitempty"`
}

type goalDAGParentScopedPermissionReplayV1 struct {
	view   *GoalDAGParentScopedPermissionViewV1
	ledger []contract.ScopedPermissionLedgerEventV1
}

func isGoalDAGParentScopedPermissionKindV1(k string) bool {
	switch k {
	case GoalDAGParentNativeRosterDeclaredV1, GoalDAGParentScopedPermissionIssueV1, GoalDAGParentScopedPermissionBindV1, GoalDAGParentScopedPermissionIntentV1, GoalDAGParentScopedPermissionPublishV1, GoalDAGParentNativeCohortBirthConfirmedV1, GoalDAGParentNativeBudgetCohortBirthConfirmedV1:
		return true
	}
	return false
}
func (s *goalDAGParentScopedPermissionReplayV1) active(at time.Time) bool {
	v := s.view
	return v != nil && (!v.Selection.ScopedPermission || v.Grant != nil && v.Pin != nil && v.Snapshot != nil && !v.Snapshot.Usage.Revoked && v.Pending == nil && v.Grant.Review.ActiveAt(at))
}
func (s *goalDAGParentScopedPermissionReplayV1) ready(b *goalDAGParentSharedOutputReplayV1, at time.Time) bool {
	return s.active(at) && (!s.view.Selection.SharedOutput || b.view.Issued && b.view.Pin != nil && !b.view.Breached && at.Before(b.mandate.ExpiresAt))
}
func (s *goalDAGParentScopedPermissionReplayV1) member(id ID) (GoalDAGParentNativeMemberV1, bool) {
	for _, m := range s.view.Selection.Roster.Members {
		if m.Subject.TaskID == string(id) && m.PatchLeaf != nil {
			return m, true
		}
	}
	return GoalDAGParentNativeMemberV1{}, false
}
func (s *goalDAGParentScopedPermissionReplayV1) apply(parent GoalDAGParentCapacityMandateV1, event GoalDAGParentCapacityEventV1, prefix []GoalDAGParentCapacityEventV1, claims map[ID]GoalDAGParentCapacityClaimViewV1, b *goalDAGParentSharedOutputReplayV1) error {
	p := event.NativeScope
	if p == nil || event.SharedOutput != nil || event.TaskID != parent.Graph.GoalID || event.NodeDigest != parent.GraphDigest || event.ClaimDigest != "" || event.Observation != nil || event.ParkedEventHash != "" {
		return ErrConflict
	}
	if (p.Birth != nil) != (event.Kind == GoalDAGParentNativeCohortBirthConfirmedV1) || (p.BudgetBirth != nil) != (event.Kind == GoalDAGParentNativeBudgetCohortBirthConfirmedV1) {
		return ErrConflict
	}
	raw, e := json.Marshal(event)
	if e != nil {
		return ErrConflict
	}
	limit := goalDAGParentSharedOutputMaxTailEventBytesV1
	if event.Kind == GoalDAGParentNativeRosterDeclaredV1 {
		limit = nativeScopeMaxRosterEventBytesV1
	} else if event.Kind == GoalDAGParentScopedPermissionIssueV1 {
		limit = nativeScopeMaxGrantEventBytesV1
	} else if event.Kind == GoalDAGParentNativeCohortBirthConfirmedV1 {
		limit = nativeScopeMaxBirthEventBytesV1
	} else if event.Kind == GoalDAGParentNativeBudgetCohortBirthConfirmedV1 {
		limit = nativeBudgetMaxBirthEventBytesV1
	} else if event.Kind == GoalDAGParentScopedPermissionIntentV1 || event.Kind == GoalDAGParentScopedPermissionPublishV1 {
		limit = nativeScopeMaxLedgerEventBytesV1
	}
	if len(raw) > limit {
		return ErrConflict
	}
	if event.Kind == GoalDAGParentNativeRosterDeclaredV1 {
		if s.view != nil || event.Sequence != 1 || len(claims) != 0 || b.view.Issued || p.Selection == nil || p.Principal != "" || p.Grant != nil || p.Pin != nil || p.Head != nil || p.LedgerEvent != nil || (!p.Selection.ScopedPermission && !p.Selection.SharedOutput) || p.Selection.Roster.Validate(parent) != nil || !nativeScopeBirthSelectionV1(*p.Selection) {
			return ErrConflict
		}
		if p.Selection.SharedOutput {
			for _, n := range parent.Graph.Nodes {
				found := false
				for _, m := range p.Selection.Roster.Members {
					if m.Subject.TaskID == string(n.TaskID) && m.Subject.Role == contract.SharedModelOutputReviewerV1 {
						found = true
					}
				}
				if !found {
					return ErrConflict
				}
			}
		}
		s.view = &GoalDAGParentScopedPermissionViewV1{ReviewOnly: true, Selection: *cloneGoalDAGParentScopedPermissionEvidenceV1(p).Selection}
		return nil
	}
	v := s.view
	if event.Kind == GoalDAGParentNativeBudgetCohortBirthConfirmedV1 {
		if v == nil || p.Selection != nil || p.Principal != "" || p.Grant != nil || p.Pin != nil || p.Head != nil || p.LedgerEvent != nil || !p.BudgetBirth.valid(parent, event, prefix, v, claims, b) {
			return ErrConflict
		}
		v.BudgetBirth = cloneGoalDAGNativeBudgetCohortBirthV1(p.BudgetBirth)
		return nil
	}
	if v == nil || !v.Selection.ScopedPermission || p.Selection != nil || v.Pending != nil && event.Kind != GoalDAGParentScopedPermissionPublishV1 {
		return ErrConflict
	}
	switch event.Kind {
	case GoalDAGParentNativeCohortBirthConfirmedV1:
		if p.Principal != "" || p.Grant != nil || p.Pin != nil || p.Head != nil || p.LedgerEvent != nil || b.view.Issued || !p.Birth.valid(parent, event, prefix, v, claims) {
			return ErrConflict
		}
		v.Birth = cloneGoalDAGNativeCohortBirthV1(p.Birth)
	case GoalDAGParentScopedPermissionIssueV1:
		if v.Grant != nil || b.view.Issued || len(claims) != 0 || p.Principal != parent.Principal || p.Grant == nil || p.Pin != nil || p.Head != nil || p.LedgerEvent != nil || v.Selection.Roster.ValidateScopedGrant(parent, *p.Grant) != nil || event.At.Before(p.Grant.ApprovedAt) || !p.Grant.Review.ActiveAt(event.At) || event.At.Sub(p.Grant.ApprovedAt) > GoalDAGParentCapacityMaxActivationDelayV1 {
			return ErrConflict
		}
		if _, e := contract.EncodeScopedPermissionGrantV1(*p.Grant); e != nil {
			return ErrConflict
		}
		v.Grant = cloneGoalDAGParentScopedPermissionEvidenceV1(p).Grant
	case GoalDAGParentScopedPermissionBindV1:
		if v.Grant == nil || v.Pin != nil || b.view.Issued || len(claims) != 0 || p.Principal != "" || p.Grant != nil || p.Pin == nil || p.Head == nil || p.LedgerEvent != nil || !v.Grant.Review.ActiveAt(event.At) || !p.Pin.valid(*v.Grant) {
			return ErrConflict
		}
		snap, e := contract.ProjectScopedPermissionLedgerV1(*v.Grant, nil)
		if e != nil || snap.Head != *p.Head {
			return ErrConflict
		}
		pin := *p.Pin
		v.Pin = &pin
		v.Snapshot = &snap
	case GoalDAGParentScopedPermissionIntentV1, GoalDAGParentScopedPermissionPublishV1:
		if v.Grant == nil || v.Pin == nil || v.Snapshot == nil || p.Principal != "" || p.Grant != nil || p.Pin != nil || p.Head == nil || p.LedgerEvent == nil || v.Snapshot.Usage.Revoked {
			return ErrConflict
		}
		le := *p.LedgerEvent
		if le.OccurredAt.After(event.At) || le.Sequence != v.Snapshot.Head.Sequence+1 || le.PrevHash != v.Snapshot.Head.Hash || p.Head.Sequence != le.Sequence || p.Head.Hash != le.EventHash {
			return ErrConflict
		}
		if event.Kind == GoalDAGParentScopedPermissionIntentV1 {
			if v.Pending != nil {
				return ErrConflict
			}
			if c := le.Consumption; c != nil {
				if !s.ready(b, event.At) || len(claims) != len(parent.Graph.Nodes) || v.Selection.CohortBirthRequired && v.Birth == nil {
					return ErrConflict
				}
				m, ok := s.member(ID(c.Subject.TaskID))
				claim, claimed := claims[ID(c.Subject.TaskID)]
				if !ok || !claimed || claim.Parked || claim.NodeDigest != m.NodeDigest || c.Subject != m.Subject || c.Tool != "apply_patch" || c.Program != nil || len(c.PatchPaths) != 1 || c.PatchPaths[0] != m.PatchLeaf.Path || c.PatchBytes == 0 || c.PatchBytes > m.PatchLeaf.MaxFootprintBytes {
					return ErrConflict
				}
				// This child must settle its own reserved model accounting first.
				for attempt, reserved := range b.reservations {
					if !b.closed[attempt] && string(reserved.RunID) == c.Subject.RunID {
						return ErrConflict
					}
				}
				for _, old := range s.ledger {
					if old.Consumption != nil && old.Consumption.Subject.RunID == c.Subject.RunID {
						return ErrConflict
					}
				}
			} else if le.Revocation != nil && (le.Revocation.ConsentProofDigest == parent.ApprovalReceiptDigest || b.mandate != nil && le.Revocation.ConsentProofDigest == b.mandate.ApprovalReceiptDigest) {
				return ErrConflict
			}
		} else if v.Pending == nil || !reflect.DeepEqual(*v.Pending, le) {
			return ErrConflict
		}
		prospective := append(slices.Clone(s.ledger), le)
		snap, e := contract.ProjectScopedPermissionLedgerV1(*v.Grant, prospective)
		if e != nil || snap.Head != *p.Head {
			return ErrConflict
		}
		if event.Kind == GoalDAGParentScopedPermissionIntentV1 {
			v.Pending = cloneGoalDAGParentScopedPermissionEvidenceV1(p).LedgerEvent
		} else {
			s.ledger = append(s.ledger, *cloneGoalDAGParentScopedPermissionEvidenceV1(p).LedgerEvent)
			v.Snapshot = &snap
			v.Pending = nil
		}
	default:
		return ErrConflict
	}
	return nil
}

func (s *goalDAGParentScopedPermissionReplayV1) permitsBudgetEvent(parent GoalDAGParentCapacityMandateV1, e GoalDAGParentCapacityEventV1, b *goalDAGParentSharedOutputReplayV1, claims map[ID]GoalDAGParentCapacityClaimViewV1) bool {
	if e.NativeScope != nil {
		return false
	}
	if s.view == nil {
		return true
	}
	v := s.view
	if !v.Selection.SharedOutput || v.Pending != nil || e.SharedOutput == nil {
		return false
	}
	switch e.Kind {
	case GoalDAGParentSharedOutputIssueV1:
		raw, err := json.Marshal(e)
		m := e.SharedOutput.Mandate
		return err == nil && len(raw) <= nativeScopeMaxBudgetEventBytesV1 && s.active(e.At) && m != nil && v.Selection.Roster.ValidateSharedOutput(parent, *m) == nil && (!v.Selection.BudgetCohortBirthRequired || goalDAGNativeBudgetBirthMandateMatchesV1(parent, v.Selection.Roster, *m)) && (v.Grant == nil || m.ApprovalReceiptDigest != v.Grant.ConsentProofDigest)
	case GoalDAGParentSharedOutputBindV1:
		return s.active(e.At)
	case GoalDAGParentSharedOutputPublishV1:
		p := e.SharedOutput.Publication
		if p == nil {
			return false
		}
		if p.Kind == contract.SharedModelOutputReservationV1 {
			if v.Selection.BudgetCohortBirthRequired {
				if v.BudgetBirth == nil || b.mandate == nil {
					return false
				}
				// Reviewer is only reserved in the birth receipt; its actual
				// native later-stage admission is a separate future gate.
				worker := false
				for _, member := range b.mandate.Review.Participants {
					if member.ID == p.ParticipantID && member.Role == contract.SharedModelOutputWorkerV1 {
						worker = true
						break
					}
				}
				if !worker {
					return false
				}
			}
			return s.ready(b, e.At) && len(claims) == len(parent.Graph.Nodes)
		}
		// A prior admitted request's exact factual settlement may finish after revoke.
		return true
	}
	return false
}
func (s *goalDAGParentScopedPermissionReplayV1) permitsCapacityEvent(e GoalDAGParentCapacityEventV1, b *goalDAGParentSharedOutputReplayV1) bool {
	if e.NativeScope != nil {
		return false
	}
	if s.view == nil {
		return true
	}
	if !s.ready(b, e.At) {
		return false
	}
	if e.Kind == GoalDAGParentCapacityParkV1 || e.Kind == GoalDAGParentCapacityReacquireV1 {
		m, ok := s.member(e.TaskID)
		if s.view.Selection.CohortBirthRequired && !goalDAGParentNativeScopeBirthAskV1(s.view.Birth, e) {
			return false
		}
		return (!s.view.Selection.CohortBirthRequired || s.view.Birth != nil) && (!s.view.Selection.BudgetCohortBirthRequired || s.view.BudgetBirth != nil) && ok && e.Observation != nil && e.Observation.WorkflowSequence == 2 && e.Observation.RunID == m.Subject.RunID && e.Observation.CreationEventID == m.CreationEventID
	}
	return e.Kind == GoalDAGParentCapacityClaimV1
}

func (s *goalDAGParentScopedPermissionReplayV1) checkSlots(parent GoalDAGParentCapacityMandateV1, seq uint64, claims map[ID]GoalDAGParentCapacityClaimViewV1, b *goalDAGParentSharedOutputReplayV1) error {
	if s.view == nil {
		return nil
	}
	v := s.view
	var scope, budget uint64
	if v.Selection.ScopedPermission {
		if v.Grant == nil {
			scope = 2 + 2*uint64(len(parent.Graph.Nodes)) + 2
		} else if v.Snapshot == nil {
			scope = 1 + 2*v.Grant.Review.Budget.MaxActions + 2
		} else if !v.Snapshot.Usage.Revoked {
			if v.Snapshot.Usage.ConsumedActions > v.Grant.Review.Budget.MaxActions {
				return ErrConflict
			}
			scope = 2*(v.Grant.Review.Budget.MaxActions-v.Snapshot.Usage.ConsumedActions) + 2
			if v.Pending != nil {
				scope--
			}
		}
	}
	if v.Selection.SharedOutput {
		if !b.view.Issued {
			if parent.Graph.TotalMaxModelRequests > (GoalDAGParentCapacityMaxEventsV1-2)/2 {
				return ErrConflict
			}
			budget = 2 + 2*parent.Graph.TotalMaxModelRequests
		} else {
			budget = b.view.OwedParentSlots
		}
	}
	if len(claims) > len(parent.Graph.Nodes) || seq > GoalDAGParentCapacityMaxEventsV1 || parent.Graph.GoalRevision > GoalDAGMaxRequestsV1-1-seq {
		return ErrConflict
	}
	owedClaims := uint64(len(parent.Graph.Nodes) - len(claims))
	var parked uint64
	for _, c := range claims {
		if c.Parked {
			parked++
		}
	}
	remaining := uint64(GoalDAGParentCapacityMaxEventsV1) - seq
	revisions := GoalDAGMaxRequestsV1 - parent.Graph.GoalRevision - 1 - seq
	if revisions < remaining {
		remaining = revisions
	}
	birth := s.birthOwed()
	if scope > remaining || budget > remaining-scope || owedClaims > remaining-scope-budget || parked > remaining-scope-budget-owedClaims || birth > remaining-scope-budget-owedClaims-parked {
		return ErrConflict
	}
	v.OwedScopeSlots, v.OwedBudgetSlots, v.OwedClaimSlots, v.OwedReacquireSlots = scope, budget, owedClaims, parked
	v.OwedBirthSlots = birth
	v.CapacityFreeSlots = remaining - scope - budget - owedClaims - parked - birth
	if b.view.Issued {
		b.view.CapacityFreeSlots = v.CapacityFreeSlots
	}
	return nil
}
func (s *goalDAGParentScopedPermissionReplayV1) checkRow(t Task, seq uint64, b *goalDAGParentSharedOutputReplayV1) error {
	if s.view == nil {
		return nil
	}
	v := s.view
	raw, e := json.Marshal(t)
	if e != nil || seq > GoalDAGParentCapacityMaxEventsV1 {
		return ErrConflict
	}
	// Reserve larger exact scoped receipt+intent events in addition to the legacy
	// 2048-byte tails; no legacy budget bound changes. Conservative owed includes bind.
	birthBytes := uint64(nativeScopeMaxBirthEventBytesV1)
	if v.Selection.BudgetCohortBirthRequired {
		birthBytes = nativeBudgetMaxBirthEventBytesV1
	}
	extra := v.OwedScopeSlots*(nativeScopeMaxLedgerEventBytesV1-goalDAGParentSharedOutputMaxTailEventBytesV1) + v.OwedBirthSlots*(birthBytes-goalDAGParentSharedOutputMaxTailEventBytesV1)
	if v.Selection.ScopedPermission && v.Grant == nil {
		extra += nativeScopeMaxGrantEventBytesV1 - goalDAGParentSharedOutputMaxTailEventBytesV1
	}
	if v.Selection.SharedOutput && !b.view.Issued {
		extra += nativeScopeMaxBudgetEventBytesV1 - goalDAGParentSharedOutputMaxTailEventBytesV1
	}
	if uint64(len(raw))+512+extra+(GoalDAGParentCapacityMaxEventsV1-seq)*(goalDAGParentSharedOutputMaxTailEventBytesV1+1) > goalDAGParentSharedOutputMaxRowBytesV1 {
		return ErrConflict
	}
	return nil
}

func AdvanceGoalDAGParentScopedPermissionV1(prior Task, expectedHead, kind string, p GoalDAGParentScopedPermissionEvidenceV1, at time.Time) (Task, error) {
	v, e := goalDAGParentReplayV1(prior)
	if e != nil || v.HeadDigest != expectedHead || !isGoalDAGParentScopedPermissionKindV1(kind) || v.Sequence >= GoalDAGParentCapacityMaxEventsV1 || prior.Revision >= GoalDAGMaxRequestsV1 || !prior.GoalDAGParentAuthority.Mandate.active(at) {
		return Task{}, ErrConflict
	}
	m := prior.GoalDAGParentAuthority.Mandate
	row := GoalDAGParentCapacityEventV1{Sequence: v.Sequence + 1, PreviousHash: v.HeadDigest, Kind: kind, TaskID: m.Graph.GoalID, NodeDigest: m.GraphDigest, At: at, NativeScope: cloneGoalDAGParentScopedPermissionEvidenceV1(&p)}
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
func ReadGoalDAGParentScopedPermissionV1(t Task) (GoalDAGParentScopedPermissionViewV1, error) {
	v, e := goalDAGParentReplayV1(t)
	if e != nil || v.NativeScope == nil {
		return GoalDAGParentScopedPermissionViewV1{}, ErrConflict
	}
	return *v.NativeScope, nil
}
func (s *goalDAGParentScopedPermissionReplayV1) checkCapacityTailEvent(e GoalDAGParentCapacityEventV1) error {
	if s.view == nil {
		return nil
	}
	raw, err := json.Marshal(e)
	if err != nil || len(raw) > goalDAGParentSharedOutputMaxTailEventBytesV1 {
		return ErrConflict
	}
	return nil
}

// The prospective scope-only all-born barrier records exact immutable
// original child coordinates. A later observation may change only the
// original Ask/epoch facts, never the attached Task or Worker binding.
func goalDAGParentNativeScopeBirthAskV1(b *GoalDAGParentNativeCohortBirthV1, e GoalDAGParentCapacityEventV1) bool {
	if b == nil || e.Observation == nil {
		return false
	}
	a := e.Observation
	for _, c := range b.Children {
		if c.TaskID != e.TaskID {
			continue
		}
		return e.ClaimDigest == c.ClaimDigest && a.ChildTaskRevision == c.AttachedRevision &&
			a.ChildTaskDigest == c.AttachedTaskDigest && a.ChildBindingDigest == c.AttachedBindingDigest &&
			a.PhysicalScopeDigest == c.PhysicalScopeDigest && a.WorkflowID == c.WorkflowID &&
			a.WorkflowSequence == 2 && a.WorkflowEventHash == c.WorkflowStartedHash &&
			a.RunID == c.RunID && a.CreationEventID == c.CreationEventID &&
			a.AskSequence > 2 && a.AskEventHash != c.RunCreatedHash && a.AskEventHash != c.RunStartedHash
	}
	return false
}
