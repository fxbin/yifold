//go:build darwin || linux

package sqlite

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

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

func b263Payload(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func b263Drafts(t *testing.T) ([2]domain.EventDraft, domain.GoalDAGPermissionRouteV1) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Second)
	d := func(s string) string { return "sha256:" + strings.Repeat(s, 64) }
	runID := domain.NewRunID()
	workspaceHash := d("d")
	sessionID := domain.NewID("session")
	r := domain.GoalDAGPermissionRouteV1{Version: 1, Mode: domain.GoalDAGPermissionSmartV1, Execution: domain.GoalDAGPermissionPatchV1, GoalID: "goal_b263", GoalRevision: 3, ParentScopeDigest: d("1"), ParentTaskDigest: d("2"), AcceptanceDigest: d("3"), GraphDigest: d("4"), ParentGrantDigest: d("5"), ParentMandateDigest: d("5"), ParentApprovalReceiptDigest: d("6"), ParentAcceptedAt: at.Add(-time.Minute), ParentExpiresAt: at.Add(time.Hour), NodeDigest: d("7"), AttachedTaskDigest: d("9"), ReviewedPlanDigest: d("a"), WorkflowCreatedHash: d("b"), WorkerStartedHash: d("c"), TaskID: "task_b263", TaskRevision: 3, WorkerRunID: runID, WorkerCreationEventID: domain.NewID("evt"), SessionID: sessionID, WorkspaceHash: workspaceHash, ConfigFingerprint: d("e"), ToolManifestDigest: d("f"), OwnerScopeDigest: d("1"), PrincipalDigest: d("2")}
	n := domain.GoalDAGNativeSelectedScopeV1{Version: 1, SelectedMode: domain.GoalDAGNativeSelectedScopeOnlyV1, ClaimSequence: 4, ClaimPreviousHash: d("b"), ClaimedAt: at.Add(-30 * time.Second), ObservedParentSequence: 5, ObservedParentRevision: 9, ObservedParentHead: d("9"), ObservedParentUpdatedAt: at.Add(-20 * time.Second), PreparedAt: at.Add(-10 * time.Second), ExpiresAt: at.Add(30 * time.Minute), RosterDigest: d("e"), ChildPhysicalScopeDigest: d("f"), MaxModelRequests: 1, DeclarationSequence: 1, DeclarationEventHash: d("a"), DeclaredAt: at.Add(-39 * time.Second), IssueSequence: 2, IssueEventHash: d("c"), IssuedAt: at.Add(-38 * time.Second), BindSequence: 3, BindEventHash: d("b"), BoundAt: at.Add(-37 * time.Second), ScopePinDigest: d("d"), LiteralPath: "src/a.txt", LiteralMode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
	n.Grant = domain.GoalDAGPermissionScopedGrantV1{GrantID: "grant_fixture_b263", GrantDigest: d("4"), ReviewDigest: d("8"), ConsentID: "consent_fixture_b263", ConsentProofDigest: d("7"), OwnerScopeDigest: r.OwnerScopeDigest, PrincipalDigest: r.PrincipalDigest, GenesisHeadHash: d("4"), ApprovedAt: at.Add(-40 * time.Second), ExpiresAt: at.Add(30 * time.Minute)}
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
	first := domain.EventDraft{EventID: r.WorkerCreationEventID, RunID: runID, WorkspaceHash: workspaceHash, OccurredAt: at, Type: domain.EventRunCreated, Payload: b263Payload(t, map[string]any{"task": "synthetic selected Worker", "workspace": "/fixture", "session_id": sessionID, "config_fingerprint": r.ConfigFingerprint, "task_ref": map[string]any{"sha256": d("a"), "media_type": "application/vnd.yifold.workflow-run+json", "bytes": 1}, "config_ref": map[string]any{"sha256": d("b"), "media_type": "application/json", "bytes": 1}, "workflow_max_model_requests": n.MaxModelRequests, domain.GoalDAGPermissionRouteFieldV1: r})}
	ev, e := domain.NewEvent(first, 1, domain.GenesisHash)
	if e != nil {
		t.Fatal(e)
	}
	rd, _ := r.Digest()
	g := n.Grant
	a := domain.GoalDAGPermissionAdmissionV1{Version: 1, RouteDigest: rd, CreationSequence: 1, CreationEventHash: "sha256:" + ev.EventHash, ScopedGrant: &g, NativeSelectedScope: &domain.GoalDAGNativeSelectedScopeAdmissionV1{Version: 1, SelectionDigest: n.SelectionDigest, ParentSequence: n.ObservedParentSequence, ParentRevision: n.ObservedParentRevision, ParentHead: n.ObservedParentHead, ScopePinDigest: n.ScopePinDigest, GrantDigest: g.GrantDigest, GenesisHeadHash: g.GenesisHeadHash}}
	second := domain.EventDraft{EventID: domain.NewID("evt"), RunID: runID, WorkspaceHash: workspaceHash, OccurredAt: at.Add(time.Millisecond), Type: domain.EventRunStarted, Payload: b263Payload(t, map[string]any{"invocation": "synthetic", domain.GoalDAGPermissionAdmissionFieldV1: a})}
	return [2]domain.EventDraft{first, second}, r
}
func b263Path(t *testing.T) string {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "runs.db")
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	return path
}

