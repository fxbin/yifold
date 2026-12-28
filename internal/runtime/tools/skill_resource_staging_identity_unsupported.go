//go:build !darwin && !linux

package tools

import "os"

func stageTargetIdentityDigest([]os.FileInfo) string { return "" }

func stageTargetSingleLink(os.FileInfo) bool { return false }
