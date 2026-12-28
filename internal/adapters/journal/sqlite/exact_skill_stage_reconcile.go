package sqlite

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// AppendExactSkillStageReconciliationHead commits only the original explicit
// stage reconciliation suffix. No partly recorded human decision can become
// a new resumable turn; all three events commit together or not at all.
func (journal *Journal) AppendExactSkillStageReconciliationHead(ctx context.Context, seq uint64, hash, startedHash string, drafts [3]domain.EventDraft) (out [3]domain.Event, err error) {
	bad := func() ([3]domain.Event, error) { return [3]domain.Event{}, ErrConflict }
	validHash := func(h string) bool {
		return len(h) == 64 && h != domain.GenesisHash && strings.Trim(h, "0123456789abcdef") == ""
	}
	if ctx == nil || ctx.Err() != nil || seq == 0 || !validHash(hash) || !validHash(startedHash) {
		return bad()
	}
	tx, e := journal.db.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	events, e := queryEventsFrom(ctx, tx, loadRunEventsSQL, drafts[0].RunID)
	if e != nil {
		return out, e
	}
	if len(events) == 0 {
		return bad()
	}
	last := events[len(events)-1]
	if last.Seq != seq || last.EventHash != hash {
		return bad()
	}
	p, e := domain.Replay(events)
	if e != nil {
		return out, e
	}
	pending := p.PendingOperation
	if p.State != domain.RunRunning || p.CurrentTurn == nil || pending == nil || pending.StartedEventHash != startedHash || pending.ToolName != "apply_patch" || pending.SideEffectClass != "workspace" || pending.PlannedBefore != "absent" || !contract.ValidEvidenceDigest(pending.PlannedAfter) {
		return bad()
	}
	op, turn := pending.ID, *p.CurrentTurn
	proposed, asked, requested, granted, allowed, started := false, false, false, false, false, false
	var fingerprint string
	for _, event := range events {
		if event.OperationID == nil || *event.OperationID != op {
			continue
		}
		if event.TurnID == nil || *event.TurnID != turn {
			return bad()
		}
		switch event.Type {
		case domain.EventToolCallProposed:
			var q struct {
				ToolName  string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if proposed || json.Unmarshal(event.Payload, &q) != nil || q.ToolName != "apply_patch" || !contract.IsSkillResourceStageMode(q.Arguments) {
				return bad()
			}
			proposed = true
		case domain.EventPolicyDecided:
			var q struct{ Effect, Rule, Fingerprint string }
			if json.Unmarshal(event.Payload, &q) != nil {
				return bad()
			}
			switch q.Rule {
			case "skill_resource_stage":
				if !proposed || asked || q.Effect != "ask" || !contract.ValidEvidenceDigest(q.Fingerprint) {
					return bad()
				}
				asked = true
				fingerprint = q.Fingerprint
			case "approved_once":
				if !granted || allowed || q.Effect != "allow" || q.Fingerprint != fingerprint {
					return bad()
				}
				allowed = true
			default:
				return bad()
			}
		case domain.EventApprovalRequested:
			var q struct{ Rule, Fingerprint string }
			if !asked || requested || json.Unmarshal(event.Payload, &q) != nil || q.Rule != "skill_resource_stage" || q.Fingerprint != fingerprint {
				return bad()
			}
			requested = true
		case domain.EventApprovalGranted:
			var q struct{ Actor, Fingerprint string }
			if !requested || granted || json.Unmarshal(event.Payload, &q) != nil || q.Actor != "user" || q.Fingerprint != fingerprint {
				return bad()
			}
			granted = true
		case domain.EventOperationStarted:
			if started || !allowed || event.EventHash != startedHash {
				return bad()
			}
			started = true
		}
	}
	if !proposed || !started {
		return bad()
	}
	var decision struct {
		Verdict  string `json:"verdict"`
		Actor    string `json:"actor"`
		Note     string `json:"note"`
		Evidence string `json:"evidence"`
	}
	if json.Unmarshal(drafts[0].Payload, &decision) != nil || decision.Actor != "human" || strings.TrimSpace(decision.Note) == "" || strings.TrimSpace(decision.Evidence) == "" {
		return bad()
	}
	kinds := [3]domain.EventType{domain.EventOperationReconciled, domain.EventToolResultAppended, domain.EventTurnClosed}
	abort := decision.Verdict == "abort_run"
	if abort {
		kinds = [3]domain.EventType{domain.EventOperationReconciled, domain.EventTurnClosed, domain.EventRunFailed}
	} else if decision.Verdict != "applied_success" && decision.Verdict != "applied_failure" && decision.Verdict != "not_applied" {
		return bad()
	}
	prev := hash
	for i, d := range drafts {
		if d.Type != kinds[i] || d.RunID != last.RunID || d.WorkspaceHash != last.WorkspaceHash || d.TurnID == nil || *d.TurnID != turn || d.OperationID == nil || *d.OperationID != op || d.AttemptID != nil {
			return bad()
		}
		switch d.Type {
		case domain.EventOperationReconciled:
			var keys map[string]json.RawMessage
			if json.Unmarshal(d.Payload, &keys) != nil || len(keys) != 4 {
				return bad()
			}
		case domain.EventToolResultAppended:
			var result contract.ToolResult
			expected := contract.ToolResult{OK: decision.Verdict == "applied_success", Code: "reconciled_" + decision.Verdict, Preview: decision.Note}
			if json.Unmarshal(d.Payload, &result) != nil || !reflect.DeepEqual(result, expected) {
				return bad()
			}
		case domain.EventTurnClosed:
			var closed domain.TurnClosedPayload
			expected := "continue"
			if abort {
				expected = "failed"
			}
			if json.Unmarshal(d.Payload, &closed) != nil || closed.Outcome != expected {
				return bad()
			}
		case domain.EventRunFailed:
			var failed struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(d.Payload, &failed) != nil || failed.Error != "reconciliation aborted" {
				return bad()
			}
		}
		if e = p.ValidateDraft(d); e != nil {
			return [3]domain.Event{}, e
		}
		ev, e := domain.NewEvent(d, seq+uint64(i+1), prev)
		if e != nil {
			return [3]domain.Event{}, e
		}
		if ev.OccurredAt.Before(p.UpdatedAt) {
			return bad()
		}
		if e = p.Apply(ev); e != nil {
			return [3]domain.Event{}, e
		}
		if e = insertJournalEvent(ctx, tx, ev); e != nil {
			return [3]domain.Event{}, e
		}
		out[i] = ev
		prev = ev.EventHash
	}
	if p.PendingOperation != nil || p.CurrentTurn != nil || abort && p.State != domain.RunFailed || !abort && p.State != domain.RunRunning || ctx.Err() != nil {
		return bad()
	}
	if e = tx.Commit(); e != nil {
		return [3]domain.Event{}, e
	}
	return out, nil
}
