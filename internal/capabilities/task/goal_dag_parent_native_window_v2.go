// Pure prospective Window V2 shadow. It is NOT wired into parent schema10,
// SQLite, App admission, or runtime. Old native V1 remains all-roots only.
package task

import (
	"reflect"
	"slices"
	"sort"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	GoalDAGNativeWindowModeV2      = "reviewed_ready_windows_v2"
	GoalDAGNativeWindowSelectV2    = "window_selected"
	GoalDAGNativeWindowClaimV2     = "window_claimed"
	GoalDAGNativeWindowBornV2      = "window_all_born"
	GoalDAGNativeWindowParkV2      = "window_parked"
	GoalDAGNativeWindowReacquireV2 = "window_reacquired"
	GoalDAGNativeWindowAcceptedV2  = "window_child_accepted"
)

// Explicit prospective review of the entire immutable original graph. Each
// original member has exact reviewed Worker/Reviewer coordinates, not new
// Task IDs. P0 requires distinct physical scopes even across dependency
// edges. Review fields are structurally bound, NOT authenticated consent.
type GoalDAGNativeWindowPolicyV2 struct {
	Version                                                            int
	Mode                                                               string
	ParentMandateDigest, GraphDigest, ApprovalReceiptDigest, Principal string
	ApprovedAt, ExpiresAt                                              time.Time
	MaxWindows, MaxEvents                                              uint64
	Members                                                            []GoalDAGParentNativeMemberV1
	Digest                                                             string
}

func (p GoalDAGNativeWindowPolicyV2) ExpectedDigest() (string, error) {
	p.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-policy.v2", p)
}
func (p GoalDAGNativeWindowPolicyV2) active(at time.Time) bool {
	return !at.IsZero() && at.Location() == time.UTC && !at.Before(p.ApprovedAt) && at.Before(p.ExpiresAt)
}
func (p GoalDAGNativeWindowPolicyV2) Validate(m GoalDAGParentCapacityMandateV1) error {
	if m.Validate() != nil || p.Version != 2 || p.Mode != GoalDAGNativeWindowModeV2 || p.ParentMandateDigest != m.MandateDigest || p.GraphDigest != m.GraphDigest || p.Principal != m.Principal || !contract.ValidEvidenceDigest(p.ApprovalReceiptDigest) || p.ApprovalReceiptDigest == m.ApprovalReceiptDigest || p.ApprovalReceiptDigest == m.MandateDigest || p.ApprovalReceiptDigest == m.GraphDigest || !m.active(p.ApprovedAt) || p.ExpiresAt.Location() != time.UTC || !p.ExpiresAt.After(p.ApprovedAt) || p.ExpiresAt.After(m.ExpiresAt) || p.MaxWindows == 0 || p.MaxWindows > uint64(len(m.Graph.Nodes)) || p.MaxEvents < 3 || p.MaxEvents > GoalDAGParentCapacityMaxEventsV1 || len(p.Members) != 2*len(m.Graph.Nodes) || len(p.Members) > contract.ScopedPermissionMaxSubjectsV1 {
		return ErrConflict
	}
	nodes := map[string]GoalDAGNodeV1{}
	physical := map[string]bool{}
	for _, n := range m.Graph.Nodes {
		if n.Plan.TaskRevision > GoalDAGMaxRequestsV1-3 || physical[n.PhysicalScopeDigest] {
			return ErrConflict
		}
		nodes[string(n.TaskID)] = n
		physical[n.PhysicalScopeDigest] = true
	}
	roles := map[string]map[string]bool{}
	sums := map[string]uint64{}
	runs, creations, sessions := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i, x := range p.Members {
		s := x.Subject
		n, ok := nodes[s.TaskID]
		d, e := n.Digest()
		if !ok || e != nil || !x.validShape() || i > 0 && p.Members[i-1].key() >= x.key() || x.NodeDigest != d || x.PhysicalScopeDigest != n.PhysicalScopeDigest || x.ReviewedPlanDigest != n.Plan.Digest || s.WorkspaceHash != n.WorkspaceHash || s.TaskRevision != n.Plan.TaskRevision+2 || runs[s.RunID] || creations[x.CreationEventID] || sessions[s.SessionID] || sums[s.TaskID] > n.MaxModelRequests || x.MaxModelRequests > n.MaxModelRequests-sums[s.TaskID] {
			return ErrConflict
		}
		if roles[s.TaskID] == nil {
			roles[s.TaskID] = map[string]bool{}
		}
		if roles[s.TaskID][s.Role] {
			return ErrConflict
		}
		roles[s.TaskID][s.Role] = true
		sums[s.TaskID] += x.MaxModelRequests
		runs[s.RunID] = true
		creations[x.CreationEventID] = true
		sessions[s.SessionID] = true
	}
	for id, n := range nodes {
		if !roles[id][contract.SharedModelOutputWorkerV1] || !roles[id][contract.SharedModelOutputReviewerV1] || sums[id] != n.MaxModelRequests {
			return ErrConflict
		}
	}
	d, e := p.ExpectedDigest()
	if e != nil || d != p.Digest {
		return ErrConflict
	}
	return nil
}
func NewGoalDAGNativeWindowPolicyV2(m GoalDAGParentCapacityMandateV1, approval, principal string, approved, expires time.Time, maxWindows, maxEvents uint64, members []GoalDAGParentNativeMemberV1) (GoalDAGNativeWindowPolicyV2, error) {
	p := GoalDAGNativeWindowPolicyV2{Version: 2, Mode: GoalDAGNativeWindowModeV2, ParentMandateDigest: m.MandateDigest, GraphDigest: m.GraphDigest, ApprovalReceiptDigest: approval, Principal: principal, ApprovedAt: approved, ExpiresAt: expires, MaxWindows: maxWindows, MaxEvents: maxEvents, Members: make([]GoalDAGParentNativeMemberV1, len(members))}
	for i, x := range members {
		p.Members[i] = x.clone()
	}
	sort.Slice(p.Members, func(i, j int) bool { return p.Members[i].key() < p.Members[j].key() })
	var e error
	p.Digest, e = p.ExpectedDigest()
	if e != nil || p.Validate(m) != nil {
		return GoalDAGNativeWindowPolicyV2{}, ErrConflict
	}
	return p, nil
}

