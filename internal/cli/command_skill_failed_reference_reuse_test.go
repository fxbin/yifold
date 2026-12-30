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

func TestReviewFailedReferenceSkillReuseCLIContract(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, state, home := physical(), physical(), physical()
	d := "sha256:" + strings.Repeat("a", 64)
	a := []string{"fixture", "--workspace", ws, "--state-dir", state, "--expect-workspace-hash", d, "--expect-package-digest", d, "--task-id", domain.NewID("task"), "--task-revision", "3", "--criterion-id", "check", "--json"}
	providers := 0
	run := func(ctx context.Context, root string, want int, args []string, wantStderr string) {
		t.Helper()
		var out, err bytes.Buffer
		c := Command{Stdout: &out, Stderr: &err, Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { providers++; return nil, errors.New("provider refused") }}}
		code := c.Run(ctx, append([]string{root, "review-failed-reference-reuse"}, args...))
		if code != want || out.Len() != 0 || (wantStderr != "" && !strings.Contains(err.String(), wantStderr)) || strings.Contains(err.String(), ws) || strings.Contains(err.String(), state) || strings.Contains(err.String(), home) {
			t.Fatalf("wrong exit/output: %d %q %q", code, out.String(), err.String())
		}
	}
	for _, root := range []string{"skills", "skill"} {
		var out, err bytes.Buffer
		c := Command{Stdout: &out, Stderr: &err}
		if code := c.Run(context.Background(), []string{root, "review-failed-reference-reuse", "--help"}); code != ExitOK || err.Len() != 0 || strings.TrimSpace(out.String()) != failedReferenceSkillReuseUsage || strings.Contains(out.String(), "--config") {
			t.Fatal("wrong exact help", code)
		}
		run(context.Background(), root, ExitFailed, a, "historical failed reference skill reuse not confirmed")
		for _, suffix := range [][]string{{"--config", "/forbidden"}, {"--json"}, {"--task-revision", "3"}, {"--run-id", "other"}, {"--result-ref", "other"}, {"--reference-file", "other"}} {
			run(context.Background(), root, ExitUsage, append(append([]string{}, a...), suffix...), "Usage:")
		}
		relative := append([]string{}, a...)
		relative[2] = "relative"
		run(context.Background(), root, ExitUsage, relative, "Usage:")
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		run(canceled, root, ExitCancelled, a, "")
	}
	alias := filepath.Join(home, "state-alias")
	if e := os.Symlink(state, alias); e == nil {
		bad := append([]string{}, a...)
		bad[4] = alias
		run(context.Background(), "skills", ExitFailed, bad, "historical failed reference skill reuse not confirmed")
		if e := os.Remove(alias); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []string{ws, state, home} {
		if f, e := os.ReadDir(p); e != nil || len(f) != 0 {
			t.Fatal("read-only refusal created files", e)
		}
	}
	if providers != 0 {
		t.Fatal("historical read assembled Provider")
	}
}
