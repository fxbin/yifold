package task

import (
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func b213Fixture(t *testing.T, reviewers bool) (Task, GoalDAGParentCapacityMandateV1, GoalDAGParentNativeRosterV1, contract.ScopedPermissionReviewV1) {
	t.Helper()
	_, old, _ := b190Fixture(t, 2)
	parent, e := New(b190Digest(1), Definition{Goal: "static original cohort", Criteria: []contract.AcceptanceCriterion{{ID: "a", Statement: "A", Required: true, Checks: []string{"a-check"}}, {ID: "b", Statement: "B", Required: true, Checks: []string{"b-check"}}}}, b190At(10))
	if e != nil {
		t.Fatal(e)
	}
	d, e := GoalDAGChildTaskDigestV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	g := old.Graph
	g.GoalID = parent.ID
	g.GoalRevision = parent.Revision
	g.ParentTaskDigest = d
	g.AcceptanceDigest = parent.Definition.AcceptanceDigest
	g.Nodes = nil
	g.TotalMaxModelRequests = 0
	for _, n := range old.Graph.Nodes {
		if len(n.DependsOn) == 0 {
			g.Nodes = append(g.Nodes, n)
			g.TotalMaxModelRequests += n.MaxModelRequests
		}
	}
	if len(g.Nodes) != 2 {
		t.Fatal("static fixture")
	}
	mandate, e := NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b190Digest(99), b190At(20), b190At(1000))
	if e != nil {
		t.Fatal(e)
	}
	var members []GoalDAGParentNativeMemberV1
	for i, n := range mandate.Graph.Nodes {
		nd, _ := n.Digest()
		leaf := &GoalDAGReviewedPatchLeafV1{Path: "src/exact.txt", Mode: "update", InitialPreimage: b190Digest(100 + i), MaxFootprintBytes: 64}
		if i == 0 {
			leaf.Mode = "create"
			leaf.InitialPreimage = "absent"
		}
		worker := GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: "worker", ConfigFingerprint: b190Digest(200 + i), ToolManifestDigest: b190Digest(300 + i)}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: n.MaxModelRequests - 1, PatchLeaf: leaf}
		members = append(members, worker)
		if reviewers {
			other := worker
			other.Subject.Role = "reviewer"
			other.Subject.RunID = string(domain.NewRunID())
			other.Subject.SessionID = domain.NewID("session")
			other.Subject.ConfigFingerprint = b190Digest(400 + i)
			other.Subject.ToolManifestDigest = b190Digest(500 + i)
			other.CreationEventID = domain.NewID("evt")
			other.MaxModelRequests = 1
			other.PatchLeaf = nil
			members = append(members, other)
		}
	}
	roster, e := NewGoalDAGParentNativeRosterV1(mandate, members)
	if e != nil {
		t.Fatal(e)
	}
	anchor, e := roster.ScopeAnchorDigest(mandate)
	if e != nil {
		t.Fatal(e)
	}
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: string(parent.ID), ScopeRevision: parent.Revision, ScopeAnchorDigest: anchor, IssuedAt: b190At(22), ExpiresAt: b190At(900), Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}}
	for _, m := range roster.Members {
		if m.PatchLeaf != nil {
			review.Subjects = append(review.Subjects, m.Subject)
			review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: m.Subject.RunID, Path: m.PatchLeaf.Path})
		}
	}
	if e = roster.ValidateScopedReview(mandate, review); e != nil {
		t.Fatal(e)
	}
	return parent, mandate, roster, review
}
func b213Clone(r GoalDAGParentNativeRosterV1) GoalDAGParentNativeRosterV1 {
	out := r
	out.Members = make([]GoalDAGParentNativeMemberV1, len(r.Members))
	for i, m := range r.Members {
		out.Members[i] = m.clone()
	}
	return out
}
func TestGoalDAGNativeRosterB213aExactLiteral(t *testing.T) {
	for _, reviewers := range []bool{false, true} {
		_, p, r, v := b213Fixture(t, reviewers)
		for _, m := range r.Members {
			if m.PatchLeaf == nil {
				if r.AllowsLiteral(p, v, m.Subject, "src/exact.txt", "create", "absent", 1) {
					t.Fatal("reviewer patch")
				}
				continue
			}
			l := m.PatchLeaf
			if !r.AllowsLiteral(p, v, m.Subject, l.Path, l.Mode, l.InitialPreimage, l.MaxFootprintBytes) {
				t.Fatal("literal reviewed leaf denied")
			}
			// Existing generic scope root accepts a descendant by design. Native P0
			// must use the stricter exact-leaf match without changing B168 semantics.
			if !v.ContainsPatchPath(m.Subject.RunID, l.Path+"/child") || r.AllowsLiteral(p, v, m.Subject, l.Path+"/child", l.Mode, l.InitialPreimage, 1) {
				t.Fatal("native literal became broad prefix")
			}
			for _, candidate := range []struct {
				path, mode, before string
				bytes              uint64
			}{{"src/other.txt", l.Mode, l.InitialPreimage, 1}, {l.Path, "delete", l.InitialPreimage, 1}, {l.Path, l.Mode, b190Digest(999), 1}, {l.Path, l.Mode, l.InitialPreimage, 65}, {l.Path, l.Mode, l.InitialPreimage, 0}} {
				if r.AllowsLiteral(p, v, m.Subject, candidate.path, candidate.mode, candidate.before, candidate.bytes) {
					t.Fatal("outside declared literal allowed", candidate)
				}
			}
			foreign := m.Subject
			foreign.RunID = string(domain.NewRunID())
			if r.AllowsLiteral(p, v, foreign, l.Path, l.Mode, l.InitialPreimage, 1) {
				t.Fatal("foreign Run allowed")
			}
		}
		// A cloned new roster receives different review anchor on any member
		// coordinate/resource change. Original scope cannot silently follow it.
		for _, kind := range []string{"config", "registry", "session", "creation", "run", "literal", "preimage", "footprint"} {
			c := b213Clone(r)
			i := 0
			for c.Members[i].PatchLeaf == nil {
				i++
			}
			m := &c.Members[i]
			switch kind {
			case "config":
				m.Subject.ConfigFingerprint = b190Digest(900)
			case "registry":
				m.Subject.ToolManifestDigest = b190Digest(900)
			case "session":
				m.Subject.SessionID = domain.NewID("session")
			case "creation":
				m.CreationEventID = domain.NewID("evt")
			case "run":
				m.Subject.RunID = string(domain.NewRunID())
			case "literal":
				m.PatchLeaf.Path = "src/new.txt"
			case "preimage":
				m.PatchLeaf.Mode = "update"
				m.PatchLeaf.InitialPreimage = b190Digest(900)
			case "footprint":
				m.PatchLeaf.MaxFootprintBytes = 62
			}
			if c.Validate(p) == nil {
				t.Fatal("frozen roster tamper accepted", kind)
			}
			newRoster, e := NewGoalDAGParentNativeRosterV1(p, c.Members)
			if e != nil {
				t.Fatal("legitimate new candidate should be separately reviewable", kind, e)
			}
			if newRoster.Digest == r.Digest || newRoster.ValidateScopedReview(p, v) == nil {
				t.Fatal("original reviewed scope widened", kind)
			}
		}
	}
}
func TestGoalDAGNativeRosterB213aBadRoster(t *testing.T) {
	_, p, r, _ := b213Fixture(t, true)
	for _, name := range []string{"duplicate Run", "duplicate creation", "duplicate session", "same role", "missing worker", "partial reviewer", "reviewer leaf", "worker no leaf", "hidden path", "alias path", "control path", "delete", "create hash", "update absent", "zero footprint", "over footprint", "physical", "plan", "node", "task rev", "workspace", "unknown task", "bad request split", "zero request", "program role", "role substitution"} {
		t.Run(name, func(t *testing.T) {
			q := b213Clone(r)
			m := &q.Members[1]
			if m.PatchLeaf == nil {
				t.Fatal("fixture order")
			}
			switch name {
			case "duplicate Run":
				m.Subject.RunID = q.Members[0].Subject.RunID
			case "duplicate creation":
				m.CreationEventID = q.Members[0].CreationEventID
			case "duplicate session":
				m.Subject.SessionID = q.Members[0].Subject.SessionID
			case "same role":
				q.Members = append(q.Members, q.Members[1].clone())
			case "missing worker":
				q.Members = append(q.Members[:1], q.Members[2:]...)
			case "partial reviewer":
				q.Members = q.Members[1:]
			case "reviewer leaf":
				q.Members[0].PatchLeaf = m.PatchLeaf
			case "worker no leaf":
				m.PatchLeaf = nil
			case "hidden path":
				m.PatchLeaf.Path = ".git/config"
			case "alias path":
				m.PatchLeaf.Path = "src/../file"
			case "control path":
				m.PatchLeaf.Path = "src/a\x01b"
			case "delete":
				m.PatchLeaf.Mode = "delete"
			case "create hash":
				m.PatchLeaf.Mode = "create"
				m.PatchLeaf.InitialPreimage = b190Digest(4)
			case "update absent":
				m.PatchLeaf.Mode = "update"
				m.PatchLeaf.InitialPreimage = "absent"
			case "zero footprint":
				m.PatchLeaf.MaxFootprintBytes = 0
			case "over footprint":
				m.PatchLeaf.MaxFootprintBytes = contract.ScopedPermissionMaxPatchBytesV1 + 1
			case "physical":
				m.PhysicalScopeDigest = b190Digest(990)
			case "plan":
				m.ReviewedPlanDigest = b190Digest(990)
			case "node":
				m.NodeDigest = b190Digest(990)
			case "task rev":
				m.Subject.TaskRevision++
			case "workspace":
				m.Subject.WorkspaceHash = b190Digest(990)
			case "unknown task":
				m.Subject.TaskID = "task_unknown"
			case "bad request split":
				m.MaxModelRequests++
			case "zero request":
				m.MaxModelRequests = 0
			case "program role":
				m.Subject.Role = "program"
			case "role substitution":
				m.Subject.Role = "standalone"
			}
			if _, e := NewGoalDAGParentNativeRosterV1(p, q.Members); e == nil {
				t.Fatal("invalid roster", name)
			}
		})
	}
	_, dependent, _ := b190Fixture(t, 2)
	if _, e := NewGoalDAGParentNativeRosterV1(dependent, r.Members); e == nil {
		t.Fatal("descendant admitted")
	}
	g := p.Graph
	g.MaxParallel = 1
	serial, e := NewGoalDAGParentCapacityMandateV1(g, p.Principal, p.ApprovalReceiptDigest, p.ApprovedAt, p.ExpiresAt)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = NewGoalDAGParentNativeRosterV1(serial, r.Members); e == nil {
		t.Fatal("not parallel ready cohort")
	}
}
func TestGoalDAGNativeRosterB213aScopeReviewDrift(t *testing.T) {
	_, p, r, review := b213Fixture(t, true)
	for _, name := range []string{"foreign anchor", "scope goal", "scope revision", "expired parent", "preapproved", "role reviewer", "extra subject", "foreign config", "prefix path", "descendant path", "wrong Run root", "extra leaf", "over actions", "over bytes", "under per leaf cap", "program budget", "reorder subjects"} {
		t.Run(name, func(t *testing.T) {
			v := review
			v.Subjects = append([]contract.ScopedPermissionSubjectV1(nil), review.Subjects...)
			v.PatchRoots = append([]contract.ScopedPermissionPatchRootV1(nil), review.PatchRoots...)
			switch name {
			case "foreign anchor":
				v.ScopeAnchorDigest = b190Digest(800)
			case "scope goal":
				v.ScopeID = "other"
			case "scope revision":
				v.ScopeRevision++
			case "expired parent":
				v.ExpiresAt = p.ExpiresAt.Add(1)
			case "preapproved":
				v.IssuedAt = p.ApprovedAt.Add(-1)
			case "role reviewer":
				v.Subjects[0].Role = "reviewer"
			case "extra subject":
				v.Subjects = append(v.Subjects, r.Members[0].Subject)
			case "foreign config":
				v.Subjects[0].ConfigFingerprint = b190Digest(1234)
			case "prefix path":
				v.PatchRoots[0].Path = "src"
			case "descendant path":
				v.PatchRoots[0].Path += "" + "/child"
			case "wrong Run root":
				v.PatchRoots[0].SubjectRunID = v.Subjects[1].RunID
			case "extra leaf":
				v.PatchRoots = append(v.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: v.Subjects[0].RunID, Path: "another.txt"})
			case "over actions":
				v.Budget.MaxActions++
			case "over bytes":
				v.Budget.MaxPatchBytes++
			case "under per leaf cap":
				v.Budget.MaxSinglePatchBytes--
			case "program budget":
				v.Budget.MaxPrograms = 1
			case "reorder subjects":
				v.Subjects[0], v.Subjects[1] = v.Subjects[1], v.Subjects[0]
			}
			if e := r.ValidateScopedReview(p, v); e == nil {
				t.Fatal("expanded/drifted scope approved", name)
			}
		})
	}
}
func TestGoalDAGNativeRosterB213aSharedOutputIdentity(t *testing.T) {
	_, p, r, _ := b213Fixture(t, true)
	review := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: p.Graph.ParentScopeDigest, ReviewedPlanDigest: p.GraphDigest, GrantDigest: p.MandateDigest, TotalOutput: 1000, ReviewerReserve: 200}
	var members []GoalDAGParentSharedOutputMemberV1
	for i, m := range r.Members {
		d, e := m.NativeCoordinateDigest()
		if e != nil {
			t.Fatal(e)
		}
		id := b190Digest(500 + i)
		s := m.Subject
		review.Participants = append(review.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: s.Role, RunID: domain.RunID(s.RunID), CreationEventID: m.CreationEventID, WorkspaceHash: s.WorkspaceHash, PhysicalScopeDigest: m.PhysicalScopeDigest, ConfigFingerprint: s.ConfigFingerprint, MinRequestOutput: 1, MaxRequestOutput: 100})
		members = append(members, GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: ID(s.TaskID), NodeDigest: m.NodeDigest, NativeCoordinateDigest: d, MaxModelRequests: m.MaxModelRequests})
	}
	sort.Slice(review.Participants, func(i, j int) bool { return review.Participants[i].ID < review.Participants[j].ID })
	sort.Slice(members, func(i, j int) bool { return members[i].ParticipantID < members[j].ParticipantID })
	makeMandate := func(rr contract.SharedModelOutputBudgetReviewV1, mm []GoalDAGParentSharedOutputMemberV1) GoalDAGParentSharedOutputMandateV1 {
		g, e := NewGoalDAGParentSharedOutputMandateV1(p, rr, mm, p.Principal, b190Digest(900), b190At(22), b190At(900))
		if e != nil {
			t.Fatal(e)
		}
		return g
	}
	if e := r.ValidateSharedOutput(p, makeMandate(review, members)); e != nil {
		t.Fatal(e)
	}
	altered := append([]GoalDAGParentSharedOutputMemberV1(nil), members...)
	altered[0].NativeCoordinateDigest = b190Digest(1800)
	if e := r.ValidateSharedOutput(p, makeMandate(review, altered)); e == nil {
		t.Fatal("B207 arbitrary digest mistaken for common roster coordinate")
	}
	alteredReview := review
	alteredReview.Participants = append([]contract.SharedModelOutputParticipantV1(nil), review.Participants...)
	alteredReview.Participants[0].RunID = domain.NewRunID()
	if e := r.ValidateSharedOutput(p, makeMandate(alteredReview, members)); e == nil {
		t.Fatal("B207 minted independent Run")
	}
	// Member coordinate digest deliberately does not depend on reviewed leaf.
	c := b213Clone(r)
	i := 0
	for c.Members[i].PatchLeaf == nil {
		i++
	}
	prev, _ := c.Members[i].NativeCoordinateDigest()
	c.Members[i].PatchLeaf.Path = "src/other.txt"
	next, _ := c.Members[i].NativeCoordinateDigest()
	if prev != next {
		t.Fatal("B207 duplicate coordinate minted for permission change")
	}
}
func TestGoalDAGNativeRosterB213aCurrentClaimOldSourceHolds(t *testing.T) {
	origin, p, r, review := b213Fixture(t, false)
	parent, e := ActivateGoalDAGParentCapacityV1(origin, p, b190At(21))
	if e != nil {
		t.Fatal(e)
	}
	member := r.Members[0]
	s := member.Subject
	if _, e = r.CurrentWorkerClaim(parent, s); e == nil {
		t.Fatal("unclaimed member became authority")
	}
	parent = b190Step(t, parent, GoalDAGParentCapacityClaimV1, ID(s.TaskID), nil, 23)
	claim, e := r.CurrentWorkerClaim(parent, s)
	if e != nil || claim.TaskID != ID(s.TaskID) {
		t.Fatal("actual original claim unavailable", e)
	}
	wrong := s
	wrong.RunID = string(domain.NewRunID())
	if _, e = r.CurrentWorkerClaim(parent, wrong); e == nil {
		t.Fatal("new Run inferred from current claim")
	}
	// Existing legacy attachment coordinates may match every preallocated ID.
	// They still cannot supply the new native parent mandate marker/authority.
	a := GoalDAGClaimAttachmentV1{Version: 1, PreparedRevision: s.TaskRevision - 1, PreparedUpdatedAt: b190At(24), PreparedTaskDigest: b190Digest(40), BindingDigest: b190Digest(41), CreatedSequence: 1, CreatedEventID: domain.NewID("wfe"), CreatedAt: b190At(25), CreatedEventHash: strings.TrimPrefix(b190Digest(42), "sha256:"), CreatedMarkerDigest: b190Digest(43), SessionID: s.SessionID, WorkerRunID: s.RunID, WorkerCreationEventID: member.CreationEventID, WorkerConfigFingerprint: s.ConfigFingerprint}
	body := domain.RunCreatedPayload{Task: "old native unmarked", Workspace: "/synthetic", SessionID: s.SessionID, ConfigFingerprint: s.ConfigFingerprint}
	raw, _ := json.Marshal(body)
	event, e := domain.NewEvent(domain.EventDraft{RunID: domain.RunID(s.RunID), EventID: member.CreationEventID, WorkspaceHash: s.WorkspaceHash, Type: domain.EventRunCreated, OccurredAt: b190At(26), Payload: raw}, 1, domain.GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = domain.Replay([]domain.Event{event}); e != nil {
		t.Fatal("old factual history should remain readable", e)
	}
	if e = r.CheckWorkerCoordinateFacts(parent, review, s, a, b190Digest(44), event); e == nil {
		t.Fatal("old unmarked source fabricated native parent authority")
	}
	// Current B195 old legacy parent marker carries the previous graph grant,
	// not the new schema10 native reviewed mandate. No positive fake substitute.
	route := domain.GoalDAGPermissionRouteV1{Version: 1, Mode: domain.GoalDAGPermissionSmartV1, Execution: domain.GoalDAGPermissionPatchV1, GoalID: string(p.Graph.GoalID), GoalRevision: p.Graph.GoalRevision, ParentScopeDigest: p.Graph.ParentScopeDigest, ParentTaskDigest: p.Graph.ParentTaskDigest, AcceptanceDigest: p.Graph.AcceptanceDigest, GraphDigest: p.GraphDigest, ParentGrantDigest: b190Digest(99), ParentApprovalReceiptDigest: p.ApprovalReceiptDigest, ParentAcceptedAt: p.ApprovedAt, ParentExpiresAt: p.ExpiresAt, NodeDigest: member.NodeDigest, ClaimDigest: claim.ClaimDigest, AttachedTaskDigest: b190Digest(44), ReviewedPlanDigest: member.ReviewedPlanDigest, WorkflowID: GoalDAGClaimWorkflowIDV1(claim.ClaimDigest), WorkflowCreatedHash: "sha256:" + a.CreatedEventHash, WorkerStartedHash: b190Digest(45), TaskID: s.TaskID, TaskRevision: s.TaskRevision, WorkerRunID: domain.RunID(s.RunID), WorkerCreationEventID: member.CreationEventID, SessionID: s.SessionID, WorkspaceHash: s.WorkspaceHash, ConfigFingerprint: s.ConfigFingerprint, ToolManifestDigest: s.ToolManifestDigest, OwnerScopeDigest: b190Digest(46), PrincipalDigest: b190Digest(47)}
	body.GoalDAGPermissionRouteV1 = &route
	raw, _ = json.Marshal(struct {
		domain.RunCreatedPayload
		TaskRef   contract.Ref `json:"task_ref"`
		ConfigRef contract.Ref `json:"config_ref"`
		Max       uint64       `json:"workflow_max_model_requests"`
	}{body, contract.Ref{SHA256: b190Digest(48), Bytes: 4, MediaType: "application/vnd.yifold.workflow-run+json"}, contract.Ref{SHA256: b190Digest(49), Bytes: 4, MediaType: "application/json"}, member.MaxModelRequests})
	event, e = domain.NewEvent(domain.EventDraft{RunID: domain.RunID(s.RunID), EventID: member.CreationEventID, WorkspaceHash: s.WorkspaceHash, Type: domain.EventRunCreated, OccurredAt: b190At(26), Payload: raw}, 1, domain.GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	projection, e := domain.Replay([]domain.Event{event})
	if e != nil {
		t.Fatal(e)
	}
	rr, _, paired := projection.GoalDAGPermissionFactsV1()
	if paired || !reflect.DeepEqual(rr, route) {
		t.Fatal("expected actual old route facts, not admission")
	}
	if e = r.CheckWorkerCoordinateFacts(parent, review, s, a, b190Digest(44), event); e == nil {
		t.Fatal("old graph route mistaken for native parent mandate")
	}
	// Even a forged old v1 marker with both digest values equal cannot
	// establish a native child discriminator. This is deliberately negative.
	route.ParentMandateDigest = p.MandateDigest
	route.ParentGrantDigest = p.MandateDigest
	body.GoalDAGPermissionRouteV1 = &route
	raw, _ = json.Marshal(struct {
		domain.RunCreatedPayload
		TaskRef   contract.Ref `json:"task_ref"`
		ConfigRef contract.Ref `json:"config_ref"`
		Max       uint64       `json:"workflow_max_model_requests"`
	}{body, contract.Ref{SHA256: b190Digest(48), Bytes: 4, MediaType: "application/vnd.yifold.workflow-run+json"}, contract.Ref{SHA256: b190Digest(49), Bytes: 4, MediaType: "application/json"}, member.MaxModelRequests})
	event, e = domain.NewEvent(domain.EventDraft{RunID: domain.RunID(s.RunID), EventID: member.CreationEventID, WorkspaceHash: s.WorkspaceHash, Type: domain.EventRunCreated, OccurredAt: b190At(26), Payload: raw}, 1, domain.GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = domain.Replay([]domain.Event{event}); e != nil {
		t.Fatal("old wire shape fixture invalid", e)
	}
	if e = r.CheckWorkerCoordinateFacts(parent, review, s, a, b190Digest(44), event); !errors.Is(e, ErrGoalDAGNativeBindingUnavailableV1) {
		t.Fatal("same-value old wire not explicit native binding HOLD", e)
	}

}

func TestGoalDAGNativeRosterB213aDistinctScopeGrant(t *testing.T) {
	_, p, r, review := b213Fixture(t, true)
	d, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: "grant_fixture", OwnerScopeDigest: b190Digest(81), PrincipalDigest: b190Digest(82), Review: review, ReviewDigest: d, ConsentID: "consent_fixture", ConsentProofDigest: b190Digest(83), ApprovedAt: b190At(23)}
	if e = r.ValidateScopedGrant(p, g); e != nil {
		t.Fatal("typed separately reviewed grant", e)
	}
	// A graph receipt is not the scope decision even if the other fields match.
	g.ConsentProofDigest = p.ApprovalReceiptDigest
	if g.Validate() != nil {
		t.Fatal("fixture should remain shape-valid")
	}
	if e = r.ValidateScopedGrant(p, g); e == nil {
		t.Fatal("old graph approval substituted for scope consent")
	}
}

func TestGoalDAGNativeRosterB213aConstructorClones(t *testing.T) {
	_, p, r, _ := b213Fixture(t, false)
	members := append([]GoalDAGParentNativeMemberV1(nil), r.Members...)
	original, e := NewGoalDAGParentNativeRosterV1(p, members)
	if e != nil {
		t.Fatal(e)
	}
	members[0].PatchLeaf.Path = "other.txt"
	if e = original.Validate(p); e != nil {
		t.Fatal("validated roster aliased caller leaf", e)
	}
}
