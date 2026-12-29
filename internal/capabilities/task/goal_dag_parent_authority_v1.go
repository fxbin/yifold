package task

import (
	"reflect"
	"regexp"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	GoalDAGParentCapacitySchemaVersionV1      = 10
	GoalDAGParentCapacityMaxEventsV1          = 256
	GoalDAGParentCapacityMaxLifetimeV1        = 24 * time.Hour
	GoalDAGParentCapacityMaxActivationDelayV1 = 5 * time.Minute
	GoalDAGParentCapacityClaimV1              = "claim"
	GoalDAGParentCapacityParkV1               = "park"
	GoalDAGParentCapacityReacquireV1          = "reacquire"
)

// 独立原生父 Task 模式，不兼容旧 O_EXCL 文件授予域。结构摘要不是认证后的用户授权。
type GoalDAGParentCapacityMandateV1 struct {
	Version               int           `json:"version"`
	Graph                 GoalDAGPlanV1 `json:"graph"`
	GraphDigest           string        `json:"graph_digest"`
	Principal             string        `json:"principal"`
	ApprovalReceiptDigest string        `json:"approval_receipt_digest"`
	ApprovedAt            time.Time     `json:"approved_at"`
	ExpiresAt             time.Time     `json:"expires_at"`
	MandateDigest         string        `json:"mandate_digest"`
}

func (m GoalDAGParentCapacityMandateV1) active(at time.Time) bool {
	return !at.IsZero() && at.Location() == time.UTC && !at.Before(m.ApprovedAt) && at.Before(m.ExpiresAt)
}
func (m GoalDAGParentCapacityMandateV1) expectedDigest() (string, error) {
	m.MandateDigest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-mandate.v1", m)
}
func (m GoalDAGParentCapacityMandateV1) Validate() error {
	graph, e := m.Graph.Normalize()
	if e != nil || !reflect.DeepEqual(graph, m.Graph) || m.Version != 1 || !contract.ValidAcceptanceIdentifier(m.Principal) || !contract.ValidEvidenceDigest(m.ApprovalReceiptDigest) || m.ApprovedAt.IsZero() || m.ApprovedAt.Location() != time.UTC || m.ExpiresAt.Location() != time.UTC || !m.ExpiresAt.After(m.ApprovedAt) || m.ExpiresAt.Sub(m.ApprovedAt) > GoalDAGParentCapacityMaxLifetimeV1 {
		return ErrConflict
	}
	d, e := graph.Digest()
	if e != nil || d != m.GraphDigest {
		return ErrConflict
	}
	d, e = m.expectedDigest()
	if e != nil || d != m.MandateDigest {
		return ErrConflict
	}
	return nil
}
func NewGoalDAGParentCapacityMandateV1(graph GoalDAGPlanV1, principal, approval string, approvedAt, expiresAt time.Time) (GoalDAGParentCapacityMandateV1, error) {
	p, e := graph.Normalize()
	if e != nil {
		return GoalDAGParentCapacityMandateV1{}, e
	}
	d, e := p.Digest()
	if e != nil {
		return GoalDAGParentCapacityMandateV1{}, e
	}
	m := GoalDAGParentCapacityMandateV1{Version: 1, Graph: p, GraphDigest: d, Principal: principal, ApprovalReceiptDigest: approval, ApprovedAt: approvedAt, ExpiresAt: expiresAt}
	m.MandateDigest, e = m.expectedDigest()
	if e != nil || m.Validate() != nil {
		return GoalDAGParentCapacityMandateV1{}, ErrConflict
	}
	return m, nil
}