// Every dependency names its exact direct predecessor's immutable accepted
// proof and earlier shadow event. No inference from a task name or status.
type GoalDAGNativeWindowPrerequisiteV2 struct {
	TaskID                                 ID
	AcceptedEventHash, AcceptedProofDigest string
}
type GoalDAGNativeWindowNodeV2 struct {
	TaskID           ID
	NodeDigest       string
	MaxModelRequests uint64
	Prerequisites    []GoalDAGNativeWindowPrerequisiteV2
}
type GoalDAGNativeWindowSelectionV2 struct {
	Version                                           int
	PolicyDigest                                      string
	Ordinal, PriorParentSequence, PriorParentRevision uint64
	PriorParentHead                                   string
	Nodes                                             []GoalDAGNativeWindowNodeV2
	Digest                                            string
}

func (s GoalDAGNativeWindowSelectionV2) ExpectedDigest() (string, error) {
	s.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-selection.v2", s)
}

type GoalDAGNativeWindowBirthV2 struct {
	Version                    int
	PolicyDigest, WindowDigest string
	Children                   []GoalDAGNativeCohortChildBirthV1
	Digest                     string
}

func (b GoalDAGNativeWindowBirthV2) ExpectedDigest() (string, error) {
	b.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-all-born.v2", b)
}

type GoalDAGNativeWindowTerminalV2 struct {
	RunID, CreationEventID string
	Sequence               uint64
	Hash                   string
}

func (t GoalDAGNativeWindowTerminalV2) valid() bool {
	return goalDAGAttachRunIDV1.MatchString(t.RunID) && goalDAGAttachCreationIDV1.MatchString(t.CreationEventID) && goalDAGValidRevision(t.Sequence) && contract.ValidEvidenceDigest(t.Hash)
}

