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

func TestReviewAcceptedSkillReuseCLIContract(t *testing.T) {
	home, workspace, state := reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "AGENT_BASE_URL": "invalid-current-provider", "AGENT_API_KEY_ENV": "UNRELATED_DO_NOT_READ"} {
		t.Setenv(k, v)
	}
	// Explicitly invalid current config must not block historical path resolution or
	// become an error detail; the empty original state has no accepted evidence.
	cfg := filepath.Join(workspace, ".agent", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("invalid_current_config: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	providerCalls := 0
	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var out, stderr bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
			providerCalls++
			return nil, errors.New("unexpected provider")
		}}, Stdout: &out, Stderr: &stderr}
		code := c.Run(ctx, append([]string{"skills", "review-accepted-reuse"}, args...))
		return code, out.String(), stderr.String()
	}
	for _, flag := range []string{"--help", "-h"} {
		code, out, stderr := run(context.Background(), flag)
		if code != ExitOK || stderr != "" || !strings.Contains(out, "skills review-accepted-reuse") || !strings.Contains(out, "--criterion-id") || strings.Contains(out, "--config") {
			t.Fatalf("help missing exact offline contract: %d %q %q", code, out, stderr)
		}
	}
	args := []string{"fixture-name", "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", "sha256:" + strings.Repeat("a", 64), "--expect-package-digest", "sha256:" + strings.Repeat("b", 64), "--task-id", domain.NewID("task"), "--task-revision", "4", "--criterion-id", "fixture-criterion", "--json"}
	assert := func(ctx context.Context, want int, a []string) {
		t.Helper()
		code, out, stderr := run(ctx, a...)
		if code != want || out != "" || strings.Contains(stderr, workspace) || strings.Contains(stderr, state) || strings.Contains(stderr, "invalid_current_config") {
			t.Fatalf("exit=%d want=%d out=%q stderr=%q", code, want, out, stderr)
		}
	}
	assert(context.Background(), ExitFailed, args)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	assert(cancelled, ExitCancelled, args)
	for _, change := range []func([]string) []string{
		func(a []string) []string { return append(a, "--workspace", workspace) },
		func(a []string) []string { return append(a, "--scope", "workspace") },
		func(a []string) []string { return append(a, "--config", cfg) },
		func(a []string) []string { return append(a, "--run-id", "run_fixture") },
		func(a []string) []string { return append(a, "--package-bytes", "1") },
		func(a []string) []string { return append(a, "--json") },
		func(a []string) []string { return append(a, "another-name") },
		func(a []string) []string { return a[3:] },
		func(a []string) []string { a[2] = "."; return a },
		func(a []string) []string { a[4] = state + "/.."; return a },
		func(a []string) []string { a[0] = "bad/name"; return a },
		func(a []string) []string { a[6] = "sha256:" + strings.Repeat("0", 64); return a },
		func(a []string) []string { a[8] = "SHA256:" + strings.Repeat("b", 64); return a },
		func(a []string) []string { a[10] = "task_bad"; return a },
		func(a []string) []string { a[12] = "04"; return a },
		func(a []string) []string { a[12] = "9007199254740992"; return a },
		func(a []string) []string { a[14] = "../fixture"; return a },
	} {
		assert(context.Background(), ExitUsage, change(append([]string(nil), args...)))
	}
	if providerCalls != 0 {
		t.Fatal("historical receipt called provider")
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Fatal("missing historical state unexpectedly created files", err)
	}
}
