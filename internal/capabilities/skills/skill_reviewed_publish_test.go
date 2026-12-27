package skills

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 非协作进程在最终检查后抢先创建空目录：不能把它误当作可替换目标。
func TestReviewedSkillPublishNoReplacePhysical(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir(".skill-reviewed-stage", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("existing-skill", 0700); err != nil {
		t.Fatal(err)
	}
	stageBefore, err := root.Lstat(".skill-reviewed-stage")
	if err != nil {
		t.Fatal(err)
	}
	destBefore, err := root.Lstat("existing-skill")
	if err != nil {
		t.Fatal(err)
	}
	published, publishErr := publishReviewedSkillNoReplace(root, ".skill-reviewed-stage", "existing-skill")
	destAfter, destErr := root.Lstat("existing-skill")
	stageAfter, stageErr := root.Lstat(".skill-reviewed-stage")
	sameDest := destErr == nil && os.SameFile(destBefore, destAfter)
	sameStage := stageErr == nil && os.SameFile(stageBefore, stageAfter)
	t.Logf("actual conflicting directory: published=%t err=%v same_destination_inode=%t same_stage_inode=%t", published, publishErr, sameDest, sameStage)
	if published || publishErr == nil || !sameDest || !sameStage {
		t.Fatal("原实际空目标目录不能被替换")
	}
	published, err = publishReviewedSkillNoReplace(root, ".skill-reviewed-stage", "new-skill")
	if !reviewedSkillPublicationSupported() {
		if published || !errors.Is(err, ErrReviewedSkillInstallUnsupported) {
			t.Fatal("未支持平台不能改用替换发布", published, err)
		}
		if _, err := root.Lstat("new-skill"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("未支持平台发布了候选", err)
		}
		return
	}
	if err != nil || !published {
		t.Fatal("原新目标的独占发布失败", published, err)
	}
	actual, err := root.Lstat("new-skill")
	if err != nil || !os.SameFile(stageBefore, actual) {
		t.Fatal("发布后原stage身份不一致", err)
	}
	if _, err := root.Lstat(".skill-reviewed-stage"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("独占发布留下暂存名称", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "existing-skill")); err != nil {
		t.Fatal("旧空目录被删除", err)
	}
}
