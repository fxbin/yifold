// Static reviewed native coordinates for one original Goal cohort. This is
// pure evidence: no generated coordinates, grants, child binding or live token.
package task

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// One literal file leaf per Worker in P0. The actual owner must independently
// pin root/ancestor/leaf identity and current preimage, and prevent a second
// consumption of this member leaf. A directory prefix is never authority.
type GoalDAGReviewedPatchLeafV1 struct {
	Path              string `json:"path"`
	Mode              string `json:"mode"`
	InitialPreimage   string `json:"initial_preimage"`
	MaxFootprintBytes uint64 `json:"max_footprint_bytes"`
}

func (p GoalDAGReviewedPatchLeafV1) Valid() bool {
	if !utf8.ValidString(p.Path) || !contract.ValidScopedPermissionPathV1(p.Path) || strings.IndexFunc(p.Path, unicode.IsControl) >= 0 || string(contract.Redact([]byte(p.Path))) != p.Path || p.MaxFootprintBytes == 0 || p.MaxFootprintBytes > contract.ScopedPermissionMaxPatchBytesV1 {
		return false
	}
	return p.Mode == "create" && p.InitialPreimage == "absent" || p.Mode == "update" && contract.ValidEvidenceDigest(p.InitialPreimage)
}
func (p GoalDAGReviewedPatchLeafV1) Allows(path, mode, before string, footprint uint64) bool {
	return p.Valid() && path == p.Path && mode == p.Mode && before == p.InitialPreimage && footprint > 0 && footprint <= p.MaxFootprintBytes
}

// The Subject is the same B168 reviewed subject, not a second identity shape.
// Reviewer coordinates may be preallocated for B207; they never receive an
// automatic file mutation subject or leaf in this roster.
type GoalDAGParentNativeMemberV1 struct {
	Subject             contract.ScopedPermissionSubjectV1 `json:"subject"`
	CreationEventID     string                             `json:"creation_event_id"`
	NodeDigest          string                             `json:"node_digest"`
	PhysicalScopeDigest string                             `json:"physical_scope_digest"`
	ReviewedPlanDigest  string                             `json:"reviewed_plan_digest"`
	MaxModelRequests    uint64                             `json:"max_model_requests"`
	PatchLeaf           *GoalDAGReviewedPatchLeafV1        `json:"patch_leaf,omitempty"`
}

func (m GoalDAGParentNativeMemberV1) validShape() bool {
	s := m.Subject
	if !s.Valid() || !goalDAGAttachRunIDV1.MatchString(s.RunID) || !goalDAGAttachCreationIDV1.MatchString(m.CreationEventID) || !goalDAGAttachSessionIDV1.MatchString(s.SessionID) || !contract.ValidEvidenceDigest(m.NodeDigest) || !contract.ValidEvidenceDigest(m.PhysicalScopeDigest) || !contract.ValidEvidenceDigest(m.ReviewedPlanDigest) || m.MaxModelRequests == 0 || m.MaxModelRequests > GoalDAGMaxRequestsV1 {
		return false
	}
	return s.Role == contract.SharedModelOutputWorkerV1 && m.PatchLeaf != nil && m.PatchLeaf.Valid() || s.Role == contract.SharedModelOutputReviewerV1 && m.PatchLeaf == nil
}
func (m GoalDAGParentNativeMemberV1) key() string { return m.Subject.TaskID + "\x00" + m.Subject.Role }
func (m GoalDAGParentNativeMemberV1) clone() GoalDAGParentNativeMemberV1 {
	if m.PatchLeaf != nil {
		p := *m.PatchLeaf
		m.PatchLeaf = &p
	}
	return m
}

// The common original coordinate digest is shared with B207. It excludes the
// patch-leaf permission, which is independently bound in the full roster.
func (m GoalDAGParentNativeMemberV1) NativeCoordinateDigest() (string, error) {
	if !m.validShape() {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              contract.ScopedPermissionSubjectV1
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{m.Subject, m.CreationEventID, m.NodeDigest, m.PhysicalScopeDigest, m.ReviewedPlanDigest, m.MaxModelRequests})
}