// Prospective evidence shape only. The actual selected child acceptance
// path and physical source verification must be built independently; this
// shadow cannot use a structurally re-digested claim as real approval.
type GoalDAGNativeWindowAcceptedProofV2 struct {
	Version                                                                                                               int
	PolicyDigest, GraphDigest, MandateDigest, WindowDigest, BirthDigest                                                   string
	TaskID                                                                                                                ID
	GoalCriterionID, ChildCriterionID, NodeDigest, ClaimDigest, PhysicalScopeDigest, ReviewedPlanDigest, DefinitionSHA256 string
	NativeSelectionDigest, NativeCoordinateDigest                                                                         string
	AttachedRevision, CompletedRevision                                                                                   uint64
	AttachedTaskDigest, AttachedBindingDigest, CompletedTaskDigest, CompletionReceiptDigest                               string
	WorkflowID, WorkflowCreatedHash, WorkflowStartedHash                                                                  string
	WorkflowHeadSequence                                                                                                  uint64
	ReviewFinishedHash, GateHash, FinishedHash                                                                            string
	Worker, Program, Reviewer                                                                                             GoalDAGNativeWindowTerminalV2
	SubjectVersion, ReviewReceiptSHA256, ReviewReportSHA256, DecisionDigest, PrincipalDigest                              string
	CompletedAt                                                                                                           time.Time
	Digest                                                                                                                string
}

func (p GoalDAGNativeWindowAcceptedProofV2) ExpectedDigest() (string, error) {
	p.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-accepted-predecessor.v2", p)
}

// This separate transient event shape is a planner's shadow, never a Task
// storage event. Future integration must map to the same parent native chain
// with explicit authority and dedicated CAS; no shadow hash is a real head.
type GoalDAGNativeWindowEventV2 struct {
	Kind            string
	PolicyDigest    string
	Sequence        uint64
	PreviousHash    string
	At              time.Time
	TaskID          ID
	Selection       *GoalDAGNativeWindowSelectionV2
	Birth           *GoalDAGNativeWindowBirthV2
	Ask             *GoalDAGParentCapacityAskV1
	ParkedEventHash string
	Accepted        *GoalDAGNativeWindowAcceptedProofV2
	EventHash       string
}

func (e GoalDAGNativeWindowEventV2) ExpectedHash() (string, error) {
	e.EventHash = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-shadow-event.v2", e)
}

type GoalDAGNativeWindowClaimViewV2 struct {
	TaskID                                                               ID
	WindowDigest, NodeDigest, ClaimDigest, ClaimEventHash                string
	ClaimSequence                                                        uint64
	Born, Parked, Accepted                                               bool
	BirthDigest, ParkedEventHash, AcceptedEventHash, AcceptedProofDigest string
}
type GoalDAGNativeWindowViewV2 struct {
	ReviewOnly                                                    bool
	HeadDigest                                                    string
	ParentSequence, ParentRevision, Windows, ClaimedModelRequests uint64
	ActiveSlots                                                   int
	PendingWindowDigest                                           string
	Claims                                                        []GoalDAGNativeWindowClaimViewV2
}
type nativeWindowClaimV2 struct {
	view           GoalDAGNativeWindowClaimViewV2
	birth          GoalDAGNativeCohortChildBirthV1
	bornAt         time.Time
	lastActivityAt time.Time
	ask            *GoalDAGParentCapacityAskV1
}
type nativeWindowReplayV2 struct {
	m                          GoalDAGParentCapacityMandateV1
	p                          GoalDAGNativeWindowPolicyV2
	v                          GoalDAGNativeWindowViewV2
	nodes                      map[ID]GoalDAGNodeV1
	members                    map[ID]map[string]GoalDAGParentNativeMemberV1
	claims                     map[ID]*nativeWindowClaimV2
	usedRuns, usedCreations    map[string]bool
	usedHashes, usedAskHashes  map[string]bool
	usedOperations, usedEpochs map[[2]string]bool
	pending                    *GoalDAGNativeWindowSelectionV2
	pendingClaimed             int
	last                       time.Time
}

