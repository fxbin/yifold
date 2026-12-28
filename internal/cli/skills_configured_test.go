package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const configuredFixtureSecret = "sk-synthetic-only-abcdefghijklmnopqrst"

func setupConfiguredSkillCLI(t *testing.T) (workspace, home, explicitConfig string) {
	t.Helper()
	workspace, home = reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": ""} {
		t.Setenv(k, v)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	skill := func(root, name, description, flags, body string) string {
		t.Helper()
		dir := filepath.Join(root, name)
		write(filepath.Join(dir, "SKILL.md"), fmt.Sprintf("---\nname: %s\ndescription: %s\n%s---\n%s\n", name, description, flags, body))
		return dir
	}
	native, shared := filepath.Join(workspace, ".agent", "skills"), filepath.Join(workspace, ".agents", "skills")
	user, userShared := filepath.Join(home, ".yifold", "skills"), filepath.Join(home, ".agents", "skills")
	share, extra := filepath.Join(home, ".config", "skillshare", "skills"), filepath.Join(home, "extra-skills")
	skill(native, "native", "native desc", "", "NATIVE_BODY")
	skill(shared, "shared", "shared desc", "", "SHARED_BODY")
	skill(user, "user", "user desc", "", "USER_BODY")
	skill(userShared, "user-shared", "user shared desc", "", "USER_SHARED_BODY")
	skill(share, "share-only", "share desc "+configuredFixtureSecret, "disable-model-invocation: true\n", "SHARE_LITERAL "+configuredFixtureSecret)
	ext := skill(extra, "external-only", "external desc", "user-invocable: false\n", "EXTERNAL_BODY")
	write(filepath.Join(ext, "run.sh"), "#!/bin/sh\nexit 97\n")
	disabled := skill(native, "collision", "highest priority", "", "ORIGINAL_DISABLED_BODY")
	write(filepath.Join(disabled, ".yifold-disabled"), "")
	skill(share, "collision", "shadowed", "", "SHADOWED_SHARE_BODY")
	skill(extra, "collision", "shadowed external", "", "SHADOWED_EXTRA_BODY")
	write(filepath.Join(extra, "invalid", "SKILL.md"), "not a skill")
	base := "version: 2\nprovider:\n  id: custom\n  admission: optional\n  base_url: https://fixture.example.invalid/v1\n  model: fixture\n  api_key_env: NEVER_SET_FIXTURE_KEY\n"
	explicitConfig = filepath.Join(home, "explicit.yaml")
	write(explicitConfig, base+"skills:\n  enabled: true\n  shared: true\n  skillshare: true\n  extra_dirs:\n    - ~/extra-skills\n")
	// 默认配置选择该工作区（不退回用户配置）；显式配置单独选完整视图。
	write(filepath.Join(workspace, ".agent", "config.yaml"), base+"skills:\n  enabled: false\n")
	write(filepath.Join(home, ".yifold", "config.yaml"), base+"skills:\n  enabled: true\n  skillshare: true\n")
	return
}

