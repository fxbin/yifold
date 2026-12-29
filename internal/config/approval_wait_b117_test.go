package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setApprovalWaitB117(t *testing.T, c *Config, n uint64) {
	t.Helper()
	if err := json.Unmarshal([]byte(fmt.Sprintf("{\"max_approval_wait_seconds\":%d}", n)), &c.Budget); err != nil {
		t.Fatal(err)
	}
}

func approvalWaitProgramB117(t *testing.T) Config {
	t.Helper()
	c := validDefaults()
	c.Preset = PresetCoding
	c.Policy.Write, c.Policy.Exec = "ask", "ask"
	c.Tools = ToolsConfig{}
	c.Verification.AutoAfterPatch = false
	c.Verification.Commands = []VerificationCommand{{ID: "fixture", Argv: []string{"/bin/true"}}}
	return c
}

func TestApprovalWaitB117FingerprintAndPrivateConfig(t *testing.T) {
	for _, stage := range []struct {
		name string
		cfg  Config
	}{{"worker", fileEditOnlyConfigB115(t)}, {"program", approvalWaitProgramB117(t)}} {
		t.Run(stage.name, func(t *testing.T) {
			original := stage.cfg
			if err := Validate(original); err != nil {
				t.Fatal(err)
			}
			c := original
			setApprovalWaitB117(t, &c, 86400)
			if err := Validate(c); err != nil {
				t.Fatal(err)
			}
			if c.Fingerprint() == original.Fingerprint() {
				t.Fatal("derived approval wait not bound to frozen configuration")
			}
			raw, _ := json.Marshal(c.Budget)
			if !strings.Contains(string(raw), `"max_approval_wait_seconds":86400`) {
				t.Fatalf("wait budget not projected: %s", raw)
			}
			setApprovalWaitB117(t, &c, 0)
			if c.Fingerprint() != original.Fingerprint() {
				t.Fatal("zero must be old fingerprint")
			}
			raw, _ = json.Marshal(c.Budget)
			if strings.Contains(string(raw), "max_approval_wait_seconds") {
				t.Fatal("old budget wire bytes changed")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "project.yaml")
	if err := os.WriteFile(path, []byte("version: 2\nprovider:\n"+validProviderYAML+"budget:\n  max_approval_wait_seconds: 86400\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, Overrides{}); err == nil {
		t.Fatal("host-derived approval wait exposed to YAML")
	}
}

func TestApprovalWaitB117HardCapsAndScope(t *testing.T) {
	changes := map[string]func(*Config){
		"beyond-wait-cap":     func(c *Config) { setApprovalWaitB117(t, c, 86401) },
		"sum-beyond-hard-cap": func(c *Config) { c.Budget.MaxWallTime = "144h1s" },
		"large-wall-overflow": func(c *Config) { c.Budget.MaxWallTime = "2562047h47m16s" },
		"wrong-preset":        func(c *Config) { c.Preset = PresetBenchmark },
		"unrestricted-coding": func(c *Config) { c.Tools = ToolsConfig{}; c.Policy.Exec = "ask" },
		"write-allow":         func(c *Config) { c.Policy.Write = "allow" },
		"extra-tools":         func(c *Config) { c.Tools.Web = true },
		"hooks":               func(c *Config) { c.Hooks = []HookConfig{{ID: "fixture"}} },
		"telemetry":           func(c *Config) { c.Telemetry.Enabled = true },
		"mcp":                 func(c *Config) { c.MCP = &MCPConfig{} },
		"skills":              func(c *Config) { c.Skills = &SkillsConfig{} },
		"auto-verification":   func(c *Config) { c.Verification.AutoAfterPatch = true },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			c := fileEditOnlyConfigB115(t)
			setApprovalWaitB117(t, &c, 86400)
			change(&c)
			if err := Validate(c); err == nil {
				t.Fatalf("invalid durable approval scope accepted: %s", name)
			}
		})
	}
	program := approvalWaitProgramB117(t)
	setApprovalWaitB117(t, &program, 86400)
	program.Budget.MaxWallTime = "144h"
	if err := Validate(program); err != nil {
		t.Fatalf("exact hard maximum rejected: %v", err)
	}
	program.Policy.Exec = "allow"
	if err := Validate(program); err == nil {
		t.Fatal("Program no longer Ask")
	}
}
