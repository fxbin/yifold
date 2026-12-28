//go:build !darwin

package app

import "context"

// RecoverResidentWorker is unavailable on platforms without the original physical owner contract.
func (Service) RecoverResidentWorker(context.Context, TaskScope, string, EventSink) (ResidentWorkerRecoveryResult, error) {
	return ResidentWorkerRecoveryResult{}, ErrResidentWorkerRecoveryBlocked
}

// RecoverResidentWorkerToProgram is unavailable without the original physical owner contract.
func (Service) RecoverResidentWorkerToProgram(context.Context, TaskScope, string, EventSink) (ResidentWorkerRecoveryResult, error) {
	return ResidentWorkerRecoveryResult{}, ErrResidentWorkerRecoveryBlocked
}
