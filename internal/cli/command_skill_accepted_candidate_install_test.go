package cli

import (
	"bytes"
	"context"
	"errors"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcceptedCandidateInstallCLIContract(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, state, reviewDir := physical(), physical(), physical()
	badReview := filepath.Join(reviewDir, "original.json")
	if e := os.WriteFile(badReview, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	cfg := filepath.Join(ws, "config.yaml")
	if e := os.WriteFile(cfg, []byte("invalid_config: [\n"), 0600); e != nil {
		t.Fatal(e)
	}
	called := 0
	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { called++; return nil, errors.New("unexpected provider") }}, Stdout: &out, Stderr: &errOut}
		code := c.Run(ctx, append([]string{"skills", "install-accepted-candidate"}, args...))
		return code, out.String(), errOut.String()
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	args := []string{badReview, "--workspace", ws, "--state-dir", state, "--config", cfg, "--confirm-package-digest", digest, "--json"}
	code, out, errOut := run(context.Background(), "--help")
	if code != ExitOK || errOut != "" || !strings.Contains(out, "--confirm-package-digest") {
		t.Fatal("missing exact help")
	}
	assert := func(want int, x []string) {
		t.Helper()
		code, out, stderr := run(context.Background(), x...)
		if code != want || out != "" || strings.Contains(stderr, ws) || strings.Contains(stderr, reviewDir) {
			t.Fatalf("unexpected %d/%q/%q", code, out, stderr)
		}
	}
	assert(ExitFailed, args)
	for _, extra := range [][]string{{"--enable"}, {"--json"}, {"--candidate-name", "other"}, {"--unknown", "v"}, {"--workspace", ws}} {
		assert(ExitUsage, append(append([]string{}, args...), extra...))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, out, _ = run(ctx, args...)
	if code != ExitCancelled || out != "" {
		t.Fatal("cancelled install misclassified")
	}
	if called != 0 {
		t.Fatal("local install contract called provider")
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("invalid accepted-source proof created task state", e)
	}
}
