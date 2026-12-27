// [INPUT]: B56 已隔离安装的原工作区合成技能。
// [OUTPUT]: 验证原包冷读、精确一次启用和拒绝错误包、冲突及异常锁。
// [POS]: App 现有目录与锁组合的物理回归；不启动模型或技能命令。

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func installReviewedEnableFixture(t *testing.T) *reviewedSkillAppFixture {
	t.Helper()
	f := newReviewedSkillAppFixture(t)
	got, err := f.svc.InstallReviewedWorkspaceSkill(context.Background(), f.workspace, f.cfg, f.source, f.review.PackageDigest)
	if err != nil || got != f.review {
		t.Fatalf("cannot install original disabled fixture: %+v %v", got, err)
	}
	return f
}

func TestReviewedWorkspaceSkillReadAndEnableExact(t *testing.T) {
	f := installReviewedEnableFixture(t)
	ctx := context.Background()
	root := filepath.Join(f.workspace, ".agent", "skills")
	installed := filepath.Join(root, f.review.Name)
	marker := filepath.Join(installed, ".yifold-disabled")
	lockName := filepath.Join(root, ".yifold-skills.lock")
	read := func(expectedEnabled bool) {
		t.Helper()
		got, err := f.svc.ReadReviewedWorkspaceSkill(ctx, f.workspace, f.review.Name)
		if err != nil || got.ReviewedSkillPackage != f.review || got.Enabled != expectedEnabled {
			t.Fatalf("wrong exact cold state: %+v %v", got, err)
		}
	}
	read(false)
	lockBefore, err := os.Lstat(lockName)
	if err != nil {
		t.Fatal(err)
	}
	packageBefore, err := os.Lstat(installed)
	if err != nil {
		t.Fatal(err)
	}
	bodyBefore, err := os.ReadFile(filepath.Join(installed, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	// 配置发生同名冲突不会改变原包冷读，也不能关闭其原停用保护。
	userSkill := filepath.Join(f.home, ".yifold", "skills", f.review.Name)
	if err := os.MkdirAll(userSkill, 0700); err != nil {
		t.Fatal(err)
	}
	lower := []byte("---\nname: fixture-skill\ndescription: later lower-root skill\n---\n原低优先级技能。\n")
	if err := os.WriteFile(filepath.Join(userSkill, "SKILL.md"), lower, 0600); err != nil {
		t.Fatal(err)
	}
	read(false)
	if got, err := f.svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.review.Name, f.review.PackageDigest); err == nil || got != (skills.ReviewedSkillPackage{}) {
		t.Fatal("same-name lower-root conflict unexpectedly enabled")
	}
	read(false)
	if got, err := os.ReadFile(filepath.Join(userSkill, "SKILL.md")); err != nil || string(got) != string(lower) {
		t.Fatal("lower root changed")
	}
	// 仅移除本测试创建的冲突候选；之后仍需要原明确摘要启用。
	if err := os.Remove(filepath.Join(userSkill, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(userSkill); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.review.Name, f.review.PackageDigest)
	if err != nil || got != f.review {
		t.Fatalf("exact enable failed: %+v %v", got, err)
	}
	read(true)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatal("original marker was not removed", err)
	}
	if current, err := os.Lstat(lockName); err != nil || !os.SameFile(lockBefore, current) {
		t.Fatal("enable replaced original lock")
	}
	if current, err := os.Lstat(installed); err != nil || !os.SameFile(packageBefore, current) {
		t.Fatal("enable replaced original package")
	}
	if body, err := os.ReadFile(filepath.Join(installed, "SKILL.md")); err != nil || string(body) != string(bodyBefore) {
		t.Fatal("enable changed skill body")
	}
	if got, err := f.svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.review.Name, f.review.PackageDigest); err == nil || got != (skills.ReviewedSkillPackage{}) {
		t.Fatal("repeat was misreported as a new enable")
	}
	read(true)
	cat, err := f.svc.SkillsWithConfig(f.workspace, *f.cfg.Skills)
	if err != nil || len(cat.Entries()) != 1 || cat.Entries()[0].Disabled {
		t.Fatal("enabled original not visible", err)
	}
	tool := &skills.Skill{Catalog: cat}
	if tool.Execute(ctx, []byte(`{"name":"fixture-skill"}`)).OK {
		t.Fatal("enable unexpectedly changed manual-only policy")
	}
	tool.PrepareSkills("$fixture-skill 明确使用")
	if !tool.Execute(ctx, []byte(`{"name":"fixture-skill"}`)).OK || f.calls != 0 {
		t.Fatal("explicit skill read failed or invoked model")
	}
}

