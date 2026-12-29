package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
)

func TestGoalDAGProgramMediaGenericDeniedB161(t *testing.T) {
	state := t.TempDir()
	hash := "sha256:" + strings.Repeat("2", 64)
	// No artifact or Workflow DB; the original media itself is a negative marker.
	ev := decisionDeliveryIsolationCreationV1(t, domain.NewRunID(), hash, "application/vnd.yifold.goal-dag-program-plan-v1+json")
	events := []domain.Event{ev}
	if owned, e := runCreationMarksWorkflow(ev); e != nil || !owned {
		t.Fatalf("Program media downgraded: %v %v", owned, e)
	}
	for name, check := range map[string]func() error{
		"control": func() error { return rejectTaskParallelControlEventsV2(state, hash, events) },
		"source":  func() error { return rejectTaskParallelDecisionDeliveryMediaV1(events) },
		"restore": func() error { _, _, e := restoreWorkflowRun(t.Context(), state, ev, nil, true); return e },
		"session": func() error { _, e := readSessionRunContract(events, state, hash, ev.RunID); return e },
	} {
		t.Run(name, func(t *testing.T) {
			if e := check(); !errors.Is(e, ErrWorkflowRunControlled) {
				t.Fatalf("generic Program media fallback: %v", e)
			}
		})
	}
	ordinary := decisionDeliveryIsolationCreationV1(t, domain.NewRunID(), hash, "")
	if owned, e := runCreationMarksWorkflow(ordinary); e != nil || owned || rejectTaskParallelControlEventsV2(state, hash, []domain.Event{ordinary}) != nil || rejectTaskParallelDecisionDeliveryMediaV1([]domain.Event{ordinary}) != nil {
		t.Fatal("old ordinary media changed")
	}
}
