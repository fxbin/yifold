package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Core-only synthetic host. This deliberately does not assert actual App
// parent/physical ownership or implement B350's actual connector transfer.
// Initial and attempt facts use real isolated SQLite; the narrow post-Ask
// host simulates old-holder invalidation and exact new-owner observation.
type b352Journal struct {
	ports.Journal
	retired       bool
	late, generic int
}

func (j *b352Journal) Load(ctx context.Context, id domain.RunID) ([]domain.Event, error) {
	if j.retired {
		j.late++
		return nil, errors.New("synthetic old holder tombstoned")
	}
	return j.Journal.Load(ctx, id)
}
func (j *b352Journal) Append(ctx context.Context, s uint64, d domain.EventDraft) (domain.Event, error) {
	j.generic++
	return domain.Event{}, errors.New("generic append trap")
}
func (j *b352Journal) AppendExactHead(ctx context.Context, s uint64, h string, d domain.EventDraft) (domain.Event, error) {
	if j.retired {
		return domain.Event{}, errors.New("retired")
	}
	return j.Journal.(nativeSelectedInitialAskExactJournalV1).AppendExactHead(ctx, s, h, d)
}

type b352Host struct {
	loop                               *Loop
	old                                *b352Journal
	actual                             nativeSelectedInitialAskExactJournalV1
	route                              domain.GoalDAGPermissionRouteV1
	admission                          domain.GoalDAGPermissionAdmissionV1
	grant                              contract.ScopedPermissionGrantV1
	subject                            contract.ScopedPermissionSubjectV1
	registry                           *b333Registry
	gate                               Authorizer
	deadline                           time.Time
	target                             string
	mode                               string
	begun, sendReady, done             bool
	sends, prepares, appends, observes int
	expected                           *ports.ModelRequest
	ask                                []domain.Event
}

