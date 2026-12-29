package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type sharedRouteFixtureB236 struct {
	t *testing.T
	c *nativeModeChainB195
	r GoalDAGSharedOutputRouteV1
}

func b236Fixture(t *testing.T, mode, role string) *sharedRouteFixtureB236 {
	t.Helper()
	pm, pe := GoalDAGPermissionReviewV1, GoalDAGPermissionManualV1
	if mode == GoalDAGSharedOutputCombinedModeV1 {
		pm, pe = GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1
	}
	c := nativeModeFixtureB195(t, pm, pe)
	d := nativeModeDigestB195
	c.route.ParentMandateDigest = d("a")
	p := c.route
	claim, observed := uint64(4), uint64(5)
	grant := ""
	if mode == GoalDAGSharedOutputCombinedModeV1 {
		claim, observed = 6, 7
		grant = d("4")
	}
	coordinate := d("b")
	if role == GoalDAGSharedOutputReviewerRoleV1 {
		coordinate = d("c")
	}
	r := GoalDAGSharedOutputRouteV1{
		Version: 1, SelectedMode: mode, SelectionDigest: d("d"), GoalID: p.GoalID, GoalRevision: p.GoalRevision, ParentScopeDigest: p.ParentScopeDigest, ParentMandateDigest: p.ParentMandateDigest, GraphDigest: p.GraphDigest, NodeDigest: p.NodeDigest, ClaimDigest: p.ClaimDigest, ClaimSequence: claim, ClaimEventHash: d("e"), ObservedParentSequence: observed, ObservedParentRevision: p.GoalRevision + 1 + observed, ObservedParentHead: d("f"), RosterDigest: d("1"), AnchorWorkerCoordinateDigest: d("b"), NativeCoordinateDigest: coordinate, ScopedGrantDigest: grant, SharedOutputMandateDigest: d("2"), SharedOutputReviewDigest: d("3"), SharedOutputPinDigest: d("4"), TaskID: p.TaskID, TaskRevision: p.TaskRevision, ChildPhysicalScopeDigest: d("5"), AttachedTaskDigest: p.AttachedTaskDigest, ReviewedPlanDigest: p.ReviewedPlanDigest, WorkflowID: p.WorkflowID, WorkflowCreatedHash: p.WorkflowCreatedHash, StepStartedHash: p.WorkerStartedHash, ParticipantID: d("6"), Role: role, MemberRunID: p.WorkerRunID, MemberCreationEventID: p.WorkerCreationEventID, SessionID: p.SessionID, WorkspaceHash: p.WorkspaceHash, ConfigFingerprint: p.ConfigFingerprint, ToolManifestDigest: p.ToolManifestDigest, MaxModelRequests: 3, MinRequestOutput: 1, MaxRequestOutput: 32768, ParentAcceptedAt: p.ParentAcceptedAt, PreparedAt: c.at.Add(-10 * time.Second), ExpiresAt: c.at.Add(30 * time.Minute),
	}
	if r.Validate() != nil {
		t.Fatal("fixture invalid")
	}
	return &sharedRouteFixtureB236{t, c, r}
}
func (f *sharedRouteFixtureB236) createdBody() map[string]any {
	b := f.c.createdBody()
	if f.r.Role == GoalDAGSharedOutputReviewerRoleV1 {
		delete(b, GoalDAGPermissionRouteFieldV1)
	}
	b[GoalDAGSharedOutputRouteFieldV1] = f.r
	b["workflow_max_model_requests"] = f.r.MaxModelRequests
	return b
}
func (f *sharedRouteFixtureB236) create() {
	f.c.add(EventDraft{Type: EventRunCreated, Payload: b117JSON(f.t, f.createdBody())})
}
func (f *sharedRouteFixtureB236) admission() GoalDAGSharedOutputAdmissionV1 {
	d, e := f.r.Digest()
	if e != nil {
		f.t.Fatal(e)
	}
	return GoalDAGSharedOutputAdmissionV1{Version: 1, RouteDigest: d, CreationSequence: 1, CreationEventHash: "sha256:" + f.c.events[0].EventHash, ParentSequence: f.r.ObservedParentSequence, ParentRevision: f.r.ObservedParentRevision, ParentHead: f.r.ObservedParentHead, BudgetHeadSequence: 0, BudgetHeadHash: nativeModeDigestB195("7"), AdmittedAt: f.c.at.Add(time.Second)}
}
func (f *sharedRouteFixtureB236) startBody(a GoalDAGSharedOutputAdmissionV1) map[string]any {
	b := map[string]any{"invocation": "fixture", GoalDAGSharedOutputAdmissionFieldV1: a}
	if f.r.Role == GoalDAGSharedOutputWorkerRoleV1 {
		b[GoalDAGPermissionAdmissionFieldV1] = f.c.admission()
	}
	return b
}
func (f *sharedRouteFixtureB236) start(a GoalDAGSharedOutputAdmissionV1) {
	f.c.add(EventDraft{Type: EventRunStarted, OccurredAt: f.c.at.Add(time.Second), Payload: b117JSON(f.t, f.startBody(a))})
}

