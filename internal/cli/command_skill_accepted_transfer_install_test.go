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
	"github.com/fxbin/yifold/internal/ports"
)

func TestAcceptedTransferInstallCLIContract(t *testing.T) {
	testAcceptedTransferInstallCLIContract(t, "install-accepted-transfer")
}

func TestAcceptedReferenceTransferInstallCLIContract(t *testing.T) {
	testAcceptedTransferInstallCLIContract(t, "install-accepted-reference-transfer")
}

func testAcceptedTransferInstallCLIContract(t *testing.T, action string) {
	t.Helper()
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	src, srcState, target, targetState, reviewDir := physical(), physical(), physical(), physical(), physical()
	proof := filepath.Join(reviewDir, "original.json")
	if e := os.WriteFile(proof, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	cfg := filepath.Join(target, "explicit.yaml")
	if e := os.WriteFile(cfg, []byte("invalid: [\n"), 0600); e != nil {
		t.Fatal(e)
	}
	called := 0
	run := func(ctx context.Context, args ...string) (int, string, string) {
		t.Helper()
		var out, errOut bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { called++; return nil, errors.New("unexpected provider") }}, Stdout: &out, Stderr: &errOut}
		code := c.Run(ctx, append([]string{"skills", action}, args...))
		return code, out.String(), errOut.String()
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	args := []string{proof, "--confirm-package-digest", digest, "--source-workspace", src, "--source-state-dir", srcState, "--workspace", target, "--state-dir", targetState, "--config", cfg, "--json"}
	code, out, stderr := run(context.Background(), "--help")
	if code != ExitOK || stderr != "" || !strings.Contains(out, "--source-state-dir") {
		t.Fatal("missing explicit source scope help")
	}
	assert := func(want int, x []string) {
		t.Helper()
		code, out, stderr := run(context.Background(), x...)
		if code != want || out != "" || strings.Contains(stderr, src) || strings.Contains(stderr, target) || strings.Contains(stderr, reviewDir) {
			t.Fatalf("unexpected result %d/%q/%q", code, out, stderr)
		}
	}
	assert(ExitFailed, args)
	for _, extra := range [][]string{{"--enable"}, {"--json"}, {"--source-workspace", src}, {"--workspace", target}, {"--source-path", src}, {"--unknown", "v"}} {
		assert(ExitUsage, append(append([]string{}, args...), extra...))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, out, _ = run(ctx, args...)
	if code != ExitCancelled || out != "" {
		t.Fatal("cancel misclassified")
	}
	for _, d := range []string{srcState, targetState} {
		if e, err := os.ReadDir(d); err != nil || len(e) != 0 {
			t.Fatal("invalid proof changed state", err)
		}
	}
	if _, e := os.Lstat(filepath.Join(target, ".agent")); !os.IsNotExist(e) || called != 0 {
		t.Fatal("invalid proof mutated registry or called provider", e)
	}
}
