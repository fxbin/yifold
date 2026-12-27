package skills

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrReviewedSkillInstallUnsupported 表示此平台未提供已验证的固定目录独占发布。
var ErrReviewedSkillInstallUnsupported = errors.New("reviewed disabled skill installation is unavailable on this platform; read-only package review is still supported")

// publishReviewedSkillDirectory 使用已固定的同一目录描述符和原子不替换重命名。
func publishReviewedSkillDirectory(root *os.Root, stage, name string, rename func(fd int, old, new string) error) (bool, error) {
	if root == nil || !strings.HasPrefix(stage, ".skill-reviewed-") || filepath.Base(stage) != stage || !ValidSkillName(name) || rename == nil {
		return false, errors.New("invalid reviewed skill publication")
	}
	identity, err := root.Stat(".")
	if err != nil || !identity.IsDir() {
		return false, errors.New("reviewed publication root unavailable")
	}
	dir, err := root.Open(".")
	if err != nil {
		return false, err
	}
	info, err := dir.Stat()
	if err != nil || !info.IsDir() || !os.SameFile(identity, info) {
		_ = dir.Close()
		return false, errors.New("reviewed publication root changed")
	}
	err = rename(int(dir.Fd()), stage, name)
	// syscall 成功但 close 失败时，调用方仍必须按已经发布的未知结果处理。
	return err == nil, errors.Join(err, dir.Close())
}