type GoalDAGParentNativeRosterV1 struct {
	Version             int                           `json:"version"`
	ParentMandateDigest string                        `json:"parent_mandate_digest"`
	GraphDigest         string                        `json:"graph_digest"`
	Members             []GoalDAGParentNativeMemberV1 `json:"members"`
	Digest              string                        `json:"digest"`
}

func (r GoalDAGParentNativeRosterV1) expectedDigest() (string, error) {
	r.Digest = ""
	return canonicaljson.Fingerprint("yifold.goal-dag.parent-native-roster.v1", r)
}
func (r GoalDAGParentNativeRosterV1) Validate(parent GoalDAGParentCapacityMandateV1) error {
	if parent.Validate() != nil || r.Version != 1 || r.ParentMandateDigest != parent.MandateDigest || r.GraphDigest != parent.GraphDigest || len(parent.Graph.Nodes) < 2 || len(parent.Graph.Nodes) > parent.Graph.MaxParallel || len(r.Members) < len(parent.Graph.Nodes) || len(r.Members) > 2*len(parent.Graph.Nodes) || len(r.Members) > contract.ScopedPermissionMaxSubjectsV1 {
		return ErrConflict
	}
	nodes := map[string]GoalDAGNodeV1{}
	for _, n := range parent.Graph.Nodes {
		if len(n.DependsOn) != 0 || n.Plan.TaskRevision > GoalDAGMaxRequestsV1-2 {
			return ErrConflict
		}
		nodes[string(n.TaskID)] = n
	}
	roles := map[string]map[string]bool{}
	sums := map[string]uint64{}
	runs := map[string]bool{}
	creations := map[string]bool{}
	sessions := map[string]bool{}
	reviewers := 0
	for i, m := range r.Members {
		s := m.Subject
		n, ok := nodes[s.TaskID]
		nd, e := n.Digest()
		if !ok || e != nil || !m.validShape() || i > 0 && r.Members[i-1].key() >= m.key() || m.NodeDigest != nd || m.PhysicalScopeDigest != n.PhysicalScopeDigest || m.ReviewedPlanDigest != n.Plan.Digest || s.WorkspaceHash != n.WorkspaceHash || s.TaskRevision != n.Plan.TaskRevision+2 || runs[s.RunID] || creations[m.CreationEventID] || sessions[s.SessionID] || m.MaxModelRequests > n.MaxModelRequests-sums[s.TaskID] {
			return ErrConflict
		}
		if roles[s.TaskID] == nil {
			roles[s.TaskID] = map[string]bool{}
		}
		if roles[s.TaskID][s.Role] {
			return ErrConflict
		}
		roles[s.TaskID][s.Role] = true
		sums[s.TaskID] += m.MaxModelRequests
		runs[s.RunID] = true
		creations[m.CreationEventID] = true
		sessions[s.SessionID] = true
		if s.Role == contract.SharedModelOutputReviewerV1 {
			reviewers++
		}
	}
	if reviewers != 0 && reviewers != len(nodes) {
		return ErrConflict
	}
	for id, n := range nodes {
		if !roles[id][contract.SharedModelOutputWorkerV1] || reviewers > 0 && (!roles[id][contract.SharedModelOutputReviewerV1] || sums[id] != n.MaxModelRequests) {
			return ErrConflict
		}
	}
	d, e := r.expectedDigest()
	if e != nil || d != r.Digest {
		return ErrConflict
	}
	return nil
}
func NewGoalDAGParentNativeRosterV1(parent GoalDAGParentCapacityMandateV1, members []GoalDAGParentNativeMemberV1) (GoalDAGParentNativeRosterV1, error) {
	r := GoalDAGParentNativeRosterV1{Version: 1, ParentMandateDigest: parent.MandateDigest, GraphDigest: parent.GraphDigest, Members: make([]GoalDAGParentNativeMemberV1, len(members))}
	for i, m := range members {
		r.Members[i] = m.clone()
	}
	sort.Slice(r.Members, func(i, j int) bool { return r.Members[i].key() < r.Members[j].key() })
	var e error
	r.Digest, e = r.expectedDigest()
	if e != nil || r.Validate(parent) != nil {
		return GoalDAGParentNativeRosterV1{}, ErrConflict
	}
	return r, nil
}
func (r GoalDAGParentNativeRosterV1) ScopeAnchorDigest(parent GoalDAGParentCapacityMandateV1) (string, error) {
	if r.Validate(parent) != nil {
		return "", ErrConflict
	}
	return canonicaljson.Fingerprint("yifold.goal-dag.parent-native-static-scope-anchor.v1", struct {
		ParentMandate, Graph, GraphApprovalReceipt, ParentScope, Roster string
		GoalID                                                          ID
		GoalRevision                                                    uint64
	}{parent.MandateDigest, parent.GraphDigest, parent.ApprovalReceiptDigest, parent.Graph.ParentScopeDigest, r.Digest, parent.Graph.GoalID, parent.Graph.GoalRevision})
}