func (h *b352Host) exact(ctx context.Context, f NativeSelectedInitialAskFactsV1) bool {
	actual, e := h.actual.Load(ctx, h.route.WorkerRunID)
	_, le := os.Lstat(h.target)
	return e == nil && errors.Is(le, os.ErrNotExist) && reflect.DeepEqual(actual, f.Events) && reflect.DeepEqual(f.Route, h.route) && reflect.DeepEqual(f.Admission, h.admission) && f.Journal == h.old && f.Registry == h.registry && f.Gate == h.gate && f.Provider == h
}
func (h *b352Host) BeginNativeSelectedInitialAskV1(ctx context.Context, f NativeSelectedInitialAskFactsV1) (time.Time, error) {
	if h.begun || len(f.Events) != 2 || !h.exact(ctx, f) {
		return time.Time{}, errors.New("synthetic original begin held")
	}
	h.begun = true
	h.deadline = time.Now().Add(time.Minute)
	return h.deadline, nil
}
func (h *b352Host) CheckNativeSelectedInitialAskV1(ctx context.Context, f NativeSelectedInitialAskFactsV1) error {
	if !h.begun || !h.exact(ctx, f) {
		return errors.New("synthetic original drift")
	}
	if f.Phase == NativeSelectedInitialAskBeforeSendV1 {
		h.sendReady = true
		h.expected = f.Request
	}
	if f.Phase == NativeSelectedInitialAskCompleteV1 {
		h.done = true
		h.ask = append([]domain.Event(nil), f.Events...)
	}
	return nil
}
func (h *b352Host) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if !h.sendReady || h.expected == nil || h.sends != 0 || !reflect.DeepEqual(*h.expected, r) {
		return errors.New("synthetic transport trap")
	}
	h.sends++
	call := ports.ToolCall{ID: "original_one", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":"absent","content":"synthetic"}`)}
	if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &call}); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7}}); e != nil {
		return e
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "tool_calls"})
}
func (h *b352Host) PrepareNativeSelectedScopedAttemptV1(ctx context.Context, f NativeSelectedScopedAttemptFactsV1) (ScopedApprovalCandidateV1, time.Time, error) {
	var zero ScopedApprovalCandidateV1
	h.prepares++
	if !h.done || h.old.retired || h.prepares != 1 || !h.exact(ctx, f.Original) || !reflect.DeepEqual(f.Original.Events, h.ask) || f.Candidate != nil || f.Draft != nil || f.Expected != nil || h.mode == "prepare_deny" {
		return zero, time.Time{}, errors.New("synthetic no current original candidate")
	}
	now := time.Now()
	deadline := h.deadline
	c := ScopedApprovalCandidateV1{Grant: h.grant, Subject: h.subject, Deadline: now.Add(h.grant.Review.ExpiresAt.Sub(now.UTC())), PatchBytes: uint64(len("synthetic")), ExecutionBindingDigest: b238Digest("a")}
	switch h.mode {
	case "expired":
		deadline = now.Add(-time.Second)
	case "extension":
		deadline = now.Add(10 * time.Minute)
	case "foreign_subject":
		c.Subject = h.grant.Review.Subjects[0]
	case "wrong_grant":
		c.Grant.ConsentID = domain.NewID("consent")
	case "wrong_footprint":
		c.PatchBytes++
	case "swap_gate":
		h.loop.Gate = &b333GateAlias{Authorizer: h.gate}
	case "swap_registry":
		h.loop.Tools = &b333Registry{Registry: h.registry.Registry}
	case "mutate_copy":
		f.Original.Events[0].Payload[0] = '!'
		f.Proposal.Arguments[0] = '!'
	}
	return c, deadline, nil
}
func (h *b352Host) AppendNativeSelectedScopedAttemptV1(ctx context.Context, f NativeSelectedScopedAttemptFactsV1) (domain.Event, error) {
	h.appends++
	if h.appends != 1 || h.old.retired || !h.exact(ctx, f.Original) || f.Candidate == nil || f.Expected == nil || f.Draft == nil || f.Expected.Seq != 9 || f.Expected.Type != domain.EventScopedApprovalAttemptedV1 || f.Proposal.OperationID != *h.ask[7].OperationID {
		return domain.Event{}, errors.New("synthetic append trap")
	}
	if h.mode == "append_deny" {
		return domain.Event{}, errors.New("synthetic original host hold")
	}
	h.old.retired = true
	if h.mode == "alternate_return" {
		v := *f.Expected
		v.EventID = domain.NewID("evt")
		return v, nil
	}
	e, err := h.actual.AppendExactHead(ctx, 8, h.ask[7].EventHash, *f.Draft)
	if err != nil {
		return e, err
	}
	if h.mode == "append_unknown" {
		return domain.Event{}, errors.New("synthetic lost actual SQLite ACK")
	}
	return e, nil
}
func (h *b352Host) ObserveNativeSelectedScopedAttemptV1(ctx context.Context, f NativeSelectedScopedAttemptFactsV1) ([]domain.Event, error) {
	h.observes++
	if !h.old.retired || h.appends != 1 || h.observes != 1 || f.Expected == nil {
		return nil, errors.New("synthetic observation trap")
	}
	if h.mode == "observe_unknown" {
		return nil, errors.New("synthetic exact9 unavailable")
	}
	e, err := h.actual.Load(ctx, h.route.WorkerRunID)
	if h.mode == "observe_wrong" && err == nil {
		e[8].EventID = domain.NewID("evt")
	}
	return e, err
}

