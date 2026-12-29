// Native Window birth is a factual transition on the original parent row.
// Child state and ledger existence require an independently authenticated,
// live App owner. This pure contract grants neither dispatch nor acceptance.
package task

import (
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const GoalDAGParentNativeWindowBoundBirthConfirmedV2 = "native_window_bound_birth_confirmed_v2"

// This MVP is the original native declaration/selection/two claims/issue/bind
// prefix (bound6), then exactly one all-born evidence event. It deliberately
// does not reinterpret the B315 shadow history or any V1 cohort.
type GoalDAGNativeWindowBoundChildBirthV2 struct {
	TaskID                                                               ID
	NodeDigest, PlanDigest, PhysicalScopeDigest                          string
	MaxModelRequests                                                     uint64
	ClaimSequence                                                        uint64
	ClaimDigest, ClaimEventHash                                          string
	WindowMemberSelectionDigest, ChildPreparedSelectionDigest            string
	WorkerCoordinateDigest, ReviewerCoordinateDigest                     string
	OriginalChildUpdatedAt                                               time.Time
	Attachment                                                           GoalDAGClaimAttachmentV1
	AttachedRevision                                                     uint64
	AttachedTaskDigest, AttachedBindingDigest                            string
	WorkflowID                                                           string
	WorkflowStartedSequence                                              uint64
	WorkflowStartedEventID, WorkflowStartedHash                          string
	WorkflowStartedAt                                                    time.Time
	RunCreatedSequence, RunStartedSequence                               uint64
	RunCreatedEventID, RunStartedEventID, RunCreatedHash, RunStartedHash string
	RunCreatedAt, RunStartedAt                                           time.Time
	PermissionRouteDigest                                                string
}

type GoalDAGNativeWindowBoundBirthV2 struct {
	Version                                                               int
	ParentID                                                              ID
	PriorParentRevision, PriorParentSequence, WindowOrdinal               uint64
	PriorParentHead, PolicyDigest, GraphDigest, MandateDigest             string
	SelectionDigest, SelectionEventHash, RosterDigest, ScopeAnchorDigest  string
	IssueDigest, IssueEventHash, BindDigest, BindEventHash                string
	GrantDigest, ScopeKey, ScopePinDigest                                 string
	GenesisHead                                                           contract.ScopedPermissionHeadV1
	ExistingOwedEvents, AdditionalOwedScopeEvents, RemainingEventCapacity uint64
	Children                                                              []GoalDAGNativeWindowBoundChildBirthV2
	ConfirmedAt                                                           time.Time
	Digest                                                                string
}

type GoalDAGNativeWindowBoundBirthObservationV2 struct {
	Birth     GoalDAGNativeWindowBoundBirthV2
	EventHash string
}

func (b GoalDAGNativeWindowBoundBirthV2) ExpectedDigest() (string, error) {
	b.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-bound-birth.v2", b)
}
func cloneGoalDAGNativeWindowBoundBirthV2(b *GoalDAGNativeWindowBoundBirthV2) *GoalDAGNativeWindowBoundBirthV2 {
	if b == nil {
		return nil
	}
	q := *b
	q.Children = slices.Clone(b.Children)
	for i := range q.Children {
		a := &q.Children[i].Attachment
		if a.WindowV2 != nil {
			x := *a.WindowV2
			x.ReviewerMember = x.ReviewerMember.clone()
			a.WindowV2 = &x
		}
	}
	return &q
}

// Compare the complete reviewed child attachment's factual metadata with the
// independent original parent-derived node, role, claim and child anchor.
// Opaque attached/artifact/Run hashes remain commitments, not origin proof.
func nativeWindowBoundChildBirthValidV2(parent Task, head string, c GoalDAGNativeWindowBoundChildBirthV2, at time.Time, used map[string]bool) bool {
	facts, e := deriveGoalDAGNativeWindowPreparedFactsV2(parent, head, c.TaskID, c.Attachment.PreparedUpdatedAt)
	if e != nil {
		return false
	}
	n, a, claim := facts.Node, facts.Anchor, facts.Claim
	m := parent.GoalDAGParentAuthority.Mandate
	nd, ne := n.Digest()
	sd, se := nativeWindowMemberSelectionDigestV2(claim.Claim.PolicyDigest, claim.Claim.SelectionDigest, claim.Claim.Digest, claim.EventHash, a.NativeCoordinateDigest)
	if ne != nil || se != nil || c.NodeDigest != nd || c.PlanDigest != n.Plan.Digest || c.PhysicalScopeDigest != n.PhysicalScopeDigest || c.MaxModelRequests != n.MaxModelRequests ||
		c.ClaimSequence != a.ClaimSequence || c.ClaimDigest != claim.Claim.Digest || c.ClaimEventHash != claim.EventHash ||
		c.WindowMemberSelectionDigest != sd || c.ChildPreparedSelectionDigest != a.SelectionDigest || sd == a.SelectionDigest ||
		c.WorkerCoordinateDigest != a.NativeCoordinateDigest || c.ReviewerCoordinateDigest != claim.Claim.ReviewerCoordinateDigest ||
		c.AttachedRevision != n.Plan.TaskRevision+2 || c.WorkflowID != GoalDAGClaimWorkflowIDV1(claim.Claim.Digest) || c.OriginalChildUpdatedAt.IsZero() || c.OriginalChildUpdatedAt.Location() != time.UTC ||
		c.OriginalChildUpdatedAt.After(a.PreparedAt) || c.AttachedTaskDigest == n.TaskDigest || c.AttachedTaskDigest == c.Attachment.PreparedTaskDigest || c.AttachedBindingDigest == c.Attachment.BindingDigest {
		return false
	}
	// Use only parent-derived values in the attachment's structural check.
	// OriginalChildUpdatedAt as supplied evidence is not independently
	// authenticated here; App must verify the original Task digest and row.
	d := GoalDAGClaimBindingV1{GoalID: m.Graph.GoalID, GoalRevision: m.Graph.GoalRevision, GraphDigest: m.GraphDigest, GrantDigest: m.MandateDigest,
		NodeDigest: nd, ClaimDigest: claim.Claim.Digest, GoalCriterionID: n.GoalCriterionID, ChildCriterionID: n.ChildCriterionID,
		ChildTaskID: n.TaskID, ChildTaskRevision: n.Plan.TaskRevision, ChildTaskDigest: n.TaskDigest, ChildUpdatedAt: c.OriginalChildUpdatedAt,
		ChildWorkspaceHash: n.WorkspaceHash, ChildPhysicalScopeDigest: n.PhysicalScopeDigest, PlanDigest: n.Plan.Digest, MaxModelRequests: n.MaxModelRequests, NativeParent: &a}
	if !c.Attachment.valid(&d) || c.Attachment.WindowV2 == nil || !reflect.DeepEqual(c.Attachment.WindowV2.ReviewerMember, facts.Reviewer) {
		return false
	}
	// Attachment uses CreatedAt as Attached.UpdatedAt. No Worker birth
	// may precede it or its exact Workflow StepStarted event.
	if c.WorkflowStartedSequence != 2 || !goalDAGAttachWorkflowEventIDV1.MatchString(c.WorkflowStartedEventID) || c.WorkflowStartedEventID == c.Attachment.CreatedEventID ||
		c.RunCreatedSequence != 1 || c.RunStartedSequence != 2 || c.RunCreatedEventID != a.Worker.CreationEventID ||
		!goalDAGAttachCreationIDV1.MatchString(c.RunStartedEventID) || c.RunStartedEventID == c.RunCreatedEventID ||
		c.WorkflowStartedAt.Location() != time.UTC || c.RunCreatedAt.Location() != time.UTC || c.RunStartedAt.Location() != time.UTC ||
		c.WorkflowStartedAt.Before(c.Attachment.CreatedAt) || c.RunCreatedAt.Before(c.WorkflowStartedAt) || c.RunStartedAt.Before(c.RunCreatedAt) ||
		at.Before(c.RunStartedAt) || !at.Before(a.ExpiresAt) {
		return false
	}
	for _, h := range []string{c.Attachment.PreparedTaskDigest, c.Attachment.BindingDigest, "sha256:" + c.Attachment.CreatedEventHash, c.Attachment.CreatedMarkerDigest,
		c.AttachedTaskDigest, c.AttachedBindingDigest, c.WorkflowStartedHash, c.RunCreatedHash, c.RunStartedHash, c.PermissionRouteDigest, c.WindowMemberSelectionDigest, c.ChildPreparedSelectionDigest} {
		if !contract.ValidEvidenceDigest(h) || used[h] {
			return false
		}
		used[h] = true
	}
	for _, id := range []string{c.Attachment.CreatedEventID, c.WorkflowStartedEventID, a.Worker.RunID, a.Worker.SessionID, c.RunCreatedEventID, c.RunStartedEventID,
		facts.Reviewer.Subject.RunID, facts.Reviewer.Subject.SessionID, facts.Reviewer.CreationEventID} {
		if id == "" || used[id] {
			return false
		}
		used[id] = true
	}
	return true
}

func PreviewGoalDAGNativeWindowBoundBirthV2(parent Task, head string, children []GoalDAGNativeWindowBoundChildBirthV2, at time.Time) (GoalDAGNativeWindowBoundBirthV2, error) {
	var zero GoalDAGNativeWindowBoundBirthV2
	v, e := ReadGoalDAGParentCapacityV1(parent)
	a := parent.GoalDAGParentAuthority
	if e != nil || a == nil || v.WindowV2 == nil || v.WindowSelectionV2 == nil || v.WindowScopeIssueV2 == nil || v.WindowScopeBindV2 == nil || v.WindowBirthV2 != nil ||
		!v.ReviewOnly || v.NativeScope != nil || v.SharedOutput != nil || len(v.Claims) != 0 || v.HeadDigest != head ||
		v.Sequence != 6 || len(a.Events) != 6 || len(v.WindowSelectionV2.Nodes) != 2 || len(v.WindowClaimsV2) != 2 || v.ActiveSlots != 2 || len(children) != 2 ||
		at.Location() != time.UTC || at.Before(parent.UpdatedAt) || at.Sub(parent.UpdatedAt) > GoalDAGParentCapacityMaxActivationDelayV1 || !a.Mandate.active(at) || !v.WindowV2.active(at) {
		return zero, ErrConflict
	}
	issue, bind := v.WindowScopeIssueV2.Issue, v.WindowScopeBindV2.Bind
	if v.WindowScopeBindV2.EventHash != head || bind.PriorParentSequence+1 != v.Sequence || bind.PriorParentRevision+1 != parent.Revision ||
		bind.ExistingOwedEvents != uint64(len(children))+1 || issue.AdditionalOwedScopeEvents == 0 || bind.AdditionalOwedScopeEvents != issue.AdditionalOwedScopeEvents-1 ||
		!issue.Grant.Review.ActiveAt(at) || !GoalDAGNativeWindowScopeIssueCurrentV2(issue, at) {
		return zero, ErrConflict
	}
	snap, e := contract.ProjectScopedPermissionLedgerV1(issue.Grant, nil)
	pin, pe := GoalDAGNativeScopedPermissionPinDigestV1(bind.Pin, issue.Grant)
	if e != nil || pe != nil || bind.GenesisHead.Sequence != 0 || snap.Head != bind.GenesisHead || snap.Usage != (contract.ScopedPermissionUsageV1{}) {
		return zero, ErrConflict
	}
	used := map[string]bool{}
	for i, c := range children {
		// Parent selection and claims are the actual deterministic sorted
		// original initial selection, not a caller-supplied subset/order.
		if c.TaskID != v.WindowSelectionV2.Nodes[i].TaskID || c.TaskID != v.WindowClaimsV2[i].Claim.TaskID || i > 0 && children[i-1].TaskID >= c.TaskID ||
			!nativeWindowBoundChildBirthValidV2(parent, head, c, at, used) {
			return zero, ErrConflict
		}
	}
	out := GoalDAGNativeWindowBoundBirthV2{Version: 2, ParentID: parent.ID, PriorParentRevision: parent.Revision, PriorParentSequence: v.Sequence, WindowOrdinal: bind.WindowOrdinal,
		PriorParentHead: head, PolicyDigest: bind.PolicyDigest, GraphDigest: bind.GraphDigest, MandateDigest: bind.MandateDigest, SelectionDigest: bind.SelectionDigest, SelectionEventHash: bind.SelectionEventHash,
		RosterDigest: bind.RosterDigest, ScopeAnchorDigest: bind.ScopeAnchorDigest, IssueDigest: bind.IssueDigest, IssueEventHash: bind.IssueEventHash,
		BindDigest: bind.Digest, BindEventHash: head, GrantDigest: bind.GrantDigest, ScopeKey: bind.ScopeKey, ScopePinDigest: pin, GenesisHead: bind.GenesisHead,
		ExistingOwedEvents: bind.ExistingOwedEvents - 1, AdditionalOwedScopeEvents: bind.AdditionalOwedScopeEvents, RemainingEventCapacity: bind.RemainingEventCapacity, Children: children, ConfirmedAt: at}
	total := v.Sequence + 1 + out.ExistingOwedEvents + out.AdditionalOwedScopeEvents
	if total > GoalDAGParentCapacityMaxEventsV1 || total-1 > v.WindowV2.MaxEvents || parent.Revision+1+out.ExistingOwedEvents+out.AdditionalOwedScopeEvents > GoalDAGMaxRequestsV1 {
		return zero, ErrConflict
	}
	out.Digest, e = out.ExpectedDigest()
	if e != nil {
		return zero, e
	}
	raw, e := canonicaljson.Marshal(out)
	if e != nil || len(raw) > 32<<10 {
		return zero, ErrConflict
	}
	return *cloneGoalDAGNativeWindowBoundBirthV2(&out), nil
}

func applyGoalDAGNativeWindowBoundBirthEventV2(t Task, v *GoalDAGParentCapacityViewV1, row GoalDAGParentCapacityEventV1) error {
	a := t.GoalDAGParentAuthority
	if a == nil || len(a.Events) != int(v.Sequence+1) || v.WindowBirthV2 != nil || v.WindowScopeBindV2 == nil || row.Kind != GoalDAGParentNativeWindowBoundBirthConfirmedV2 || row.WindowBirthV2 == nil ||
		row.WindowScopeIssueV2 != nil || row.WindowScopeBindV2 != nil || row.WindowClaimV2 != nil || row.WindowSelectionV2 != nil || row.WindowV2 != nil ||
		row.TaskID != "" || row.NodeDigest != "" || row.ClaimDigest != "" || row.Observation != nil || row.ParkedEventHash != "" || row.NativeScope != nil || row.SharedOutput != nil {
		return ErrConflict
	}
	prior := cloneGoalDAGParentTaskV1(t)
	prior.Revision = a.Mandate.Graph.GoalRevision + 1 + v.Sequence
	prior.UpdatedAt = a.Events[v.Sequence-1].At
	prior.GoalDAGParentAuthority.Events = prior.GoalDAGParentAuthority.Events[:v.Sequence]
	want, e := PreviewGoalDAGNativeWindowBoundBirthV2(prior, v.HeadDigest, row.WindowBirthV2.Children, row.At)
	if e != nil || !reflect.DeepEqual(want, *row.WindowBirthV2) {
		return ErrConflict
	}
	v.WindowBirthV2 = &GoalDAGNativeWindowBoundBirthObservationV2{Birth: want, EventHash: row.EventHash}
	v.Sequence = row.Sequence
	v.HeadDigest = row.EventHash
	return nil
}

func ConfirmGoalDAGNativeWindowBoundBirthV2(prior Task, head string, birth GoalDAGNativeWindowBoundBirthV2, at time.Time) (Task, error) {
	want, e := PreviewGoalDAGNativeWindowBoundBirthV2(prior, head, birth.Children, at)
	if e != nil || !reflect.DeepEqual(want, birth) || prior.Revision >= GoalDAGMaxRequestsV1 {
		return Task{}, ErrConflict
	}
	row := GoalDAGParentCapacityEventV1{Sequence: want.PriorParentSequence + 1, PreviousHash: head, Kind: GoalDAGParentNativeWindowBoundBirthConfirmedV2, At: at, WindowBirthV2: &want}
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
func ValidateGoalDAGNativeWindowBoundBirthTransitionV2(prior, next Task, assigned bool) error {
	if assigned || prior.ID != next.ID || next.ValidateSchema() != nil || next.GoalDAGParentAuthority == nil || len(next.GoalDAGParentAuthority.Events) != 7 {
		return ErrConflict
	}
	row := next.GoalDAGParentAuthority.Events[6]
	if row.WindowBirthV2 == nil {
		return ErrConflict
	}
	want, e := ConfirmGoalDAGNativeWindowBoundBirthV2(prior, row.PreviousHash, *row.WindowBirthV2, row.At)
	if e != nil || !reflect.DeepEqual(want, next) {
		return ErrConflict
	}
	return nil
}