func b263Pin(t *testing.T, path string) GoalDAGNativeSelectedBirthPinV1 {
	t.Helper()
	p, e := nativeSelectedBirthObserveV1(path, true)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func b263Disk(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestNativeSelectedJournalBirthB263Actual(t *testing.T) {
	path := b263Path(t)
	pin := b263Pin(t, path)
	drafts, r := b263Drafts(t)
	out, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, pin, drafts, r)
	if e != nil || out.Events[0].Seq != 1 || out.Events[1].Seq != 2 || !nativeSelectedBirthSameV1(pin, out.Pin, false) {
		t.Fatal("actual birth", e)
	}
	after := b263Disk(t, path)
	got, e := ReadColdGoalDAGNativeSelectedBirthPairV1(t.Context(), path, out.Pin, out.Events, r)
	if e != nil || !reflect.DeepEqual(got, out.Events) {
		t.Fatal("exact cold birth", e)
	}
	if _, e = AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, out.Pin, drafts, r); e == nil {
		t.Fatal("duplicate selected birth")
	}
	if !reflect.DeepEqual(after, b263Disk(t, path)) {
		t.Fatal("cold/retry changed bytes")
	}
}
func TestNativeSelectedJournalBirthB263Strict(t *testing.T) {
	for _, kind := range []string{"wrong_route", "wrong_creation", "wrong_run", "wrong_workspace", "duplicate_id", "missing_marker", "bad_admission_hash", "three_fields", "future", "expired", "foreign_pin", "sidecar", "partial", "other_run", "missing_db"} {
		t.Run(kind, func(t *testing.T) {
			path := b263Path(t)
			pin := b263Pin(t, path)
			drafts, r := b263Drafts(t)
			var started map[string]any
			if e := json.Unmarshal(drafts[1].Payload, &started); e != nil {
				t.Fatal(e)
			}
			switch kind {
			case "wrong_route":
				r.NativeSelectedScope = nil
			case "wrong_creation":
				drafts[0].EventID = domain.NewID("evt")
			case "wrong_run":
				drafts[1].RunID = domain.NewRunID()
			case "wrong_workspace":
				drafts[1].WorkspaceHash = "wrong"
			case "duplicate_id":
				drafts[1].EventID = drafts[0].EventID
			case "missing_marker":
				delete(started, domain.GoalDAGPermissionAdmissionFieldV1)
			case "bad_admission_hash":
				started[domain.GoalDAGPermissionAdmissionFieldV1].(map[string]any)["creation_event_hash"] = "sha256:" + strings.Repeat("a", 64)
			case "three_fields":
				started["unexpected"] = "untrusted"
			case "future":
				drafts[1].OccurredAt = time.Now().UTC().Add(time.Second * 10)
			case "expired":
				drafts[1].OccurredAt = r.NativeSelectedScope.ExpiresAt
			case "foreign_pin":
				pin = b263Pin(t, b263Path(t))
			case "sidecar":
				if e := os.WriteFile(path+"-wal", nil, 0600); e != nil {
					t.Fatal(e)
				}
			case "partial", "other_run":
				j, e := Open(path)
				if e != nil {
					t.Fatal(e)
				}
				first := drafts[0]
				if kind == "other_run" {
					first = domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: r.WorkspaceHash, Type: domain.EventRunCreated, Payload: b263Payload(t, map[string]any{"task": "unrelated", "workspace": "/fixture"})}
				}
				if _, e = j.Append(t.Context(), 0, first); e != nil {
					t.Fatal(e)
				}
				if e = j.Close(); e != nil {
					t.Fatal(e)
				}
				pin = b263Pin(t, path)
			case "missing_db":
				path = filepath.Join(filepath.Dir(path), "missing", "runs.db")
			}
			drafts[1].Payload = b263Payload(t, started)
			old := []byte(nil)
			if kind != "missing_db" {
				old = b263Disk(t, path)
			}
			if _, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, pin, drafts, r); e == nil {
				t.Fatal("bad native pair accepted")
			}
			if kind == "missing_db" {
				if _, e := os.Lstat(path); !os.IsNotExist(e) {
					t.Fatal("created missing original DB")
				}
				return
			}
			if !reflect.DeepEqual(old, b263Disk(t, path)) {
				t.Fatal("bad pair changed original bytes")
			}
		})
	}
}
func TestNativeSelectedJournalBirthB263UnknownNoRetry(t *testing.T) {
	path := b263Path(t)
	pin := b263Pin(t, path)
	drafts, r := b263Drafts(t)
	out, e := appendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, pin, drafts, r, func() error { return errors.New("lost commit acknowledgment") })
	if !errors.Is(e, ErrGoalDAGNativeSelectedBirthUnconfirmedV1) || out.Events[0].EventID == "" || out.Pin.File != nil {
		t.Fatal("unknown receipt", e)
	}
	current := b263Pin(t, path)
	before := b263Disk(t, path)
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairV1(t.Context(), path, current, out.Events, r); e != nil {
		t.Fatal("retained atomic pair", e)
	}
	if _, e = AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, current, drafts, r); e == nil {
		t.Fatal("unknown retry")
	}
	if !reflect.DeepEqual(before, b263Disk(t, path)) {
		t.Fatal("unknown retry changed bytes")
	}
}
func TestNativeSelectedJournalBirthB263CanceledBeforeEffect(t *testing.T) {
	path := b263Path(t)
	pin := b263Pin(t, path)
	drafts, r := b263Drafts(t)
	before := b263Disk(t, path)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := AppendGoalDAGNativeSelectedBirthPairV1(ctx, path, pin, drafts, r); e == nil {
		t.Fatal("canceled append")
	}
	if !reflect.DeepEqual(before, b263Disk(t, path)) {
		t.Fatal("canceled altered source")
	}
}