// Native park observation adds exact original attached child identity to the
// advisory Ask coordinates. App must independently verify actual current Task,
// Workflow, Run, pending Ask and quiescence; these fields alone are not proof.
type GoalDAGParentCapacityAskV1 struct {
	ObservationEpochDigest string `json:"observation_epoch_digest"`
	ChildTaskRevision      uint64 `json:"child_task_revision"`
	ChildTaskDigest        string `json:"child_task_digest"`
	ChildBindingDigest     string `json:"child_binding_digest"`
	PhysicalScopeDigest    string `json:"physical_scope_digest"`
	WorkflowID             string `json:"workflow_id"`
	WorkflowSequence       uint64 `json:"workflow_sequence"`
	WorkflowEventHash      string `json:"workflow_event_hash"`
	RunID                  string `json:"run_id"`
	CreationEventID        string `json:"creation_event_id"`
	AskSequence            uint64 `json:"ask_sequence"`
	AskEventHash           string `json:"ask_event_hash"`
	OperationID            string `json:"operation_id"`
	Fingerprint            string `json:"fingerprint"`
	QuiescenceDigest       string `json:"quiescence_digest"`
}

var goalDAGParentCapacityOperationIDV1 = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (a *GoalDAGParentCapacityAskV1) valid(n GoalDAGNodeV1, claim string) bool {
	if a == nil || n.Plan.TaskRevision > GoalDAGMaxRequestsV1-2 || a.ChildTaskRevision != n.Plan.TaskRevision+2 || a.ChildTaskDigest == n.TaskDigest || a.PhysicalScopeDigest != n.PhysicalScopeDigest || a.WorkflowID != GoalDAGClaimWorkflowIDV1(claim) || a.WorkflowID == "" || (a.WorkflowSequence != 2 && a.WorkflowSequence != 4) || !goalDAGAttachRunIDV1.MatchString(a.RunID) || !goalDAGAttachCreationIDV1.MatchString(a.CreationEventID) || !goalDAGParentCapacityOperationIDV1.MatchString(a.OperationID) || !goalDAGValidRevision(a.AskSequence) {
		return false
	}
	for _, d := range []string{a.ObservationEpochDigest, a.ChildTaskDigest, a.ChildBindingDigest, a.PhysicalScopeDigest, a.WorkflowEventHash, a.AskEventHash, a.Fingerprint, a.QuiescenceDigest} {
		if !contract.ValidEvidenceDigest(d) {
			return false
		}
	}
	return true
}
func goalDAGParentSameAskV1(a, b *GoalDAGParentCapacityAskV1) bool {
	if a == nil || b == nil {
		return false
	}
	x, y := *a, *b
	x.ObservationEpochDigest = ""
	y.ObservationEpochDigest = ""
	x.QuiescenceDigest = ""
	y.QuiescenceDigest = ""
	return x == y
}
func goalDAGParentLaterAskV1(a, b *GoalDAGParentCapacityAskV1) bool {
	// P0 does not infer a transition to a different Workflow stage or Run.
	return a != nil && b != nil && a.ChildTaskRevision == b.ChildTaskRevision && a.ChildTaskDigest == b.ChildTaskDigest && a.ChildBindingDigest == b.ChildBindingDigest && a.PhysicalScopeDigest == b.PhysicalScopeDigest && a.WorkflowID == b.WorkflowID && a.WorkflowSequence == b.WorkflowSequence && a.WorkflowEventHash == b.WorkflowEventHash && a.RunID == b.RunID && a.CreationEventID == b.CreationEventID && a.AskSequence < b.AskSequence && a.AskEventHash != b.AskEventHash && a.OperationID != b.OperationID && a.ObservationEpochDigest != b.ObservationEpochDigest
}

