package task

import (
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const GoalDAGParentNativeWindowScopeBoundV2 = "native_window_scope_genesis_bound_v2"

// One factual exact genesis receipt binding from the original selected
// issue intent. Supplied pin/head do not authenticate the user or physical
// owner. No live ledger reader, grant, dispatch or child authority here.
type GoalDAGNativeWindowScopeBindV2 struct {
	Version                                                               int
	ParentID                                                              ID
	PriorParentRevision, PriorParentSequence, WindowOrdinal               uint64
	PriorParentHead, PolicyDigest, GraphDigest, MandateDigest             string
	SelectionDigest, SelectionEventHash, RosterDigest, ScopeAnchorDigest  string
	IssueDigest, IssueEventHash, GrantDigest, ScopeKey                    string
	Pin                                                                   GoalDAGParentScopedPermissionPinV1
	GenesisHead                                                           contract.ScopedPermissionHeadV1
	ExistingOwedEvents, AdditionalOwedScopeEvents, RemainingEventCapacity uint64
	BoundAt                                                               time.Time
	Digest                                                                string
}
type GoalDAGNativeWindowScopeBindObservationV2 struct {
	Bind      GoalDAGNativeWindowScopeBindV2
	EventHash string
}

func (v GoalDAGNativeWindowScopeBindV2) ExpectedDigest() (string, error) {
	v.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-scope-genesis-bind.v2", v)
}

// A future App must supply the exact original B169 physical pin and
// separately verified same Goal-wide path and authenticated owner. This
// canonical candidate is structural only and cannot adopt a cold ledger.
func PreviewGoalDAGNativeWindowScopeBindV2(parent Task, head string, pin GoalDAGParentScopedPermissionPinV1, genesis contract.ScopedPermissionHeadV1, at time.Time) (GoalDAGNativeWindowScopeBindV2, error) {
	var zero GoalDAGNativeWindowScopeBindV2
	v, e := ReadGoalDAGParentCapacityV1(parent)
	a := parent.GoalDAGParentAuthority
	if e != nil || a == nil || v.WindowScopeIssueV2 == nil || v.WindowScopeBindV2 != nil || v.WindowV2 == nil || v.WindowSelectionV2 == nil || v.HeadDigest != head || v.NativeScope != nil || v.SharedOutput != nil || !v.ReviewOnly || at.Before(parent.UpdatedAt) || !a.Mandate.active(at) || !v.WindowV2.active(at) {
		return zero, ErrConflict
	}
	original := v.WindowScopeIssueV2
	issue := original.Issue
	if original.EventHash != head || v.Sequence != issue.PriorParentSequence+1 || issue.ParentID != parent.ID || parent.Revision != issue.PriorParentRevision+1 || len(v.WindowClaimsV2) != len(v.WindowSelectionV2.Nodes) || v.ActiveSlots != len(v.WindowClaimsV2) || !GoalDAGNativeWindowScopeIssueCurrentV2(issue, at) || issue.AdditionalOwedScopeEvents == 0 {
		return zero, ErrConflict
	}
	g := issue.Grant
	if !pin.valid(g) || pin.Device == 0 || pin.DirectoryDevice == 0 || pin.Device != pin.DirectoryDevice || pin.ScopeKey != issue.ScopeKey || pin.GrantDigest != issue.GrantDigest {
		return zero, ErrConflict
	}
	snap, e := contract.ProjectScopedPermissionLedgerV1(g, nil)
	if e != nil || genesis.Sequence != 0 || snap.Head != genesis || snap.Usage != (contract.ScopedPermissionUsageV1{}) {
		return zero, ErrConflict
	}
	out := GoalDAGNativeWindowScopeBindV2{Version: 2, ParentID: parent.ID, PriorParentRevision: parent.Revision, PriorParentSequence: v.Sequence, WindowOrdinal: issue.WindowOrdinal, PriorParentHead: head, PolicyDigest: issue.PolicyDigest, GraphDigest: issue.GraphDigest, MandateDigest: issue.MandateDigest, SelectionDigest: issue.SelectionDigest, SelectionEventHash: issue.SelectionEventHash, RosterDigest: issue.RosterDigest, ScopeAnchorDigest: issue.ScopeAnchorDigest, IssueDigest: issue.Digest, IssueEventHash: original.EventHash, GrantDigest: issue.GrantDigest, ScopeKey: issue.ScopeKey, Pin: pin, GenesisHead: genesis, ExistingOwedEvents: issue.ExistingOwedEvents, AdditionalOwedScopeEvents: issue.AdditionalOwedScopeEvents - 1, RemainingEventCapacity: issue.RemainingEventCapacity, BoundAt: at}
	// Consuming this one factual bind position must not change existing owed
	// birth/acceptance or recycle any original reviewed capacity.
	total := v.Sequence + 1 + out.ExistingOwedEvents + out.AdditionalOwedScopeEvents
	if total > GoalDAGParentCapacityMaxEventsV1 || total-1 > v.WindowV2.MaxEvents || parent.Revision+1+out.ExistingOwedEvents+out.AdditionalOwedScopeEvents > GoalDAGMaxRequestsV1 {
		return zero, ErrConflict
	}
	out.Digest, e = out.ExpectedDigest()
	if e != nil {
		return zero, e
	}
	return out, nil
}
func applyGoalDAGNativeWindowScopeBindEventV2(t Task, v *GoalDAGParentCapacityViewV1, row GoalDAGParentCapacityEventV1) error {
	a := t.GoalDAGParentAuthority
	if a == nil || len(a.Events) < int(v.Sequence+1) || !reflect.DeepEqual(a.Events[v.Sequence], row) || v.WindowScopeBindV2 != nil || row.Kind != GoalDAGParentNativeWindowScopeBoundV2 || row.WindowScopeBindV2 == nil || row.WindowScopeIssueV2 != nil || row.WindowClaimV2 != nil || row.WindowSelectionV2 != nil || row.WindowV2 != nil || row.TaskID != "" || row.NodeDigest != "" || row.ClaimDigest != "" || row.Observation != nil || row.ParkedEventHash != "" || row.NativeScope != nil || row.SharedOutput != nil {
		return ErrConflict
	}
	prior := cloneGoalDAGParentTaskV1(t)
	prior.Revision = a.Mandate.Graph.GoalRevision + 1 + v.Sequence
	prior.UpdatedAt = a.Events[v.Sequence-1].At
	prior.GoalDAGParentAuthority.Events = prior.GoalDAGParentAuthority.Events[:v.Sequence]
	wanted, e := PreviewGoalDAGNativeWindowScopeBindV2(prior, v.HeadDigest, row.WindowScopeBindV2.Pin, row.WindowScopeBindV2.GenesisHead, row.At)
	if e != nil || !reflect.DeepEqual(wanted, *row.WindowScopeBindV2) {
		return ErrConflict
	}
	v.WindowScopeBindV2 = &GoalDAGNativeWindowScopeBindObservationV2{Bind: wanted, EventHash: row.EventHash}
	v.Sequence = row.Sequence
	v.HeadDigest = row.EventHash
	return nil
}

func BindGoalDAGNativeWindowScopeGenesisV2(prior Task, head string, bind GoalDAGNativeWindowScopeBindV2, at time.Time) (Task, error) {
	want, e := PreviewGoalDAGNativeWindowScopeBindV2(prior, head, bind.Pin, bind.GenesisHead, at)
	if e != nil || !reflect.DeepEqual(want, bind) || prior.Revision >= GoalDAGMaxRequestsV1 {
		return Task{}, ErrConflict
	}
	row := GoalDAGParentCapacityEventV1{Sequence: want.PriorParentSequence + 1, PreviousHash: head, Kind: GoalDAGParentNativeWindowScopeBoundV2, At: at, WindowScopeBindV2: &want}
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
func ValidateGoalDAGNativeWindowScopeBindTransitionV2(prior, next Task, assigned bool) error {
	if assigned || prior.ID != next.ID || next.ValidateSchema() != nil || next.GoalDAGParentAuthority == nil || len(next.GoalDAGParentAuthority.Events) < 5 {
		return ErrConflict
	}
	row := next.GoalDAGParentAuthority.Events[len(next.GoalDAGParentAuthority.Events)-1]
	if row.WindowScopeBindV2 == nil {
		return ErrConflict
	}
	want, e := BindGoalDAGNativeWindowScopeGenesisV2(prior, row.PreviousHash, *row.WindowScopeBindV2, row.At)
	if e != nil || !reflect.DeepEqual(want, next) {
		return ErrConflict
	}
	return nil
}
