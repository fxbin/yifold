package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAssistantPlanUserConfigPinnedRead(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV"} {
		t.Setenv(key, "")
	}
	if _, err := LoadAssistantBaseForReview(); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("missing config silently defaulted", err)
	}
	path, err := UserConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data := []byte("version: 2\nprovider:\n  base_url: https://provider.test/v1\n  model: synthetic-model\n  api_key_env: YIFOLD_SYNTHETIC_FIXTURE\n")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	normal, err := LoadAssistantBase(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := LoadAssistantBaseForReview()
	if err != nil || !reflect.DeepEqual(normal, got) {
		t.Fatal("pinned read differs", err)
	}
	if err = os.WriteFile(path, []byte(strings.Repeat("x", (1<<20)+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadAssistantBaseForReview(); err == nil {
		t.Fatal("oversize config accepted")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "foreign.yaml")
	if err = os.WriteFile(target, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	if _, err = LoadAssistantBaseForReview(); err == nil {
		t.Fatal("symlink config accepted")
	}
	// Conventional explicit CLI paths retain their existing symlink semantics.
	if prior, err := LoadAssistantBase(path); err != nil || !reflect.DeepEqual(prior, normal) {
		t.Fatal("existing explicit CLI config compatibility changed", err)
	}
}

func TestAssistantPlanPinnedConfigRejectsDifferentRegularFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("version: 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	info, err := root.Lstat("config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("version: 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := readAssistantPlanConfigPinned(root, "config.yaml", info); err == nil || got != nil {
		t.Fatal("different actual file accepted", err)
	}
}
