package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

func TestFileEditOnlyB115BootRegistry(t *testing.T) {
	c := withTestProvider(config.Defaults())
	c.Preset = config.PresetCoding
	c.Policy.Write, c.Policy.Exec = "ask", "deny"
	c.Policy.EnvAllow = nil
	c.Verification.Commands = nil
	c.Verification.AutoAfterPatch = false
	if err := json.Unmarshal([]byte(`{"file_edit_only":true}`), &c.Tools); err != nil {
		t.Fatal(err)
	}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return &finalProvider{}, nil }}
	workspace := t.TempDir()
	file := filepath.Join(workspace, "test.txt")
	if err := os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	boot, err := service.assembleBoot(workspace, t.TempDir(), c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer boot.Close()
	expected := []string{"list_files", "read_file", "search_text", "apply_patch"}
	if got := boot.Registry.Names(); !reflect.DeepEqual(got, expected) {
		t.Fatalf("registry names=%v want %v", got, expected)
	}
	if len(boot.Verification) != 0 || boot.Loop.VerificationAutoAfterPatch || boot.Skill != nil || boot.MCP != nil {
		t.Fatal("unexpected staged capability")
	}
	for _, name := range []string{"list_files", "read_file", "search_text"} {
		decision, err := boot.Gate.Decide(name, json.RawMessage(`{"path":"test.txt"}`))
		if err != nil || decision.Effect != contract.AuthorizationAllow {
			t.Fatalf("%s decision=%+v err=%v", name, decision, err)
		}
	}
	digest := sha256.Sum256([]byte("old"))
	patchArgs := json.RawMessage(`{"path":"test.txt","mode":"update","expected_sha256":"` + hex.EncodeToString(digest[:]) + `","replacements":[{"old":"old","new":"new","occurrence":1}]}`)
	decision, err := boot.Gate.Decide("apply_patch", patchArgs)
	if err != nil || decision.Effect != contract.AuthorizationAsk {
		t.Fatalf("patch decision=%+v err=%v", decision, err)
	}
	body, err := os.ReadFile(file)
	if err != nil || string(body) != "old" {
		t.Fatalf("patch plan wrote file: %q err=%v", body, err)
	}
	for _, name := range []string{"exec_command", "git_commit", "git_status", "git_diff", "git_log", "todo", "send_message", "delegate_task", "memory_recall", "run_tests", "skill", "web_fetch", "browser", "mcp_fake"} {
		t.Run(name, func(t *testing.T) {
			decision, err := boot.Gate.Decide(name, json.RawMessage(`{"argv":["ls","-la"]}`))
			if err != nil || decision.Effect != contract.AuthorizationDeny {
				t.Fatalf("%s decision=%+v err=%v", name, decision, err)
			}
		})
	}
}

func TestFileEditOnlyB115OrdinaryCodingUnchanged(t *testing.T) {
	c := withTestProvider(config.Defaults())
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return &finalProvider{}, nil }}
	boot, err := service.assembleBoot(t.TempDir(), t.TempDir(), c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer boot.Close()
	expected := []string{"list_files", "read_file", "search_text", "todo", "git_status", "git_diff", "git_log", "git_commit", "apply_patch", "exec_command", "send_message", "delegate_task", "memory_recall"}
	if !reflect.DeepEqual(boot.Registry.Names(), expected) {
		t.Fatalf("ordinary registry changed: %v", boot.Registry.Names())
	}
	decision, err := boot.Gate.Decide("exec_command", json.RawMessage(`{"argv":["ls","-la"]}`))
	if err != nil || decision.Effect != contract.AuthorizationAsk {
		t.Fatalf("ordinary exec decision=%+v err=%v", decision, err)
	}
}