func snapshotConfiguredSkillFiles(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	result := make(map[string]string)
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			i, err := d.Info()
			if err != nil {
				return err
			}
			result[path] = i.Mode().String()
			if !d.IsDir() {
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				result[path] += "\n" + string(b)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return result
}

// 真实命令显示与运行时同源的启用范围、顺序及作者声明；窥视禁用包不启用它。
func TestConfiguredSkillsCLIInventory(t *testing.T) {
	workspace, home, cfgPath := setupConfiguredSkillCLI(t)
	before := snapshotConfiguredSkillFiles(t, workspace, home)
	providerCalls := 0
	run := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errout bytes.Buffer
		code := (Command{Stdout: &out, Stderr: &errout, Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providerCalls++
			return nil, errors.New("unexpected model construction")
		}}}).Run(context.Background(), append([]string{"skills"}, args...))
		return code, out.String(), errout.String()
	}
	list := func(args ...string) []map[string]any {
		t.Helper()
		code, out, stderr := run(args...)
		if code != ExitOK {
			t.Fatalf("list %s: exit=%d stderr=%q", args[0], code, stderr)
		}
		var rows []map[string]any
		for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
			var row map[string]any
			if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &row) != nil {
				t.Fatal("invalid NDJSON", line)
			}
			rows = append(rows, row)
		}
		if strings.Contains(out+stderr, home) || strings.Contains(out+stderr, workspace) || strings.Contains(out+stderr, configuredFixtureSecret) || strings.Contains(out, "_BODY") {
			t.Fatal("private path/body/credential leak")
		}
		return rows
	}
	rows := list("list-configured", "--workspace", workspace, "--config", cfgPath, "--json")
	wantNames := []string{"collision", "external-only", "native", "share-only", "shared", "user", "user-shared"}
	wantScopes := []string{"workspace", "external", "workspace", "skillshare", "workspace-shared", "user", "user-shared"}
	if len(rows) != len(wantNames) {
		t.Fatal(rows)
	}
	for i, row := range rows {
		if row["name"] != wantNames[i] || row["scope"] != wantScopes[i] || row["disabled"] != (i == 0) || row["manual_only"] != (i == 3) || row["user_invocable"] != (i != 1) {
			t.Fatal("wrong configured identity/flags", row)
		}
	}
	// 与真实 App 走同一装配器，比较逐个公共 JSON 字段；不信任另造的目录扫描器。
	cfg, err := config.Load(cfgPath, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := (app.Service{}).SkillsWithConfig(workspace, *cfg.Skills)
	if err != nil {
		t.Fatal(err)
	}
	expected := make([]map[string]any, 0)
	for _, e := range catalog.Entries() {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		var row map[string]any
		if err := json.Unmarshal(b, &row); err != nil {
			t.Fatal(err)
		}
		expected = append(expected, row)
	}
	if !reflect.DeepEqual(rows, expected) {
		t.Fatal("CLI differs runtime configured catalog", rows, expected)
	}
	code, _, stderr := run("list-configured", "--workspace", workspace, "--config", cfgPath)
	if code != ExitOK || !strings.Contains(stderr, "shadowed") || !strings.Contains(stderr, "invalid_frontmatter") {
		t.Fatal("missing safe diagnostics", code, stderr)
	}
	for _, tc := range []struct {
		name, body, scope string
		files             int
	}{
		{"collision", "ORIGINAL_DISABLED_BODY", "workspace", 1},
		{"share-only", "SHARE_LITERAL [REDACTED]", "skillshare", 1},
		{"external-only", "EXTERNAL_BODY", "external", 2},
	} {
		code, out, stderr := run("show-configured", tc.name, "--workspace", workspace, "--config", cfgPath, "--json")
		var got contract.SkillContent
		if code != ExitOK || json.Unmarshal([]byte(out), &got) != nil || got.Name != tc.name || got.Scope != tc.scope || got.Instructions != tc.body || len(got.Resources) != tc.files || strings.Count(out, "\n") != 1 {
			t.Fatal("literal show mismatch", tc.name, code, out, stderr)
		}
		if strings.Contains(out+stderr, configuredFixtureSecret) || strings.Contains(out+stderr, "SHADOWED_") || strings.Contains(out+stderr, home) || strings.Contains(out+stderr, workspace) {
			t.Fatal("private or lower-priority output")
		}
	}
	// 原管理列表不加入外部源，也不因为配置禁用而变语义。
	old := list("list", "--workspace", workspace, "--json")
	if len(old) != 3 || old[0]["name"] != "collision" || old[1]["name"] != "native" || old[2]["name"] != "user" {
		t.Fatal("legacy list changed", old)
	}
	for _, action := range [][]string{{"list-configured"}, {"show-configured", "collision"}} {
		code, out, errout := run(append(action, "--workspace", workspace, "--json")...)
		if code != ExitFailed || out != "" || !strings.Contains(errout, "not enabled") {
			t.Fatal("disabled config gate not explicit", code, out, errout)
		}
	}
	// 模拟真实用户工作区没有项目配置，默认回退到明确已有用户配置。
	another := reviewedSkillCLITemp(t)
	fallback := list("list-configured", "--workspace", another, "--json")
	if len(fallback) != 3 || fallback[0]["name"] != "collision" || fallback[0]["scope"] != "skillshare" || fallback[1]["name"] != "share-only" || fallback[2]["name"] != "user" {
		t.Fatal("unexpected default user config sources", fallback)
	}
	if providerCalls != 0 || !reflect.DeepEqual(snapshotConfiguredSkillFiles(t, workspace, home), before) {
		t.Fatal("configured inspection constructed provider or mutated package/config/marker")
	}
}