// Fresh independent synthetic original from inception: complete valid
// contract grant (not actual parent approval), then scalar route/admission,
// new child/Goal/Run/session/creation IDs and real isolated SQLite birth pair.
func b352New(t *testing.T, mode string) (*Loop, RunInput, *b352Host) {
	t.Helper()
	base, initial, target := b333New(t, "positive") // only existing test's config/tool setup
	loop := base.loop
	r := base.route
	n := *r.NativeSelectedScope
	r.NativeSelectedScope = &n
	r.GoalID = domain.NewID("goal")
	r.TaskID = domain.NewID("task")
	r.WorkerRunID = domain.NewRunID()
	r.WorkerCreationEventID = domain.NewID("evt")
	r.SessionID = domain.NewID("session")
	input := base.input
	input.RunID = r.WorkerRunID
	input.SessionID = r.SessionID
	fp := func(name string, v any) string {
		t.Helper()
		s, e := canonicaljson.Fingerprint(name, v)
		if e != nil {
			t.Fatal(e)
		}
		return s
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
	}{n.ClaimSequence, n.ClaimPreviousHash, "claim", r.TaskID, r.NodeDigest, r.ClaimDigest, n.ClaimedAt, ""})
	subject := contract.ScopedPermissionSubjectV1{WorkspaceHash: r.WorkspaceHash, TaskID: r.TaskID, TaskRevision: r.TaskRevision, SessionID: r.SessionID, RunID: string(r.WorkerRunID), Role: "worker", ConfigFingerprint: r.ConfigFingerprint, ToolManifestDigest: r.ToolManifestDigest}
	n.NativeCoordinateDigest = fp("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              contract.ScopedPermissionSubjectV1
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{subject, r.WorkerCreationEventID, r.NodeDigest, n.ChildPhysicalScopeDigest, r.ReviewedPlanDigest, n.MaxModelRequests})
	anchor := fp("yifold.goal-dag.parent-native-static-scope-anchor.v1", struct {
		ParentMandate, Graph, GraphApprovalReceipt, ParentScope, Roster string
		GoalID                                                          string
		GoalRevision                                                    uint64
	}{r.ParentMandateDigest, r.GraphDigest, r.ParentApprovalReceiptDigest, r.ParentScopeDigest, n.RosterDigest, r.GoalID, r.GoalRevision})
	other := subject
	other.RunID = string(domain.NewRunID())
	other.TaskID = domain.NewID("task")
	other.SessionID = domain.NewID("session")
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: r.GoalID, ScopeRevision: r.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: n.Grant.ApprovedAt, ExpiresAt: n.ExpiresAt, Subjects: []contract.ScopedPermissionSubjectV1{other, subject}, PatchRoots: []contract.ScopedPermissionPatchRootV1{{SubjectRunID: other.RunID, Path: "src/other.txt"}, {SubjectRunID: subject.RunID, Path: n.LiteralPath}}, Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}}
	digest, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	grant := contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: r.OwnerScopeDigest, PrincipalDigest: r.PrincipalDigest, Review: review, ReviewDigest: digest, ConsentID: domain.NewID("consent"), ConsentProofDigest: b238Digest("7"), ApprovedAt: n.Grant.ApprovedAt}
	gd, e := grant.Digest()
	if e != nil {
		t.Fatal(e)
	}
	key, e := grant.ScopeKey()
	if e != nil {
		t.Fatal(e)
	}
	n.Grant = domain.GoalDAGPermissionScopedGrantV1{GrantID: grant.GrantID, ScopeKeyDigest: key, GrantDigest: gd, ReviewDigest: digest, ScopeAnchorDigest: anchor, ConsentID: grant.ConsentID, ConsentProofDigest: grant.ConsentProofDigest, OwnerScopeDigest: grant.OwnerScopeDigest, PrincipalDigest: grant.PrincipalDigest, GenesisHeadHash: gd, ApprovedAt: grant.ApprovedAt, ExpiresAt: review.ExpiresAt}
	n.SelectionDigest = fp("yifold.goal-dag.native-selected-claim.v1", struct {
		Mode                                                                                                     string
		ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
	}{n.SelectedMode, r.ParentMandateDigest, n.ObservedParentHead, r.ClaimDigest, n.ClaimEventHash, r.GraphDigest, r.NodeDigest, n.RosterDigest, n.NativeCoordinateDigest, gd, ""})
	if e = r.Validate(); e != nil {
		t.Fatal("new synthetic route", e)
	}
	j, e := sqlite.Open(filepath.Join(t.TempDir(), "fresh-native.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = j.Close() })
	var body map[string]json.RawMessage
	if e = json.Unmarshal(base.events[0].Payload, &body); e != nil {
		t.Fatal(e)
	}
	body[domain.GoalDAGPermissionRouteFieldV1] = mustJSON(r)
	body["session_id"] = mustJSON(r.SessionID)
	first, e := j.Append(t.Context(), 0, domain.EventDraft{RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, EventID: r.WorkerCreationEventID, OccurredAt: base.events[0].OccurredAt, Type: domain.EventRunCreated, Payload: mustJSON(body)})
	if e != nil {
		t.Fatal(e)
	}
	a := base.admission
	a.RouteDigest, e = r.Digest()
	if e != nil {
		t.Fatal(e)
	}
	a.CreationEventHash = "sha256:" + first.EventHash
	a.ScopedGrant = &n.Grant
	na := *a.NativeSelectedScope
	na.SelectionDigest = n.SelectionDigest
	na.GrantDigest = gd
	na.GenesisHeadHash = gd
	a.NativeSelectedScope = &na
	_, e = j.Append(t.Context(), 1, domain.EventDraft{RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, EventID: domain.NewID("evt"), OccurredAt: base.events[1].OccurredAt, Type: domain.EventRunStarted, Payload: mustJSON(map[string]any{"invocation": "fixture", domain.GoalDAGPermissionAdmissionFieldV1: a})})
	if e != nil {
		t.Fatal(e)
	}
	old := &b352Journal{Journal: j}
	h := &b352Host{loop: loop, old: old, actual: j, route: r, admission: a, grant: grant, subject: subject, registry: initial.registry, gate: initial.gate, target: target, mode: mode}
	loop.Journal = old
	loop.Provider = h
	_, e = loop.RunNativeSelectedInitialAskV1(t.Context(), input, h)
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || h.sends != 1 || !h.done || len(h.ask) != 8 {
		t.Fatal("fresh original Ask", e, h.sends)
	}
	return loop, input, h
}

func TestNativeSelectedScopedAttemptB352ActualFactual(t *testing.T) {
	for _, mode := range []string{"positive", "mutate_copy"} {
		t.Run(mode, func(t *testing.T) {
			loop, input, h := b352New(t, mode)
			out, e := loop.RecordNativeSelectedScopedAttemptV1(t.Context(), input, h, h.deadline)
			if e != nil || out.Attempt.Seq != 9 || out.Attempt.Type != domain.EventScopedApprovalAttemptedV1 || h.sends != 1 || h.prepares != 1 || h.appends != 1 || h.observes != 1 || h.old.generic != 0 || h.old.late != 0 || h.registry.effects != 0 {
				t.Fatal("factual original attempt", out.Attempt.Seq, e, h.sends, h.prepares, h.appends, h.observes, h.old.late)
			}
			actual, e := h.actual.Load(t.Context(), input.RunID)
			if e != nil || len(actual) != 9 || !reflect.DeepEqual(actual[:8], h.ask) || !reflect.DeepEqual(actual, out.Events) || !reflect.DeepEqual(actual[8], out.Attempt) {
				t.Fatal("exact native prefix/readback", e)
			}
			p, e := domain.Replay(actual)
			op, held := p.UnresolvedScopedApprovalV1()
			if e != nil || !held || op != *h.ask[7].OperationID || p.PendingApproval == nil || p.PendingOperation != nil || len(p.StartedOperations()) != 0 || p.LastMutationSeq != 0 {
				t.Fatal("not factual pending original", e)
			}
			if _, e = os.Lstat(h.target); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("unexpected file effect", e)
			}
			out.Events[0].Payload[0] = '!'
			if _, e = loop.RecordNativeSelectedScopedAttemptV1(t.Context(), input, h, h.deadline); !errors.Is(e, ErrNativeSelectedScopeHoldV1) {
				t.Fatal("attempt repeated", e)
			}
			after, e := h.actual.Load(t.Context(), input.RunID)
			if e != nil || !reflect.DeepEqual(after, actual) || h.appends != 1 || h.sends != 1 {
				t.Fatal("retry advanced", e)
			}
		})
	}
}

