//go:build !darwin && !linux

package tools

import (
	"github.com/fxbin/yifold/internal/runtime/lock"
	"os"
)

func scopedPatchPlatformSupportedV1() bool { return false }
func scopedPatchPlainMetadataV1(*os.File, bool) (scopedPatchFileIdentityV1, bool) {
	return scopedPatchFileIdentityV1{}, false
}
func scopedPatchExchangeV1(*os.Root, string, string) (bool, error) {
	return false, ErrScopedPatchRejectedV1
}

func scopedPatchLeaseCurrentV1(*lock.Lock, string, os.FileInfo) bool { return false }
