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

func TestAcceptedAuthorHistoryCLIContract(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	state, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	// 当前配置故意无效；纯历史入口不应装配它或发模型请求。
	agent := filepath.Join(root, ".agent")
	if e = os.Mkdir(agent, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(agent, "config.yaml"), []byte("invalid_config: [\n"), 0600); e != nil {
		t.Fatal(e)
	}
	called := 0
	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { called++; return nil, errors.New("unexpected provider") }}, Stdout: &out, Stderr: &errOut}
		code := c.Run(ctx, append([]string{"skills", "review-accepted-author-history"}, args...))
		return code, out.String(), errOut.String()
	}
	d := "sha256:" + strings.Repeat("a", 64)
	args := []string{"fixture-skill", "--workspace", root, "--state-dir", state, "--expect-workspace-hash", d, "--expect-package-digest", d, "--package-files", "1", "--package-bytes", "42", "--source-task-id", string(domain.NewID("task")), "--source-task-revision", "1", "--source-criterion-id", "criterion", "--json"}
	code, out, errOut := run(context.Background(), "--help")
	if code != ExitOK || errOut != "" || !strings.Contains(out, "review-accepted-author-history") {
		t.Fatal("missing explicit command help")
	}
	assert := func(want int, x []string) {
		t.Helper()
		code, out, errOut := run(context.Background(), x...)
		if code != want || out != "" || strings.Contains(errOut, root) || strings.Contains(errOut, state) {
			t.Fatalf("unexpected %d/%q/%q", code, out, errOut)
		}
	}
	assert(ExitFailed, args)
	for _, extra := range [][]string{{"--json"}, {"--workspace", root}, {"--config", "/fake"}, {"--source-run-id", "untrusted"}, {"--enable"}} {
		assert(ExitUsage, append(append([]string{}, args...), extra...))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, out, _ = run(ctx, args...)
	if code != ExitCancelled || out != "" {
		t.Fatal("cancelled history")
	}
	if called != 0 {
		t.Fatal("history invoked provider")
	}
}