func TestNativeSelectedScopedAttemptB352Holds(t *testing.T) {
	for _, mode := range []string{"prepare_deny", "expired", "extension", "foreign_subject", "wrong_grant", "wrong_footprint", "swap_gate", "swap_registry", "append_deny", "alternate_return", "append_unknown", "observe_unknown", "observe_wrong", "copied_host"} {
		t.Run(mode, func(t *testing.T) {
			loop, input, h := b352New(t, mode)
			var host NativeSelectedScopedAttemptHostV1 = h
			if mode == "copied_host" {
				copyHost := *h
				host = &copyHost
			}
			out, e := loop.RecordNativeSelectedScopedAttemptV1(t.Context(), input, host, h.deadline)
			if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || out.Attempt.Seq != 0 || len(out.Events) != 0 || h.sends != 1 || h.registry.effects != 0 || h.old.generic != 0 || h.old.late != 0 {
				t.Fatal("hold returned authority", out.Attempt.Seq, e)
			}
			actual, e := h.actual.Load(t.Context(), input.RunID)
			if e != nil {
				t.Fatal(e)
			}
			want := 8
			if mode == "append_unknown" || mode == "observe_unknown" || mode == "observe_wrong" {
				want = 9
			}
			if len(actual) != want || !reflect.DeepEqual(actual[:8], h.ask) {
				t.Fatal("held actual head", len(actual), want)
			}
			if want == 9 && actual[8].Type != domain.EventScopedApprovalAttemptedV1 {
				t.Fatal("nonattempt effect")
			}
			if mode == "copied_host" && h.prepares != 0 {
				t.Fatal("copied host touched")
			}
			if _, e = os.Lstat(h.target); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("held file effect", e)
			}
		})
	}
}