func TestGoalDAGSharedOutputB236NativeFactPair(t *testing.T) {
	for _, v := range []struct{ mode, role string }{{GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputWorkerRoleV1}, {GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputReviewerRoleV1}, {GoalDAGSharedOutputCombinedModeV1, GoalDAGSharedOutputReviewerRoleV1}} {
		t.Run(v.mode+"_"+v.role, func(t *testing.T) {
			f := b236Fixture(t, v.mode, v.role)
			f.create()
			p, e := Replay(f.c.events)
			if e != nil || !p.GoalDAGSharedOutputSelectedV1() {
				t.Fatal("original marker", e)
			}
			if _, _, ok := p.GoalDAGSharedOutputFactsV1(); ok {
				t.Fatal("creation alone became admission")
			}
			a := f.admission()
			// Another member may already have published an original rolling
			// budget head; this marker records an observation, not a fixed grant.
			if v.role == GoalDAGSharedOutputReviewerRoleV1 {
				a.ParentSequence++
				a.ParentRevision++
				a.ParentHead = nativeModeDigestB195("8")
				a.BudgetHeadSequence = 1
			}
			f.start(a)
			p, e = Replay(f.c.events)
			r, got, ok := p.GoalDAGSharedOutputFactsV1()
			if e != nil || !ok || r != f.r || got != a || p.State != RunRunning {
				t.Fatal("paired facts", e, r, got)
			}
			_, _, permission := p.GoalDAGPermissionFactsV1()
			if permission != (v.role == GoalDAGSharedOutputWorkerRoleV1) {
				t.Fatal("reviewer inherited Worker permission")
			}
			f.c.reject(EventDraft{Type: EventRunResumed, Payload: json.RawMessage(`{"invocation":"legacy","from_seq":1,"workspace_observation":"x"}`)})
			turn, attempt := NewTurnID(), NewAttemptID()
			f.c.add(EventDraft{Type: EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)})
			// A native logical Started is recorded before the future physical
			// host reservation. This is not proof of any provider request.
			f.c.add(EventDraft{Type: EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, Payload: json.RawMessage(`{"provider":"offline","model":"fixture"}`)})
			f.c.reject(EventDraft{Type: EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, OccurredAt: f.r.ExpiresAt, Payload: json.RawMessage(`{"provider":"offline","model":"fixture"}`)})
			f.c.add(EventDraft{Type: EventModelResponseFinished, TurnID: &turn, AttemptID: &attempt, OccurredAt: f.r.ExpiresAt.Add(time.Second), Payload: json.RawMessage(`{"text":"recorded late fact","semantic_event_count":1}`)})
			if _, e = Replay(f.c.events); e != nil {
				t.Fatal("historical response was lost", e)
			}
		})
	}
}
func TestGoalDAGSharedOutputB236CombinedWorkerHold(t *testing.T) {
	f := b236Fixture(t, GoalDAGSharedOutputCombinedModeV1, GoalDAGSharedOutputWorkerRoleV1)
	f.create()
	p, e := Replay(f.c.events)
	if e != nil || !p.GoalDAGSharedOutputSelectedV1() {
		t.Fatal("combined factual route shape", e)
	}
	// B195's old grant is issued after RunCreated. Even a valid older
	// permission admission cannot substitute the pre-existing native grant.
	a := f.admission()
	f.c.reject(EventDraft{Type: EventRunStarted, OccurredAt: f.c.at.Add(time.Second), Payload: b117JSON(t, f.startBody(a))})
}
func TestGoalDAGSharedOutputB236ShapeAndJoinFailClosed(t *testing.T) {
	for _, v := range []struct {
		name   string
		change func(*GoalDAGSharedOutputRouteV1)
	}{
		{"wrong_mode", func(r *GoalDAGSharedOutputRouteV1) { r.SelectedMode = "scoped_only" }},
		{"scope_in_budget", func(r *GoalDAGSharedOutputRouteV1) { r.ScopedGrantDigest = nativeModeDigestB195("a") }},
		{"bad_role", func(r *GoalDAGSharedOutputRouteV1) { r.Role = "program" }},
		{"worker_coordinate_changed", func(r *GoalDAGSharedOutputRouteV1) { r.NativeCoordinateDigest = nativeModeDigestB195("a") }},
		{"reviewer_worker_coordinate", func(r *GoalDAGSharedOutputRouteV1) { r.Role = GoalDAGSharedOutputReviewerRoleV1 }},
		{"zero_output", func(r *GoalDAGSharedOutputRouteV1) { r.MinRequestOutput = 0 }},
		{"claim_before_selected_issuance", func(r *GoalDAGSharedOutputRouteV1) { r.ClaimSequence = 3 }},
		{"wrong_workflow", func(r *GoalDAGSharedOutputRouteV1) { r.WorkflowID = "wf_foreign" }},
		{"wrong_revision", func(r *GoalDAGSharedOutputRouteV1) { r.ObservedParentRevision++ }},
		{"missing_selection", func(r *GoalDAGSharedOutputRouteV1) { r.SelectionDigest = "" }},
	} {
		t.Run(v.name, func(t *testing.T) {
			f := b236Fixture(t, GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputWorkerRoleV1)
			v.change(&f.r)
			f.c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, f.createdBody())})
		})
	}
	for _, v := range []struct {
		name   string
		change func(map[string]any, *sharedRouteFixtureB236)
	}{
		{"worker_without_permission", func(b map[string]any, _ *sharedRouteFixtureB236) { delete(b, GoalDAGPermissionRouteFieldV1) }},
		{"wrong_session", func(b map[string]any, _ *sharedRouteFixtureB236) { b["session_id"] = "different" }},
		{"wrong_config", func(b map[string]any, _ *sharedRouteFixtureB236) { b["config_fingerprint"] = nativeModeDigestB195("a") }},
		{"wrong_requests", func(b map[string]any, _ *sharedRouteFixtureB236) { b["workflow_max_model_requests"] = 4 }},
		{"missing_task_ref", func(b map[string]any, _ *sharedRouteFixtureB236) { delete(b, "task_ref") }},
		{"wrong_permission_parent", func(b map[string]any, f *sharedRouteFixtureB236) {
			p := f.c.route
			p.ParentMandateDigest = nativeModeDigestB195("d")
			b[GoalDAGPermissionRouteFieldV1] = p
		}},
		{"wrong_permission_mode", func(b map[string]any, f *sharedRouteFixtureB236) {
			p := f.c.route
			p.Mode = GoalDAGPermissionSmartV1
			p.Execution = GoalDAGPermissionPatchV1
			b[GoalDAGPermissionRouteFieldV1] = p
		}},
	} {
		t.Run(v.name, func(t *testing.T) {
			f := b236Fixture(t, GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputWorkerRoleV1)
			b := f.createdBody()
			v.change(b, f)
			f.c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, b)})
		})
	}
	t.Run("reviewer_with_worker_permission", func(t *testing.T) {
		f := b236Fixture(t, GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputReviewerRoleV1)
		b := f.createdBody()
		b[GoalDAGPermissionRouteFieldV1] = f.c.route
		f.c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, b)})
	})
}
func TestGoalDAGSharedOutputB236PairAndStrictRaw(t *testing.T) {
	for _, v := range []struct {
		name   string
		change func(*GoalDAGSharedOutputAdmissionV1)
	}{
		{"wrong_creation", func(a *GoalDAGSharedOutputAdmissionV1) { a.CreationEventHash = nativeModeDigestB195("a") }},
		{"wrong_route", func(a *GoalDAGSharedOutputAdmissionV1) { a.RouteDigest = nativeModeDigestB195("b") }},
		{"stale_parent", func(a *GoalDAGSharedOutputAdmissionV1) {
			a.ParentSequence--
			a.ParentRevision--
			a.ParentHead = nativeModeDigestB195("b")
		}},
		{"wrong_parent_head", func(a *GoalDAGSharedOutputAdmissionV1) { a.ParentHead = nativeModeDigestB195("a") }},
		{"wrong_start_time", func(a *GoalDAGSharedOutputAdmissionV1) { a.AdmittedAt = a.AdmittedAt.Add(time.Second) }},
		{"missing_budget_head", func(a *GoalDAGSharedOutputAdmissionV1) { a.BudgetHeadHash = "" }},
		{"impossible_budget_sequence", func(a *GoalDAGSharedOutputAdmissionV1) { a.BudgetHeadSequence = a.ParentSequence + 1 }},
	} {
		t.Run(v.name, func(t *testing.T) {
			f := b236Fixture(t, GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputReviewerRoleV1)
			f.create()
			a := f.admission()
			v.change(&a)
			f.c.reject(EventDraft{Type: EventRunStarted, OccurredAt: f.c.at.Add(time.Second), Payload: b117JSON(t, f.startBody(a))})
		})
	}
	t.Run("missing_pair", func(t *testing.T) {
		f := b236Fixture(t, GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputReviewerRoleV1)
		f.create()
		f.c.reject(EventDraft{Type: EventRunStarted, Payload: json.RawMessage(`{"invocation":"fixture"}`)})
	})
	t.Run("orphan_pair", func(t *testing.T) {
		f := b236Fixture(t, GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputReviewerRoleV1)
		b := f.createdBody()
		delete(b, GoalDAGSharedOutputRouteFieldV1)
		f.c.add(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, b)})
		f.c.reject(EventDraft{Type: EventRunStarted, OccurredAt: f.c.at.Add(time.Second), Payload: b117JSON(t, f.startBody(f.admission()))})
	})
	for _, member := range []string{"null", "duplicate", "alias", "extra"} {
		t.Run("route_"+member, func(t *testing.T) {
			f := b236Fixture(t, GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputReviewerRoleV1)
			b := f.createdBody()
			raw, _ := json.Marshal(f.r)
			text := string(raw)
			switch member {
			case "null":
				text = "null"
			case "duplicate":
				text = strings.Replace(text, `"version":1`, `"version":1,"version":1`, 1)
			case "alias":
				text = strings.Replace(text, `"version":1`, `"Version":1`, 1)
			case "extra":
				text = strings.TrimSuffix(text, "}") + `,"extra":true}`
			}
			b[GoalDAGSharedOutputRouteFieldV1] = json.RawMessage(text)
			f.c.reject(EventDraft{Type: EventRunCreated, Payload: b117JSON(t, b)})
		})
		t.Run("admission_"+member, func(t *testing.T) {
			f := b236Fixture(t, GoalDAGSharedOutputOnlyModeV1, GoalDAGSharedOutputReviewerRoleV1)
			f.create()
			a := f.admission()
			b := f.startBody(a)
			raw, _ := json.Marshal(a)
			text := string(raw)
			switch member {
			case "null":
				text = "null"
			case "duplicate":
				text = strings.Replace(text, `"version":1`, `"version":1,"version":1`, 1)
			case "alias":
				text = strings.Replace(text, `"version":1`, `"Version":1`, 1)
			case "extra":
				text = strings.TrimSuffix(text, "}") + `,"extra":true}`
			}
			b[GoalDAGSharedOutputAdmissionFieldV1] = json.RawMessage(text)
			f.c.reject(EventDraft{Type: EventRunStarted, OccurredAt: f.c.at.Add(time.Second), Payload: b117JSON(t, b)})
		})
	}
}
func TestGoalDAGSharedOutputB236LegacyAbsentUnchanged(t *testing.T) {
	b, e := json.Marshal(RunCreatedPayload{Task: "old", Workspace: "."})
	if e != nil || string(b) != `{"task":"old","workspace":"."}` {
		t.Fatal(string(b), e)
	}
	c := nativeModeFixtureB195(t, GoalDAGPermissionReviewV1, GoalDAGPermissionManualV1)
	c.create()
	c.start(c.admission())
	p, e := Replay(c.events)
	if e != nil || p.GoalDAGSharedOutputSelectedV1() {
		t.Fatal("old route became shared", e)
	}
	if _, _, ok := p.GoalDAGSharedOutputFactsV1(); ok {
		t.Fatal("old absent became admission")
	}
}
