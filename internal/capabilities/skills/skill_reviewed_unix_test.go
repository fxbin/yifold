//go:build !windows

package skills

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReviewedSkillRejectsFIFOAndSpecialMode(t *testing.T) {
	source := reviewedSkillFixture(t)
	expected := reviewedMustReview(t, source)
	path := filepath.Join(source, "fifo")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if actual, err := ReviewSkillSource(source, testPackageView); err == nil || actual != (ReviewedSkillPackage{}) {
		t.Fatal("FIFO 被当作普通资源读取", actual, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	resource := filepath.Join(source, "references", "resource.txt")
	if err := os.Chmod(resource, 0600|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	if actual, err := ReviewSkillSource(source, testPackageView); err == nil || actual != (ReviewedSkillPackage{}) {
		t.Fatal("特权位资源被审阅", actual, err)
	}
	store := reviewedTestStore(t, reviewedStoreRoot(t), testPackageView)
	if _, err := store.InstallReviewedDisabled(source, expected.PackageDigest, reviewedCheckName); err == nil {
		t.Fatal("特权位资源被发布")
	}
	reviewedAssertAbsent(t, store.Root, expected.Name)
}
