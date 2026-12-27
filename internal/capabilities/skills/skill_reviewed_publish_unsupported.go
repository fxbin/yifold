//go:build !darwin && !linux

package skills

import "os"

func reviewedSkillPublicationSupported() bool { return false }

// 未独立验证不可替换的固定目录发布之前，不使用会覆盖已有目录的兼容替代。
func publishReviewedSkillNoReplace(_ *os.Root, _, _ string) (bool, error) {
	return false, ErrReviewedSkillInstallUnsupported
}
