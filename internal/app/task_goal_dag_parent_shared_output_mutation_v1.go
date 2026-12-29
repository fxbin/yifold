//go:build darwin || linux

package app

import "context"

var _ sharedModelOutputParentMutationGateV1 = (*goalDAGParentBudgetOwnerV1)(nil)

// Never allow an external caller to hold even our own parent lease before
// entering a model gate operation. This enforces gate -> parent, and denies
// carrying the short parent lease into a physical guard/HTTP call.
func (o *goalDAGParentBudgetOwnerV1) permitsSharedOutputMutationEntryV1(ctx context.Context) bool {
	if o == nil || o.self != o || o.held.Load() || ctx == nil || ctx.Err() != nil {
		return false
	}
	return ctx.Value(goalDAGParentBudgetMutationKeyV1{}) == nil
}
func (o *goalDAGParentBudgetOwnerV1) withSharedOutputMutationV1(ctx context.Context, fn func(context.Context) error) error {
	if !o.permitsSharedOutputMutationEntryV1(ctx) {
		return errSharedModelOutputGateHoldV1
	}
	return o.withParentMutationV1(ctx, fn)
}