func TestReviewedWorkspaceSkillEnableRejectsDriftAndMissingLocks(t *testing.T) {
	for _, which := range []string{"wrong-digest", "changed-body", "disabled-config", "missing-lock", "held-lock", "linked-lock", "missing-package", "missing-root", "invalid-name"} {
		t.Run(which, func(t *testing.T) {
			f := newReviewedSkillAppFixture(t)
			ctx := context.Background()
			root := filepath.Join(f.workspace, ".agent", "skills")
			installed := filepath.Join(root, f.review.Name)
			marker := filepath.Join(installed, ".yifold-disabled")
			lockName := filepath.Join(root, ".yifold-skills.lock")
			if which != "missing-root" {
				if got, err := f.svc.InstallReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.source, f.review.PackageDigest); err != nil || got != f.review {
					t.Fatal(err)
				}
			}
			name, digest := f.review.Name, f.review.PackageDigest
			switch which {
			case "wrong-digest":
				digest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
			case "changed-body":
				if err := os.WriteFile(filepath.Join(installed, "SKILL.md"), []byte("---\nname: fixture-skill\ndescription: 合成候选\n---\n另一个合法正文。\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "disabled-config":
				f.cfg.Skills = nil
			case "missing-lock":
				if err := os.Rename(lockName, lockName+".saved"); err != nil {
					t.Fatal(err)
				}
			case "held-lock":
				before, err := os.Lstat(lockName)
				if err != nil {
					t.Fatal(err)
				}
				guard, err := lock.AcquireExistingPinned(lockName, before)
				if err != nil {
					t.Fatal(err)
				}
				defer guard.Release()
			case "linked-lock":
				if err := os.Rename(lockName, lockName+".saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(lockName+".saved", lockName); err != nil {
					t.Fatal(err)
				}
			case "missing-package":
				if err := os.Rename(installed, installed+"-archived"); err != nil {
					t.Fatal(err)
				}
			case "invalid-name":
				name = "../fixture-skill"
			}
			got, err := f.svc.EnableReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, name, digest)
			if err == nil || got != (skills.ReviewedSkillPackage{}) || f.calls != 0 {
				t.Fatalf("unsafe enable succeeded: %+v %v", got, err)
			}
			cold, stateErr := f.svc.ReadReviewedWorkspaceSkill(ctx, f.workspace, name)
			switch which {
			case "wrong-digest", "disabled-config":
				if stateErr != nil || cold.Enabled || cold.ReviewedSkillPackage != f.review {
					t.Fatalf("controlled cold read failed: %+v %v", cold, stateErr)
				}
			case "changed-body":
				if stateErr != nil || cold.Enabled || cold.PackageDigest == f.review.PackageDigest {
					t.Fatalf("cold read hid changed package: %+v %v", cold, stateErr)
				}
			default:
				if stateErr == nil || cold != (ReviewedWorkspaceSkillState{}) {
					t.Fatalf("unsafe incorrect state: %+v %v", cold, stateErr)
				}
			}
			switch which {
			case "missing-root":
				if _, err := os.Lstat(root); !os.IsNotExist(err) {
					t.Fatal("missing root was created")
				}
			case "missing-lock":
				if _, err := os.Lstat(lockName); !os.IsNotExist(err) {
					t.Fatal("missing lock was created")
				}
			case "missing-package":
				if _, err := os.Lstat(installed); !os.IsNotExist(err) {
					t.Fatal("archived package was recreated")
				}
			default:
				if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
					t.Fatal("original disabled protection changed")
				}
			}
		})
	}
}
