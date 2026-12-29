package domain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

func windowDigestB403(s string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("synthetic B403 "+s)))
}
func b403Fixture(t *testing.T, member uint64) *nativeModeChainB195 {
	t.Helper()
	c := nativeModeFixtureB195(t, GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1)
	r := c.route
	d := windowDigestB403
	at := c.at
	r.ParentMandateDigest = r.ParentGrantDigest
	r.TaskRevision = 3
	r.SessionID = NewID("session")
	n := GoalDAGNativeSelectedScopeV1{Version: 2, SelectedMode: GoalDAGNativeWindowScopedV2, SelectionDigest: d("child_selection"), ClaimSequence: member + 2, ClaimPreviousHash: d("prior_claim"), ClaimedAt: at.Add(time.Duration(-51+int(member)) * time.Second), ObservedParentSequence: 6, ObservedParentRevision: r.GoalRevision + 7, ObservedParentHead: d("bind_event"), ObservedParentUpdatedAt: at.Add(-43 * time.Second), PreparedAt: at.Add(-42 * time.Second), ExpiresAt: at.Add(20 * time.Minute), RosterDigest: d("roster"), ChildPhysicalScopeDigest: d("physical"), MaxModelRequests: 3, DeclarationSequence: 1, DeclarationEventHash: d("declaration"), DeclaredAt: at.Add(-54 * time.Second), IssueSequence: 5, IssueEventHash: d("issue_event"), IssuedAt: at.Add(-44 * time.Second), BindSequence: 6, BindEventHash: d("bind_event"), BoundAt: at.Add(-43 * time.Second), ScopePinDigest: d("pin"), LiteralPath: "src/a.txt", LiteralMode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
	n.Grant = GoalDAGPermissionScopedGrantV1{GrantID: "grant_window_fixture", GrantDigest: d("grant"), ReviewDigest: d("review"), ConsentID: "consent_window_fixture", ConsentProofDigest: d("consent"), OwnerScopeDigest: r.OwnerScopeDigest, PrincipalDigest: r.PrincipalDigest, GenesisHeadHash: d("grant"), ApprovedAt: at.Add(-45 * time.Second), ExpiresAt: at.Add(20 * time.Minute)}
	w := GoalDAGNativeWindowScopeV2{Version: 2, BindingMode: goalDAGNativeWindowBindingModeV2, WindowOrdinal: 1, WindowMemberOrdinal: member, WindowPolicyDigest: d("policy"), WindowPolicyApprovalReceiptDigest: d("policy_receipt"), WindowPolicyApprovedAt: at.Add(-55 * time.Second), WindowPolicyExpiresAt: at.Add(25 * time.Minute), WindowSelectionDigest: d("selection"), WindowSelectionEventHash: d("selection_event"), WindowSelectedAt: at.Add(-52 * time.Second), PreIssueParentSequence: 4, PreIssueParentRevision: r.GoalRevision + 5, PreIssueParentHead: d("last_claim"), PreIssueParentUpdatedAt: at.Add(-49 * time.Second), WindowIssueDigest: d("issue"), WindowIssueEventHash: n.IssueEventHash, WindowScopeBindDigest: d("bind"), WindowScopeBindEventHash: n.BindEventHash, WindowMarkerDigest: d("workflow_marker"), GoalCriterionID: "goal_criterion_a", ChildCriterionID: "child_criterion_a", NodeMaxModelRequests: 5, OriginalChildTaskDigest: d("original_child"), OriginalChildRevision: 1, OriginalChildUpdatedAt: at.Add(-59 * time.Second), PreparedTaskDigest: d("prepared_task"), PreparedBindingDigest: d("prepared_binding"), PreparedRevision: 2, AttachedBindingDigest: d("attached_binding"), WorkflowCreatedEventID: NewID("wfe"), WorkflowCreatedAt: at.Add(-40 * time.Second), WorkflowStartedEventID: NewID("wfe"), WorkflowStartedAt: at.Add(-39 * time.Second), WorkerRole: "worker", ReviewerRole: "reviewer", ReviewerRunID: NewRunID(), ReviewerCreationEventID: NewID("evt"), ReviewerSessionID: NewID("session"), ReviewerConfigFingerprint: d("reviewer_config"), ReviewerToolManifestDigest: d("reviewer_tools"), ReviewerMaxModelRequests: 2}
	if member == 1 {
		n.ClaimPreviousHash = w.WindowSelectionEventHash
	}
	n.NativeCoordinateDigest, _ = n.coordinateDigest(r)
	w.ReviewerCoordinateDigest, _ = w.reviewerCoordinateV2(r, n)
	r.ClaimDigest, _ = w.claimDigestV2(r, n)
	r.WorkflowID = "wf_goal_dag_claim_v1_" + strings.TrimPrefix(r.ClaimDigest, "sha256:")
	n.ClaimEventHash, _ = w.claimEventHashV2(r, n)
	if member == 2 {
		w.PreIssueParentHead = n.ClaimEventHash
	}
	w.WindowMemberSelectionDigest, _ = w.memberSelectionDigestV2(r, n)
	n.Grant.ScopeAnchorDigest, _ = w.scopeAnchorV2(r, n)
	w.WindowScopeAnchorDigest = n.Grant.ScopeAnchorDigest
	n.Grant.ScopeKeyDigest, _ = n.scopeKey(r)
	w.WindowScopeKey = n.Grant.ScopeKeyDigest
	n.WindowV2 = &w
	r.NativeSelectedScope = &n
	c.route = r
	if err := r.Validate(); err != nil {
		t.Fatal("synthetic Window fact shape", err)
	}
	// Independent capability canonical encoder verifies the closed scalar wire,
	// not a reconstruction of an actual Task or permission.
	claim := w.claimPreimageV2(r, n)
	if h, e := canonicaljson.Fingerprint("yifold.goal-dag.native-window-member-reservation.v2", claim); e != nil || h != r.ClaimDigest {
		t.Fatal("claim canonical mismatch", e)
	}
	claim.Digest = r.ClaimDigest
	event := nativeWindowClaimEventCommitmentV2{Sequence: n.ClaimSequence, PreviousHash: n.ClaimPreviousHash, Kind: "native_window_claimed_v2", At: n.ClaimedAt, WindowClaimV2: claim}
	if h, e := canonicaljson.Fingerprint("yifold.goal-dag.native-parent-capacity-event.v1", event); e != nil || h != n.ClaimEventHash {
		t.Fatal("claim event canonical mismatch", e)
	}
	return c
}
func b403Admission(t *testing.T, c *nativeModeChainB195) GoalDAGPermissionAdmissionV1 {
	t.Helper()
	n := c.route.NativeSelectedScope
	w := n.WindowV2
	g := n.Grant
	digest, err := c.route.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return GoalDAGPermissionAdmissionV1{Version: 1, RouteDigest: digest, CreationSequence: 1, CreationEventHash: "sha256:" + c.events[0].EventHash, ScopedGrant: &g, NativeSelectedScope: &GoalDAGNativeSelectedScopeAdmissionV1{Version: 2, SelectionDigest: n.SelectionDigest, ParentSequence: n.ObservedParentSequence, ParentRevision: n.ObservedParentRevision, ParentHead: n.ObservedParentHead, ScopePinDigest: n.ScopePinDigest, GrantDigest: g.GrantDigest, GenesisHeadHash: g.GenesisHeadHash, WindowV2: &GoalDAGNativeWindowScopeAdmissionV2{Version: 2, WindowOrdinal: w.WindowOrdinal, WindowMemberOrdinal: w.WindowMemberOrdinal, WindowPolicyDigest: w.WindowPolicyDigest, WindowSelectionDigest: w.WindowSelectionDigest, WindowSelectionEventHash: w.WindowSelectionEventHash, WindowScopeBindDigest: w.WindowScopeBindDigest, WindowMarkerDigest: w.WindowMarkerDigest, AttachedBindingDigest: w.AttachedBindingDigest}}}
}
func TestGoalDAGNativeWindowPermissionB403PairOnly(t *testing.T) {
	for _, member := range []uint64{1, 2} {
		t.Run(fmt.Sprint(member), func(t *testing.T) {
			c := b403Fixture(t, member)
			c.create()
			p, err := Replay(c.events)
			if err != nil {
				t.Fatal(err)
			}
			_, _, paired := p.GoalDAGPermissionFactsV1()
			if paired || !HasRawGoalDAGNativeSelectedScopeMarkerV1(c.events) {
				t.Fatal("unpaired marker lost")
			}
			c.reject(EventDraft{Type: EventRunFailed, Payload: json.RawMessage(`{"error":"fixture"}`)})
			a := b403Admission(t, c)
			c.start(a)
			p, err = Replay(c.events)
			if err != nil || p.State != RunRunning || p.LastSeq != 2 || p.CurrentTurn != nil || p.PendingOperation != nil || p.PendingApproval != nil {
				t.Fatal("birth pair not factual", err)
			}
			r, got, ok := p.GoalDAGPermissionFactsV1()
			if !ok || !reflect.DeepEqual(r, c.route) || !reflect.DeepEqual(got, a) || p.GoalDAGSharedOutputSelectedV1() {
				t.Fatal("pair identity/mode")
			}
			r.NativeSelectedScope.WindowV2.WindowMarkerDigest = "mutated"
			got.NativeSelectedScope.WindowV2.WindowMarkerDigest = "mutated"
			r, got, _ = p.GoalDAGPermissionFactsV1()
			if !reflect.DeepEqual(r, c.route) || !reflect.DeepEqual(got, a) {
				t.Fatal("nested facts alias")
			}
			if r.NativeSelectedScope.permitsLiteral(ScopedApprovalAttemptedPayloadV1{PatchPath: r.NativeSelectedScope.LiteralPath, PatchBefore: r.NativeSelectedScope.InitialPreimage, PatchBytes: 1}) {
				t.Fatal("birth-only marker permitted effect")
			}
			turn := NewTurnID()
			for _, d := range []EventDraft{{Type: EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)}, {Type: EventModelRequestStarted, Payload: json.RawMessage(`{"provider":"offline","model":"fixture"}`)}, {Type: EventRunFailed, Payload: json.RawMessage(`{"error":"fixture"}`)}, {Type: EventRunResumed, Payload: json.RawMessage(`{"invocation":"legacy","from_seq":1,"workspace_observation":"x"}`)}} {
				d.RunID = c.route.WorkerRunID
				d.WorkspaceHash = c.route.WorkspaceHash
				d.OccurredAt = c.at.Add(2 * time.Second)
				if p.ValidateDraft(d) == nil {
					t.Fatal("birth-only next draft accepted", d.Type)
				}
				c.reject(d)
			}
		})
	}
}
func TestGoalDAGNativeWindowPermissionB403CreationTamper(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*GoalDAGPermissionRouteV1)
	}{
		{"static_mode", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.SelectedMode = GoalDAGNativeSelectedScopeOnlyV1
		}},
		{"static_version", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.Version = 1 }},
		{"missing_window", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.WindowV2 = nil }},
		{"autonomous", func(r *GoalDAGPermissionRouteV1) { r.Mode = GoalDAGPermissionAutonomousV1 }},
		{"wrong_window", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.WindowV2.WindowOrdinal++ }},
		{"wrong_claim", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.ClaimSequence++ }},
		{"wrong_claim_hash", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.ClaimEventHash = windowDigestB403("forged") }},
		{"wrong_parent_head", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.ObservedParentHead = windowDigestB403("other")
		}},
		{"wrong_parent_seq", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.ObservedParentSequence = 7 }},
		{"same_receipt", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.WindowV2.WindowPolicyApprovalReceiptDigest = r.ParentApprovalReceiptDigest
		}},
		{"wrong_anchor", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.Grant.ScopeAnchorDigest = windowDigestB403("other")
		}},
		{"wrong_scope_key", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.WindowV2.WindowScopeKey = windowDigestB403("other")
		}},
		{"wrong_reviewer", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.WindowV2.ReviewerRunID = r.WorkerRunID }},
		{"wrong_reviewer_role", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.WindowV2.ReviewerRole = "worker" }},
		{"wrong_reviewer_cap", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.WindowV2.ReviewerMaxModelRequests++ }},
		{"wrong_reviewer_coord", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.WindowV2.ReviewerCoordinateDigest = windowDigestB403("other")
		}},
		{"wrong_attach_rev", func(r *GoalDAGPermissionRouteV1) { r.TaskRevision++ }},
		{"workflow_before_attach", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.WindowV2.WorkflowStartedAt = r.NativeSelectedScope.PreparedAt
		}},
		{"wrong_expiry", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.ExpiresAt = r.NativeSelectedScope.ExpiresAt.Add(time.Second)
		}},
		{"wrong_leaf", func(r *GoalDAGPermissionRouteV1) { r.NativeSelectedScope.InitialPreimage = windowDigestB403("other") }},
		{"shared_scope", func(r *GoalDAGPermissionRouteV1) {
			r.NativeSelectedScope.SharedOutputMandateDigest = windowDigestB403("budget")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := b403Fixture(t, 1)
			tc.change(&c.route)
			if c.route.Validate() == nil {
				t.Fatal("invalid Window route")
			}
			c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, c.createdBody())})
		})
	}
}
func TestGoalDAGNativeWindowPermissionB403AdmissionTamper(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*GoalDAGPermissionAdmissionV1)
	}{
		{"missing_window", func(a *GoalDAGPermissionAdmissionV1) { a.NativeSelectedScope.WindowV2 = nil }},
		{"static_version", func(a *GoalDAGPermissionAdmissionV1) { a.NativeSelectedScope.Version = 1 }},
		{"other_window", func(a *GoalDAGPermissionAdmissionV1) { a.NativeSelectedScope.WindowV2.WindowOrdinal++ }},
		{"other_marker", func(a *GoalDAGPermissionAdmissionV1) {
			a.NativeSelectedScope.WindowV2.WindowMarkerDigest = windowDigestB403("other")
		}},
		{"other_binding", func(a *GoalDAGPermissionAdmissionV1) {
			a.NativeSelectedScope.WindowV2.AttachedBindingDigest = windowDigestB403("other")
		}},
		{"other_head", func(a *GoalDAGPermissionAdmissionV1) { a.NativeSelectedScope.ParentHead = windowDigestB403("other") }},
		{"other_creation", func(a *GoalDAGPermissionAdmissionV1) { a.CreationEventHash = windowDigestB403("other") }},
		{"non_genesis", func(a *GoalDAGPermissionAdmissionV1) { a.NativeSelectedScope.GenesisHeadSequence = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := b403Fixture(t, 1)
			c.create()
			a := b403Admission(t, c)
			tc.change(&a)
			c.reject(EventDraft{Type: EventRunStarted, Payload: b117JSON(t, map[string]any{"invocation": "fixture", GoalDAGPermissionAdmissionFieldV1: a})})
		})
	}
}
func TestGoalDAGNativeWindowPermissionB403WireAndTime(t *testing.T) {
	c := b403Fixture(t, 1)
	raw, err := json.Marshal(c.route)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(string) string{
		func(s string) string { return strings.Replace(s, `"window_v2":{`, `"window_v2":null,"window_v2":{`, 1) },
		func(s string) string { return strings.Replace(s, `"window_v2":{`, `"WINDOW_V2":{`, 1) },
		func(s string) string { return strings.Replace(s, `"window_v2":{`, `"window_v2":{"extra":0,`, 1) },
	} {
		bad := change(string(raw))
		if bad == string(raw) {
			t.Fatal("fixture did not change")
		}
		if _, e := decodeGoalDAGPermissionRouteV1(json.RawMessage(bad)); e == nil {
			t.Fatal("ambiguous Window wire accepted")
		}
	}
	old := b239Fixture(t, GoalDAGNativeSelectedScopeOnlyV1)
	oldRaw, err := json.Marshal(old.c.route)
	if err != nil || strings.Contains(string(oldRaw), `"window_v2"`) {
		t.Fatal("V1 nil bytes changed", err)
	}
	old.c.route.NativeSelectedScope.WindowV2 = c.route.NativeSelectedScope.WindowV2
	if old.c.route.Validate() == nil {
		t.Fatal("mixed static Window accepted")
	}
	c.reject(EventDraft{Type: EventRunCreated, OccurredAt: c.route.NativeSelectedScope.WindowV2.WorkflowStartedAt.Add(-time.Nanosecond), Payload: b117JSON(t, c.createdBody())})
	c.create()
	a := b403Admission(t, c)
	body := b117JSON(t, map[string]any{"invocation": "fixture", GoalDAGPermissionAdmissionFieldV1: a})
	c.reject(EventDraft{Type: EventRunStarted, OccurredAt: c.route.NativeSelectedScope.BoundAt.Add(5*time.Minute + time.Nanosecond), Payload: body})
	c.reject(EventDraft{Type: EventRunStarted, OccurredAt: c.route.NativeSelectedScope.ExpiresAt, Payload: body})
}
