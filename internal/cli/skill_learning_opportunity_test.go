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

func TestLearningOpportunityCLIContract(t *testing.T) {
	home, workspace, state := reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "AGENT_BASE_URL": "invalid-current-fixture"} {
		t.Setenv(k, v)
	}
	if err := os.MkdirAll(filepath.Join(workspace, ".agent"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, ".agent", "config.yaml"), []byte("invalid_current_fixture: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	providers := 0
	run := func(ctx context.Context, a []string) (int, string, string) {
		var out, stderr bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providers++
			return nil, errors.New("unexpected provider")
		}}, Stdout: &out, Stderr: &stderr}
		code := c.Run(ctx, append([]string{"skills", "review-learning-opportunities"}, a...))
		return code, out.String(), stderr.String()
	}
	if code, out, stderr := run(context.Background(), []string{"--help"}); code != ExitOK || stderr != "" || !strings.Contains(out, "--expect-workspace-hash") || strings.Contains(out, "--config") {
		t.Fatal("invalid offline help", code, out, stderr)
	}
	args := []string{domain.NewID("run"), "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", "sha256:" + strings.Repeat("a", 64), "--json"}
	check := func(ctx context.Context, want int, a []string) {
		t.Helper()
		code, out, stderr := run(ctx, a)
		if code != want || out != "" || strings.Contains(stderr, workspace) || strings.Contains(stderr, state) || strings.Contains(stderr, "invalid_current_fixture") {
			t.Fatalf("exit=%d wanted %d stdout=%q stderr=%q", code, want, out, stderr)
		}
	}
	check(context.Background(), ExitFailed, args)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	check(ctx, ExitCancelled, args)
	for _, suffix := range [][]string{
		{"--json"}, {"--workspace", workspace}, {"--config", filepath.Join(workspace, ".agent", "config.yaml")}, {"--task-id", domain.NewID("task")}, {"--task-id", domain.NewID("task"), "--task-revision", "0", "--criterion-id", "criterion"}, {"--scope", "workspace"}, {"--other", "x"}, {domain.NewID("run")},
	} {
		check(context.Background(), ExitUsage, append(append([]string{}, args...), suffix...))
	}
	a := append([]string{}, args...)
	a[2] = "."
	check(context.Background(), ExitUsage, a)
	a = append([]string{}, args...)
	a[0] = "bad-run"
	check(context.Background(), ExitUsage, a)
	check(context.Background(), ExitUsage, append(append([]string{}, args...), "--include-mcp", "--include-mcp"))
	check(context.Background(), ExitFailed, append(append([]string{}, args...), "--include-mcp"))
	if providers != 0 {
		t.Fatal("offline learning check constructed provider")
	}
}
