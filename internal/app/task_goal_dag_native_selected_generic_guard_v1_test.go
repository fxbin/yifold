//go:build darwin || linux

package app

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b336Known(t *testing.T) b336Fixture {
	t.Helper()
	at := time.Now().UTC().Add(-time.Second)
	d := func(s string) string { return "sha256:" + strings.Repeat(s, 64) }
	runID := domain.NewRunID()
	f := b336Fixture{workspace: b336Canonical(t, t.TempDir()), state: b336Canonical(t, t.TempDir()), cfg: workflowExecConfig(nil)}
	_, workspaceHash, e := workspaceFor(f.workspace, f.cfg)
	if e != nil {
		t.Fatal(e)
	}
	f.hash = workspaceHash
	sessionID := domain.NewID("session")
	r := domain.GoalDAGPermissionRouteV1{Version: 1, Mode: domain.GoalDAGPermissionSmartV1, Execution: domain.GoalDAGPermissionPatchV1, GoalID: "goal_b336", GoalRevision: 3, ParentScopeDigest: d("1"), ParentTaskDigest: d("2"), AcceptanceDigest: d("3"), GraphDigest: d("4"), ParentGrantDigest: d("5"), ParentMandateDigest: d("5"), ParentApprovalReceiptDigest: d("6"), ParentAcceptedAt: at.Add(-time.Minute), ParentExpiresAt: at.Add(time.Hour), NodeDigest: d("7"), AttachedTaskDigest: d("9"), ReviewedPlanDigest: d("a"), WorkflowCreatedHash: d("b"), WorkerStartedHash: d("c"), TaskID: "task_b336", TaskRevision: 3, WorkerRunID: runID, WorkerCreationEventID: domain.NewID("evt"), SessionID: sessionID, WorkspaceHash: workspaceHash, ConfigFingerprint: f.cfg.Fingerprint(), ToolManifestDigest: d("f"), OwnerScopeDigest: d("1"), PrincipalDigest: d("2")}
	n := domain.GoalDAGNativeSelectedScopeV1{Version: 1, SelectedMode: domain.GoalDAGNativeSelectedScopeOnlyV1, ClaimSequence: 4, ClaimPreviousHash: d("b"), ClaimedAt: at.Add(-30 * time.Second), ObservedParentSequence: 5, ObservedParentRevision: 9, ObservedParentHead: d("9"), ObservedParentUpdatedAt: at.Add(-20 * time.Second), PreparedAt: at.Add(-10 * time.Second), ExpiresAt: at.Add(30 * time.Minute), RosterDigest: d("e"), ChildPhysicalScopeDigest: d("f"), MaxModelRequests: 1, DeclarationSequence: 1, DeclarationEventHash: d("a"), DeclaredAt: at.Add(-39 * time.Second), IssueSequence: 2, IssueEventHash: d("c"), IssuedAt: at.Add(-38 * time.Second), BindSequence: 3, BindEventHash: d("b"), BoundAt: at.Add(-37 * time.Second), ScopePinDigest: d("d"), LiteralPath: "src/a.txt", LiteralMode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
	n.Grant = domain.GoalDAGPermissionScopedGrantV1{GrantID: "grant_fixture_b336", GrantDigest: d("4"), ReviewDigest: d("8"), ConsentID: "consent_fixture_b336", ConsentProofDigest: d("7"), OwnerScopeDigest: r.OwnerScopeDigest, PrincipalDigest: r.PrincipalDigest, GenesisHeadHash: d("4"), ApprovedAt: at.Add(-40 * time.Second), ExpiresAt: at.Add(30 * time.Minute)}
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

	if e := r.Validate(); e != nil {
		t.Fatal(e)
	}
	// Valid selected route needs its exact dedicated media. The isolated
	// fixture lacks a Workflow DB; the malformed ordinary fixture below
	// independently tests the actual orphan marker downgrade.
	store, e := artifact.New(manifestArtifactRoot(f.state, f.hash), 0)
	if e != nil {
		t.Fatal(e)
	}
	taskRef, e := store.Put(b384JSON(t, workflowRunLink{WorkflowID: r.WorkflowID, StepID: "worker", MaxModelRequests: n.MaxModelRequests}), "application/json")
	if e != nil {
		t.Fatal(e)
	}
	taskRef.MediaType = workflowRunLinkMediaType
	taskRef.TruncatedPreview = ""
	rawCfg, e := marshalFrozenRunConfig(f.cfg, r.ConfigFingerprint)
	if e != nil {
		t.Fatal(e)
	}
	configRef, e := store.Put(rawCfg, "application/json")
	if e != nil {
		t.Fatal(e)
	}
	first := domain.EventDraft{EventID: r.WorkerCreationEventID, RunID: runID, WorkspaceHash: workspaceHash, OccurredAt: at, Type: domain.EventRunCreated, Payload: b384JSON(t, map[string]any{"task": "synthetic selected Worker", "workspace": f.workspace, "session_id": sessionID, "config_fingerprint": r.ConfigFingerprint, "workflow_max_model_requests": n.MaxModelRequests, "task_ref": taskRef, "config_ref": configRef, domain.GoalDAGPermissionRouteFieldV1: r})}
	j, e := openJournal(f.state, f.hash)
	if e != nil {
		t.Fatal(e)
	}
	ev, e := j.Append(t.Context(), 0, first)
	if e != nil {
		t.Fatal(e)
	}
	rd, _ := r.Digest()
	g := n.Grant
	a := domain.GoalDAGPermissionAdmissionV1{Version: 1, RouteDigest: rd, CreationSequence: 1, CreationEventHash: "sha256:" + ev.EventHash, ScopedGrant: &g, NativeSelectedScope: &domain.GoalDAGNativeSelectedScopeAdmissionV1{Version: 1, SelectionDigest: n.SelectionDigest, ParentSequence: n.ObservedParentSequence, ParentRevision: n.ObservedParentRevision, ParentHead: n.ObservedParentHead, ScopePinDigest: n.ScopePinDigest, GrantDigest: g.GrantDigest, GenesisHeadHash: g.GenesisHeadHash}}
	second := domain.EventDraft{EventID: domain.NewID("evt"), RunID: runID, WorkspaceHash: workspaceHash, OccurredAt: at.Add(time.Millisecond), Type: domain.EventRunStarted, Payload: b384JSON(t, map[string]any{"invocation": "synthetic", domain.GoalDAGPermissionAdmissionFieldV1: a})}
	started, e := j.Append(t.Context(), 1, second)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	f.pair = [2]domain.Event{ev, started}
	projection, e := domain.Replay(f.pair[:])
	if e != nil || projection.LastSeq != 2 || projection.ID != runID {
		t.Fatal("synthetic exact selected pair", e)
	}
	b336CheckNoWorkflow(t, f)
	return f
}

type b336Fixture struct {
	workspace, state, hash string
	cfg                    config.Config
	pair                   [2]domain.Event
}

func b336Canonical(t *testing.T, p string) string {
	t.Helper()
	q, e := filepath.EvalSymlinks(p)
	if e != nil {
		t.Fatal(e)
	}
	return q
}
func b336CheckNoWorkflow(t *testing.T, f b336Fixture) {
	t.Helper()
	if _, e := os.Lstat(workflowDBPath(f.state, f.hash)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("fixture unexpectedly has Workflow DB", e)
	}
}
func b336Malformed(t *testing.T) b336Fixture {
	t.Helper()
	f := b336Fixture{workspace: b336Canonical(t, t.TempDir()), state: b336Canonical(t, t.TempDir()), cfg: workflowExecConfig(nil)}
	_, hash, e := workspaceFor(f.workspace, f.cfg)
	if e != nil {
		t.Fatal(e)
	}
	f.hash = hash
	j, e := openJournal(f.state, f.hash)
	if e != nil {
		t.Fatal(e)
	}
	id := domain.NewRunID()
	at := time.Now().UTC().Add(-time.Second)
	f.pair[0], e = j.Append(t.Context(), 0, domain.EventDraft{RunID: id, WorkspaceHash: f.hash, Type: domain.EventRunCreated, OccurredAt: at, Payload: b384JSON(t, map[string]any{"task": "synthetic", "workspace": f.workspace, "config_fingerprint": f.cfg.Fingerprint(), "session_id": domain.NewID("session")})})
	if e != nil {
		t.Fatal(e)
	}
	f.pair[1], e = j.Append(t.Context(), 1, domain.EventDraft{RunID: id, WorkspaceHash: f.hash, Type: domain.EventRunStarted, OccurredAt: at.Add(time.Millisecond), Payload: b384JSON(t, map[string]any{"invocation": "synthetic"})})
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(filepath.Dir(workflowDBPath(f.state, f.hash)), "runs.db")
	db, e := sql.Open("sqlite", "file:"+path+"?mode=rw")
	if e != nil {
		t.Fatal(e)
	}
	raw := []byte(`{"GoalDagPermissionAdmissionV1":{"NativeSelectedScope":`)
	_, e = db.ExecContext(t.Context(), "UPDATE events SET payload_json=? WHERE run_id=? AND seq=2", raw, id)
	ce := db.Close()
	if e != nil || ce != nil {
		t.Fatal(e, ce)
	}
	f.pair[1].Payload = raw
	b336CheckNoWorkflow(t, f)
	return f
}
func b336DirectCalls(t *testing.T, f b336Fixture, srv Service) []struct {
	name string
	call func() error
} {
	t.Helper()
	ctx := t.Context()
	id := f.pair[0].RunID
	opts := RunOptions{Workspace: f.workspace, StateDir: f.state, Config: f.cfg, Task: "synthetic"}
	return []struct {
		name string
		call func() error
	}{
		{"standalone", func() error {
			return srv.RequireStandaloneRun(ctx, WorkflowScope{Workspace: f.workspace, StateDir: f.state, Config: f.cfg}, id)
		}},
		{"resume", func() error {
			_, e := srv.Resume(ctx, ResumeOptions{RunID: id, Workspace: f.workspace, StateDir: f.state, Config: f.cfg})
			return e
		}},
		{"abort", func() error {
			_, e := srv.Abort(ctx, AbortOptions{RunID: id, Workspace: f.workspace, StateDir: f.state, Config: f.cfg})
			return e
		}},
		{"reconcile", func() error {
			_, e := srv.Reconcile(ctx, ReconcileOptions{RunID: id, Workspace: f.workspace, StateDir: f.state, Config: f.cfg, Verdict: "abort_run"})
			return e
		}},
		{"preview", func() error { _, e := srv.PreviewSessionContext(ctx, f.workspace, f.state, f.cfg, id); return e }},
		{"fork_source", func() error {
			o := opts
			o.ForkSource = &domain.SessionForkSource{RunID: id}
			_, e := srv.Run(ctx, o)
			return e
		}},
		{"continuation", func() error { _, e := srv.ResolveSessionContinuation(ctx, f.workspace, f.state, f.cfg, id); return e }},
		{"fork", func() error { _, e := srv.ResolveSessionFork(ctx, f.workspace, f.state, f.cfg, id); return e }},
		{"previous", func() error { o := opts; o.PrevRunID = id; _, e := srv.Run(ctx, o); return e }},
		{"preassigned", func() error { o := opts; o.PreassignedRunID = id; _, e := srv.Run(ctx, o); return e }},
		{"parent", func() error { o := opts; o.ParentRunID = id; _, e := srv.Run(ctx, o); return e }},
	}
}
func b336AssertDirect(t *testing.T, f b336Fixture, srv Service, calls *int) {
	t.Helper()
	before := b384Files(t, f.state)
	workspaceBefore := b384Files(t, f.workspace)
	for _, c := range b336DirectCalls(t, f, srv) {
		t.Run(c.name, func(t *testing.T) {
			e := c.call()
			if !errors.Is(e, ErrWorkflowRunControlled) || *calls != 0 || !reflect.DeepEqual(before, b384Files(t, f.state)) || !reflect.DeepEqual(workspaceBefore, b384Files(t, f.workspace)) {
				t.Fatalf("selected direct route did not deny before effects: err=%v provider factories=%d state unchanged=%v", e, *calls, reflect.DeepEqual(before, b384Files(t, f.state)))
			}
		})
	}
}
func TestNativeSelectedRunGuardB336KnownDirect(t *testing.T) {
	f := b336Known(t)
	calls := 0
	srv := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		calls++
		return nil, errors.New("unexpected provider assembly")
	}}
	t.Run("strict", func(t *testing.T) { b336AssertDirect(t, f, srv, &calls) })
	// Read-only Inspect is intentionally not a generic control; exact factual
	// projection remains visible and actual ordinary RO sidecars may persist.
	inspected, e := srv.Inspect(t.Context(), f.workspace, f.state, f.cfg, f.pair[0].RunID, true)
	if e != nil || !reflect.DeepEqual(inspected.Events, f.pair[:]) || calls != 0 {
		t.Fatal("selected read-only Inspect changed", e)
	}
	t.Run("checkpointed", func(t *testing.T) { b336AssertDirect(t, f, srv, &calls) })
}
func TestNativeSelectedRunGuardB336MalformedDirect(t *testing.T) {
	f := b336Malformed(t)
	calls := 0
	srv := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		calls++
		return nil, errors.New("unexpected provider assembly")
	}}
	b336AssertDirect(t, f, srv, &calls)
}
func TestNativeSelectedRunGuardB336RawHotSources(t *testing.T) {
	f := b336Known(t)
	malformed := f.pair
	malformed[0].Payload = []byte("{}")
	malformed[1].Payload = []byte(`{"GoalDagPermissionAdmissionV1":{"NativeSelectedScope":`)
	if owned, e := runCreationMarksWorkflow(f.pair[0]); !owned || e != nil {
		t.Fatal("raw first marker not owned", owned, e)
	}
	for _, events := range [][]domain.Event{f.pair[:], malformed[:]} {
		if !errors.Is(rejectTaskParallelControlEventsV2(f.state, f.hash, events), ErrWorkflowRunControlled) || !errors.Is(rejectTaskParallelDecisionDeliveryMediaV1(events), ErrWorkflowRunControlled) {
			t.Fatal("raw source not held")
		}
	}
}
func TestNativeSelectedRunGuardB336LockAndUnknown(t *testing.T) {
	f := b336Known(t)
	calls := 0
	srv := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		calls++
		return nil, errors.New("unexpected provider assembly")
	}}
	opts := ResumeOptions{RunID: f.pair[0].RunID, Workspace: f.workspace, StateDir: f.state, Config: f.cfg}
	lease, e := acquireWorkspaceLock(f.state, f.hash)
	if e != nil {
		t.Fatal(e)
	}
	before := b384Files(t, f.state)
	if _, e = srv.Resume(t.Context(), opts); !errors.Is(e, ErrWorkflowRunControlled) || errors.Is(e, lock.ErrHeld) || calls != 0 || !reflect.DeepEqual(before, b384Files(t, f.state)) {
		t.Fatal("known selected marker masked by held lease", e)
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(filepath.Dir(workflowDBPath(f.state, f.hash)), "runs.db")
	if e = os.WriteFile(path+"-wal", []byte("synthetic unknown WAL"), 0600); e != nil {
		t.Fatal(e)
	}
	before = b384Files(t, f.state)
	if _, e = srv.Resume(t.Context(), opts); !errors.Is(e, ErrStateCorrupt) || errors.Is(e, lock.ErrHeld) || calls != 0 || !reflect.DeepEqual(before, b384Files(t, f.state)) {
		t.Fatal("unknown unlocked marker invented contention", e)
	}
	lease, e = acquireWorkspaceLock(f.state, f.hash)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	before = b384Files(t, f.state)
	if _, e = srv.Resume(t.Context(), opts); !errors.Is(e, ErrStateCorrupt) || !errors.Is(e, lock.ErrHeld) || calls != 0 || !reflect.DeepEqual(before, b384Files(t, f.state)) {
		t.Fatal("actual held unknown did not preserve truthful contention", e)
	}
}
func TestNativeSelectedRunGuardB336OrdinaryInspect(t *testing.T) {
	cfg := withTestProvider(config.Defaults())
	workspace, state := b336Canonical(t, t.TempDir()), b336Canonical(t, t.TempDir())
	calls := 0
	srv := Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return finalProvider{}, nil }}
	res, e := srv.Run(t.Context(), RunOptions{Workspace: workspace, StateDir: state, Config: cfg, Task: "synthetic ordinary"})
	if e != nil || calls != 1 {
		t.Fatal("ordinary run changed", e, calls)
	}
	inspected, e := srv.Inspect(t.Context(), workspace, state, cfg, res.ID, true)
	if e != nil || inspected.Projection.ID != res.ID || calls != 1 {
		t.Fatal("ordinary Inspect", e)
	}
	if e = srv.RequireStandaloneRun(t.Context(), WorkflowScope{Workspace: workspace, StateDir: state, Config: cfg}, res.ID); e != nil || calls != 1 {
		t.Fatal("ordinary checkpointed standalone changed", e, calls)
	}
}

