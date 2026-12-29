package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type retainedTerminalJournalB210 struct {
	*memory.Journal
	fault           string
	terminalAppends int
	failRead        bool
}

func (j *retainedTerminalJournalB210) Load(ctx context.Context, id domain.RunID) ([]domain.Event, error) {
	if j.failRead {
		j.failRead = false
		return nil, errors.New("synthetic postcommit readback unavailable")
	}
	return j.Journal.Load(ctx, id)
}

func (j *retainedTerminalJournalB210) Append(ctx context.Context, seq uint64, d domain.EventDraft) (domain.Event, error) {
	if d.Type == domain.EventOperationSucceeded {
		j.terminalAppends++
		if j.fault == "before" {
			return domain.Event{}, ports.ErrJournalConflict
		}
		if j.fault == "after" {
			_, e := j.Journal.Append(ctx, seq, d)
			if e != nil {
				return domain.Event{}, e
			}
			// Deliberately return the ordinary retryable CAS error *after* actual
			// native terminal durability. The dedicated receipt path must not retry.
			return domain.Event{}, ports.ErrJournalConflict
		}
		if j.fault == "false-ack" {
			prior, e := j.Journal.Load(ctx, d.RunID)
			if e != nil {
				return domain.Event{}, e
			}
			return domain.NewEvent(d, seq+1, prior[len(prior)-1].EventHash)
		}
		if j.fault == "readback-fail" {
			ev, e := j.Journal.Append(ctx, seq, d)
			if e != nil {
				return domain.Event{}, e
			}
			j.failRead = true
			return ev, nil
		}
		if j.fault == "wrong-ack" {
			ev, e := j.Journal.Append(ctx, seq, d)
			if e != nil {
				return domain.Event{}, e
			}
			ev.EventHash = strings.Repeat("f", 64)
			return ev, nil
		}
	}
	return j.Journal.Append(ctx, seq, d)
}

type retainedTerminalArtifactsB210 struct {
	bodies map[string][]byte
	puts   int
}

func (a *retainedTerminalArtifactsB210) Put(body []byte, media string) (contract.Ref, error) {
	a.puts++
	digest := scopedApprovalDigestV1(body)
	a.bodies[digest] = append([]byte(nil), body...)
	return contract.Ref{SHA256: digest, MediaType: media, Bytes: int64(len(body))}, nil
}
func (a *retainedTerminalArtifactsB210) Open(ref contract.Ref) ([]byte, error) {
	body, ok := a.bodies[ref.SHA256]
	if !ok {
		return nil, errors.New("missing synthetic artifact")
	}
	return append([]byte(nil), body...), nil
}
func (a *retainedTerminalArtifactsB210) OpenBounded(ref contract.Ref, max int64) ([]byte, error) {
	b, e := a.Open(ref)
	if e != nil || int64(len(b)) > max {
		return nil, errors.New("synthetic artifact unavailable")
	}
	return b, nil
}

type retainedTerminalFixtureB210 struct {
	loop      *Loop
	j         *retainedTerminalJournalB210
	artifacts *retainedTerminalArtifactsB210
	p         domain.RunProjection
	draft     domain.EventDraft
	result    contract.ToolResult
	receipt   contract.RetainedPatchDispositionV1
}

