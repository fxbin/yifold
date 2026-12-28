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

func TestMCPAuthorPlanCLIContract(t *testing.T) {
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, source, state := physical(), physical(), physical()
	cfg := filepath.Join(ws, "explicit.yaml")
	if e := os.WriteFile(cfg, []byte("invalid: [\n"), 0600); e != nil {
		t.Fatal(e)
	}
	d := "sha256:" + strings.Repeat("b", 64)
	called := 0
	call := func(args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { called++; return nil, errors.New("unexpected provider") }}, Stdout: &out, Stderr: &errs}
		code := c.Run(context.Background(), append([]string{"skills"}, args...))
		return code, out.String(), errs.String()
	}
	original := []string{string(domain.NewRunID()), "--workspace", ws, "--source-state-dir", source, "--state-dir", state, "--mcp-observation-digest", d, "--expect-review-digest", d, "--accepted-at", time.Now().UTC().Format(time.RFC3339Nano), "--reason", "explicit synthetic review", "--json"}
	review := append(append([]string{"review-mcp-author-plan"}, original...), "--config", cfg, "--expect-workspace-hash", d, "--candidate-name", "fixture", "--check-id", "fixture", "--max-model-requests", "4")
	prepare := append(append([]string{}, review...), "--expect-plan-review-digest", d)
	prepare[0] = "prepare-reviewed-mcp-author-plan"
	read := append(append([]string{"read-mcp-author-plan"}, original...), "--expect-plan-digest", d)
	assert := func(want int, args []string) {
		t.Helper()
		c, o, e := call(args...)
		if c != want || o != "" || strings.Contains(e, ws) || strings.Contains(e, state) {
			t.Fatalf("wrong result %d/%q/%q", c, o, e)
		}
	}
	assert(ExitFailed, review)
	assert(ExitFailed, prepare)
	assert(ExitFailed, read)
	assert(ExitUsage, append(append([]string{}, review...), "--command-digest", d))
	assert(ExitUsage, append(append([]string{}, read...), "--config", cfg))
	assert(ExitUsage, append(append([]string{}, prepare...), "--expect-plan-review-digest", d))
	assert(ExitUsage, append(append([]string{}, read...), "--max-model-requests", "4"))
	for _, action := range []string{"review-mcp-author-plan", "prepare-reviewed-mcp-author-plan", "read-mcp-author-plan"} {
		c, o, e := call(action, "--help")
		if c != ExitOK || !strings.Contains(o, "--mcp-observation-digest") || strings.Contains(o, "--command-digest") || e != "" {
			t.Fatal("exact usage", action)
		}
	}
	if called != 0 {
		t.Fatal("plan commands constructed provider")
	}
	if files, e := os.ReadDir(state); e != nil || len(files) != 0 {
		t.Fatal("invalid plan wrote state", e)
	}
}
