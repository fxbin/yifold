package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fileEditOnlyConfigB115(t *testing.T) Config {
	t.Helper()
	c := validDefaults()
	c.Preset = PresetCoding
	c.Policy.Write, c.Policy.Exec = "ask", "deny"
	c.Policy.EnvAllow = nil
	c.Verification.Commands = nil
	c.Verification.AutoAfterPatch = false
	if err := json.Unmarshal([]byte(`{"file_edit_only":true}`), &c.Tools); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestFileEditOnlyB115ConfigDerivedIdentity(t *testing.T) {
	c := fileEditOnlyConfigB115(t)
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
	ordinary := c
	ordinary.Tools = ToolsConfig{}
	if c.Fingerprint() == ordinary.Fingerprint() {
		t.Fatal("derived file profile is not bound to fingerprint")
	}
	raw, err := json.Marshal(c.Tools)
	if err != nil || !strings.Contains(string(raw), `"file_edit_only":true`) {
		t.Fatalf("profile lost: %s, %v", raw, err)
	}
	normal, err := json.Marshal(ordinary.Tools)
	if err != nil || strings.Contains(string(normal), "file_edit_only") {
		t.Fatalf("ordinary profile changed: %s %v", normal, err)
	}
	path := filepath.Join(t.TempDir(), "project.yml")
	if err := os.WriteFile(path, []byte("version: 2\nprovider:\n"+validProviderYAML+"tools:\n  file_edit_only: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, Overrides{}); err == nil {
		t.Fatal("private derived profile accepted in YAML")
	}
}

func TestFileEditOnlyB115RejectsCapabilityWidening(t *testing.T) {
	changes := map[string]func(*Config){
		"write-allow":                func(c *Config) { c.Policy.Write = "allow" },
		"write-deny":                 func(c *Config) { c.Policy.Write = "deny" },
		"exec-ask":                   func(c *Config) { c.Policy.Exec = "ask" },
		"exec-allow":                 func(c *Config) { c.Policy.Exec = "allow" },
		"exec-env":                   func(c *Config) { c.Policy.EnvAllow = []string{"PATH"} },
		"other-preset":               func(c *Config) { c.Preset = PresetBenchmark },
		"other-tool":                 func(c *Config) { c.Tools.Web = true },
		"opt-command-presence":       func(c *Config) { c.Tools.CommandPresence = true },
		"opt-exec-session":           func(c *Config) { c.Tools.ExecSession = true },
		"opt-delegation":             func(c *Config) { c.Tools.DelegateAsync = true },
		"opt-browser":                func(c *Config) { c.Tools.Browser = true },
		"opt-run-tests":              func(c *Config) { c.Tools.RunTests = true },
		"opt-lsp":                    func(c *Config) { c.Tools.LspDiagnostics = true },
		"readonly-profile":           func(c *Config) { c.Tools.VerificationFilesOnly = true },
		"verification":               func(c *Config) { c.Verification.Commands = []VerificationCommand{{Argv: []string{"/bin/true"}}} },
		"auto-verification":          func(c *Config) { c.Verification.AutoAfterPatch = true },
		"disabled-skill-declaration": func(c *Config) { c.Skills = &SkillsConfig{} },
		"empty-mcp-declaration":      func(c *Config) { c.MCP = &MCPConfig{} },
		"hook":                       func(c *Config) { c.Hooks = []HookConfig{{ID: "example"}} },
		"telemetry":                  func(c *Config) { c.Telemetry.Enabled = true },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			c := fileEditOnlyConfigB115(t)
			change(&c)
			if err := Validate(c); err == nil {
				t.Fatalf("profile widening accepted: %s", name)
			}
		})
	}
}
