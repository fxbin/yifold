//go:build server || (!darwin && !linux)

package app

import "context"

func NativeSignalBackgroundWatchState() (string, error) { return "", errNativeSignalBackgroundProcess }

func (Service) StartNativeSignalBackgroundWatch(_ context.Context, _ string, _ NativeSignalBackgroundWatchStartRequest) (NativeSignalBackgroundWatchReceipt, error) {
	return NativeSignalBackgroundWatchReceipt{}, errNativeSignalBackgroundProcess
}
