//go:build !darwin && !linux

package app

import "os"

// No physical ownership or no-replace publication claim on unsupported OSes.
func assistantUserSetupDirectoryIdentity(os.FileInfo, bool) string { return "" }
