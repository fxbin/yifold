// [INPUT]: 隔离工作区中一个未安装的合成技能候选及所有显式配置的只读发现根。
// [OUTPUT]: 验证候选不被发现、显式安装范围及候选改写不能覆盖已安装版本。
// [POS]: App 真实文件系统组合层回归，不启动 Provider 或执行技能指令。

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

func TestSkillAcquisitionCandidateCannotReplaceInstalledWorkspaceVersion(t *testing.T) {
	home, workspace, extra := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg-config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "xdg-data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "xdg-state"))
	const name = "fixture-local-query"
	originalBody := "先核对工具帮助，再按实际参数查询。"
	prefix := "---\nname: " + name + "\ndescription: 合成查询工具用法\ndisable-model-invocation: true\nuser-invocable: true\n---\n"
	original := prefix + originalBody + "\n"
	candidate := filepath.Join(workspace, "skill-drafts", name)
	candidatePath := filepath.Join(candidate, "SKILL.md")
	otherRoots := []string{filepath.Join(workspace, ".agents", "skills"), filepath.Join(home, ".agents", "skills"), filepath.Join(home, ".config", "skillshare", "skills"), extra}
	for _, root := range append(otherRoots, candidate) {
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(candidatePath, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	service := Service{}
	cfg := config.Defaults()
	cfg.Skills = &config.SkillsConfig{Enabled: true, Shared: true, Skillshare: true, ExtraDirs: []string{extra}}
	ctx := context.Background()
	installRoot := filepath.Join(workspace, ".agent", "skills")
	userRoot := filepath.Join(home, ".yifold")
	assertOtherRootsUntouched := func() {
		t.Helper()
		for _, root := range otherRoots {
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 0 {
				t.Fatalf("unexpected change to independent skill root: count=%d err=%v", len(entries), err)
			}
		}
		if _, err := os.Stat(userRoot); !os.IsNotExist(err) {
			t.Fatalf("unexpected user root creation: %v", err)
		}
	}
	inspect, err := service.InspectSkillSource(ctx, candidate)
	if err != nil || inspect.Name != name || !inspect.ManualOnlyHint || inspect.DeclaredUserInvocable == nil || !*inspect.DeclaredUserInvocable || inspect.PackageFiles != 1 || inspect.PackageBytes != int64(len(original)) {
		t.Fatalf("incorrect source inspection: %+v %v", inspect, err)
	}
	before, err := service.configuredSkillTool(workspace, cfg)
	if err != nil || before == nil || len(before.Catalog.Entries()) != 0 {
		t.Fatalf("candidate unexpectedly discovered: %v", err)
	}
	args := json.RawMessage(`{"name":"fixture-local-query"}`)
	before.PrepareSkills("$" + name + " 用户明确使用")
	if before.Execute(ctx, args).Code != skills.CodeSkillUnavailable {
		t.Fatal("uninstalled candidate could be used")
	}
	if _, err := os.Stat(installRoot); !os.IsNotExist(err) {
		t.Fatalf("inspection unexpectedly created install root: %v", err)
	}
	assertOtherRootsUntouched()
	store, err := service.SkillStoreFor(workspace, "workspace")
	if err != nil {
		t.Fatal(err)
	}
	if installed, err := store.Install(candidate); err != nil || installed != name {
		t.Fatalf("explicit installation failed: %s %v", installed, err)
	}
	installedPath := filepath.Join(installRoot, name, "SKILL.md")
	initial, err := os.ReadFile(installedPath)
	if err != nil || string(initial) != original {
		t.Fatalf("installation did not copy exact reviewed bytes: %v", err)
	}
	// 安装前已创建的工具视图不会隐式发现后来安装的版本。
	if before.Execute(ctx, args).Code != skills.CodeSkillUnavailable {
		t.Fatal("older tool view implicitly changed")
	}
	load := func() contract.SkillContent {
		t.Helper()
		tool, err := service.configuredSkillTool(workspace, cfg)
		if err != nil || tool == nil || len(tool.Catalog.Entries()) != 1 {
			t.Fatalf("workspace installation not uniquely discovered: %v", err)
		}
		tool.PrepareSkills("仅引用说明 $" + name)
		if strings.Contains(tool.Spec().Description, name) || tool.Execute(ctx, args).Code != skills.CodeSkillUnavailable {
			t.Fatal("incidental reference unlocked manual-only skill")
		}
		tool.PrepareSkills("$" + name + " 用户明确使用")
		if !strings.Contains(tool.Spec().Description, name) || strings.Contains(tool.Spec().Description, originalBody) {
			t.Fatal("manual selection did not safely expose name only")
		}
		result := tool.Execute(ctx, args)
		var content contract.SkillContent
		if !result.OK || json.Unmarshal(result.Data, &content) != nil || content.Name != name || content.Scope != "workspace" || content.Instructions != originalBody || content.SHA256 != skills.ContentDigest(original) || len(content.Resources) != 1 || content.Resources[0].Path != "SKILL.md" || content.Resources[0].SHA256 != content.SHA256 || content.Resources[0].Bytes != int64(len(original)) {
			t.Fatalf("wrong load source: %+v", content)
		}
		if len(tool.ActiveSkills()) != 0 {
			t.Fatal("tool activated before successful Journal observation")
		}
		return content
	}
	first := load()
	// 合成作者又改写候选。此处仍是合法可检查的包，重复安装须因同名而拒，而不是因草稿格式错误。
	revised := prefix + "新候选，尚未验收。\n"
	if err := os.WriteFile(candidatePath, []byte(revised), 0600); err != nil {
		t.Fatal(err)
	}
	if fresh, err := service.InspectSkillSource(ctx, candidate); err != nil || fresh.Name != name {
		t.Fatalf("replacement fixture invalid: %v", err)
	}
	if _, err := store.Install(candidate); err == nil {
		t.Fatal("same-name candidate replaced installed version")
	}
	installed, err := os.ReadFile(installedPath)
	if err != nil || string(installed) != original {
		t.Fatalf("installed version changed: %v", err)
	}
	if got := load(); !reflect.DeepEqual(got, first) {
		t.Fatal("a fresh tool loaded the revised candidate in place of installed package")
	}
	assertOtherRootsUntouched()
}
