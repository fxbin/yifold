package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeferredSkillDiscoveryConfig(t *testing.T) {
	prior := validDefaults()
	prior.Skills = &SkillsConfig{Enabled: true, Shared: true, Skillshare: true, ExtraDirs: []string{"~/fixture-skills"}}
	if got := prior.Fingerprint(); got != "sha256:4afa3d758cb8e32a2a026faadc59a4206f681ece11ad2e1c65170ecf807bdba9" {
		t.Fatalf("old enabled skill ecosystem fingerprint changed %s", got)
	}
	dir := t.TempDir()
	load := func(extra string) (Config, error) {
		t.Helper()
		p := filepath.Join(dir, "config.yaml")
		raw := "version: 2\nprovider:\n" + validProviderYAML + extra
		if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return Load(p, Overrides{})
	}
	legacy, err := load("skills:\n  enabled: true\n  shared: true\n  skillshare: true\n  extra_dirs: [~/fixture-skills]\n")
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := load("skills:\n  enabled: true\n  shared: true\n  skillshare: true\n  extra_dirs: [~/fixture-skills]\n  deferred_discovery: false\n")
	if err != nil {
		t.Fatalf("explicit false new capability config: %v", err)
	}
	if disabled.Fingerprint() != legacy.Fingerprint() {
		t.Fatal("default off changed original configured ecosystem fingerprint")
	}
	enabled, err := load("skills:\n  enabled: true\n  shared: true\n  skillshare: true\n  extra_dirs: [~/fixture-skills]\n  deferred_discovery: true\n")
	if err != nil || enabled.Fingerprint() == legacy.Fingerprint() {
		t.Fatal("explicit deferred discovery unavailable or absent from identity", err)
	}
	for _, raw := range []string{
		"skills:\n  enabled: false\n  deferred_discovery: true\n",
		"preset: read-only\nskills:\n  enabled: true\n  deferred_discovery: true\n",
		"preset: minimal\nskills:\n  enabled: true\n  deferred_discovery: true\n",
		"preset: benchmark\nskills:\n  enabled: true\n  deferred_discovery: true\n",
		"preset: side-session\nskills:\n  enabled: true\n  deferred_discovery: true\n",
	} {
		if _, err := load(raw); err == nil {
			t.Fatalf("unapproved preset/enabled scope: %q", raw)
		}
	}
}