func TestNativeSelectedScopedAttemptB352ExactAskArguments(t *testing.T) {
	for _, kind := range []string{"missing_preimage", "wrong_preimage", "changed_raw", "wrong_op", "wrong_fp"} {
		t.Run(kind, func(t *testing.T) {
			loop, input, h := b352New(t, "positive")
			actual, e := h.actual.Load(t.Context(), input.RunID)
			if e != nil {
				t.Fatal(e)
			}
			clone, e := cloneNativeSelectedInitialAskFactsV1(NativeSelectedInitialAskFactsV1{Events: actual})
			if e != nil {
				t.Fatal(e)
			}
			events := clone.Events
			p, e := domain.Replay(actual)
			if e != nil {
				t.Fatal(e)
			}
			var proposal toolCallPayload
			if e = json.Unmarshal(events[5].Payload, &proposal); e != nil {
				t.Fatal(e)
			}
			var args map[string]any
			if e = json.Unmarshal(proposal.Arguments, &args); e != nil {
				t.Fatal(e)
			}
			var response modelResponsePayload
			if e = json.Unmarshal(events[4].Payload, &response); e != nil {
				t.Fatal(e)
			}
			switch kind {
			case "missing_preimage":
				delete(args, "expected_sha256")
			case "wrong_preimage":
				args["expected_sha256"] = "ABSENT"
			case "changed_raw":
				args["content"] = "different"
			case "wrong_op":
				op := domain.OperationID(domain.NewID("op"))
				events[7].OperationID = &op
			case "wrong_fp":
				var b map[string]any
				_ = json.Unmarshal(events[7].Payload, &b)
				b["fingerprint"] = b238Digest("0")
				events[7].Payload = mustJSON(b)
			}
			if kind == "missing_preimage" || kind == "wrong_preimage" || kind == "changed_raw" {
				proposal.Arguments = mustJSON(args)
				events[5].Payload = mustJSON(proposal)
				if kind != "changed_raw" {
					response.ToolCalls[0].Arguments = mustJSON(args)
					events[4].Payload = mustJSON(response)
				}
			}
			// Direct local proposal-check falsification on a copy of actual original
			// evidence; not a replacement Journal or authority.
			if _, e = loop.nativeSelectedScopedAttemptProposalV1(events, p, h.route); !errors.Is(e, ErrNativeSelectedScopeHoldV1) {
				t.Fatal("malformed original Ask promoted", e)
			}
			after, e := h.actual.Load(t.Context(), input.RunID)
			if e != nil || !reflect.DeepEqual(after, actual) || h.prepares != 0 || h.appends != 0 {
				t.Fatal("pure check mutated source")
			}
		})
	}
}

