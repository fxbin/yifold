package agent

import (
	"encoding/json"
	"errors"
	"reflect"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// RecoverableClosedReadOnlyFinalResponse reconstructs ONLY a complete, already
// closed final response in the original strictly read-only Run. It is not
// authority: a caller must prove original scope, lease, full refs, cap/deadline,
// actual empty verification plan, and the original journal CAS before append.
// No Provider, tool registry, external IO or journal write occurs here.
func RecoverableClosedReadOnlyFinalResponse(events []domain.Event) (string, error) {
	bad := func() (string, error) { return "", errors.New("original readonly final response not recoverable") }
	p, e := domain.Replay(events)
	if e != nil || len(events) == 0 || p.State != domain.RunRunning || p.CurrentTurn != nil || p.PendingApproval != nil || p.PendingOperation != nil || p.ParentRunID != "" || p.PrevRunID != "" || p.ForkSource != nil || len(p.Children) != 0 || p.LastMutationSeq != 0 || len(p.StartedOperations()) != 0 || p.VerificationSucceeded {
		return bad()
	}
	closed, ci, found, e := latestClosedTurn(events)
	if e != nil || !found || ci != len(events)-1 || closed.outcome != "final" || closed.turnID == "" {
		return bad()
	}
	if _, ok := modelTruncationForTurn(events[:ci], closed.turnID); ok {
		return bad()
	}
	attemptTurns := map[domain.AttemptID]domain.TurnID{}
	completed := map[domain.AttemptID]bool{}
	calls := map[string]ports.ToolCall{}
	callTurns := map[string]domain.TurnID{}
	callUsed := map[string]bool{}
	type readFact struct {
		call                                  ports.ToolCall
		turn                                  domain.TurnID
		allowed, started, succeeded, appended bool
		result                                contract.ToolResult
	}
	reads := map[domain.OperationID]*readFact{}
	var finalResponse, assistant string
	var finalResponses, assistantMessages, verStarts, verEnds int
	var verificationID string
	for _, ev := range events {
		switch ev.Type {
		case domain.EventRunCreated, domain.EventRunStarted, domain.EventTurnOpened, domain.EventTurnClosed:
		case domain.EventModelRequestStarted:
			if ev.AttemptID == nil || ev.TurnID == nil || *ev.AttemptID == "" || attemptTurns[*ev.AttemptID] != "" {
				return bad()
			}
			attemptTurns[*ev.AttemptID] = *ev.TurnID
		case domain.EventModelResponseFinished:
			if ev.AttemptID == nil || ev.TurnID == nil || attemptTurns[*ev.AttemptID] != *ev.TurnID || completed[*ev.AttemptID] {
				return bad()
			}
			completed[*ev.AttemptID] = true
			var r modelResponsePayload
			if json.Unmarshal(ev.Payload, &r) != nil {
				return bad()
			}
			if *ev.TurnID == closed.turnID {
				if r.StopReason != "stop" || len(r.ToolCalls) != 0 || r.Text == "" || len(r.Text) > 32*1024 {
					return bad()
				}
				finalResponses++
				finalResponse = r.Text
			} else {
				// Initial slice accepts only prior completed tool reads, not arbitrary
				// implicit continuation or an earlier final response.
				if r.StopReason != "tool_calls" || len(r.ToolCalls) == 0 {
					return bad()
				}
				for _, c := range r.ToolCalls {
					if c.ID == "" || calls[c.ID].ID != "" || !json.Valid(c.Arguments) || (c.Name != "read_file" && c.Name != "list_files" && c.Name != "search_text") {
						return bad()
					}
					calls[c.ID] = c
					callTurns[c.ID] = *ev.TurnID
				}
			}
		case domain.EventToolCallProposed:
			if ev.OperationID == nil || ev.TurnID == nil || *ev.TurnID == closed.turnID || reads[*ev.OperationID] != nil {
				return bad()
			}
			var t toolCallPayload
			if json.Unmarshal(ev.Payload, &t) != nil {
				return bad()
			}
			c, ok := calls[t.CallID]
			if !ok || callTurns[t.CallID] != *ev.TurnID || callUsed[t.CallID] || c.Name != t.ToolName || !reflect.DeepEqual(c.Arguments, t.Arguments) {
				return bad()
			}
			callUsed[t.CallID] = true
			reads[*ev.OperationID] = &readFact{call: c, turn: *ev.TurnID}
		case domain.EventPolicyDecided, domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventToolResultAppended:
			if ev.OperationID == nil || ev.TurnID == nil || *ev.TurnID == closed.turnID {
				return bad()
			}
			f := reads[*ev.OperationID]
			if f == nil || f.turn != *ev.TurnID {
				return bad()
			}
			switch ev.Type {
			case domain.EventPolicyDecided:
				var x policyDecisionPayload
				if f.allowed || json.Unmarshal(ev.Payload, &x) != nil || x.Effect != "allow" {
					return bad()
				}
				f.allowed = true
			case domain.EventOperationStarted:
				var x operationPayload
				if !f.allowed || f.started || json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != f.call.Name || x.SideEffectClass != "none" || x.MutationBarrier {
					return bad()
				}
				f.started = true
			case domain.EventOperationSucceeded:
				var x struct {
					ToolName     string              `json:"tool_name"`
					Result       contract.ToolResult `json:"result"`
					ResultRef    *contract.Ref       `json:"result_ref"`
					StorageError string              `json:"result_storage_error"`
				}
				if !f.started || f.succeeded || json.Unmarshal(ev.Payload, &x) != nil || x.ToolName != f.call.Name || !x.Result.OK || x.ResultRef == nil || x.StorageError != "" {
					return bad()
				}
				f.succeeded = true
				f.result = x.Result
			case domain.EventToolResultAppended:
				var r contract.ToolResult
				if !f.succeeded || f.appended || json.Unmarshal(ev.Payload, &r) != nil || !reflect.DeepEqual(r, f.result) {
					return bad()
				}
				f.appended = true
			}
		case domain.EventAssistantMessageAppended:
			if ev.TurnID == nil || *ev.TurnID != closed.turnID {
				return bad()
			}
			var a domain.AssistantMessagePayload
			if json.Unmarshal(ev.Payload, &a) != nil || a.Text == "" {
				return bad()
			}
			assistantMessages++
			assistant = a.Text
		case domain.EventVerificationStarted:
			// Existing readonly Loop still writes a zero-command verification pair;
			// this pure helper checks coordinates, App must check the actual plan ref.
			if ev.TurnID == nil || *ev.TurnID != closed.turnID {
				return bad()
			}
			var v struct {
				ID       string `json:"verification_id"`
				Mutation uint64 `json:"last_mutation_seq"`
			}
			if json.Unmarshal(ev.Payload, &v) != nil || v.ID == "" || v.Mutation != 0 {
				return bad()
			}
			verStarts++
			verificationID = v.ID
		case domain.EventVerificationFinished:
			if ev.TurnID == nil || *ev.TurnID != closed.turnID {
				return bad()
			}
			var v domain.VerificationFinishedPayload
			if json.Unmarshal(ev.Payload, &v) != nil || v.VerificationID == "" || v.VerificationID != verificationID || v.OK || v.ResultFingerprint != "" || len(v.EvidenceRef) != 0 || v.VerifiedMutationSeq != nil {
				return bad()
			}
			verEnds++
		default:
			// Unknown, approval, mutation, failure, verification commands, generic
			// resume, async children, steering or any other new authority are excluded.
			return bad()
		}
	}
	for a := range attemptTurns {
		if !completed[a] {
			return bad()
		}
	}
	for id := range calls {
		if !callUsed[id] {
			return bad()
		}
	}
	for _, f := range reads {
		if !f.allowed || !f.started || !f.succeeded || !f.appended {
			return bad()
		}
	}
	if finalResponses != 1 || assistantMessages != 1 || verStarts != 1 || verEnds != 1 || finalResponse != assistant || assistant != p.LastAssistantMessage {
		return bad()
	}
	response, e := (&Loop{}).closedTurnFinalResponse(events, ci, closed.turnID, p)
	if e != nil || response != assistant {
		return bad()
	}
	return response, nil
}
