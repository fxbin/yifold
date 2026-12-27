package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

// 冷读仅使用显式工作区原生目录；启用参数不能扩大到旧管理入口或其他来源。
func TestReviewedSkillEnableAndStatusCLIContract(t *testing.T) {
	home := reviewedSkillCLITemp(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	workspace := reviewedSkillCLITemp(t)
	name := "fixture-query"
	installed := filepath.Join(workspace, ".agent", "skills", name)
	if err := os.MkdirAll(installed, 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte("---\nname: fixture-query\ndescription: synthetic candidate\n---\nPRIVATE_BODY_NOT_IN_STATUS\n")
	marker := filepath.Join(installed, ".yifold-disabled")
	instructions := filepath.Join(installed, "SKILL.md")
	if err := os.WriteFile(instructions, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// 模拟 B56 实际发布留下的原私有空管理锁，不允许冷读自行创建。
	lockPath := filepath.Join(filepath.Dir(installed), ".yifold-skills.lock")
	if err := os.WriteFile(lockPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	lockInfo, err := os.Lstat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	// 配置故意无效：冷读不得访问配置、解析连接或发现其他技能。
	badConfig := filepath.Join(workspace, ".agent", "config.yaml")
	configRaw := []byte("INVALID PRIVATE_BODY_NOT_IN_STATUS\n")
	if err := os.WriteFile(badConfig, configRaw, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := Run(ctx, append([]string{"skills"}, args...), &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	status := []string{"status-reviewed", name, "--workspace", workspace, "--json"}
	code, stdout, stderr := run(context.Background(), status...)
	if code != ExitOK || stderr != "" {
		t.Fatalf("cold status: exit=%d stderr=%q", code, stderr)
	}
	var observed map[string]any
	if err := json.Unmarshal([]byte(stdout), &observed); err != nil {
		t.Fatal(err)
	}
	digest, ok := observed["package_digest"].(string)
	want := map[string]any{"action": "status-reviewed", "scope": "workspace", "status": "found", "name": name, "package_digest": digest, "package_files": float64(1), "package_bytes": float64(len(raw)), "disabled": true}
	if !ok || !contract.ValidEvidenceDigest(digest) || !reflect.DeepEqual(observed, want) || strings.Count(stdout, "\n") != 1 ||
		strings.Contains(stdout, installed) || strings.Contains(stdout, "PRIVATE_BODY_NOT_IN_STATUS") {
		t.Fatalf("inexact or private status receipt: %q", stdout)
	}

	enable := []string{"enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", digest, "--json"}
	extra := func(args []string, tail ...string) []string { return append(append([]string{}, args...), tail...) }
	otherWorkspace := reviewedSkillCLITemp(t)
	cases := []struct {
		name string
		args []string
		code int
	}{
		{"status missing workspace", []string{"status-reviewed", name}, ExitUsage},
		{"status digest rejected", extra(status, "--expect-package-digest", digest), ExitUsage},
		{"status repeated workspace", extra(status, "--workspace", workspace), ExitUsage},
		{"status repeated json", extra(status, "--json"), ExitUsage},
		{"status path as name rejected", []string{"status-reviewed", installed, "--workspace", workspace}, ExitUsage},
		{"status traversal name rejected", []string{"status-reviewed", "../fixture-query", "--workspace", workspace}, ExitUsage},
		{"status missing original", []string{"status-reviewed", name, "--workspace", otherWorkspace, "--json"}, ExitFailed},
		{"status missing workspace directory", []string{"status-reviewed", name, "--workspace", filepath.Join(otherWorkspace, "NOT_PRESENT"), "--json"}, ExitFailed},
		{"status secret-like name rejected", []string{"status-reviewed", "sk-" + strings.Repeat("a", 40), "--workspace", workspace}, ExitUsage},
		{"status config override rejected", extra(status, "--config", "PRIVATE_BODY_NOT_IN_STATUS"), ExitUsage},
		{"enable missing digest", []string{"enable-reviewed", name, "--workspace", workspace}, ExitUsage},
		{"enable missing workspace", []string{"enable-reviewed", name, "--expect-package-digest", digest}, ExitUsage},
		{"enable invalid digest", []string{"enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", "PRIVATE_BODY_NOT_IN_STATUS"}, ExitUsage},
		{"enable zero digest", []string{"enable-reviewed", name, "--workspace", workspace, "--expect-package-digest", "sha256:" + strings.Repeat("0", 64)}, ExitUsage},
		{"enable repeated digest", extra(enable, "--expect-package-digest", digest), ExitUsage},
		{"enable repeated workspace", extra(enable, "--workspace", workspace), ExitUsage},
		{"enable repeated json", extra(enable, "--json"), ExitUsage},
		{"enable user rejected", extra(enable, "--scope", "user"), ExitUsage},
		{"enable shared rejected", extra(enable, "--shared"), ExitUsage},
		{"enable audit rejected", extra(enable, "--audit"), ExitUsage},
		{"enable config override rejected", extra(enable, "--config", "PRIVATE_BODY_NOT_IN_STATUS"), ExitUsage},
		{"enable state override rejected", extra(enable, "--state-dir", "PRIVATE_BODY_NOT_IN_STATUS"), ExitUsage},
		{"enable unknown option rejected", extra(enable, "--PRIVATE_BODY_NOT_IN_STATUS"), ExitUsage},
		{"enable relative workspace rejected", []string{"enable-reviewed", name, "--workspace", ".", "--expect-package-digest", digest}, ExitUsage},
		{"enable path as name rejected", []string{"enable-reviewed", installed, "--workspace", workspace, "--expect-package-digest", digest}, ExitUsage},
		{"enable malformed config refuses", enable, ExitFailed},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			code, stdout, stderr := run(context.Background(), test.args...)
			if code != test.code || stdout != "" || stderr == "" {
				t.Fatalf("expected exit %d without success: exit=%d stdout=%q stderr=%q", test.code, code, stdout, stderr)
			}
			if strings.Contains(stderr, workspace) || strings.Contains(stderr, otherWorkspace) || strings.Contains(stderr, "PRIVATE_BODY_NOT_IN_STATUS") || strings.Contains(stderr, digest) || strings.Contains(stderr, strings.Repeat("a", 40)) {
				t.Fatalf("error leaked input: %q", stderr)
			}
		})
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, args := range [][]string{status, enable} {
		if code, stdout, _ := run(cancelled, args...); code != ExitCancelled || stdout != "" {
			t.Fatalf("cancelled command emitted output: exit=%d stdout=%q", code, stdout)
		}
	}
	if current, err := os.ReadFile(instructions); err != nil || !bytes.Equal(current, raw) {
		t.Fatal("refused commands altered original instructions")
	}
	if current, err := os.ReadFile(badConfig); err != nil || !bytes.Equal(current, configRaw) {
		t.Fatal("refused commands altered original config")
	}
	if current, err := os.Lstat(marker); err != nil || !current.Mode().IsRegular() || current.Size() != 0 {
		t.Fatal("refused commands altered original disabled marker")
	}
	if entries, err := os.ReadDir(filepath.Dir(installed)); err != nil || len(entries) != 2 || entries[0].Name() != ".yifold-skills.lock" || entries[1].Name() != name {
		t.Fatalf("cold status or refused command wrote skill store: %v %v", entries, err)
	}
	if current, err := os.Lstat(lockPath); err != nil || !os.SameFile(lockInfo, current) || current.Size() != 0 || current.Mode().Perm() != 0600 {
		t.Fatal("cold status or refused command replaced original lock")
	}
	for _, directory := range []string{home, otherWorkspace} {
		if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
			t.Fatalf("cold status or refused command created unrelated state: %v %v", entries, err)
		}
	}
}