type GoalDAGParentCapacityEventV1 struct {
	Sequence           uint64                                   `json:"sequence"`
	PreviousHash       string                                   `json:"previous_hash"`
	Kind               string                                   `json:"kind"`
	TaskID             ID                                       `json:"task_id"`
	NodeDigest         string                                   `json:"node_digest"`
	ClaimDigest        string                                   `json:"claim_digest"`
	Observation        *GoalDAGParentCapacityAskV1              `json:"observation,omitempty"`
	ParkedEventHash    string                                   `json:"parked_event_hash,omitempty"`
	At                 time.Time                                `json:"at"`
	EventHash          string                                   `json:"event_hash"`
	SharedOutput       *GoalDAGParentSharedOutputEvidenceV1     `json:"shared_output,omitempty"`
	NativeScope        *GoalDAGParentScopedPermissionEvidenceV1 `json:"native_scope,omitempty"`
	WindowV2           *GoalDAGNativeWindowPolicyV2             `json:"window_v2,omitempty"`
	WindowSelectionV2  *GoalDAGNativeWindowInitialSelectionV2   `json:"window_selection_v2,omitempty"`
	WindowClaimV2      *GoalDAGNativeWindowMemberClaimV2        `json:"window_claim_v2,omitempty"`
	WindowScopeIssueV2 *GoalDAGNativeWindowScopeIssueV2         `json:"window_scope_issue_v2,omitempty"`
	WindowScopeBindV2  *GoalDAGNativeWindowScopeBindV2          `json:"window_scope_bind_v2,omitempty"`
	WindowBirthV2      *GoalDAGNativeWindowBoundBirthV2         `json:"window_birth_v2,omitempty"`
}

func (e GoalDAGParentCapacityEventV1) expectedHash() (string, error) {
	e.EventHash = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-event.v1", e)
}
func goalDAGParentClaimDigestV1(m GoalDAGParentCapacityMandateV1, e GoalDAGParentCapacityEventV1) (string, error) {
	return canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-claim.v1", struct {
		MandateDigest, GraphDigest, NodeDigest string
		TaskID                                 ID
		Sequence                               uint64
		At                                     time.Time
	}{m.MandateDigest, m.GraphDigest, e.NodeDigest, e.TaskID, e.Sequence, e.At})
}

// 仅一个原 Task 行保存完整有限链；容量、资源、预算均由事件回放推导。
type GoalDAGParentCapacityAuthorityV1 struct {
	Version         int                            `json:"version"`
	Mandate         GoalDAGParentCapacityMandateV1 `json:"mandate"`
	OriginUpdatedAt time.Time                      `json:"origin_updated_at"`
	ActivatedAt     time.Time                      `json:"activated_at"`
	Events          []GoalDAGParentCapacityEventV1 `json:"events"`
}
type GoalDAGParentCapacityClaimViewV1 struct {
	TaskID                                       ID
	ClaimDigest, NodeDigest, PhysicalScopeDigest string
	MaxModelRequests                             uint64
	Parked                                       bool
	ParkedEventHash                              string
	LastAsk                                      *GoalDAGParentCapacityAskV1
}
type GoalDAGParentCapacityViewV1 struct {
	ReviewOnly           bool
	HeadDigest           string
	Sequence             uint64
	ActiveSlots          int
	ClaimedModelRequests uint64
	Claims               []GoalDAGParentCapacityClaimViewV1
	SharedOutput         *GoalDAGParentSharedOutputViewV1
	NativeScope          *GoalDAGParentScopedPermissionViewV1        `json:"NativeScope,omitempty"`
	WindowV2             *GoalDAGNativeWindowPolicyV2                `json:"WindowV2,omitempty"`
	WindowSelectionV2    *GoalDAGNativeWindowInitialSelectionV2      `json:"WindowSelectionV2,omitempty"`
	WindowClaimsV2       []GoalDAGNativeWindowClaimObservationV2     `json:"WindowClaimsV2,omitempty"`
	WindowScopeIssueV2   *GoalDAGNativeWindowScopeIssueObservationV2 `json:"WindowScopeIssueV2,omitempty"`
	WindowScopeBindV2    *GoalDAGNativeWindowScopeBindObservationV2  `json:"WindowScopeBindV2,omitempty"`
	WindowBirthV2        *GoalDAGNativeWindowBoundBirthObservationV2 `json:"WindowBirthV2,omitempty"`
}