func TestNativeSelectedJournalBirthB263ColdExtraHistoryAndSchema(t *testing.T) {
	for _, kind := range []string{"other_run", "extra_schema"} {
		t.Run(kind, func(t *testing.T) {
			path := b263Path(t)
			pin := b263Pin(t, path)
			drafts, r := b263Drafts(t)
			out, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, pin, drafts, r)
			if e != nil {
				t.Fatal(e)
			}
			j, e := Open(path)
			if e != nil {
				t.Fatal(e)
			}
			if kind == "other_run" {
				if _, e = j.Append(t.Context(), 0, domain.EventDraft{RunID: domain.NewRunID(), WorkspaceHash: r.WorkspaceHash, Type: domain.EventRunCreated, Payload: b263Payload(t, map[string]any{"task": "ordinary new unrelated", "workspace": "/fixture"})}); e != nil {
					t.Fatal(e)
				}
			} else {
				if _, e = j.db.ExecContext(t.Context(), "CREATE TABLE sqliteXunexpected (n INTEGER)"); e != nil {
					t.Fatal(e)
				}
			}
			if e = j.Close(); e != nil {
				t.Fatal(e)
			}
			current := b263Pin(t, path)
			before := b263Disk(t, path)
			if _, e = ReadColdGoalDAGNativeSelectedBirthPairV1(t.Context(), path, current, out.Events, r); e == nil {
				t.Fatal("extra original history/schema accepted")
			}
			if !reflect.DeepEqual(before, b263Disk(t, path)) {
				t.Fatal("cold denial changed DB")
			}
		})
	}
}
func TestNativeSelectedJournalBirthB263PostCommitCanceled(t *testing.T) {
	path := b263Path(t)
	pin := b263Pin(t, path)
	drafts, r := b263Drafts(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out, e := appendGoalDAGNativeSelectedBirthPairV1(ctx, path, pin, drafts, r, func() error { cancel(); return nil })
	if !errors.Is(e, ErrGoalDAGNativeSelectedBirthUnconfirmedV1) || out.Events[0].EventID == "" || out.Pin.File != nil {
		t.Fatal("late cancellation not unknown", e)
	}
	current := b263Pin(t, path)
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairV1(t.Context(), path, current, out.Events, r); e != nil {
		t.Fatal("retained pair facts unavailable", e)
	}
}

func TestNativeSelectedJournalBirthB263ActualDeadlineBeforeCommit(t *testing.T) {
	path := b263Path(t)
	pin := b263Pin(t, path)
	drafts, r := b263Drafts(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	called := false
	out, e := appendGoalDAGNativeSelectedBirthPairObservedV1(ctx, path, pin, drafts, r, func() error { called = true; <-ctx.Done(); return nil }, nil)
	if e == nil || !called || out.Events[0].EventID != "" || out.Pin.File != nil {
		t.Fatal("late precommit not rollback", e, called)
	}
	// database/sql cancellation can asynchronously close its original
	// connection; zero WAL/SHM may remain for that brief interval. Observe
	// only, never remove sidecars or retry birth. Cold proof must wait.
	var current GoalDAGNativeSelectedBirthPinV1
	stop := time.Now().Add(2 * time.Second)
	for {
		current, e = nativeSelectedBirthObserveV1(path, true)
		if e == nil {
			break
		}
		if !time.Now().Before(stop) {
			t.Fatal("rollback not independently cold-confirmed", e)
		}
		time.Sleep(10 * time.Millisecond)
	}
	j, e := OpenBuilderJoinColdV1(t.Context(), path, current.File)
	if e != nil {
		t.Fatal(e)
	}
	ids, e := j.RunIDs(t.Context())
	ce := j.Close()
	if e != nil || ce != nil || len(ids) != 0 {
		t.Fatal("partial birth after canceled deadline", e, ce)
	}
}
