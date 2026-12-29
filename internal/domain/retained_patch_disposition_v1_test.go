package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Literal native-shaped fixture makes the absent old event field a real RED,
// before the new contract or reducer exists. No actual file or model run.
func retainedPatchFixtureB208(t *testing.T, scoped bool) (*nativeModeChainB195, EventDraft, map[string]any) {
	t.Helper()
	mode, execution := GoalDAGPermissionReviewV1, GoalDAGPermissionManualV1
	if scoped {
		mode, execution = GoalDAGPermissionSmartV1, GoalDAGPermissionPatchV1
	}
	c := nativeModeFixtureB195(t, mode, execution)
	c.create()
	admission := c.admission()
	c.start(admission)
	d := nativeModeDigestB195
	turn, op := TurnID("turn_b208"), OperationID("op_b208")
	path, before, after, fp := "src/a.txt", d("a"), d("b"), d("9")
	args := json.RawMessage(`{"path":"src/a.txt","mode":"update","expected_sha256":"` + before + `","replacements":[{"old":"x","new":"y"}]}`)
	c.add(EventDraft{Type: EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)})
	proposal := c.add(EventDraft{Type: EventToolCallProposed, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, map[string]any{"call_id": "patch", "tool_name": "apply_patch", "arguments": args})})
	c.add(EventDraft{Type: EventPolicyDecided, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, map[string]string{"effect": "ask", "rule": "workspace_write", "fingerprint": fp})})
	ask := c.add(EventDraft{Type: EventApprovalRequested, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, map[string]string{"fingerprint": fp, "summary": "synthetic update"})})
	var approval Event
	source := "manual-approved-once"
	binding := d("7")
	var grantDigest, ledgerHash string
	var ledgerSeq uint64
	proposalDigest := scopedApprovalProposalFromEventV1(proposal).Digest
	executionDigest := proposalDigest
	if !scoped {
		var payload struct {
			Args json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(proposal.Payload, &payload) != nil {
			t.Fatal("proposal")
		}
		norm, e := normalizeContainedMCPObject(payload.Args)
		if e != nil {
			t.Fatal(e)
		}
		executionDigest = scopedApprovalRawDigestFixtureV1(norm)
	}
	if scoped {
		source = ScopedApprovalSourceV1
		g := admission.ScopedGrant
		grantDigest = g.GrantDigest
		ledgerHash = d("8")
		ledgerSeq = 1
		a := ScopedApprovalAttemptedPayloadV1{AuthorizationSource: ScopedApprovalSourceV1, GrantDigest: g.GrantDigest, ReviewDigest: g.ReviewDigest, OwnerScopeDigest: g.OwnerScopeDigest, ConsentProofDigest: g.ConsentProofDigest, ExecutionBindingDigest: binding, ScopeKind: "goal", ScopeID: c.route.GoalID, ScopeRevision: c.route.GoalRevision, ScopeAnchorDigest: g.ScopeAnchorDigest, TaskID: c.route.TaskID, TaskRevision: c.route.TaskRevision, SessionID: c.route.SessionID, Role: "worker", ToolManifestDigest: c.route.ToolManifestDigest, ConfigFingerprint: c.route.ConfigFingerprint, AskSequence: ask.Seq, AskEventHash: "sha256:" + ask.EventHash, Fingerprint: fp, ArgumentsDigest: proposalDigest, ArgumentsBytes: scopedApprovalProposalFromEventV1(proposal).Bytes, Tool: "apply_patch", PatchPath: path, PatchBefore: before, PatchAfter: after, PatchBytes: 2, GrantExpiresAt: g.ExpiresAt}
		intent := c.add(EventDraft{Type: EventScopedApprovalAttemptedV1, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, a)})
		g2 := scopedApprovalGrantFixtureV1(a, intent)
		g2.LedgerConsumeSequence = ledgerSeq
		g2.LedgerConsumeEventHash = ledgerHash
		approval = c.add(EventDraft{Type: EventApprovalGrantedScopedV1, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, g2)})
		c.add(EventDraft{Type: EventPolicyDecided, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, map[string]string{"effect": "allow", "rule": ScopedApprovalRuleV1, "fingerprint": fp})})
	} else {
		approval = c.add(EventDraft{Type: EventApprovalGranted, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, map[string]string{"fingerprint": fp, "actor": "user"})})
		c.add(EventDraft{Type: EventRunResumed, Payload: b117JSON(t, map[string]any{"invocation": "b208", "from_seq": ask.Seq, "workspace_observation": d("c")})})
		c.add(EventDraft{Type: EventPolicyDecided, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, map[string]string{"effect": "allow", "rule": "approved_once", "fingerprint": fp})})
	}
	start := c.add(EventDraft{Type: EventOperationStarted, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, map[string]any{"tool_name": "apply_patch", "side_effect_class": "workspace", "planned_path": path, "planned_before": before, "planned_after": after, "planned_before_ref": map[string]any{"sha256": before, "bytes": 1, "media_type": "application/octet-stream"}})})
	rd, _ := c.route.Digest()
	ad, _ := admission.Digest()
	object := func(id, sha string) map[string]any {
		return map[string]any{"identity_digest": id, "sha256": sha, "bytes": 1, "mode": 384, "owner_uid": 501, "group_gid": 20, "metadata_digest": d("6")}
	}
	meta := map[string]any{"version": 1, "disposition": "retained_unresolved", "workspace_hash": c.route.WorkspaceHash, "config_fingerprint": c.route.ConfigFingerprint, "route_digest": rd, "admission_digest": ad, "run_id": c.route.WorkerRunID, "turn_id": turn, "operation_id": op, "ask_sequence": ask.Seq, "ask_event_hash": "sha256:" + ask.EventHash, "approval_sequence": approval.Seq, "approval_event_hash": "sha256:" + approval.EventHash, "authorization_source": source, "started_sequence": start.Seq, "started_event_hash": "sha256:" + start.EventHash, "operation_fingerprint": fp, "proposal_arguments_digest": proposalDigest, "execution_arguments_digest": executionDigest, "physical_binding_digest": binding, "physical_root_digest": d("1"), "parent_identity_digest": d("2"), "subject_before_digest": d("c"), "subject_after_digest": d("d"), "patch_path": path, "patch_mode": "update", "retained_name": ".yifold-scoped-patch-" + strings.Repeat("a", 32), "before": object(d("3"), before), "after": object(d("4"), after), "published_at": start.OccurredAt.Add(time.Millisecond)}
	if scoped {
		meta["scoped_grant_digest"] = grantDigest
		meta["ledger_consume_sequence"] = ledgerSeq
		meta["ledger_consume_event_hash"] = ledgerHash
	}
	payload := map[string]any{"tool_name": "apply_patch", "result": map[string]any{"ok": true, "code": "ok", "sha256": after, "bytes": 1, "truncated": false, "data": map[string]string{"path": path, "before_hash": before, "after_hash": after}}, "retained_patch_disposition_v1": meta}
	draft := EventDraft{Type: EventOperationSucceeded, TurnID: &turn, OperationID: &op, Payload: b117JSON(t, payload)}
	if _, e := Replay(c.events); e != nil {
		t.Fatal("invalid original fixture", e)
	}
	return c, draft, payload
}
func TestRetainedPatchDispositionB208NativeWire(t *testing.T) {
	for _, scoped := range []bool{false, true} {
		name := "manual"
		if scoped {
			name = "scoped"
		}
		t.Run(name, func(t *testing.T) {
			c, d, p := retainedPatchFixtureB208(t, scoped)
			legacy := map[string]any{"tool_name": p["tool_name"], "result": p["result"]}
			old := d
			old.Payload = b117JSON(t, legacy)
			ev, e := c.make(old)
			if e != nil {
				t.Fatal("historical terminal not readable", e)
			}
			if _, e = Replay(append(append([]Event(nil), c.events...), ev)); e != nil {
				t.Fatal(e)
			}
			ev, e = c.make(d)
			if e != nil {
				t.Fatalf("durable native retained disposition unavailable: %v", e)
			}
			if _, e = Replay(append(append([]Event(nil), c.events...), ev)); e != nil {
				t.Fatalf("exact retained disposition not replayable: %v", e)
			}
		})
	}
}