func (t Task) HasGoalDAGParentAuthorityV1() bool {
	return t.SchemaVersion == GoalDAGParentCapacitySchemaVersionV1 || t.GoalDAGParentAuthority != nil
}
func cloneGoalDAGParentTaskV1(t Task) Task {
	t.Definition.Acceptance = slices.Clone(t.Definition.Acceptance)
	t.Definition.Criteria = contract.CloneAcceptanceCriteria(t.Definition.Criteria)
	t.Progress.Remaining = slices.Clone(t.Progress.Remaining)
	if a := t.GoalDAGParentAuthority; a != nil {
		b := *a
		b.Mandate.Graph, _ = a.Mandate.Graph.Normalize()
		b.Events = slices.Clone(a.Events)
		for i := range b.Events {
			b.Events[i].SharedOutput = cloneGoalDAGParentSharedOutputEvidenceV1(b.Events[i].SharedOutput)
			b.Events[i].NativeScope = cloneGoalDAGParentScopedPermissionEvidenceV1(b.Events[i].NativeScope)
			b.Events[i].WindowV2 = cloneGoalDAGNativeWindowPolicyV2(b.Events[i].WindowV2)
			b.Events[i].WindowSelectionV2 = cloneGoalDAGNativeWindowInitialSelectionV2(b.Events[i].WindowSelectionV2)
			b.Events[i].WindowScopeIssueV2 = cloneGoalDAGNativeWindowScopeIssueV2(b.Events[i].WindowScopeIssueV2)
			b.Events[i].WindowBirthV2 = cloneGoalDAGNativeWindowBoundBirthV2(b.Events[i].WindowBirthV2)
			if x := b.Events[i].WindowScopeBindV2; x != nil {
				q := *x
				b.Events[i].WindowScopeBindV2 = &q
			}
			if c := b.Events[i].WindowClaimV2; c != nil {
				q := *c
				b.Events[i].WindowClaimV2 = &q
			}
			if p := b.Events[i].Observation; p != nil {
				q := *p
				b.Events[i].Observation = &q
			}
		}
		t.GoalDAGParentAuthority = &b
	}
	return t
}
func goalDAGParentOriginalV1(t Task) (Task, error) {
	a := t.GoalDAGParentAuthority
	if t.SchemaVersion != GoalDAGParentCapacitySchemaVersionV1 || a == nil || a.Version != 1 || a.Mandate.Validate() != nil || a.Events == nil || len(a.Events) > GoalDAGParentCapacityMaxEventsV1 || !a.Mandate.active(a.ActivatedAt) || a.ActivatedAt.Sub(a.Mandate.ApprovedAt) > GoalDAGParentCapacityMaxActivationDelayV1 || a.OriginUpdatedAt.IsZero() || a.OriginUpdatedAt.Location() != time.UTC || a.ActivatedAt.Before(a.OriginUpdatedAt) || t.CreatedAt.IsZero() || t.CreatedAt.Location() != time.UTC || a.OriginUpdatedAt.Before(t.CreatedAt) || a.Mandate.ApprovedAt.Before(a.OriginUpdatedAt) || t.State != Active || t.WorkflowBinding != nil || t.Completion != nil || t.Definition.IssueSource != nil || t.GoalAggregateAcceptance != nil || t.WorkerDecisionThroughReviewAcceptance != nil {
		return Task{}, ErrConflict
	}
	p := a.Mandate.Graph
	if p.GoalID != t.ID || p.AcceptanceDigest != t.Definition.AcceptanceDigest || p.GoalRevision > GoalDAGMaxRequestsV1-1-uint64(len(a.Events)) || t.Revision != p.GoalRevision+1+uint64(len(a.Events)) {
		return Task{}, ErrConflict
	}
	prior := cloneGoalDAGParentTaskV1(t)
	prior.SchemaVersion = SchemaVersion
	prior.GoalDAGParentAuthority = nil
	prior.Revision = p.GoalRevision
	prior.UpdatedAt = a.OriginUpdatedAt
	d, e := GoalDAGChildTaskDigestV1(prior)
	if e != nil || d != p.ParentTaskDigest {
		return Task{}, ErrConflict
	}
	required := map[string]bool{}
	for _, c := range prior.Definition.Criteria {
		required[c.ID] = c.Required
	}
	for _, n := range p.Nodes {
		if !goalDAGClaimTaskIDV1.MatchString(string(n.TaskID)) || !required[n.GoalCriterionID] || n.WorkspaceHash == prior.WorkspaceHash || n.PhysicalScopeDigest == p.ParentScopeDigest || n.Definition.ID != "wfl_task_plan_"+string(n.TaskID) || n.Plan.TaskRevision > GoalDAGMaxRequestsV1-2 {
			return Task{}, ErrConflict
		}
	}
	return prior, nil
}
func goalDAGParentReplayV1(t Task) (GoalDAGParentCapacityViewV1, error) {
	var zero GoalDAGParentCapacityViewV1
	if _, e := goalDAGParentOriginalV1(t); e != nil {
		return zero, e
	}
	a := t.GoalDAGParentAuthority
	m := a.Mandate
	p := m.Graph
	nodes := map[ID]GoalDAGNodeV1{}
	for _, n := range p.Nodes {
		nodes[n.TaskID] = n
	}
	claims := map[ID]GoalDAGParentCapacityClaimViewV1{}
	usedPhysical := map[string]bool{}
	usedRuns := map[string]ID{}
	usedCreation := map[string]ID{}
	usedAskHash := map[string]bool{}
	usedOperations := map[[2]string]bool{}
	usedEpochs := map[[2]string]bool{}
	v := GoalDAGParentCapacityViewV1{ReviewOnly: true, HeadDigest: m.MandateDigest}
	last := a.ActivatedAt
	var budget goalDAGParentSharedOutputReplayV1
	var scope goalDAGParentScopedPermissionReplayV1
	for i, e := range a.Events {
		eh, he := e.expectedHash()
		if he != nil || eh != e.EventHash || e.Sequence != uint64(i+1) || e.PreviousHash != v.HeadDigest || !m.active(e.At) || e.At.Before(last) {
			return zero, ErrConflict
		}
		// The original bound6 prefix admits exactly one distinct factual
		// birth7 only. Every older/shadow/legacy mode rejects this marker.
		if v.WindowScopeBindV2 != nil {
			if v.WindowBirthV2 != nil || applyGoalDAGNativeWindowBoundBirthEventV2(t, &v, e) != nil {
				return zero, ErrConflict
			}
			last = e.At
			continue
		}
		if e.WindowBirthV2 != nil || e.Kind == GoalDAGParentNativeWindowBoundBirthConfirmedV2 {
			return zero, ErrConflict
		}
		// P0 window mode is an exclusive declaration, never an old claim.
		if v.WindowSelectionV2 != nil {
			if v.WindowScopeIssueV2 != nil {
				if applyGoalDAGNativeWindowScopeBindEventV2(t, &v, e) != nil {
					return zero, ErrConflict
				}
				last = e.At
				continue
			}
			if e.WindowScopeBindV2 != nil || e.Kind == GoalDAGParentNativeWindowScopeBoundV2 {
				return zero, ErrConflict
			}
			if e.WindowScopeIssueV2 != nil || e.Kind == GoalDAGParentNativeWindowScopeIssueIntentV2 {
				if applyGoalDAGNativeWindowScopeIssueEventV2(t, &v, e) != nil {
					return zero, ErrConflict
				}
			} else if applyGoalDAGNativeWindowClaimEventV2(t, &v, e) != nil {
				return zero, ErrConflict
			}
			last = e.At
			continue
		}
		// All existing mode branches reject this new payload, even if the event
		// discriminator is forged as a legacy, declaration or selection kind.
		if e.WindowScopeIssueV2 != nil || e.Kind == GoalDAGParentNativeWindowScopeIssueIntentV2 || e.WindowScopeBindV2 != nil || e.Kind == GoalDAGParentNativeWindowScopeBoundV2 {
			return zero, ErrConflict
		}
		if e.WindowClaimV2 != nil || e.Kind == GoalDAGParentNativeWindowClaimedV2 {
			return zero, ErrConflict
		}
		if v.WindowV2 != nil {
			if i != 1 || validateGoalDAGNativeWindowInitialSelectionEventV2(t, e) != nil {
				return zero, ErrConflict
			}
			v.WindowSelectionV2 = cloneGoalDAGNativeWindowInitialSelectionV2(e.WindowSelectionV2)
			v.Sequence = e.Sequence
			v.HeadDigest = e.EventHash
			last = e.At
			continue
		}
		if e.WindowSelectionV2 != nil || e.Kind == GoalDAGParentNativeWindowInitialSelectedV2 {
			return zero, ErrConflict
		}
		if e.WindowV2 != nil || e.Kind == GoalDAGParentNativeWindowDeclaredV2 {
			if i != 0 || validateGoalDAGWindowDeclarationEventV2(t, e) != nil {
				return zero, ErrConflict
			}
			v.WindowV2 = cloneGoalDAGNativeWindowPolicyV2(e.WindowV2)
			v.Sequence = e.Sequence
			v.HeadDigest = e.EventHash
			last = e.At
			continue
		}
		if isGoalDAGParentScopedPermissionKindV1(e.Kind) {
			if scope.apply(m, e, a.Events[:i], claims, &budget) != nil || budget.checkSlots(m, e.Sequence, claims) != nil || scope.checkSlots(m, e.Sequence, claims, &budget) != nil {
				return zero, ErrConflict
			}
			v.Sequence = e.Sequence
			v.HeadDigest = e.EventHash
			last = e.At
			continue
		}
		if isGoalDAGParentSharedOutputKindV1(e.Kind) {
			if !scope.permitsBudgetEvent(m, e, &budget, claims) || budget.apply(m, e, claims) != nil || budget.checkSlots(m, e.Sequence, claims) != nil || budget.checkTailEvent(e) != nil || scope.checkSlots(m, e.Sequence, claims, &budget) != nil {
				return zero, ErrConflict
			}
			v.Sequence = e.Sequence
			v.HeadDigest = e.EventHash
			last = e.At
			continue
		}
		if e.SharedOutput != nil || !budget.permitsCapacityEvent(e) || !scope.permitsCapacityEvent(e, &budget) {
			return zero, ErrConflict
		}
		n, ok := nodes[e.TaskID]
		nd, de := n.Digest()
		if !ok || de != nil || e.NodeDigest != nd {
			return zero, ErrConflict
		}
		c, claimed := claims[e.TaskID]
		switch e.Kind {
		case GoalDAGParentCapacityClaimV1:
			d, ce := goalDAGParentClaimDigestV1(m, e)
			if ce != nil || e.ClaimDigest != d || claimed || len(n.DependsOn) != 0 || usedPhysical[n.PhysicalScopeDigest] || v.ActiveSlots >= p.MaxParallel || n.MaxModelRequests > p.TotalMaxModelRequests-v.ClaimedModelRequests || e.Observation != nil || e.ParkedEventHash != "" {
				return zero, ErrConflict
			}
			c = GoalDAGParentCapacityClaimViewV1{TaskID: e.TaskID, ClaimDigest: e.ClaimDigest, NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, MaxModelRequests: n.MaxModelRequests}
			usedPhysical[n.PhysicalScopeDigest] = true
			v.ActiveSlots++
			v.ClaimedModelRequests += n.MaxModelRequests
		case GoalDAGParentCapacityParkV1:
			ask := e.Observation
			if !claimed || c.Parked || e.ClaimDigest != c.ClaimDigest || e.ParkedEventHash != "" || !ask.valid(n, c.ClaimDigest) || usedAskHash[ask.AskEventHash] || usedOperations[[2]string{ask.RunID, ask.OperationID}] || usedEpochs[[2]string{ask.RunID, ask.ObservationEpochDigest}] || (usedRuns[ask.RunID] != "" && usedRuns[ask.RunID] != e.TaskID) || (usedCreation[ask.CreationEventID] != "" && usedCreation[ask.CreationEventID] != e.TaskID) || (c.LastAsk != nil && !goalDAGParentLaterAskV1(c.LastAsk, ask)) {
				return zero, ErrConflict
			}
			q := *ask
			c.LastAsk = &q
			c.Parked = true
			c.ParkedEventHash = e.EventHash
			v.ActiveSlots--
			usedAskHash[q.AskEventHash] = true
			usedOperations[[2]string{q.RunID, q.OperationID}] = true
			usedEpochs[[2]string{q.RunID, q.ObservationEpochDigest}] = true
			usedRuns[q.RunID] = e.TaskID
			usedCreation[q.CreationEventID] = e.TaskID
		case GoalDAGParentCapacityReacquireV1:
			ask := e.Observation
			if !claimed || !c.Parked || e.ClaimDigest != c.ClaimDigest || e.ParkedEventHash != c.ParkedEventHash || !ask.valid(n, c.ClaimDigest) || !goalDAGParentSameAskV1(c.LastAsk, ask) || c.LastAsk.ObservationEpochDigest == ask.ObservationEpochDigest || usedEpochs[[2]string{ask.RunID, ask.ObservationEpochDigest}] || v.ActiveSlots >= p.MaxParallel {
				return zero, ErrConflict
			}
			q := *ask
			c.LastAsk = &q
			c.Parked = false
			c.ParkedEventHash = ""
			usedEpochs[[2]string{q.RunID, q.ObservationEpochDigest}] = true
			v.ActiveSlots++
		default:
			return zero, ErrConflict
		}
		claims[e.TaskID] = c
		v.Sequence = e.Sequence
		v.HeadDigest = e.EventHash
		last = e.At
		if budget.checkSlots(m, e.Sequence, claims) != nil || budget.checkTailEvent(e) != nil || scope.checkSlots(m, e.Sequence, claims, &budget) != nil || scope.checkCapacityTailEvent(e) != nil {
			return zero, ErrConflict
		}
	}
	if budget.view.Issued {
		if budget.checkRow(t, v.Sequence) != nil {
			return zero, ErrConflict
		}
		v.SharedOutput = &budget.view
	}
	if scope.view != nil {
		if scope.checkRow(t, v.Sequence, &budget) != nil {
			return zero, ErrConflict
		}
		v.NativeScope = scope.view
	}
	if !t.UpdatedAt.Equal(last) || t.UpdatedAt.Location() != time.UTC {
		return zero, ErrConflict
	}
	for _, n := range p.Nodes {
		if c, ok := claims[n.TaskID]; ok {
			v.Claims = append(v.Claims, c)
		}
	}
	return v, nil
}
func validateGoalDAGParentAuthorityV1(t Task) error { _, e := goalDAGParentReplayV1(t); return e }

