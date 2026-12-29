package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type b244Fixture struct {
	loop      *Loop
	input     RunInput
	provider  *scriptedProvider
	events    []domain.Event
	route     domain.GoalDAGPermissionRouteV1
	admission domain.GoalDAGPermissionAdmissionV1
}

func b244New(t *testing.T, paired, legacy bool) *b244Fixture {
	t.Helper()
	loop, input, _, provider, _ := checkpointFixture(t, [][]ports.ModelEvent{b199FinalEvents()}, false, "synthetic original selected scoped Worker")
	at := time.Now().UTC().Add(-time.Second)
	d := b238Digest
	input.WorkspaceHash = d("d")
	input.SessionID = domain.NewID("session")
	r := domain.GoalDAGPermissionRouteV1{Version: 1, Mode: domain.GoalDAGPermissionSmartV1, Execution: domain.GoalDAGPermissionPatchV1, GoalID: "goal_b244", GoalRevision: 3, ParentScopeDigest: d("1"), ParentTaskDigest: d("2"), AcceptanceDigest: d("3"), GraphDigest: d("4"), ParentGrantDigest: d("5"), ParentMandateDigest: d("5"), ParentApprovalReceiptDigest: d("6"), ParentAcceptedAt: at.Add(-time.Minute), ParentExpiresAt: at.Add(time.Hour), NodeDigest: d("7"), AttachedTaskDigest: d("9"), ReviewedPlanDigest: d("a"), WorkflowCreatedHash: d("b"), WorkerStartedHash: d("c"), TaskID: "task_b244", TaskRevision: 3, WorkerRunID: input.RunID, WorkerCreationEventID: domain.NewID("evt"), SessionID: input.SessionID, WorkspaceHash: input.WorkspaceHash, ConfigFingerprint: d("e"), ToolManifestDigest: d("f"), OwnerScopeDigest: d("1"), PrincipalDigest: d("2")}
	n := domain.GoalDAGNativeSelectedScopeV1{Version: 1, SelectedMode: domain.GoalDAGNativeSelectedScopeOnlyV1, ClaimSequence: 4, ClaimPreviousHash: d("b"), ClaimedAt: at.Add(-30 * time.Second), ObservedParentSequence: 5, ObservedParentRevision: 9, ObservedParentHead: d("9"), ObservedParentUpdatedAt: at.Add(-20 * time.Second), PreparedAt: at.Add(-10 * time.Second), ExpiresAt: at.Add(30 * time.Minute), RosterDigest: d("e"), ChildPhysicalScopeDigest: d("f"), MaxModelRequests: 1, DeclarationSequence: 1, DeclarationEventHash: d("a"), DeclaredAt: at.Add(-39 * time.Second), IssueSequence: 2, IssueEventHash: d("c"), IssuedAt: at.Add(-38 * time.Second), BindSequence: 3, BindEventHash: d("b"), BoundAt: at.Add(-37 * time.Second), ScopePinDigest: d("d"), LiteralPath: "src/a.txt", LiteralMode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
	n.Grant = domain.GoalDAGPermissionScopedGrantV1{GrantID: "grant_fixture_b244", GrantDigest: d("4"), ReviewDigest: d("8"), ConsentID: "consent_fixture_b244", ConsentProofDigest: d("7"), OwnerScopeDigest: r.OwnerScopeDigest, PrincipalDigest: r.PrincipalDigest, GenesisHeadHash: d("4"), ApprovedAt: at.Add(-40 * time.Second), ExpiresAt: at.Add(30 * time.Minute)}
	fp := func(prefix string, v any) string {
		t.Helper()
		h, e := canonicaljson.Fingerprint(prefix, v)
		if e != nil {
			t.Fatal(e)
		}
		return h
	}
	r.ClaimDigest = fp("yifold.goal-dag.native-parent-capacity-claim.v1", struct {
		MandateDigest, GraphDigest, NodeDigest string
		TaskID                                 string
		Sequence                               uint64
		At                                     time.Time
	}{r.ParentMandateDigest, r.GraphDigest, r.NodeDigest, r.TaskID, n.ClaimSequence, n.ClaimedAt})
	r.WorkflowID = "wf_goal_dag_claim_v1_" + strings.TrimPrefix(r.ClaimDigest, "sha256:")
	n.ClaimEventHash = fp("yifold.goal-dag.native-parent-capacity-event.v1", struct {
		Sequence     uint64    `json:"sequence"`
		PreviousHash string    `json:"previous_hash"`
		Kind         string    `json:"kind"`
		TaskID       string    `json:"task_id"`
		NodeDigest   string    `json:"node_digest"`
		ClaimDigest  string    `json:"claim_digest"`
		At           time.Time `json:"at"`
		EventHash    string    `json:"event_hash"`
	}{4, n.ClaimPreviousHash, "claim", r.TaskID, r.NodeDigest, r.ClaimDigest, n.ClaimedAt, ""})
	subject := map[string]any{"workspace_hash": r.WorkspaceHash, "task_id": r.TaskID, "task_revision": r.TaskRevision, "session_id": r.SessionID, "run_id": string(r.WorkerRunID), "role": "worker", "config_fingerprint": r.ConfigFingerprint, "tool_manifest_digest": r.ToolManifestDigest}
	n.NativeCoordinateDigest = fp("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              map[string]any
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{subject, r.WorkerCreationEventID, r.NodeDigest, n.ChildPhysicalScopeDigest, r.ReviewedPlanDigest, n.MaxModelRequests})
	n.Grant.ScopeAnchorDigest = fp("yifold.goal-dag.parent-native-static-scope-anchor.v1", struct {
		ParentMandate, Graph, GraphApprovalReceipt, ParentScope, Roster string
		GoalID                                                          string
		GoalRevision                                                    uint64
	}{r.ParentMandateDigest, r.GraphDigest, r.ParentApprovalReceiptDigest, r.ParentScopeDigest, n.RosterDigest, r.GoalID, r.GoalRevision})
	n.Grant.ScopeKeyDigest = fp("yifold-scoped-permission-owner-scope-v1", struct{ Owner, Kind, ID string }{r.OwnerScopeDigest, "goal", r.GoalID})
	n.SelectionDigest = fp("yifold.goal-dag.native-selected-claim.v1", struct {
		Mode                                                                                                     string
		ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
	}{n.SelectedMode, r.ParentMandateDigest, n.ObservedParentHead, r.ClaimDigest, n.ClaimEventHash, r.GraphDigest, r.NodeDigest, n.RosterDigest, n.NativeCoordinateDigest, n.Grant.GrantDigest, ""})
	r.NativeSelectedScope = &n
	if legacy {
		r.NativeSelectedScope = nil
		r.ParentMandateDigest = ""
		n.Grant.ApprovedAt = at
	}
	if e := r.Validate(); e != nil {
		t.Fatal("valid original domain route", e)
	}
	j, e := sqlite.Open(filepath.Join(t.TempDir(), "journal.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = j.Close() })
	first, e := j.Append(t.Context(), 0, domain.EventDraft{EventID: r.WorkerCreationEventID, RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, OccurredAt: at, Type: domain.EventRunCreated, Payload: mustJSON(map[string]any{"task": input.Task, "workspace": "/fixture", "session_id": input.SessionID, "config_fingerprint": r.ConfigFingerprint, "task_ref": map[string]any{"sha256": d("a"), "media_type": "application/vnd.yifold.workflow-run+json", "bytes": 1}, "config_ref": map[string]any{"sha256": d("b"), "media_type": "application/json", "bytes": 1}, "workflow_max_model_requests": n.MaxModelRequests, domain.GoalDAGPermissionRouteFieldV1: r})})
	if e != nil {
		t.Fatal(e)
	}
	rd, _ := r.Digest()
	g := n.Grant
	a := domain.GoalDAGPermissionAdmissionV1{Version: 1, RouteDigest: rd, CreationSequence: 1, CreationEventHash: "sha256:" + first.EventHash, ScopedGrant: &g}
	if !legacy {
		a.NativeSelectedScope = &domain.GoalDAGNativeSelectedScopeAdmissionV1{Version: 1, SelectionDigest: n.SelectionDigest, ParentSequence: n.ObservedParentSequence, ParentRevision: n.ObservedParentRevision, ParentHead: n.ObservedParentHead, ScopePinDigest: n.ScopePinDigest, GrantDigest: g.GrantDigest, GenesisHeadHash: g.GenesisHeadHash}
	}
	events := []domain.Event{first}
	if paired {
		second, e := j.Append(t.Context(), 1, domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, OccurredAt: at.Add(time.Millisecond), Type: domain.EventRunStarted, Payload: mustJSON(map[string]any{"invocation": "fixture", domain.GoalDAGPermissionAdmissionFieldV1: a})})
		if e != nil {
			t.Fatal(e)
		}
		events = append(events, second)
	}
	p, e := domain.Replay(events)
	_, _, ok := p.GoalDAGPermissionFactsV1()
	if e != nil || ok != paired {
		t.Fatal("valid factual original pair", e)
	}
	loop.Journal = j
	loop.ConfigFingerprint = r.ConfigFingerprint
	loop.WorkflowModelRequestAllowance = &n.MaxModelRequests
	loop.MaxOutputTokens = 16
	return &b244Fixture{loop, input, provider, events, r, a}
}

type b244RawJournal struct {
	ports.Journal
	events []domain.Event
}

func (j b244RawJournal) Load(context.Context, domain.RunID) ([]domain.Event, error) {
	return j.events, nil
}

func TestNativeSelectedScopeB244AllRoutes(t *testing.T) {
	routes := []string{"run", "resume", "script", "bounded", "bounded_script", "cancel_repair"}
	variants := []string{"valid", "partial", "null", "alias", "duplicate", "duplicate_outer", "orphan", "truncated"}
	for _, variant := range variants {
		for _, route := range routes {
			for _, canceled := range []bool{false, true} {
				if route == "cancel_repair" && !canceled {
					continue
				}
				t.Run(variant+"/"+route+map[bool]string{true: "/canceled"}[canceled], func(t *testing.T) {
					f := b244New(t, variant != "partial", false)
					original := f.loop.Journal
					evs := append([]domain.Event(nil), f.events...)
					key := domain.GoalDAGPermissionRouteFieldV1
					switch variant {
					case "null":
						evs[0].Payload = json.RawMessage(`{"` + key + `":{"native_selected_scope":null}}`)
					case "alias":
						evs[0].Payload = json.RawMessage(`{"GoalDagPermissionRouteV1":{"NativeSelectedScope":null}}`)
					case "duplicate":
						evs[0].Payload = json.RawMessage(`{"` + key + `":{"native_selected_scope":null,"native_selected_scope":{}}}`)
					case "duplicate_outer":
						evs[0].Payload = json.RawMessage(`{"` + key + `":{"native_selected_scope":null},"` + key + `":{}}`)
					case "orphan":
						evs[0].Payload = json.RawMessage(`{}`)
					case "truncated":
						evs[0].Payload = json.RawMessage(`{"` + key + `":{"native_selected_scope":`)
						evs = evs[:1]
					}
					if variant != "valid" && variant != "partial" {
						f.loop.Journal = b244RawJournal{original, evs}
					}
					hooks, emitted, begins := 0, 0, 0
					f.loop.Hooks = []HookRule{{Event: HookEventUserPromptSubmit, Enabled: true, Actions: []HookAction{{Kind: HookActionQueueFollowup, Content: "synthetic hook"}}}}
					f.loop.OnHookActions = func(HookEvent, []HookAction) { hooks++ }
					f.loop.OnEvent = func(domain.Event) { emitted++ }
					begin := func(context.Context, ports.BoundedApprovalPendingV1, func(domain.BoundedApprovalGrantedPayloadV1, time.Time) error) error {
						begins++
						return errors.New("unexpected approval")
					}
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					if canceled {
						cancel()
					}
					var e error
					switch route {
					case "run":
						_, e = f.loop.Run(ctx, f.input)
					case "resume":
						_, e = f.loop.Resume(ctx, f.input, ports.Approval{})
					case "script":
						_, e = f.loop.RunScriptedToolPlan(ctx, f.input, ports.Approval{}, nil)
					case "bounded":
						_, e = f.loop.ResumeBoundedApprovalV1(ctx, f.input, begin)
					case "bounded_script":
						_, e = f.loop.ResumeScriptedBoundedApprovalV1(ctx, f.input, begin)
					case "cancel_repair":
						e = f.loop.persistCancellationIfInterrupted(ctx, f.input, context.Canceled)
					}
					got, le := original.Load(t.Context(), f.input.RunID)
					if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || len(f.provider.requests) != 0 || hooks != 0 || emitted != 0 || begins != 0 || le != nil || !reflect.DeepEqual(got, f.events) {
						t.Fatalf("hold=%v sends=%d hooks=%d emitted=%d begins=%d unchanged=%v", e, len(f.provider.requests), hooks, emitted, begins, reflect.DeepEqual(got, f.events))
					}
				})
			}
		}
	}
}
func TestNativeSelectedScopeB244Legacy(t *testing.T) {
	f := b244New(t, true, true)
	if nativeSelectedScopedMarkedV1(f.events) {
		t.Fatal("legacy misclassified")
	}
	_, e := f.loop.Run(t.Context(), f.input)
	if e != nil || len(f.provider.requests) != 1 {
		t.Fatalf("legacy changed: %v sends=%d", e, len(f.provider.requests))
	}
}
