//go:build !darwin

package app

import (
	"context"
	"time"
)

func (Service) WatchResidentTerminalRecovery(context.Context, TaskScope, ResidentHostLaunchAttempt, time.Duration, <-chan struct{}) (ResidentTerminalWatchResult, error) {
	return ResidentTerminalWatchResult{}, ErrResidentWorkerRecoveryBlocked
}