func newRetainedTerminalFixtureB210(t *testing.T, mode, path string) *retainedTerminalFixtureB210 {
	t.Helper()
	j := &retainedTerminalJournalB210{Journal: memory.New()}
	store := &retainedTerminalArtifactsB210{bodies: make(map[string][]byte)}
	f := &retainedTerminalFixtureB210{loop: &Loop{Journal: j, Artifacts: store}, j: j, artifacts: store}
	at := time.Now().UTC().Add(-time.Minute)
	d := func(s string) string { return "sha256:" + strings.Repeat(s, 64) }
	permissionMode, execution := domain.GoalDAGPermissionReviewV1, domain.GoalDAGPermissionManualV1
	if mode == "scoped" {
		permissionMode, execution = domain.GoalDAGPermissionSmartV1, domain.GoalDAGPermissionPatchV1
	}
	r := domain.GoalDAGPermissionRouteV1{Version: 1, Mode: permissionMode, Execution: execution, GoalID: "goal_b210", GoalRevision: 3, ParentScopeDigest: d("1"), ParentTaskDigest: d("2"), AcceptanceDigest: d("3"), GraphDigest: d("4"), ParentGrantDigest: d("5"), ParentApprovalReceiptDigest: d("6"), ParentAcceptedAt: at.Add(-time.Minute), ParentExpiresAt: at.Add(time.Hour), NodeDigest: d("7"), ClaimDigest: d("8"), AttachedTaskDigest: d("9"), ReviewedPlanDigest: d("a"), WorkflowID: "wf_goal_dag_claim_v1_" + strings.Repeat("8", 64), WorkflowCreatedHash: d("b"), WorkerStartedHash: d("c"), TaskID: "task_b210", TaskRevision: 2, WorkerRunID: domain.NewRunID(), WorkerCreationEventID: domain.NewID("evt"), SessionID: "session_b210", WorkspaceHash: d("d"), ConfigFingerprint: d("e"), ToolManifestDigest: d("f"), OwnerScopeDigest: d("1"), PrincipalDigest: d("2")}
	turn, op := domain.TurnID("turn_b210"), domain.OperationID("op_b210")
	// Native-shaped test prefix uses raw JSON on purpose; the redaction negative
	// can include a fictional credential-like filename and test exact rejection.
	add := func(kind domain.EventType, tid *domain.TurnID, oid *domain.OperationID, id string, body any) domain.Event {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		draft := domain.EventDraft{RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, EventID: id, Type: kind, TurnID: tid, OperationID: oid, OccurredAt: at.Add(time.Duration(f.p.LastSeq) * time.Second), Payload: raw}
		if e = f.loop.append(t.Context(), &f.p, draft); e != nil {
			t.Fatalf("native-shaped %s: %v", kind, e)
		}
		ev, e := j.Load(t.Context(), r.WorkerRunID)
		if e != nil {
			t.Fatal(e)
		}
		return ev[len(ev)-1]
	}
	createdBody := map[string]any{"task": "synthetic original", "workspace": "/synthetic", "session_id": r.SessionID, "config_fingerprint": r.ConfigFingerprint, "task_ref": map[string]any{"sha256": d("a"), "media_type": "application/vnd.yifold.workflow-run+json", "bytes": 1}, "config_ref": map[string]any{"sha256": d("b"), "media_type": "application/json", "bytes": 1}, "workflow_max_model_requests": 3}
	if mode != "unmarked" {
		createdBody[domain.GoalDAGPermissionRouteFieldV1] = r
	}
	created := add(domain.EventRunCreated, nil, nil, r.WorkerCreationEventID, createdBody)
	rd, e := r.Digest()
	if e != nil {
		t.Fatal(e)
	}
	a := domain.GoalDAGPermissionAdmissionV1{Version: 1, RouteDigest: rd, CreationSequence: 1, CreationEventHash: "sha256:" + created.EventHash}
	if mode == "scoped" {
		a.ScopedGrant = &domain.GoalDAGPermissionScopedGrantV1{GrantID: "grant_b210", ScopeKeyDigest: d("3"), GrantDigest: d("4"), ReviewDigest: d("5"), ScopeAnchorDigest: d("6"), ConsentID: "consent_b210", ConsentProofDigest: d("7"), OwnerScopeDigest: r.OwnerScopeDigest, PrincipalDigest: r.PrincipalDigest, GenesisHeadHash: d("4"), ApprovedAt: at, ExpiresAt: at.Add(30 * time.Minute)}
	}
	startedBody := map[string]any{"invocation": "synthetic"}
	if mode != "unmarked" {
		startedBody[domain.GoalDAGPermissionAdmissionFieldV1] = a
	}
	add(domain.EventRunStarted, nil, nil, "", startedBody)
	ad, e := a.Digest()
	if e != nil {
		t.Fatal(e)
	}
	before, after, fp := d("a"), d("b"), d("9")
	args, e := json.Marshal(map[string]any{"path": path, "mode": "update", "expected_sha256": before, "replacements": []map[string]string{{"old": "x", "new": "y"}}})
	if e != nil {
		t.Fatal(e)
	}
	add(domain.EventTurnOpened, &turn, nil, "", map[string]int{"turn": 1})
	proposal := add(domain.EventToolCallProposed, &turn, &op, "", map[string]any{"call_id": "patch", "tool_name": "apply_patch", "arguments": json.RawMessage(args)})
	var orig struct {
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(proposal.Payload, &orig) != nil {
		t.Fatal("native proposal")
	}
	rawDigest := scopedApprovalDigestV1(orig.Arguments)
	norm, e := canonicaljson.NormalizeObjectMembers(orig.Arguments)
	if e != nil {
		t.Fatal(e)
	}
	execDigest := scopedApprovalDigestV1(norm)
	add(domain.EventPolicyDecided, &turn, &op, "", map[string]string{"effect": "ask", "rule": "workspace_write", "fingerprint": fp})
	ask := add(domain.EventApprovalRequested, &turn, &op, "", map[string]string{"fingerprint": fp, "summary": "synthetic original"})
	source, binding := domain.RetainedPatchManualSourceV1, d("7")
	var approval domain.Event
	var ledgerSeq uint64
	var ledgerHash, grant string
	if mode == "scoped" {
		source = domain.ScopedApprovalSourceV1
		execDigest = rawDigest
		g := a.ScopedGrant
		ledgerSeq = 1
		ledgerHash = d("8")
		grant = g.GrantDigest
		attemptBody := domain.ScopedApprovalAttemptedPayloadV1{AuthorizationSource: source, GrantDigest: g.GrantDigest, ReviewDigest: g.ReviewDigest, OwnerScopeDigest: g.OwnerScopeDigest, ConsentProofDigest: g.ConsentProofDigest, ExecutionBindingDigest: binding, ScopeKind: "goal", ScopeID: r.GoalID, ScopeRevision: r.GoalRevision, ScopeAnchorDigest: g.ScopeAnchorDigest, TaskID: r.TaskID, TaskRevision: r.TaskRevision, SessionID: r.SessionID, Role: "worker", ToolManifestDigest: r.ToolManifestDigest, ConfigFingerprint: r.ConfigFingerprint, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, Fingerprint: fp, ArgumentsDigest: rawDigest, ArgumentsBytes: uint64(len(orig.Arguments)), Tool: "apply_patch", PatchPath: path, PatchBefore: before, PatchAfter: after, PatchBytes: 2, GrantExpiresAt: g.ExpiresAt}
		intent := add(domain.EventScopedApprovalAttemptedV1, &turn, &op, "", attemptBody)
		approval = add(domain.EventApprovalGrantedScopedV1, &turn, &op, "", domain.ScopedApprovalGrantedPayloadV1{AuthorizationSource: source, GrantDigest: g.GrantDigest, ReviewDigest: g.ReviewDigest, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, AttemptSequence: intent.Seq, AttemptEventHash: "sha256:" + intent.EventHash, Fingerprint: fp, LedgerConsumeSequence: ledgerSeq, LedgerConsumeEventHash: ledgerHash, SourceProofDigest: d("9"), GrantExpiresAt: g.ExpiresAt})
		add(domain.EventPolicyDecided, &turn, &op, "", map[string]string{"effect": "allow", "rule": domain.ScopedApprovalRuleV1, "fingerprint": fp})
	} else {
		approval = add(domain.EventApprovalGranted, &turn, &op, "", map[string]string{"fingerprint": fp, "actor": "user"})
		add(domain.EventRunResumed, nil, nil, "", map[string]any{"invocation": "synthetic", "from_seq": ask.Seq, "workspace_observation": d("c")})
		add(domain.EventPolicyDecided, &turn, &op, "", map[string]string{"effect": "allow", "rule": "approved_once", "fingerprint": fp})
	}
	start := add(domain.EventOperationStarted, &turn, &op, "", map[string]any{"tool_name": "apply_patch", "side_effect_class": "workspace", "planned_path": path, "planned_before": before, "planned_after": after, "planned_before_ref": map[string]any{"sha256": before, "bytes": 1, "media_type": "application/octet-stream"}})
	obj := func(identity, sha string) domain.RetainedPatchObjectV1 {
		return domain.RetainedPatchObjectV1{IdentityDigest: identity, SHA256: sha, Bytes: 1, Mode: 0600, OwnerUID: 501, GroupGID: 20, MetadataDigest: d("6")}
	}
	f.receipt = contract.RetainedPatchDispositionV1{Version: 1, Disposition: domain.RetainedPatchUnresolvedV1, WorkspaceHash: r.WorkspaceHash, ConfigFingerprint: r.ConfigFingerprint, RouteDigest: rd, AdmissionDigest: ad, RunID: r.WorkerRunID, TurnID: turn, OperationID: op, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, ApprovalSequence: approval.Seq, ApprovalEventHash: "sha256:" + approval.EventHash, AuthorizationSource: source, ScopedGrantDigest: grant, LedgerConsumeSequence: ledgerSeq, LedgerConsumeEventHash: ledgerHash, StartedSequence: start.Seq, StartedEventHash: "sha256:" + start.EventHash, OperationFingerprint: fp, ProposalArgumentsDigest: rawDigest, ExecutionArgumentsDigest: execDigest, PhysicalBindingDigest: binding, PhysicalRootDigest: d("1"), ParentIdentityDigest: d("2"), SubjectBeforeDigest: d("c"), SubjectAfterDigest: d("d"), PatchPath: path, PatchMode: "update", RetainedName: ".yifold-scoped-patch-" + strings.Repeat("a", 32), Before: obj(d("3"), before), After: obj(d("4"), after), PublishedAt: start.OccurredAt.Add(time.Millisecond)}
	f.result = contract.ToolSuccess(map[string]string{"path": path, "before_hash": before, "after_hash": after}, "synthetic result", 1, after, false)
	f.result.RetainedPatchDispositionV1 = &f.receipt
	f.draft = domain.EventDraft{Type: domain.EventOperationSucceeded, RunID: r.WorkerRunID, WorkspaceHash: r.WorkspaceHash, TurnID: &turn, OperationID: &op, OccurredAt: start.OccurredAt.Add(time.Second)}
	if f.receipt.Validate() != nil {
		t.Fatal("invalid closed synthetic receipt", f.receipt.Validate())
	}
	return f
}
func (f *retainedTerminalFixtureB210) events(t *testing.T) []domain.Event {
	t.Helper()
	ev, e := f.j.Load(t.Context(), f.draft.RunID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = domain.Replay(ev); e != nil {
		t.Fatal("original chain not replayable", e)
	}
	return ev
}

func TestRetainedPatchB210bNativeTerminalAndLegacy(t *testing.T) {
	for _, mode := range []string{"manual", "scoped", "unmarked"} {
		t.Run(mode, func(t *testing.T) {
			f := newRetainedTerminalFixtureB210(t, mode, "src/a.txt")
			if mode == "unmarked" {
				f.result.RetainedPatchDispositionV1 = nil
			}
			original := f.events(t)
			oldPayload := f.loop.resultPayload("apply_patch", f.result)
			if oldPayload.RetainedPatchDispositionV1 != nil {
				t.Fatal("generic result payload elevated private field")
			}
			rawResult, e := json.Marshal(f.result)
			if e != nil {
				t.Fatal(e)
			}
			var sink []domain.Event
			f.loop.OnEvent = func(e domain.Event) { sink = append(sink, e) }
			if e = f.loop.appendRetainedPatchTerminalV1(t.Context(), &f.p, f.draft, oldPayload, f.result); e != nil {
				t.Fatal(e)
			}
			ev := f.events(t)
			if len(ev) != len(original)+1 || !reflect.DeepEqual(ev[:len(original)], original) || len(sink) != 1 || !reflect.DeepEqual(sink[0], ev[len(ev)-1]) || f.j.terminalAppends != 1 || f.p.PendingOperation != nil {
				t.Fatal("native original CAS/readback mismatch")
			}
			observed, ok, e := domain.RetainedPatchDispositionFromEventV1(ev[len(ev)-1])
			if e != nil || (mode == "unmarked" && ok) || (mode != "unmarked" && (!ok || observed != f.receipt)) {
				t.Fatal("incorrect optional native receipt", observed, ok, e)
			}
			if mode == "unmarked" {
				var want map[string]json.RawMessage
				if json.Unmarshal(mustJSON(oldPayload), &want) != nil {
					t.Fatal("legacy payload")
				}
				want["payload_version"] = json.RawMessage("1")
				expected, _ := json.Marshal(want)
				if !bytes.Equal(ev[len(ev)-1].Payload, expected) {
					t.Fatal("nil legacy native envelope bytes changed")
				}
			}
			var body map[string]json.RawMessage
			if json.Unmarshal(ev[len(ev)-1].Payload, &body) != nil {
				t.Fatal("terminal payload")
			}
			biz := mustJSON(f.result)
			if !bytes.Equal(body["result"], biz) || bytes.Contains(body["result"], []byte(domain.RetainedPatchDispositionFieldV1)) {
				t.Fatal("metadata leaked inside business result")
			}
			if oldPayload.ResultRef == nil || !bytes.Equal(f.artifacts.bodies[oldPayload.ResultRef.SHA256], rawResult) {
				t.Fatal("ResultRef business bytes changed")
			}
			if mode != "unmarked" {
				f.receipt.RetainedName = "mutated caller copy"
			}
			if e = f.loop.appendToolResult(t.Context(), &f.p, RunInput{RunID: f.draft.RunID, WorkspaceHash: f.draft.WorkspaceHash}, *f.draft.TurnID, *f.draft.OperationID, f.result); e != nil {
				t.Fatal(e)
			}
			tail := f.events(t)
			if len(tail) != len(ev)+1 || tail[len(ev)].Type != domain.EventToolResultAppended || bytes.Contains(tail[len(ev)].Payload, []byte(domain.RetainedPatchDispositionFieldV1)) {
				t.Fatal("model-visible business wire leaked receipt")
			}
			var exact map[string]json.RawMessage
			if json.Unmarshal(biz, &exact) != nil {
				t.Fatal("model result")
			}
			exact["payload_version"] = json.RawMessage("1")
			expected, _ := json.Marshal(exact)
			if !bytes.Equal(tail[len(ev)].Payload, expected) {
				t.Fatal("ToolResultAppended business wire changed")
			}
			if mode != "unmarked" {
				again, ok, e := domain.RetainedPatchDispositionFromEventV1(tail[len(ev)-1])
				if e != nil || !ok || again != observed {
					t.Fatal("caller mutation altered persisted receipt")
				}
			}
		})
	}
	// Marked historical nil lane stays readable too; it gains no new fact.
	f := newRetainedTerminalFixtureB210(t, "manual", "src/a.txt")
	f.result.RetainedPatchDispositionV1 = nil
	if e := f.loop.appendRetainedPatchTerminalV1(t.Context(), &f.p, f.draft, f.loop.resultPayload("apply_patch", f.result), f.result); e != nil {
		t.Fatal(e)
	}
	ev := f.events(t)
	if _, ok, e := domain.RetainedPatchDispositionFromEventV1(ev[len(ev)-1]); ok || e != nil {
		t.Fatal("legacy absence promoted", ok, e)
	}
}

func TestRetainedPatchB210bMalformedAndAckLoss(t *testing.T) {
	for _, kind := range []string{"unmarked", "wrong route", "wrong ask", "wrong operation", "wrong proof shape", "wrong business result", "wrong tool", "failed terminal", "truncated", "unsupplied outer metadata", "redaction mismatch", "before", "after", "wrong-ack", "false-ack", "readback-fail"} {
		t.Run(kind, func(t *testing.T) {
			mode, path := "manual", "src/a.txt"
			if kind == "unmarked" {
				mode = "unmarked"
			}
			if kind == "redaction mismatch" {
				path = "src/sk-SYNTHETICONLYabcdef123456.txt"
			}
			f := newRetainedTerminalFixtureB210(t, mode, path)
			orig := f.events(t)
			var sink int
			f.loop.OnEvent = func(domain.Event) { sink++ }
			p := f.loop.resultPayload("apply_patch", f.result)
			switch kind {
			case "wrong route":
				f.receipt.RouteDigest = "sha256:" + strings.Repeat("5", 64)
			case "wrong ask":
				f.receipt.AskEventHash = "sha256:" + strings.Repeat("5", 64)
			case "wrong operation":
				f.receipt.OperationID = "op_other"
			case "wrong proof shape":
				f.receipt.Disposition = "removed"
			case "wrong business result":
				p.Result = contract.ToolSuccess(map[string]string{"path": "src/a.txt"}, "foreign", 1, f.result.SHA256, false)
			case "wrong tool":
				p.ToolName = "read_file"
			case "failed terminal":
				f.draft.Type = domain.EventOperationFailed
			case "truncated":
				f.result.Truncated = true
			case "unsupplied outer metadata":
				p.RetainedPatchDispositionV1 = &f.receipt
				f.result.RetainedPatchDispositionV1 = nil
			case "before", "after", "wrong-ack", "false-ack", "readback-fail":
				f.j.fault = kind
			}
			e := f.loop.appendRetainedPatchTerminalV1(t.Context(), &f.p, f.draft, p, f.result)
			var hold *ports.WaitingReconcileError
			if !errors.As(e, &hold) || hold.RunID != f.draft.RunID || hold.OperationID != *f.draft.OperationID || sink != 0 || f.p.PendingOperation == nil {
				t.Fatalf("wrong retained hold %v", e)
			}
			ev := f.events(t)
			if kind == "before" || kind == "after" || kind == "wrong-ack" || kind == "false-ack" || kind == "readback-fail" {
				if f.j.terminalAppends != 1 {
					t.Fatal("native CAS retried", f.j.terminalAppends)
				}
			} else if f.j.terminalAppends != 0 {
				t.Fatal("invalid receipt entered Journal CAS")
			}
			if kind == "after" || kind == "wrong-ack" || kind == "readback-fail" {
				if len(ev) != len(orig)+1 || ev[len(orig)].Type != domain.EventOperationSucceeded || !reflect.DeepEqual(ev[:len(orig)], orig) {
					t.Fatal("actual durable unknown terminal lost")
				}
				r, ok, e := domain.RetainedPatchDispositionFromEventV1(ev[len(orig)])
				if e != nil || !ok || r != f.receipt {
					t.Fatal("unknown accepted terminal wrong receipt", e)
				}
			} else if !reflect.DeepEqual(ev, orig) {
				t.Fatal("rejected receipt changed original chain")
			}
		})
	}
}