func TestConfiguredSkillsCLIStrict(t *testing.T) {
	workspace, home, cfg := setupConfiguredSkillCLI(t)
	before := snapshotConfiguredSkillFiles(t, workspace, home)
	base := []string{"list-configured", "--workspace", workspace, "--config", cfg, "--json"}
	plus := func(s ...string) []string { return append(append([]string{}, base...), s...) }
	cases := []struct {
		name string
		args []string
		code int
	}{
		{"missing workspace", []string{"list-configured", "--json"}, ExitUsage},
		{"relative workspace", []string{"list-configured", "--workspace", "."}, ExitUsage},
		{"unclean workspace", []string{"list-configured", "--workspace", workspace + "/../"}, ExitUsage},
		{"repeat workspace", plus("--workspace", workspace), ExitUsage},
		{"repeat config", plus("--config", cfg), ExitUsage},
		{"repeat json", plus("--json"), ExitUsage},
		{"explicit boolean", plus("--json=false"), ExitUsage},
		{"shared override", plus("--shared"), ExitUsage},
		{"scope override", plus("--scope", "user"), ExitUsage},
		{"audit forbidden", plus("--audit"), ExitUsage},
		{"state override", plus("--state-dir", home), ExitUsage},
		{"unknown credential", plus("--api-key", configuredFixtureSecret), ExitUsage},
		{"list positional", plus("collision"), ExitUsage},
		{"show missing name", []string{"show-configured", "--workspace", workspace}, ExitUsage},
		{"show extra name", []string{"show-configured", "collision", "native", "--workspace", workspace}, ExitUsage},
		{"show source path", []string{"show-configured", cfg, "--workspace", workspace}, ExitUsage},
		{"show credential name", []string{"show-configured", configuredFixtureSecret, "--workspace", workspace}, ExitUsage},
		{"absent workspace", []string{"list-configured", "--workspace", filepath.Join(workspace, "absent"), "--json"}, ExitFailed},
		{"absent explicit cfg", []string{"list-configured", "--workspace", workspace, "--config", filepath.Join(home, "absent.yaml"), "--json"}, ExitFailed},
		{"relative config", []string{"list-configured", "--workspace", workspace, "--config", "config.yaml"}, ExitUsage},
		{"config directory", []string{"list-configured", "--workspace", workspace, "--config", home}, ExitFailed},
		{"missing selected skill", []string{"show-configured", "not-present", "--workspace", workspace, "--config", cfg, "--json"}, ExitFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errout bytes.Buffer
			c := Run(context.Background(), append([]string{"skills"}, tc.args...), &out, &errout)
			if c != tc.code || out.Len() != 0 || errout.Len() == 0 {
				t.Fatalf("exit=%d want=%d out=%q err=%q", c, tc.code, out.String(), errout.String())
			}
			if strings.Contains(errout.String(), home) || strings.Contains(errout.String(), workspace) || strings.Contains(errout.String(), configuredFixtureSecret) {
				t.Fatal("raw input leaked")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errout bytes.Buffer
	if got := Run(ctx, append([]string{"skills"}, base...), &out, &errout); got != ExitCancelled || out.Len() != 0 {
		t.Fatal("cancelled inventory success", got)
	}
	if !reflect.DeepEqual(snapshotConfiguredSkillFiles(t, workspace, home), before) {
		t.Fatal("failed command mutated source/config/marker")
	}
}
