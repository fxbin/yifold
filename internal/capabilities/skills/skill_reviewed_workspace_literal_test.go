//go:build darwin || linux

package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

const reviewedWorkspaceLiteralFixtureName = "literal-fixture"

func reviewedWorkspaceLiteralFixture(t *testing.T) (workspace string, workspaceInfo os.FileInfo, packagePath string, packageInfo os.FileInfo) {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	packagePath = filepath.Join(workspace, ".agent", "skills", reviewedWorkspaceLiteralFixtureName)
	reviewedCandidateMust(t, os.MkdirAll(packagePath, 0700))
	workspaceInfo, err = os.Lstat(workspace)
	reviewedCandidateMust(t, err)
	packageInfo, err = os.Lstat(packagePath)
	reviewedCandidateMust(t, err)
	return
}

func TestVerifyReviewedWorkspaceSkillLiteralMetadataOnly(t *testing.T) {
	workspace, workspaceInfo, pkg, pkgInfo := reviewedWorkspaceLiteralFixture(t)
	// 根与其它包及所选包正文都可含此处绝不能打开的特殊节点；本函数只查目录身份。
	// 真正有效载荷与禁用标记仍由 B57 锁内校验。
	reviewedCandidateMust(t, syscall.Mkfifo(filepath.Join(workspace, "unrelated"), 0600))
	reviewedCandidateMust(t, os.Mkdir(filepath.Join(filepath.Dir(pkg), "other"), 0700))
	reviewedCandidateMust(t, syscall.Mkfifo(filepath.Join(filepath.Dir(pkg), "other", "SKILL.md"), 0600))
	reviewedCandidateMust(t, syscall.Mkfifo(filepath.Join(pkg, "SKILL.md"), 0600))
	if !VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, pkgInfo) {
		t.Fatal("metadata-only original literal directory identity not recognized")
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(pkg), ".yifold-skills.lock")); !os.IsNotExist(err) {
		t.Fatalf("literal metadata check created a lock: %v", err)
	}
	foreignInfo, err := os.Lstat(t.TempDir())
	reviewedCandidateMust(t, err)
	if VerifyReviewedWorkspaceSkillLiteral(workspace, foreignInfo, reviewedWorkspaceLiteralFixtureName, pkgInfo) ||
		VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, foreignInfo) ||
		VerifyReviewedWorkspaceSkillLiteral(workspace, nil, reviewedWorkspaceLiteralFixtureName, pkgInfo) ||
		VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, nil) ||
		VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, "../literal-fixture", pkgInfo) {
		t.Fatal("invalid original workspace, package, name or nil identity accepted")
	}
}

func TestVerifyReviewedWorkspaceSkillLiteralRejectsActualCaseAliases(t *testing.T) {
	for _, level := range []string{"agent", "skills", "package"} {
		t.Run(level, func(t *testing.T) {
			workspace, workspaceInfo, pkg, pkgInfo := reviewedWorkspaceLiteralFixture(t)
			var original, alias string
			switch level {
			case "agent":
				original, alias = filepath.Join(workspace, ".agent"), filepath.Join(workspace, ".AGENT")
			case "skills":
				original, alias = filepath.Join(workspace, ".agent", "skills"), filepath.Join(workspace, ".agent", "Skills")
			case "package":
				original, alias = pkg, filepath.Join(filepath.Dir(pkg), "Literal-Fixture")
			}
			info, err := os.Lstat(original)
			reviewedCandidateMust(t, err)
			temp := filepath.Join(filepath.Dir(original), ".retained-case-original")
			reviewedCandidateMust(t, os.Rename(original, temp))
			reviewedCandidateMust(t, os.Rename(temp, alias))
			moved, err := os.Lstat(alias)
			reviewedCandidateMust(t, err)
			if !os.SameFile(info, moved) {
				t.Fatal("case-only fixture unexpectedly replaced directory inode")
			}
			if old, err := os.Lstat(original); err == nil && os.SameFile(old, moved) {
				t.Logf("actual case-insensitive lookup resolves original expected path to same differently-cased inode (%s)", level)
			} else {
				t.Logf("filesystem lookup distinguishes actual case-only alias (%s)", level)
			}
			if VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, pkgInfo) {
				t.Fatalf("actual differently cased %s alias accepted", level)
			}
		})
	}
}

func TestVerifyReviewedWorkspaceSkillLiteralRejectsReplacementAndLimit(t *testing.T) {
	t.Run("same-name-new-inode", func(t *testing.T) {
		workspace, workspaceInfo, pkg, pkgInfo := reviewedWorkspaceLiteralFixture(t)
		old := filepath.Join(filepath.Dir(pkg), "held-original")
		reviewedCandidateMust(t, os.Rename(pkg, old))
		reviewedCandidateMust(t, os.Mkdir(pkg, 0700))
		current, err := os.Lstat(pkg)
		reviewedCandidateMust(t, err)
		if os.SameFile(current, pkgInfo) ||
			VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, pkgInfo) ||
			!VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, current) {
			t.Fatal("current path with different literal inode misidentified as original")
		}
	})
	t.Run("symlink-ancestor", func(t *testing.T) {
		workspace, workspaceInfo, _, pkgInfo := reviewedWorkspaceLiteralFixture(t)
		agent := filepath.Join(workspace, ".agent")
		moved := filepath.Join(t.TempDir(), "moved")
		reviewedCandidateMust(t, os.Rename(agent, moved))
		reviewedCandidateMust(t, os.Symlink(moved, agent))
		if VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, pkgInfo) {
			t.Fatal("same original inode through external ancestor alias accepted")
		}
	})
	t.Run("bounded-metadata", func(t *testing.T) {
		workspace, workspaceInfo, pkg, pkgInfo := reviewedWorkspaceLiteralFixture(t)
		parent := filepath.Dir(pkg)
		for i := 0; i < SkillMaxPackageEntries-1; i++ {
			reviewedCandidateMust(t, os.Mkdir(filepath.Join(parent, fmt.Sprintf("other-%04d", i)), 0700))
		}
		if !VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, pkgInfo) {
			t.Fatal("literal parent exact bound rejected")
		}
		reviewedCandidateMust(t, os.Mkdir(filepath.Join(parent, "over-bound"), 0700))
		if VerifyReviewedWorkspaceSkillLiteral(workspace, workspaceInfo, reviewedWorkspaceLiteralFixtureName, pkgInfo) {
			t.Fatal("literal parent over bound accepted")
		}
	})
}
