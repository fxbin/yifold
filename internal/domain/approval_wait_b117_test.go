package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// 此回归在旧 schema 实测拒绝新字段，不能持久化审批等待额度。
func TestB117ApprovalWaitGrantPayloadCompatibility(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	turn, op := TurnID("turn_b117"), OperationID("op_b117")
	payload := json.RawMessage(`{"fingerprint":"sha256:` + strings.Repeat("a", 64) + `","approval_wait_credit_v1":{"ask_sequence":5,"ask_event_hash":"` + strings.Repeat("b", 64) + `","cutoff_at":"2026-12-29T10:00:00Z"}}`)
	grant, err := NewEvent(EventDraft{RunID: "run_b117", WorkspaceHash: "workspace", Type: EventApprovalGranted, TurnID: &turn, OperationID: &op, OccurredAt: t0, Payload: payload}, 6, strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err = validatePayload(EventApprovalGranted, grant.Payload); err != nil {
		t.Fatal(err)
	}
	legacy, err := NewEvent(EventDraft{RunID: "run_b117", WorkspaceHash: "workspace", Type: EventApprovalGranted, TurnID: &turn, OperationID: &op, OccurredAt: t0, Payload: json.RawMessage(`{"fingerprint":"sha256:` + strings.Repeat("a", 64) + `"}`)}, 6, strings.Repeat("b", 64))
	if err != nil || strings.Contains(string(legacy.Payload), "approval_wait_credit_v1") {
		t.Fatal("legacy grant changed", err)
	}
}

const b117ActiveLimit = 10 * time.Minute
const b117WaitLimit = 90 * time.Minute

var b117Start = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

func b117Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func b117JSON(t *testing.T, input any) json.RawMessage {
	t.Helper()
	raw, e := json.Marshal(input)
	if e != nil {
		t.Fatal(e)
	}
	return raw
}
func b117Chain(t *testing.T) *eventChain {
	t.Helper()
	c := &eventChain{runID: "run_b117"}
	c.add(t, EventDraft{Type: EventRunCreated, OccurredAt: b117Start, Payload: b117JSON(t, map[string]string{"task": "fixed synthetic", "workspace": ".", "config_fingerprint": b117Digest("a")})})
	c.add(t, EventDraft{Type: EventRunStarted, OccurredAt: b117Start.Add(time.Second)})
	return c
}

func b117Ask(t *testing.T, c *eventChain, askAt time.Time, turn TurnID, op OperationID, program bool, modelComplete bool) (Event, ApprovalWaitDecisionV1) {
	t.Helper()
	c.add(t, EventDraft{Type: EventTurnOpened, TurnID: &turn, OccurredAt: askAt.Add(-4 * time.Second), Payload: json.RawMessage(`{"turn":1}`)})
	if !program {
		attempt := AttemptID("attempt_" + string(op))
		c.add(t, EventDraft{Type: EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, OccurredAt: askAt.Add(-3 * time.Second), Payload: json.RawMessage(`{"provider":"offline","model":"fixture"}`)})
		if modelComplete {
			c.add(t, EventDraft{Type: EventModelResponseFinished, TurnID: &turn, AttemptID: &attempt, OccurredAt: askAt.Add(-2 * time.Second), Payload: json.RawMessage(`{"text":"fixture proposal"}`)})
		}
		c.add(t, EventDraft{Type: EventToolCallProposed, TurnID: &turn, OperationID: &op, OccurredAt: askAt.Add(-2 * time.Second), Payload: json.RawMessage(`{"call_id":"patch","tool_name":"apply_patch","arguments":{}}`)})
	} else {
		c.add(t, EventDraft{Type: EventVerificationStarted, TurnID: &turn, OccurredAt: askAt.Add(-3 * time.Second), Payload: json.RawMessage(`{"verification_id":"fixed"}`)})
		c.add(t, EventDraft{Type: EventVerificationCommandProposed, TurnID: &turn, OperationID: &op, OccurredAt: askAt.Add(-2 * time.Second), Payload: json.RawMessage(`{"verification_id":"fixed","command_index":0,"arguments":{"argv":["/usr/bin/true"]}}`)})
	}
	fp := b117Digest("b")
	c.add(t, EventDraft{Type: EventPolicyDecided, TurnID: &turn, OperationID: &op, OccurredAt: askAt.Add(-time.Second), Payload: b117JSON(t, map[string]string{"effect": "ask", "fingerprint": fp})})
	ask := c.add(t, EventDraft{Type: EventApprovalRequested, TurnID: &turn, OperationID: &op, OccurredAt: askAt, Payload: b117JSON(t, map[string]string{"fingerprint": fp, "summary": "exact fixture approval"})})
	return ask, ApprovalWaitDecisionV1{RunID: c.runID, OperationID: op, Fingerprint: fp}
}

func b117Grant(t *testing.T, c *eventChain, ask Event, dec ApprovalWaitDecisionV1, at time.Time, receipt *ApprovalWaitGrantV1) {
	t.Helper()
	payload := struct {
		Fingerprint string               `json:"fingerprint"`
		Credit      *ApprovalWaitGrantV1 `json:"approval_wait_credit_v1,omitempty"`
	}{dec.Fingerprint, receipt}
	c.add(t, EventDraft{Type: EventApprovalGranted, TurnID: ask.TurnID, OperationID: &dec.OperationID, OccurredAt: at, Payload: b117JSON(t, payload)})
}

func b117CompletePatch(t *testing.T, c *eventChain, ask Event, dec ApprovalWaitDecisionV1, at time.Time) {
	t.Helper()
	c.add(t, EventDraft{Type: EventPolicyDecided, TurnID: ask.TurnID, OperationID: &dec.OperationID, OccurredAt: at, Payload: b117JSON(t, map[string]string{"effect": "allow", "fingerprint": dec.Fingerprint})})
	c.add(t, EventDraft{Type: EventOperationStarted, TurnID: ask.TurnID, OperationID: &dec.OperationID, OccurredAt: at, Payload: json.RawMessage(`{"tool_name":"apply_patch","side_effect_class":"workspace"}`)})
	c.add(t, EventDraft{Type: EventOperationSucceeded, TurnID: ask.TurnID, OperationID: &dec.OperationID, OccurredAt: at, Payload: json.RawMessage(`{"tool_name":"apply_patch","result":{"ok":true}}`)})
	c.add(t, EventDraft{Type: EventToolResultAppended, TurnID: ask.TurnID, OperationID: &dec.OperationID, OccurredAt: at, Payload: json.RawMessage(`{"ok":true}`)})
	c.add(t, EventDraft{Type: EventTurnClosed, TurnID: ask.TurnID, OccurredAt: at, Payload: json.RawMessage(`{"outcome":"continue"}`)})
}

func b117Deadline(t *testing.T, c *eventChain, at time.Time, dec *ApprovalWaitDecisionV1) (time.Time, *ApprovalWaitGrantV1, error) {
	t.Helper()
	return ApprovalWaitDeadlineV1(c.events, b117Digest("a"), b117ActiveLimit, b117WaitLimit, at, dec)
}

func TestB117ApprovalWaitDeadlinePreservesActiveAndColdClock(t *testing.T) {
	for _, program := range []bool{false, true} {
		t.Run(fmt.Sprintf("program=%t", program), func(t *testing.T) {
			c := b117Chain(t)
			ask, dec := b117Ask(t, c, b117Start.Add(3*time.Minute), "turn_one", "op_one", program, true)
			cutoff := ask.OccurredAt.Add(80 * time.Minute)
			deadline, receipt, err := b117Deadline(t, c, cutoff, &dec)
			want := cutoff.Add(7 * time.Minute)
			if err != nil || !deadline.Equal(want) || receipt == nil || receipt.AskSequence != ask.Seq || receipt.AskEventHash != ask.EventHash || !receipt.CutoffAt.Equal(cutoff) {
				t.Fatal(deadline, receipt, err)
			}
			// 模拟授权记录晚于控制入口的活跃处理：冷续接绝不退回这两分钟。
			b117Grant(t, c, ask, dec, cutoff.Add(2*time.Minute), receipt)
			if _, e := Replay(c.events); e != nil {
				t.Fatal(e)
			}
			after, extra, e := b117Deadline(t, c, cutoff.Add(3*time.Minute), nil)
			if e != nil || extra != nil || !after.Equal(want) {
				t.Fatal(after, extra, e)
			}
			if _, _, e = b117Deadline(t, c, want, &dec); !errors.Is(e, ErrApprovalWaitInvalid) && !errors.Is(e, ErrApprovalWaitExpired) {
				t.Fatal("already granted approval credited again", e)
			}
			if _, _, e = b117Deadline(t, c, want, nil); !errors.Is(e, ErrApprovalWaitExpired) {
				t.Fatal("old active deadline not enforced", e)
			}
		})
	}
}

func TestB117ApprovalWaitCumulativeAndBoundary(t *testing.T) {
	c := b117Chain(t)
	ask, dec := b117Ask(t, c, b117Start.Add(3*time.Minute), "turn_one", "op_one", false, true)
	first := ask.OccurredAt.Add(80 * time.Minute)
	_, receipt, e := b117Deadline(t, c, first, &dec)
	if e != nil {
		t.Fatal(e)
	}
	b117Grant(t, c, ask, dec, first.Add(time.Minute), receipt)
	b117CompletePatch(t, c, ask, dec, first.Add(2*time.Minute))
	// 第二次 Ask 的累计有效耗时已经 6 分钟，仅剩 4 分钟。
	ask2, dec2 := b117Ask(t, c, first.Add(3*time.Minute), "turn_two", "op_two", false, true)
	second := ask2.OccurredAt.Add(10 * time.Minute)
	deadline, receipt, e := b117Deadline(t, c, second, &dec2)
	if e != nil || receipt == nil || !deadline.Equal(second.Add(4*time.Minute)) {
		t.Fatal(deadline, receipt, e)
	}
	if _, _, e = b117Deadline(t, c, second.Add(time.Nanosecond), &dec2); !errors.Is(e, ErrApprovalWaitExpired) {
		t.Fatal("cumulative cap exceeded", e)
	}
	b117Grant(t, c, ask2, dec2, second.Add(time.Minute), receipt)
	if got, extra, e := b117Deadline(t, c, second.Add(2*time.Minute), nil); e != nil || extra != nil || !got.Equal(deadline) {
		t.Fatal(got, extra, e)
	}
	if _, _, e = b117Deadline(t, c, b117Start.Add(100*time.Minute), nil); !errors.Is(e, ErrApprovalWaitExpired) {
		t.Fatal("hard cap", e)
	}
}

func TestB117ApprovalWaitRejectsInvalidOrExhaustedHistory(t *testing.T) {
	cases := []struct {
		name   string
		change func(*testing.T, *eventChain, Event, ApprovalWaitDecisionV1)
		at     time.Duration
		want   error
	}{
		{"missing durable credit", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			b117Grant(t, c, a, d, a.OccurredAt.Add(2*time.Minute), nil)
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
		{"cutoff after grant", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			b117Grant(t, c, a, d, a.OccurredAt.Add(time.Minute), &ApprovalWaitGrantV1{a.Seq, a.EventHash, a.OccurredAt.Add(2 * time.Minute)})
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
		{"cutoff before ask", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			b117Grant(t, c, a, d, a.OccurredAt.Add(time.Minute), &ApprovalWaitGrantV1{a.Seq, a.EventHash, a.OccurredAt.Add(-time.Second)})
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
		{"wrong request hash", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			b117Grant(t, c, a, d, a.OccurredAt.Add(time.Minute), &ApprovalWaitGrantV1{a.Seq, strings.Repeat("c", 64), a.OccurredAt})
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
		{"non-tail ask", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			c.add(t, EventDraft{Type: EventAssistantMessageAppended, TurnID: a.TurnID, OccurredAt: a.OccurredAt.Add(time.Second), Payload: json.RawMessage(`{"text":"unexpected active event"}`)})
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
		{"denial", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			c.add(t, EventDraft{Type: EventApprovalDenied, TurnID: a.TurnID, OperationID: a.OperationID, OccurredAt: a.OccurredAt.Add(time.Minute), Payload: b117JSON(t, map[string]string{"fingerprint": d.Fingerprint, "actor": "user"})})
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
		{"clock regression", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			b117Grant(t, c, a, d, a.OccurredAt.Add(-time.Second), nil)
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
		{"future event", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			b117Grant(t, c, a, d, a.OccurredAt.Add(4*time.Minute), &ApprovalWaitGrantV1{a.Seq, a.EventHash, a.OccurredAt.Add(time.Minute)})
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
		{"tampered chain", func(t *testing.T, c *eventChain, a Event, d ApprovalWaitDecisionV1) {
			c.events[len(c.events)-1].EventHash = strings.Repeat("f", 64)
		}, 5 * time.Minute, ErrApprovalWaitInvalid},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			c := b117Chain(t)
			ask, d := b117Ask(t, c, b117Start.Add(3*time.Minute), "turn_one", "op_one", false, true)
			tt.change(t, c, ask, d)
			if _, _, e := b117Deadline(t, c, b117Start.Add(tt.at), nil); !errors.Is(e, tt.want) {
				t.Fatalf("expected %v got %v", tt.want, e)
			}
		})
	}
	c := b117Chain(t)
	ask, dec := b117Ask(t, c, b117Start.Add(3*time.Minute), "turn_one", "op_one", false, true)
	now := ask.OccurredAt.Add(time.Minute)
	for _, d := range []*ApprovalWaitDecisionV1{nil, {RunID: "other", OperationID: dec.OperationID, Fingerprint: dec.Fingerprint}, {RunID: dec.RunID, OperationID: "other", Fingerprint: dec.Fingerprint}, {RunID: dec.RunID, OperationID: dec.OperationID, Fingerprint: b117Digest("c")}} {
		if _, _, e := b117Deadline(t, c, now, d); !errors.Is(e, ErrApprovalWaitInvalid) {
			t.Fatal("wrong approval accepted", e)
		}
	}
	if _, _, e := ApprovalWaitDeadlineV1(c.events, b117Digest("f"), b117ActiveLimit, b117WaitLimit, now, &dec); !errors.Is(e, ErrApprovalWaitInvalid) {
		t.Fatal("config drift accepted", e)
	}
	for _, p := range []struct{ active, wait time.Duration }{{0, time.Hour}, {time.Hour, 0}, {time.Hour, 25 * time.Hour}, {7 * 24 * time.Hour, time.Hour}, {time.Duration(math.MaxInt64), time.Hour}} {
		if _, _, e := ApprovalWaitDeadlineV1(c.events, b117Digest("a"), p.active, p.wait, now, &dec); !errors.Is(e, ErrApprovalWaitInvalid) {
			t.Fatal("invalid cap accepted", e)
		}
	}
	late := b117Chain(t)
	a, l := b117Ask(t, late, b117Start.Add(b117ActiveLimit), "turn_late", "op_late", false, true)
	if _, _, e := b117Deadline(t, late, a.OccurredAt.Add(time.Minute), &l); !errors.Is(e, ErrApprovalWaitExpired) {
		t.Fatal("previous active expiry was waived", e)
	}
	unfinished := b117Chain(t)
	a, l = b117Ask(t, unfinished, b117Start.Add(3*time.Minute), "turn_unknown", "op_unknown", false, false)
	if _, _, e := b117Deadline(t, unfinished, a.OccurredAt.Add(time.Minute), &l); !errors.Is(e, ErrApprovalWaitInvalid) {
		t.Fatal("unknown model operation credited", e)
	}
}

func TestB117ApprovalWaitGrantStrictNestedShape(t *testing.T) {
	good := `{"ask_sequence":1,"ask_event_hash":"` + strings.Repeat("b", 64) + `","cutoff_at":"2026-12-29T10:00:00Z"}`
	if _, e := decodeApprovalWaitGrantV1(json.RawMessage(good)); e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{"null", "{}", strings.Replace(good, `"ask_sequence":1`, `"ask_sequence":1,"ask_sequence":2`, 1), strings.Replace(good, `"ask_sequence":1`, `"Ask_Sequence":1`, 1), strings.Replace(good, `"ask_sequence":1`, `"ask_sequence":1,"extra":1`, 1), strings.Replace(good, `"ask_sequence":1`, `"ask_sequence":0`, 1), strings.Replace(good, `"2026-12-29T10:00:00Z"`, `null`, 1), strings.Replace(good, `"2026-12-29T10:00:00Z"`, `"2026-12-29T10:00:00+01:00"`, 1), good + "{}"} {
		if _, e := decodeApprovalWaitGrantV1(json.RawMessage(raw)); e == nil {
			t.Fatalf("invalid cutoff accepted: %s", raw)
		}
	}
}

func TestB117ApprovalWaitPolicyAndUnknownBoundary(t *testing.T) {
	c := b117Chain(t)
	ask, dec := b117Ask(t, c, b117Start.Add(3*time.Minute), "turn_one", "op_one", false, true)
	// 在合法旧 reducer 下，Ask 指纹可以与最近策略不一致；新计时失败关闭。
	cc := &eventChain{runID: c.runID, events: append([]Event(nil), c.events[:len(c.events)-1]...)}
	bad := cc.add(t, EventDraft{Type: EventApprovalRequested, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: ask.OccurredAt, Payload: b117JSON(t, map[string]string{"fingerprint": b117Digest("c"), "summary": "mismatch"})})
	if _, e := Replay(cc.events); e != nil {
		t.Fatal("fixture must remain old-decodable", e)
	}
	d := ApprovalWaitDecisionV1{RunID: c.runID, OperationID: *bad.OperationID, Fingerprint: b117Digest("c")}
	if _, _, e := b117Deadline(t, cc, ask.OccurredAt.Add(time.Minute), &d); !errors.Is(e, ErrApprovalWaitInvalid) {
		t.Fatal("mismatched policy credited", e)
	}
	now := ask.OccurredAt.Add(time.Minute)
	_, credit, e := b117Deadline(t, c, now, &dec)
	if e != nil {
		t.Fatal(e)
	}
	b117Grant(t, c, ask, dec, now, credit)
	c.add(t, EventDraft{Type: EventPolicyDecided, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: now, Payload: b117JSON(t, map[string]string{"effect": "allow", "fingerprint": dec.Fingerprint})})
	c.add(t, EventDraft{Type: EventOperationStarted, TurnID: ask.TurnID, OperationID: ask.OperationID, OccurredAt: now, Payload: json.RawMessage(`{"tool_name":"apply_patch","side_effect_class":"workspace"}`)})
	if _, _, e := b117Deadline(t, c, now.Add(time.Second), nil); !errors.Is(e, ErrApprovalWaitInvalid) {
		t.Fatal("unknown started operation recovered by budget accounting", e)
	}
}
