//go:build !darwin

package app

import "os"

func goalWatchPlatformV1() bool                    { return false }
func goalWatchObjectIdentityV1(os.FileInfo) string { return "" }

func goalWatchOwnDirV1(os.FileInfo) bool { return false }