func TestNativeSelectedScopedAttemptB352OriginalDeadline(t *testing.T) {
	for _, kind := range []string{"zero", "utc_only", "expired", "outside_route"} {
		t.Run(kind, func(t *testing.T) {
			loop, input, h := b352New(t, "positive")
			deadline := h.deadline
			switch kind {
			case "zero":
				deadline = time.Time{}
			case "utc_only":
				deadline = deadline.UTC()
			case "expired":
				deadline = time.Now().Add(-time.Second)
			case "outside_route":
				deadline = time.Now().Add(time.Hour)
			}
			out, e := loop.RecordNativeSelectedScopedAttemptV1(t.Context(), input, h, deadline)
			if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || out.Attempt.Seq != 0 || h.prepares != 0 || h.appends != 0 || h.sends != 1 {
				t.Fatal("detached/original invalid deadline admitted", e)
			}
			actual, e := h.actual.Load(t.Context(), input.RunID)
			if e != nil || !reflect.DeepEqual(actual, h.ask) {
				t.Fatal("deadline hold advanced")
			}
		})
	}
}

// Callbacks receive independent mutable copies, including the draft's
// pointer-valued operation and turn identities, not aliases to frozen facts.
func TestNativeSelectedScopedAttemptB352DraftCopy(t *testing.T) {
	_, input, h := b352New(t, "positive")
	ask := h.ask[7]
	op, turn := *ask.OperationID, *ask.TurnID
	d := domain.EventDraft{RunID: input.RunID, WorkspaceHash: input.WorkspaceHash, TurnID: &turn, OperationID: &op, Type: domain.EventScopedApprovalAttemptedV1, Payload: json.RawMessage(`{"fixture":"synthetic copy only"}`)}
	want := append([]byte(nil), d.Payload...)
	out, e := cloneNativeSelectedScopedAttemptFactsV1(NativeSelectedScopedAttemptFactsV1{Original: NativeSelectedInitialAskFactsV1{Events: h.ask}, Draft: &d})
	if e != nil {
		t.Fatal(e)
	}
	*out.Draft.OperationID = domain.OperationID(domain.NewID("op"))
	*out.Draft.TurnID = domain.TurnID(domain.NewID("turn"))
	out.Draft.Payload[0] = '!'
	if *d.OperationID != *ask.OperationID || *d.TurnID != *ask.TurnID || !reflect.DeepEqual([]byte(d.Payload), want) {
		t.Fatal("host draft copy mutated original frozen identities/bytes")
	}
	actual, e := h.actual.Load(t.Context(), input.RunID)
	if e != nil || !reflect.DeepEqual(actual, h.ask) {
		t.Fatal("copy changed actual Ask")
	}
}

// The original physical Ask remains read-only; a separate synthetic Journal
// view provides a coherently rehashed altered history and traps all writes.
type b387AttemptRawMarkerJournal struct {
	ports.Journal
	rows    []domain.Event
	appends int
}

