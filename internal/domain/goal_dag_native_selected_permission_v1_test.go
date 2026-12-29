package domain

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

type nativeSelectedFixtureB239 struct {
	t      *testing.T
	c      *nativeModeChainB195
	shared *GoalDAGSharedOutputRouteV1
}

func b239Fixture(t *testing.T, mode string) *nativeSelectedFixtureB239 {
	t.Helper()
	d := nativeModeDigestB195
	c := nativeModeFixtureB195(t, GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1)
	r := c.route
	r.ParentMandateDigest = d("5")
	r.TaskRevision = 3
	n := GoalDAGNativeSelectedScopeV1{Version: 1, SelectedMode: mode, ClaimSequence: 4, ClaimPreviousHash: d("b"), ClaimedAt: c.at.Add(-30 * time.Second), ObservedParentSequence: 5, ObservedParentHead: d("9"), ObservedParentUpdatedAt: c.at.Add(-20 * time.Second), PreparedAt: c.at.Add(-10 * time.Second), ExpiresAt: c.at.Add(30 * time.Minute), RosterDigest: d("e"), ChildPhysicalScopeDigest: d("f"), MaxModelRequests: 3, DeclarationSequence: 1, DeclarationEventHash: d("a"), DeclaredAt: c.at.Add(-39 * time.Second), IssueSequence: 2, IssueEventHash: d("c"), IssuedAt: c.at.Add(-38 * time.Second), BindSequence: 3, BindEventHash: d("b"), BoundAt: c.at.Add(-37 * time.Second), ScopePinDigest: d("d"), LiteralPath: "src/a.txt", LiteralMode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
	n.Grant = GoalDAGPermissionScopedGrantV1{GrantID: "grant_native_fixture", GrantDigest: d("4"), ReviewDigest: d("8"), ConsentID: "consent_native_fixture", ConsentProofDigest: d("7"), OwnerScopeDigest: r.OwnerScopeDigest, PrincipalDigest: r.PrincipalDigest, GenesisHeadHash: d("4"), ApprovedAt: c.at.Add(-40 * time.Second), ExpiresAt: c.at.Add(30 * time.Minute)}
	if mode == GoalDAGNativeSelectedScopeCombinedV1 {
		n.ClaimSequence = 6
		n.ObservedParentSequence = 7
		n.ClaimPreviousHash = d("f")
		n.SharedOutputMandateDigest = d("2")
		n.ExpiresAt = c.at.Add(15 * time.Minute)
	}
	n.ObservedParentRevision = r.GoalRevision + 1 + n.ObservedParentSequence
	r.ClaimDigest, _ = n.claimDigest(r)
	r.WorkflowID = "wf_goal_dag_claim_v1_" + r.ClaimDigest[len("sha256:"):]
	n.ClaimEventHash, _ = n.claimEventHash(r)
	n.NativeCoordinateDigest, _ = n.coordinateDigest(r)
	n.Grant.ScopeAnchorDigest, _ = n.scopeAnchor(r)
	n.Grant.ScopeKeyDigest, _ = n.scopeKey(r)
	n.SelectionDigest, _ = n.selectionDigest(r)
	r.NativeSelectedScope = &n
	c.route = r
	if e := r.Validate(); e != nil {
		t.Fatal("native fixture", e)
	}
	f := &nativeSelectedFixtureB239{t: t, c: c}
	if mode == GoalDAGNativeSelectedScopeCombinedV1 {
		sh := GoalDAGSharedOutputRouteV1{Version: 1, SelectedMode: GoalDAGSharedOutputCombinedModeV1, SelectionDigest: n.SelectionDigest, GoalID: r.GoalID, GoalRevision: r.GoalRevision, ParentScopeDigest: r.ParentScopeDigest, ParentMandateDigest: r.ParentMandateDigest, GraphDigest: r.GraphDigest, NodeDigest: r.NodeDigest, ClaimDigest: r.ClaimDigest, ClaimSequence: n.ClaimSequence, ClaimEventHash: n.ClaimEventHash, ObservedParentSequence: n.ObservedParentSequence, ObservedParentRevision: n.ObservedParentRevision, ObservedParentHead: n.ObservedParentHead, RosterDigest: n.RosterDigest, AnchorWorkerCoordinateDigest: n.NativeCoordinateDigest, NativeCoordinateDigest: n.NativeCoordinateDigest, ScopedGrantDigest: n.Grant.GrantDigest, SharedOutputMandateDigest: n.SharedOutputMandateDigest, SharedOutputReviewDigest: d("3"), SharedOutputPinDigest: d("1"), TaskID: r.TaskID, TaskRevision: r.TaskRevision, ChildPhysicalScopeDigest: n.ChildPhysicalScopeDigest, AttachedTaskDigest: r.AttachedTaskDigest, ReviewedPlanDigest: r.ReviewedPlanDigest, WorkflowID: r.WorkflowID, WorkflowCreatedHash: r.WorkflowCreatedHash, StepStartedHash: r.WorkerStartedHash, ParticipantID: d("6"), Role: GoalDAGSharedOutputWorkerRoleV1, MemberRunID: r.WorkerRunID, MemberCreationEventID: r.WorkerCreationEventID, SessionID: r.SessionID, WorkspaceHash: r.WorkspaceHash, ConfigFingerprint: r.ConfigFingerprint, ToolManifestDigest: r.ToolManifestDigest, MaxModelRequests: n.MaxModelRequests, MinRequestOutput: 1, MaxRequestOutput: 32768, ParentAcceptedAt: r.ParentAcceptedAt, PreparedAt: n.PreparedAt, ExpiresAt: n.ExpiresAt}
		if e := sh.Validate(); e != nil {
			t.Fatal("shared fixture", e)
		}
		f.shared = &sh
	}
	return f
}
func (f *nativeSelectedFixtureB239) body() map[string]any {
	b := f.c.createdBody()
	if f.shared != nil {
		b[GoalDAGSharedOutputRouteFieldV1] = *f.shared
	}
	return b
}
func (f *nativeSelectedFixtureB239) create() {
	f.c.add(EventDraft{Type: EventRunCreated, Payload: b117JSON(f.t, f.body())})
}
func (f *nativeSelectedFixtureB239) admissions() (GoalDAGPermissionAdmissionV1, *GoalDAGSharedOutputAdmissionV1) {
	c := f.c
	n := c.route.NativeSelectedScope
	d, _ := c.route.Digest()
	g := n.Grant
	a := GoalDAGPermissionAdmissionV1{Version: 1, RouteDigest: d, CreationSequence: 1, CreationEventHash: "sha256:" + c.events[0].EventHash, ScopedGrant: &g, NativeSelectedScope: &GoalDAGNativeSelectedScopeAdmissionV1{Version: 1, SelectionDigest: n.SelectionDigest, ParentSequence: n.ObservedParentSequence, ParentRevision: n.ObservedParentRevision, ParentHead: n.ObservedParentHead, ScopePinDigest: n.ScopePinDigest, GrantDigest: g.GrantDigest, GenesisHeadHash: g.GenesisHeadHash}}
	if f.shared == nil {
		return a, nil
	}
	sd, _ := f.shared.Digest()
	return a, &GoalDAGSharedOutputAdmissionV1{Version: 1, RouteDigest: sd, CreationSequence: 1, CreationEventHash: a.CreationEventHash, ParentSequence: n.ObservedParentSequence, ParentRevision: n.ObservedParentRevision, ParentHead: n.ObservedParentHead, BudgetHeadHash: f.shared.SharedOutputReviewDigest, AdmittedAt: c.at.Add(time.Second)}
}
func (f *nativeSelectedFixtureB239) startBody(a GoalDAGPermissionAdmissionV1, s *GoalDAGSharedOutputAdmissionV1) json.RawMessage {
	b := map[string]any{"invocation": "fixture", GoalDAGPermissionAdmissionFieldV1: a}
	if s != nil {
		b[GoalDAGSharedOutputAdmissionFieldV1] = s
	}
	return b117JSON(f.t, b)
}
func (f *nativeSelectedFixtureB239) start() {
	a, s := f.admissions()
	draft := EventDraft{RunID: f.c.route.WorkerRunID, WorkspaceHash: f.c.route.WorkspaceHash, Type: EventRunStarted, OccurredAt: f.c.at.Add(time.Second), Payload: f.startBody(a, s)}
	p, e := Replay(f.c.events)
	if e != nil || p.ValidateDraft(draft) != nil {
		f.t.Fatal("selected pair draft", e, p.ValidateDraft(draft))
	}
	f.c.add(draft)
}
func TestGoalDAGNativeSelectedPermissionB239FactPairs(t *testing.T) {
	for _, mode := range []string{GoalDAGNativeSelectedScopeOnlyV1, GoalDAGNativeSelectedScopeCombinedV1} {
		t.Run(mode, func(t *testing.T) {
			f := b239Fixture(t, mode)
			f.create()
			p, e := Replay(f.c.events)
			if e != nil {
				t.Fatal(e)
			}
			r, _, paired := p.GoalDAGPermissionFactsV1()
			if paired || !reflect.DeepEqual(r, f.c.route) {
				t.Fatal("created facts only")
			}
			r.NativeSelectedScope.LiteralPath = "mutated"
			f.start()
			p, e = Replay(f.c.events)
			if e != nil {
				t.Fatal(e)
			}
			r, a, paired := p.GoalDAGPermissionFactsV1()
			want, _ := f.admissions()
			if !paired || !reflect.DeepEqual(r, f.c.route) || !reflect.DeepEqual(a, want) || !a.ScopedGrant.ApprovedAt.Before(p.CreatedAt) {
				t.Fatal("exact native whole Scope pair")
			}
			a.NativeSelectedScope.ParentHead = "mutated"
			a.ScopedGrant.ConsentID = "mutated"
			r.NativeSelectedScope.Grant.GrantID = "mutated"
			rr, aa, _ := p.GoalDAGPermissionFactsV1()
			if !reflect.DeepEqual(rr, f.c.route) || !reflect.DeepEqual(aa, want) {
				t.Fatal("facts pointer alias")
			}
			if p.GoalDAGSharedOutputSelectedV1() != (mode == GoalDAGNativeSelectedScopeCombinedV1) {
				t.Fatal("selected mode leaked")
			}
			turn, attempt := NewTurnID(), NewAttemptID()
			f.c.reject(EventDraft{Type: EventRunResumed, Payload: json.RawMessage(`{"invocation":"legacy","from_seq":1,"workspace_observation":"x"}`)})
			f.c.add(EventDraft{Type: EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)})
			f.c.add(EventDraft{Type: EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, Payload: json.RawMessage(`{"provider":"offline","model":"fixture"}`)})
			f.c.reject(EventDraft{Type: EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, OccurredAt: f.c.route.NativeSelectedScope.ExpiresAt, Payload: json.RawMessage(`{"provider":"offline","model":"fixture"}`)})
			f.c.add(EventDraft{Type: EventModelResponseFinished, TurnID: &turn, AttemptID: &attempt, OccurredAt: f.c.route.NativeSelectedScope.ExpiresAt.Add(time.Second), Payload: json.RawMessage(`{"text":"late admitted fact","semantic_event_count":1}`)})
			if _, e = Replay(f.c.events); e != nil {
				t.Fatal("admitted late factual response lost", e)
			}
		})
	}
}
func TestGoalDAGNativeSelectedPermissionB239CreationTamper(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*GoalDAGPermissionRouteV1)
	}{
		{"no mandate", func(r *GoalDAGPermissionRouteV1) { r.ParentMandateDigest = "" }},
		{"same receipt as graph", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.Grant.ConsentProofDigest = r.ParentApprovalReceiptDigest
		}},
		{"wrong anchor", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.Grant.ScopeAnchorDigest = nativeModeDigestB195("a")
		}},
		{"wrong stable slot", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.Grant.ScopeKeyDigest = nativeModeDigestB195("a")
		}},
		{"claim before scope bind", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.ClaimedAt = r.NativeSelectedScope.BoundAt.Add(-time.Second)
		}},
		{"claim previous hash", func(r *GoalDAGPermissionRouteV1) {
			n := r.NativeSelectedScope
			n.ClaimPreviousHash = nativeModeDigestB195("a")
			n.ClaimEventHash, _ = n.claimEventHash(*r)
			n.SelectionDigest, _ = n.selectionDigest(*r)
		}},
		{"claim hash", func(r *GoalDAGPermissionRouteV1) {
			n := r.NativeSelectedScope
			n.ClaimEventHash = nativeModeDigestB195("b")
			n.SelectionDigest, _ = n.selectionDigest(*r)
		}},
		{"coordinate", func(r *GoalDAGPermissionRouteV1) {
			n := r.NativeSelectedScope
			n.NativeCoordinateDigest = nativeModeDigestB195("a")
			n.SelectionDigest, _ = n.selectionDigest(*r)
		}},
		{"selection", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.SelectionDigest = nativeModeDigestB195("b") }},
		{"wrong parent revision", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.ObservedParentRevision++ }},
		{"scope-only shrink expiry", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.ExpiresAt = r.NativeSelectedScope.ExpiresAt.Add(-time.Second)
		}},
		{"scope-only shared", func(r *GoalDAGPermissionRouteV1) {
			n := r.NativeSelectedScope
			n.SharedOutputMandateDigest = nativeModeDigestB195("c")
			n.SelectionDigest, _ = n.selectionDigest(*r)
		}},
		{"grant after creation", func(r *GoalDAGPermissionRouteV1) {
			n := r.NativeSelectedScope
			n.Grant.ApprovedAt = n.PreparedAt.Add(time.Hour)
		}},
		{"foreign pin", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.ScopePinDigest = "foreign" }},
		{"literal traversal", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.LiteralPath = "../other" }},
		{"literal invalid mode", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.LiteralMode = "update" }},
		{"literal invalid bytes", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.MaxFootprintBytes = 0 }},
		{"manual downgrade", func(r *GoalDAGPermissionRouteV1) {
			r.Mode = GoalDAGPermissionReviewV1
			r.Execution = GoalDAGPermissionManualV1
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := b239Fixture(t, GoalDAGNativeSelectedScopeOnlyV1)
			tc.change(&f.c.route)
			f.c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, f.body())})
		})
	}
	t.Run("missing combined shared marker", func(t *testing.T) {
		f := b239Fixture(t, GoalDAGNativeSelectedScopeCombinedV1)
		f.shared = nil
		f.c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, f.body())})
	})
	t.Run("combined wrong scope grant", func(t *testing.T) {
		f := b239Fixture(t, GoalDAGNativeSelectedScopeCombinedV1)
		f.shared.ScopedGrantDigest = nativeModeDigestB195("9")
		f.c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, f.body())})
	})
	t.Run("wrong envelope cap", func(t *testing.T) {
		f := b239Fixture(t, GoalDAGNativeSelectedScopeOnlyV1)
		b := f.body()
		b["workflow_max_model_requests"] = 4
		f.c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, b)})
	})
}
func TestGoalDAGNativeSelectedPermissionB239AdmissionTamper(t *testing.T) {
	for _, kind := range []string{"missing native pair", "wrong grant", "wrong pin", "wrong original parent head", "wrong original parent sequence", "wrong review timeline", "wrong shared genesis hash", "wrong shared genesis sequence", "different shared head", "missing shared admission"} {
		t.Run(kind, func(t *testing.T) {
			f := b239Fixture(t, GoalDAGNativeSelectedScopeCombinedV1)
			f.create()
			a, s := f.admissions()
			switch kind {
			case "missing native pair":
				a.NativeSelectedScope = nil
			case "wrong grant":
				a.ScopedGrant.ConsentProofDigest = nativeModeDigestB195("f")
			case "wrong pin":
				a.NativeSelectedScope.ScopePinDigest = nativeModeDigestB195("9")
			case "wrong original parent head":
				a.NativeSelectedScope.ParentHead = nativeModeDigestB195("a")
			case "wrong original parent sequence":
				a.NativeSelectedScope.ParentSequence++
				a.NativeSelectedScope.ParentRevision++
				a.NativeSelectedScope.ParentHead = nativeModeDigestB195("a")
			case "wrong review timeline":
				a.ScopedGrant.ApprovedAt = f.c.at
			case "wrong shared genesis hash":
				s.BudgetHeadHash = nativeModeDigestB195("b")
			case "wrong shared genesis sequence":
				s.BudgetHeadSequence = 1
			case "different shared head":
				s.ParentSequence++
				s.ParentRevision++
				s.ParentHead = nativeModeDigestB195("a")
			case "missing shared admission":
				s = nil
			}
			f.c.reject(EventDraft{Type: EventRunStarted, OccurredAt: f.c.at.Add(time.Second), Payload: f.startBody(a, s)})
		})
	}
}
func b239Attempt(c *nativeModeChainB195, ask Event, args json.RawMessage, fp string) ScopedApprovalAttemptedPayloadV1 {
	r := c.route
	g := r.NativeSelectedScope.Grant
	return ScopedApprovalAttemptedPayloadV1{AuthorizationSource: ScopedApprovalSourceV1, GrantDigest: g.GrantDigest, ReviewDigest: g.ReviewDigest, OwnerScopeDigest: g.OwnerScopeDigest, ConsentProofDigest: g.ConsentProofDigest, ExecutionBindingDigest: nativeModeDigestB195("a"), ScopeKind: "goal", ScopeID: r.GoalID, ScopeRevision: r.GoalRevision, ScopeAnchorDigest: g.ScopeAnchorDigest, TaskID: r.TaskID, TaskRevision: r.TaskRevision, SessionID: r.SessionID, Role: "worker", ToolManifestDigest: r.ToolManifestDigest, ConfigFingerprint: r.ConfigFingerprint, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, Fingerprint: fp, ArgumentsDigest: scopedApprovalRawDigestFixtureV1(args), ArgumentsBytes: uint64(len(args)), Tool: "apply_patch", PatchPath: "src/a.txt", PatchBefore: "absent", PatchAfter: scopedApprovalRawDigestFixtureV1([]byte("x")), PatchBytes: 1, GrantExpiresAt: g.ExpiresAt}
}
func TestGoalDAGNativeSelectedPermissionB239LiteralAndExpiry(t *testing.T) {
	t.Run("different reviewed leaf", func(t *testing.T) {
		f := b239Fixture(t, GoalDAGNativeSelectedScopeOnlyV1)
		f.c.route.NativeSelectedScope.LiteralPath = "src/reviewed.txt"
		f.create()
		f.start()
		ask, args := f.c.ask()
		p := b239Attempt(f.c, ask, args, nativeModeDigestB195("9"))
		f.c.reject(EventDraft{Type: EventScopedApprovalAttemptedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, p)})
	})
	t.Run("selected minimum expiry", func(t *testing.T) {
		f := b239Fixture(t, GoalDAGNativeSelectedScopeCombinedV1)
		f.create()
		f.start()
		ask, args := f.c.ask()
		p := b239Attempt(f.c, ask, args, nativeModeDigestB195("9"))
		f.c.reject(EventDraft{Type: EventScopedApprovalAttemptedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: f.c.route.NativeSelectedScope.ExpiresAt, Payload: b117JSON(t, p)})
	})
	t.Run("one scoped Worker receipt", func(t *testing.T) {
		f := b239Fixture(t, GoalDAGNativeSelectedScopeOnlyV1)
		f.create()
		f.start()
		c := f.c
		ask, args := c.ask()
		fp := nativeModeDigestB195("9")
		p := b239Attempt(c, ask, args, fp)
		c.reject(EventDraft{Type: EventApprovalGranted, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, map[string]string{"fingerprint": fp, "actor": "user"})})
		intent := c.add(EventDraft{Type: EventScopedApprovalAttemptedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, p)})
		receipt := scopedApprovalGrantFixtureV1(p, intent)
		c.add(EventDraft{Type: EventApprovalGrantedScopedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, receipt)})
		c.add(EventDraft{Type: EventPolicyDecided, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, map[string]string{"effect": "allow", "rule": ScopedApprovalRuleV1, "fingerprint": fp})})
		c.add(EventDraft{Type: EventOperationStarted, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, map[string]string{"tool_name": "apply_patch", "side_effect_class": "workspace", "planned_path": p.PatchPath, "planned_before": p.PatchBefore, "planned_after": p.PatchAfter})})
		c.add(EventDraft{Type: EventOperationSucceeded, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: json.RawMessage(`{"tool_name":"apply_patch","result":{"ok":true}}`)})
		if _, e := Replay(c.events); e != nil {
			t.Fatal("first exact scoped factual result", e)
		}
		op := NewOperationID()
		fp = nativeModeDigestB195("a")
		c.add(EventDraft{Type: EventToolCallProposed, TurnID: ask.TurnID, OperationID: &op, Payload: b117JSON(t, map[string]any{"call_id": "second", "tool_name": "apply_patch", "arguments": args})})
		c.add(EventDraft{Type: EventPolicyDecided, TurnID: ask.TurnID, OperationID: &op, Payload: b117JSON(t, map[string]string{"effect": "ask", "rule": "workspace_write", "fingerprint": fp})})
		ask2 := c.add(EventDraft{Type: EventApprovalRequested, TurnID: ask.TurnID, OperationID: &op, Payload: b117JSON(t, map[string]string{"fingerprint": fp, "summary": "second"})})
		p2 := b239Attempt(c, ask2, args, fp)
		c.reject(EventDraft{Type: EventScopedApprovalAttemptedV1, TurnID: ask.TurnID, OperationID: &op, Payload: b117JSON(t, p2)})
	})
}

