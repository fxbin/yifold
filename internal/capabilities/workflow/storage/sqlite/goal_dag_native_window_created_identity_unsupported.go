//go:build !darwin && !linux

package sqlite

import "os"

// Dedicated Window creation remains a HOLD until native owner/single-link proof exists.
func windowCreatedPrivateIdentityV2(os.FileInfo, os.FileInfo) bool { return false }
