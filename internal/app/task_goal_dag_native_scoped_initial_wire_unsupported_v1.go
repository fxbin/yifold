//go:build !darwin && !linux

package app

import "context"

// No native scoped runtime owner exists on this platform. The private concrete
// placeholder represents an unsupported mode, never a launch permission.
type goalDAGScopedNativeInitialAskSessionV1 struct{}

func (*goalDAGScopedNativeInitialAskSessionV1) failInitialWireV1() {}
func (*goalDAGScopedNativeInitialAskSessionV1) admitInitialWireV1(context.Context, *goalDAGNativeInitialWireV1) error {
	return ErrTaskConflict
}
