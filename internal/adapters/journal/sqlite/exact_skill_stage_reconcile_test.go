package sqlite

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// Synthetic valid event sequence exercises the actual SQLite transaction and
// rollback, not physical publication (the separate App fixture covers that).
func TestExactSkillStageReconciliationAtomicSuffix(t *testing.T) {
	j, e := Open(filepath.Join(t.TempDir(), "runs.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	ctx := t.Context()
	run, turn, op := domain.NewRunID(), domain.NewTurnID(), domain.NewOperationID()
	d := func(k domain.EventType, p any, scoped bool) domain.EventDraft {
		v := domain.EventDraft{RunID: run, WorkspaceHash: "workspace", Type: k}
		if p != nil {
			v.Payload = contract.MustEncodeRedactedJSON(p)
		}
		if scoped {
			v.TurnID = &turn
			v.OperationID = &op
		}
		return v
	}
	created := d(domain.EventRunCreated, map[string]string{"task": "fixture", "workspace": "/workspace"}, false)
	opened := d(domain.EventTurnOpened, nil, false)
	opened.TurnID = &turn
	digest := "sha256:" + strings.Repeat("a", 64)
	args := json.RawMessage(`{"mode":"create_from_skill_resource","path":"skill-material/demo/a","expected_sha256":"absent","skill_resource":{"name":"demo","source_digest":"` + digest + `","skill_sha256":"` + digest + `","path":"a","sha256":"` + digest + `","bytes":1}}`)
	prefix := []domain.EventDraft{created, d(domain.EventRunStarted, nil, false), opened, d(domain.EventToolCallProposed, map[string]any{"call_id": "first", "tool_name": "apply_patch", "arguments": args}, true), d(domain.EventPolicyDecided, map[string]string{"effect": "ask", "rule": "skill_resource_stage", "fingerprint": digest}, true), d(domain.EventApprovalRequested, map[string]string{"rule": "skill_resource_stage", "summary": "fixture", "fingerprint": digest}, true), d(domain.EventApprovalGranted, map[string]string{"actor": "user", "fingerprint": digest}, true), d(domain.EventPolicyDecided, map[string]string{"effect": "allow", "rule": "approved_once", "fingerprint": digest}, true), d(domain.EventOperationStarted, map[string]string{"tool_name": "apply_patch", "side_effect_class": "workspace", "planned_path": "skill-material/demo/a", "planned_before": "absent", "planned_after": digest}, true)}
	for i, v := range prefix {
		if _, e := j.Append(ctx, uint64(i), v); e != nil {
			t.Fatal(e)
		}
	}
	original, e := j.Load(ctx, run)
	if e != nil {
		t.Fatal(e)
	}
	head := original[len(original)-1]
	drafts := [3]domain.EventDraft{
		d(domain.EventOperationReconciled, map[string]string{"verdict": "applied_success", "actor": "human", "note": "fixture", "evidence": "fixture"}, true),
		d(domain.EventToolResultAppended, contract.ToolResult{OK: true, Code: "reconciled_applied_success", Preview: "fixture"}, true),
		d(domain.EventTurnClosed, domain.TurnClosedPayload{Outcome: "continue"}, true),
	}
	for _, arm := range []string{"third_invalid", "wrong_head", "wrong_start", "bad_tool_result"} {
		bad := drafts
		hash, start := head.EventHash, head.EventHash
		switch arm {
		case "third_invalid":
			bad[2] = d(domain.EventTurnClosed, domain.TurnClosedPayload{Outcome: "final"}, true)
		case "wrong_head":
			hash = original[0].EventHash
		case "wrong_start":
			start = original[0].EventHash
		case "bad_tool_result":
			bad[1] = d(domain.EventToolResultAppended, contract.ToolResult{OK: false, Code: "reconciled_applied_success", Preview: "fixture"}, true)
		}
		if _, e := j.AppendExactSkillStageReconciliationHead(ctx, head.Seq, hash, start, bad); e == nil {
			t.Fatal("invalid atomic suffix accepted", arm)
		}
		after, e := j.Load(ctx, run)
		if e != nil || !reflect.DeepEqual(original, after) {
			t.Fatal("partial suffix committed", arm, e)
		}
	}
	if _, e := j.AppendExactSkillStageReconciliationHead(ctx, head.Seq, head.EventHash, head.EventHash, drafts); e != nil {
		t.Fatal(e)
	}
	after, e := j.Load(ctx, run)
	if e != nil || len(after) != len(original)+3 || !reflect.DeepEqual(original, after[:len(original)]) {
		t.Fatal("wrong committed suffix", e)
	}
	p, e := domain.Replay(after)
	if e != nil || p.PendingOperation != nil || p.CurrentTurn != nil || p.State != domain.RunRunning {
		t.Fatal("wrong record-only projection", e)
	}
	if _, e := j.AppendExactSkillStageReconciliationHead(ctx, head.Seq, head.EventHash, head.EventHash, drafts); e == nil {
		t.Fatal("duplicate suffix accepted")
	}
}
