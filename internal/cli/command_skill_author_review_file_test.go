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
	"github.com/fxbin/yifold/internal/ports"
)

func TestReviewedSkillAuthorFileCLIContract(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, source, target, home := physical(), physical(), physical(), physical()
	p := filepath.Join(home, "review.json")
	if e := os.WriteFile(p, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	dig := "sha256:" + strings.Repeat("a", 64)
	args := []string{"--review-file", p, "--workspace", ws, "--source-state-dir", source, "--state-dir", target, "--expect-review-digest", dig, "--accepted-at", time.Now().UTC().Format(time.RFC3339Nano), "--reason", "explicit file review", "--json"}
	calls := 0
	run := func(ctx context.Context, action string, a ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		c := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("unexpected provider") }}, Stdout: &out, Stderr: &errOut}
		code := c.Run(ctx, append([]string{"skills", action}, a...))
		return code, out.String(), errOut.String()
	}
	check := func(want int, action string, a []string) {
		t.Helper()
		code, out, errOut := run(context.Background(), action, a...)
		if code != want || out != "" || strings.Contains(errOut, p) || strings.Contains(errOut, ws) || strings.Contains(errOut, source) || strings.Contains(errOut, target) {
			t.Fatalf("unexpected %d want %d stdout=%q stderr=%q", code, want, out, errOut)
		}
	}
	for _, action := range []string{"create-reviewed-author-task", "read-reviewed-author-task"} {
		code, out, _ := run(context.Background(), action, "--help")
		if code != ExitOK || !strings.Contains(out, "--review-file") || !strings.Contains(out, "<run-id>") {
			t.Fatal("both strict forms missing")
		}
	}
	check(ExitFailed, "read-reviewed-author-task", args)
	check(ExitUsage, "create-reviewed-author-task", args)
	check(ExitFailed, "create-reviewed-author-task", append(append([]string{}, args...), "--config", filepath.Join(home, "author.yaml")))
	check(ExitUsage, "read-reviewed-author-task", args[:len(args)-1])
	for _, extra := range [][]string{{"--review-file", p}, {"--json"}, {"--config", filepath.Join(home, "author.yaml")}, {"--command-digest", dig}, {"--expect-workspace-hash", dig}, {"--candidate-name", "fixture"}, {"--check-id", "check"}, {"--max-model-requests", "4"}, {"run_fake"}} {
		check(ExitUsage, "read-reviewed-author-task", append(append([]string{}, args...), extra...))
	}
	check(ExitUsage, "read-reviewed-mcp-author-task", args)
	check(ExitUsage, "create-reviewed-mcp-author-task", args)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code, out, _ := run(ctx, "read-reviewed-author-task", args...); code != ExitCancelled || out != "" {
		t.Fatal("cancelled file cold read")
	}
	if calls != 0 {
		t.Fatal("file selection invoked model")
	}
	if files, e := os.ReadDir(target); e != nil || len(files) != 0 {
		t.Fatal("malformed file mutated target", e)
	}
}