func newNativeWindowReplayV2(parent Task, p GoalDAGNativeWindowPolicyV2) (*nativeWindowReplayV2, error) {
	// Require the exact original pristine schema10 parent *row*, not a
	// caller-supplied projection or detached mandate. This remains a pure
	// structural observation, not proof of current physical storage.
	if parent.ValidateSchema() != nil || parent.GoalDAGParentAuthority == nil || parent.SchemaVersion != GoalDAGParentCapacitySchemaVersionV1 {
		return nil, ErrConflict
	}
	m := parent.GoalDAGParentAuthority.Mandate
	v, e := ReadGoalDAGParentCapacityV1(parent)
	if e != nil || !v.ReviewOnly || v.Sequence != 0 || v.HeadDigest != m.MandateDigest || v.ActiveSlots != 0 || v.ClaimedModelRequests != 0 || len(v.Claims) != 0 || v.SharedOutput != nil || v.NativeScope != nil || len(parent.GoalDAGParentAuthority.Events) != 0 || parent.Revision != m.Graph.GoalRevision+1 || p.ApprovedAt.Before(parent.UpdatedAt) {
		return nil, ErrConflict
	}
	if p.Validate(m) != nil || m.Graph.GoalRevision > GoalDAGMaxRequestsV1-1-p.MaxEvents {
		return nil, ErrConflict
	}
	r := &nativeWindowReplayV2{m: m, p: p, v: GoalDAGNativeWindowViewV2{ReviewOnly: true, HeadDigest: v.HeadDigest, ParentRevision: parent.Revision, Claims: []GoalDAGNativeWindowClaimViewV2{}}, nodes: map[ID]GoalDAGNodeV1{}, members: map[ID]map[string]GoalDAGParentNativeMemberV1{}, claims: map[ID]*nativeWindowClaimV2{}, usedRuns: map[string]bool{}, usedCreations: map[string]bool{}, usedHashes: map[string]bool{}, usedAskHashes: map[string]bool{}, usedOperations: map[[2]string]bool{}, usedEpochs: map[[2]string]bool{}, last: p.ApprovedAt}
	for _, n := range m.Graph.Nodes {
		r.nodes[n.TaskID] = n
	}
	for _, x := range p.Members {
		id := ID(x.Subject.TaskID)
		if r.members[id] == nil {
			r.members[id] = map[string]GoalDAGParentNativeMemberV1{}
		}
		r.members[id][x.Subject.Role] = x
		r.usedRuns[x.Subject.RunID] = true
		r.usedCreations[x.CreationEventID] = true
	}
	return r, nil
}
func (r *nativeWindowReplayV2) preview(at time.Time) (GoalDAGNativeWindowSelectionV2, error) {
	var zero GoalDAGNativeWindowSelectionV2
	if !r.p.active(at) || at.Before(r.last) || r.pending != nil || r.v.Windows >= r.p.MaxWindows || r.v.ParentSequence >= r.p.MaxEvents || r.v.ActiveSlots >= r.m.Graph.MaxParallel {
		return zero, ErrConflict
	}
	free := r.m.Graph.MaxParallel - r.v.ActiveSlots
	s := GoalDAGNativeWindowSelectionV2{Version: 2, PolicyDigest: r.p.Digest, Ordinal: r.v.Windows + 1, PriorParentSequence: r.v.ParentSequence, PriorParentRevision: r.v.ParentRevision, PriorParentHead: r.v.HeadDigest, Nodes: []GoalDAGNativeWindowNodeV2{}}
	remaining := r.m.Graph.TotalMaxModelRequests - r.v.ClaimedModelRequests
	// Graph is already normalized; exact sorted ready subset, no skipping a
	// ready lower ID in favor of caller preference.
	for _, n := range r.m.Graph.Nodes {
		if r.claims[n.TaskID] != nil {
			continue
		}
		deps := make([]GoalDAGNativeWindowPrerequisiteV2, 0, len(n.DependsOn))
		ready := true
		for _, id := range n.DependsOn {
			c := r.claims[id]
			if c == nil || !c.view.Accepted {
				ready = false
				break
			}
			deps = append(deps, GoalDAGNativeWindowPrerequisiteV2{id, c.view.AcceptedEventHash, c.view.AcceptedProofDigest})
		}
		if !ready {
			continue
		}
		if len(s.Nodes) >= free {
			break
		}
		if n.MaxModelRequests > remaining {
			return zero, ErrConflict
		}
		nd, e := n.Digest()
		if e != nil {
			return zero, e
		}
		s.Nodes = append(s.Nodes, GoalDAGNativeWindowNodeV2{n.TaskID, nd, n.MaxModelRequests, deps})
		remaining -= n.MaxModelRequests
	}
	// Need select + every claim + all-born positions before opening window.
	if len(s.Nodes) == 0 || 2*uint64(len(s.Nodes))+2+r.owedEvents() > r.p.MaxEvents-r.v.ParentSequence {
		return zero, ErrConflict
	}
	var e error
	s.Digest, e = s.ExpectedDigest()
	return s, e
}
func nativeWindowMemberSelectionDigestV2(policy, window, claim, claimHash, coordinate string) (string, error) {
	return canonicaljson.Fingerprint("yifold.goal-dag.native-window-member-selection.v2", struct{ Policy, Window, Claim, ClaimEventHash, Coordinate string }{policy, window, claim, claimHash, coordinate})
}
func (r *nativeWindowReplayV2) owedEvents() uint64 {
	var n uint64
	for _, c := range r.claims {
		if !c.view.Accepted {
			n++
			if c.view.Parked {
				n++
			}
		}
	}
	if r.pending != nil {
		n += 1 + 2*uint64(len(r.pending.Nodes)-r.pendingClaimed)
	}
	return n
}
func (r *nativeWindowReplayV2) birthValid(b *GoalDAGNativeWindowBirthV2) bool {
	if b == nil || r.pending == nil || r.pendingClaimed != len(r.pending.Nodes) || b.Version != 2 || b.PolicyDigest != r.p.Digest || b.WindowDigest != r.pending.Digest || len(b.Children) != len(r.pending.Nodes) {
		return false
	}
	d, e := b.ExpectedDigest()
	if e != nil || d != b.Digest {
		return false
	}
	seen := map[string]bool{}
	for i, x := range b.Children {
		selected := r.pending.Nodes[i]
		c := r.claims[x.TaskID]
		m := r.members[x.TaskID][contract.SharedModelOutputWorkerV1]
		n := r.nodes[x.TaskID]
		coord, e := m.NativeCoordinateDigest()
		if c == nil {
			return false
		}
		sd, se := nativeWindowMemberSelectionDigestV2(r.p.Digest, b.WindowDigest, c.view.ClaimDigest, c.view.ClaimEventHash, coord)
		if e != nil || se != nil || sd != x.SelectionDigest || x.TaskID != selected.TaskID || c == nil || c.view.Born || c.view.WindowDigest != b.WindowDigest || x.ClaimSequence != c.view.ClaimSequence || x.ClaimEventHash != c.view.ClaimEventHash || x.ClaimDigest != c.view.ClaimDigest || x.AttachedRevision != n.Plan.TaskRevision+2 || x.AttachedTaskDigest == n.TaskDigest || x.NativeCoordinateDigest != coord || x.PhysicalScopeDigest != n.PhysicalScopeDigest || x.WorkflowID != GoalDAGClaimWorkflowIDV1(c.view.ClaimDigest) || x.RunID != m.Subject.RunID || x.CreationEventID != m.CreationEventID || x.SessionID != m.Subject.SessionID {
			return false
		}
		for _, h := range []string{x.AttachedTaskDigest, x.AttachedBindingDigest, x.SelectionDigest, x.WorkflowCreatedHash, x.WorkflowStartedHash, x.RunCreatedHash, x.RunStartedHash, x.PermissionRouteDigest} {
			if !contract.ValidEvidenceDigest(h) || seen[h] || r.usedHashes[h] {
				return false
			}
			seen[h] = true
		}
	}
	return true
}
func (r *nativeWindowReplayV2) acceptedValid(c *nativeWindowClaimV2, p *GoalDAGNativeWindowAcceptedProofV2, at time.Time) bool {
	if c == nil || !c.view.Born || c.view.Parked || c.view.Accepted || p == nil || p.Version != 2 {
		return false
	}
	n := r.nodes[c.view.TaskID]
	b := c.birth
	worker := r.members[n.TaskID][contract.SharedModelOutputWorkerV1]
	reviewer := r.members[n.TaskID][contract.SharedModelOutputReviewerV1]
	if p.PolicyDigest != r.p.Digest || p.GraphDigest != r.m.GraphDigest || p.MandateDigest != r.m.MandateDigest || p.WindowDigest != c.view.WindowDigest || p.BirthDigest != c.view.BirthDigest || p.TaskID != n.TaskID || p.GoalCriterionID != n.GoalCriterionID || p.ChildCriterionID != n.ChildCriterionID || p.NodeDigest != c.view.NodeDigest || p.ClaimDigest != c.view.ClaimDigest || p.PhysicalScopeDigest != n.PhysicalScopeDigest || p.ReviewedPlanDigest != n.Plan.Digest || p.DefinitionSHA256 != n.Definition.Artifact.SHA256 || p.NativeSelectionDigest != b.SelectionDigest || p.NativeCoordinateDigest != b.NativeCoordinateDigest || p.AttachedRevision != b.AttachedRevision || p.AttachedTaskDigest != b.AttachedTaskDigest || p.AttachedBindingDigest != b.AttachedBindingDigest || p.CompletedRevision != n.Plan.TaskRevision+3 || p.CompletedTaskDigest == p.AttachedTaskDigest || p.CompletedTaskDigest == n.TaskDigest || p.WorkflowID != b.WorkflowID || p.WorkflowCreatedHash != b.WorkflowCreatedHash || p.WorkflowStartedHash != b.WorkflowStartedHash || p.WorkflowHeadSequence != 9 || !p.Worker.valid() || !p.Program.valid() || !p.Reviewer.valid() || p.Worker.RunID != worker.Subject.RunID || p.Worker.CreationEventID != worker.CreationEventID || p.Reviewer.RunID != reviewer.Subject.RunID || p.Reviewer.CreationEventID != reviewer.CreationEventID || r.usedRuns[p.Program.RunID] || r.usedCreations[p.Program.CreationEventID] || p.DecisionDigest == r.p.ApprovalReceiptDigest || p.DecisionDigest == r.m.ApprovalReceiptDigest || p.DecisionDigest == r.p.Digest || p.DecisionDigest == r.m.MandateDigest || p.DecisionDigest == r.m.GraphDigest || p.DecisionDigest == p.WindowDigest || p.DecisionDigest == p.ClaimDigest || p.CompletedAt.Location() != time.UTC || p.CompletedAt.Before(c.bornAt) || p.CompletedAt.Before(c.lastActivityAt) || p.CompletedAt.After(at) {
		return false
	}
	seen := map[string]bool{}
	for _, h := range []string{p.CompletedTaskDigest, p.CompletionReceiptDigest, p.ReviewFinishedHash, p.GateHash, p.FinishedHash, p.Worker.Hash, p.Program.Hash, p.Reviewer.Hash, p.ReviewReceiptSHA256, p.ReviewReportSHA256, p.DecisionDigest} {
		if !contract.ValidEvidenceDigest(h) || seen[h] || r.usedHashes[h] || r.usedAskHashes[h] {
			return false
		}
		seen[h] = true
	}
	d, e := p.ExpectedDigest()
	return e == nil && d == p.Digest && contract.ValidEvidenceDigest(p.SubjectVersion) && contract.ValidEvidenceDigest(p.PrincipalDigest)
}
func (r *nativeWindowReplayV2) askValid(c *nativeWindowClaimV2, a *GoalDAGParentCapacityAskV1) bool {
	if c == nil || !c.view.Born || c.view.Accepted || !a.valid(r.nodes[c.view.TaskID], c.view.ClaimDigest) {
		return false
	}
	b := c.birth
	// P0 park/reacquire exact original Worker Ask only. Program needs its own
	// stage proof before any later extension.
	return a.ChildTaskRevision == b.AttachedRevision && a.ChildTaskDigest == b.AttachedTaskDigest && a.ChildBindingDigest == b.AttachedBindingDigest && a.WorkflowSequence == 2 && a.WorkflowEventHash == b.WorkflowStartedHash && a.RunID == b.RunID && a.CreationEventID == b.CreationEventID
}
func (r *nativeWindowReplayV2) apply(e GoalDAGNativeWindowEventV2) error {
	d, de := e.ExpectedHash()
	if de != nil || d != e.EventHash || e.PolicyDigest != r.p.Digest || e.Sequence != r.v.ParentSequence+1 || e.Sequence > r.p.MaxEvents || e.PreviousHash != r.v.HeadDigest || !r.p.active(e.At) || e.At.Before(r.last) {
		return ErrConflict
	}
	// A partially born new window is unresolved; no other capacity event is
	// inferred until every selected original member is proven born.
	if r.pending != nil && e.Kind != GoalDAGNativeWindowClaimV2 && e.Kind != GoalDAGNativeWindowBornV2 {
		return ErrConflict
	}
	c := r.claims[e.TaskID]
	switch e.Kind {
	case GoalDAGNativeWindowSelectV2:
		if e.TaskID != "" || e.Selection == nil || e.Birth != nil || e.Ask != nil || e.Accepted != nil || e.ParkedEventHash != "" {
			return ErrConflict
		}
		want, err := r.preview(e.At)
		if err != nil || !reflect.DeepEqual(want, *e.Selection) {
			return ErrConflict
		}
		r.pending = &want
		r.pendingClaimed = 0
		r.v.Windows++
	case GoalDAGNativeWindowClaimV2:
		if e.Selection != nil || e.Birth != nil || e.Ask != nil || e.Accepted != nil || e.ParkedEventHash != "" || r.pending == nil || r.pendingClaimed >= len(r.pending.Nodes) || c != nil {
			return ErrConflict
		}
		n := r.pending.Nodes[r.pendingClaimed]
		if n.TaskID != e.TaskID || r.v.ActiveSlots >= r.m.Graph.MaxParallel || n.MaxModelRequests > r.m.Graph.TotalMaxModelRequests-r.v.ClaimedModelRequests {
			return ErrConflict
		}
		claim, err := goalDAGParentClaimDigestV1(r.m, GoalDAGParentCapacityEventV1{NodeDigest: n.NodeDigest, TaskID: n.TaskID, Sequence: e.Sequence, At: e.At})
		if err != nil {
			return err
		}
		r.claims[e.TaskID] = &nativeWindowClaimV2{view: GoalDAGNativeWindowClaimViewV2{TaskID: e.TaskID, WindowDigest: r.pending.Digest, NodeDigest: n.NodeDigest, ClaimDigest: claim, ClaimSequence: e.Sequence, ClaimEventHash: e.EventHash}}
		r.pendingClaimed++
		r.v.ActiveSlots++
		r.v.ClaimedModelRequests += n.MaxModelRequests
	case GoalDAGNativeWindowBornV2:
		if e.TaskID != "" || e.Selection != nil || e.Ask != nil || e.Accepted != nil || e.ParkedEventHash != "" || !r.birthValid(e.Birth) {
			return ErrConflict
		}
		for _, b := range e.Birth.Children {
			c := r.claims[b.TaskID]
			c.birth = b
			c.bornAt = e.At
			c.lastActivityAt = e.At
			c.view.Born = true
			c.view.BirthDigest = e.Birth.Digest
			for _, h := range []string{b.AttachedTaskDigest, b.AttachedBindingDigest, b.SelectionDigest, b.WorkflowCreatedHash, b.WorkflowStartedHash, b.RunCreatedHash, b.RunStartedHash, b.PermissionRouteDigest} {
				r.usedHashes[h] = true
			}
		}
		r.pending = nil
		r.pendingClaimed = 0
	case GoalDAGNativeWindowParkV2, GoalDAGNativeWindowReacquireV2:
		if e.Selection != nil || e.Birth != nil || e.Accepted != nil || !r.askValid(c, e.Ask) || r.usedEpochs[[2]string{e.Ask.RunID, e.Ask.ObservationEpochDigest}] {
			return ErrConflict
		}
		a := *e.Ask
		if e.Kind == GoalDAGNativeWindowParkV2 {
			if c.view.Parked || e.ParkedEventHash != "" || r.usedAskHashes[a.AskEventHash] || r.usedHashes[a.AskEventHash] || r.usedOperations[[2]string{a.RunID, a.OperationID}] || c.ask != nil && !goalDAGParentLaterAskV1(c.ask, &a) {
				return ErrConflict
			}
			c.view.Parked = true
			c.view.ParkedEventHash = e.EventHash
			r.v.ActiveSlots--
			r.usedAskHashes[a.AskEventHash] = true
			r.usedOperations[[2]string{a.RunID, a.OperationID}] = true
		} else {
			if !c.view.Parked || e.ParkedEventHash != c.view.ParkedEventHash || !goalDAGParentSameAskV1(c.ask, &a) || c.ask.ObservationEpochDigest == a.ObservationEpochDigest || r.v.ActiveSlots >= r.m.Graph.MaxParallel {
				return ErrConflict
			}
			c.view.Parked = false
			c.view.ParkedEventHash = ""
			r.v.ActiveSlots++
		}
		c.ask = &a
		c.lastActivityAt = e.At
		r.usedEpochs[[2]string{a.RunID, a.ObservationEpochDigest}] = true
	case GoalDAGNativeWindowAcceptedV2:
		if e.Selection != nil || e.Birth != nil || e.Ask != nil || e.ParkedEventHash != "" || !r.acceptedValid(c, e.Accepted, e.At) {
			return ErrConflict
		}
		p := e.Accepted
		c.view.Accepted = true
		c.view.AcceptedProofDigest = p.Digest
		c.view.AcceptedEventHash = e.EventHash
		r.v.ActiveSlots--
		r.usedRuns[p.Program.RunID] = true
		r.usedCreations[p.Program.CreationEventID] = true
		for _, h := range []string{p.CompletedTaskDigest, p.CompletionReceiptDigest, p.ReviewFinishedHash, p.GateHash, p.FinishedHash, p.Worker.Hash, p.Program.Hash, p.Reviewer.Hash, p.ReviewReceiptSHA256, p.ReviewReportSHA256, p.DecisionDigest} {
			r.usedHashes[h] = true
		}
	default:
		return ErrConflict
	}
	if r.owedEvents() > r.p.MaxEvents-e.Sequence {
		return ErrConflict
	}
	r.v.ParentSequence = e.Sequence
	r.v.ParentRevision = r.m.Graph.GoalRevision + 1 + e.Sequence
	r.v.HeadDigest = e.EventHash
	r.last = e.At
	return nil
}
func replayNativeWindowV2(parent Task, p GoalDAGNativeWindowPolicyV2, events []GoalDAGNativeWindowEventV2) (*nativeWindowReplayV2, error) {
	r, e := newNativeWindowReplayV2(parent, p)
	if e != nil || uint64(len(events)) > p.MaxEvents {
		return nil, ErrConflict
	}
	for _, event := range events {
		if e = r.apply(event); e != nil {
			return nil, e
		}
	}
	for _, n := range r.m.Graph.Nodes {
		if c := r.claims[n.TaskID]; c != nil {
			r.v.Claims = append(r.v.Claims, c.view)
		}
	}
	if r.pending != nil {
		r.v.PendingWindowDigest = r.pending.Digest
	}
	return r, nil
}
func ReadGoalDAGNativeWindowShadowV2(parent Task, p GoalDAGNativeWindowPolicyV2, events []GoalDAGNativeWindowEventV2) (GoalDAGNativeWindowViewV2, error) {
	r, e := replayNativeWindowV2(parent, p, events)
	if e != nil {
		return GoalDAGNativeWindowViewV2{}, e
	}
	return r.v, nil
}
func PreviewGoalDAGNativeWindowV2(parent Task, p GoalDAGNativeWindowPolicyV2, events []GoalDAGNativeWindowEventV2, at time.Time) (GoalDAGNativeWindowSelectionV2, error) {
	r, e := replayNativeWindowV2(parent, p, events)
	if e != nil {
		return GoalDAGNativeWindowSelectionV2{}, e
	}
	return r.preview(at)
}

