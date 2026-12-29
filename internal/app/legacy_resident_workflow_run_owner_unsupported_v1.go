//go:build !darwin && !linux

package app

func legacyResidentHotObserveV1(string) (legacyResidentOpenV1, func() error, error) {
	return nil, nil, ErrWorkflowRunControlled
}
