package agent

import (
	"context"
	"database/sql"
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
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

type b333Registry struct {
	*tools.Registry
	effects int
}

func (r *b333Registry) Execute(context.Context, string, json.RawMessage) contract.ToolResult {
	r.effects++
	return contract.ToolResult{}
}

type b333Journal struct {
	ports.Journal
	mode                                   string
	appends, exactAppends, sequenceAppends int
	replaceHead                            func(context.Context) error
}

func (j *b333Journal) call(ctx context.Context, expected uint64, hash string, d domain.EventDraft, exact bool) (domain.Event, error) {
	j.appends++
	if exact {
		j.exactAppends++
	} else {
		j.sequenceAppends++
	}
	if j.mode == "conflict_append" && expected == 2 {
		return domain.Event{}, ports.ErrJournalConflict
	}
	if j.replaceHead != nil && expected == 2 {
		if e := j.replaceHead(ctx); e != nil {
			return domain.Event{}, e
		}
	}
	var ev domain.Event
	var e error
	if exact {
		jex, ok := j.Journal.(interface {
			AppendExactHead(context.Context, uint64, string, domain.EventDraft) (domain.Event, error)
		})
		if !ok {
			return domain.Event{}, errors.New("missing original exact head")
		}
		ev, e = jex.AppendExactHead(ctx, expected, hash, d)
	} else {
		ev, e = j.Journal.Append(ctx, expected, d)
	}
	if e == nil && (j.mode == "unknown_append" && expected == 3 || j.mode == "unknown_ask" && expected == 7) {
		return domain.Event{}, errors.New("synthetic lost actual SQLite CAS acknowledgement")
	}
	return ev, e
}
func (j *b333Journal) Append(ctx context.Context, expected uint64, d domain.EventDraft) (domain.Event, error) {
	return j.call(ctx, expected, "", d, false)
}
func (j *b333Journal) AppendExactHead(ctx context.Context, expected uint64, hash string, d domain.EventDraft) (domain.Event, error) {
	return j.call(ctx, expected, hash, d, true)
}

type b333SequenceOnly struct{ ports.Journal }

type b333GateAlias struct{ Authorizer }

type b333Host struct {
	loop                  *Loop
	journal               ports.Journal
	dbPath                string
	registry              *b333Registry
	gate                  Authorizer
	route                 domain.GoalDAGPermissionRouteV1
	admission             domain.GoalDAGPermissionAdmissionV1
	pair                  []domain.Event
	mode                  string
	target                string
	used, beforeSend      bool
	sends, checks, begins int
	expected              *ports.ModelRequest
	call                  ports.ToolCall
}

func (h *b333Host) exact(ctx context.Context, f NativeSelectedInitialAskFactsV1) bool {
	ev, e := h.journal.Load(ctx, h.route.WorkerRunID)
	_, leafErr := os.Lstat(h.target)
	return errors.Is(leafErr, os.ErrNotExist) && e == nil && reflect.DeepEqual(ev, f.Events) && len(ev) >= 2 && reflect.DeepEqual(ev[:2], h.pair) && reflect.DeepEqual(f.Route, h.route) && reflect.DeepEqual(f.Admission, h.admission) && f.Journal == h.journal && f.Registry == h.registry && f.Gate == h.gate && f.Provider == h && f.Model == h.loop.Model && f.MaxOutputTokens == h.loop.MaxOutputTokens
}
func (h *b333Host) BeginNativeSelectedInitialAskV1(ctx context.Context, f NativeSelectedInitialAskFactsV1) (time.Time, error) {
	h.begins++
	if h.used || f.Phase != NativeSelectedInitialAskBeginV1 || len(f.Events) != 2 || !h.exact(ctx, f) || h.mode == "deny_begin" {
		return time.Time{}, errors.New("original fake host rejected")
	}
	h.used = true
	if h.mode == "expired" {
		return time.Now().Add(-time.Second), nil
	}
	if h.mode == "swap_registry" {
		h.loop.Tools = &b333Registry{Registry: h.registry.Registry}
	}
	if h.mode == "swap_journal" {
		h.loop.Journal = &b333Journal{Journal: h.journal}
	}
	if h.mode == "swap_config" {
		h.loop.MaxOutputTokens++
	}
	if h.mode == "swap_gate" {
		h.loop.Gate = &b333GateAlias{Authorizer: h.gate}
	}

	return time.Now().Add(time.Minute), nil
}
func (h *b333Host) CheckNativeSelectedInitialAskV1(ctx context.Context, f NativeSelectedInitialAskFactsV1) error {
	h.checks++
	if !h.used || !h.exact(ctx, f) {
		return errors.New("fake owner drift")
	}
	if f.Phase == NativeSelectedInitialAskBeforeAppendV1 {
		if f.Candidate == nil || f.Candidate.EventID == "" || f.Candidate.RunID != h.route.WorkerRunID || f.Candidate.WorkspaceHash != h.route.WorkspaceHash || h.mode == "bad_candidate" {
			return errors.New("fake candidate mismatch")
		}
	} else if f.Candidate != nil {
		return errors.New("unexpected candidate")
	}
	if f.Phase == NativeSelectedInitialAskBeforeSendV1 {
		if h.beforeSend || len(f.Events) != 4 || f.Events[3].Type != domain.EventModelRequestStarted || f.Request == nil || h.mode == "revoke" {
			return errors.New("fake admission denied")
		}
		h.beforeSend = true
		h.expected = f.Request
	}
	if h.mode == "postcommit_unknown" && f.Phase == NativeSelectedInitialAskAfterAppendV1 && len(f.Events) == 5 {
		return errors.New("synthetic readback unavailable")
	}
	return nil
}
func (h *b333Host) Stream(ctx context.Context, req ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	ev, e := h.journal.Load(ctx, h.route.WorkerRunID)
	a, ok := ports.CurrentModelAttempt(ctx)
	if !h.beforeSend || h.sends != 0 || !reflect.DeepEqual(req, *h.expected) || e != nil || len(ev) != 4 || !ok || a.RunID != h.route.WorkerRunID || ev[3].AttemptID == nil || a.ID != *ev[3].AttemptID || a.RemainingOutput != h.loop.MaxOutputTokens {
		return errors.New("fake transport was not exactly admitted")
	}
	h.sends++
	if h.mode == "transport_error" {
		return errors.New("synthetic transport unknown")
	}
	if h.mode != "no_tool" {
		if e = emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &h.call}); e != nil {
			return e
		}
		if h.mode == "multiple" {
			c := h.call
			c.ID = "second"
			if e = emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &c}); e != nil {
				return e
			}
		}
	}
	if h.mode != "no_usage" {
		if e = emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7}}); e != nil {
			return e
		}
	}
	stop := "tool_calls"
	if h.mode == "wrong_stop" {
		stop = "unsupported"
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: stop})
}

