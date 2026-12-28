//go:build !darwin && !linux

package tools

import "os"

func stageTargetIdentityDigest([]os.FileInfo) string { return "" }

func stageTargetSingleLink(os.FileInfo) bool { return false }

func stageObservationFileSafe(os.FileInfo) bool                      { return false }
func openStageObservationRegular(*os.Root, string) (*os.File, error) { return nil, errSkillStageTarget }