// Independent reference retains the old six anonymous commitment shapes. The
// domain production file must not import canonicaljson; this test-only oracle
// checks exact byte-compatible SHA against the historical implementation.
func TestGoalDAGNativeSelectedPermissionCommitmentsCanonicalCompatB330(t *testing.T) {
	for _, mode := range []string{GoalDAGNativeSelectedScopeOnlyV1, GoalDAGNativeSelectedScopeCombinedV1} {
		for _, edge := range []string{"actual", "html_unicode_negative_time", "unsigned_boundary", "maximum_unsigned"} {
			t.Run(mode+"/"+edge, func(t *testing.T) {
				r := b239Fixture(t, mode).c.route
				n := *r.NativeSelectedScope
				switch edge {
				case "html_unicode_negative_time":
					r.TaskID = "a<>&\u2028\u2029\"é"
					r.GoalID = r.TaskID
					r.SessionID = r.TaskID
					r.ParentMandateDigest = r.TaskID
					r.OwnerScopeDigest = r.TaskID
					r.WorkerRunID = RunID(r.TaskID)
					n.ClaimedAt = time.Unix(-1, 123456789).UTC()
				case "unsigned_boundary":
					r.TaskRevision = uint64(math.MaxInt64)
					r.GoalRevision = uint64(math.MaxInt64) + 1
					n.ClaimSequence = uint64(math.MaxInt64) + 1
					n.MaxModelRequests = uint64(math.MaxInt64) + 1
					n.ClaimedAt = time.Date(1969, 12, 31, 23, 59, 59, 999999999, time.UTC)
				case "maximum_unsigned":
					r.TaskRevision = math.MaxUint64
					r.GoalRevision = math.MaxUint64
					n.ClaimSequence = math.MaxUint64
					n.MaxModelRequests = math.MaxUint64
					n.ClaimedAt = time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)
				}
				type originalSubject struct {
					WorkspaceHash      string `json:"workspace_hash"`
					TaskID             string `json:"task_id"`
					TaskRevision       uint64 `json:"task_revision"`
					SessionID          string `json:"session_id"`
					RunID              string `json:"run_id"`
					Role               string `json:"role"`
					ConfigFingerprint  string `json:"config_fingerprint"`
					ToolManifestDigest string `json:"tool_manifest_digest"`
				}
				original := []struct {
					name, prefix string
					value        any
					actual       func(GoalDAGPermissionRouteV1) (string, error)
				}{
					{"claim", "yifold.goal-dag.native-parent-capacity-claim.v1", struct {
						MandateDigest, GraphDigest, NodeDigest string
						TaskID                                 string
						Sequence                               uint64
						At                                     time.Time
					}{r.ParentMandateDigest, r.GraphDigest, r.NodeDigest, r.TaskID, n.ClaimSequence, n.ClaimedAt}, n.claimDigest},
					{"claim event", "yifold.goal-dag.native-parent-capacity-event.v1", struct {
						Sequence     uint64    `json:"sequence"`
						PreviousHash string    `json:"previous_hash"`
						Kind         string    `json:"kind"`
						TaskID       string    `json:"task_id"`
						NodeDigest   string    `json:"node_digest"`
						ClaimDigest  string    `json:"claim_digest"`
						At           time.Time `json:"at"`
						EventHash    string    `json:"event_hash"`
					}{n.ClaimSequence, n.ClaimPreviousHash, "claim", r.TaskID, r.NodeDigest, r.ClaimDigest, n.ClaimedAt, ""}, n.claimEventHash},
					{"coordinate", "yifold.goal-dag.parent-native-coordinate.v1", struct {
						Subject                                                              originalSubject
						CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
						MaxModelRequests                                                     uint64
					}{originalSubject{r.WorkspaceHash, r.TaskID, r.TaskRevision, r.SessionID, string(r.WorkerRunID), "worker", r.ConfigFingerprint, r.ToolManifestDigest}, r.WorkerCreationEventID, r.NodeDigest, n.ChildPhysicalScopeDigest, r.ReviewedPlanDigest, n.MaxModelRequests}, n.coordinateDigest},
					{"selection", "yifold.goal-dag.native-selected-claim.v1", struct {
						Mode                                                                                                     string
						ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
					}{n.SelectedMode, r.ParentMandateDigest, n.ObservedParentHead, r.ClaimDigest, n.ClaimEventHash, r.GraphDigest, r.NodeDigest, n.RosterDigest, n.NativeCoordinateDigest, n.Grant.GrantDigest, n.SharedOutputMandateDigest}, n.selectionDigest},
					{"scope anchor", "yifold.goal-dag.parent-native-static-scope-anchor.v1", struct {
						ParentMandate, Graph, GraphApprovalReceipt, ParentScope, Roster string
						GoalID                                                          string
						GoalRevision                                                    uint64
					}{r.ParentMandateDigest, r.GraphDigest, r.ParentApprovalReceiptDigest, r.ParentScopeDigest, n.RosterDigest, r.GoalID, r.GoalRevision}, n.scopeAnchor},
					{"scope key", "yifold-scoped-permission-owner-scope-v1", struct{ Owner, Kind, ID string }{r.OwnerScopeDigest, "goal", r.GoalID}, n.scopeKey},
				}
				for _, tc := range original {
					want, e := canonicaljson.Fingerprint(tc.prefix, tc.value)
					got, ge := tc.actual(r)
					if e != nil || ge != nil || want != got {
						t.Fatalf("%s commitment mismatch: want=%s got=%s err=%v/%v", tc.name, want, got, e, ge)
					}
				}
			})
		}
	}
}
