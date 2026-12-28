package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommandPresenceConfigOptIn(t *testing.T) {
	root := t.TempDir()
	load := func(extra string) (Config, error) {
		t.Helper()
		p := filepath.Join(root, "config.yaml")
		if err := os.WriteFile(p, []byte("version: 2\nprovider:\n"+validProviderYAML+extra), 0600); err != nil {
			t.Fatal(err)
		}
		return Load(p, Overrides{})
	}
	baseline, err := load("")
	if err != nil {
		t.Fatal(err)
	}
	explicitOff, err := load("tools:\n  command_presence: false\n")
	if err != nil {
		t.Fatalf("explicit off config failed: %v", err)
	}
	if explicitOff.Fingerprint() != baseline.Fingerprint() {
		t.Fatal("default-off changed existing execution identity")
	}
	on, err := load("tools:\n  command_presence: true\n")
	if err != nil {
		t.Fatalf("explicit observation unavailable: %v", err)
	}
	if on.Fingerprint() == baseline.Fingerprint() {
		t.Fatal("new tool did not enter identity")
	}
	existing, err := load("tools:\n  web: true\n")
	if err != nil {
		t.Fatal(err)
	}
	existingPlusOff, err := load("tools:\n  web: true\n  command_presence: false\n")
	if err != nil {
		t.Fatal(err)
	}
	if existingPlusOff.Fingerprint() != existing.Fingerprint() {
		t.Fatal("default-off changed old enabled-tools fingerprint")
	}
	for _, extra := range []string{
		"preset: read-only\n", "preset: benchmark\n", "preset: minimal\n", "preset: side-session\n",
		"policy:\n  write: ask\n  exec: deny\n",
	} {
		if _, err := load(extra + "tools:\n  command_presence: true\n"); err == nil {
			t.Fatalf("ineligible scope accepted: %q", extra)
		}
	}
}
