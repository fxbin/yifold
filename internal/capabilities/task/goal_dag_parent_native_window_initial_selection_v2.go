package task

import (
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

const GoalDAGParentNativeWindowInitialSelectedV2 = "native_window_selected_v2"

// Only the original first window exists in P0. Dependencies are deliberately
// empty; later accepted parent event proofs require a distinct implemented gate.
type GoalDAGNativeWindowInitialPrerequisiteV2 struct {
	TaskID                  ID
	AcceptedParentEventHash string
	AcceptedProofDigest     string
}
type GoalDAGNativeWindowInitialNodeV2 struct {
	TaskID                                           ID
	NodeDigest, GoalCriterionID, ChildCriterionID    string
	WorkerCoordinateDigest, ReviewerCoordinateDigest string
	MaxModelRequests                                 uint64
	Prerequisites                                    []GoalDAGNativeWindowInitialPrerequisiteV2
}

// A real parent-chain selection fact, never the B315 shadow event or live permit.
// OwedEvents budgets the remaining claim/all-born/accepted positions only;
// no slot or model request is charged by selection.
type GoalDAGNativeWindowInitialSelectionV2 struct {
	Version                                  int
	PolicyDigest, GraphDigest, MandateDigest string
	ParentID                                 ID
	PriorParentRevision, PriorParentSequence uint64
	PriorParentHead                          string
	Ordinal, OwedEvents                      uint64
	Nodes                                    []GoalDAGNativeWindowInitialNodeV2
	SelectedAt                               time.Time
	Digest                                   string
}

func (s GoalDAGNativeWindowInitialSelectionV2) ExpectedDigest() (string, error) {
	s.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-ready-selection.v2", s)
}

func cloneGoalDAGNativeWindowInitialSelectionV2(s *GoalDAGNativeWindowInitialSelectionV2) *GoalDAGNativeWindowInitialSelectionV2 {
	if s == nil {
		return nil
	}
	out := *s
	out.Nodes = slices.Clone(s.Nodes)
	for i := range out.Nodes {
		out.Nodes[i].Prerequisites = slices.Clone(s.Nodes[i].Prerequisites)
	}
	return &out
}

// PreviewGoalDAGNativeWindowInitialSelectionV2 derives only the deterministic
// initial eligible root set from the exact real declared parent row. This does
// not authenticate physical storage or reconstruct the original authorization.
func PreviewGoalDAGNativeWindowInitialSelectionV2(prior Task, expectedHead string, at time.Time) (GoalDAGNativeWindowInitialSelectionV2, error) {
	var zero GoalDAGNativeWindowInitialSelectionV2
	v, e := ReadGoalDAGParentCapacityV1(prior)
	if e != nil || v.Sequence != 1 || v.HeadDigest != expectedHead || v.WindowV2 == nil || v.WindowSelectionV2 != nil || v.ActiveSlots != 0 || v.ClaimedModelRequests != 0 || len(v.Claims) != 0 || v.NativeScope != nil || v.SharedOutput != nil || at.Before(prior.UpdatedAt) {
		return zero, ErrConflict
	}
	a := prior.GoalDAGParentAuthority
	p := v.WindowV2
	if a == nil || !a.Mandate.active(at) || !p.active(at) || p.Validate(a.Mandate) != nil {
		return zero, ErrConflict
	}
	m := a.Mandate
	out := GoalDAGNativeWindowInitialSelectionV2{Version: 2, PolicyDigest: p.Digest, GraphDigest: m.GraphDigest, MandateDigest: m.MandateDigest, ParentID: prior.ID, PriorParentRevision: prior.Revision, PriorParentSequence: v.Sequence, PriorParentHead: v.HeadDigest, Ordinal: 1, SelectedAt: at, Nodes: []GoalDAGNativeWindowInitialNodeV2{}}
	remaining := m.Graph.TotalMaxModelRequests
	for _, node := range m.Graph.Nodes {
		if len(node.DependsOn) != 0 {
			continue
		}
		if len(out.Nodes) >= m.Graph.MaxParallel {
			break
		}
		if node.MaxModelRequests > remaining {
			return zero, ErrConflict
		}
		nd, ne := node.Digest()
		if ne != nil {
			return zero, ErrConflict
		}
		var worker, review string
		for _, member := range p.Members {
			if member.Subject.TaskID != string(node.TaskID) {
				continue
			}
			coord, ce := member.NativeCoordinateDigest()
			if ce != nil {
				return zero, ErrConflict
			}
			switch member.Subject.Role {
			case "worker":
				worker = coord
			case "reviewer":
				review = coord
			}
		}
		if worker == "" || review == "" || worker == review {
			return zero, ErrConflict
		}
		out.Nodes = append(out.Nodes, GoalDAGNativeWindowInitialNodeV2{TaskID: node.TaskID, NodeDigest: nd, GoalCriterionID: node.GoalCriterionID, ChildCriterionID: node.ChildCriterionID, WorkerCoordinateDigest: worker, ReviewerCoordinateDigest: review, MaxModelRequests: node.MaxModelRequests, Prerequisites: []GoalDAGNativeWindowInitialPrerequisiteV2{}})
		remaining -= node.MaxModelRequests
	}
	if len(out.Nodes) == 0 {
		return zero, ErrConflict
	}
	out.OwedEvents = 2*uint64(len(out.Nodes)) + 1
	// The real declaration consumes one event not counted in policy.MaxEvents.
	if 1+out.OwedEvents > p.MaxEvents || v.Sequence+1+out.OwedEvents > GoalDAGParentCapacityMaxEventsV1 {
		return zero, ErrConflict
	}
	out.Digest, e = out.ExpectedDigest()
	if e != nil {
		return zero, e
	}
	return out, nil
}

func validateGoalDAGNativeWindowInitialSelectionEventV2(t Task, row GoalDAGParentCapacityEventV1) error {
	a := t.GoalDAGParentAuthority
	if a == nil || len(a.Events) < 2 || !reflect.DeepEqual(a.Events[1], row) || row.WindowClaimV2 != nil || row.Kind != GoalDAGParentNativeWindowInitialSelectedV2 || row.Sequence != 2 || row.WindowSelectionV2 == nil || row.WindowV2 != nil || row.TaskID != "" || row.NodeDigest != "" || row.ClaimDigest != "" || row.Observation != nil || row.ParkedEventHash != "" || row.SharedOutput != nil || row.NativeScope != nil {
		return ErrConflict
	}
	prior := cloneGoalDAGParentTaskV1(t)
	prior.Revision = a.Mandate.Graph.GoalRevision + 2
	prior.UpdatedAt = a.Events[0].At
	prior.GoalDAGParentAuthority.Events = prior.GoalDAGParentAuthority.Events[:1]
	expected, e := PreviewGoalDAGNativeWindowInitialSelectionV2(prior, row.PreviousHash, row.At)
	if e != nil || !reflect.DeepEqual(expected, *row.WindowSelectionV2) {
		return ErrConflict
	}
	return nil
}

// SelectGoalDAGNativeWindowInitialV2 constructs one exact selection candidate.
// It may only record the deterministic fact already derived from the real
// declared row; it does not claim, reserve active capacity or grant permission.
func SelectGoalDAGNativeWindowInitialV2(prior Task, expectedHead string, selection GoalDAGNativeWindowInitialSelectionV2, at time.Time) (Task, error) {
	want, e := PreviewGoalDAGNativeWindowInitialSelectionV2(prior, expectedHead, at)
	if e != nil || !reflect.DeepEqual(want, selection) || prior.Revision >= GoalDAGMaxRequestsV1 {
		return Task{}, ErrConflict
	}
	row := GoalDAGParentCapacityEventV1{Sequence: 2, PreviousHash: expectedHead, Kind: GoalDAGParentNativeWindowInitialSelectedV2, At: at, WindowSelectionV2: cloneGoalDAGNativeWindowInitialSelectionV2(&want)}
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

// ValidateGoalDAGNativeWindowInitialSelectionTransitionV2 partitions this
// storage transition from both legacy capacity and the declaration CAS.
func ValidateGoalDAGNativeWindowInitialSelectionTransitionV2(prior, next Task, assigned bool) error {
	if assigned || prior.ID != next.ID || next.ValidateSchema() != nil || next.GoalDAGParentAuthority == nil || len(next.GoalDAGParentAuthority.Events) != 2 {
		return ErrConflict
	}
	row := next.GoalDAGParentAuthority.Events[1]
	if row.WindowSelectionV2 == nil {
		return ErrConflict
	}
	want, e := SelectGoalDAGNativeWindowInitialV2(prior, row.PreviousHash, *row.WindowSelectionV2, row.At)
	if e != nil || !reflect.DeepEqual(want, next) {
		return ErrConflict
	}
	return nil
}
