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

func TestSkillObservedReuseCLIContract(t *testing.T) {
	home, workspace, state := reviewedSkillCLITemp(t), reviewedSkillCLITemp(t), reviewedSkillCLITemp(t)
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "AGENT_BASE_URL": "invalid-current-provider"} {
		t.Setenv(k, v)
	}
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
		code := c.Run(ctx, append([]string{"skills", "compare-observed-reuse"}, args...))
		return code, out.String(), stderr.String()
	}
	code, out, stderr := run(context.Background(), "--help")
	if code != ExitOK || stderr != "" || !strings.Contains(out, "--baseline-run") || !strings.Contains(out, "--skill-source-digest") || strings.Contains(out, "--config") {
		t.Fatalf("missing exact offline CLI help: %d %q %q", code, out, stderr)
	}
	baseline, variant := domain.NewID("run"), domain.NewID("run")
	args := []string{"--baseline-run", baseline, "--variant-run", variant, "--workspace", workspace, "--state-dir", state, "--expect-workspace-hash", "sha256:" + strings.Repeat("a", 64), "--skill", "fixture-method", "--skill-sha256", "sha256:" + strings.Repeat("b", 64), "--skill-source-digest", "sha256:" + strings.Repeat("c", 64), "--json"}
	assert := func(ctx context.Context, want int, a []string) {
		t.Helper()
		code, out, stderr := run(ctx, a...)
		if code != want || out != "" || strings.Contains(stderr, workspace) || strings.Contains(stderr, state) || strings.Contains(stderr, "invalid_current_config") {
			t.Fatalf("exit=%d want=%d out=%q stderr=%q", code, want, out, stderr)
		}
	}
	assert(context.Background(), ExitFailed, args)
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	assert(cancelCtx, ExitCancelled, args)
	for _, change := range []func([]string) []string{
		func(a []string) []string { return append(a, "--workspace", workspace) },
		func(a []string) []string { return append(a, "--config", cfg) },
		func(a []string) []string { return append(a, "--scope", "workspace") },
		func(a []string) []string { return append(a, "--stdout-sha256", "sha256:"+strings.Repeat("a", 64)) },
		func(a []string) []string { return append(a, "--json") },
		func(a []string) []string { return append(a, "another-id") },
		func(a []string) []string { return a[2:] },
		func(a []string) []string { a[3] = baseline; return a },
		func(a []string) []string { a[1] = "run_bad"; return a },
		func(a []string) []string { a[5] = "."; return a },
		func(a []string) []string { a[7] = state + "/.."; return a },
		func(a []string) []string { a[9] = "sha256:" + strings.Repeat("0", 64); return a },
		func(a []string) []string { a[11] = "bad/name"; return a },
		func(a []string) []string { a[13] = "sha256:" + strings.Repeat("0", 64); return a },
		func(a []string) []string { a[15] = "SHA256:" + strings.Repeat("c", 64); return a },
	} {
		assert(context.Background(), ExitUsage, change(append([]string(nil), args...)))
	}
	if providerCalls != 0 {
		t.Fatal("historical comparison dispatched provider")
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Fatal("missing historical state unexpectedly created", err)
	}
}
