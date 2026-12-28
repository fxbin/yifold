package app

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/fxbin/yifold/internal/adapters/mcpclient"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"strings"
	"testing"
)

// 合成已回放事件扫描器边界；不是物理Journal回放，真实路径另见 CLI E2E。
func mcpLearningFixture(t *testing.T) []domain.Event {
	t.Helper()
	toolSum := sha256.Sum256([]byte("lookup"))
	alias := fmt.Sprintf("mcp__fixture__lookup_%x", toolSum[:4])
	d := mcpclient.Definition{SourceDigest: "sha256:" + strings.Repeat("a", 64), OriginalName: "lookup", Name: alias, InputSchemaBase64: base64.StdEncoding.EncodeToString([]byte(`{"type":"object"}`))}
	d.Digest, _ = canonicaljson.Fingerprint("yifold-mcp-tool-v1", d)
	s := mcpclient.Snapshot{Version: 1, Server: "fixture", Identity: "sha256:" + strings.Repeat("b", 64), Protocol: "fixture", Tools: []mcpclient.Definition{d}}
	s.Digest, _ = canonicaljson.Fingerprint("yifold-mcp-catalog-v1", s)
	x := mcpclient.Exposure{Version: 1, Loaded: []mcpclient.LoadedTool{{Server: s.Server, CatalogDigest: s.Digest, Tool: d}}}
	var events []domain.Event
	step := func(serial int, name string, args any, result contract.ToolResult, ask bool) {
		id := domain.OperationID(fmt.Sprintf("op-%d", serial))
		turn := domain.TurnID(fmt.Sprintf("turn-%d", serial))
		fp := "sha256:" + strings.Repeat(fmt.Sprint(serial), 64)
		add := func(kind domain.EventType, payload any) {
			b, e := json.Marshal(payload)
			if e != nil {
				t.Fatal(e)
			}
			events = append(events, domain.Event{RunID: "run-1", WorkspaceHash: "sha256:" + strings.Repeat("a", 64), Seq: uint64(len(events) + 1), Type: kind, OperationID: &id, TurnID: &turn, EventHash: fmt.Sprintf("%064x", len(events)+1), Payload: b})
		}
		add(domain.EventToolCallProposed, map[string]any{"tool_name": name, "call_id": fmt.Sprint(serial), "arguments": args})
		effect, side := "allow", "none"
		if ask {
			effect, side = "ask", "process"
		}
		add(domain.EventPolicyDecided, map[string]any{"effect": effect, "rule": "mcp_tool", "fingerprint": fp})
		if ask {
			add(domain.EventApprovalRequested, map[string]any{"rule": "mcp_tool", "fingerprint": fp})
			add(domain.EventApprovalGranted, map[string]any{"actor": "user", "fingerprint": fp})
			add(domain.EventPolicyDecided, map[string]any{"effect": "allow", "rule": "approved_once", "fingerprint": fp})
		}
		add(domain.EventOperationStarted, map[string]any{"tool_name": name, "side_effect_class": side})
		encoded, e := contract.EncodeRedactedJSON(result)
		if e != nil {
			t.Fatal(e)
		}
		ref := contract.Ref{SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(encoded)), Bytes: int64(len(encoded)), MediaType: "application/json"}
		kind := domain.EventOperationSucceeded
		if !result.OK {
			kind = domain.EventOperationFailed
		}
		add(kind, map[string]any{"tool_name": name, "result": result, "result_ref": ref})
		add(domain.EventToolResultAppended, result)
	}
	query := map[string]any{"query": "sample", "server": "fixture", "limit": 1}
	step(1, "tool_search", query, contract.ToolFailure("mcp_catalog_not_observed", "unknown catalog"), false)
	step(2, "mcp_discover", map[string]any{"server": "fixture"}, contract.ToolSuccess(s, "catalog", 0, s.Digest, false), true)
	step(3, "tool_search", query, contract.ToolSuccess(x, "selection", 0, "", false), false)
	step(4, alias, map[string]any{"sample": "opaque"}, contract.ToolSuccess(map[string]any{"value": "fixture result"}, "result", 0, "", false), true)
	return events
}
func TestMCPLearningEvidenceBoundaries(t *testing.T) {
	e := mcpLearningFixture(t)
	got := mcpLearningObservations(e)
	if got.Status != "observed_needs_independent_review" || got.Coverage != "complete" || !got.CurrentCapabilityNotVerified || got.ReuseAuthority || len(got.Observations) != 1 {
		t.Fatal("valid observed sequence", got)
	}
	assertNo := func(e []domain.Event) {
		t.Helper()
		if r := mcpLearningObservations(e); len(r.Observations) != 0 || r.ReuseAuthority {
			t.Fatal("ambiguous event promoted", r)
		}
	}
	assertNo(e[1:])
	assertNo(e[:len(e)-1])
	assertNo(append(append([]domain.Event{}, e...), e[len(e)-1]))
	copyEvents := func() []domain.Event { return append([]domain.Event(nil), e...) }
	mutate := func(typ domain.EventType, replacement func(domain.Event) domain.Event) {
		v := copyEvents()
		for i, ev := range v {
			if ev.Type == typ {
				v[i] = replacement(ev)
				assertNo(v)
				return
			}
		}
		t.Fatal("fixture type absent")
	}
	mutate(domain.EventApprovalGranted, func(e domain.Event) domain.Event {
		e.Payload = json.RawMessage(`{"actor":"user","fingerprint":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
		return e
	})
	mutate(domain.EventApprovalGranted, func(e domain.Event) domain.Event { e.Type = domain.EventApprovalGrantedBoundedV1; return e })
	mutate(domain.EventToolResultAppended, func(e domain.Event) domain.Event { turn := domain.TurnID("different-turn"); e.TurnID = &turn; return e })
	mutate(domain.EventOperationSucceeded, func(e domain.Event) domain.Event { e.Type = domain.EventOperationReconciled; return e })
	mutate(domain.EventPolicyDecided, func(e domain.Event) domain.Event {
		e.Payload = json.RawMessage(`{"effect":"allow","rule":"ordinary"}`)
		return e
	})
	mutate(domain.EventOperationSucceeded, func(e domain.Event) domain.Event {
		var p map[string]json.RawMessage
		if json.Unmarshal(e.Payload, &p) != nil {
			t.Fatal("fixture invalid")
		}
		p["result_ref"] = json.RawMessage(`null`)
		e.Payload, _ = json.Marshal(p)
		return e
	})
}
