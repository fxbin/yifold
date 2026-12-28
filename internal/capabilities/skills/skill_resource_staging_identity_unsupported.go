//go:build !darwin && !linux

package skills

import "os"

func stageSourceIdentityDigest([]os.FileInfo) string { return "" }
