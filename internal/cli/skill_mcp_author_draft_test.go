package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestMCPAuthorDraftCLIContract(t *testing.T) {
	home, w, s, d := reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	cfg := filepath.Join(home, "explicit.yaml")
	raw := "version: 2\nprovider:\n  id: custom\n  admission: optional\n  base_url: http://127.0.0.1:1\n  model: fixture\n  api_key_env: YIFOLD_UNSET_MCP_AUTHOR_FIXTURE\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: fixture-rule\n      argv: [./verify-fixture]\n      cwd: .\n"
	if e := os.WriteFile(cfg, []byte(raw), 0600); e != nil {
		t.Fatal(e)
	}
	providers := 0
	run := func(ctx context.Context, a []string) (int, string, string) {
		var out, stderr bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providers++
			return nil, errors.New("unexpected provider")
		}}, Stdout: &out, Stderr: &stderr}
		code := c.Run(ctx, append([]string{"skills", "review-mcp-author-draft"}, a...))
		return code, out.String(), stderr.String()
	}
	check := func(ctx context.Context, want int, a []string) {
		t.Helper()
		code, out, stderr := run(ctx, a)
		if code != want || out != "" || strings.Contains(stderr, w) || strings.Contains(stderr, s) || strings.Contains(stderr, d) {
			t.Fatal("unexpected strict CLI contract", code, want, out, stderr)
		}
	}
	args := []string{domain.NewID("run"), "--workspace", w, "--source-state-dir", s, "--state-dir", d, "--config", cfg, "--expect-workspace-hash", "sha256:" + strings.Repeat("a", 64), "--mcp-observation-digest", "sha256:" + strings.Repeat("b", 64), "--candidate-name", "mcp-fixture", "--check-id", "fixture-rule", "--max-model-requests", "4", "--json"}
	if c, out, stderr := run(context.Background(), []string{"--help"}); c != ExitOK || stderr != "" || !strings.Contains(out, "--mcp-observation-digest") || strings.Contains(out, "--command-digest") {
		t.Fatal("wrong explicit help", c, out, stderr)
	}
	check(context.Background(), ExitFailed, args)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	check(ctx, ExitCancelled, args)
	for _, suffix := range [][]string{{"--mcp-observation-digest", args[12]}, {"--command-digest", "sha256:" + strings.Repeat("a", 64)}, {"--scope", "global"}, {"--json"}, {domain.NewID("run")}, {"--unknown", "x"}} {
		check(context.Background(), ExitUsage, append(append([]string{}, args...), suffix...))
	}
	if providers != 0 {
		t.Fatal("author review constructed model")
	}
	if items, e := os.ReadDir(d); e != nil || len(items) != 0 {
		t.Fatal("invalid review wrote target", e)
	}
}