func TestRetainedPatchDispositionB208RejectSpoof(t *testing.T) {
	for _, scoped := range []bool{false, true} {
		name := "manual"
		if scoped {
			name = "scoped"
		}
		t.Run(name, func(t *testing.T) {
			c, d, p := retainedPatchFixtureB208(t, scoped)
			meta := p["retained_patch_disposition_v1"].(map[string]any)
			old := d
			old.Payload = b117JSON(t, map[string]any{"tool_name": p["tool_name"], "result": p["result"]})
			legacy, e := c.make(old)
			if e != nil {
				t.Fatal(e)
			}
			if _, ok, e := RetainedPatchDispositionFromEventV1(legacy); ok || e != nil {
				t.Fatal("legacy absence promoted", ok, e)
			}
			valid, e := c.make(d)
			if e != nil {
				t.Fatal(e)
			}
			r, ok, e := RetainedPatchDispositionFromEventV1(valid)
			if e != nil || !ok || r.Disposition != RetainedPatchUnresolvedV1 {
				t.Fatal("retained observation missing", ok, e)
			}
			reject := func(d EventDraft) {
				t.Helper()
				ev, e := c.make(d)
				if e == nil {
					_, e = Replay(append(append([]Event(nil), c.events...), ev))
				}
				if e == nil {
					t.Fatal("malformed/foreign retained disposition accepted")
				}
			}
			for _, key := range []string{"workspace_hash", "config_fingerprint", "route_digest", "admission_digest", "ask_event_hash", "approval_event_hash", "started_event_hash", "operation_fingerprint", "proposal_arguments_digest", "execution_arguments_digest"} {
				t.Run(key, func(t *testing.T) {
					orig := meta[key]
					meta[key] = nativeModeDigestB195("5")
					defer func() { meta[key] = orig }()
					x := d
					x.Payload = b117JSON(t, p)
					reject(x)
				})
			}
			if scoped {
				for _, key := range []string{"scoped_grant_digest", "ledger_consume_event_hash", "physical_binding_digest"} {
					t.Run(key, func(t *testing.T) {
						orig := meta[key]
						meta[key] = nativeModeDigestB195("5")
						defer func() { meta[key] = orig }()
						x := d
						x.Payload = b117JSON(t, p)
						reject(x)
					})
				}
			}
			for key, bad := range map[string]any{"version": 2, "disposition": "removed", "patch_path": "../foreign", "patch_mode": "create", "retained_name": "../.yifold-scoped-patch-" + strings.Repeat("a", 32), "authorization_source": "automatic", "run_id": "run_foreign", "turn_id": "turn_foreign", "operation_id": "op_foreign", "started_sequence": 2, "published_at": time.Unix(1, 0).UTC()} {
				t.Run(key, func(t *testing.T) {
					orig := meta[key]
					meta[key] = bad
					defer func() { meta[key] = orig }()
					x := d
					x.Payload = b117JSON(t, p)
					reject(x)
				})
			}
			for _, key := range []string{"identity_digest", "sha256", "mode", "owner_uid", "group_gid", "metadata_digest", "bytes"} {
				t.Run("after_"+key, func(t *testing.T) {
					after := meta["after"].(map[string]any)
					orig := after[key]
					before := meta["before"].(map[string]any)
					if key == "identity_digest" || key == "sha256" {
						after[key] = before[key]
					} else if key == "metadata_digest" {
						after[key] = nativeModeDigestB195("5")
					} else {
						after[key] = 999999999
					}
					defer func() { after[key] = orig }()
					x := d
					x.Payload = b117JSON(t, p)
					reject(x)
				})
			}
			for _, raw := range []string{strings.Replace(string(d.Payload), `"version":1`, `"version":1,"version":1`, 1), strings.Replace(string(d.Payload), `"retained_patch_disposition_v1":`, `"retained_patch_disposition_v1":null,"retained_patch_disposition_v1":`, 1), strings.Replace(string(d.Payload), `"retained_patch_disposition_v1"`, `"RetainedPatchDispositionV1"`, 1)} {
				x := d
				x.Payload = json.RawMessage(raw)
				reject(x)
			}
			t.Run("null", func(t *testing.T) {
				p["retained_patch_disposition_v1"] = nil
				defer func() { p["retained_patch_disposition_v1"] = meta }()
				x := d
				x.Payload = b117JSON(t, p)
				reject(x)
			})
			t.Run("foreign_result", func(t *testing.T) {
				result := p["result"].(map[string]any)
				orig := result["sha256"]
				result["sha256"] = nativeModeDigestB195("5")
				defer func() { result["sha256"] = orig }()
				x := d
				x.Payload = b117JSON(t, p)
				reject(x)
			})
			t.Run("rehash", func(t *testing.T) {
				orig := meta["ask_event_hash"]
				meta["ask_event_hash"] = nativeModeDigestB195("5")
				defer func() { meta["ask_event_hash"] = orig }()
				x := d
				x.Payload = b117JSON(t, p)
				ev, e := c.make(x)
				if e != nil {
					t.Fatal("shape-valid tamper should start event", e)
				}
				events := append(append([]Event(nil), c.events...), ev)
				if e = VerifyChain(events); e != nil {
					t.Fatal("actual rehashed chain invalid", e)
				}
				if _, e = Replay(events); e == nil {
					t.Fatal("rehash spoof replayed")
				}
			})
		})
	}
}

