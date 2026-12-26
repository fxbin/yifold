// [INPUT]: YiFold 默认配置与预设开关。
// [OUTPUT]: 最小权限检查与六组固定指纹。
// [POS]: 锁定配置变更对运行身份的影响。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMinimalPresetLoadsWithoutExpandingPermissions 锁定显式最小组合的解析、
// 来源与安全默认值；预设变化必须进入冻结指纹。
func TestMinimalPresetLoadsWithoutExpandingPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("version: 2\npreset: minimal\nprovider:\n"+validProviderYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	configuration, err := Load(path, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	entry, found := resolutionEntry(configuration.Resolution, "preset")
	if configuration.Preset != PresetMinimal || !found || entry.Value != PresetMinimal || entry.Source != "yaml" {
		t.Fatalf("preset=%q resolution=%+v found=%t", configuration.Preset, entry, found)
	}
	if configuration.Policy.Write != "ask" || configuration.Policy.Exec != "ask" {
		t.Fatalf("minimal expanded permissions: %+v", configuration.Policy)
	}
	coding := configuration
	coding.Preset = PresetCoding
	if coding.Fingerprint() == configuration.Fingerprint() {
		t.Fatal("minimal tool surface must change the execution fingerprint")
	}
	if err := ApplyPreset(&coding, PresetMinimal); err != nil {
		t.Fatal(err)
	}
	if coding.Fingerprint() != configuration.Fingerprint() {
		t.Fatal("loaded and programmatically applied minimal presets diverged")
	}
}

// TestMinimalPresetRejectsAdvancedCapabilities 拒绝矛盾能力声明，避免只隐藏
// 工具名称却仍构造对应资源或执行后台任务。
func TestMinimalPresetRejectsAdvancedCapabilities(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*Config)
	}{
		{"skills", func(c *Config) { c.Skills = &SkillsConfig{Enabled: true} }},
		{"mcp", func(c *Config) { c.MCP = &MCPConfig{Servers: []MCPServerConfig{{Name: "docs"}}} }},
		{"web", func(c *Config) { c.Tools.Web = true }},
		{"session", func(c *Config) { c.Tools.ExecSession = true }},
		{"delegate", func(c *Config) { c.Tools.DelegateAsync = true }},
		{"browser", func(c *Config) { c.Tools.Browser = true }},
		{"run_tests", func(c *Config) { c.Tools.RunTests = true }},
		{"lsp", func(c *Config) { c.Tools.LspDiagnostics = true }},
		{"hooks", func(c *Config) { c.Hooks = []HookConfig{{ID: "rule", Enabled: true}} }},
		{"verification", func(c *Config) { c.Verification.Commands = []VerificationCommand{{Argv: []string{"true"}}} }},
		{"auto_verify", func(c *Config) { c.Verification.AutoAfterPatch = true }},
		{"telemetry", func(c *Config) { c.Telemetry.Enabled = true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			configuration := validDefaults()
			configuration.Preset = PresetMinimal
			test.mutate(&configuration)
			if err := Validate(configuration); err == nil || !strings.Contains(err.Error(), "minimal preset forbids") {
				t.Fatalf("conflicting capability accepted: %v", err)
			}
		})
	}
	configuration := validDefaults()
	configuration.Preset = PresetMinimal
	configuration.Skills = &SkillsConfig{}
	configuration.MCP = &MCPConfig{Servers: []MCPServerConfig{{Name: "docs", Disabled: true, Transport: MCPTransportStdio, Command: "unused"}}}
	if err := Validate(configuration); err != nil {
		t.Fatalf("disabled declarations must remain valid: %v", err)
	}
}

// TestYiFoldPresetFingerprints 锁定三种预设在网页工具开关下的六组执行身份。
func TestYiFoldPresetFingerprints(t *testing.T) {
	for _, test := range []struct {
		preset string
		web    bool
		want   string
	}{
		{PresetCoding, false, "sha256:1d3b0df178633180278619ee455fbb6eb397ca94cea43fe1788f1e62c3ee5d9d"},
		{PresetCoding, true, "sha256:5b3b2f8906b2f9dc0c789215fbee4b38dced83491039afbcab816782207c7e17"},
		{PresetReadOnly, false, "sha256:e079f05ab89f82e03235254d2745a33cd638a479b800cba7a431c737adc7bd87"},
		{PresetReadOnly, true, "sha256:1a26882b42a5f09965a00843cf84d82a2e9ec8c0f5b6df5c4c9d35f90559ca1c"},
		{PresetBenchmark, false, "sha256:bbe8bc960c1d39c454cdffe88f803970f19eb975a72991ac29b4a28de3200817"},
		{PresetBenchmark, true, "sha256:de50e75b6fceafdc9f931783383b5dc3e50a1c989237d25521f3415d1ef1ad03"},
	} {
		configuration := validDefaults()
		configuration.Preset, configuration.Tools.Web = test.preset, test.web
		if got := configuration.Fingerprint(); got != test.want {
			t.Fatalf("preset=%s web=%t fingerprint=%s want=%s", test.preset, test.web, got, test.want)
		}
	}
}
