package agent

import (
	"errors"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// PrepareOpenReadOnlyFinalDrafts creates a new zero-command, untrusted
// verification plan for the current observation, not historical evidence.
// Caller proves original physical ownership, admission, budget and exact CAS.
func PrepareOpenReadOnlyFinalDrafts(events []domain.Event, budget ReadOnlyFinalResponseBudget, observation string, artifacts ArtifactStore) ([5]domain.EventDraft, error) {
	var drafts [5]domain.EventDraft
	bad := errors.New("original readonly final drafts unavailable")
	text, e := RecoverableOpenReadOnlyFinalResponse(events, budget)
	if e != nil || artifacts == nil || !contract.ValidEvidenceDigest(observation) {
		return drafts, bad
	}
	p, e := domain.Replay(events)
	if e != nil || p.CurrentTurn == nil || p.ConfigFingerprint == "" {
		return drafts, bad
	}
	turn := *p.CurrentTurn
	id := domain.NewID("verify")
	loop := Loop{ConfigFingerprint: p.ConfigFingerprint, Artifacts: artifacts}
	plan, ref, e := loop.createVerificationPlan(id, 0)
	if e != nil || ref == nil {
		return drafts, errors.Join(bad, e)
	}
	// Read back the actual content-addressed plan before permitting its reference.
	raw, e := artifacts.OpenBounded(*ref, 16*1024)
	encoded, encErr := contract.EncodeRedactedJSON(plan)
	if e != nil || encErr != nil || string(raw) != string(encoded) {
		return drafts, errors.Join(bad, e, encErr)
	}
	mk := func(kind domain.EventType, turn *domain.TurnID, payload any) domain.EventDraft {
		return domain.EventDraft{RunID: p.ID, WorkspaceHash: p.WorkspaceHash, Type: kind, TurnID: turn, Payload: mustJSON(payload)}
	}
	drafts = [5]domain.EventDraft{
		mk(domain.EventAssistantMessageAppended, &turn, domain.AssistantMessagePayload{Text: text}),
		mk(domain.EventVerificationStarted, &turn, struct {
			VerificationID       string        `json:"verification_id"`
			MutationSeq          uint64        `json:"last_mutation_seq"`
			PlanRef              *contract.Ref `json:"plan_ref,omitempty"`
			CommandsFingerprint  string        `json:"commands_fingerprint"`
			WorkspaceObservation string        `json:"workspace_observation"`
		}{id, 0, ref, plan.CommandsFingerprint, observation}),
		mk(domain.EventVerificationFinished, &turn, domain.VerificationFinishedPayload{VerificationID: id, OK: false}),
		mk(domain.EventTurnClosed, &turn, domain.TurnClosedPayload{Outcome: "final"}),
		mk(domain.EventRunCompleted, nil, domain.RunCompletedPayload{FinalResponse: text}),
	}
	return drafts, nil
}