func TestRetainedPatchDispositionB208UnmarkedHistorical(t *testing.T) {
	c, d, p := retainedPatchFixtureB208(t, false)
	events := append([]Event(nil), c.events...)
	prev := GenesisHash
	for i := range events {
		ev := &events[i]
		if ev.Type == EventRunCreated || ev.Type == EventRunStarted {
			var body map[string]json.RawMessage
			if e := json.Unmarshal(ev.Payload, &body); e != nil {
				t.Fatal(e)
			}
			delete(body, GoalDAGPermissionRouteFieldV1)
			delete(body, GoalDAGPermissionAdmissionFieldV1)
			var e error
			ev.Payload, e = normalizePayload(ev.Type, b117JSON(t, body))
			if e != nil {
				t.Fatal(e)
			}
		}
		ev.PrevHash = prev
		var e error
		ev.EventHash, e = ComputeEventHash(*ev)
		if e != nil {
			t.Fatal(e)
		}
		prev = ev.EventHash
	}
	c.events = events
	old := d
	old.Payload = b117JSON(t, map[string]any{"tool_name": p["tool_name"], "result": p["result"]})
	ev, e := c.make(old)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Replay(append(append([]Event(nil), events...), ev)); e != nil {
		t.Fatal("unmarked historical terminal no longer readable", e)
	}
	if _, ok, e := RetainedPatchDispositionFromEventV1(ev); ok || e != nil {
		t.Fatal("unmarked absence promoted", ok, e)
	}
	meta := p["retained_patch_disposition_v1"].(map[string]any)
	for _, ev := range events {
		switch ev.Type {
		case EventApprovalRequested:
			meta["ask_event_hash"] = "sha256:" + ev.EventHash
		case EventApprovalGranted:
			meta["approval_event_hash"] = "sha256:" + ev.EventHash
		case EventOperationStarted:
			meta["started_event_hash"] = "sha256:" + ev.EventHash
		}
	}
	d.Payload = b117JSON(t, p)
	ev, e = c.make(d)
	if e != nil {
		t.Fatal("shape-valid unmarked spoof no longer reaches chain", e)
	}
	forged := append(append([]Event(nil), events...), ev)
	if e = VerifyChain(forged); e != nil {
		t.Fatal("shape-valid unmarked chain not verified", e)
	}
	if _, e = Replay(forged); e == nil {
		t.Fatal("unmarked history promoted to new retained proof")
	}
}
