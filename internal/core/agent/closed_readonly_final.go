package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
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
	return recoverableReadOnlyFinalResponse(events, nil)
}

// ReadOnlyFinalResponseBudget binds the original, not a new, runtime limit.
type ReadOnlyFinalResponseBudget struct {
	ModelRequests                                           uint64
	MaxTurns, MaxToolCalls, MaxInputTokens, MaxOutputTokens int
	MaxCostUSD, InputTokenUSD, OutputTokenUSD               float64
}

// RecoverableOpenReadOnlyFinalResponse checks only an already durable final
// response before AssistantMessageAppended. Original usage must be confirmed.
func RecoverableOpenReadOnlyFinalResponse(events []domain.Event, budget ReadOnlyFinalResponseBudget) (string, error) {
	return recoverableReadOnlyFinalResponse(events, &budget)
}

func recoverableReadOnlyFinalResponse(events []domain.Event, budget *ReadOnlyFinalResponseBudget) (string, error) {
	bad := func() (string, error) { return "", errors.New("original readonly final response not recoverable") }
	p, e := domain.Replay(events)
	if e != nil || len(events) == 0 || p.State != domain.RunRunning || p.PendingApproval != nil || p.PendingOperation != nil || p.ParentRunID != "" || p.PrevRunID != "" || p.ForkSource != nil || len(p.Children) != 0 || p.LastMutationSeq != 0 || len(p.StartedOperations()) != 0 || p.VerificationSucceeded {
		return bad()
	}
	var finalTurn domain.TurnID
	var ci int
	if budget == nil {
		closed, index, found, e := latestClosedTurn(events)
		if e != nil || p.CurrentTurn != nil || !found || index != len(events)-1 || closed.outcome != "final" || closed.turnID == "" {
			return bad()
		}
		finalTurn, ci = closed.turnID, index
		if _, ok := modelTruncationForTurn(events[:ci], finalTurn); ok {
			return bad()
		}
	} else {
		last := events[len(events)-1]
		if p.CurrentTurn == nil || *p.CurrentTurn == "" || p.LastVerificationSeq != 0 || p.LastAssistantMessage != "" || last.Type != domain.EventModelResponseFinished || last.TurnID == nil || *last.TurnID != *p.CurrentTurn || last.AttemptID == nil || budget.ModelRequests == 0 || budget.MaxTurns <= 0 || budget.MaxToolCalls <= 0 || budget.MaxInputTokens < 0 || budget.MaxOutputTokens < 0 {
			return bad()
		}
		for _, v := range []float64{budget.MaxCostUSD, budget.InputTokenUSD, budget.OutputTokenUSD} {
			if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
				return bad()
			}
		}
		if budget.MaxCostUSD > 0 && (budget.InputTokenUSD <= 0 || budget.OutputTokenUSD <= 0) {
			return bad()
		}
		finalTurn = *p.CurrentTurn
	}
	var usage budgetUsage
	var turns int
	turnAttempts := map[domain.TurnID]domain.AttemptID{}
	turnOpened := map[domain.TurnID]bool{}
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
		case domain.EventRunCreated, domain.EventRunStarted:
		case domain.EventTurnOpened:
			turns++
			if budget != nil {
				if ev.TurnID == nil || *ev.TurnID == "" || turnOpened[*ev.TurnID] {
					return bad()
				}
				turnOpened[*ev.TurnID] = true
			}
		case domain.EventTurnClosed:
			if budget != nil {
				var x domain.TurnClosedPayload
				if ev.TurnID == nil || *ev.TurnID == finalTurn || json.Unmarshal(ev.Payload, &x) != nil || x.Outcome != "continue" || !completed[turnAttempts[*ev.TurnID]] {
					return bad()
				}
			}
		case domain.EventModelRequestStarted:
			if ev.AttemptID == nil || ev.TurnID == nil || *ev.AttemptID == "" || attemptTurns[*ev.AttemptID] != "" {
				return bad()
			}
			if budget != nil {
				if !turnOpened[*ev.TurnID] || turnAttempts[*ev.TurnID] != "" || usage.ModelRequests >= budget.ModelRequests || (budget.MaxOutputTokens > 0 && usage.OutputTokens >= budget.MaxOutputTokens) {
					return bad()
				}
				turnAttempts[*ev.TurnID] = *ev.AttemptID
			}
			attemptTurns[*ev.AttemptID] = *ev.TurnID
			usage.ModelRequests++
		case domain.EventModelResponseFinished:
			if ev.AttemptID == nil || ev.TurnID == nil || attemptTurns[*ev.AttemptID] != *ev.TurnID || completed[*ev.AttemptID] {
				return bad()
			}
			completed[*ev.AttemptID] = true
			var r modelResponsePayload
			if json.Unmarshal(ev.Payload, &r) != nil {
				return bad()
			}
			if budget != nil {
				u := r.Usage
				if u == nil || r.UsageEstimated || u.PromptTokens < 0 || u.CompletionTokens < 0 || u.PromptTokens > math.MaxInt-u.CompletionTokens || validateUsage(u) != nil || usage.InputTokens > math.MaxInt-u.PromptTokens || usage.OutputTokens > math.MaxInt-u.CompletionTokens {
					return bad()
				}
				usage.add(u)
				caps := Loop{MaxInputTokens: budget.MaxInputTokens, MaxOutputTokens: budget.MaxOutputTokens, MaxCostUSD: budget.MaxCostUSD, InputTokenUSD: budget.InputTokenUSD, OutputTokenUSD: budget.OutputTokenUSD}
				if math.IsInf(usage.cost(caps.InputTokenUSD, caps.OutputTokenUSD), 0) || caps.responseBudgetExceeded(usage) != nil {
					return bad()
				}
			}
			if *ev.TurnID == finalTurn {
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
			if ev.OperationID == nil || ev.TurnID == nil || *ev.TurnID == finalTurn || reads[*ev.OperationID] != nil {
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
			if ev.OperationID == nil || ev.TurnID == nil || *ev.TurnID == finalTurn {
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
				if budget != nil {
					raw, e := contract.EncodeRedactedJSON(x.Result)
					h := sha256.Sum256(raw)
					if e != nil || x.ResultRef.MediaType != "application/json" || x.ResultRef.Bytes != int64(len(raw)) || x.ResultRef.SHA256 != "sha256:"+hex.EncodeToString(h[:]) {
						return bad()
					}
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
			if ev.TurnID == nil || *ev.TurnID != finalTurn {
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
			if ev.TurnID == nil || *ev.TurnID != finalTurn {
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
			if ev.TurnID == nil || *ev.TurnID != finalTurn {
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
	if budget != nil {
		if finalResponses != 1 || assistantMessages != 0 || verStarts != 0 || verEnds != 0 || usage.ModelRequests > budget.ModelRequests || turns > budget.MaxTurns || len(reads) > budget.MaxToolCalls {
			return bad()
		}
		return finalResponse, nil
	}
	if finalResponses != 1 || assistantMessages != 1 || verStarts != 1 || verEnds != 1 || finalResponse != assistant || assistant != p.LastAssistantMessage {
		return bad()
	}
	response, e := (&Loop{}).closedTurnFinalResponse(events, ci, finalTurn, p)
	if e != nil || response != assistant {
		return bad()
	}
	return response, nil
}
