package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestMCPAuthorCreationCLIContract(t *testing.T) {
	dir := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, src, dst := dir(), dir(), dir()
	cfg := filepath.Join(ws, "explicit.yaml")
	if e := os.WriteFile(cfg, []byte("invalid_config: [\n"), 0600); e != nil {
		t.Fatal(e)
	}
	d := "sha256:" + strings.Repeat("a", 64)
	runID := string(domain.NewID("run"))
	called := 0
	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { called++; return nil, errors.New("unexpected provider") }}, Stdout: &out, Stderr: &errOut}
		code := c.Run(ctx, append([]string{"skills"}, args...))
		return code, out.String(), errOut.String()
	}
	common := []string{runID, "--workspace", ws, "--source-state-dir", src, "--state-dir", dst, "--mcp-observation-digest", d, "--expect-review-digest", d, "--accepted-at", time.Now().UTC().Format(time.RFC3339Nano), "--reason", "explicit fixture", "--json"}
	create := append(append([]string{"create-reviewed-mcp-author-task"}, common...), "--config", cfg, "--expect-workspace-hash", d, "--candidate-name", "fixture-skill", "--check-id", "fixture", "--max-model-requests", "4")
	read := append([]string{"read-reviewed-mcp-author-task"}, common...)
	assert := func(want int, args []string) {
		t.Helper()
		code, out, stderr := run(context.Background(), args...)
		if code != want || out != "" || strings.Contains(stderr, ws) || strings.Contains(stderr, dst) {
			t.Fatalf("unexpected %d/%q/%q", code, out, stderr)
		}
	}
	assert(ExitFailed, create)
	assert(ExitFailed, read)
	for _, extra := range [][]string{{"--command-digest", d}, {"--json"}, {"--mcp-observation-digest", d}, {"--enable"}} {
		assert(ExitUsage, append(append([]string{}, create...), extra...))
	}
	bad := append(append([]string{}, read...), "--config", cfg)
	assert(ExitUsage, bad)
	legacy := append([]string{}, read...)
	legacy[0] = "read-reviewed-author-task"
	assert(ExitUsage, legacy)
	if code, out, stderr := run(context.Background(), "create-reviewed-mcp-author-task", "--help"); code != ExitOK || stderr != "" || !strings.Contains(out, "--mcp-observation-digest") {
		t.Fatal("MCP action help mismatch")
	}
	if called != 0 {
		t.Fatal("author creation validation invoked provider")
	}
	if entries, e := os.ReadDir(dst); e != nil || len(entries) != 0 {
		t.Fatal("invalid config/history mutated target", e)
	}
}
