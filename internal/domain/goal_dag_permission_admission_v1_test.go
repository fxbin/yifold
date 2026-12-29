package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type nativeModeChainB195 struct {
	t      *testing.T
	route  GoalDAGPermissionRouteV1
	events []Event
	at     time.Time
}

func nativeModeDigestB195(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func nativeModeFixtureB195(t *testing.T, mode, execution string) *nativeModeChainB195 {
	at := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	d := nativeModeDigestB195
	r := GoalDAGPermissionRouteV1{Version: 1, Mode: mode, Execution: execution, GoalID: "goal_a", GoalRevision: 3, ParentScopeDigest: d("1"), ParentTaskDigest: d("2"), AcceptanceDigest: d("3"), GraphDigest: d("4"), ParentGrantDigest: d("5"), ParentApprovalReceiptDigest: d("6"), ParentAcceptedAt: at.Add(-time.Minute), ParentExpiresAt: at.Add(time.Hour), NodeDigest: d("7"), ClaimDigest: d("8"), AttachedTaskDigest: d("9"), ReviewedPlanDigest: d("a"), WorkflowID: "wf_goal_dag_claim_v1_" + strings.Repeat("8", 64), WorkflowCreatedHash: d("b"), WorkerStartedHash: d("c"), TaskID: "task_a", TaskRevision: 2, WorkerRunID: NewRunID(), WorkerCreationEventID: NewID("evt"), SessionID: "session_a", WorkspaceHash: d("d"), ConfigFingerprint: d("e"), ToolManifestDigest: d("f"), OwnerScopeDigest: d("1"), PrincipalDigest: d("2")}
	return &nativeModeChainB195{t: t, route: r, at: at}
}
func (c *nativeModeChainB195) make(d EventDraft) (Event, error) {
	d.RunID = c.route.WorkerRunID
	d.WorkspaceHash = c.route.WorkspaceHash
	if d.OccurredAt.IsZero() {
		d.OccurredAt = c.at.Add(time.Duration(len(c.events)) * time.Second)
	}
	if len(c.events) == 0 {
		if d.EventID == "" {
			d.EventID = c.route.WorkerCreationEventID
		}
		return NewEvent(d, 1, GenesisHash)
	}
	return NewEvent(d, uint64(len(c.events)+1), c.events[len(c.events)-1].EventHash)
}
func (c *nativeModeChainB195) add(d EventDraft) Event {
	c.t.Helper()
	e, err := c.make(d)
	if err != nil {
		c.t.Fatal(err)
	}
	c.events = append(c.events, e)
	return e
}
func (c *nativeModeChainB195) createdBody() map[string]any {
	r := c.route
	return map[string]any{"task": "synthetic", "workspace": "/fixture", "session_id": r.SessionID, "config_fingerprint": r.ConfigFingerprint, "task_ref": map[string]any{"sha256": nativeModeDigestB195("a"), "media_type": "application/vnd.yifold.workflow-run+json", "bytes": 1}, "config_ref": map[string]any{"sha256": nativeModeDigestB195("b"), "media_type": "application/json", "bytes": 1}, "workflow_max_model_requests": 3, GoalDAGPermissionRouteFieldV1: r}
}
func (c *nativeModeChainB195) create() {
	c.add(EventDraft{Type: EventRunCreated, Payload: b117JSON(c.t, c.createdBody())})
}
func (c *nativeModeChainB195) admission() GoalDAGPermissionAdmissionV1 {
	d, e := c.route.Digest()
	if e != nil {
		c.t.Fatal(e)
	}
	a := GoalDAGPermissionAdmissionV1{Version: 1, RouteDigest: d, CreationSequence: 1, CreationEventHash: "sha256:" + c.events[0].EventHash}
	if !c.route.IsManualReview() {
		g := nativeModeDigestB195
		a.ScopedGrant = &GoalDAGPermissionScopedGrantV1{GrantID: "grant_fixture", ScopeKeyDigest: g("3"), GrantDigest: g("4"), ReviewDigest: g("5"), ScopeAnchorDigest: g("6"), ConsentID: "consent_fixture", ConsentProofDigest: g("7"), OwnerScopeDigest: c.route.OwnerScopeDigest, PrincipalDigest: c.route.PrincipalDigest, GenesisHeadHash: g("4"), ApprovedAt: c.at, ExpiresAt: c.at.Add(30 * time.Minute)}
	}
	return a
}
func (c *nativeModeChainB195) start(a GoalDAGPermissionAdmissionV1) {
	c.t.Helper()
	d := EventDraft{RunID: c.route.WorkerRunID, WorkspaceHash: c.route.WorkspaceHash, Type: EventRunStarted, OccurredAt: c.at.Add(time.Second), Payload: b117JSON(c.t, map[string]any{"invocation": "fixture", GoalDAGPermissionAdmissionFieldV1: a})}
	p, e := Replay(c.events)
	if e != nil || p.ValidateDraft(d) != nil {
		c.t.Fatal("valid seq2 draft rejected", e)
	}
	c.add(d)
}
func (c *nativeModeChainB195) reject(d EventDraft) {
	c.t.Helper()
	e, err := c.make(d)
	if err == nil {
		_, err = Replay(append(append([]Event(nil), c.events...), e))
	}
	if err == nil {
		c.t.Fatal("invalid original admission accepted", d.Type)
	}
}
func (c *nativeModeChainB195) ask() (Event, json.RawMessage) {
	turn, op := TurnID("turn_b195"), OperationID("op_b195")
	args := json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":"absent","content":"x"}`)
	fp := nativeModeDigestB195("9")
	c.add(EventDraft{Type: EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)})
	c.add(EventDraft{Type: EventToolCallProposed, TurnID: &turn, OperationID: &op, Payload: b117JSON(c.t, map[string]any{"call_id": "patch", "tool_name": "apply_patch", "arguments": args})})
	c.add(EventDraft{Type: EventPolicyDecided, TurnID: &turn, OperationID: &op, Payload: b117JSON(c.t, map[string]string{"effect": "ask", "rule": "workspace_write", "fingerprint": fp})})
	return c.add(EventDraft{Type: EventApprovalRequested, TurnID: &turn, OperationID: &op, Payload: b117JSON(c.t, map[string]string{"fingerprint": fp, "summary": "fixture"})}), args
}
func TestGoalDAGPermissionAdmissionB195aPair(t *testing.T) {
	for _, m := range []struct{ mode, exec string }{{GoalDAGPermissionReviewV1, GoalDAGPermissionManualV1}, {GoalDAGPermissionSmartV1, GoalDAGPermissionConsentOnlyV1}, {GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1}, {GoalDAGPermissionAutonomousV1, GoalDAGPermissionPatchV1}} {
		t.Run(m.mode+"_"+m.exec, func(t *testing.T) {
			c := nativeModeFixtureB195(t, m.mode, m.exec)
			c.create()
			p, e := Replay(c.events)
			if e != nil {
				t.Fatal(e)
			}
			if _, _, ok := p.GoalDAGPermissionFactsV1(); ok {
				t.Fatal("seq1 only became affirmative admission")
			}
			a := c.admission()
			c.start(a)
			p, e = Replay(c.events)
			if e != nil {
				t.Fatal(e)
			}
			r, got, ok := p.GoalDAGPermissionFactsV1()
			if !ok || r != c.route || got.CreationEventHash != a.CreationEventHash || r.IsManualReview() != (m.mode == GoalDAGPermissionReviewV1) {
				t.Fatal("incorrect original pair")
			}
			if got.ScopedGrant != nil {
				got.ScopedGrant.GrantID = "other"
				_, again, _ := p.GoalDAGPermissionFactsV1()
				if again.ScopedGrant.GrantID != a.ScopedGrant.GrantID {
					t.Fatal("projection alias")
				}
			}
			c.add(EventDraft{Type: EventModelRequestStarted, Payload: json.RawMessage(`{"provider":"synthetic","model":"fake"}`)})
			if _, e = Replay(c.events); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestGoalDAGPermissionAdmissionB195aBadPair(t *testing.T) {
	for _, name := range []string{"missing", "wrong_route", "wrong_creation_hash", "wrong_sequence", "wrong_owner", "wrong_principal", "wrong_head", "approved_before_created", "approved_after_start", "expiry_after_parent", "expired_at_start", "scoped_missing", "post_start_wrong_event", "manual_with_scope", "start_without_created_mode", "model_before_start", "model_after_expiry", "null_admission", "duplicate_admission", "unknown_scope", "zero_head_omitted"} {
		t.Run(name, func(t *testing.T) {
			c := nativeModeFixtureB195(t, GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1)
			if name == "manual_with_scope" {
				c.route.Mode = GoalDAGPermissionReviewV1
				c.route.Execution = GoalDAGPermissionManualV1
			}
			if name == "start_without_created_mode" {
				body := c.createdBody()
				delete(body, GoalDAGPermissionRouteFieldV1)
				c.add(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, body)})
			} else {
				c.create()
			}
			a := c.admission()
			d := EventDraft{Type: EventRunStarted}
			switch name {
			case "missing":
				d.Payload = json.RawMessage(`{"invocation":"x"}`)
				c.reject(d)
				return
			case "wrong_route":
				a.RouteDigest = nativeModeDigestB195("0")
			case "wrong_creation_hash":
				a.CreationEventHash = nativeModeDigestB195("8")
			case "wrong_sequence":
				a.CreationSequence = 2
			case "wrong_owner":
				a.ScopedGrant.OwnerScopeDigest = nativeModeDigestB195("a")
			case "wrong_principal":
				a.ScopedGrant.PrincipalDigest = nativeModeDigestB195("a")
			case "wrong_head":
				a.ScopedGrant.GenesisHeadHash = nativeModeDigestB195("a")
			case "approved_before_created":
				a.ScopedGrant.ApprovedAt = c.at.Add(-time.Second)
			case "approved_after_start":
				a.ScopedGrant.ApprovedAt = c.at.Add(2 * time.Second)
			case "expiry_after_parent":
				a.ScopedGrant.ExpiresAt = c.route.ParentExpiresAt.Add(time.Second)
			case "expired_at_start":
				a.ScopedGrant.ExpiresAt = c.at.Add(time.Second)
			case "scoped_missing":
				a.ScopedGrant = nil
			case "post_start_wrong_event":
				c.start(a)
			case "manual_with_scope":
				other := nativeModeFixtureB195(t, GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1)
				other.create()
				a.ScopedGrant = other.admission().ScopedGrant
			case "model_before_start":
				c.reject(EventDraft{Type: EventModelRequestStarted, Payload: json.RawMessage(`{"provider":"synthetic","model":"fake"}`)})
				return
			case "model_after_expiry":
				c.start(a)
				c.reject(EventDraft{Type: EventModelRequestStarted, OccurredAt: a.ScopedGrant.ExpiresAt, Payload: json.RawMessage(`{"provider":"synthetic","model":"fake"}`)})
				return
			case "null_admission":
				d.Payload = json.RawMessage(`{"goal_dag_permission_admission_v1":null}`)
				c.reject(d)
				return
			case "duplicate_admission":
				b := b117JSON(t, a)
				d.Payload = []byte(`{"goal_dag_permission_admission_v1":null,"goal_dag_permission_admission_v1":` + string(b) + `}`)
				c.reject(d)
				return
			case "unknown_scope":
				b := b117JSON(t, a)
				b = bytes.Replace(b, []byte(`"genesis_head_sequence":0`), []byte(`"genesis_head_sequence":0,"extra":1`), 1)
				d.Payload = []byte(`{"goal_dag_permission_admission_v1":` + string(b) + `}`)
				c.reject(d)
				return
			case "zero_head_omitted":
				b := b117JSON(t, a)
				b = bytes.Replace(b, []byte(`"genesis_head_sequence":0,`), nil, 1)
				d.Payload = []byte(`{"goal_dag_permission_admission_v1":` + string(b) + `}`)
				c.reject(d)
				return
			}
			d.Payload = b117JSON(t, map[string]any{GoalDAGPermissionAdmissionFieldV1: a})
			c.reject(d)
		})
	}
}
func TestGoalDAGPermissionAdmissionB195aBadCreation(t *testing.T) {
	for _, name := range []string{"mode", "execution", "observe", "run", "event", "workspace", "session", "config", "claim", "workflow_pair", "parent_deadline", "zero_digest", "missing_link", "foreign_link", "missing_config_ref", "foreign_config_ref", "missing_budget", "parent_chain", "null", "duplicate", "nested_duplicate", "alias", "empty_optional"} {
		t.Run(name, func(t *testing.T) {
			c := nativeModeFixtureB195(t, GoalDAGPermissionReviewV1, GoalDAGPermissionManualV1)
			r := c.route
			body := c.createdBody()
			d := EventDraft{Type: EventRunCreated}
			switch name {
			case "mode":
				r.Mode = "unknown"
			case "execution":
				r.Execution = GoalDAGPermissionPatchV1
			case "observe":
				r.Mode = "observe"
			case "run":
				r.WorkerRunID = NewRunID()
			case "event":
				r.WorkerCreationEventID = NewID("evt")
			case "workspace":
				r.WorkspaceHash = nativeModeDigestB195("f")
			case "session":
				r.SessionID = "different"
			case "config":
				r.ConfigFingerprint = nativeModeDigestB195("a")
			case "claim":
				r.ClaimDigest = nativeModeDigestB195("3")
			case "workflow_pair":
				r.WorkerStartedHash = r.WorkflowCreatedHash
			case "parent_deadline":
				r.ParentExpiresAt = c.at
			case "zero_digest":
				r.OwnerScopeDigest = nativeModeDigestB195("0")
			case "missing_link":
				delete(body, "task_ref")
			case "foreign_link":
				body["task_ref"] = map[string]any{"sha256": nativeModeDigestB195("a"), "media_type": "other", "bytes": 1}
			case "missing_config_ref":
				delete(body, "config_ref")
			case "foreign_config_ref":
				body["config_ref"] = map[string]any{"sha256": nativeModeDigestB195("b"), "media_type": "foreign", "bytes": 1}
			case "missing_budget":
				delete(body, "workflow_max_model_requests")
			case "parent_chain":
				body["prev_run_id"] = "run_other"
			case "null":
				body[GoalDAGPermissionRouteFieldV1] = nil
				d.Payload = b117JSON(t, body)
				c.reject(d)
				return
			case "duplicate":
				b := b117JSON(t, body)
				d.Payload = bytes.Replace(b, []byte(`"goal_dag_permission_route_v1":`), []byte(`"goal_dag_permission_route_v1":null,"goal_dag_permission_route_v1":`), 1)
				c.reject(d)
				return
			case "nested_duplicate":
				b := b117JSON(t, body)
				d.Payload = bytes.Replace(b, []byte(`"version":1`), []byte(`"version":1,"ver\u0073ion":1`), 1)
				c.reject(d)
				return
			case "alias":
				b := b117JSON(t, body)
				d.Payload = bytes.Replace(b, []byte(`"version":1`), []byte(`"Version":1`), 1)
				c.reject(d)
				return
			case "empty_optional":
				b := b117JSON(t, body)
				d.Payload = bytes.Replace(b, []byte(`"version":1`), []byte(`"version":1,"parent_mandate_digest":""`), 1)
				c.reject(d)
				return
			}
			body[GoalDAGPermissionRouteFieldV1] = r
			d.Payload = b117JSON(t, body)
			c.reject(d)
		})
	}
}
func TestGoalDAGPermissionAdmissionB195aManualAndScoped(t *testing.T) {
	for _, name := range []string{"legacy", "scoped_preintent_ask", "consent_only", "scoped_exact", "wrong_grant", "wrong_scope", "wrong_task", "wrong_registry", "wrong_expiry"} {
		t.Run(name, func(t *testing.T) {
			mode, execution := GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1
			if name == "legacy" {
				mode, execution = GoalDAGPermissionReviewV1, GoalDAGPermissionManualV1
			}
			if name == "consent_only" {
				execution = GoalDAGPermissionConsentOnlyV1
			}
			c := nativeModeFixtureB195(t, mode, execution)
			c.create()
			a := c.admission()
			c.start(a)
			ask, args := c.ask()
			fp := nativeModeDigestB195("9")
			approval := EventDraft{Type: EventApprovalGranted, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, map[string]string{"fingerprint": fp, "actor": "user"})}
			if name == "legacy" {
				c.add(approval)
				if _, e := Replay(c.events); e != nil {
					t.Fatal(e)
				}
				return
			}
			c.reject(approval)
			g := a.ScopedGrant
			r := c.route
			attempted := ScopedApprovalAttemptedPayloadV1{AuthorizationSource: ScopedApprovalSourceV1, GrantDigest: g.GrantDigest, ReviewDigest: g.ReviewDigest, OwnerScopeDigest: g.OwnerScopeDigest, ConsentProofDigest: g.ConsentProofDigest, ExecutionBindingDigest: nativeModeDigestB195("a"), ScopeKind: "goal", ScopeID: r.GoalID, ScopeRevision: r.GoalRevision, ScopeAnchorDigest: g.ScopeAnchorDigest, TaskID: r.TaskID, TaskRevision: r.TaskRevision, SessionID: r.SessionID, Role: "worker", ToolManifestDigest: r.ToolManifestDigest, ConfigFingerprint: r.ConfigFingerprint, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, Fingerprint: fp, ArgumentsDigest: scopedApprovalRawDigestFixtureV1(args), ArgumentsBytes: uint64(len(args)), Tool: "apply_patch", PatchPath: "src/a.txt", PatchBefore: "absent", PatchAfter: scopedApprovalRawDigestFixtureV1([]byte("x")), PatchBytes: 1, GrantExpiresAt: g.ExpiresAt}
			switch name {
			case "scoped_preintent_ask":
				return
			case "wrong_grant":
				attempted.GrantDigest = nativeModeDigestB195("a")
			case "wrong_scope":
				attempted.ScopeAnchorDigest = nativeModeDigestB195("b")
			case "wrong_task":
				attempted.TaskID = "task_b"
			case "wrong_registry":
				attempted.ToolManifestDigest = nativeModeDigestB195("a")
			case "wrong_expiry":
				attempted.GrantExpiresAt = g.ExpiresAt.Add(time.Second)
			}
			d := EventDraft{Type: EventScopedApprovalAttemptedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, attempted)}
			if name != "scoped_exact" {
				c.reject(d)
				return
			}
			intent := c.add(d)
			receipt := scopedApprovalGrantFixtureV1(attempted, intent)
			c.add(EventDraft{Type: EventApprovalGrantedScopedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, receipt)})
			c.add(EventDraft{Type: EventPolicyDecided, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, map[string]string{"effect": "allow", "rule": ScopedApprovalRuleV1, "fingerprint": fp})})
			c.add(EventDraft{Type: EventOperationStarted, TurnID: ask.TurnID, OperationID: ask.OperationID, Payload: b117JSON(t, map[string]string{"tool_name": "apply_patch", "side_effect_class": "workspace", "planned_path": attempted.PatchPath, "planned_before": attempted.PatchBefore, "planned_after": attempted.PatchAfter})})
			if _, e := Replay(c.events); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestGoalDAGPermissionAdmissionB195aLegacyBytes(t *testing.T) {
	raw := RunCreatedPayload{Task: "old", Workspace: "/fixture", ConfigFingerprint: nativeModeDigestB195("1"), SessionID: "session_a"}
	body := b117JSON(t, raw)
	if !bytes.Equal(body, []byte(`{"task":"old","workspace":"/fixture","config_fingerprint":"`+nativeModeDigestB195("1")+`","session_id":"session_a"}`)) || bytes.Contains(body, []byte(GoalDAGPermissionRouteFieldV1)) {
		t.Fatal("old payload changed")
	}
	c := nativeModeFixtureB195(t, GoalDAGPermissionReviewV1, GoalDAGPermissionManualV1)
	c.add(EventDraft{Type: EventRunCreated, Payload: body})
	c.add(EventDraft{Type: EventRunStarted, Payload: json.RawMessage(`{"invocation":"old"}`)})
	p, e := Replay(c.events)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, ok := p.GoalDAGPermissionFactsV1(); ok {
		t.Fatal("unmarked old history inferred affirmative mode")
	}
}

// A reader must reject a correctly rehashed but ambiguous *stored* event too,
// not merely prevent normalization of duplicate keys at NewEvent.
func TestGoalDAGPermissionAdmissionB195aStoredDuplicate(t *testing.T) {
	c := nativeModeFixtureB195(t, GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1)
	c.create()
	c.start(c.admission())
	for _, i := range []int{0, 1} {
		events := append([]Event(nil), c.events[:i+1]...)
		e := events[i]
		e.Payload = bytes.Replace(e.Payload, []byte(`"version":1`), []byte(`"version":1,"ver\u0073ion":1`), 1)
		var err error
		e.EventHash, err = ComputeEventHash(e)
		if err != nil {
			t.Fatal(err)
		}
		events[i] = e
		if _, err = Replay(events); err == nil {
			t.Fatal("rehash accepted stored duplicate", i)
		}
	}
}
