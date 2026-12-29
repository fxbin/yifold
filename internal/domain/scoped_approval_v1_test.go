package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func scopedApprovalDigestFixtureV1(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func scopedApprovalRawDigestFixtureV1(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}
func scopedApprovalChainFixtureV1(t *testing.T) (*eventChain, Event, map[string]any) {
	t.Helper()
	c := &eventChain{runID: "run_b117"}
	c.add(t, EventDraft{Type: EventRunCreated, OccurredAt: b117Start, Payload: b117JSON(t, map[string]string{"task": "fixed synthetic", "workspace": ".", "config_fingerprint": b117Digest("a"), "session_id": "session_a"})})
	c.add(t, EventDraft{Type: EventRunStarted, OccurredAt: b117Start.Add(time.Second)})
	turn, op := TurnID("turn_scoped"), OperationID("op_scoped")
	at := b117Start.Add(time.Minute)
	c.add(t, EventDraft{Type: EventTurnOpened, TurnID: &turn, OccurredAt: at.Add(-4 * time.Second), Payload: json.RawMessage(`{"turn":1}`)})
	args := json.RawMessage(`{"path":"src/a.txt","mode":"create","expected_sha256":"absent","content":"x"}`)
	c.add(t, EventDraft{Type: EventToolCallProposed, TurnID: &turn, OperationID: &op, OccurredAt: at.Add(-2 * time.Second), Payload: b117JSON(t, map[string]any{"call_id": "patch", "tool_name": "apply_patch", "arguments": args})})
	fp := scopedApprovalDigestFixtureV1("b")
	c.add(t, EventDraft{Type: EventPolicyDecided, TurnID: &turn, OperationID: &op, OccurredAt: at.Add(-time.Second), Payload: b117JSON(t, map[string]string{"effect": "ask", "rule": "workspace_write", "fingerprint": fp})})
	ask := c.add(t, EventDraft{Type: EventApprovalRequested, TurnID: &turn, OperationID: &op, OccurredAt: at, Payload: b117JSON(t, map[string]string{"fingerprint": fp, "summary": "fixture approval"})})
	// Literal wire fixture so the old code can compile and expose the genuine
	// missing durable intent before introducing any new type or event constant.
	payload := map[string]any{"authorization_source": "scoped-user-grant", "grant_digest": scopedApprovalDigestFixtureV1("1"), "review_digest": scopedApprovalDigestFixtureV1("2"), "owner_scope_digest": scopedApprovalDigestFixtureV1("3"), "consent_proof_digest": scopedApprovalDigestFixtureV1("4"), "execution_binding_digest": scopedApprovalDigestFixtureV1("7"), "scope_kind": "goal", "scope_id": "goal_a", "scope_revision": 1, "scope_anchor_digest": scopedApprovalDigestFixtureV1("5"), "task_id": "task_a", "task_revision": 1, "session_id": "session_a", "role": "worker", "tool_manifest_digest": scopedApprovalDigestFixtureV1("6"), "config_fingerprint": scopedApprovalDigestFixtureV1("a"), "ask_sequence": ask.Seq, "ask_event_hash": "sha256:" + ask.EventHash, "fingerprint": fp, "arguments_digest": scopedApprovalRawDigestFixtureV1(args), "arguments_bytes": len(args), "tool": "apply_patch", "patch_path": "src/a.txt", "patch_before": "absent", "patch_after": scopedApprovalRawDigestFixtureV1([]byte("x")), "patch_bytes": 1, "grant_expires_at": at.Add(time.Hour)}
	return c, ask, payload
}
func TestScopedApprovalIntentPersistsB170(t *testing.T) {
	c, ask, p := scopedApprovalChainFixtureV1(t)
	intent := EventDraft{RunID: c.runID, WorkspaceHash: ask.WorkspaceHash, Type: EventType("scoped_approval_attempted_v1"), TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: ask.OccurredAt.Add(time.Second), Payload: b117JSON(t, p)}
	e, err := NewEvent(intent, ask.Seq+1, ask.EventHash)
	if err != nil {
		t.Fatalf("durable scoped attempt missing: %v", err)
	}
	if _, err = Replay(append(c.events, e)); err != nil {
		t.Fatalf("durable scoped attempt not replayable: %v", err)
	}
}

func scopedApprovalIntentFixtureV1(t *testing.T) (*eventChain, Event, Event, ScopedApprovalAttemptedPayloadV1) {
	t.Helper()
	c, ask, p := scopedApprovalChainFixtureV1(t)
	var attempt ScopedApprovalAttemptedPayloadV1
	if e := json.Unmarshal(b117JSON(t, p), &attempt); e != nil {
		t.Fatal(e)
	}
	ev := c.add(t, EventDraft{Type: EventScopedApprovalAttemptedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: ask.OccurredAt.Add(time.Second), Payload: b117JSON(t, attempt)})
	return c, ask, ev, attempt
}
func scopedApprovalGrantFixtureV1(a ScopedApprovalAttemptedPayloadV1, intent Event) ScopedApprovalGrantedPayloadV1 {
	return ScopedApprovalGrantedPayloadV1{AuthorizationSource: ScopedApprovalSourceV1, GrantDigest: a.GrantDigest, ReviewDigest: a.ReviewDigest, AskSequence: a.AskSequence, AskEventHash: a.AskEventHash, AttemptSequence: intent.Seq, AttemptEventHash: "sha256:" + intent.EventHash, Fingerprint: a.Fingerprint, LedgerConsumeSequence: 1, LedgerConsumeEventHash: scopedApprovalDigestFixtureV1("8"), SourceProofDigest: scopedApprovalDigestFixtureV1("9"), GrantExpiresAt: a.GrantExpiresAt}
}
func TestScopedApprovalB170ExactTransitionsAndZeroWait(t *testing.T) {
	c, ask, intent, a := scopedApprovalIntentFixtureV1(t)
	p := c.replay(t)
	if id, ok := p.UnresolvedScopedApprovalV1(); !ok || id != *ask.OperationID || p.PendingApproval == nil {
		t.Fatal("attempt not held")
	}
	g := scopedApprovalGrantFixtureV1(a, intent)
	at := intent.OccurredAt.Add(time.Second)
	c.add(t, EventDraft{Type: EventApprovalGrantedScopedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: at, Payload: b117JSON(t, g)})
	p = c.replay(t)
	if _, ok := p.UnresolvedScopedApprovalV1(); !ok || p.PendingApproval != nil {
		t.Fatal("receipt not held")
	}
	c.add(t, EventDraft{Type: EventPolicyDecided, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: at, Payload: b117JSON(t, map[string]string{"effect": "allow", "rule": ScopedApprovalRuleV1, "fingerprint": a.Fingerprint})})
	p = c.replay(t)
	if _, ok := p.UnresolvedScopedApprovalV1(); !ok {
		t.Fatal("allow not held")
	}
	c.add(t, EventDraft{Type: EventOperationStarted, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: at, Payload: b117JSON(t, map[string]string{"tool_name": "apply_patch", "side_effect_class": "workspace", "planned_path": a.PatchPath, "planned_before": a.PatchBefore, "planned_after": a.PatchAfter})})
	p = c.replay(t)
	if _, ok := p.UnresolvedScopedApprovalV1(); ok || p.PendingOperation == nil {
		t.Fatal("started not reconciliable")
	}
	c.add(t, EventDraft{Type: EventOperationSucceeded, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: at, Payload: json.RawMessage(`{"tool_name":"apply_patch","result":{"ok":true}}`)})
	c.add(t, EventDraft{Type: EventToolResultAppended, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: at, Payload: json.RawMessage(`{"ok":true}`)})
	c.add(t, EventDraft{Type: EventTurnClosed, TurnID: ask.TurnID, OccurredAt: at, Payload: json.RawMessage(`{"outcome":"continue"}`)})
	deadline, credit, e := ApprovalWaitDeadlineV1(c.events, a.ConfigFingerprint, 10*time.Minute, 90*time.Minute, at.Add(time.Second), nil)
	if e != nil || credit != nil || !deadline.Equal(b117Start.Add(10*time.Minute)) {
		t.Fatal("scoped automation got manual wait credit", deadline, credit, e)
	}
}
func TestScopedApprovalB170NoGenericFallback(t *testing.T) {
	for name, next := range map[string]func(Event, ScopedApprovalAttemptedPayloadV1) EventDraft{"ordinary grant": func(a Event, p ScopedApprovalAttemptedPayloadV1) EventDraft {
		return EventDraft{Type: EventApprovalGranted, Payload: json.RawMessage(`{"fingerprint":"` + p.Fingerprint + `","actor":"user"}`)}
	}, "ordinary deny": func(a Event, p ScopedApprovalAttemptedPayloadV1) EventDraft {
		return EventDraft{Type: EventApprovalDenied, Payload: json.RawMessage(`{"fingerprint":"` + p.Fingerprint + `"}`)}
	}, "ordinary allow": func(a Event, p ScopedApprovalAttemptedPayloadV1) EventDraft {
		return EventDraft{Type: EventPolicyDecided, Payload: json.RawMessage(`{"effect":"allow","fingerprint":"` + p.Fingerprint + `"}`)}
	}, "wrong attempt hash": func(a Event, p ScopedApprovalAttemptedPayloadV1) EventDraft {
		g := scopedApprovalGrantFixtureV1(p, a)
		g.AttemptEventHash = scopedApprovalDigestFixtureV1("b")
		raw, _ := json.Marshal(g)
		return EventDraft{Type: EventApprovalGrantedScopedV1, Payload: raw}
	}, "wrong ledger identity": func(a Event, p ScopedApprovalAttemptedPayloadV1) EventDraft {
		g := scopedApprovalGrantFixtureV1(p, a)
		g.LedgerConsumeSequence = 0
		raw, _ := json.Marshal(g)
		return EventDraft{Type: EventApprovalGrantedScopedV1, Payload: raw}
	}} {
		t.Run(name, func(t *testing.T) {
			c, ask, intent, a := scopedApprovalIntentFixtureV1(t)
			d := next(intent, a)
			d.TurnID = ask.TurnID
			d.OperationID = ask.OperationID
			d.OccurredAt = intent.OccurredAt.Add(time.Second)
			c.add(t, d)
			if _, e := Replay(c.events); e == nil {
				t.Fatal("unresolved scoped downgraded")
			}
		})
	}
}

func TestScopedApprovalB170DuplicateAndExpired(t *testing.T) {
	c, ask, p := scopedApprovalChainFixtureV1(t)
	raw := b117JSON(t, p)
	raw = append(append([]byte(nil), raw[:len(raw)-1]...), []byte(`,"fingerprint":"`+scopedApprovalDigestFixtureV1("b")+`"}`)...)
	if _, e := NewEvent(EventDraft{RunID: ask.RunID, WorkspaceHash: ask.WorkspaceHash, Type: EventScopedApprovalAttemptedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: ask.OccurredAt, Payload: raw}, ask.Seq+1, ask.EventHash); e == nil {
		t.Fatal("duplicate attempt field accepted")
	}
	_ = c
	c, ask, intent, a := scopedApprovalIntentFixtureV1(t)
	g := scopedApprovalGrantFixtureV1(a, intent)
	c.add(t, EventDraft{Type: EventApprovalGrantedScopedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: a.GrantExpiresAt, Payload: b117JSON(t, g)})
	if _, e := Replay(c.events); e == nil {
		t.Fatal("grant after expiry accepted")
	}
	c, ask, intent, a = scopedApprovalIntentFixtureV1(t)
	g = scopedApprovalGrantFixtureV1(a, intent)
	c.add(t, EventDraft{Type: EventApprovalGrantedScopedV1, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: intent.OccurredAt.Add(-time.Nanosecond), Payload: b117JSON(t, g)})
	if _, e := Replay(c.events); e == nil {
		t.Fatal("grant clock rollback accepted")
	}
}
