//go:build !darwin && !linux

package app

import (
	"context"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// The original private DAG Program depends on Unix physical journal/artifact
// identity and original lock proof. Other platforms must not approximate it
// with ordinary Workflow execution or create any resources for this route.
type goalDAGProgramPermitV1 struct{}

type goalDAGProgramOutcomeV1 struct {
	WorkflowID                   workflow.ID
	RunID                        domain.RunID
	CreationEventID              string
	AttemptRecorded, RunObserved bool
	Started                      workflow.Event
	RunPhase                     string
	OperationID                  domain.OperationID
	ApprovalFingerprint          string
}

func (*goalDAGProgramPermitV1) beginRun(RunOptions, bool) bool { return false }
func (*goalDAGProgramPermitV1) checkSession(context.Context, *Boot, RunOptions) error {
	return ErrWorkflowRunControlled
}
func (*goalDAGProgramPermitV1) beforeAsk(context.Context, *Boot, domain.Event) error {
	return ErrWorkflowRunControlled
}
func (*goalDAGProgramPermitV1) openBootJournal(string, string, string, config.Config) (*journalsqlite.Journal, *lock.Lock, error) {
	return nil, nil, ErrWorkflowRunControlled
}
func (Service) dispatchGoalDAGProgramV1(context.Context, *goalDAGWorkerSettledV1, EventSink) (goalDAGProgramOutcomeV1, error) {
	return goalDAGProgramOutcomeV1{}, ErrWorkflowRunControlled
}