// Only canonical shadow event construction. Exact expected head required;
// existing Task storage/authority never sees or accepts this event type.
func DraftGoalDAGNativeWindowShadowV2(parent Task, p GoalDAGNativeWindowPolicyV2, events []GoalDAGNativeWindowEventV2, expectedHead string, draft GoalDAGNativeWindowEventV2) (GoalDAGNativeWindowEventV2, error) {
	var zero GoalDAGNativeWindowEventV2
	r, e := replayNativeWindowV2(parent, p, events)
	if e != nil || r.v.HeadDigest != expectedHead || draft.PolicyDigest != "" || draft.Sequence != 0 || draft.PreviousHash != "" || draft.EventHash != "" {
		return zero, ErrConflict
	}
	if x := draft.Selection; x != nil {
		q := *x
		q.Nodes = slices.Clone(x.Nodes)
		for i := range q.Nodes {
			q.Nodes[i].Prerequisites = slices.Clone(x.Nodes[i].Prerequisites)
		}
		draft.Selection = &q
	}
	if x := draft.Birth; x != nil {
		q := *x
		q.Children = slices.Clone(x.Children)
		draft.Birth = &q
	}
	if x := draft.Ask; x != nil {
		q := *x
		draft.Ask = &q
	}
	if x := draft.Accepted; x != nil {
		q := *x
		draft.Accepted = &q
	}
	draft.PolicyDigest = p.Digest
	draft.Sequence = r.v.ParentSequence + 1
	draft.PreviousHash = r.v.HeadDigest
	draft.EventHash, e = draft.ExpectedHash()
	if e != nil || r.apply(draft) != nil {
		return zero, ErrConflict
	}
	return draft, nil
}