// The exact B168 review must enumerate Worker subjects and literal leaves from
// this roster, in the same canonical order. B168 prefix matching is not used
// for native patch eligibility; callers must additionally use AllowsLiteral.
func (r GoalDAGParentNativeRosterV1) ValidateScopedReview(parent GoalDAGParentCapacityMandateV1, p contract.ScopedPermissionReviewV1) error {
	a, e := r.ScopeAnchorDigest(parent)
	if e != nil || p.Validate() != nil || p.ScopeKind != "goal" || p.ScopeID != string(parent.Graph.GoalID) || p.ScopeRevision != parent.Graph.GoalRevision || p.ScopeAnchorDigest != a || p.IssuedAt.Before(parent.ApprovedAt) || p.ExpiresAt.After(parent.ExpiresAt) || len(p.Programs) != 0 || p.Budget.MaxPrograms != 0 {
		return ErrConflict
	}
	subjects := []contract.ScopedPermissionSubjectV1{}
	leaves := []contract.ScopedPermissionPatchRootV1{}
	var footprint uint64
	for _, m := range r.Members {
		if m.Subject.Role != contract.SharedModelOutputWorkerV1 {
			continue
		}
		subjects = append(subjects, m.Subject)
		leaves = append(leaves, contract.ScopedPermissionPatchRootV1{SubjectRunID: m.Subject.RunID, Path: m.PatchLeaf.Path})
		if m.PatchLeaf.MaxFootprintBytes > p.Budget.MaxSinglePatchBytes || m.PatchLeaf.MaxFootprintBytes > ^uint64(0)-footprint {
			return ErrConflict
		}
		footprint += m.PatchLeaf.MaxFootprintBytes
	}
	if !reflect.DeepEqual(subjects, p.Subjects) || !reflect.DeepEqual(leaves, p.PatchRoots) || p.Budget.MaxActions > uint64(len(leaves)) || p.Budget.MaxPatchBytes > footprint {
		return ErrConflict
	}
	return nil
}

// The durable declared grant must carry a distinct scope-consent proof. This
// verifies only the typed record, never authenticates the user or physical UID.
func (r GoalDAGParentNativeRosterV1) ValidateScopedGrant(parent GoalDAGParentCapacityMandateV1, g contract.ScopedPermissionGrantV1) error {
	if g.Validate() != nil || r.ValidateScopedReview(parent, g.Review) != nil || g.ConsentProofDigest == parent.ApprovalReceiptDigest || g.ApprovedAt.Before(parent.ApprovedAt) {
		return ErrConflict
	}
	return nil
}
func (r GoalDAGParentNativeRosterV1) AllowsLiteral(parent GoalDAGParentCapacityMandateV1, p contract.ScopedPermissionReviewV1, subject contract.ScopedPermissionSubjectV1, path, mode, before string, footprint uint64) bool {
	if r.ValidateScopedReview(parent, p) != nil {
		return false
	}
	for _, m := range r.Members {
		if m.Subject == subject && m.PatchLeaf != nil {
			return m.PatchLeaf.Allows(path, mode, before, footprint)
		}
	}
	return false
}

