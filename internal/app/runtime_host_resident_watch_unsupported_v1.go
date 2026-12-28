//go:build !darwin

package app

import (
	"context"
	"time"
)

func (Service) WatchResidentTerminalRecovery(context.Context, TaskScope, ResidentHostLaunchAttempt, time.Duration, <-chan struct{}) (ResidentTerminalWatchResult, error) {
	return ResidentTerminalWatchResult{}, ErrResidentWorkerRecoveryBlocked
}

func (Service) WatchResidentSafeTurnRecovery(context.Context, TaskScope, ResidentHostLaunchAttempt, time.Duration, <-chan struct{}) (ResidentSafeTurnWatchResult, error) {
	return ResidentSafeTurnWatchResult{}, ErrResidentWorkerRecoveryBlocked
}