// Pure candidate helpers. No disk, authenticated native proof, or live permit.
func ActivateGoalDAGParentCapacityV1(prior Task, m GoalDAGParentCapacityMandateV1, at time.Time) (Task, error) {
	d, e := GoalDAGChildTaskDigestV1(prior)
	if e != nil || m.Validate() != nil || !m.active(at) || m.Graph.ParentTaskDigest != d || m.Graph.GoalID != prior.ID || m.Graph.GoalRevision != prior.Revision {
		return Task{}, ErrConflict
	}
	next := cloneGoalDAGParentTaskV1(prior)
	m.Graph, _ = m.Graph.Normalize()
	next.SchemaVersion = GoalDAGParentCapacitySchemaVersionV1
	next.Revision++
	next.UpdatedAt = at
	next.GoalDAGParentAuthority = &GoalDAGParentCapacityAuthorityV1{Version: 1, Mandate: m, OriginUpdatedAt: prior.UpdatedAt, ActivatedAt: at, Events: []GoalDAGParentCapacityEventV1{}}
	if next.ValidateSchema() != nil {
		return Task{}, ErrConflict
	}
	return next, nil
}
func ReadGoalDAGParentCapacityV1(t Task) (GoalDAGParentCapacityViewV1, error) {
	return goalDAGParentReplayV1(t)
}
func OriginalGoalDAGParentCapacityTaskV1(t Task) (Task, error) {
	if t.ValidateSchema() != nil {
		return Task{}, ErrConflict
	}
	return goalDAGParentOriginalV1(t)
}
func AdvanceGoalDAGParentCapacityV1(prior Task, expectedHead, kind string, id ID, obs *GoalDAGParentCapacityAskV1, at time.Time) (Task, error) {
	v, e := goalDAGParentReplayV1(prior)
	if e != nil || v.WindowV2 != nil || v.HeadDigest != expectedHead || v.Sequence >= GoalDAGParentCapacityMaxEventsV1 || prior.Revision >= GoalDAGMaxRequestsV1 || !prior.GoalDAGParentAuthority.Mandate.active(at) {
		return Task{}, ErrConflict
	}
	m := prior.GoalDAGParentAuthority.Mandate
	var n GoalDAGNodeV1
	for _, row := range m.Graph.Nodes {
		if row.TaskID == id {
			n = row
			break
		}
	}
	if n.TaskID == "" {
		return Task{}, ErrConflict
	}
	nd, e := n.Digest()
	if e != nil {
		return Task{}, e
	}
	row := GoalDAGParentCapacityEventV1{Sequence: v.Sequence + 1, PreviousHash: v.HeadDigest, Kind: kind, TaskID: id, NodeDigest: nd, At: at}
	if obs != nil {
		q := *obs
		row.Observation = &q
	}
	if kind == GoalDAGParentCapacityClaimV1 {
		row.ClaimDigest, e = goalDAGParentClaimDigestV1(m, row)
		if e != nil {
			return Task{}, e
		}
	} else {
		for _, c := range v.Claims {
			if c.TaskID == id {
				row.ClaimDigest = c.ClaimDigest
				if kind == GoalDAGParentCapacityReacquireV1 {
					row.ParkedEventHash = c.ParkedEventHash
				}
				break
			}
		}
	}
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

// Dedicated storage will rederive the exact candidate against the canonical
// prior row inside one original Task CAS, including absence of assignments.
func ValidateGoalDAGParentCapacityTransitionV1(prior, next Task, assigned bool) error {
	if assigned || hasGoalDAGNativeWindowDeclarationV2(prior) || hasGoalDAGNativeWindowDeclarationV2(next) || !next.HasGoalDAGParentAuthorityV1() || next.ValidateSchema() != nil || prior.ID != next.ID || prior.Revision >= GoalDAGMaxRequestsV1 || prior.Revision+1 != next.Revision {
		return ErrConflict
	}
	var want Task
	var e error
	if !prior.HasGoalDAGParentAuthorityV1() {
		want, e = ActivateGoalDAGParentCapacityV1(prior, next.GoalDAGParentAuthority.Mandate, next.UpdatedAt)
	} else {
		v, ve := goalDAGParentReplayV1(prior)
		if ve != nil || len(next.GoalDAGParentAuthority.Events) != len(prior.GoalDAGParentAuthority.Events)+1 {
			return ErrConflict
		}
		tail := next.GoalDAGParentAuthority.Events[len(next.GoalDAGParentAuthority.Events)-1]
		if isGoalDAGParentScopedPermissionKindV1(tail.Kind) {
			if tail.NativeScope == nil {
				return ErrConflict
			}
			want, e = AdvanceGoalDAGParentScopedPermissionV1(prior, v.HeadDigest, tail.Kind, *tail.NativeScope, tail.At)
		} else if isGoalDAGParentSharedOutputKindV1(tail.Kind) {
			if tail.SharedOutput == nil {
				return ErrConflict
			}
			want, e = AdvanceGoalDAGParentSharedOutputV1(prior, v.HeadDigest, tail.Kind, *tail.SharedOutput, tail.At)
		} else {
			want, e = AdvanceGoalDAGParentCapacityV1(prior, v.HeadDigest, tail.Kind, tail.TaskID, tail.Observation, tail.At)
		}
	}
	if e != nil || !reflect.DeepEqual(want, next) {
		return ErrConflict
	}
	return nil
}
