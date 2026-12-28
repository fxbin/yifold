//go:build !darwin && !linux

package host

import "os"

// 不支持的平台不降级为路径字符串身份。
func supervisorWitnessObjectIdentity(os.FileInfo) string { return "" }
