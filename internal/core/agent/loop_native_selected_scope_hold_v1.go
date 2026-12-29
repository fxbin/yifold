package agent

import (
	"errors"

	"github.com/fxbin/yifold/internal/domain"
)

// ErrNativeSelectedScopeHoldV1 means original native scoped authority is not
// executable by this Core. An event marker is evidence, never a live permit.
var ErrNativeSelectedScopeHoldV1 = errors.New("native selected scoped permission requires original live owner")

func nativeSelectedScopeHoldV1(input RunInput) (Result, error) {
	return Result{RunID: input.RunID}, ErrNativeSelectedScopeHoldV1
}

func nativeSelectedScopedMarkedV1(events []domain.Event) bool {
	return domain.HasRawGoalDAGNativeSelectedScopeMarkerV1(events)
}
