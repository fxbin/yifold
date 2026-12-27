//go:build !darwin && !linux

package tools

import "os"

func reviewedManualGitPlatformAvailable() bool                        { return false }
func reviewedManualGitManagedDirSafe(os.FileInfo) bool                { return false }
func reviewedManualGitFileSafe(os.FileInfo) bool                      { return false }
func openReviewedManualGitRegular(*os.Root, string) (*os.File, error) { return nil, errDeliveryLayout }
