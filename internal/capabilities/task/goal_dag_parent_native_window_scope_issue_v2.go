package task

import (
	"encoding/json"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const GoalDAGParentNativeWindowScopeIssueIntentV2 = "native_window_scope_issue_intent_v2"

// One original parent-chain factual issue intent. The contract Grant is
// structurally validated evidence supplied by a future owner. It is NOT an
// authenticated human grant or physical permission. Current App entry is
// deliberately absent; no ledger, child or effect can follow this record.
type GoalDAGNativeWindowScopeIssueV2 struct {
	Version                                                               int
	ParentID                                                              ID
	PriorParentRevision, PriorParentSequence, WindowOrdinal               uint64
	PriorParentHead, PolicyDigest, GraphDigest, MandateDigest             string
	SelectionDigest, SelectionEventHash, RosterDigest, ScopeAnchorDigest  string
	Grant                                                                 contract.ScopedPermissionGrantV1
	GrantDigest, ScopeKey                                                 string
	ExistingOwedEvents, AdditionalOwedScopeEvents, RemainingEventCapacity uint64
	IntentAt                                                              time.Time
	Digest                                                                string
}
type GoalDAGNativeWindowScopeIssueObservationV2 struct {
	Issue     GoalDAGNativeWindowScopeIssueV2
	EventHash string
}

func cloneGoalDAGNativeWindowScopeIssueV2(v *GoalDAGNativeWindowScopeIssueV2) *GoalDAGNativeWindowScopeIssueV2 {
	if v == nil {
		return nil
	}
	q := *v
	q.Grant.Review.Subjects = slices.Clone(v.Grant.Review.Subjects)
	q.Grant.Review.PatchRoots = slices.Clone(v.Grant.Review.PatchRoots)
	q.Grant.Review.Programs = slices.Clone(v.Grant.Review.Programs)
	return &q
}
func (v GoalDAGNativeWindowScopeIssueV2) ExpectedDigest() (string, error) {
	v.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-scope-issue-intent.v2", v)
}

// The verified historical declaration remains immutable. A fresh issue
// intent additionally binds original scope-review and approval age, not
// their sum. This check is repeated at every native CAS barrier; no physical
// owner or principal is inferred by the domain.
func GoalDAGNativeWindowScopeIssueCurrentV2(v GoalDAGNativeWindowScopeIssueV2, now time.Time) bool {
	g := v.Grant
	return now.Location() == time.UTC && !v.IntentAt.IsZero() && v.IntentAt.Location() == time.UTC && !now.Before(v.IntentAt) && now.Sub(v.IntentAt) <= GoalDAGParentCapacityMaxActivationDelayV1 && g.Validate() == nil && g.Review.ActiveAt(now) && !now.Before(g.ApprovedAt) && now.Sub(g.ApprovedAt) <= GoalDAGParentCapacityMaxActivationDelayV1 && now.Sub(g.Review.IssuedAt) <= GoalDAGParentCapacityMaxActivationDelayV1
}

// The same original contract's ScopeKey() is used without any new window
// namespace. The actual local owner, UID, principal and physical absence of
// that original Goal-wide ledger must later be verified by the private App
// owner before a production route can invoke this factual CAS.
func PreviewGoalDAGNativeWindowScopeIssueV2(parent Task, head string, g contract.ScopedPermissionGrantV1, at time.Time) (GoalDAGNativeWindowScopeIssueV2, error) {
	var zero GoalDAGNativeWindowScopeIssueV2
	v, e := ReadGoalDAGParentCapacityV1(parent)
	if e != nil || v.WindowScopeIssueV2 != nil || v.WindowV2 == nil || v.WindowSelectionV2 == nil || v.HeadDigest != head || g.Validate() != nil || g.Review.Mode != contract.ScopedPermissionSmartV1 || at.Before(parent.UpdatedAt) {
		return zero, ErrConflict
	}
	r, e := PreviewGoalDAGNativeWindowSelectedRosterV2(parent, head, at)
	if e != nil {
		return zero, ErrConflict
	}
	f, e := PreviewGoalDAGNativeWindowScopeFeasibilityV2(parent, head, r, g.Review.Budget, g.Review.IssuedAt, g.Review.ExpiresAt)
	if e != nil || g.Review.ScopeKind != f.ScopeKind || g.Review.ScopeID != f.ScopeID || g.Review.ScopeRevision != f.ScopeRevision || g.Review.ScopeAnchorDigest != f.ScopeAnchorDigest || !reflect.DeepEqual(g.Review.Subjects, f.Subjects) || !reflect.DeepEqual(g.Review.PatchRoots, f.PatchRoots) || len(g.Review.Programs) != 0 {
		return zero, ErrConflict
	}
	for _, d := range []string{r.OriginalApprovalReceiptDigest, r.PolicyApprovalReceiptDigest, r.PolicyDigest, r.GraphDigest, r.MandateDigest, r.Digest, f.ScopeAnchorDigest, g.ReviewDigest} {
		if g.ConsentProofDigest == d {
			return zero, ErrConflict
		}
	}
	gd, e := g.Digest()
	key, ke := g.ScopeKey()
	raw, re := contract.EncodeScopedPermissionGrantV1(g)
	if e != nil || ke != nil || re != nil || len(raw) > nativeScopeMaxGrantEventBytesV1 {
		return zero, ErrConflict
	}
	out := GoalDAGNativeWindowScopeIssueV2{Version: 2, ParentID: parent.ID, PriorParentRevision: parent.Revision, PriorParentSequence: v.Sequence, WindowOrdinal: r.WindowOrdinal, PriorParentHead: head, PolicyDigest: r.PolicyDigest, GraphDigest: r.GraphDigest, MandateDigest: r.MandateDigest, SelectionDigest: r.SelectionDigest, SelectionEventHash: r.SelectionEventHash, RosterDigest: r.Digest, ScopeAnchorDigest: f.ScopeAnchorDigest, Grant: g, GrantDigest: gd, ScopeKey: key, ExistingOwedEvents: f.ExistingOwedEvents, AdditionalOwedScopeEvents: f.AdditionalRequiredEvents - 1, RemainingEventCapacity: f.RemainingEventCapacity, IntentAt: at}
	if !GoalDAGNativeWindowScopeIssueCurrentV2(out, at) {
		return zero, ErrConflict
	}
	out.Digest, e = out.ExpectedDigest()
	if e != nil {
		return zero, e
	}
	return *cloneGoalDAGNativeWindowScopeIssueV2(&out), nil
}

func applyGoalDAGNativeWindowScopeIssueEventV2(t Task, v *GoalDAGParentCapacityViewV1, row GoalDAGParentCapacityEventV1) error {
	a := t.GoalDAGParentAuthority
	if a == nil || len(a.Events) < int(v.Sequence+1) || !reflect.DeepEqual(a.Events[v.Sequence], row) || row.WindowScopeBindV2 != nil || v.WindowScopeIssueV2 != nil || row.Kind != GoalDAGParentNativeWindowScopeIssueIntentV2 || row.WindowScopeIssueV2 == nil || row.WindowV2 != nil || row.WindowSelectionV2 != nil || row.WindowClaimV2 != nil || row.TaskID != "" || row.NodeDigest != "" || row.ClaimDigest != "" || row.Observation != nil || row.ParkedEventHash != "" || row.NativeScope != nil || row.SharedOutput != nil {
		return ErrConflict
	}
	raw, e := json.Marshal(row)
	if e != nil || len(raw) > nativeScopeMaxGrantEventBytesV1+nativeScopeMaxBudgetEventBytesV1 {
		return ErrConflict
	}
	// Reconstruct only the exact already-validated original prefix. No cold
	// physical source or authority is inferred from this native replay.
	prior := cloneGoalDAGParentTaskV1(t)
	prior.Revision = a.Mandate.Graph.GoalRevision + 1 + v.Sequence
	prior.UpdatedAt = a.Events[v.Sequence-1].At
	prior.GoalDAGParentAuthority.Events = prior.GoalDAGParentAuthority.Events[:v.Sequence]
	want, e := PreviewGoalDAGNativeWindowScopeIssueV2(prior, v.HeadDigest, row.WindowScopeIssueV2.Grant, row.At)
	if e != nil || !reflect.DeepEqual(want, *row.WindowScopeIssueV2) {
		return ErrConflict
	}
	v.WindowScopeIssueV2 = &GoalDAGNativeWindowScopeIssueObservationV2{Issue: *cloneGoalDAGNativeWindowScopeIssueV2(&want), EventHash: row.EventHash}
	v.Sequence = row.Sequence
	v.HeadDigest = row.EventHash
	return nil
}

func RecordGoalDAGNativeWindowScopeIssueIntentV2(prior Task, head string, issue GoalDAGNativeWindowScopeIssueV2, at time.Time) (Task, error) {
	want, e := PreviewGoalDAGNativeWindowScopeIssueV2(prior, head, issue.Grant, at)
	if e != nil || !reflect.DeepEqual(want, issue) || prior.Revision >= GoalDAGMaxRequestsV1 {
		return Task{}, ErrConflict
	}
	row := GoalDAGParentCapacityEventV1{Sequence: want.PriorParentSequence + 1, PreviousHash: head, Kind: GoalDAGParentNativeWindowScopeIssueIntentV2, At: at, WindowScopeIssueV2: cloneGoalDAGNativeWindowScopeIssueV2(&want)}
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

func ValidateGoalDAGNativeWindowScopeIssueTransitionV2(prior, next Task, assigned bool) error {
	if assigned || prior.ID != next.ID || next.ValidateSchema() != nil || next.GoalDAGParentAuthority == nil || len(next.GoalDAGParentAuthority.Events) < 4 {
		return ErrConflict
	}
	row := next.GoalDAGParentAuthority.Events[len(next.GoalDAGParentAuthority.Events)-1]
	if row.WindowScopeIssueV2 == nil {
		return ErrConflict
	}
	want, e := RecordGoalDAGNativeWindowScopeIssueIntentV2(prior, row.PreviousHash, *row.WindowScopeIssueV2, row.At)
	if e != nil || !reflect.DeepEqual(want, next) {
		return ErrConflict
	}
	return nil
}
