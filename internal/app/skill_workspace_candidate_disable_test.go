package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/config"
)

// 真实隔离原包和同摘要外部替身；停用只新增原标记，绝不重选工作区或调用模型。
func TestWorkspaceSkillCandidateDisableExactOriginal(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	container, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.workspace = filepath.Join(container, "workspace")
	if err := os.Mkdir(f.workspace, 0700); err != nil {
		t.Fatal(err)
	}
	install := func(workspace string) {
		t.Helper()
		if got, err := f.svc.InstallReviewedWorkspaceSkill(ctx, workspace, f.cfg, f.source, f.review.PackageDigest); err != nil || got != f.review {
			t.Fatal("fixture install", err)
		}
		if got, err := f.svc.EnableReviewedWorkspaceSkill(ctx, workspace, f.cfg, f.review.Name, f.review.PackageDigest); err != nil || got != f.review {
			t.Fatal("fixture enable", err)
		}
	}
	install(f.workspace)
	hash, err := WorkspaceHash(f.workspace, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	expected := WorkspaceSkillCandidateInstallSelection{WorkspaceHash: hash, Name: f.review.Name, PackageDigest: f.review.PackageDigest, PackageFiles: f.review.PackageFiles, PackageBytes: f.review.PackageBytes}
	target := filepath.Join(f.workspace, ".agent", "skills", expected.Name)
	marker := filepath.Join(target, ".yifold-disabled")
	bodyPath := filepath.Join(target, "SKILL.md")
	lockPath := filepath.Join(filepath.Dir(target), ".yifold-skills.lock")
	read := func(path string) []byte {
		t.Helper()
		v, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	stat := func(path string) os.FileInfo {
		t.Helper()
		v, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	absent := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected marker or lock", err)
		}
	}
	originalBody, originalLock := stat(bodyPath), stat(lockPath)
	raw := read(bodyPath)
	if string(raw) != string(read(filepath.Join(f.source, "SKILL.md"))) {
		t.Fatal("fixture body drift")
	}
	cold := func(want bool) {
		t.Helper()
		v, err := f.svc.ReadWorkspaceSkillCandidateInstall(ctx, f.workspace, expected.WorkspaceHash, expected.Name, expected.PackageDigest)
		if err != nil || v.Status != "present" || v.Enabled == nil || *v.Enabled != want || v.PackageFiles != expected.PackageFiles || v.PackageBytes != expected.PackageBytes {
			t.Fatal("cold original state differs", err)
		}
	}
	deny := func(q WorkspaceSkillCandidateInstallSelection) {
		t.Helper()
		if got, err := f.svc.DisableWorkspaceSkillCandidate(ctx, f.workspace, q); err == nil || got != (WorkspaceSkillCandidateInstallSelection{}) {
			t.Fatal("invalid disable reported success", err)
		}
	}
	cold(true)
	for _, change := range []func(*WorkspaceSkillCandidateInstallSelection){
		func(v *WorkspaceSkillCandidateInstallSelection) {
			v.WorkspaceHash = "sha256:" + strings.Repeat("a", 64)
		},
		func(v *WorkspaceSkillCandidateInstallSelection) {
			v.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		},
		func(v *WorkspaceSkillCandidateInstallSelection) { v.PackageFiles++ },
		func(v *WorkspaceSkillCandidateInstallSelection) { v.PackageBytes++ },
		func(v *WorkspaceSkillCandidateInstallSelection) { v.Name = "../other" },
	} {
		v := expected
		change(&v)
		deny(v)
		absent(marker)
	}
	if err := os.WriteFile(bodyPath, append(append([]byte(nil), raw...), []byte("drift\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	deny(expected)
	absent(marker)
	if err := os.WriteFile(bodyPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	heldLock := lockPath + ".held"
	if err := os.Rename(lockPath, heldLock); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if err := os.Rename(heldLock, lockPath); err != nil {
				t.Fatal(err)
			}
		}()
		deny(expected)
		absent(lockPath)
		absent(marker)
	}()

	// 大小写别名在不区分大小写的卷上也不可作为原 native 路径。
	agent := filepath.Join(f.workspace, ".agent")
	temporary := filepath.Join(f.workspace, "native-dir-held")
	alias := filepath.Join(f.workspace, ".Agent")
	if err := os.Rename(agent, temporary); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temporary, alias); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if err := os.Rename(alias, temporary); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(temporary, agent); err != nil {
				t.Fatal(err)
			}
		}()
		deny(expected)
		absent(filepath.Join(alias, "skills", expected.Name, ".yifold-disabled"))
	}()

	// 原已固定包和同摘要外部启用包；替换中间祖先后，绝不能向外部发布标记。
	original, err := f.svc.reviewedExistingWorkspaceSkill(f.workspace, expected.Name)
	if err != nil || !reviewedWorkspaceCandidateEnableSelectionCurrent(f.workspace, original) {
		t.Fatal("capture original", err)
	}
	outsideRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(outsideRoot, "workspace")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	install(outside)
	decoy := filepath.Join(outside, ".agent", "skills", expected.Name)
	outsideBody := stat(filepath.Join(decoy, "SKILL.md"))
	outsideMarker := filepath.Join(decoy, ".yifold-disabled")
	moved := container + ".held-original"
	if err := os.Rename(container, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideRoot, container); err != nil {
		_ = os.Rename(moved, container)
		t.Fatal(err)
	}
	func() {
		defer func() {
			if err := os.Remove(container); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(moved, container); err != nil {
				t.Fatal(err)
			}
		}()
		if got, err := disableOriginalWorkspaceCandidate(ctx, f.workspace, expected, original); err == nil || got != (WorkspaceSkillCandidateInstallSelection{}) {
			t.Fatal("pinned native disable targeted outside")
		}
		absent(outsideMarker)
		absent(filepath.Join(moved, "workspace", ".agent", "skills", expected.Name, ".yifold-disabled"))
	}()

	// 低优先同名包和损坏配置不应阻止撤回精确本地包；Catalog 的 seen-before-disabled
	// 保留 workspace 优先级，不自动启用下层。同一密钥/模型配置不需要读取。
	lower := filepath.Join(f.extra, expected.Name)
	if err := os.Mkdir(lower, 0700); err != nil {
		t.Fatal(err)
	}
	lowerPath := filepath.Join(lower, "SKILL.md")
	if err := os.WriteFile(lowerPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	lowerInfo := stat(lowerPath)
	invalidConfig := filepath.Join(f.workspace, ".agent", "config.yaml")
	if err := os.WriteFile(invalidConfig, []byte("skills: [malformed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cold(true)
	if got, err := f.svc.DisableWorkspaceSkillCandidate(ctx, f.workspace, expected); err != nil || got != expected {
		t.Fatalf("explicit original local withdrawal failed: %+v %v", got, err)
	}
	created := stat(marker)
	if !created.Mode().IsRegular() || created.Mode().Perm() != 0600 || created.Size() != 0 {
		t.Fatal("invalid original disabled marker")
	}
	cold(false)
	deny(expected)
	if !os.SameFile(created, stat(marker)) || !os.SameFile(originalBody, stat(bodyPath)) || !os.SameFile(originalLock, stat(lockPath)) ||
		!os.SameFile(lowerInfo, stat(lowerPath)) || !os.SameFile(outsideBody, stat(filepath.Join(decoy, "SKILL.md"))) ||
		string(read(bodyPath)) != string(raw) || string(read(lowerPath)) != string(raw) || string(read(filepath.Join(decoy, "SKILL.md"))) != string(raw) ||
		string(read(invalidConfig)) != "skills: [malformed\n" || f.calls != 0 {
		t.Fatal("local disable changed other payload, root, config or provider")
	}
	absent(filepath.Join(lower, ".yifold-disabled"))
	absent(outsideMarker)
	catalog, err := f.svc.SkillsWithConfig(f.workspace, *f.cfg.Skills)
	if err != nil || len(catalog.Entries()) != 1 || catalog.Entries()[0].Scope != "workspace" || !catalog.Entries()[0].Disabled {
		t.Fatal("disabled original exposed lower-root fallback", err)
	}
}