// Existing B207 review retains its own distinct budget/consent. Cross-check the
// exact common coordinates, not arbitrary valid digests or independently minted IDs.
func (r GoalDAGParentNativeRosterV1) ValidateSharedOutput(parent GoalDAGParentCapacityMandateV1, m GoalDAGParentSharedOutputMandateV1) error {
	if r.Validate(parent) != nil || !m.valid(parent, m.ApprovedAt) || len(m.Members) != len(r.Members) {
		return ErrConflict
	}
	refs := map[string]GoalDAGParentNativeMemberV1{}
	for _, member := range r.Members {
		d, e := member.NativeCoordinateDigest()
		if e != nil {
			return e
		}
		refs[d] = member
	}
	for i, b := range m.Members {
		p := m.Review.Participants[i]
		expected, ok := refs[b.NativeCoordinateDigest]
		s := expected.Subject
		if !ok || b.TaskID != ID(s.TaskID) || b.NodeDigest != expected.NodeDigest || b.MaxModelRequests != expected.MaxModelRequests || p.Role != s.Role || string(p.RunID) != s.RunID || p.CreationEventID != expected.CreationEventID || p.WorkspaceHash != s.WorkspaceHash || p.PhysicalScopeDigest != expected.PhysicalScopeDigest || p.ConfigFingerprint != s.ConfigFingerprint {
			return ErrConflict
		}
		delete(refs, b.NativeCoordinateDigest)
	}
	if len(refs) != 0 {
		return ErrConflict
	}
	return nil
}

// Factual matching against actual current native parent row replay. This does
// not return a claim/attachment token and does not authenticate physical sources.
func (r GoalDAGParentNativeRosterV1) CurrentWorkerClaim(parent Task, subject contract.ScopedPermissionSubjectV1) (GoalDAGParentCapacityClaimViewV1, error) {
	var zero GoalDAGParentCapacityClaimViewV1
	if parent.GoalDAGParentAuthority == nil || r.Validate(parent.GoalDAGParentAuthority.Mandate) != nil || subject.Role != contract.SharedModelOutputWorkerV1 {
		return zero, ErrConflict
	}
	var member GoalDAGParentNativeMemberV1
	for _, m := range r.Members {
		if m.Subject == subject {
			member = m
			break
		}
	}
	if member.PatchLeaf == nil {
		return zero, ErrConflict
	}
	v, e := ReadGoalDAGParentCapacityV1(parent)
	if e != nil {
		return zero, e
	}
	for _, c := range v.Claims {
		if c.TaskID == ID(subject.TaskID) && c.NodeDigest == member.NodeDigest && c.PhysicalScopeDigest == member.PhysicalScopeDigest && c.MaxModelRequests >= member.MaxModelRequests && !c.Parked && contract.ValidEvidenceDigest(c.ClaimDigest) {
			return c, nil
		}
	}
	return zero, ErrConflict
}

// The present schema cannot positively identify native-parent child binding.
var ErrGoalDAGNativeBindingUnavailableV1 = fmt.Errorf("%w: explicit native parent child binding/route discriminator unavailable", ErrConflict)

