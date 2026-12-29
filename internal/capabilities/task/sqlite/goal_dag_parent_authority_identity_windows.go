//go:build windows

package sqlite

import "os"

// 新专属父容量 CAS 尚未有 Windows 原主身份和单链接证明，不降低旧 Task 存储能力。
func goalDAGParentPrivateIdentityV1(os.FileInfo, os.FileInfo) bool { return false }
