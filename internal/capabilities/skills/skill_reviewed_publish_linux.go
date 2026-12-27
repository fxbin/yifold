//go:build linux

package skills

import (
	"os"

	"golang.org/x/sys/unix"
)

func reviewedSkillPublicationSupported() bool { return true }

func publishReviewedSkillNoReplace(root *os.Root, stage, name string) (bool, error) {
	return publishReviewedSkillDirectory(root, stage, name, func(fd int, old, new string) error {
		return unix.Renameat2(fd, old, fd, new, unix.RENAME_NOREPLACE)
	})
}