// Rebind the existing factual B244 fixture to actual four-tool manifest and an
// actual isolated SQLite journal; this does not assert App physical ownership.
func b333New(t *testing.T, mode string) (*b244Fixture, *b333Host, string) {
	t.Helper()
	f := b244New(t, true, false)
	root := t.TempDir()
	if e := os.Mkdir(filepath.Join(root, "src"), 0700); e != nil {
		t.Fatal(e)
	}
	w, e := tools.NewWorkspace(root, nil, 4096, 100, 4096)
	if e != nil {
		t.Fatal(e)
	}
	patch := tools.ApplyPatch{Workspace: w}
	registry, e := tools.NewRegistry(tools.ListFiles{Workspace: w}, tools.ReadFile{Workspace: w}, tools.SearchText{Workspace: w}, patch)
	if e != nil {
		t.Fatal(e)
	}
	trap := &b333Registry{Registry: registry}
	gate, e := policy.New("ask", "deny", nil, patch)
	if e != nil {
		t.Fatal(e)
	}
	if mode == "allow_gate" {
		gate, e = policy.New("allow", "deny", nil, patch)
		if e != nil {
			t.Fatal(e)
		}
	}
	f.loop.Tools, f.loop.Gate = trap, gate
	f.loop.RequireProviderUsage = true
	f.loop.AllowedProviderStopReasons = []string{"tool_calls"}
	r := f.route
	n := *r.NativeSelectedScope
	r.NativeSelectedScope = &n
	if mode == "update_route" {
		n.LiteralMode = "update"
		n.InitialPreimage = scopedApprovalDigestV1([]byte("original"))
		if e = os.WriteFile(filepath.Join(root, "src", "a.txt"), []byte("original"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if mode == "preexisting" {
		if e = os.WriteFile(filepath.Join(root, "src", "a.txt"), []byte("original"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	r.ToolManifestDigest, e = f.loop.scopedRegistryDigestV1()
	if e != nil {
		t.Fatal(e)
	}
	fp := func(prefix string, v any) string {
		t.Helper()
		h, e := canonicaljson.Fingerprint(prefix, v)
		if e != nil {
			t.Fatal(e)
		}
		return h
	}
	sub := map[string]any{"workspace_hash": r.WorkspaceHash, "task_id": r.TaskID, "task_revision": r.TaskRevision, "session_id": r.SessionID, "run_id": string(r.WorkerRunID), "role": "worker", "config_fingerprint": r.ConfigFingerprint, "tool_manifest_digest": r.ToolManifestDigest}
	n.NativeCoordinateDigest = fp("yifold.goal-dag.parent-native-coordinate.v1", struct {
		Subject                                                              map[string]any
		CreationEventID, NodeDigest, PhysicalScopeDigest, ReviewedPlanDigest string
		MaxModelRequests                                                     uint64
	}{sub, r.WorkerCreationEventID, r.NodeDigest, n.ChildPhysicalScopeDigest, r.ReviewedPlanDigest, n.MaxModelRequests})
	n.SelectionDigest = fp("yifold.goal-dag.native-selected-claim.v1", struct {
		Mode                                                                                                     string
		ParentMandate, ParentHead, Claim, ClaimEvent, Graph, Node, Roster, Coordinate, ScopeGrant, SharedMandate string
	}{n.SelectedMode, r.ParentMandateDigest, n.ObservedParentHead, r.ClaimDigest, n.ClaimEventHash, r.GraphDigest, r.NodeDigest, n.RosterDigest, n.NativeCoordinateDigest, n.Grant.GrantDigest, ""})
	if e = r.Validate(); e != nil {
		t.Fatal(e)
	}
	dbPath := filepath.Join(t.TempDir(), "native.db")
	j, e := sqlite.Open(dbPath)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = j.Close() })
	var body map[string]json.RawMessage
	if e = json.Unmarshal(f.events[0].Payload, &body); e != nil {
		t.Fatal(e)
	}
	body[domain.GoalDAGPermissionRouteFieldV1] = mustJSON(r)
	body["workspace"] = mustJSON(root)
	first, e := j.Append(t.Context(), 0, domain.EventDraft{RunID: f.input.RunID, WorkspaceHash: f.input.WorkspaceHash, EventID: r.WorkerCreationEventID, OccurredAt: f.events[0].OccurredAt, Type: domain.EventRunCreated, Payload: mustJSON(body)})
	if e != nil {
		t.Fatal(e)
	}
	a := f.admission
	rd, e := r.Digest()
	if e != nil {
		t.Fatal(e)
	}
	a.RouteDigest = rd
	a.CreationEventHash = "sha256:" + first.EventHash
	na := *a.NativeSelectedScope
	na.SelectionDigest = n.SelectionDigest
	a.NativeSelectedScope = &na
	second, e := j.Append(t.Context(), 1, domain.EventDraft{RunID: f.input.RunID, WorkspaceHash: f.input.WorkspaceHash, EventID: f.events[1].EventID, OccurredAt: f.events[1].OccurredAt, Type: domain.EventRunStarted, Payload: mustJSON(map[string]any{"invocation": "fixture", domain.GoalDAGPermissionAdmissionFieldV1: a})})
	if e != nil {
		t.Fatal(e)
	}
	f.events = []domain.Event{first, second}
	f.route = r
	f.admission = a
	f.loop.Journal = j
	p, e := domain.Replay(f.events)
	if e != nil {
		t.Fatal(e)
	}
	rr, aa, ok := p.GoalDAGPermissionFactsV1()
	if !ok || !reflect.DeepEqual(rr, r) || !reflect.DeepEqual(aa, a) {
		t.Fatal("exact pair")
	}
	h := &b333Host{loop: f.loop, journal: j, dbPath: dbPath, registry: trap, gate: gate, route: r, admission: a, pair: f.events, mode: mode, target: filepath.Join(root, "src", "a.txt"), call: ports.ToolCall{ID: "one", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":"absent","content":"synthetic"}`)}}
	switch mode {
	case "outside":
		h.call.Arguments = json.RawMessage(`{"path":"src/b.txt","mode":"create","expected_sha256":"absent","content":"synthetic"}`)
	case "alias":
		h.call.Arguments = json.RawMessage(`{"path":"src/./a.txt","mode":"create","expected_sha256":"absent","content":"synthetic"}`)
	case "read":
		h.call.Name = "read_file"
		h.call.Arguments = json.RawMessage(`{"path":"src/a.txt"}`)
	case "malformed":
		h.call.Arguments = json.RawMessage(`{"path":`)
	case "double":
		h.call.Arguments = json.RawMessage(`{"path":"src/a.txt","path":"src/a.txt","mode":"create","expected_sha256":"absent","content":"synthetic"}`)
	case "oversize":
		h.call.Arguments = mustJSON(map[string]any{"path": "src/a.txt", "mode": "create", "expected_sha256": "absent", "content": strings.Repeat("x", 65)})
	case "null_content":
		h.call.Arguments = json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":"absent","content":null}`)
	case "missing_preimage":
		h.call.Arguments = json.RawMessage(`{"path":"src/a.txt","mode":"create","content":"synthetic"}`)
	case "wrong_preimage":
		h.call.Arguments = json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":"ABSENT","content":"synthetic"}`)
	case "null_preimage":
		h.call.Arguments = json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":null,"content":"synthetic"}`)
	case "nonstring_preimage":
		h.call.Arguments = json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":0,"content":"synthetic"}`)
	case "extra":
		h.call.Arguments = json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":"absent","content":"synthetic","extra":true}`)
	}
	if mode == "conflict_append" || mode == "unknown_append" || mode == "unknown_ask" {
		wrapper := &b333Journal{Journal: j, mode: mode}
		h.journal = wrapper
		f.loop.Journal = wrapper
	}
	f.loop.Provider = h
	return f, h, filepath.Join(root, "src", "a.txt")
}

func TestNativeSelectedInitialAskB333Actual(t *testing.T) {
	f, h, target := b333New(t, "positive")
	_, e := f.loop.Run(t.Context(), f.input)
	if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || h.sends != 0 || h.used {
		t.Fatal("generic route no longer held", e)
	}
	out, e := f.loop.RunNativeSelectedInitialAskV1(t.Context(), f.input, h)
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || out.RunID != f.input.RunID || h.sends != 1 || h.registry.effects != 0 {
		t.Fatal("native Ask", e, h.sends, h.registry.effects)
	}
	ev, e := h.journal.Load(t.Context(), f.input.RunID)
	if e != nil || len(ev) != 8 || !reflect.DeepEqual(ev[:2], h.pair) {
		t.Fatal("original tail", e, len(ev))
	}
	kinds := []domain.EventType{domain.EventTurnOpened, domain.EventModelRequestStarted, domain.EventModelResponseFinished, domain.EventToolCallProposed, domain.EventPolicyDecided, domain.EventApprovalRequested}
	for j, k := range kinds {
		if ev[j+2].Type != k {
			t.Fatal("exact sequence", ev[j+2].Type, k)
		}
	}
	var actualProposal toolCallPayload
	if json.Unmarshal(ev[5].Payload, &actualProposal) != nil {
		t.Fatal("original proposal")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(actualProposal.Arguments, &fields) != nil || len(fields) != 4 || string(fields["expected_sha256"]) != `"absent"` {
		t.Fatal("original explicit preimage absent or rewritten")
	}
	if _, e = os.Lstat(target); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("workspace effect", e)
	}
	p, e := domain.Replay(ev)
	if e != nil || p.PendingApproval == nil || p.PendingApproval.OperationID != waiting.OperationID {
		t.Fatal("pending actual projection", e)
	}
	for _, try := range []func() (Result, error){func() (Result, error) { return f.loop.RunNativeSelectedInitialAskV1(t.Context(), f.input, h) }, func() (Result, error) { return f.loop.Run(t.Context(), f.input) }, func() (Result, error) { return f.loop.Resume(t.Context(), f.input, ports.Approval{}) }} {
		_, e = try()
		if !errors.Is(e, ErrNativeSelectedScopeHoldV1) {
			t.Fatal("replay or manual fallback", e)
		}
	}
	after, e := h.journal.Load(t.Context(), f.input.RunID)
	if e != nil || !reflect.DeepEqual(after, ev) || h.sends != 1 || h.registry.effects != 0 {
		t.Fatal("retry changed facts", e)
	}
}
func TestNativeSelectedInitialAskB333Holds(t *testing.T) {
	cases := map[string]int{"deny_begin": 2, "expired": 2, "swap_registry": 2, "revoke": 4, "transport_error": 4, "no_usage": 4, "malformed": 4, "postcommit_unknown": 5, "multiple": 5, "outside": 5, "alias": 5, "read": 5, "no_tool": 5, "allow_gate": 5, "double": 5, "swap_journal": 2, "swap_config": 2, "swap_gate": 2, "bad_candidate": 2, "conflict_append": 2, "unknown_append": 4, "unknown_ask": 8, "wrong_stop": 4, "oversize": 5, "null_content": 5, "extra": 5, "missing_preimage": 5, "wrong_preimage": 5, "null_preimage": 5, "nonstring_preimage": 5}
	for mode, want := range cases {
		t.Run(mode, func(t *testing.T) {
			f, h, target := b333New(t, mode)
			_, e := f.loop.RunNativeSelectedInitialAskV1(t.Context(), f.input, h)
			if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || h.sends > 1 || h.registry.effects != 0 {
				t.Fatal("unsafe", e, h.sends)
			}
			ev, le := h.journal.Load(t.Context(), f.input.RunID)
			if le != nil || len(ev) != want {
				t.Fatal("wrong retained tail", le, len(ev), want)
			}
			if _, e = os.Lstat(target); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("workspace effect", e)
			}
			if want <= 4 && mode != "transport_error" && mode != "no_usage" && mode != "malformed" && mode != "wrong_stop" && h.sends != 0 {
				t.Fatal("unadmitted send")
			}
			if j, ok := h.journal.(*b333Journal); ok {
				wantAppends := map[string]int{"conflict_append": 1, "unknown_append": 2, "unknown_ask": 6}[mode]
				if j.appends != wantAppends || j.exactAppends != wantAppends || j.sequenceAppends != 0 {
					t.Fatal("CAS retried", j.appends, wantAppends)
				}
			}
			for _, v := range ev {
				if v.Type == domain.EventOperationStarted || v.Type == domain.EventApprovalGranted {
					t.Fatal("effect or grant")
				}
			}
		})
	}
}

func TestNativeSelectedInitialAskB333WrongEntry(t *testing.T) {
	for _, mode := range []string{"canceled", "wrong_host", "partial", "legacy", "missing_exact"} {
		t.Run(mode, func(t *testing.T) {
			f, h, _ := b333New(t, "positive")
			ctx := t.Context()
			host := NativeSelectedInitialAskHostV1(h)
			switch mode {
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "wrong_host":
				copy := *h
				host = &copy
			case "partial":
				f.loop.Journal = b244RawJournal{h.journal, h.pair[:1]}
			case "missing_exact":
				wrapper := &b333SequenceOnly{Journal: h.journal}
				h.journal = wrapper
				f.loop.Journal = wrapper
			case "legacy":
				other := b244New(t, true, true)
				f.loop.Journal = other.loop.Journal
				f.input = other.input
			}
			_, e := f.loop.RunNativeSelectedInitialAskV1(ctx, f.input, host)
			if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || h.used || h.sends != 0 || h.registry.effects != 0 {
				t.Fatal("wrong original accepted", e)
			}
		})
	}
}

func TestNativeSelectedInitialAskB333OriginalLeafAdmission(t *testing.T) {
	for _, mode := range []string{"preexisting", "update_route"} {
		t.Run(mode, func(t *testing.T) {
			f, h, target := b333New(t, mode)
			_, e := f.loop.RunNativeSelectedInitialAskV1(t.Context(), f.input, h)
			if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || h.sends != 0 || h.registry.effects != 0 {
				t.Fatal("non-absent CREATE or UPDATE entered", e)
			}
			ev, e := h.journal.Load(t.Context(), f.input.RunID)
			raw, re := os.ReadFile(target)
			if e != nil || len(ev) != 2 || re != nil || string(raw) != "original" {
				t.Fatal("original changed", e, re)
			}
		})
	}
}

// Another valid seq2 head is actually substituted in the same isolated SQLite
// file inside the wrapper call, after Core's last pre-CAS Load. No original user
// data or external process is touched, and the alternate chain still replays.
func TestNativeSelectedInitialAskB333ExactHeadDrift(t *testing.T) {
	f, h, target := b333New(t, "positive")
	old := h.pair[1]
	alternate, e := domain.NewEvent(domain.EventDraft{EventID: domain.NewID("evt"), RunID: old.RunID, WorkspaceHash: old.WorkspaceHash, OccurredAt: old.OccurredAt, Type: old.Type, Payload: old.Payload}, old.Seq, old.PrevHash)
	if e != nil || alternate.EventHash == old.EventHash {
		t.Fatal("alternate head", e)
	}
	inserted := 0
	wrapper := &b333Journal{Journal: h.journal, replaceHead: func(ctx context.Context) error {
		db, e := sql.Open("sqlite", h.dbPath)
		if e != nil {
			return e
		}
		defer db.Close()
		result, e := db.ExecContext(ctx, "UPDATE events SET event_id=?, event_hash=? WHERE run_id=? AND seq=2 AND event_hash=?", alternate.EventID, alternate.EventHash, old.RunID, old.EventHash)
		if e != nil {
			return e
		}
		n, e := result.RowsAffected()
		if e != nil || n != 1 {
			return errors.New("fixture same-seq alternate head not installed")
		}
		inserted++
		return nil
	}}
	h.journal = wrapper
	f.loop.Journal = wrapper
	_, e = f.loop.RunNativeSelectedInitialAskV1(t.Context(), f.input, h)
	ev, le := wrapper.Load(t.Context(), f.input.RunID)
	if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || le != nil || inserted != 1 || h.sends != 0 || h.registry.effects != 0 || len(ev) != 2 || !reflect.DeepEqual(ev[0], h.pair[0]) || !reflect.DeepEqual(ev[1], alternate) {
		t.Fatal("same-seq original-head drift wrote new event", e, le, inserted, len(ev), h.sends)
	}
	if _, e = domain.Replay(ev); e != nil {
		t.Fatal("alternate fixture invalid", e)
	}
	if _, e = os.Lstat(target); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("unexpected effect", e)
	}
	if wrapper.exactAppends != 1 || wrapper.sequenceAppends != 0 {
		t.Fatal("exact head mandatory")
	}
}

// A read-only synthetic host Journal view exposes raw corrupted original rows.
// The physical SQLite fixture beneath it remains the genuine valid pair; all
// attempted writes are traps. Historical schema itself rejects foreign keys.
type b379RawMarkerJournal struct {
	ports.Journal
	rows    []domain.Event
	appends int
}

func (j *b379RawMarkerJournal) Load(_ context.Context, id domain.RunID) ([]domain.Event, error) {
	if len(j.rows) != 2 || j.rows[0].RunID != id {
		return nil, errors.New("wrong original Run")
	}
	return append([]domain.Event(nil), j.rows...), nil
}
func (j *b379RawMarkerJournal) Append(context.Context, uint64, domain.EventDraft) (domain.Event, error) {
	j.appends++
	return domain.Event{}, errors.New("unexpected generic append")
}
func (j *b379RawMarkerJournal) AppendExactHead(context.Context, uint64, string, domain.EventDraft) (domain.Event, error) {
	j.appends++
	return domain.Event{}, errors.New("unexpected exact append")
}
func TestNativeSelectedInitialAskB379ReservedMemory(t *testing.T) {
	for _, mode := range []string{"reserved_memory_route", "reserved_memory_null", "reserved_memory_alias", "reserved_memory_receipt_created", "reserved_memory_receipt_started", "reserved_memory_route_started", "reserved_memory_media_alias"} {
		t.Run(mode, func(t *testing.T) {
			f, h, target := b333New(t, "positive")
			original := h.journal
			rows := append([]domain.Event(nil), h.pair...)
			index := 0
			if mode == "reserved_memory_receipt_started" || mode == "reserved_memory_route_started" {
				index = 1
			}
			var body map[string]json.RawMessage
			if e := json.Unmarshal(rows[index].Payload, &body); e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "reserved_memory_route":
				body["verified_procedure_assist_route_v1"] = json.RawMessage(`{"version":1}`)
			case "reserved_memory_null":
				body["verified_procedure_assist_route_v1"] = json.RawMessage(`null`)
			case "reserved_memory_alias":
				body["VerifiedProcedureAssistRouteV1"] = json.RawMessage(`null`)
			case "reserved_memory_receipt_created":
				body["verified_procedure_assist_birth_receipt_v1"] = json.RawMessage(`null`)
			case "reserved_memory_receipt_started":
				body["verified_procedure_assist_birth_receipt_v1"] = json.RawMessage(`{"version":1}`)
			case "reserved_memory_route_started":
				body["Verified_Procedure_Assist_Route_V1"] = json.RawMessage(`null`)
			case "reserved_memory_media_alias":
				body["TaskRef"] = mustJSON(map[string]any{"MediaType": "APPLICATION/VND.YIFOLD.VERIFIED-PROCEDURE-ASSIST-RUN+JSON"})
			}
			rows[index].Payload = mustJSON(body)
			var e error
			rows[index].EventHash, e = domain.ComputeEventHash(rows[index])
			if e != nil {
				t.Fatal(e)
			}
			if index == 0 {
				var started map[string]json.RawMessage
				if e = json.Unmarshal(rows[1].Payload, &started); e != nil {
					t.Fatal(e)
				}
				admission := h.admission
				admission.CreationEventHash = "sha256:" + rows[0].EventHash
				started[domain.GoalDAGPermissionAdmissionFieldV1] = mustJSON(admission)
				rows[1].Payload = mustJSON(started)
				rows[1].PrevHash = rows[0].EventHash
				rows[1].EventHash, e = domain.ComputeEventHash(rows[1])
				if e != nil {
					t.Fatal(e)
				}
			}
			// Prove actual historical schema rejected these foreign keys; the raw
			// negative is defense-in-depth, not a historical execution bypass.
			if _, e = domain.Replay(rows); e == nil || !strings.Contains(e.Error(), "unknown field") {
				t.Fatal("historical schema rejection expected", e)
			}
			for _, ev := range rows {
				hash, e := domain.ComputeEventHash(ev)
				if e != nil || hash != ev.EventHash {
					t.Fatal("raw evidence hash fixture", e)
				}
			}
			wrapper := &b379RawMarkerJournal{Journal: original, rows: rows}
			h.journal = wrapper
			f.loop.Journal = wrapper
			_, e = f.loop.RunNativeSelectedInitialAskV1(t.Context(), f.input, h)
			got, le := original.Load(t.Context(), f.input.RunID)
			if !errors.Is(e, ErrNativeSelectedScopeHoldV1) || le != nil || h.begins != 0 || h.used || h.sends != 0 || h.checks != 0 || h.registry.effects != 0 || wrapper.appends != 0 || !reflect.DeepEqual(got, h.pair) {
				t.Fatal("reserved marker admitted", e, le, h.begins, h.sends, h.checks, wrapper.appends, len(got))
			}
			if _, e = os.Lstat(target); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("reserved marker effect", e)
			}
		})
	}
}
func TestNativeSelectedInitialAskB379ReservedMemoryRaw(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"verified_procedure_assist_route_v1":null`, `{"verified_procedure_assist_route_v1":null,"verified_procedure_assist_route_v1":{}}`, `{"verified\u005fprocedure_assist_route_v1":null}`, `{"verifiedProcedureAssistBirthReceiptV1":null}`, `{"task_ref":{"media_type":"APPLICATION/VND.YIFOLD.VERIFIED-PROCEDURE-ASSIST-RUN+JSON"}}`, `{"TaskRef":{"MediaType":"application/vnd.yifold.verified-procedure-assist-run+json"}}`} {
		if !nativeSelectedInitialAskReservedMemoryV1(json.RawMessage(raw)) {
			t.Fatal("raw reserved marker or malformed envelope accepted", raw)
		}
	}
	for _, raw := range []string{`{}`, `{"task_ref":{"media_type":"application/vnd.yifold.workflow-run+json"}}`, `{"other":null}`} {
		if nativeSelectedInitialAskReservedMemoryV1(json.RawMessage(raw)) {
			t.Fatal("unrelated field held", raw)
		}
	}
}
