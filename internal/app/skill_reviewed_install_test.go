// [INPUT]: 真实隔离文件系统和仅合成的 coding 配置。
// [OUTPUT]: 验证精确工作区安装、全部配置发现根的同名与别名拒绝。
// [POS]: App 的组合根安全回归；不运行技能、模型或外部命令。

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

type reviewedSkillAppFixture struct {
	workspace, home, extra, source string
	cfg                            config.Config
	review                         skills.ReviewedSkillPackage
	calls                          int
	svc                            Service
}

func newReviewedSkillAppFixture(t *testing.T) *reviewedSkillAppFixture {
	t.Helper()
	canonicalTemp := func() string {
		path, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	f := &reviewedSkillAppFixture{workspace: canonicalTemp(), home: canonicalTemp(), extra: canonicalTemp()}
	t.Setenv("HOME", f.home)
	t.Setenv("USERPROFILE", f.home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(f.home, "xdg"))
	f.source = filepath.Join(f.workspace, "skill-drafts", "fixture-skill")
	if err := os.MkdirAll(f.source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.source, "SKILL.md"), []byte("---\nname: fixture-skill\ndescription: 合成候选\ndisable-model-invocation: true\nuser-invocable: true\n---\n先核验使用方式。\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.cfg = config.Defaults()
	f.cfg.Provider.BaseURL = "https://provider.test/v1"
	f.cfg.Provider.Model = "synthetic"
	f.cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	f.cfg.Skills = &config.SkillsConfig{Enabled: true, Shared: true, Skillshare: true, ExtraDirs: []string{f.extra}}
	if err := config.Validate(f.cfg); err != nil {
		t.Fatal(err)
	}
	f.svc = Service{NewProvider: func(config.Config) (ports.Provider, error) { f.calls++; return nil, errors.New("forbidden model call") }}
	var err error
	f.review, err = f.svc.ReviewSkillSourcePackage(context.Background(), f.source)
	if err != nil || f.review.Name != "fixture-skill" || f.review.PackageFiles != 1 || f.review.PackageBytes <= 0 {
		t.Fatalf("source review failed: %+v %v", f.review, err)
	}
	return f
}

func TestReviewedWorkspaceSkillInstallDisabledExactPackage(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	receipt, err := f.svc.InstallReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.source, f.review.PackageDigest)
	if err != nil || receipt != f.review {
		t.Fatalf("installation receipt mismatch: %+v %v", receipt, err)
	}
	installed := filepath.Join(f.workspace, ".agent", "skills", f.review.Name)
	original, err := os.ReadFile(filepath.Join(f.source, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(installed, "SKILL.md"))
	if err != nil || string(got) != string(original) {
		t.Fatalf("installed different package: %v", err)
	}
	marker, err := os.Lstat(filepath.Join(installed, ".yifold-disabled"))
	if err != nil || !marker.Mode().IsRegular() || marker.Size() != 0 {
		t.Fatalf("missing disabled marker: %v", err)
	}
	catalog, err := f.svc.SkillsWithConfig(f.workspace, *f.cfg.Skills)
	if err != nil || len(catalog.Entries()) != 1 || !catalog.Entries()[0].Disabled || catalog.Entries()[0].Scope != "workspace" {
		t.Fatalf("installed skill not disabled: %v", err)
	}
	tool := &skills.Skill{Catalog: catalog}
	tool.PrepareSkills("$fixture-skill 明确使用")
	if result := tool.Execute(ctx, []byte(`{"name":"fixture-skill"}`)); result.OK || result.Code != skills.CodeSkillUnavailable {
		t.Fatal("disabled skill was usable")
	}
	if receipt, err := f.svc.InstallReviewedWorkspaceSkill(ctx, f.workspace, f.cfg, f.source, f.review.PackageDigest); err == nil || receipt != (skills.ReviewedSkillPackage{}) {
		t.Fatal("reviewed install unexpectedly replaced same name")
	}
	if again, err := os.ReadFile(filepath.Join(installed, "SKILL.md")); err != nil || string(again) != string(original) {
		t.Fatal("duplicate changed installed bytes")
	}
	if _, err := os.Stat(filepath.Join(f.home, ".yifold")); !os.IsNotExist(err) || f.calls != 0 {
		t.Fatal("user root or model unexpectedly used")
	}
}

func TestReviewedWorkspaceSkillInstallRejectsConfirmedRootConflicts(t *testing.T) {
	for _, which := range []string{"workspace-shared", "user", "user-shared", "skillshare", "external-disabled", "external-symlink", "configured-file", "configured-alias", "duplicate-root", "candidate-in-root", "workspace-alias", "disabled-config", "wrong-digest"} {
		t.Run(which, func(t *testing.T) {
			f := newReviewedSkillAppFixture(t)
			var path string
			originalConflict := "unknown original bytes"
			switch which {
			case "workspace-shared":
				path = filepath.Join(f.workspace, ".agents", "skills")
			case "user":
				path = filepath.Join(f.home, ".yifold", "skills")
				originalConflict = "---\nname: fixture-skill\ndescription: 已有活动技能\n---\n不能被停用安装遮蔽。\n"
			case "user-shared":
				path = filepath.Join(f.home, ".agents", "skills")
			case "skillshare":
				path = filepath.Join(f.home, ".config", "skillshare", "skills")
			case "external-disabled":
				path = f.extra
			case "external-symlink":
				if err := os.Symlink(filepath.Join(f.extra, "missing"), filepath.Join(f.extra, f.review.Name)); err != nil {
					t.Fatal(err)
				}
			case "configured-file":
				file := filepath.Join(f.workspace, "not-directory")
				if err := os.WriteFile(file, nil, 0600); err != nil {
					t.Fatal(err)
				}
				f.cfg.Skills.ExtraDirs = append(f.cfg.Skills.ExtraDirs, file)
			case "configured-alias":
				link := filepath.Join(f.workspace, "alias")
				if err := os.Symlink(f.extra, link); err != nil {
					t.Fatal(err)
				}
				f.cfg.Skills.ExtraDirs = append(f.cfg.Skills.ExtraDirs, link)
			case "duplicate-root":
				f.cfg.Skills.ExtraDirs = append(f.cfg.Skills.ExtraDirs, f.extra)
			case "candidate-in-root":
				f.cfg.Skills.ExtraDirs = append(f.cfg.Skills.ExtraDirs, filepath.Dir(f.source))
			case "workspace-alias":
				if err := os.Symlink(f.extra, filepath.Join(f.workspace, ".agent")); err != nil {
					t.Fatal(err)
				}
			case "disabled-config":
				f.cfg.Skills = nil
			case "wrong-digest":
				f.review.PackageDigest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
			}
			if path != "" {
				occupied := filepath.Join(path, f.review.Name)
				if err := os.MkdirAll(occupied, 0700); err != nil {
					t.Fatal(err)
				}
				// 损坏或停用的同名项同样占名；不得打开其正文或安装更高优先级项。
				if err := os.WriteFile(filepath.Join(occupied, "SKILL.md"), []byte(originalConflict), 0600); err != nil {
					t.Fatal(err)
				}
				if which == "external-disabled" {
					if err := os.WriteFile(filepath.Join(occupied, ".yifold-disabled"), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if which == "user" {
				before, e := f.svc.SkillsWithConfig(f.workspace, *f.cfg.Skills)
				if e != nil || len(before.Entries()) != 1 || before.Entries()[0].Disabled || before.Entries()[0].Scope != "user" {
					t.Fatal("active lower-root fixture not visible", e)
				}
			}
			receipt, err := f.svc.InstallReviewedWorkspaceSkill(context.Background(), f.workspace, f.cfg, f.source, f.review.PackageDigest)
			if err == nil || receipt != (skills.ReviewedSkillPackage{}) || f.calls != 0 {
				t.Fatalf("conflict admitted: %+v %v", receipt, err)
			}
			if _, err := os.Lstat(filepath.Join(f.workspace, ".agent", "skills")); !os.IsNotExist(err) {
				t.Fatalf("unexpected destination creation: %v", err)
			}
			if path != "" {
				got, err := os.ReadFile(filepath.Join(path, f.review.Name, "SKILL.md"))
				if err != nil || string(got) != originalConflict {
					t.Fatal("original conflict changed")
				}
			}
		})
	}
}
