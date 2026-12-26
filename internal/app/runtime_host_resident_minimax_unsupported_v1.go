//go:build !darwin

// [INPUT]: 专属居留首启 permit。
// [OUTPUT]: 不支持的平台拒绝。
// [POS]: 专属试点非 Darwin 失败关闭。

package app

func (*residentMiniMaxMutationPermitV1) validateResidentMiniMaxMutationV1() error {
	return ErrWorkflowRunControlled
}
