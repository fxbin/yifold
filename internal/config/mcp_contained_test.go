package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestContainedMCPConfigurationBoundary(t *testing.T) {
	base := validDefaults()
	base.MCP = &MCPConfig{Servers: []MCPServerConfig{{Name: "docs", Transport: MCPTransportStdio, Command: "python3"}}}
	oldFingerprint := base.Fingerprint()
	oldRaw, _ := json.Marshal(base.MCP.Servers[0])
	if strings.Contains(string(oldRaw), "containment") {
		t.Fatal("old server wire changed")
	}
	base.Sandbox.Backend = "docker"
	base.Sandbox.DockerImage = "sha256:" + strings.Repeat("a", 64)
	base.MCP.Servers[0].Containment = MCPContainmentLocalStdio
	if err := Validate(base); err != nil {
		t.Fatal(err)
	}
	if base.Fingerprint() == oldFingerprint {
		t.Fatal("new containment absent from frozen identity")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
	}{
		{"host", func(c *Config) { c.Sandbox.Backend = "host"; c.Sandbox.DockerImage = "" }},
		{"tag", func(c *Config) { c.Sandbox.DockerImage = "alpine:latest" }},
		{"zero", func(c *Config) { c.Sandbox.DockerImage = "sha256:" + strings.Repeat("0", 64) }},
		{"unknown-mode", func(c *Config) { c.MCP.Servers[0].Containment = "readonly" }},
		{"http", func(c *Config) {
			c.MCP.Servers[0].Transport = MCPTransportHTTP
			c.MCP.Servers[0].Command = ""
			c.MCP.Servers[0].URL = "https://fixture.invalid/mcp"
		}},
		{"env", func(c *Config) { c.MCP.Servers[0].Env = map[string]string{"KEY": "FIXTURE_SECRET"} }},
		{"connect-allow", func(c *Config) { c.MCP.Servers[0].ConnectPolicy = "allow" }},
		{"call-allow", func(c *Config) { c.MCP.Servers[0].CallPolicy = "allow" }},
		{"different-root", func(c *Config) { c.MCP.Servers[0].CWD = "nested" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			m := base.MCP.Effective()
			c.MCP = &m
			tc.mutate(&c)
			if Validate(c) == nil {
				t.Fatal("unsafe containment declaration accepted")
			}
		})
	}
}