func (j *b387AttemptRawMarkerJournal) Load(_ context.Context, id domain.RunID) ([]domain.Event, error) {
	if len(j.rows) != 8 || j.rows[0].RunID != id {
		return nil, errors.New("wrong original Run")
	}
	return append([]domain.Event(nil), j.rows...), nil
}
func (j *b387AttemptRawMarkerJournal) Append(context.Context, uint64, domain.EventDraft) (domain.Event, error) {
	j.appends++
	return domain.Event{}, errors.New("unexpected generic append")
}
func (j *b387AttemptRawMarkerJournal) AppendExactHead(context.Context, uint64, string, domain.EventDraft) (domain.Event, error) {
	j.appends++
	return domain.Event{}, errors.New("unexpected exact append")
}
func TestNativeSelectedScopedAttemptB387ReservedMemoryRaw(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"verified_procedure_assist_route_v1":null`, `{"verified_procedure_assist_route_v1":null,"verified_procedure_assist_route_v1":{}}`, `{"verified_procedure_assist_route_v1":null}`, `{"verifiedProcedureAssistBirthReceiptV1":null}`, `{"task_ref":{"media_type":"APPLICATION/VND.YIFOLD.VERIFIED-PROCEDURE-ASSIST-RUN+JSON"}}`} {
		if !nativeSelectedInitialAskReservedMemoryV1(json.RawMessage(raw)) {
			t.Fatal("reserved marker or invalid raw envelope accepted", raw)
		}
	}
	for _, raw := range []string{`{}`, `{"task_ref":{"media_type":"application/vnd.yifold.workflow-run+json"}}`, `{"other":null}`} {
		if nativeSelectedInitialAskReservedMemoryV1(json.RawMessage(raw)) {
			t.Fatal("ordinary raw envelope rejected", raw)
		}
	}
}
func TestNativeSelectedScopedAttemptB387ReservedMemoryHistory(t *testing.T) {
	for _, mode := range []string{"created_route", "created_alias", "started_receipt", "started_alias"} {
		t.Run(mode, func(t *testing.T) {
			loop, input, host := b352New(t, "positive")
			actual, e := host.actual.Load(t.Context(), input.RunID)
			if e != nil || len(actual) != 8 {
				t.Fatal("original Ask", e)
			}
			clone, e := cloneNativeSelectedInitialAskFactsV1(NativeSelectedInitialAskFactsV1{Events: actual})
			if e != nil {
				t.Fatal(e)
			}
			rows := clone.Events
			index, key := 0, "verified_procedure_assist_route_v1"
			switch mode {
			case "created_alias":
				key = "Verified_Procedure_Assist_Route_V1"
			case "started_receipt":
				index, key = 1, "verified_procedure_assist_birth_receipt_v1"
			case "started_alias":
				index, key = 1, "verifiedProcedureAssistBirthReceiptV1"
			}
			var body map[string]json.RawMessage
			if e = json.Unmarshal(rows[index].Payload, &body); e != nil {
				t.Fatal(e)
			}
			body[key] = json.RawMessage(`null`)
			rows[index].Payload = mustJSON(body)
			if !nativeSelectedInitialAskReservedMemoryV1(rows[index].Payload) {
				t.Fatal("reserved historical marker accepted")
			}
			for i := index; i < len(rows); i++ {
				if i > 0 {
					rows[i].PrevHash = rows[i-1].EventHash
				}
				if i == 1 && index == 0 {
					var started map[string]json.RawMessage
					if e = json.Unmarshal(rows[i].Payload, &started); e != nil {
						t.Fatal(e)
					}
					admission := host.admission
					admission.CreationEventHash = "sha256:" + rows[0].EventHash
					started[domain.GoalDAGPermissionAdmissionFieldV1] = mustJSON(admission)
					rows[i].Payload = mustJSON(started)
				}
				rows[i].EventHash, e = domain.ComputeEventHash(rows[i])
				if e != nil {
					t.Fatal(e)
				}
			}
			for i, row := range rows {
				hash, hashErr := domain.ComputeEventHash(row)
				if hashErr != nil || hash != row.EventHash || i > 0 && row.PrevHash != rows[i-1].EventHash {
					t.Fatal("read-only synthetic hash chain", hashErr)
				}
			}
			if e = domain.VerifyChain(rows); e == nil || !strings.Contains(e.Error(), "unknown field") {
				t.Fatal("historical chain validation must reject foreign payload", e)
			}
			// Historical strict schema already rejected this field. This is
			// defense in depth, not evidence of an earlier execution bypass.
			if _, e = domain.Replay(rows); e == nil || !strings.Contains(e.Error(), "unknown field") {
				t.Fatal("expected historical strict schema rejection", e)
			}
			wrapper := &b387AttemptRawMarkerJournal{Journal: host.actual, rows: rows}
			loop.Journal = wrapper
			out, e := loop.RecordNativeSelectedScopedAttemptV1(t.Context(), input, host, host.deadline)
			if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || out.Attempt.Seq != 0 || len(out.Events) != 0 || host.prepares != 0 || host.appends != 0 || host.observes != 0 || wrapper.appends != 0 || host.sends != 1 || host.registry.effects != 0 {
				t.Fatal("reserved historical view advanced", e)
			}
			after, e := host.actual.Load(t.Context(), input.RunID)
			if e != nil || !reflect.DeepEqual(actual, after) {
				t.Fatal("original physical Ask changed", e)
			}
			if _, e = os.Lstat(host.target); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("unexpected file effect", e)
			}
		})
	}
}