// Factual coordinate comparison only. Existing old schema9 attachment evidence
// does not authenticate native parent authority; the future native child
// binding discriminator is separately mandatory in App. Old markers lack the
// native parent mandate and fail this check, even when the IDs coincide.
func (r GoalDAGParentNativeRosterV1) CheckWorkerCoordinateFacts(parent Task, review contract.ScopedPermissionReviewV1, observedSubject contract.ScopedPermissionSubjectV1, attachment GoalDAGClaimAttachmentV1, attachedTaskDigest string, created domain.Event) error {
	if parent.GoalDAGParentAuthority == nil {
		return ErrConflict
	}
	m := parent.GoalDAGParentAuthority.Mandate
	if r.ValidateScopedReview(m, review) != nil || !review.ContainsSubject(observedSubject) || !contract.ValidEvidenceDigest(attachedTaskDigest) {
		return ErrConflict
	}
	claim, e := r.CurrentWorkerClaim(parent, observedSubject)
	if e != nil {
		return e
	}
	var member GoalDAGParentNativeMemberV1
	for _, x := range r.Members {
		if x.Subject == observedSubject {
			member = x
			break
		}
	}
	s := member.Subject
	if member.PatchLeaf == nil || attachment.Version != 1 || attachment.PreparedRevision != s.TaskRevision-1 || attachment.CreatedSequence != 1 || !goalDAGAttachWorkflowEventIDV1.MatchString(attachment.CreatedEventID) || !contract.ValidEvidenceDigest(attachment.PreparedTaskDigest) || !contract.ValidEvidenceDigest(attachment.BindingDigest) || !contract.ValidEvidenceDigest(attachment.CreatedMarkerDigest) || attachment.PreparedUpdatedAt.IsZero() || attachment.CreatedAt.IsZero() || attachment.CreatedAt.Before(attachment.PreparedUpdatedAt) || !review.ActiveAt(created.OccurredAt) || !contract.ValidEvidenceDigest("sha256:"+attachment.CreatedEventHash) || attachment.SessionID != s.SessionID || attachment.WorkerRunID != s.RunID || attachment.WorkerCreationEventID != member.CreationEventID || attachment.WorkerConfigFingerprint != s.ConfigFingerprint || created.Type != domain.EventRunCreated || created.Seq != 1 || string(created.RunID) != s.RunID || created.EventID != member.CreationEventID || created.WorkspaceHash != s.WorkspaceHash || created.OccurredAt.Before(attachment.CreatedAt) {
		return ErrConflict
	}
	projection, e := domain.Replay([]domain.Event{created})
	if e != nil {
		return e
	}
	route, _, paired := projection.GoalDAGPermissionFactsV1()
	if paired || route.Version != 1 || route.ParentMandateDigest != m.MandateDigest || route.ParentApprovalReceiptDigest != m.ApprovalReceiptDigest || route.ParentScopeDigest != m.Graph.ParentScopeDigest || route.ParentTaskDigest != m.Graph.ParentTaskDigest || route.AcceptanceDigest != m.Graph.AcceptanceDigest || route.GraphDigest != m.GraphDigest || route.GoalID != string(m.Graph.GoalID) || route.GoalRevision != m.Graph.GoalRevision || !route.ParentAcceptedAt.Equal(m.ApprovedAt) || !route.ParentExpiresAt.Equal(m.ExpiresAt) || route.NodeDigest != member.NodeDigest || route.ClaimDigest != claim.ClaimDigest || route.WorkflowID != GoalDAGClaimWorkflowIDV1(claim.ClaimDigest) || route.WorkflowCreatedHash != "sha256:"+attachment.CreatedEventHash || route.AttachedTaskDigest != attachedTaskDigest || route.ReviewedPlanDigest != member.ReviewedPlanDigest || route.TaskID != s.TaskID || route.TaskRevision != s.TaskRevision || route.WorkerRunID != created.RunID || route.WorkerCreationEventID != member.CreationEventID || route.SessionID != s.SessionID || route.WorkspaceHash != s.WorkspaceHash || route.ConfigFingerprint != s.ConfigFingerprint || route.ToolManifestDigest != s.ToolManifestDigest || route.Mode != string(review.Mode) || route.Execution != domain.GoalDAGPermissionPatchV1 {
		return ErrConflict
	}
	var body domain.RunCreatedPayload
	if json.Unmarshal(created.Payload, &body) != nil || body.SessionID != s.SessionID || body.ConfigFingerprint != s.ConfigFingerprint {
		return ErrConflict
	}
	// B195 v1 has no authenticated native parent binding discriminator.
	// Even identical old wire digests are not proof; preserve factual coordinates
	// but HOLD this source until the dedicated native child binding is supported.
	return ErrGoalDAGNativeBindingUnavailableV1
}