func b384Files(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	e := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		value := info.Mode().String() + info.ModTime().UTC().String()
		if info.Mode()&os.ModeSymlink != 0 {
			link, e := os.Readlink(path)
			if e != nil {
				return e
			}
			value += link
		} else if info.Mode().IsRegular() {
			body, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			value += fmt.Sprintf("%x", sha256.Sum256(body))
		}
		out[rel] = value
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}

func b384JSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

// Both explicit Verifier roles are selected-negative before any delegated fact
// or provider factory. The counterpart parent is an actual ordinary history.
func TestNativeSelectedRunGuardB384VerifierRoles(t *testing.T) {
	for _, role := range []string{"parent", "target"} {
		t.Run(role, func(t *testing.T) {
			f := b336Known(t)
			req := verifierTestRequest(t)
			req.Workspace, req.StateDir = f.workspace, f.state
			req.ParentTools = verifierParentToolNames()
			req.ParentRunID = domain.NewRunID()
			req.TargetRunID = domain.NewRunID()
			if role == "parent" {
				req.ParentRunID = f.pair[0].RunID
			} else {
				seedVerifierParent(t, f.workspace, f.state, req.Config, req.ParentRunID)
				req.TargetRunID = f.pair[0].RunID
			}
			before := b384Files(t, f.state)
			project := b384Files(t, f.workspace)
			calls := 0
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("unexpected provider") }}
			_, e := service.RunVerifier(t.Context(), req)
			if !errors.Is(e, ErrWorkflowRunControlled) || calls != 0 || !reflect.DeepEqual(before, b384Files(t, f.state)) || !reflect.DeepEqual(project, b384Files(t, f.workspace)) {
				t.Fatal("selected Verifier role reached mutable path", role, e, calls)
			}
		})
	}
}
