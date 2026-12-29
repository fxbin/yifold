package ports

import "github.com/fxbin/yifold/internal/domain"

// ScopedApprovalHoldErrorV1 parks uncertain consumption/start. It intentionally
// does not unwrap context cancellation, which would invoke generic repairs.
type ScopedApprovalHoldErrorV1 struct {
	RunID       domain.RunID
	OperationID domain.OperationID
}

func (*ScopedApprovalHoldErrorV1) Error() string {
	return "scoped approval original operation held; no automatic retry or manual fallback"
}
func (*ScopedApprovalHoldErrorV1) Is(target error) bool {
	return target == ErrWaitingReconcile || target == domain.ErrScopedApprovalUnresolvedV1
}
